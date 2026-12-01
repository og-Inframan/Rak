// Package domains is a customer's own domains: each of a project's apps
// served at a domain its owner has, beside its automatic address.
//
// Its owner adds the domain and sets the DNS record RAK shows (an A record
// at the address of Prod's ingress). Inframan adds a domain only once its DNS
// points there, so RAK asks it again until it does (DomainDNS). Inframan then
// issues the domain's certificate (DomainIssuing); once it is active, RAK
// writes the domain into the app's web service in the repository's
// inframan.yaml (all of a project's apps are its one web service), and, for
// a project of several apps, which app the domain is of into
// frontend/src/rak/domains.json (DomainConnecting). The release of that
// commit serves it (DomainLive). A domain is never said to be live before
// Inframan says it is active and a release with it in the file is out.
//
// Removing a domain takes it out of the file first, and then off Inframan.
// Inframan lets a person alone take a domain off (delete_domain is
// SurfaceHuman), so where RAK's service account is refused the domain is
// kept DomainDetached, out of the app, for RAK's staff to take off in
// Inframan's console; they then forget it in RAK's admin.
package domains

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// Store is what the domains are kept in: *store.Postgres.
type Store interface {
	store.AppDomains
	Project(ctx context.Context, id string) (store.Project, error)
}

// Repo writes a project's repository: RAK's GitHub App (githubapp.GitHub).
type Repo interface {
	File(ctx context.Context, repo, branch, path string) ([]byte, error)
	PutFiles(ctx context.Context, repo, branch string, files map[string][]byte, message string) (string, error)
}

// Config is how a Keeper keeps the domains.
type Config struct {
	// InfrastructureID is the infrastructure every project runs on
	// (RAK_INFRASTRUCTURE_ID), which its domains are added to.
	InfrastructureID string
	// Branch is the repositories' default branch, which the domains are
	// written to ("main" where "").
	Branch string
	// Reserved are domains no customer's may be or be under, beside
	// DefaultReserved: RAK's own address's.
	Reserved []string
	// MaxPerApp is how many domains one app may have (3 where 0).
	MaxPerApp int
	// Every is how often the keeper looks for domains to move along (15 s).
	Every time.Duration
	// Now is the clock (time.Now).
	Now func() time.Time
	Log *slog.Logger
}

// Keeper moves a project's domains along, as its owner adds and removes
// them and as Inframan and the app's releases get on.
type Keeper struct {
	cfg   Config
	store Store
	infra inframan.DomainPlatform
	repo  Repo

	mu     sync.Mutex
	target inframan.DomainTarget
	readAt time.Time
}

