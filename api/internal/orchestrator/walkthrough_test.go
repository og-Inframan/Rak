package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/store"
)

// The app's walkthrough (walkthrough.go): read at each go-live's merge and
// kept, a live note showing the way to what went live, and an admin's run of
// the builder that makes the whole walkthrough, merged without a release.

// testPNG is a small PNG of colour c, a phone's shape.
func testPNG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 39, 84))
	for y := 0; y < 84; y++ {
		for x := 0; x < 39; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// partnersWalkthrough is a walkthrough of an app's partner approval, and
// its pictures: the files a builder's pull request puts in the repository.
func partnersWalkthrough(t *testing.T) map[string][]byte {
	t.Helper()
	manifest := `{"sections": [{"id": "app", "title": "Customer app", "start": "/"}, "Admin"],
"screens": [
 {"id": "home", "section": "app", "title": "Home", "say": "The shop's front page.", "how": ["Open the app"], "shot": ".rak/walkthrough/home.png", "url_path": "/"},
 {"id": "admin-home", "section": "Admin", "title": "Admin", "say": "Your admin: a tile a list.", "how": ["Open /admin"], "shot": ".rak/walkthrough/admin-home.png", "url_path": "/admin", "role": "owner"},
 {"id": "partners", "section": "admin", "title": "Partner accounts", "say": "Every partner who signed up.", "how": ["Open /admin", "Tap Partner accounts"], "shot": ".rak/walkthrough/partners.png", "url_path": "/admin/c/partner_accounts", "role": "owner"},
 {"id": "pending", "section": "admin", "title": "Pending", "say": "Approve each new partner here.", "how": ["Open /admin", "Tap Partner accounts", "Tap the Pending tab"], "shot": ".rak/walkthrough/pending.png", "role": "owner"}
]}`
	return map[string][]byte{
		store.WalkthroughFile:             []byte(manifest),
		store.ShotPath("home"):            testPNG(t, color.RGBA{200, 10, 10, 255}),
		store.ShotPath("admin-home"):      testPNG(t, color.RGBA{10, 200, 10, 255}),
		store.ShotPath("partners"):        testPNG(t, color.RGBA{10, 10, 200, 255}),
		store.ShotPath("pending"):         testPNG(t, color.RGBA{90, 90, 90, 255}),
		"frontend/src/pages/Partners.jsx": []byte("export default function Partners() {}"),
	}
}

func pathsOf(files map[string][]byte) []string {
	var out []string
	for p := range files {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// A change whose builder said where it is found, with the walkthrough in its
// pull request, is told with the way to it, screen by screen, each with its
// picture; the walkthrough read at the merge is kept.
func TestAChangeLiveShowsTheWayToIt(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Partners are approved before they sell.")
	files := partnersWalkthrough(t)
	e.pf.scripts = []runScript{{status: success.status, cost: success.cost, pr: true, polls: 3, paths: pathsOf(files), put: files,
		where: "/admin → Partner accounts → Pending", screens: []string{"admin-home", "partners", "pending"}}}
	e.runAll(e.engine("w1"))
	ns := e.notices()
	got := ns[len(ns)-1]
	want := "Your change is live: " + liveURL + ". Where to find it: /admin → Partner accounts → Pending.\n\n" +
		"1. Admin: Open /admin. Your admin: a tile a list.\n" +
		"2. Partner accounts: Tap Partner accounts. Every partner who signed up.\n" +
		"3. Pending: Tap the Pending tab. Approve each new partner here."
	if got.text != want {
		t.Fatalf("the notice is\n%s\nwant\n%s", got.text, want)
	}
	c := got.card
	if c.Where != "/admin → Partner accounts → Pending" || c.Walkthrough != 1 || len(c.Screens) != 3 || c.Guide == "" ||
		!strings.HasSuffix(c.Sentence, c.Guide) {
		t.Fatalf("the notice's card is %+v", c)
	}
	for i, sc := range c.Screens {
		if sc.ImageID <= 0 || sc.Section != "Admin" {
			t.Fatalf("screen %d is %+v", i, sc)
		}
	}
	if c.Screens[2].ID != "pending" || !slices.Equal(c.Screens[2].How, []string{"Tap the Pending tab"}) {
		t.Fatalf("the last screen is %+v", c.Screens[2])
	}
	vs := e.st.Walkthroughs(e.project.ID)
	if len(vs) != 1 || vs[0].Version != 1 || len(vs[0].Manifest.Screens) != 4 || vs[0].CommitSHA == "" || vs[0].BuildID != e.build.ID {
		t.Fatalf("the walkthroughs kept are %+v", vs)
	}
	img, err := e.st.WalkthroughImage(context.Background(), e.project.ID, c.Screens[0].ImageID)
	if err != nil || len(img.Data) == 0 || len(img.Thumb) == 0 || img.Width != 39 || img.Height != 84 {
		t.Fatalf("its picture: %+v, %v", img, err)
	}
}

// A walkthrough that is missing, or does not read, leaves the last good
// one, and the note says where all the same.
func TestTheLastGoodWalkthroughStays(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Partners are approved before they sell.")
	files := partnersWalkthrough(t)
	e.pf.scripts = []runScript{{status: success.status, cost: success.cost, pr: true, polls: 3, paths: pathsOf(files), put: files,
		where: "/admin → Partner accounts", screens: []string{"admin-home", "partners"}}}
	e.runAll(e.engine("w1"))
	if vs := e.st.Walkthroughs(e.project.ID); len(vs) != 1 {
		t.Fatalf("%d versions", len(vs))
	}

	// The next change breaks the file: the last good one stays, and its
	// screens still show the way.
	ctx := context.Background()
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the partner's shop name.")
	_, _ = e.st.AcceptChange(ctx, ch.ID)
	b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.build = b
	broken := map[string][]byte{store.WalkthroughFile: []byte(`{"sections": [], "screens": []}`)}
	e.pf.scripts = []runScript{{status: success.status, cost: success.cost, pr: true, polls: 3, paths: pathsOf(broken), put: broken,
		where: "/admin → Partner accounts", screens: []string{"admin-home", "partners"}}}
	e.runAll(e.engine("w1"))
	vs := e.st.Walkthroughs(e.project.ID)
	if len(vs) != 1 {
		t.Fatalf("a walkthrough that does not read was kept: %d versions", len(vs))
	}
	ns := e.notices()
	last := ns[len(ns)-1]
	if !strings.HasPrefix(last.text, "Your change is live: "+liveURL+". Where to find it: /admin → Partner accounts.\n\n1. Admin:") ||
		len(last.card.Screens) != 2 || last.card.Walkthrough != 1 {
		t.Fatalf("the notice is %q, its card %+v", last.text, last.card)
	}
	if p, _ := e.reload(); p.Status != store.ProjectLive {
		t.Fatalf("the project is %s", p.Status)
	}
}

// With no where and no screens the note is exactly as before, and a
// walkthrough in the repository is kept all the same.
func TestANoteWithNoWhereIsAsBefore(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Partners are approved before they sell.")
	files := partnersWalkthrough(t)
	e.pf.scripts = []runScript{{status: success.status, cost: success.cost, pr: true, polls: 3, paths: pathsOf(files), put: files}}
	e.runAll(e.engine("w1"))
	ns := e.notices()
	last := ns[len(ns)-1]
	if last.text != "Your change is live: "+liveURL+"." || last.card.Where != "" || last.card.Screens != nil || last.card.Guide != "" {
		t.Fatalf("the notice is %q, %+v", last.text, last.card)
	}
	if vs := e.st.Walkthroughs(e.project.ID); len(vs) != 1 {
		t.Fatalf("%d versions", len(vs))
	}
}

// An admin's walkthrough: one run of the builder, its pull request of
// .rak/walkthrough alone merged and read without a release, RAK paying, the
// project live throughout, and the customer told in a line of the chat.
func TestAnAdminsWalkthroughIsMergedWithoutARelease(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildWalkthrough})
	if err != nil {
		t.Fatal(err)
	}
	e.build = b
	files := partnersWalkthrough(t)
	delete(files, "frontend/src/pages/Partners.jsx")
	e.pf.scripts = []runScript{{status: success.status, cost: 1_500_000, pr: true, polls: 2, paths: pathsOf(files), put: files}}
	merges := e.gh.merges
	e.runAll(e.engine("w1"))
	p, got := e.reload()
	if got.Status != store.BuildSucceeded || got.MergedSHA == "" || got.Revision != 0 || got.Stage != store.StageDone {
		t.Fatalf("the walkthrough build is %+v", got)
	}
	if e.gh.merges != merges+1 {
		t.Fatalf("%d merges", e.gh.merges-merges)
	}
	if p.Status != store.ProjectLive || p.Error != "" {
		t.Fatalf("the project is %+v", p)
	}
	vs := e.st.Walkthroughs(e.project.ID)
	if len(vs) != 1 || len(vs[0].Manifest.Screens) != 4 || vs[0].BuildID != b.ID {
		t.Fatalf("the walkthroughs are %+v", vs)
	}
	// Its run's input is the walkthrough's task.
	inputs := e.pf.inputs()
	if in := inputs[len(inputs)-1]; !strings.Contains(in, "Make the app's whole walkthrough") ||
		!strings.Contains(in, `titled "Walkthrough: every screen"`) {
		t.Fatalf("the run's input is %q", in)
	}
	// No release was waited for, and no credit was charged.
	events, _ := e.st.BuildEvents(ctx, b.ID, 0)
	for _, ev := range events {
		if strings.Contains(ev.Message, "release") || strings.Contains(ev.Message, "Released") {
			t.Fatalf("the walkthrough's events name a release: %q", ev.Message)
		}
	}
	entries, _ := e.st.CreditEntries(ctx, e.project.UserID, 100)
	for _, en := range entries {
		if en.RefID == got.RunID {
			t.Fatalf("the walkthrough's run was charged: %+v", en)
		}
	}
	// The customer is told in a line, once, and no notice is made of it.
	msgs, _ := e.st.Messages(ctx, e.project.ID, 0)
	notes := 0
	for _, m := range msgs {
		if m.Role == store.RoleSystem && m.Text == walkthroughNote {
			notes++
		}
		if m.Kind == store.KindNotice && strings.Contains(string(m.Data), b.ID) {
			t.Fatalf("a notice of the walkthrough: %q", m.Text)
		}
	}
	if notes != 1 {
		t.Fatalf("the chat has %d notes of it", notes)
	}
}

// A walkthrough pull request that changes the app's code is never merged.
func TestAWalkthroughPullRequestOfCodeFails(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildWalkthrough})
	if err != nil {
		t.Fatal(err)
	}
	e.build = b
	files := partnersWalkthrough(t)
	e.pf.scripts = []runScript{{status: success.status, cost: 1_000_000, pr: true, polls: 2, paths: pathsOf(files), put: files}}
	merges := e.gh.merges
	e.runAll(e.engine("w1"))
	p, got := e.reload()
	if got.Status != store.BuildFailed || !strings.Contains(got.Error, "frontend/src/pages/Partners.jsx") || e.gh.merges != merges {
		t.Fatalf("the build is %+v, %d merges", got, e.gh.merges-merges)
	}
	if p.Status != store.ProjectLive || p.Error != "" || len(e.st.Walkthroughs(e.project.ID)) != 0 {
		t.Fatalf("the project is %+v", p)
	}
	for _, n := range e.notices() {
		if n.card.BuildID == b.ID {
			t.Fatalf("the customer was told: %q", n.text)
		}
	}
}

