package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
)

// liveProject is a project built with a design (html, "" for a spec accepted
// with none) whose first build succeeded at liveAt, live at its address.
func liveProject(t *testing.T, st *Postgres, u User, name, summary, html string, liveAt time.Time) Project {
	t.Helper()
	ctx := context.Background()
	pr := newProject(t, st, u, name)
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, name, summary, "# "+name, []Step{{Title: "One"}}))
	var b Build
	if html != "" {
		must(st.ChooseSpecPalette(ctx, spec.ID, testPalette))
		_, b = must2(st.QueueDesignBuild(ctx, spec.ID, designOf(t, st, pr.ID, "Front", html)))
	} else {
		must(st.AcceptSpec(ctx, spec.ID))
		b = must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial, SpecID: spec.ID, Step: 1}))
	}
	if _, err := st.pool.Exec(ctx, "UPDATE builds SET status = 'succeeded', finished_at = $2 WHERE id = $1", b.ID, liveAt); err != nil {
		t.Fatal(err)
	}
	pr = must(st.Project(ctx, pr.ID))
	pr.Status, pr.LiveURL = ProjectLive, "https://web-"+pr.Slug+".prod.inframan.live"
	if err := st.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	return pr
}

func TestTheGalleryReadsEveryLiveProject(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	rosie := newUser(t, st, "rosie@example.com")
	sam := newUser(t, st, "sam@example.com")

	bakery := liveProject(t, st, rosie, "Rosie's Bakery", "Cake orders for pickup. Customers pick a time.", "<!doctype html><html>cakes</html>", t0)
	salon := liveProject(t, st, sam, "Studio Noor", "Bookings for a salon.", "", t0.Add(2*time.Hour))
	// A later build that succeeded is not when it went live.
	later := must(st.CreateBuild(ctx, Build{ProjectID: salon.ID, Kind: BuildChange}))
	if _, err := st.pool.Exec(ctx, "UPDATE builds SET status = 'succeeded', finished_at = $2 WHERE id = $1", later.ID, t0.Add(5*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// A change being built keeps the app live.
	changing := liveProject(t, st, sam, "Night Market", "Stalls tonight.", "<!doctype html><html>stalls</html>", t0.Add(time.Hour))
	changing.Status = ProjectChanging
	if err := st.UpdateProject(ctx, changing); err != nil {
		t.Fatal(err)
	}
	// Live with no build: when it was made is when it went live.
	bare := newProject(t, st, rosie, "Bare")
	bare.Status, bare.LiveURL = ProjectLive, "https://bare.example"
	if err := st.UpdateProject(ctx, bare); err != nil {
		t.Fatal(err)
	}
	// Not live: chatting, failed with an address from before, live with none.
	newProject(t, st, rosie, "Chatting")
	failed := newProject(t, st, rosie, "Failed")
	failed.Status, failed.LiveURL = ProjectFailed, "https://failed.example"
	if err := st.UpdateProject(ctx, failed); err != nil {
		t.Fatal(err)
	}
	noURL := newProject(t, st, rosie, "No address")
	noURL.Status = ProjectLive
	if err := st.UpdateProject(ctx, noURL); err != nil {
		t.Fatal(err)
	}

	got := must(st.GalleryProjects(ctx))
	var names []string
	for _, g := range got {
		names = append(names, g.Name)
	}
	if len(got) != 4 || names[0] != "Bare" || names[1] != "Studio Noor" || names[2] != "Night Market" || names[3] != "Rosie's Bakery" {
		t.Fatalf("the live projects, newest first: %v", names)
	}
	b := got[3]
	if b.ProjectID != bakery.ID || b.Slug != bakery.Slug || b.LiveURL != bakery.LiveURL || !b.LiveAt.Equal(t0) ||
		b.Summary != "Cake orders for pickup. Customers pick a time." || !b.HasDesign || b.DesignMessageID == 0 || b.SpecID == "" ||
		b.OwnerID != rosie.ID || b.OwnerEmail != "rosie@example.com" || b.OwnerPlan != plans.Free || b.HiddenAt != nil {
		t.Fatalf("the bakery %+v", b)
	}
	if html := must(st.DesignHTML(ctx, bakery.ID, b.DesignMessageID)); html != "<!doctype html><html>cakes</html>" {
		t.Fatalf("its design is the card it was built with: %q", html)
	}
	s := got[1]
	if !s.LiveAt.Equal(t0.Add(2*time.Hour)) || s.HasDesign || s.DesignMessageID != 0 || s.Summary != "Bookings for a salon." {
		t.Fatalf("the salon, built with no design %+v", s)
	}
	if got[2].Status != ProjectChanging || !got[2].Live() {
		t.Fatalf("a change being built %+v", got[2])
	}
	if !got[0].LiveAt.Equal(must(st.Project(ctx, bare.ID)).CreatedAt) || got[0].SpecID != "" {
		t.Fatalf("live with no build %+v", got[0])
	}

	one := must(st.GalleryProject(ctx, bakery.ID))
	if one.ProjectID != bakery.ID || !one.LiveAt.Equal(t0) || !one.HasDesign {
		t.Fatalf("one project %+v", one)
	}
	if n := must(st.GalleryProject(ctx, failed.ID)); n.Live() {
		t.Fatalf("a failed project reads as live %+v", n)
	}
	for _, id := range []string{newID(), "nope"} {
		if _, err := st.GalleryProject(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("GalleryProject(%q): %v", id, err)
		}
	}
}

func TestTheGallerysSpecIsTheNewestAccepted(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "specs@example.com")
	pr := liveProject(t, st, u, "Shop", "The first plan.", "<!doctype html><html>one</html>", time.Now())
	// A plan proposed since, not built, is not what the app is.
	must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "Shop", "A later idea.", "m", nil))
	if g := must(st.GalleryProject(ctx, pr.ID)); g.Summary != "The first plan." || !g.HasDesign {
		t.Fatalf("the newest accepted spec %+v", g)
	}
}

