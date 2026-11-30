package web

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/domains"
	"github.com/og-inframan/rak/api/internal/domains/domainsfake"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// domainsRig is the web API with its own domains kept over Inframan and the
// repositories in memory.
type domainsRig struct {
	*rig
	infra *domainsfake.Inframan
	repo  *domainsfake.Repo
	clock *accountClock
}

func newDomainsRig(t *testing.T, keeper bool) *domainsRig {
	t.Helper()
	pg := testStore(t)
	clock := &accountClock{t: time.Now()}
	inf := domainsfake.NewInframan(clock.now, "34.100.1.2")
	repo := domainsfake.NewRepo()
	cfg := Config{AdminEmails: []string{"boss@rak.example"}, Now: clock.now, Logger: slog.New(slog.NewTextHandler(&syncBuffer{}, nil)),
		Heartbeat: 20 * time.Millisecond, CardPoll: 10 * time.Millisecond}
	if keeper {
		cfg.Domains = domains.New(domains.Config{InfrastructureID: "infra-prod", Now: clock.now}, pg, inf, repo)
	}
	au := auth.New(auth.Config{PublicURL: "https://rak.example", DevLogin: true}, pg)
	srv := httptest.NewTLSServer(New(cfg, pg, &fakePlanner{}, au))
	t.Cleanup(srv.Close)
	return &domainsRig{rig: &rig{t: t, store: pg, pg: pg, planner: &fakePlanner{}, srv: srv}, infra: inf, repo: repo, clock: clock}
}

// liveProject is one of the customer's projects, live, with its repository
// as the template renders it.
func (r *domainsRig) liveProject(c *customer, name string) store.Project {
	r.t.Helper()
	ctx := context.Background()
	pr := must(r.pg.CreateProject(ctx, c.user.ID, name))
	pr.Status, pr.LiveURL, pr.RepoFullName, pr.AppID = store.ProjectLive, "https://web-"+pr.Slug+".prod.example", "rak-apps/"+pr.Slug, "app-"+pr.Slug
	must0(r.t, r.pg.UpdateProject(ctx, pr))
	files, err := template.Render(pr.Slug, template.Vars{template.VarKitURL: "https://kit.example", template.VarKitKey: "rkp_x",
		template.VarRAKOrigin: "https://rak.example"})
	if err != nil {
		r.t.Fatal(err)
	}
	r.repo.Put(pr.RepoFullName, "main", "inframan.yaml", files["inframan.yaml"])
	return pr
}

type domainsAnswer struct {
	Domains domainsView `json:"domains"`
	Domain  domainView  `json:"domain"`
	All     []domainView
}

func (c *customer) domains(projectID string) domainsView {
	c.rig.t.Helper()
	var out domainsAnswer
	if status := c.do("GET", "/api/projects/"+projectID+"/domains", nil, &out); status != 200 {
		c.rig.t.Fatalf("the domains: %d", status)
	}
	return out.Domains
}

