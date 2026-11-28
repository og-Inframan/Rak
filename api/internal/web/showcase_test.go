package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// countingStore is the rig's store, counting what the gallery reads: the
// whole list, and each design's page. With fail, the list's read fails.
type countingStore struct {
	store.Store
	gallery store.Gallery

	mu      sync.Mutex
	reads   int
	designs int
	fail    error
}

func (c *countingStore) GalleryProjects(ctx context.Context) ([]store.GalleryProject, error) {
	c.mu.Lock()
	c.reads++
	fail := c.fail
	c.mu.Unlock()
	if fail != nil {
		return nil, fail
	}
	return c.gallery.GalleryProjects(ctx)
}

func (c *countingStore) GalleryProject(ctx context.Context, id string) (store.GalleryProject, error) {
	return c.gallery.GalleryProject(ctx, id)
}

func (c *countingStore) SetGalleryHidden(ctx context.Context, id string, hidden bool, now time.Time) (store.GalleryProject, error) {
	return c.gallery.SetGalleryHidden(ctx, id, hidden, now)
}

func (c *countingStore) SetGalleryFeatured(ctx context.Context, id string, featured bool, now time.Time) (store.GalleryProject, error) {
	return c.gallery.SetGalleryFeatured(ctx, id, featured, now)
}

func (c *countingStore) DesignHTML(ctx context.Context, projectID string, id int64) (string, error) {
	c.mu.Lock()
	c.designs++
	c.mu.Unlock()
	return c.Store.DesignHTML(ctx, projectID, id)
}

func (c *countingStore) counts() (reads, designs int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads, c.designs
}

func (c *countingStore) failWith(err error) {
	c.mu.Lock()
	c.fail = err
	c.mu.Unlock()
}

// testClock is the server's clock, moved on by the test.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

const staffEmail = "staff@rak.example"

type galleryRig struct {
	*rig
	counting *countingStore
	clock    *testClock
}

func newGalleryRig(t *testing.T) *galleryRig {
	t.Helper()
	pg := testStore(t)
	cs := &countingStore{Store: newBilledStore(pg), gallery: pg}
	clock := &testClock{t: time.Now()}
	cfg := Config{Heartbeat: 20 * time.Millisecond, CardPoll: 10 * time.Millisecond, Now: clock.now, AdminEmails: []string{staffEmail}}
	au := auth.New(auth.Config{PublicURL: "https://rak.example", DevLogin: true}, cs)
	srv := httptest.NewTLSServer(New(cfg, cs, &fakePlanner{}, au))
	t.Cleanup(srv.Close)
	return &galleryRig{rig: &rig{t: t, store: cs, pg: pg, planner: &fakePlanner{}, srv: srv}, counting: cs, clock: clock}
}

// owner is a customer, made in the store, on plan until until (Free for "").
func (g *galleryRig) owner(email string, plan plans.ID, until time.Time) store.User {
	g.t.Helper()
	ctx := context.Background()
	u, err := g.pg.UpsertGoogleUser(ctx, email, "Owner "+email, "sub-"+email)
	if err != nil {
		g.t.Fatal(err)
	}
	if plan != "" && plan != plans.Free {
		if _, _, err := g.pg.SetPlan(ctx, u.ID, plan, &until, until.Add(-time.Hour)); err != nil {
			g.t.Fatal(err)
		}
	}
	return u
}

