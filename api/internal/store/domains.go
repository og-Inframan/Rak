package store

import (
	"context"
	"errors"
	"time"
)

// A customer's own domains (migration 0034): each of a project's apps may be
// served at domains its owner has, beside its automatic address. A domain is
// one app's, kept from the moment its owner adds it until RAK has taken it
// out of the app and off Inframan (internal/domains is what moves it along).
//
// AppDomains is not part of Store, as AndroidApps is not: the stores only
// for tests of other things need none of it. Postgres has it.
type AppDomains interface {
	// AddAppDomain keeps domain as the project's app's ("" its main app), in
	// state DomainDNS, where no app has it: one the same project took off its
	// app but Inframan still holds (DomainDetached) is the app's again, in
	// DomainIssuing where Inframan has it, its commit cleared. One the
	// project has already is ErrDomainAdded, another project's
	// ErrDomainTaken, an app the project has not ErrNotFound, and an app that
	// has max domains already ErrTooManyDomains.
	AddAppDomain(ctx context.Context, projectID, app, domain string, max int) (AppDomain, error)
	// AppDomain is the domain of ID id; ErrNotFound where there is none.
	AppDomain(ctx context.Context, id string) (AppDomain, error)
	// AppDomainsOf are the project's domains, oldest first.
	AppDomainsOf(ctx context.Context, projectID string) ([]AppDomain, error)
	// AppDomainsIn are every project's domains in one of states, oldest
	// first, at most limit.
	AppDomainsIn(ctx context.Context, states []DomainState, limit int) ([]AppDomain, error)
	// DueAppDomains are domains in one of states last looked at before
	// before (or never), the longest unlooked first, at most limit.
	DueAppDomains(ctx context.Context, states []DomainState, before time.Time, limit int) ([]AppDomain, error)
	// ClaimAppDomain marks the domain looked at at now, where it was last
	// looked at before before (or never) and is still in state: so of the
	// replicas that look at once, one does. ok false where another did, or
	// its state is another now.
	ClaimAppDomain(ctx context.Context, id string, state DomainState, before, now time.Time) (d AppDomain, ok bool, err error)
	// UpdateAppDomain writes d's state, Inframan ID, error, commit, LiveAt
	// and CheckedAt (nil makes it due at once), where the domain is still in
	// state from: false where it is not (its owner removed it meanwhile), and
	// nothing is written.
	UpdateAppDomain(ctx context.Context, d AppDomain, from DomainState) (AppDomain, bool, error)
	// SetAppDomainsCommit keeps sha as the commit that wrote the project's
	// domains in states into its app's inframan.yaml, at at.
	SetAppDomainsCommit(ctx context.Context, projectID string, states []DomainState, sha string, at time.Time) error
	// DeleteAppDomain forgets the domain; ErrNotFound where there is none.
	DeleteAppDomain(ctx context.Context, id string) error
}

// DomainState is where a domain is on its way to being served.
type DomainState string

const (
	// DomainDNS waits for its owner's DNS record: Inframan adds a domain only
	// once it points at the infrastructure's ingress.
	DomainDNS DomainState = "dns"
	// DomainIssuing is on Inframan, which issues its certificate.
	DomainIssuing DomainState = "issuing"
	// DomainConnecting has its certificate: RAK writes it into the app's
	// web service, and the release of that commit serves it.
	DomainConnecting DomainState = "connecting"
	// DomainLive is served.
	DomainLive DomainState = "live"
	// DomainFailed is one Inframan could not issue a certificate for.
	DomainFailed DomainState = "failed"
	// DomainRemoving is one its owner took away: RAK takes it out of the
	// app's inframan.yaml, then off Inframan.
	DomainRemoving DomainState = "removing"
	// DomainDetached is out of the app, but Inframan still holds it: RAK's
	// staff remove it there, and then RAK forgets it.
	DomainDetached DomainState = "detached"
)

// InApp says a domain in the state is in the app's inframan.yaml, or is to
// be: its certificate issued, and not taken away.
func (s DomainState) InApp() bool { return s == DomainConnecting || s == DomainLive }

// Errors of AddAppDomain.
var (
	ErrDomainAdded    = errors.New("store: the project has the domain already")
	ErrDomainTaken    = errors.New("store: another project has the domain")
	ErrTooManyDomains = errors.New("store: the app has as many domains as it may")
)

// AppDomain is a domain of one of a project's apps.
type AppDomain struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	// App is the project's app it serves: "" for its main app.
	App    string      `json:"app"`
	Domain string      `json:"domain"`
	State  DomainState `json:"state"`
	// InframanID is Inframan's ID of it, "" before it is added there.
	InframanID string `json:"inframan_id,omitempty"`
	// Error is what went wrong last, in words for its owner.
	Error string `json:"error,omitempty"`
	// CommitSHA is the commit that wrote it into the app's inframan.yaml,
	// and CommittedAt when.
	CommitSHA   string     `json:"commit_sha,omitempty"`
	CommittedAt *time.Time `json:"committed_at,omitempty"`
	CheckedAt   *time.Time `json:"checked_at,omitempty"`
	LiveAt      *time.Time `json:"live_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}