// A Free app's card is locked, naming the plan that has own domains, and an
// add is refused with it; on Go Live the owner adds one, sees the record to
// set, and follows it until it is live.
func TestAnOwnDomainOnTheProjectsPage(t *testing.T) {
	r := newDomainsRig(t, true)
	asha := r.customer("asha@example.com")
	pr := r.liveProject(asha, "Bakery")
	path := "/api/projects/" + pr.ID + "/domains"

	card := asha.domains(pr.ID)
	if card.Available || card.Reason != domainsPlan || card.Plan != plans.GoLive || card.PlanName != "Go Live" || card.Record != nil {
		t.Fatalf("a Free app's card: %+v", card)
	}
	var refusal map[string]any
	if status := asha.do("POST", path, map[string]string{"domain": "bakery.example.com"}, &refusal); status != 402 ||
		refusal["code"] != "plan" || refusal["plan"] != "go_live" || refusal["upgrade"] != true {
		t.Fatalf("a Free app's add: %d %v", status, refusal)
	}

	asha.onPlan(plans.GoLive)
	card = asha.domains(pr.ID)
	if !card.Available || card.Record == nil || card.Record.Type != "A" || strings.Join(card.Record.Values, ",") != "34.100.1.2" ||
		card.MaxPerApp != 3 || len(card.Apps) != 1 || card.Apps[0].Title != "Bakery" {
		t.Fatalf("a Go Live app's card: %+v", card)
	}
	if status, code := asha.refused("POST", path, map[string]string{"domain": "bakery.inframan.live"}); status != 400 || code != "bad_domain" {
		t.Fatalf("RAK's own: %d %s", status, code)
	}
	var added domainsAnswer
	if status := asha.do("POST", path, map[string]string{"domain": "bakery.example.com"}, &added); status != 201 {
		t.Fatalf("added: %d", status)
	}
	d := added.Domain
	if d.Domain != "bakery.example.com" || d.State != "dns" || d.URL != "https://bakery.example.com" || len(added.Domains.Domains) != 1 {
		t.Fatalf("added before its DNS: %+v", added)
	}
	if status, code := asha.refused("POST", path, map[string]string{"domain": "Bakery.Example.com"}); status != 409 || code != "domain_added" {
		t.Fatalf("added twice: %d %s", status, code)
	}

	r.infra.Point("bakery.example.com")
	r.clock.add(time.Minute)
	var checked domainsAnswer
	if status := asha.do("POST", path+"/"+d.ID+"/check", nil, &checked); status != 200 || checked.Domains.Domains[0].State != "issuing" {
		t.Fatalf("checked once its DNS is set: %d %+v", status, checked.Domains.Domains)
	}
	r.infra.Issue("bakery.example.com")
	r.clock.add(time.Minute)
	card = asha.domains(pr.ID)
	if card.Domains[0].State != "connecting" {
		t.Fatalf("issued: %+v", card.Domains[0])
	}
	if file := string(r.repo.Read(pr.RepoFullName, "main", "inframan.yaml")); !strings.Contains(file, "domains: [bakery.example.com]") {
		t.Fatalf("not written into the app:\n%s", file)
	}
	commits := r.repo.Commits()
	r.infra.Release(pr.AppID, commits[len(commits)-1].SHA[:7], "succeeded", "")
	r.clock.add(time.Minute)
	if card = asha.domains(pr.ID); card.Domains[0].State != "live" || card.Domains[0].LiveAt == nil {
		t.Fatalf("released: %+v", card.Domains[0])
	}

	// Another's project: not there.
	ravi := r.customer("ravi@example.com")
	if status, _ := ravi.refused("GET", path, nil); status != 404 {
		t.Fatalf("another's project: %d", status)
	}
	if status, _ := ravi.refused("DELETE", path+"/"+d.ID, nil); status != 404 {
		t.Fatalf("another's domain removed: %d", status)
	}

	// The plan lowered, the domain is kept, and no more are added.
	asha.onPlan(plans.Free)
	card = asha.domains(pr.ID)
	if card.Available || card.Reason != domainsPlan || len(card.Domains) != 1 || card.Record == nil {
		t.Fatalf("the plan lowered: %+v", card)
	}
	if status, code := asha.refused("POST", path, map[string]string{"domain": "www.bakery.example.com"}); status != 402 || code != "plan" {
		t.Fatalf("the plan lowered, an add: %d %s", status, code)
	}

	// Removed: out of the app, and, Inframan letting a person alone take it
	// off, left for RAK's staff, who see it.
	r.infra.HumanOnly = true
	var removed domainsAnswer
	if status := asha.do("DELETE", path+"/"+d.ID, nil, &removed); status != 200 || len(removed.Domains.Domains) != 0 {
		t.Fatalf("removed: %d %+v", status, removed.Domains.Domains)
	}
	if file := string(r.repo.Read(pr.RepoFullName, "main", "inframan.yaml")); strings.Contains(file, "bakery.example.com") {
		t.Fatalf("removed, still in the app:\n%s", file)
	}
	boss := r.customer("boss@rak.example")
	var admin domainsAnswer
	if status := boss.do("GET", "/api/admin/projects/"+pr.ID+"/domains", nil, &admin); status != 200 ||
		len(admin.All) != 1 || admin.All[0].State != "detached" || !admin.Domains.Available {
		t.Fatalf("an admin's view: %d %+v", status, admin)
	}
	var all struct{ Domains []domainView }
	if status := boss.do("GET", "/api/admin/domains?state=detached", nil, &all); status != 200 || len(all.Domains) != 1 ||
		all.Domains[0].ProjectName != "Bakery" || all.Domains[0].ProjectSlug != pr.Slug {
		t.Fatalf("the detached domains: %d %+v", status, all)
	}
	if status, code := boss.refused("POST", "/api/admin/domains/"+d.ID+"/forget", nil); status != 409 || code != "on_inframan" {
		t.Fatalf("forgotten while Inframan has it: %d %s", status, code)
	}
	r.infra.Forget("bakery.example.com")
	if status := boss.do("POST", "/api/admin/domains/"+d.ID+"/forget", nil, nil); status != 200 {
		t.Fatalf("forgotten: %d", status)
	}
	if status, _ := asha.refused("GET", "/api/admin/domains", nil); status != 404 {
		t.Fatalf("a customer in the admin: %d", status)
	}
}