// liveApp is a project of u built with a design (html, "" for none) whose
// first build succeeded at at, live at its address, with its repository.
func (g *galleryRig) liveApp(u store.User, name, summary, html string, at time.Time) store.Project {
	g.t.Helper()
	ctx := context.Background()
	pg := g.pg
	fatal := func(err error) {
		if err != nil {
			g.t.Helper()
			g.t.Fatal(err)
		}
	}
	pr, err := pg.CreateProject(ctx, u.ID, name)
	fatal(err)
	spec, err := pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, name, summary, "# "+name, []store.Step{{Title: "One"}})
	fatal(err)
	var b store.Build
	if html != "" {
		_, err = pg.ChooseSpecPalette(ctx, spec.ID, store.Palette{Name: "Sunrise"})
		fatal(err)
		data, _ := json.Marshal(store.DesignCard{Name: "Front", Idea: "The front page.", HTML: html})
		m, err := pg.AddMessage(ctx, store.Message{ProjectID: pr.ID, Role: store.RoleAssistant, Kind: store.KindDesign, Text: "Design: Front", Data: data})
		fatal(err)
		_, b, err = pg.QueueDesignBuild(ctx, spec.ID, store.ChosenDesign{MessageID: m.ID})
		fatal(err)
	} else {
		_, err = pg.AcceptSpec(ctx, spec.ID)
		fatal(err)
		b, err = pg.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial, SpecID: spec.ID, Step: 1})
		fatal(err)
	}
	b.Status, b.FinishedAt = store.BuildSucceeded, &at
	fatal(pg.UpdateBuild(ctx, b))
	pr, err = pg.Project(ctx, pr.ID)
	fatal(err)
	pr.Status, pr.LiveURL, pr.RepoFullName = store.ProjectLive, "https://web-"+pr.Slug+".prod.inframan.live", "rak-apps-org/"+pr.Slug
	fatal(pg.UpdateProject(ctx, pr))
	return pr
}

// visit asks for path as a visitor who is not signed in.
func (g *galleryRig) visit(path string) (*http.Response, []byte) {
	g.t.Helper()
	resp, err := g.srv.Client().Get(g.srv.URL + path)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, body
}

type galleryAnswer struct {
	Apps  []galleryItem `json:"apps"`
	Next  *string       `json:"next"`
	Total int           `json:"total"`
}

func (g *galleryRig) page(path string) galleryAnswer {
	g.t.Helper()
	resp, body := g.visit(path)
	if resp.StatusCode != http.StatusOK {
		g.t.Fatalf("%s answered %d: %s", path, resp.StatusCode, body)
	}
	var out galleryAnswer
	if err := json.Unmarshal(body, &out); err != nil {
		g.t.Fatal(err)
	}
	return out
}

func slugsOf(apps []galleryItem) []string {
	out := []string{}
	for _, a := range apps {
		out = append(out, a.Slug)
	}
	return out
}

func TestTheGalleryShowsLiveFreeAppsAndNothingOfTheirOwners(t *testing.T) {
	g := newGalleryRig(t)
	ctx := context.Background()
	now := g.clock.now()
	t0 := now.Add(-48 * time.Hour).Truncate(time.Microsecond)

	rosie := g.owner("rosie@example.com", plans.Free, time.Time{})
	bakery := g.liveApp(rosie, "Rosie's Bakery", "Cake orders for pickup. Customers pick a time to collect.", "<!doctype html><html>cakes</html>", t0)
	// Not live yet: chatting, and a build that failed.
	if _, err := g.pg.CreateProject(ctx, rosie.ID, "Not built"); err != nil {
		t.Fatal(err)
	}
	failed, _ := g.pg.CreateProject(ctx, rosie.ID, "Failed")
	failed.Status, failed.LiveURL = store.ProjectFailed, "https://failed.example"
	if err := g.pg.UpdateProject(ctx, failed); err != nil {
		t.Fatal(err)
	}
	// A paid owner's app is never shown.
	sam := g.owner("sam@example.com", plans.Pro, now.Add(30*24*time.Hour))
	paid := g.liveApp(sam, "Studio Noor", "Bookings for a salon.", "<!doctype html><html>noor</html>", t0.Add(time.Hour))
	golive := g.owner("gl@example.com", plans.GoLive, now.Add(30*24*time.Hour))
	alwaysOn := g.liveApp(golive, "Corner Dairy", "Milk orders.", "", t0.Add(90*time.Minute))
	// A plan that ended is Free: its app is shown.
	priya := g.owner("priya@example.com", plans.GoLive, now.Add(-time.Hour))
	ended := g.liveApp(priya, "Priya's Plants", "Plants by the pot, delivered on Sundays.", "", t0.Add(2*time.Hour))
	// Hidden by staff, it is not.
	lee := g.owner("lee@example.com", plans.Free, time.Time{})
	hidden := g.liveApp(lee, "Lee's Lunches", "Tiffins.", "", t0.Add(3*time.Hour))
	if _, err := g.pg.SetGalleryHidden(ctx, hidden.ID, true, now); err != nil {
		t.Fatal(err)
	}

	resp, body := g.visit("/api/showcase")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "public, max-age=60" {
		t.Fatalf("the gallery %d %q: %s", resp.StatusCode, resp.Header.Get("Cache-Control"), body)
	}
	var out galleryAnswer
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if got := slugsOf(out.Apps); len(got) != 2 || got[0] != ended.Slug || got[1] != bakery.Slug || out.Total != 2 || out.Next != nil {
		t.Fatalf("the gallery shows %v (total %d)", got, out.Total)
	}
	b := out.Apps[1]
	if b.Name != "Rosie's Bakery" || b.Description != "Cake orders for pickup." || b.LiveURL != bakery.LiveURL ||
		!b.LiveAt.Equal(t0) || !b.HasPreview {
		t.Fatalf("the bakery %+v", b)
	}
	if out.Apps[0].HasPreview {
		t.Fatalf("an app built with no design has a preview %+v", out.Apps[0])
	}

	// Nothing of any owner: no name, email, user ID or repository.
	page := string(body)
	for _, who := range []store.User{rosie, sam, golive, priya, lee} {
		for _, said := range []string{who.ID, who.Email, who.Name} {
			if strings.Contains(page, said) {
				t.Fatalf("the gallery says %q: %s", said, page)
			}
		}
	}
	for _, never := range []string{"rak-apps-org", "user_id", "email", "repo", "owner", bakery.ID, paid.Slug, alwaysOn.Slug, hidden.Slug} {
		if strings.Contains(page, never) {
			t.Fatalf("the gallery says %q: %s", never, page)
		}
	}
	var raw struct {
		Apps []map[string]any `json:"apps"`
	}
	_ = json.Unmarshal(body, &raw)
	for key := range raw.Apps[0] {
		switch key {
		case "slug", "name", "description", "live_url", "live_at", "has_preview", "featured":
		default:
			t.Fatalf("an app says %q", key)
		}
	}
}