// New is a Keeper of the domains in st, on Inframan infra, written to the
// repositories through repo.
func New(cfg Config, st Store, infra inframan.DomainPlatform, repo Repo) *Keeper {
	if cfg.Branch == "" {
		cfg.Branch = "main"
	}
	if cfg.MaxPerApp <= 0 {
		cfg.MaxPerApp = 3
	}
	if cfg.Every <= 0 {
		cfg.Every = 15 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Keeper{cfg: cfg, store: st, infra: infra, repo: repo}
}

// commitMessage is the message of a commit of the app's own domains: its
// push releases the app, which serves them.
const commitMessage = "RAK: the app's own domains"

// shapeFile is the repository's inframan.yaml.
const shapeFile = "inframan.yaml"

// How long after a look a domain is looked at again, by its state.
const (
	dnsFirstEvery = 30 * time.Second // its first hour: its owner is setting its record
	dnsDayEvery   = 5 * time.Minute  // its first two days
	dnsLaterEvery = time.Hour        // after that
	issuingEvery  = 15 * time.Second
	connectEvery  = 20 * time.Second
	removingEvery = 15 * time.Second
	// checkNowEvery is the least time between two looks its owner asks for.
	checkNowEvery = 10 * time.Second
	// targetFor is how long the infrastructure's ingress address is kept.
	targetFor = 5 * time.Minute
)

// due is how long after its last look a domain is looked at again.
func (k *Keeper) due(d store.AppDomain) time.Duration {
	switch d.State {
	case store.DomainDNS:
		age := k.cfg.Now().Sub(d.CreatedAt)
		switch {
		case age < time.Hour:
			return dnsFirstEvery
		case age < 48*time.Hour:
			return dnsDayEvery
		}
		return dnsLaterEvery
	case store.DomainIssuing:
		return issuingEvery
	case store.DomainConnecting:
		return connectEvery
	case store.DomainRemoving:
		return removingEvery
	}
	return 0
}

// moving are the states a domain is moved along in.
var moving = []store.DomainState{store.DomainDNS, store.DomainIssuing, store.DomainConnecting, store.DomainRemoving}

// Refusal is an owner's request the keeper turned down: Code says which
// (bad_domain, domain_added, domain_taken, too_many_domains, no_such_app,
// not_live, not_found), Message says why in words for its owner.
type Refusal struct {
	Code    string
	Message string
}

func (r *Refusal) Error() string { return r.Message }

func refused(code, format string, args ...any) error {
	return &Refusal{Code: code, Message: fmt.Sprintf(format, args...)}
}

// MaxPerApp is how many domains an app may have.
func (k *Keeper) MaxPerApp() int { return k.cfg.MaxPerApp }

// Clean is typed as a domain RAK keeps, and why not.
func (k *Keeper) Clean(typed string) (string, string) { return Clean(typed, k.cfg.Reserved) }

// Target is where a domain's DNS record must point: the infrastructure's
// ingress, read from Inframan and kept a few minutes.
func (k *Keeper) Target(ctx context.Context) (inframan.DomainTarget, error) {
	k.mu.Lock()
	t, at := k.target, k.readAt
	k.mu.Unlock()
	if !at.IsZero() && k.cfg.Now().Sub(at) < targetFor {
		return t, nil
	}
	t, err := k.infra.DomainTarget(ctx, k.cfg.InfrastructureID)
	if err != nil {
		if !at.IsZero() {
			// The one read before stands while Inframan does not answer.
			return k.target, nil
		}
		return inframan.DomainTarget{}, err
	}
	if len(t.Addresses) == 0 && t.Host == "" {
		return inframan.DomainTarget{}, errors.New("domains: Inframan names no address of the infrastructure's ingress")
	}
	k.mu.Lock()
	k.target, k.readAt = t, k.cfg.Now()
	k.mu.Unlock()
	return t, nil
}

// Live says the project's app is live, so its repository is there to write
// its domains to; app is "" for the main app, else one of its apps.
func Live(pr store.Project) bool {
	return pr.LiveURL != "" && pr.RepoFullName != "" && pr.AppID != "" &&
		(pr.Status == store.ProjectLive || pr.Status == store.ProjectChanging)
}

// Add keeps typed as a domain of the project's app ("" its main app), and
// asks Inframan for it at once: its owner may have set its DNS record
// already. The domain is returned as the look left it.
func (k *Keeper) Add(ctx context.Context, pr store.Project, app, typed string) (store.AppDomain, error) {
	domain, problem := k.Clean(typed)
	if problem != "" {
		return store.AppDomain{}, refused("bad_domain", "%s", problem)
	}
	if !Live(pr) {
		return store.AppDomain{}, refused("not_live", "Your app goes live first: its own domain can be added once it is.")
	}
	if app != "" {
		if _, ok := store.AppNamed(pr.Apps, app); !ok {
			return store.AppDomain{}, refused("no_such_app", "This project has no app of that name.")
		}
	}
	d, err := k.store.AddAppDomain(ctx, pr.ID, app, domain, k.cfg.MaxPerApp)
	switch {
	case errors.Is(err, store.ErrDomainAdded):
		return store.AppDomain{}, refused("domain_added", "%s is one of this project's domains already.", domain)
	case errors.Is(err, store.ErrDomainTaken):
		return store.AppDomain{}, refused("domain_taken", "%s is another app's on RAK. If it is yours, write to RAK and say so.", domain)
	case errors.Is(err, store.ErrTooManyDomains):
		return store.AppDomain{}, refused("too_many_domains", "An app has %d domains of its own at most: remove one to add another.", k.cfg.MaxPerApp)
	case errors.Is(err, store.ErrNotFound):
		return store.AppDomain{}, refused("no_such_app", "This project has no app of that name.")
	case err != nil:
		return store.AppDomain{}, err
	}
	return k.lookNow(ctx, d), nil
}

// Check looks at the project's domain now, as its owner asks once its DNS
// record is set; a domain looked at a moment ago is not looked at again.
func (k *Keeper) Check(ctx context.Context, pr store.Project, id string) (store.AppDomain, error) {
	d, err := k.own(ctx, pr, id)
	if err != nil {
		return store.AppDomain{}, err
	}
	return k.lookNow(ctx, d), nil
}

// Retry issues the certificate of the project's domain again, where
// Inframan could not: its owner has mended its DNS record.
func (k *Keeper) Retry(ctx context.Context, pr store.Project, id string) (store.AppDomain, error) {
	d, err := k.own(ctx, pr, id)
	if err != nil {
		return store.AppDomain{}, err
	}
	if d.State != store.DomainFailed {
		return k.lookNow(ctx, d), nil
	}
	next := d
	next.Error, next.CheckedAt = "", nil
	if d.InframanID == "" {
		// Never added to Inframan: asked again from the start.
		next.State = store.DomainDNS
	} else {
		dom, err := k.infra.RetryDomain(ctx, k.cfg.InfrastructureID, d.InframanID)
		switch {
		case errors.Is(err, inframan.ErrDomainDNS):
			next.Error = dnsWords(d.Domain, inframan.DNSDetail(err))
			if saved, ok, serr := k.store.UpdateAppDomain(ctx, next, d.State); serr == nil && ok {
				return saved, nil
			}
			return next, nil
		case errors.Is(err, inframan.ErrDomainNotFound):
			next.State, next.InframanID = store.DomainDNS, ""
		case errors.Is(err, inframan.ErrDomainNotFailed):
			next.State = store.DomainIssuing
		case err != nil:
			k.cfg.Log.Warn("domains: Inframan could not issue a certificate again", "domain", d.Domain, "err", err)
			return store.AppDomain{}, refused("unavailable", "RAK could not reach Inframan just now. Try again in a minute.")
		default:
			next.State = stateOf(dom, store.DomainIssuing)
			next.Error = certWords(d.Domain, dom)
		}
	}
	saved, ok, err := k.store.UpdateAppDomain(ctx, next, d.State)
	if err != nil {
		return store.AppDomain{}, err
	}
	if !ok {
		return k.store.AppDomain(ctx, d.ID)
	}
	return saved, nil
}

// Remove takes the project's domain away: out of the app's inframan.yaml,
// and off Inframan. One never added to Inframan is forgotten at once.
func (k *Keeper) Remove(ctx context.Context, pr store.Project, id string) error {
	d, err := k.own(ctx, pr, id)
	if err != nil {
		return err
	}
	for range 3 {
		if d.State == store.DomainRemoving {
			break
		}
		if d.InframanID == "" && !d.State.InApp() {
			if err := k.store.DeleteAppDomain(ctx, d.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			return nil
		}
		next := d
		next.State, next.Error, next.CheckedAt = store.DomainRemoving, "", nil
		_, ok, err := k.store.UpdateAppDomain(ctx, next, d.State)
		if err != nil {
			return err
		}
		if ok {
			break
		}
		// Moved along meanwhile: read again and remove it from there.
		if d, err = k.store.AppDomain(ctx, d.ID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			return err
		}
	}
	if d, err := k.store.AppDomain(ctx, d.ID); err == nil {
		k.lookNow(ctx, d)
	}
	return nil
}

// own is the project's domain of the ID; a refusal where it is none of the
// project's, or one its owner took away already.
func (k *Keeper) own(ctx context.Context, pr store.Project, id string) (store.AppDomain, error) {
	d, err := k.store.AppDomain(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (d.ProjectID != pr.ID || d.State == store.DomainDetached)) {
		return store.AppDomain{}, refused("not_found", "This project has no such domain.")
	}
	return d, err
}

// Shown are the project's domains its owner sees: all but those taken off
// the app already. Those that are due are looked at first, so a page that
// asks again sees each move as it is made.
func (k *Keeper) Shown(ctx context.Context, projectID string) ([]store.AppDomain, error) {
	list, err := k.store.AppDomainsOf(ctx, projectID)
	if err != nil {
		return nil, err
	}
	// The looks are bounded: what they do not get to, the keeper's own
	// round does.
	lookCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out := make([]store.AppDomain, 0, len(list))
	for _, d := range list {
		if d.State == store.DomainDetached {
			continue
		}
		if every := k.due(d); every > 0 && lookCtx.Err() == nil && (d.CheckedAt == nil || k.cfg.Now().Sub(*d.CheckedAt) >= every) {
			d = k.look(lookCtx, d, every)
		}
		if d.ID != "" && d.State != store.DomainDetached {
			out = append(out, d)
		}
	}
	return out, nil
}

// Forget is an admin's: a domain taken off the app is forgotten once
// Inframan no longer has it, so another may add it.
func (k *Keeper) Forget(ctx context.Context, id string) error {
	d, err := k.store.AppDomain(ctx, id)
	if err != nil {
		return err
	}
	if d.State != store.DomainDetached {
		return refused("not_detached", "%s is still its app's: its owner removes it from the project's page.", d.Domain)
	}
	if _, has, err := k.infra.FindDomain(ctx, k.cfg.InfrastructureID, d.Domain); err != nil {
		return err
	} else if has {
		return refused("on_inframan", "Inframan still has %s: remove it in Inframan's console (Settings → Domains) first.", d.Domain)
	}
	return k.store.DeleteAppDomain(ctx, d.ID)
}

// Run looks at the domains that are due until ctx ends.
func (k *Keeper) Run(ctx context.Context) error {
	for {
		k.Sweep(ctx)
		t := time.NewTimer(k.cfg.Every)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

// Sweep looks at each domain that is due, once.
func (k *Keeper) Sweep(ctx context.Context) {
	// The shortest look apart is a domain's in its first DNS hour: any due
	// sooner than that is looked at, and each look claims its own.
	list, err := k.store.DueAppDomains(ctx, moving, k.cfg.Now().Add(-issuingEvery), 50)
	if err != nil {
		if ctx.Err() == nil {
			k.cfg.Log.Warn("domains: the domains to look at could not be read", "err", err)
		}
		return
	}
	for _, d := range list {
		if ctx.Err() != nil {
			return
		}
		if every := k.due(d); every > 0 && (d.CheckedAt == nil || k.cfg.Now().Sub(*d.CheckedAt) >= every) {
			k.look(ctx, d, every)
		}
	}
}

// lookNow looks at the domain where it was not looked at a moment ago, and
// returns it as the look left it.
func (k *Keeper) lookNow(ctx context.Context, d store.AppDomain) store.AppDomain {
	if k.due(d) == 0 {
		return d
	}
	return k.look(ctx, d, checkNowEvery)
}

// look claims a look at the domain, where none was made in the last every,
// and moves it along as far as it goes now. It returns the domain as it is
// afterwards (zero where it is gone); what could not be done is logged, and
// done at its next look.
func (k *Keeper) look(ctx context.Context, d store.AppDomain, every time.Duration) store.AppDomain {
	now := k.cfg.Now()
	claimed, ok, err := k.store.ClaimAppDomain(ctx, d.ID, d.State, now.Add(-every), now)
	if err != nil {
		k.cfg.Log.Warn("domains: a look at a domain could not be claimed", "domain", d.Domain, "err", err)
		return d
	}
	if !ok {
		// Another looked a moment ago, or it moved along: as it is now.
		if got, err := k.store.AppDomain(ctx, d.ID); err == nil {
			return got
		} else if errors.Is(err, store.ErrNotFound) {
			return store.AppDomain{}
		}
		return d
	}
	d = claimed
	for range 3 {
		next, changed, err := k.step(ctx, d)
		if err != nil {
			k.cfg.Log.Warn("domains: a domain could not be moved along; it is tried again", "domain", d.Domain, "state", d.State, "err", err)
		}
		if !changed {
			return d
		}
		if next.ID == "" {
			return store.AppDomain{}
		}
		saved, ok, err := k.store.UpdateAppDomain(ctx, next, d.State)
		if err != nil {
			k.cfg.Log.Warn("domains: a domain could not be written", "domain", d.Domain, "err", err)
			return d
		}
		if !ok {
			// Its owner removed it meanwhile: as it is now.
			got, err := k.store.AppDomain(ctx, d.ID)
			if err != nil {
				return store.AppDomain{}
			}
			return got
		}
		if saved.State == d.State {
			return saved
		}
		// It moved along: as far as it goes now.
		d = saved
	}
	return d
}

// step is one move of the domain along from its state: next and changed
// true where it is to be written so (next zero where it is forgotten); an
// error says what could not be done now.
func (k *Keeper) step(ctx context.Context, d store.AppDomain) (next store.AppDomain, changed bool, err error) {
	next = d
	infra := k.cfg.InfrastructureID
	switch d.State {
	case store.DomainDNS:
		dom, err := k.infra.AddDomain(ctx, infra, d.Domain)
		switch {
		case err == nil:
			next.InframanID, next.Error = dom.ID, ""
			next.State = stateOf(dom, store.DomainIssuing)
			if next.State == store.DomainFailed {
				next.Error = certWords(d.Domain, dom)
			}
			return next, true, nil
		case errors.Is(err, inframan.ErrDomainDNS):
			next.Error = dnsWords(d.Domain, inframan.DNSDetail(err))
			return next, next.Error != d.Error, nil
		case errors.Is(err, inframan.ErrDomainRegistered):
			return k.registered(ctx, d)
		default:
			next.Error = "RAK could not reach Inframan just now: it tries again in a minute."
			return next, next.Error != d.Error, err
		}
	case store.DomainIssuing:
		dom, err := k.infra.DomainStatus(ctx, infra, d.InframanID)
		switch {
		case errors.Is(err, inframan.ErrDomainNotFound):
			// Taken off Inframan by someone else: added again.
			next.State, next.InframanID, next.Error = store.DomainDNS, "", ""
			return next, true, nil
		case err != nil:
			return d, false, err
		}
		next.State = stateOf(dom, store.DomainIssuing)
		next.Error = ""
		if next.State == store.DomainFailed {
			next.Error = certWords(d.Domain, dom)
		}
		return next, next != d, nil
	case store.DomainConnecting:
		return k.connect(ctx, d)
	case store.DomainRemoving:
		return k.remove(ctx, d)
	}
	return d, false, nil
}

// stateOf is the state a domain is in where Inframan has it as dom: issuing
// while its certificate is (or where Inframan says nothing it knows).
func stateOf(dom inframan.Domain, otherwise store.DomainState) store.DomainState {
	switch dom.Status {
	case inframan.DomainActive:
		return store.DomainConnecting
	case inframan.DomainFailed:
		return store.DomainFailed
	case inframan.DomainPending, inframan.DomainProvisioning:
		return store.DomainIssuing
	}
	return otherwise
}

// registered is a domain Inframan has already as RAK adds it: RAK's own
// where Inframan added it once RAK asked (an add whose answer was lost),
// which is taken on; another's otherwise, which this project cannot have.
func (k *Keeper) registered(ctx context.Context, d store.AppDomain) (store.AppDomain, bool, error) {
	dom, has, err := k.infra.FindDomain(ctx, k.cfg.InfrastructureID, d.Domain)
	if err != nil {
		return d, false, err
	}
	next := d
	if has && !dom.CreatedAt.IsZero() && !dom.CreatedAt.Before(d.CreatedAt.Add(-time.Minute)) {
		next.InframanID, next.Error = dom.ID, ""
		next.State = stateOf(dom, store.DomainIssuing)
		if next.State == store.DomainFailed {
			next.Error = certWords(d.Domain, dom)
		}
		return next, true, nil
	}
	next.State = store.DomainFailed
	next.Error = fmt.Sprintf("%s is another app's on Inframan, where RAK runs your app. If it is yours, write to RAK and say so.", d.Domain)
	return next, true, nil
}

// connect writes the project's domains into its app, and says the domain is
// live once a release with it in the file is out.
func (k *Keeper) connect(ctx context.Context, d store.AppDomain) (store.AppDomain, bool, error) {
	pr, err := k.store.Project(ctx, d.ProjectID)
	if err != nil {
		return d, false, err
	}
	if d.CommitSHA == "" {
		sha, err := k.write(ctx, pr)
		if err != nil {
			next := d
			next.Error = "RAK could not add it to your app just now: it tries again in a minute."
			return next, next.Error != d.Error, err
		}
		at := k.cfg.Now()
		if err := k.store.SetAppDomainsCommit(ctx, pr.ID, []store.DomainState{store.DomainConnecting}, sha, at); err != nil {
			return d, false, err
		}
		got, err := k.store.AppDomain(ctx, d.ID)
		if err != nil {
			return d, false, err
		}
		// Written: the look after says when it is live.
		got.Error = ""
		return got, true, nil
	}
	rels, err := k.infra.Releases(ctx, pr.AppID)
	if err != nil {
		return d, false, err
	}
	next := d
	served, failed := servedSince(rels, d.CommitSHA, d.CommittedAt)
	switch {
	case served:
		now := k.cfg.Now()
		next.State, next.Error, next.LiveAt = store.DomainLive, "", &now
		return next, true, nil
	case failed != "":
		next.Error = fmt.Sprintf("The release that adds it to your app failed (%s). RAK adds it with your app's next release.", failed)
	default:
		next.Error = ""
	}
	return next, next.Error != d.Error, nil
}

// servedSince says a release out since the domain was written serves it: the
// release of sha, or one after it (whose commit has sha's file). failed is
// why the release of sha failed, where it did and none after it served.
func servedSince(rels []inframan.Release, sha string, at *time.Time) (served bool, failed string) {
	sha = strings.ToLower(sha)
	mine, found := inframan.Release{}, false
	for _, r := range rels {
		c := strings.ToLower(r.Commit)
		if len(c) >= 7 && strings.HasPrefix(sha, c) && (!found || r.Revision > mine.Revision) {
			mine, found = r, true
		}
	}
	for _, r := range rels {
		if r.Status != "succeeded" {
			continue
		}
		switch {
		case found && r.Revision >= mine.Revision:
			return true, ""
		case !found && at != nil && r.CreatedAt.After(*at):
			return true, ""
		}
	}
	if found && mine.Status == "failed" {
		why := strings.TrimSpace(mine.Error)
		if why == "" {
			why = "Inframan did not say why"
		}
		return false, cut(why, 200)
	}
	return false, ""
}

// remove takes the domain out of the app's file, and then off Inframan. The
// file is written each time, whatever the domain's state was: a commit that
// gave it to the app may have been made just before its owner removed it.
// A file that has it not already is left as it is.
func (k *Keeper) remove(ctx context.Context, d store.AppDomain) (store.AppDomain, bool, error) {
	pr, err := k.store.Project(ctx, d.ProjectID)
	if err != nil {
		return d, false, err
	}
	if _, err := k.write(ctx, pr); err != nil {
		return d, false, err
	}
	if d.InframanID != "" {
		err := k.infra.DeleteDomain(ctx, k.cfg.InfrastructureID, d.InframanID)
		switch {
		case errors.Is(err, inframan.ErrDomainHumanOnly):
			next := d
			next.State = store.DomainDetached
			next.Error = "Out of the app. Inframan lets a person alone take a domain off it: RAK's staff do, in Inframan's console."
			k.cfg.Log.Info("domains: a domain is out of its app; RAK's staff take it off Inframan", "domain", d.Domain)
			return next, true, nil
		case err != nil && !errors.Is(err, inframan.ErrDomainNotFound):
			return d, false, err
		}
	}
	if err := k.store.DeleteAppDomain(ctx, d.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return d, false, err
	}
	return store.AppDomain{}, true, nil
}

// write commits the project's domains as they are into its repository: web's
// domains in inframan.yaml, each domain in its app's state of being there
// (store.DomainState.InApp); and, for a project of several apps, which app
// each is of in domains.json, with the apps.js that reads it. Its push
// releases the app. It returns the commit, or the branch's head where the
// repository has them already.
func (k *Keeper) write(ctx context.Context, pr store.Project) (string, error) {
	if pr.RepoFullName == "" {
		return "", errors.New("domains: the project has no repository yet")
	}
	list, err := k.store.AppDomainsOf(ctx, pr.ID)
	if err != nil {
		return "", err
	}
	var names []string
	of := map[string]string{}
	for _, d := range list {
		if d.State.InApp() {
			names = append(names, d.Domain)
			of[d.Domain] = d.App
		}
	}
	repo, branch := pr.RepoFullName, k.cfg.Branch
	file, err := k.repo.File(ctx, repo, branch, shapeFile)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", shapeFile, err)
	}
	files := map[string][]byte{}
	out, changed, err := template.ApplyWebDomains(file, pr.Slug, names)
	if err != nil {
		return "", err
	}
	if changed {
		files[shapeFile] = out
	}
	front, err := k.frontFiles(ctx, pr, of)
	if err != nil {
		return "", err
	}
	for path, raw := range front {
		files[path] = raw
	}
	return k.repo.PutFiles(ctx, repo, branch, files, commitMessage)
}

// frontFiles are the frontend's files of the project's domains where they
// differ from the repository's: domains.json and the apps.js that reads it,
// for a project of several apps, which tells them apart by the address it is
// asked at, or one whose repository has domains.json already. A project of
// one app needs neither: every address is its main app's.
func (k *Keeper) frontFiles(ctx context.Context, pr store.Project, of map[string]string) (map[string][]byte, error) {
	repo, branch := pr.RepoFullName, k.cfg.Branch
	files := map[string][]byte{}
	have, err := k.repo.File(ctx, repo, branch, template.DomainsJSONFile)
	switch {
	case err != nil && !notFound(err):
		return nil, fmt.Errorf("read %s: %w", template.DomainsJSONFile, err)
	case err != nil && len(pr.Apps) == 0:
		return files, nil
	}
	if want := template.DomainsJSON(of); !bytes.Equal(have, want) {
		files[template.DomainsJSONFile] = want
	}
	js, err := k.repo.File(ctx, repo, branch, template.AppsJSFile)
	switch {
	case err != nil && !notFound(err):
		return nil, fmt.Errorf("read %s: %w", template.AppsJSFile, err)
	case !bytes.Equal(js, template.AppsJS()):
		files[template.AppsJSFile] = template.AppsJS()
	}
	return files, nil
}

// notFound says GitHub answered 404: the file is not on the branch.
func notFound(err error) bool {
	var s interface{ HTTPStatus() int }
	return errors.As(err, &s) && s.HTTPStatus() == 404
}

// resolvesTo reads what a domain resolves to from Inframan's words of its DNS.
var resolvesTo = regexp.MustCompile(`resolves to (.+?), but expected`)

// dnsWords says, for the domain's owner, why Inframan does not take the
// domain yet: its DNS points nowhere, or elsewhere.
func dnsWords(domain, detail string) string {
	lower := strings.ToLower(detail)
	if m := resolvesTo.FindStringSubmatch(detail); m != nil {
		return fmt.Sprintf("%s points at %s, not at RAK yet. Set its record to the one below; a change can take up to an hour to be seen.",
			domain, cut(strings.TrimSpace(m[1]), 120))
	}
	if strings.Contains(lower, "could not resolve") || detail == "" {
		return fmt.Sprintf("RAK cannot find %s in DNS yet. Add the record below at your domain's provider; it can take up to an hour to be seen.", domain)
	}
	return fmt.Sprintf("%s does not point at RAK yet (%s).", domain, cut(detail, 200))
}

// certWords says, for the domain's owner, why its certificate could not be
// issued; "" for a domain that did not fail.
func certWords(domain string, dom inframan.Domain) string {
	if dom.Status != inframan.DomainFailed {
		return ""
	}
	why := strings.TrimSpace(dom.Error)
	if why == "" {
		return fmt.Sprintf("Its certificate could not be issued. Check that %s points at RAK alone (no other A or AAAA record), then try again.", domain)
	}
	return fmt.Sprintf("Its certificate could not be issued (%s). Check that %s points at RAK alone (no other A or AAAA record), then try again.",
		cut(why, 200), domain)
}

// cut is s at most n characters, an ellipsis where it was cut.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// Sorted are domains in the order they are shown: their apps' (the main
// app's first), then as they were added.
func Sorted(list []store.AppDomain, apps []store.App) []store.AppDomain {
	at := map[string]int{"": 0}
	for i, a := range apps {
		at[a.Name] = i + 1
	}
	out := append([]store.AppDomain(nil), list...)
	sort.SliceStable(out, func(i, j int) bool { return at[out[i].App] < at[out[j].App] })
	return out
}
