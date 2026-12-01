package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A walkthrough as RAK reads it from an app's repository: held to its
// limits, its sections' ids made from their titles where it names none.
func TestParseWalkthrough(t *testing.T) {
	m, err := ParseWalkthrough([]byte(`{"sections": ["Customer app", {"id": "admin", "title": " Admin ", "start": "/admin",
"app": "API"}],
"screens": [
 {"id": "home", "section": "Customer app", "title": "Home", "say": "The shop.", "how": [" Open  the app "], "shot": ".rak/walkthrough/home.png", "url_path": "/", "image_id": 9},
 {"id": "partners", "section": "admin", "title": "Partners", "say": "Every partner.", "how": ["Open /admin", "", "Tap Partners"], "shot": ".rak/walkthrough/partners.png", "role": "owner"}
], "version": 2}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Sections) != 2 || m.Sections[0].ID != "customer-app" || m.Sections[1].Title != "Admin" || m.Sections[1].App != "" {
		t.Fatalf("its sections: %+v", m.Sections)
	}
	home, _ := m.Screen("home")
	parts, _ := m.Screen("partners")
	if home.Section != "customer-app" || !slices.Equal(home.How, []string{"Open the app"}) || home.ImageID != 0 ||
		!slices.Equal(parts.How, []string{"Open /admin", "Tap Partners"}) {
		t.Fatalf("its screens: %+v %+v", home, parts)
	}

	screen := func(id, section, shot string) string {
		return fmt.Sprintf(`{"id": %q, "section": %q, "title": "T", "say": "S", "how": ["H"], "shot": %q}`, id, section, shot)
	}
	many := make([]string, MaxWalkthroughScreens+1)
	for i := range many {
		id := fmt.Sprintf("s%d", i)
		many[i] = screen(id, "a", ShotPath(id))
	}
	// A screen named after an engine report's path (/admin/r/order_counts)
	// keeps its underscore; one starting with one is no id.
	under, err := ParseWalkthrough([]byte(`{"sections": ["Admin"], "screens": [` + screen("admin-r-order_counts", "admin", ShotPath("admin-r-order_counts")) + `]}`))
	if err != nil || len(under.Screens) != 1 || under.Screens[0].ID != "admin-r-order_counts" {
		t.Fatalf("a screen id with an underscore: %+v %v", under, err)
	}
	for _, c := range []struct{ raw, want string }{
		{`not json`, "is not the walkthrough's JSON"},
		{`{"sections": ["A"], "screens": [` + screen("_x", "a", ShotPath("_x")) + `]}`, "is not a screen's id"},
		{`{"sections": [], "screens": []}`, "no sections"},
		{`{"sections": ["A"], "screens": []}`, "no screens"},
		{`{"sections": ["A"], "screens": [` + screen("x", "b", ShotPath("x")) + `]}`, `its section "b" is none of the sections`},
		{`{"sections": ["A"], "screens": [` + screen("X Y", "a", ShotPath("X Y")) + `]}`, "is not a screen's id"},
		{`{"sections": ["A"], "screens": [` + screen("x", "a", "x.png") + `]}`, `.shot is ".rak/walkthrough/x.png"`},
		{`{"sections": ["A"], "screens": [` + screen("x", "a", ShotPath("x")) + "," + screen("x", "a", ShotPath("x")) + `]}`, "another screen's id"},
		{`{"sections": ["A", "a"], "screens": [` + screen("x", "a", ShotPath("x")) + `]}`, "another section's id"},
		{`{"sections": ["A"], "screens": [` + strings.Join(many, ",") + `]}`, "past 80"},
		{`{"sections": ["A"], "screens": [{"id": "x", "section": "a", "title": "T", "say": "S", "how": [], "shot": ".rak/walkthrough/x.png"}]}`, ".how is 1 to 8 steps"},
		{`{"sections": ["A"], "screens": [{"id": "x", "section": "a", "title": "T", "say": "", "how": ["H"], "shot": ".rak/walkthrough/x.png"}]}`, ".say is 1 to 400"},
		{`{"sections": ["A"], "screens": [{"id": "x", "section": "a", "title": "T", "say": "S", "how": ["` + strings.Repeat("h", 161) + `"], "shot": ".rak/walkthrough/x.png"}]}`, ".how[0] is 160"},
		{strings.Repeat(" ", MaxWalkthroughFile+1), "past"},
	} {
		if _, err := ParseWalkthrough([]byte(c.raw)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%.60s: %v, want %q", c.raw, err, c.want)
		}
	}
}

// What a builder says of a task's change, held to its limits.
func TestWhereOf(t *testing.T) {
	where, screens, err := WhereOf("  /admin →  Partners ", []string{" admin-home ", "partners"})
	if err != nil || where != "/admin → Partners" || !slices.Equal(screens, []string{"admin-home", "partners"}) {
		t.Fatalf("%q %q %v", where, screens, err)
	}
	if _, _, err := WhereOf(strings.Repeat("a", MaxWhere+1), nil); err == nil {
		t.Error("a where past its limit")
	}
	if _, _, err := WhereOf("", []string{"a", "b", "c", "d", "e", "f", "g"}); err == nil {
		t.Error("seven screens")
	}
	if _, _, err := WhereOf("", []string{"Not An ID"}); err == nil {
		t.Error("a screen that is no id")
	}
	if _, s, err := WhereOf("", []string{"admin-r-order_counts"}); err != nil || !slices.Equal(s, []string{"admin-r-order_counts"}) {
		t.Errorf("a screen id with an underscore: %q %v", s, err)
	}
	if w, s, err := WhereOf("", nil); err != nil || w != "" || s == nil || len(s) != 0 {
		t.Fatalf("none: %q %v %v", w, s, err)
	}
}

func walkthroughOf(t *testing.T, ids ...string) WalkthroughManifest {
	t.Helper()
	var screens []string
	for _, id := range ids {
		screens = append(screens, fmt.Sprintf(`{"id": %q, "section": "app", "title": %q, "say": "S", "how": ["H"], "shot": %q}`,
			id, id, ShotPath(id)))
	}
	m, err := ParseWalkthrough([]byte(`{"sections": [{"id": "app", "title": "App"}], "screens": [` + strings.Join(screens, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func blob(n int) string { return fmt.Sprintf("%040x", n) }

func picture() *WalkthroughImage {
	return &WalkthroughImage{ContentType: "image/png", Width: 39, Height: 84, Data: []byte("png"), Thumb: []byte("thumb"),
		ThumbType: "image/png"}
}

// The walkthroughs on Postgres: a version each time one changed, each
// picture once per project and blob, the oldest versions and their
// pictures let go.
func TestPostgresWalkthroughs(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "walk@example.com")
	p := newProject(t, st, u, "Walk")
	other := newProject(t, st, u, "Other")
	if _, err := st.LatestWalkthrough(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("none yet: %v", err)
	}
	m := walkthroughOf(t, "home", "admin")
	w1, changed, err := st.SaveWalkthrough(ctx, WalkthroughSave{ProjectID: p.ID, CommitSHA: "c1", Manifest: m,
		Shots: map[string]WalkthroughShot{"home": {BlobSHA: blob(1), Image: picture()}, "admin": {BlobSHA: blob(2), Image: picture()}}})
	if err != nil || !changed || w1.Version != 1 || w1.CommitSHA != "c1" {
		t.Fatalf("the first: %+v %v %v", w1, changed, err)
	}
	home, _ := w1.Manifest.Screen("home")
	if home.ImageID <= 0 {
		t.Fatalf("home has no picture: %+v", home)
	}
	img, err := st.WalkthroughImage(ctx, p.ID, home.ImageID)
	if err != nil || string(img.Data) != "png" || string(img.Thumb) != "thumb" || img.BlobSHA != blob(1) {
		t.Fatalf("its picture: %+v %v", img, err)
	}
	if _, err := st.WalkthroughImage(ctx, other.ID, home.ImageID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's picture: %v", err)
	}
	ids, err := st.WalkthroughImageIDs(ctx, p.ID, []string{blob(1), blob(2), blob(3)})
	if err != nil || len(ids) != 2 || ids[blob(1)] != home.ImageID {
		t.Fatalf("the pictures kept: %v %v", ids, err)
	}

	// The same again, its pictures named by their blobs alone: no version.
	same, changed, err := st.SaveWalkthrough(ctx, WalkthroughSave{ProjectID: p.ID, CommitSHA: "c2", Manifest: m,
		Shots: map[string]WalkthroughShot{"home": {BlobSHA: blob(1)}, "admin": {BlobSHA: blob(2)}}})
	if err != nil || changed || same.Version != 1 || same.CommitSHA != "c1" {
		t.Fatalf("the same again: %+v %v %v", same, changed, err)
	}
	// A screen shot again is a new version, the rest's pictures kept.
	w2, changed, err := st.SaveWalkthrough(ctx, WalkthroughSave{ProjectID: p.ID, CommitSHA: "c3", Manifest: m,
		Shots: map[string]WalkthroughShot{"home": {BlobSHA: blob(1)}, "admin": {BlobSHA: blob(4), Image: picture()}}})
	if err != nil || !changed || w2.Version != 2 {
		t.Fatalf("a screen shot again: %+v %v %v", w2, changed, err)
	}
	if h, _ := w2.Manifest.Screen("home"); h.ImageID != home.ImageID {
		t.Fatalf("home's picture is %d, not %d", h.ImageID, home.ImageID)
	}
	if got := must(st.LatestWalkthrough(ctx, p.ID)); got.Version != 2 || got.CommitSHA != "c3" {
		t.Fatalf("the newest: %+v", got)
	}
	// Past MaxWalkthroughVersions the oldest go, and the pictures only they had.
	oldAdmin, _ := w1.Manifest.Screen("admin")
	for i := 0; i < MaxWalkthroughVersions; i++ {
		if _, _, err := st.SaveWalkthrough(ctx, WalkthroughSave{ProjectID: p.ID, CommitSHA: fmt.Sprintf("c%d", 10+i), Manifest: m,
			Shots: map[string]WalkthroughShot{"home": {BlobSHA: blob(1)}, "admin": {BlobSHA: blob(100 + i), Image: picture()}}}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := st.pool.QueryRow(ctx, "SELECT count(*) FROM walkthroughs WHERE project_id = $1", p.ID).Scan(&n); err != nil || n != MaxWalkthroughVersions {
		t.Fatalf("%d versions kept, %v", n, err)
	}
	if _, err := st.WalkthroughImage(ctx, p.ID, oldAdmin.ImageID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the first version's own picture: %v", err)
	}
	if _, err := st.WalkthroughImage(ctx, p.ID, home.ImageID); err != nil {
		t.Fatalf("a picture every version has: %v", err)
	}
	if _, _, err := st.SaveWalkthrough(ctx, WalkthroughSave{ProjectID: p.ID, CommitSHA: "c", Manifest: m,
		Shots: map[string]WalkthroughShot{"home": {BlobSHA: "nope"}}}); err == nil {
		t.Fatal("a picture of no blob")
	}
}

// Where the builder said a task's change is found is kept for the task it
// is at, as what it published is, and cleared by its next report.
func TestPostgresPublishWhere(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "where@example.com")
	p := newProject(t, st, u, "Where")
	b := must(st.CreateBuild(ctx, Build{ProjectID: p.ID, Kind: BuildWalkthrough}))
	if err := st.PublishTask(ctx, b.ID, 1, 7); err != nil {
		t.Fatal(err)
	}
	if err := st.PublishWhere(ctx, b.ID, 1, " /admin → Partners ", []string{"admin-home", "partners"}); err != nil {
		t.Fatal(err)
	}
	if err := st.PublishWhere(ctx, b.ID, 2, "elsewhere", nil); err != nil {
		t.Fatal(err)
	}
	got := must(st.Build(ctx, b.ID))
	if got.PublishedWhere != "/admin → Partners" || !slices.Equal(got.PublishedScreens, []string{"admin-home", "partners"}) {
		t.Fatalf("kept %q %q", got.PublishedWhere, got.PublishedScreens)
	}
	if err := st.PublishWhere(ctx, b.ID, 1, "", []string{"Not An ID"}); err == nil {
		t.Fatal("a screen that is no id")
	}
	if err := st.PublishWhere(ctx, newID(), 1, "x", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("of no build: %v", err)
	}
	// The next report clears them.
	if err := st.PublishTask(ctx, b.ID, 1, 8); err != nil {
		t.Fatal(err)
	}
	if got := must(st.Build(ctx, b.ID)); got.PublishedWhere != "" || got.PublishedScreens != nil || got.PublishedPR != 8 {
		t.Fatalf("after another report: %+v", got)
	}
	// A walkthrough build builds no step.
	if _, err := st.CreateBuild(ctx, Build{ProjectID: p.ID, Kind: BuildWalkthrough, Step: 2}); err == nil {
		t.Fatal("a walkthrough of a step")
	}
}