func TestTheGalleryIsPagedNewestFirst(t *testing.T) {
	g := newGalleryRig(t)
	ctx := context.Background()
	var want []string
	for i := 0; i < 30; i++ {
		u := g.owner(fmt.Sprintf("o%d@example.com", i), plans.Free, time.Time{})
		pr, err := g.pg.CreateProject(ctx, u.ID, fmt.Sprintf("App %d", i))
		if err != nil {
			t.Fatal(err)
		}
		pr.Status, pr.LiveURL = store.ProjectLive, "https://"+pr.Slug+".example"
		if err := g.pg.UpdateProject(ctx, pr); err != nil {
			t.Fatal(err)
		}
		want = append([]string{pr.Slug}, want...) // made later, live later: newest first
	}

	first := g.page("/api/showcase")
	if len(first.Apps) != 24 || first.Next == nil || first.Total != 30 {
		t.Fatalf("the first page: %d apps, next %v, total %d", len(first.Apps), first.Next, first.Total)
	}
	second := g.page("/api/showcase?cursor=" + *first.Next)
	if len(second.Apps) != 6 || second.Next != nil {
		t.Fatalf("the second page: %d apps, next %v", len(second.Apps), second.Next)
	}
	if got := append(slugsOf(first.Apps), slugsOf(second.Apps)...); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("the pages %v\nwant %v", got, want)
	}
	six := g.page("/api/showcase?limit=6")
	if strings.Join(slugsOf(six.Apps), ",") != strings.Join(want[:6], ",") || six.Next == nil {
		t.Fatalf("six %v", slugsOf(six.Apps))
	}
	if more := g.page("/api/showcase?limit=100"); len(more.Apps) != 24 {
		t.Fatalf("a page holds 24 at most, not %d", len(more.Apps))
	}
	for _, bad := range []string{"?cursor=nope", "?cursor=" + "Zm9v", "?limit=0", "?limit=x"} {
		if resp, body := g.visit("/api/showcase" + bad); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s answered %d: %s", bad, resp.StatusCode, body)
		}
	}
}