// A project of several apps adds a domain to each; one not live says so,
// and where own domains are not set up the card says that.
func TestOwnDomainsOfEachAppAndWhereNotSetUp(t *testing.T) {
	r := newDomainsRig(t, true)
	c := r.customer("meera@example.com")
	c.onPlan(plans.Pro)
	pr := r.liveProject(c, "Shop")
	ctx := context.Background()
	sp := must(r.pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Shop", "s", "m", []store.Step{{Title: "a", Description: "b"}}))
	must(r.pg.SetSpecApps(ctx, sp.ID, []store.App{{Name: "partner", Title: "Partner app", For: "Shopkeepers."}}))
	must(r.pg.AcceptSpec(ctx, sp.ID))
	path := "/api/projects/" + pr.ID + "/domains"
	card := c.domains(pr.ID)
	if len(card.Apps) != 2 || card.Apps[1].Name != "partner" || card.Apps[1].Title != "Partner app" {
		t.Fatalf("the apps: %+v", card.Apps)
	}
	var added domainsAnswer
	if status := c.do("POST", path, map[string]string{"app": "partner", "domain": "partners.example.com"}, &added); status != 201 ||
		added.Domain.App != "partner" {
		t.Fatalf("the partner app's: %d %+v", status, added.Domain)
	}
	if status, code := c.refused("POST", path, map[string]string{"app": "rider", "domain": "riders.example.com"}); status != 404 || code != "no_such_app" {
		t.Fatalf("an app the project has not: %d %s", status, code)
	}
	building := must(r.pg.CreateProject(ctx, c.user.ID, "Later"))
	if card := c.domains(building.ID); card.Available || card.Reason != domainsNotLive {
		t.Fatalf("a project not live: %+v", card)
	}
	if status, code := c.refused("POST", "/api/projects/"+building.ID+"/domains", map[string]string{"domain": "later.example.com"}); status != 409 || code != domainsNotLive {
		t.Fatalf("a project not live, an add: %d %s", status, code)
	}

	bare := newDomainsRig(t, false)
	b := bare.customer("b@example.com")
	b.onPlan(plans.Pro)
	bp := bare.liveProject(b, "Bare")
	if card := b.domains(bp.ID); card.Available || card.Reason != domainsNotSetUp {
		t.Fatalf("not set up: %+v", card)
	}
	if status, code := b.refused("POST", "/api/projects/"+bp.ID+"/domains", map[string]string{"domain": "bare.example.com"}); status != 503 || code != domainsNotSetUp {
		t.Fatalf("not set up, an add: %d %s", status, code)
	}
}