func TestStaffHideAnAppFromTheGallery(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "hide@example.com")
	pr := liveProject(t, st, u, "Shop", "A shop.", "", time.Now())
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)

	g := must(st.SetGalleryHidden(ctx, pr.ID, true, now))
	if g.HiddenAt == nil || !g.HiddenAt.Equal(now) || g.Shown(now) {
		t.Fatalf("hidden %+v", g)
	}
	// Hidden again, it keeps when it was first hidden.
	if g := must(st.SetGalleryHidden(ctx, pr.ID, true, now.Add(time.Hour))); !g.HiddenAt.Equal(now) {
		t.Fatalf("hidden twice %v", g.HiddenAt)
	}
	if g := must(st.GalleryProjects(ctx)); len(g) != 1 || g[0].HiddenAt == nil {
		t.Fatalf("the list reads it hidden %+v", g)
	}
	g = must(st.SetGalleryHidden(ctx, pr.ID, false, now))
	if g.HiddenAt != nil || !g.Shown(now) {
		t.Fatalf("shown again %+v", g)
	}
	for _, id := range []string{newID(), "nope"} {
		if _, err := st.SetGalleryHidden(ctx, id, true, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("SetGalleryHidden(%q): %v", id, err)
		}
	}
}

func TestAnAppIsShownWhileItsOwnerIsOnFree(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	u := newUser(t, st, "plan@example.com")
	pr := liveProject(t, st, u, "Shop", "A shop.", "", now)
	shown := func(at time.Time) bool { return must(st.GalleryProject(ctx, pr.ID)).Shown(at) }

	if !shown(now) {
		t.Fatal("a Free owner's live app is shown")
	}
	until := now.Add(30 * 24 * time.Hour)
	must2(st.SetPlan(ctx, u.ID, plans.GoLive, &until, now))
	if shown(now) {
		t.Fatal("a Go Live owner's app is shown")
	}
	// The paid plan ended: the owner is on Free again, and the app is shown.
	if !shown(until) {
		t.Fatal("an ended plan's app is not shown")
	}
	must2(st.SetPlan(ctx, u.ID, plans.Pro, &until, now))
	if shown(now) {
		t.Fatal("a Pro owner's app is shown")
	}
	must2(st.SetPlan(ctx, u.ID, plans.Free, nil, now))
	if !shown(now) {
		t.Fatal("back on Free, the app is shown")
	}
}

// Staff feature any live app, on any plan: it is shown, before the apps not
// featured; a hide still takes it out.
func TestStaffFeatureAnAppInTheGallery(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	rosie := newUser(t, st, "rosie-featured@example.com")
	sam := newUser(t, st, "sam-featured@example.com")
	bakery := liveProject(t, st, rosie, "Rosie's Bakery", "Cakes.", "", now.Add(-48*time.Hour))
	salon := liveProject(t, st, sam, "Studio Noor", "Bookings.", "", now.Add(-time.Hour))
	until := now.Add(30 * 24 * time.Hour)
	must2(st.SetPlan(ctx, sam.ID, plans.Pro, &until, now))
	if g := must(st.GalleryProject(ctx, salon.ID)); g.Shown(now) || g.Featured() {
		t.Fatalf("a Pro owner's app, not featured %+v", g)
	}

	g := must(st.SetGalleryFeatured(ctx, bakery.ID, true, now))
	if g.FeaturedAt == nil || !g.FeaturedAt.Equal(now) || !g.Featured() || !g.Shown(now) {
		t.Fatalf("featured %+v", g)
	}
	// Featured again, it keeps when it was first featured.
	if g := must(st.SetGalleryFeatured(ctx, bakery.ID, true, now.Add(time.Hour))); !g.FeaturedAt.Equal(now) {
		t.Fatalf("featured twice %v", g.FeaturedAt)
	}
	// The older app, featured, comes first.
	if got := must(st.GalleryProjects(ctx)); len(got) != 2 || got[0].ProjectID != bakery.ID || got[1].ProjectID != salon.ID {
		t.Fatalf("featured first %+v", got)
	}
	// A paid owner's app, featured, is shown.
	if g := must(st.SetGalleryFeatured(ctx, salon.ID, true, now)); !g.Shown(now) {
		t.Fatalf("a Pro owner's app, featured %+v", g)
	}
	// Hidden wins.
	must(st.SetGalleryHidden(ctx, salon.ID, true, now))
	if g := must(st.GalleryProject(ctx, salon.ID)); g.Shown(now) || !g.Featured() {
		t.Fatalf("featured and hidden %+v", g)
	}
	g = must(st.SetGalleryFeatured(ctx, bakery.ID, false, now))
	if g.FeaturedAt != nil || g.Featured() || !g.Shown(now) {
		t.Fatalf("no longer featured, a Free owner's app %+v", g)
	}
	for _, id := range []string{newID(), "nope"} {
		if _, err := st.SetGalleryFeatured(ctx, id, true, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("SetGalleryFeatured(%q): %v", id, err)
		}
	}
}