func TestTheGalleryIsReadOnceAMinuteHoweverManyAsk(t *testing.T) {
	g := newGalleryRig(t)
	t0 := g.clock.now().Add(-time.Hour)
	u := g.owner("rosie@example.com", plans.Free, time.Time{})
	bakery := g.liveApp(u, "Rosie's Bakery", "Cakes.", "<!doctype html><html>cakes</html>", t0)

	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			path := "/api/showcase"
			if i%2 == 1 {
				path = "/api/showcase/" + bakery.Slug + "/preview"
			}
			resp, err := g.srv.Client().Get(g.srv.URL + path)
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("%s answered %d", path, resp.StatusCode)
			}
		}(i)
	}
	wg.Wait()
	for i := 0; i < 10; i++ {
		g.page("/api/showcase?limit=6")
		g.visit("/api/showcase/" + bakery.Slug + "/preview")
	}
	g.clock.add(59 * time.Second)
	g.page("/api/showcase")
	if reads, designs := g.counting.counts(); reads != 1 || designs != 1 {
		t.Fatalf("70 visits in a minute read the gallery %d times and the design %d", reads, designs)
	}

	// A minute on, the next visitor reads it again; the design is kept.
	g.clock.add(2 * time.Second)
	g.page("/api/showcase")
	g.visit("/api/showcase/" + bakery.Slug + "/preview")
	if reads, designs := g.counting.counts(); reads != 2 || designs != 1 {
		t.Fatalf("a minute on: %d reads, %d designs", reads, designs)
	}

	// A read that fails keeps the list read before, and is not tried again
	// for every visitor.
	g.counting.failWith(errors.New("the database is gone"))
	g.clock.add(61 * time.Second)
	for i := 0; i < 5; i++ {
		if got := g.page("/api/showcase"); len(got.Apps) != 1 {
			t.Fatalf("the list kept %v", got.Apps)
		}
	}
	if reads, _ := g.counting.counts(); reads != 3 {
		t.Fatalf("a failed read was tried %d times", reads-2)
	}
}

func TestTheGallerySaysSoWhenItCannotBeRead(t *testing.T) {
	g := newGalleryRig(t)
	g.counting.failWith(errors.New("the database is gone"))
	for i := 0; i < 3; i++ {
		resp, body := g.visit("/api/showcase")
		var e apiError
		_ = json.Unmarshal(body, &e)
		if resp.StatusCode != http.StatusServiceUnavailable || e.Code != "unavailable" || strings.Contains(string(body), "gone") {
			t.Fatalf("a gallery that cannot be read: %d %s", resp.StatusCode, body)
		}
	}
	if reads, _ := g.counting.counts(); reads != 1 {
		t.Fatalf("a failing read asked %d times in a few seconds", reads)
	}
	g.counting.failWith(nil)
	g.clock.add(11 * time.Second)
	if got := g.page("/api/showcase"); got.Total != 0 || got.Apps == nil {
		t.Fatalf("an empty gallery %+v", got)
	}
}

func TestAGallerysDesignRunsNothing(t *testing.T) {
	g := newGalleryRig(t)
	now := g.clock.now()
	page := "<!doctype html><html><head><link rel=\"stylesheet\" href=\"https://fonts.googleapis.com/css2?family=Fraunces\"><style>h1{color:#c2410c}</style></head><body><h1>Cakes</h1></body></html>"
	rosie := g.owner("rosie@example.com", plans.Free, time.Time{})
	bakery := g.liveApp(rosie, "Rosie's Bakery", "Cakes.", page, now.Add(-time.Hour))
	plain := g.liveApp(g.owner("plain@example.com", plans.Free, time.Time{}), "Plain", "No design.", "", now.Add(-2*time.Hour))
	sam := g.owner("sam@example.com", plans.Pro, now.Add(30*24*time.Hour))
	paid := g.liveApp(sam, "Studio Noor", "Salon.", "<!doctype html><html>noor</html>", now.Add(-3*time.Hour))
	hidden := g.liveApp(g.owner("lee@example.com", plans.Free, time.Time{}), "Lee's", "Lunch.", "<!doctype html><html>lee</html>", now.Add(-4*time.Hour))
	if _, err := g.pg.SetGalleryHidden(context.Background(), hidden.ID, true, now); err != nil {
		t.Fatal(err)
	}

	resp, body := g.visit("/api/showcase/" + bakery.Slug + "/preview")
	if resp.StatusCode != http.StatusOK || string(body) != page {
		t.Fatalf("the design %d: %s", resp.StatusCode, body)
	}
	h := resp.Header
	csp := h.Get("Content-Security-Policy")
	for _, must := range []string{"sandbox", "default-src 'none'", "script-src 'none'", "form-action 'none'", "base-uri 'none'",
		"frame-ancestors 'self'", "style-src 'unsafe-inline' https://fonts.googleapis.com", "font-src https://fonts.gstatic.com"} {
		if !strings.Contains(csp, must) {
			t.Fatalf("the policy %q has no %q", csp, must)
		}
	}
	for _, never := range []string{"allow-scripts", "allow-forms", "allow-same-origin", "unsafe-eval", "script-src 'self'", "connect-src", "*"} {
		if strings.Contains(csp, never) {
			t.Fatalf("the policy %q allows %q", csp, never)
		}
	}
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "SAMEORIGIN" ||
		h.Get("Referrer-Policy") != "no-referrer" || !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
		t.Fatalf("the design's headers %v", h)
	}

	// Only what the gallery shows has its design served there.
	for _, slug := range []string{plain.Slug, paid.Slug, hidden.Slug, "no-such-app", "x"} {
		resp, body := g.visit("/api/showcase/" + slug + "/preview")
		if resp.StatusCode != http.StatusNotFound || strings.Contains(string(body), "noor") || strings.Contains(string(body), "lee") ||
			!strings.Contains(resp.Header.Get("Content-Security-Policy"), "script-src 'none'") {
			t.Fatalf("%s's design answered %d: %s", slug, resp.StatusCode, body)
		}
	}
}