// The way to a screen from the one before it is the steps after the one
// before's.
func TestHowFromTheScreenBefore(t *testing.T) {
	for _, c := range []struct {
		prev, how, want []string
	}{
		{nil, []string{"Open /admin"}, []string{"Open /admin"}},
		{[]string{"Open /admin"}, []string{"Open /admin", "Tap Partners"}, []string{"Tap Partners"}},
		{[]string{"Open /"}, []string{"Open /admin", "Tap Partners"}, []string{"Open /admin", "Tap Partners"}},
		{[]string{"Open /admin", "Tap Partners"}, []string{"Open /admin"}, []string{"Open /admin"}},
	} {
		if got := howFrom(c.prev, c.how); !slices.Equal(got, c.want) {
			t.Errorf("howFrom(%q, %q) = %q", c.prev, c.how, got)
		}
	}
	wt := &store.Walkthrough{Version: 3, Manifest: store.WalkthroughManifest{
		Sections: []store.WalkthroughSection{{ID: "admin", Title: "Admin"}},
		Screens: []store.WalkthroughScreen{{ID: "a", Section: "admin", Title: "Admin", Say: "Home", How: []string{"Open /admin"}, ImageID: 5},
			{ID: "b", Section: "admin", Title: "Partners", Say: "All of them", How: []string{"Open /admin", "Tap Partners"}}}}}
	g := guideOf("", []string{"a", "missing", "b"}, wt)
	if g.where != "Admin → Partners" || g.line != "Where to find it: Admin → Partners." || len(g.screens) != 2 || g.version != 3 ||
		g.words != "1. Admin: Open /admin. Home.\n2. Partners: Tap Partners. All of them." {
		raw, _ := json.Marshal(g.screens)
		t.Fatalf("the guide is %+v %s", g, raw)
	}
	if g := guideOf("Admin → Partners.", nil, nil); g.line != "Where to find it: Admin → Partners." || g.screens != nil || g.words != "" {
		t.Fatalf("a guide of where alone is %+v", g)
	}
}

