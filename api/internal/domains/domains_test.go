package domains_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/api/internal/domains"
	"github.com/og-inframan/rak/api/internal/domains/domainsfake"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// testStore is the Postgres store on a database of the test's own, on the
// server RAK_TEST_DATABASE_URL names; without it the test is skipped.
func testStore(t *testing.T) *store.Postgres {
	t.Helper()
	base := os.Getenv("RAK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RAK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("rak_domainstest_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(base)
	u.Path = "/" + name
	st, err := store.OpenPostgres(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		st.Close()
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	return st
}

// clock is a test's time, moved on by hand.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

const infra = "infra-prod"

// rig is a keeper over a database of the test's own, with Inframan and the
// repositories in memory.
type rig struct {
	t     *testing.T
	st    *store.Postgres
	infra *domainsfake.Inframan
	repo  *domainsfake.Repo
	clock *clock
	k     *domains.Keeper
}

func newRig(t *testing.T) *rig {
	t.Helper()
	st := testStore(t)
	// The database's clock is the one a domain's created_at is read from:
	// the test's starts there.
	c := &clock{t: time.Now()}
	inf := domainsfake.NewInframan(c.now, "34.100.1.2")
	repo := domainsfake.NewRepo()
	k := domains.New(domains.Config{InfrastructureID: infra, Reserved: []string{"rak.inframan.live"}, Now: c.now}, st, inf, repo)
	return &rig{t: t, st: st, infra: inf, repo: repo, clock: c, k: k}
}

// liveProject is a live project whose repository has the template's
// inframan.yaml, with apps besides its main one where given.
func (r *rig) liveProject(email, name string, apps ...store.App) store.Project {
	r.t.Helper()
	ctx := context.Background()
	u, err := r.st.UpsertGoogleUser(ctx, email, "Someone", "sub-"+email)
	if err != nil {
		r.t.Fatal(err)
	}
	pr, err := r.st.CreateProject(ctx, u.ID, name)
	if err != nil {
		r.t.Fatal(err)
	}
	pr.Status, pr.LiveURL, pr.RepoFullName, pr.AppID = store.ProjectLive, "https://web-"+pr.Slug+".prod.example", "rak-apps/"+pr.Slug, "app-"+pr.Slug
	if err := r.st.UpdateProject(ctx, pr); err != nil {
		r.t.Fatal(err)
	}
	if len(apps) > 0 {
		sp, err := r.st.ProposeSpec(ctx, pr.ID, store.SpecWebApp, name, "s", "# "+name, []store.Step{{Title: "a", Description: "b"}})
		if err != nil {
			r.t.Fatal(err)
		}
		if _, err := r.st.SetSpecApps(ctx, sp.ID, apps); err != nil {
			r.t.Fatal(err)
		}
		if _, err := r.st.AcceptSpec(ctx, sp.ID); err != nil {
			r.t.Fatal(err)
		}
	}
	files, err := template.Render(pr.Slug, template.Vars{template.VarKitURL: "https://kit.example", template.VarKitKey: "rkp_key",
		template.VarRAKOrigin: "https://rak.example"})
	if err != nil {
		r.t.Fatal(err)
	}
	r.repo.Put(pr.RepoFullName, "main", "inframan.yaml", files["inframan.yaml"])
	r.repo.Put(pr.RepoFullName, "main", template.AppsJSFile, files[template.AppsJSFile])
	pr, err = r.st.Project(ctx, pr.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return pr
}

// webDomains are the domains the project's inframan.yaml gives web, as the
// line RAK writes says them.
func (r *rig) webDomains(pr store.Project) string {
	r.t.Helper()
	file := string(r.repo.Read(pr.RepoFullName, "main", "inframan.yaml"))
	for _, line := range strings.Split(file, "\n") {
		if l := strings.TrimSpace(line); strings.HasPrefix(l, template.DomainsKey+": ") {
			l = strings.TrimPrefix(l, template.DomainsKey+": ")
			if i := strings.Index(l, "#"); i >= 0 {
				l = strings.TrimSpace(l[:i])
			}
			return l
		}
	}
	return ""
}

func (r *rig) shown(pr store.Project) []store.AppDomain {
	r.t.Helper()
	list, err := r.k.Shown(context.Background(), pr.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return list
}

// later is a look's time after the last: past every wait between looks.
func (r *rig) later() { r.clock.advance(time.Minute) }

// The way of a domain from its owner's adding it to its being served: waiting
// for its DNS, Inframan issuing its certificate, written into the app's
// web service once it is active, and live once a release of that commit is
// out; never live before.
func TestADomainIsAddedIssuedWrittenAndLive(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	pr := r.liveProject("asha@example.com", "Bakery")

	d, err := r.k.Add(ctx, pr, "", " https://Bakery.Example.com/ ")
	if err != nil {
		t.Fatal(err)
	}
	if d.Domain != "bakery.example.com" || d.State != store.DomainDNS || !strings.Contains(d.Error, "cannot find bakery.example.com in DNS") {
		t.Fatalf("added before its DNS is set: %+v", d)
	}
	if r.infra.Has("bakery.example.com") {
		t.Fatal("Inframan has a domain whose DNS points elsewhere")
	}
	// Asked again at once: not asked of Inframan again.
	calls := len(r.infra.Calls())
	if _, err := r.k.Check(ctx, pr, d.ID); err != nil || len(r.infra.Calls()) != calls {
		t.Fatalf("checked again at once: %v, %v", err, r.infra.Calls())
	}

	r.infra.Point("bakery.example.com")
	r.later()
	got, err := r.k.Check(ctx, pr, d.ID)
	if err != nil || got.State != store.DomainIssuing || got.InframanID == "" || got.Error != "" {
		t.Fatalf("its DNS set: %+v %v", got, err)
	}
	r.later()
	if list := r.shown(pr); len(list) != 1 || list[0].State != store.DomainIssuing {
		t.Fatalf("while its certificate is issued: %+v", list)
	}
	if r.webDomains(pr) != "" || len(r.repo.Commits()) != 0 {
		t.Fatal("written into the app before its certificate was issued")
	}

	r.infra.Issue("bakery.example.com")
	r.later()
	list := r.shown(pr)
	if len(list) != 1 || list[0].State != store.DomainConnecting || list[0].CommitSHA == "" {
		t.Fatalf("issued: %+v", list)
	}
	if got := r.webDomains(pr); got != "[bakery.example.com]" {
		t.Fatalf("web's domains are %q", got)
	}
	commits := r.repo.Commits()
	if len(commits) != 1 || commits[0].Message != "RAK: the app's own domains" || len(commits[0].Files) != 1 {
		t.Fatalf("the commits: %+v", commits)
	}
	if r.repo.Read(pr.RepoFullName, "main", template.DomainsJSONFile) != nil {
		t.Fatal("a project of one app was given a domains.json")
	}

	// Its release runs, then fails: not live, and why is said.
	sha := list[0].CommitSHA
	r.infra.Release(pr.AppID, sha[:7], "running", "")
	r.later()
	if list := r.shown(pr); list[0].State != store.DomainConnecting || list[0].Error != "" {
		t.Fatalf("while it is released: %+v", list[0])
	}
	r.infra.Release(pr.AppID, sha[:7], "failed", "web: the build failed")
	r.later()
	if list := r.shown(pr); list[0].State != store.DomainConnecting || !strings.Contains(list[0].Error, "web: the build failed") {
		t.Fatalf("its release failed: %+v", list[0])
	}
	// The app's next release serves it: live.
	r.infra.Release(pr.AppID, "fedcba9", "succeeded", "")
	r.later()
	if list := r.shown(pr); list[0].State != store.DomainLive || list[0].LiveAt == nil || list[0].Error != "" {
		t.Fatalf("released: %+v", list[0])
	}
	// Live, it is looked at no more.
	calls = len(r.infra.Calls())
	r.later()
	r.shown(pr)
	r.k.Sweep(ctx)
	if len(r.infra.Calls()) != calls {
		t.Fatalf("a live domain was asked after: %v", r.infra.Calls()[calls:])
	}
}

// A domain of another of the project's apps is web's too, and domains.json
// says which app it is of, with the apps.js that reads it.
func TestADomainOfAnotherAppSaysWhichAppItIs(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	pr := r.liveProject("ravi@example.com", "Shop", store.App{Name: "partner", Title: "Partner app", For: "Shopkeepers."})
	r.repo.Put(pr.RepoFullName, "main", template.AppsJSFile, []byte("// apps.js of before\n"))
	for _, c := range []struct{ app, domain string }{{"", "shop.example.com"}, {"partner", "partners.example.com"}} {
		r.infra.Point(c.domain)
		d, err := r.k.Add(ctx, pr, c.app, c.domain)
		if err != nil || d.State != store.DomainIssuing {
			t.Fatalf("%s: %+v %v", c.domain, d, err)
		}
		r.infra.Issue(c.domain)
	}
	r.later()
	list := r.shown(pr)
	if len(list) != 2 || list[0].App != "" || list[1].App != "partner" {
		t.Fatalf("the domains: %+v", list)
	}
	for _, d := range list {
		if d.State != store.DomainConnecting {
			t.Fatalf("issued: %+v", d)
		}
	}
	if got := r.webDomains(pr); got != "[shop.example.com, partners.example.com]" {
		t.Fatalf("web's domains are %q", got)
	}
	want := string(template.DomainsJSON(map[string]string{"shop.example.com": "", "partners.example.com": "partner"}))
	if got := string(r.repo.Read(pr.RepoFullName, "main", template.DomainsJSONFile)); got != want {
		t.Fatalf("domains.json is %s", got)
	}
	if got := r.repo.Read(pr.RepoFullName, "main", template.AppsJSFile); string(got) != string(template.AppsJS()) {
		t.Fatal("apps.js is not the template's, which reads domains.json")
	}
	if _, err := r.k.Add(ctx, pr, "rider", "riders.example.com"); !isRefusal(err, "no_such_app") {
		t.Fatalf("an app the project has not: %v", err)
	}
}

func isRefusal(err error, code string) bool {
	var ref *domains.Refusal
	return errors.As(err, &ref) && ref.Code == code
}

// What is no domain of the owner's, or cannot be added now, is refused with
// words for its owner, and nothing is asked of Inframan.
func TestWhatCannotBeAddedIsRefused(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	pr := r.liveProject("meera@example.com", "Cafe")
	for typed, code := range map[string]string{
		"":                              "bad_domain",
		"cafe":                          "bad_domain",
		"https://cafe.example.com/menu": "bad_domain",
		"*.example.com":                 "bad_domain",
		"10.0.0.1":                      "bad_domain",
		"cafe.inframan.live":            "bad_domain",
		"web-cafe.prod.inframan.cloud":  "bad_domain",
		"rak.inframan.live":             "bad_domain",
		"cafe.local":                    "bad_domain",
		"café.example.com":              "bad_domain",
		"-cafe.example.com":             "bad_domain",
		"cafe..example.com":             "bad_domain",
	} {
		if _, err := r.k.Add(ctx, pr, "", typed); !isRefusal(err, code) {
			t.Errorf("%q: %v, want %s", typed, err, code)
		}
	}
	notLive := pr
	notLive.Status, notLive.LiveURL = store.ProjectBuilding, ""
	if _, err := r.k.Add(ctx, notLive, "", "cafe.example.com"); !isRefusal(err, "not_live") {
		t.Errorf("a project not live: %v", err)
	}
	for _, d := range []string{"cafe.example.com", "www.cafe.example.com", "menu.example.com"} {
		if _, err := r.k.Add(ctx, pr, "", d); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.k.Add(ctx, pr, "", "fourth.example.com"); !isRefusal(err, "too_many_domains") {
		t.Errorf("a fourth domain: %v", err)
	}
	if _, err := r.k.Add(ctx, pr, "", "CAFE.example.com"); !isRefusal(err, "domain_added") {
		t.Errorf("one of the project's again: %v", err)
	}
	other := r.liveProject("other@example.com", "Other")
	if _, err := r.k.Add(ctx, other, "", "cafe.example.com"); !isRefusal(err, "domain_taken") {
		t.Errorf("another project's: %v", err)
	}
	if _, err := r.k.Check(ctx, other, r.shown(pr)[0].ID); !isRefusal(err, "not_found") {
		t.Errorf("another project's domain checked: %v", err)
	}
	for _, c := range r.infra.Calls() {
		if !strings.HasPrefix(c, "add ") {
			t.Errorf("asked of Inframan: %s", c)
		}
	}
}

// Inframan has a domain already as RAK adds it: RAK's own, where Inframan
// added it once RAK asked (an answer lost), is taken on; another's fails,
// saying so.
func TestADomainInframanHasAlready(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	pr := r.liveProject("dev@example.com", "Studio")
	r.infra.Register("old.example.com", r.clock.now().Add(-24*time.Hour))
	d, err := r.k.Add(ctx, pr, "", "old.example.com")
	if err != nil || d.State != store.DomainFailed || !strings.Contains(d.Error, "another app's on Inframan") {
		t.Fatalf("another's: %+v %v", d, err)
	}
	// Lost: added on Inframan as RAK asked, its answer never read.
	d, err = r.k.Add(ctx, pr, "", "lost.example.com")
	if err != nil {
		t.Fatal(err)
	}
	r.infra.Register("lost.example.com", r.clock.now())
	r.later()
	got, err := r.k.Check(ctx, pr, d.ID)
	if err != nil || got.State != store.DomainConnecting || got.InframanID == "" {
		t.Fatalf("RAK's own, taken on: %+v %v", got, err)
	}
}

// A certificate that could not be issued fails, saying why; its owner mends
// its DNS and tries again, and Inframan issues it.
func TestAFailedCertificateIsTriedAgain(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	pr := r.liveProject("kiran@example.com", "Gym")
	r.infra.Point("gym.example.com")
	d, err := r.k.Add(ctx, pr, "", "gym.example.com")
	if err != nil {
		t.Fatal(err)
	}
	r.infra.Fail("gym.example.com", "the ACME challenge timed out")
	r.later()
	if got := r.shown(pr)[0]; got.State != store.DomainFailed || !strings.Contains(got.Error, "the ACME challenge timed out") {
		t.Fatalf("failed: %+v", got)
	}
	// Failed, it is not tried again by itself.
	calls := len(r.infra.Calls())
	r.later()
	r.k.Sweep(ctx)
	if len(r.infra.Calls()) != calls {
		t.Fatalf("a failed domain was tried again by itself: %v", r.infra.Calls()[calls:])
	}
	got, err := r.k.Retry(ctx, pr, d.ID)
	if err != nil || got.State != store.DomainIssuing || got.Error != "" {
		t.Fatalf("tried again: %+v %v", got, err)
	}
	r.infra.Issue("gym.example.com")
	r.later()
	if got := r.shown(pr)[0]; got.State != store.DomainConnecting {
		t.Fatalf("issued: %+v", got)
	}
}

// Removing a domain takes it out of the app's file first, then off
// Inframan, and RAK forgets it. Where Inframan lets a person alone take it
// off, it is out of the app and kept for RAK's staff, not shown to its
// owner; forgotten once Inframan has it no more.
func TestRemovingADomainTakesItOutOfTheAppThenOffInframan(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	pr := r.liveProject("neha@example.com", "Salon")
	for _, dom := range []string{"salon.example.com", "www.salon.example.com"} {
		r.infra.Point(dom)
		if _, err := r.k.Add(ctx, pr, "", dom); err != nil {
			t.Fatal(err)
		}
		r.infra.Issue(dom)
	}
	r.later()
	list := r.shown(pr)
	if got := r.webDomains(pr); got != "[salon.example.com, www.salon.example.com]" || len(list) != 2 {
		t.Fatalf("both written: %q %+v", got, list)
	}

	// Inframan takes it off: forgotten.
	if err := r.k.Remove(ctx, pr, list[1].ID); err != nil {
		t.Fatal(err)
	}
	if got := r.webDomains(pr); got != "[salon.example.com]" {
		t.Fatalf("removed, web's domains are %q", got)
	}
	if r.infra.Has("www.salon.example.com") {
		t.Fatal("Inframan still has the domain removed")
	}
	if _, err := r.st.AppDomain(ctx, list[1].ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("removed, RAK still has it: %v", err)
	}

	// Inframan lets a person alone take it off: detached.
	r.infra.HumanOnly = true
	if err := r.k.Remove(ctx, pr, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := r.webDomains(pr); got != "" {
		t.Fatalf("removed, web's domains are %q", got)
	}
	kept, err := r.st.AppDomain(ctx, list[0].ID)
	if err != nil || kept.State != store.DomainDetached {
		t.Fatalf("detached: %+v %v", kept, err)
	}
	if shown := r.shown(pr); len(shown) != 0 {
		t.Fatalf("its owner sees %+v", shown)
	}
	if _, err := r.k.Check(ctx, pr, kept.ID); !isRefusal(err, "not_found") {
		t.Fatalf("a detached domain checked: %v", err)
	}
	if err := r.k.Forget(ctx, kept.ID); !isRefusal(err, "on_inframan") {
		t.Fatalf("forgotten while Inframan has it: %v", err)
	}
	// Another project cannot take it while Inframan has it, its owner can.
	other := r.liveProject("rival@example.com", "Rival")
	if _, err := r.k.Add(ctx, other, "", "salon.example.com"); !isRefusal(err, "domain_taken") {
		t.Fatalf("another project takes a detached domain: %v", err)
	}
	back, err := r.k.Add(ctx, pr, "", "salon.example.com")
	if err != nil || back.ID != kept.ID {
		t.Fatalf("its owner adds it again: %+v %v", back, err)
	}
	if back.State != store.DomainConnecting {
		t.Fatalf("added again, Inframan has its certificate: %+v", back)
	}
	r.later()
	r.shown(pr)
	if got := r.webDomains(pr); got != "[salon.example.com]" {
		t.Fatalf("added again, web's domains are %q", got)
	}
	if err := r.k.Remove(ctx, pr, back.ID); err != nil {
		t.Fatal(err)
	}
	r.infra.Forget("salon.example.com")
	if err := r.k.Forget(ctx, back.ID); err != nil {
		t.Fatalf("forgotten once Inframan has it no more: %v", err)
	}
	if _, err := r.k.Add(ctx, other, "", "salon.example.com"); err != nil {
		t.Fatalf("forgotten, another project adds it: %v", err)
	}
}

// A domain removed before Inframan had it is forgotten at once.
func TestADomainRemovedBeforeInframanHadItIsForgotten(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	pr := r.liveProject("raj@example.com", "Clinic")
	d, err := r.k.Add(ctx, pr, "", "clinic.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.k.Remove(ctx, pr, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.AppDomain(ctx, d.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("still kept: %v", err)
	}
	if len(r.repo.Commits()) != 0 {
		t.Fatal("a commit for a domain never in the app")
	}
}

// Inframan that does not answer leaves the domain where it was, saying RAK
// tries again; the keeper's own round moves it along once Inframan answers.
func TestInframanNotAnswering(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	pr := r.liveProject("sam@example.com", "Bikes")
	r.infra.Point("bikes.example.com")
	r.infra.Down = true
	d, err := r.k.Add(ctx, pr, "", "bikes.example.com")
	if err != nil || d.State != store.DomainDNS || !strings.Contains(d.Error, "could not reach Inframan") {
		t.Fatalf("Inframan down: %+v %v", d, err)
	}
	if _, err := r.k.Target(ctx); err == nil {
		t.Fatal("a target read from an Inframan that does not answer")
	}
	r.infra.Down = false
	r.later()
	r.k.Sweep(ctx)
	got, err := r.st.AppDomain(ctx, d.ID)
	if err != nil || got.State != store.DomainIssuing || got.Error != "" {
		t.Fatalf("Inframan back: %+v %v", got, err)
	}
	tgt, err := r.k.Target(ctx)
	if err != nil || len(tgt.Addresses) != 1 || tgt.Addresses[0] != "34.100.1.2" {
		t.Fatalf("the target: %+v %v", tgt, err)
	}
	// Read once, it stands while Inframan does not answer.
	r.infra.Down = true
	r.clock.advance(10 * time.Minute)
	if tgt, err := r.k.Target(ctx); err != nil || len(tgt.Addresses) != 1 {
		t.Fatalf("kept: %+v %v", tgt, err)
	}
}

// Two replicas looking at once: one asks Inframan.
func TestOneLookAtATime(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	pr := r.liveProject("two@example.com", "Twins")
	d, err := r.k.Add(ctx, pr, "", "twins.example.com")
	if err != nil {
		t.Fatal(err)
	}
	r.infra.Point("twins.example.com")
	r.later()
	before := len(r.infra.Calls())
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = r.k.Check(ctx, pr, d.ID)
		}()
	}
	wg.Wait()
	adds := 0
	for _, c := range r.infra.Calls()[before:] {
		if strings.HasPrefix(c, "add ") {
			adds++
		}
	}
	if adds != 1 {
		t.Fatalf("%d adds of one domain at once: %v", adds, r.infra.Calls()[before:])
	}
}