func TestStaffHideAnAppFromTheGalleryAndItStaysHidden(t *testing.T) {
	g := newGalleryRig(t)
	now := g.clock.now()
	rosie := g.owner("rosie@example.com", plans.Free, time.Time{})
	bakery := g.liveApp(rosie, "Rosie's Bakery", "Cakes.", "", now.Add(-time.Hour))
	staff := g.customer(staffEmail)
	someone := g.customer("someone@example.com")
	path := "/api/admin/projects/" + bakery.ID + "/gallery"

	if got := g.page("/api/showcase"); len(got.Apps) != 1 {
		t.Fatal("the app is shown first")
	}
	// Only staff can hide it: to anyone else the route is not there.
	if status, code := someone.refused("POST", path, map[string]bool{"hidden": true}); status != 404 || code != "not_found" {
		t.Fatalf("a customer hid an app: %d %s", status, code)
	}
	if status, _ := someone.refused("GET", "/api/admin/gallery", nil); status != 404 {
		t.Fatalf("a customer read the admins' gallery: %d", status)
	}
	if status, code := staff.refused("POST", path, map[string]any{}); status != 400 || code != "invalid_request" {
		t.Fatalf("a hide that says nothing: %d %s", status, code)
	}
	if status, _ := staff.refused("POST", "/api/admin/projects/"+rosie.ID+"/gallery", map[string]bool{"hidden": true}); status != 404 {
		t.Fatalf("no such app: %d", status)
	}

	var hid struct{ App adminGalleryApp }
	if status := staff.do("POST", path, map[string]bool{"hidden": true}, &hid); status != 200 || !hid.App.Hidden || hid.App.Shown {
		t.Fatalf("hidden %d %+v", status, hid.App)
	}
	// Shown at once in this process: the gallery is read again.
	if got := g.page("/api/showcase"); len(got.Apps) != 0 {
		t.Fatalf("a hidden app is shown %v", slugsOf(got.Apps))
	}
	// A hide sticks: the owner goes paid and back to Free, and it is still hidden.
	until := now.Add(30 * 24 * time.Hour)
	if _, _, err := g.pg.SetPlan(context.Background(), rosie.ID, plans.Pro, &until, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.pg.SetPlan(context.Background(), rosie.ID, plans.Free, nil, now); err != nil {
		t.Fatal(err)
	}
	g.clock.add(61 * time.Second)
	if got := g.page("/api/showcase"); len(got.Apps) != 0 {
		t.Fatalf("a hide did not stick %v", slugsOf(got.Apps))
	}
	var all struct{ Apps []adminGalleryApp }
	if status := staff.do("GET", "/api/admin/gallery", nil, &all); status != 200 || len(all.Apps) != 1 ||
		all.Apps[0].Owner.Email != "rosie@example.com" || !all.Apps[0].Hidden || all.Apps[0].Plan != plans.Free {
		t.Fatalf("the admins' gallery %d %+v", status, all.Apps)
	}

	if status := staff.do("POST", path, map[string]bool{"hidden": false}, &hid); status != 200 || hid.App.Hidden || !hid.App.Shown {
		t.Fatalf("shown again %d %+v", status, hid.App)
	}
	if got := g.page("/api/showcase"); len(got.Apps) != 1 {
		t.Fatal("shown again, the app is not in the gallery")
	}
}

// Staff feature an app, on any plan: it is shown before the rest, across
// the pages of the gallery; a hide wins over it.
func TestStaffFeatureAnAppAndItComesFirst(t *testing.T) {
	g := newGalleryRig(t)
	now := g.clock.now()
	t0 := now.Add(-48 * time.Hour).Truncate(time.Microsecond)
	rosie := g.owner("rosie@example.com", plans.Free, time.Time{})
	bakery := g.liveApp(rosie, "Rosie's Bakery", "Cakes.", "", t0)
	priya := g.owner("priya@example.com", plans.Free, time.Time{})
	plants := g.liveApp(priya, "Priya's Plants", "Plants.", "", t0.Add(time.Hour))
	sam := g.owner("sam@example.com", plans.Pro, now.Add(30*24*time.Hour))
	salon := g.liveApp(sam, "Studio Noor", "Bookings.", "", t0.Add(2*time.Hour))
	staff := g.customer(staffEmail)
	someone := g.customer("someone@example.com")
	path := func(id string) string { return "/api/admin/projects/" + id + "/gallery/featured" }

	if got := slugsOf(g.page("/api/showcase").Apps); strings.Join(got, ",") != plants.Slug+","+bakery.Slug {
		t.Fatalf("before any feature %v", got)
	}
	// Only staff can feature: to anyone else the route is not there.
	if status, code := someone.refused("POST", path(bakery.ID), map[string]bool{"featured": true}); status != 404 || code != "not_found" {
		t.Fatalf("a customer featured an app: %d %s", status, code)
	}
	if status, code := staff.refused("POST", path(bakery.ID), map[string]any{}); status != 400 || code != "invalid_request" {
		t.Fatalf("a feature that says nothing: %d %s", status, code)
	}
	if status, _ := staff.refused("POST", path(rosie.ID), map[string]bool{"featured": true}); status != 404 {
		t.Fatalf("no such app: %d", status)
	}

	var got struct{ App adminGalleryApp }
	if status := staff.do("POST", path(bakery.ID), map[string]bool{"featured": true}, &got); status != 200 ||
		!got.App.Featured || got.App.FeaturedAt == nil || !got.App.Shown {
		t.Fatalf("featured %d %+v", status, got.App)
	}
	// A paid owner's app, featured, is shown; featured first, newest first
	// among them, and the page after a featured one goes on from there.
	if status := staff.do("POST", path(salon.ID), map[string]bool{"featured": true}, &got); status != 200 || !got.App.Shown {
		t.Fatalf("a Pro owner's app, featured %d %+v", status, got.App)
	}
	all := g.page("/api/showcase")
	if s := slugsOf(all.Apps); strings.Join(s, ",") != salon.Slug+","+bakery.Slug+","+plants.Slug || !all.Apps[0].Featured || all.Apps[2].Featured {
		t.Fatalf("featured first %v %+v", s, all.Apps)
	}
	first := g.page("/api/showcase?limit=2")
	if first.Next == nil || strings.Join(slugsOf(first.Apps), ",") != salon.Slug+","+bakery.Slug {
		t.Fatalf("the first page %v", slugsOf(first.Apps))
	}
	if rest := g.page("/api/showcase?limit=2&cursor=" + *first.Next); strings.Join(slugsOf(rest.Apps), ",") != plants.Slug || rest.Next != nil {
		t.Fatalf("the page after a featured app %v", slugsOf(rest.Apps))
	}
	one := g.page("/api/showcase?limit=1")
	if rest := g.page("/api/showcase?cursor=" + *one.Next); strings.Join(slugsOf(rest.Apps), ",") != bakery.Slug+","+plants.Slug {
		t.Fatalf("the page after a featured app, among featured %v", slugsOf(rest.Apps))
	}
	// A cursor from before features reads as an app not featured: after the
	// salon's place among those, the plants alone.
	old := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d.%s", t0.Add(2*time.Hour).UnixMicro(), salon.Slug)))
	if rest := g.page("/api/showcase?cursor=" + old); strings.Join(slugsOf(rest.Apps), ",") != plants.Slug {
		t.Fatalf("an old cursor %v", slugsOf(rest.Apps))
	}

	// Hidden wins.
	if status := staff.do("POST", "/api/admin/projects/"+salon.ID+"/gallery", map[string]bool{"hidden": true}, &got); status != 200 ||
		got.App.Shown || !got.App.Featured || !got.App.Hidden {
		t.Fatalf("featured and hidden %d %+v", status, got.App)
	}
	if s := slugsOf(g.page("/api/showcase").Apps); strings.Join(s, ",") != bakery.Slug+","+plants.Slug {
		t.Fatalf("a hidden app is shown %v", s)
	}
	if status := staff.do("POST", path(bakery.ID), map[string]bool{"featured": false}, &got); status != 200 || got.App.Featured || got.App.FeaturedAt != nil {
		t.Fatalf("no longer featured %d %+v", status, got.App)
	}
	if s := slugsOf(g.page("/api/showcase").Apps); strings.Join(s, ",") != plants.Slug+","+bakery.Slug {
		t.Fatalf("back in its place %v", s)
	}
	var admins struct{ Apps []adminGalleryApp }
	if status := staff.do("GET", "/api/admin/gallery", nil, &admins); status != 200 || len(admins.Apps) != 3 ||
		admins.Apps[0].ProjectID != salon.ID || !admins.Apps[0].Featured {
		t.Fatalf("the admins' gallery, featured first %d %+v", status, admins.Apps)
	}
}

func TestAnOwnersPageSaysItsAppIsInTheGallery(t *testing.T) {
	g := newGalleryRig(t)
	ctx := context.Background()
	now := g.clock.now()
	c := g.customer("rosie@example.com")
	bakery := g.liveApp(c.user, "Rosie's Bakery", "Cakes.", "", now.Add(-time.Hour))
	shown := func(id string) any {
		var out map[string]any
		if status := c.do("GET", "/api/projects/"+id, nil, &out); status != 200 {
			t.Fatalf("the project %d", status)
		}
		return out["gallery"]
	}
	if got := shown(bakery.ID); fmt.Sprint(got) != "map[shown:true]" {
		t.Fatalf("a live Free app's page says %v", got)
	}
	if _, err := g.pg.SetGalleryHidden(ctx, bakery.ID, true, now); err != nil {
		t.Fatal(err)
	}
	if got := shown(bakery.ID); fmt.Sprint(got) != "map[shown:false]" {
		t.Fatalf("a hidden app's page says %v", got)
	}
	if _, err := g.pg.SetGalleryHidden(ctx, bakery.ID, false, now); err != nil {
		t.Fatal(err)
	}
	c.onPlan(plans.Pro)
	if got := shown(bakery.ID); fmt.Sprint(got) != "map[shown:false]" {
		t.Fatalf("a Pro app's page says %v", got)
	}
	draft := c.project("Not live")
	if got := shown(draft.ID); got != nil {
		t.Fatalf("an app not live says %v", got)
	}
}

func TestAnAppsLineIsItsSummarysFirstSentence(t *testing.T) {
	long := strings.Repeat("word ", 40)
	for in, want := range map[string]string{
		"Cake orders for pickup. Customers pick a time.":   "Cake orders for pickup.",
		"Cakes, e.g. birthday cakes, to order. Then more.": "Cakes, e.g. birthday cakes, to order.",
		"  Spaced\n out   words  ":                         "Spaced out words",
		"Bookings! Then more":                              "Bookings!",
		"":                                                 "",
		long:                                               strings.TrimSpace(strings.Repeat("word ", 28)) + "…",
	} {
		if got := oneLine(in); got != want {
			t.Errorf("oneLine(%q) = %q, want %q", in, got, want)
		}
	}
	if n := len([]rune(oneLine(strings.Repeat("ञ", 300)))); n != galleryLineMax+1 {
		t.Errorf("a line of one long word is %d characters", n)
	}
}