// listingGitHub is the fake GitHub that lists a folder, as githubapp.App's
// Dir does: each file's blob and size.
type listingGitHub struct{ *fakeGitHub }

func (g listingGitHub) Dir(_ context.Context, repo, _, path string) ([]githubapp.Entry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []githubapp.Entry
	for p, c := range g.repos[repo].files {
		if strings.HasPrefix(p, path+"/") {
			out = append(out, githubapp.Entry{Path: p, Type: "file", SHA: githubapp.BlobSHA(c), Size: len(c)})
		}
	}
	return out, nil
}

// pngReads is how many of the walkthrough's pictures were read.
func (g *fakeGitHub) pngReads() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, p := range g.fileReads {
		if strings.HasSuffix(p, ".png") {
			n++
		}
	}
	return n
}

// Where GitHub lists the walkthrough's folder, a picture RAK keeps is not
// read again, and a walkthrough the same as the last is not kept again; a
// screen shot again is.
func TestAWalkthroughsPicturesAreReadOnce(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Partners are approved before they sell.")
	eng := New(e.config("w1"), e.st, e.pf, listingGitHub{e.gh})
	files := partnersWalkthrough(t)
	e.pf.scripts = []runScript{{status: success.status, cost: success.cost, pr: true, polls: 3, paths: pathsOf(files), put: files}}
	e.runAll(eng)
	if n := e.gh.pngReads(); n != 4 {
		t.Fatalf("%d pictures read", n)
	}
	change := func(desc string, put map[string][]byte) {
		ctx := context.Background()
		ch, _ := e.st.ProposeChange(ctx, e.project.ID, desc)
		_, _ = e.st.AcceptChange(ctx, ch.ID)
		b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
		if err != nil {
			t.Fatal(err)
		}
		e.build = b
		e.pf.scripts = []runScript{{status: success.status, cost: success.cost, pr: true, polls: 3, paths: pathsOf(put), put: put}}
		e.runAll(eng)
	}
	change("Bigger prices.", map[string][]byte{"frontend/src/App.jsx": []byte("x")})
	if n, vs := e.gh.pngReads(), e.st.Walkthroughs(e.project.ID); n != 4 || len(vs) != 1 {
		t.Fatalf("%d pictures read, %d versions", n, len(vs))
	}
	change("Pending in red.", map[string][]byte{store.ShotPath("pending"): testPNG(t, color.RGBA{220, 0, 0, 255})})
	vs := e.st.Walkthroughs(e.project.ID)
	if n := e.gh.pngReads(); n != 5 || len(vs) != 2 || vs[1].Version != 2 {
		t.Fatalf("%d pictures read, %d versions", n, len(vs))
	}
	if a, b := vs[0].Manifest.Screens[3].ImageID, vs[1].Manifest.Screens[3].ImageID; a == b || vs[0].Manifest.Screens[0].ImageID != vs[1].Manifest.Screens[0].ImageID {
		t.Fatalf("the pictures of the two versions: %d %d", a, b)
	}
}
