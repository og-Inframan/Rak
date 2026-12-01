package orchestrator

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/android"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// Going back to an earlier version (restore.go), with the fakes' GitHub
// restoring a commit's files and Inframan moving the app's traffic.

// RestoreFiles is the fake's githubapp.App.RestoreFiles: the commit's files
// again, but the kept ones and the files given, one commit on the head. The
// commit is released as a merge is: a pull request of it, merged, is listed
// among the repository's merges.
func (g *fakeGitHub) RestoreFiles(_ context.Context, repo, branch, from string, keep []string, files map[string][]byte, message string) (string, bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.repos[repo]
	if !ok || branch != "main" {
		return "", false, &githubapp.Error{Status: 404, Message: "Not Found"}
	}
	var then map[string][]byte
	for sha, snap := range g.snaps {
		if strings.HasPrefix(sha, from) {
			then = snap
		}
	}
	if then == nil {
		return "", false, &githubapp.Error{Status: 422, Message: "No commit found for SHA: " + from}
	}
	kept := func(p string) bool {
		for _, k := range keep {
			if k == p || (strings.HasSuffix(k, "/") && strings.HasPrefix(p, k)) {
				return true
			}
		}
		return false
	}
	want := map[string][]byte{}
	for p, c := range then {
		if !kept(p) {
			want[p] = c
		}
	}
	for p, c := range r.files {
		if kept(p) {
			want[p] = c
		}
	}
	for p, c := range files {
		want[p] = c
	}
	same := len(want) == len(r.files)
	for p, c := range want {
		if !bytes.Equal(r.files[p], c) {
			same = false
		}
	}
	if same {
		return r.head, false, nil
	}
	paths := changedPaths(r.files, want)
	r.files = want
	g.messages = append(g.messages, message)
	g.commits++
	sha := g.newSHA()
	g.moveHead(r, sha)
	r.log = append(r.log, ghCommit{sha: sha, paths: paths})
	n := g.nextPR
	g.nextPR++
	r.prs[n] = &ghPR{pr: githubapp.PullRequest{Number: n, State: "closed", Merged: true, MergeSHA: sha, Title: message}}
	return sha, true, nil
}

// RevertHead is the fake's githubapp.App.RevertHead: the commit's parent's
// files again, one commit on it.
func (g *fakeGitHub) RevertHead(_ context.Context, repo, branch, sha, message string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.repos[repo]
	if r == nil || r.head != sha {
		return "", &githubapp.Error{Status: 409, Message: "main has moved on"}
	}
	parent := g.snaps[g.parents[sha]]
	was := r.files
	r.files = map[string][]byte{}
	for p, c := range parent {
		r.files[p] = c
	}
	g.messages = append(g.messages, message)
	g.commits++
	back := g.newSHA()
	g.moveHead(r, back)
	r.log = append(r.log, ghCommit{sha: back, paths: changedPaths(was, r.files)})
	return back, nil
}

// changedPaths are the paths a commit from was to is changes, in order: the
// fake's log of main keeps them (ChangedFiles reads it).
func changedPaths(was, is map[string][]byte) []string {
	var out []string
	for p, c := range is {
		if old, ok := was[p]; !ok || !bytes.Equal(old, c) {
			out = append(out, p)
		}
	}
	for p := range was {
		if _, ok := is[p]; !ok {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// Revisions, ServeRevision and ServeLatest are the fake's inframan.Traffic:
// the app's releases as revisions (rev-<n>), the newest that deployed
// serving unless one was fixed.
func (f *fakePlatform) Revisions(ctx context.Context, appID string) ([]inframan.Revision, error) {
	rels, err := f.Releases(ctx, appID)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "Revisions "+appID)
	out := []inframan.Revision{}
	serving := false
	for _, r := range rels {
		rev := inframan.Revision{ID: fmt.Sprintf("rev-%d", r.Revision), Number: r.Revision, Commit: r.Commit, Status: "failed"}
		if r.Status == "succeeded" {
			rev.Status = "retired"
			if !serving {
				rev.Status, rev.TrafficWeight, serving = "active", 100, true
			}
		}
		out = append(out, rev)
	}
	return out, nil
}

func (f *fakePlatform) ServeRevision(_ context.Context, appID, revisionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "Traffic fixed "+revisionID)
	return nil
}

func (f *fakePlatform) ServeLatest(_ context.Context, appID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "Traffic latest")
	return nil
}

// changedApp is the env's project live and then changed (the change's merge
// holding a page of its own), its two versions kept: it returns the change.
func (e *env) changedApp() store.ChangeRequest {
	e.t.Helper()
	ch := e.liveProject("Add a reviews page.")
	e.gh.mu.Lock()
	r := e.gh.repos["rak-apps/bakery"]
	r.files["frontend/src/Reviews.jsx"] = []byte("export default function Reviews() {}\n")
	r.files["backend/app.yaml"] = []byte("collections: {orders: {}, reviews: {}}\n")
	e.gh.mu.Unlock()
	e.runAll(e.engine("w1"))
	if p, b := e.reload(); p.Status != store.ProjectLive || b.Status != store.BuildSucceeded {
		e.t.Fatalf("the change did not go live: %+v %+v", p, b)
	}
	return ch
}

func (e *env) versionsNow() []store.Version {
	e.t.Helper()
	vs, err := e.st.VersionsOf(context.Background(), e.project.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return vs
}

func TestBuildsKeepTheVersionsTheyPutLive(t *testing.T) {
	e := newEnv(t)
	ch := e.changedApp()
	vs := e.versionsNow()
	if len(vs) != 2 {
		t.Fatalf("versions %+v", vs)
	}
	change, first := vs[0], vs[1]
	merges := e.gh.mergedSHAs("rak-apps/bakery")
	if first.Kind != store.VersionStep || first.Title != "Bakery" || first.Commit != merges[0] || first.Revision != 1 || first.SpecID != e.spec.ID {
		t.Fatalf("the first version %+v", first)
	}
	if change.Kind != store.VersionChange || change.ChangeID != ch.ID || change.ChangeStep != 1 || change.Commit != merges[1] ||
		change.Revision != 2 || change.Title != "Add a reviews page." {
		t.Fatalf("the change's version %+v", change)
	}
	if live, _ := store.LiveVersion(vs); live.ID != change.ID {
		t.Fatalf("live %+v", live)
	}
}

func TestGoingBackMakesMainTheEarlierVersionAndUndoesWhatCameAfter(t *testing.T) {
	e := newEnv(t)
	ch := e.changedApp()
	ctx := context.Background()
	vs := e.versionsNow()
	first := vs[1]
	before := e.gh.file("rak-apps/bakery", "inframan.yaml")
	firstApp := string(e.gh.snaps[first.Commit]["backend/app.yaml"])

	r, b, err := e.st.QueueRestore(ctx, e.project.ID, first.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	e.build = b
	e.runAll(e.engine("w2"))
	p, b := e.reload()
	if b.Status != store.BuildSucceeded || p.Status != store.ProjectLive || p.Error != "" {
		t.Fatalf("the going back %+v, project %+v (%v)", b, p, e.messages(b.ID))
	}
	// main is the first version's code, but what RAK keeps current.
	repo := "rak-apps/bakery"
	if e.gh.file(repo, "frontend/src/Reviews.jsx") != "" || e.gh.file(repo, "backend/app.yaml") != firstApp {
		t.Fatalf("main is not the first version's code: %v", e.messages(b.ID))
	}
	if e.gh.file(repo, "inframan.yaml") != before {
		t.Fatal("the going back changed inframan.yaml")
	}
	changes := e.gh.file(repo, "CHANGES.md")
	if !strings.Contains(changes, "Add a reviews page.") || !strings.Contains(changes, "_Undone") ||
		!strings.Contains(changes, "Went back to an earlier version") || !strings.Contains(changes, "- Add a reviews page.") {
		t.Fatalf("CHANGES.md = %q", changes)
	}
	// The visitors went to the first version's release at once, then to the
	// newest again once the going back's own was out.
	traffic := e.pf.callsWith("Traffic")
	if len(traffic) != 2 || traffic[0] != "Traffic fixed rev-1" || traffic[1] != "Traffic latest" {
		t.Fatalf("traffic %v", traffic)
	}
	vs = e.versionsNow()
	if len(vs) != 3 || vs[0].Kind != store.VersionRestore || vs[0].Restores != first.ID || vs[0].Revision != 3 ||
		vs[0].Commit != e.gh.mergedSHAs(repo)[2] || !vs[1].Undone() || vs[2].Undone() {
		t.Fatalf("versions %+v", vs)
	}
	if c, _ := e.st.Change(ctx, ch.ID); c.UndoneFrom != 1 || c.UndoneAt == nil {
		t.Fatalf("the change %+v", c)
	}
	got, _ := e.st.RestoreOfBuild(ctx, b.ID)
	if got.ID != r.ID || got.Status != store.RestoreDone {
		t.Fatalf("the going back %+v", got)
	}
	notices, _ := e.st.MessagesAfter(ctx, e.project.ID, 0, store.KindNotice)
	last := notices[len(notices)-1]
	if !strings.Contains(last.Text, "Your app is back to “Bakery”") || !strings.Contains(string(last.Data), `"event":"restored"`) {
		t.Fatalf("the notice %+v", last)
	}
	// The next change builds on the earlier version, and CHANGES.md still
	// says what was undone.
	next, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	next, _ = e.st.AcceptChange(ctx, next.ID)
	e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: next.ID})
	e.runAll(e.engine("w3"))
	if changes := e.gh.file(repo, "CHANGES.md"); !strings.Contains(changes, "_Undone") || !strings.Contains(changes, "rupees") ||
		!strings.Contains(changes, "Went back to an earlier version") {
		t.Fatalf("CHANGES.md after the next change = %q", changes)
	}
	if e.gh.file(repo, "frontend/src/Reviews.jsx") != "" {
		t.Fatal("the undone change came back")
	}
}

func TestAGoingBackThatDoesNotGoLivePutsEverythingBack(t *testing.T) {
	e := newEnv(t)
	e.changedApp()
	ctx := context.Background()
	repo := "rak-apps/bakery"
	vs := e.versionsNow()
	head := e.gh.repos[repo].head
	files := map[string]string{}
	for p, c := range e.gh.snaps[head] {
		files[p] = string(c)
	}
	// The first build's merge, the change's, and the going back's: its
	// release fails.
	e.pf.releases = []string{"succeeded", "succeeded", "failed"}
	_, b, err := e.st.QueueRestore(ctx, e.project.ID, vs[1].ID, "")
	if err != nil {
		t.Fatal(err)
	}
	e.build = b
	e.runAll(e.engine("w2"))
	p, b := e.reload()
	if b.Status != store.BuildFailed || p.Status != store.ProjectLive || !strings.Contains(b.Error, "The release of the earlier version failed") ||
		!strings.Contains(b.Error, "RAK put main back as it was.") {
		t.Fatalf("the going back %+v, project %+v", b, p)
	}
	for path, c := range files {
		if e.gh.file(repo, path) != c {
			t.Fatalf("%s is not as it was", path)
		}
	}
	if e.gh.file(repo, "frontend/src/Reviews.jsx") == "" {
		t.Fatal("the change's page is gone")
	}
	traffic := e.pf.callsWith("Traffic")
	if len(traffic) != 2 || traffic[1] != "Traffic latest" {
		t.Fatalf("traffic %v", traffic)
	}
	for _, v := range e.versionsNow() {
		if v.Undone() || v.Kind == store.VersionRestore {
			t.Fatalf("a version %+v", v)
		}
	}
	got, _ := e.st.RestoreOfBuild(ctx, b.ID)
	if got.Status != store.RestoreFailed || got.Error == "" {
		t.Fatalf("the going back %+v", got)
	}
	notices, _ := e.st.MessagesAfter(ctx, e.project.ID, 0, store.KindNotice)
	last := notices[len(notices)-1]
	if !strings.Contains(last.Text, "RAK could not take your app back to “Bakery”") || !strings.Contains(last.Text, "Your app is as it was.") {
		t.Fatalf("the notice %+v", last)
	}
}

// A going back whose release is out but whose server never boots (the
// earlier app.yaml refused by the engine, say) is no release to fix: the
// builder is not run, and the app is put back as it was.
func TestAGoingBackWhoseServerCannotBootPutsEverythingBack(t *testing.T) {
	e := newEnv(t)
	e.changedApp()
	ctx := context.Background()
	repo := "rak-apps/bakery"
	vs := e.versionsNow()
	head := e.gh.repos[repo].head
	files := map[string]string{}
	for p, c := range e.gh.snaps[head] {
		files[p] = string(c)
	}
	e.healthMu.Lock()
	e.healthBodies = []string{`{"status":"ok","database":"failed","error":"` + tiffinBoot + `"}`}
	e.healthMu.Unlock()
	_, b, err := e.st.QueueRestore(ctx, e.project.ID, vs[1].ID, "")
	if err != nil {
		t.Fatal(err)
	}
	e.build = b
	runs := len(e.pf.inputs())
	e.runAll(e.engine("w2"))
	p, b := e.reload()
	if b.Status != store.BuildFailed || p.Status != store.ProjectLive ||
		!strings.Contains(b.Error, "The release of the earlier version failed: the app's server could not start") ||
		!strings.Contains(b.Error, "RAK put main back as it was.") {
		t.Fatalf("the going back %+v, project %+v (%v)", b, p, e.messages(b.ID))
	}
	for _, other := range e.builds() {
		if other.Kind == store.BuildFix {
			t.Fatalf("a going back was given to the builder to fix: %s", e.kinds())
		}
	}
	if len(e.pf.inputs()) != runs {
		t.Fatal("the builder ran for a going back")
	}
	for path, c := range files {
		if e.gh.file(repo, path) != c {
			t.Fatalf("%s is not as it was", path)
		}
	}
	for _, v := range e.versionsNow() {
		if v.Undone() || v.Kind == store.VersionRestore {
			t.Fatalf("a version %+v", v)
		}
	}
}

// Online payments connected after a version (RAK's own edit of app.yaml,
// web/app_payments.go) stay on when the app goes back to it: its keys are in
// inframan.yaml, which is kept, and RAK says it is connected.
func TestAGoingBackKeepsTheAppsPaymentsAsTheyAreNow(t *testing.T) {
	e := newEnv(t)
	e.changedApp()
	ctx := context.Background()
	repo := "rak-apps/bakery"
	on, changed, err := template.ApplyPaymentsSwitch([]byte(e.gh.file(repo, template.AppYAMLPath)))
	if err != nil || !changed {
		t.Fatalf("the switch: %v %v", changed, err)
	}
	// The owner connects their Razorpay account, and a change goes live after.
	if _, err := e.gh.PutFiles(ctx, repo, "main", map[string][]byte{template.AppYAMLPath: on}, "RAK: online payments on"); err != nil {
		t.Fatal(err)
	}
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	e.gh.mu.Lock()
	e.gh.repos[repo].files["frontend/src/Prices.jsx"] = []byte("export default function Prices() {}\n")
	e.gh.bySHA = true
	e.gh.mu.Unlock()
	e.runAll(e.engine("w2"))
	vs := e.versionsNow()
	if len(vs) != 3 {
		t.Fatalf("versions %+v", vs)
	}
	reviews := vs[1]
	then := e.gh.snaps[reviews.Commit][template.AppYAMLPath]
	if len(then) == 0 || bytes.Contains(then, []byte("payments")) {
		t.Fatalf("the version gone back to has app.yaml %q", then)
	}
	_, b, err := e.st.QueueRestore(ctx, e.project.ID, reviews.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	e.build = b
	e.runAll(e.engine("w3"))
	if p, b := e.reload(); b.Status != store.BuildSucceeded || p.Status != store.ProjectLive {
		t.Fatalf("the going back %+v, project %+v (%v)", b, p, e.messages(b.ID))
	}
	want, _, _ := template.ApplyPaymentsSwitch(then)
	if got := e.gh.file(repo, template.AppYAMLPath); got != string(want) {
		t.Fatalf("app.yaml after going back:\n%s\nwant:\n%s", got, want)
	}
	if e.gh.file(repo, "frontend/src/Prices.jsx") != "" {
		t.Fatal("the change after the version is still there")
	}
}

func TestGoingBackKeepsWhatRAKKeepsCurrent(t *testing.T) {
	keep := restoreKeep(store.Project{Backend: store.BackendEngine})
	for _, want := range []string{"inframan.yaml", ".rak/", "SPEC.md", "CHANGES.md", "frontend/src/rak/apps.js", "frontend/src/rak/apps.json", "Dockerfile",
		"frontend/public/uploads/", "frontend/src/rak/domains.json"} {
		found := false
		for _, k := range keep {
			found = found || k == want
		}
		if !found {
			t.Fatalf("%s is not kept: %v", want, keep)
		}
	}
	for _, k := range restoreKeep(store.Project{Backend: store.BackendGo}) {
		if k == "Dockerfile" {
			t.Fatal("a Go app's Dockerfile is the builder's, and goes back with it")
		}
	}
	if androidAssetLinks != android.AssetLinksPath {
		t.Fatalf("the Android link is %s, not %s", androidAssetLinks, android.AssetLinksPath)
	}
	// The owner's images are committed once (assets.go), and listed in
	// .rak/uploads.md, which is kept: they are kept with it.
	if !strings.HasPrefix(store.AssetsManifest, ".rak/") {
		t.Fatalf("the images' list %s is not under .rak/, which a going back keeps", store.AssetsManifest)
	}
}

// A steps build's run keeps each step it puts live as a version of its own,
// its merge and release with it.
func TestAStepsRunKeepsEachStepAsAVersion(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.runAll(e.engine("w1"))
	vs := e.versionsNow()
	merges := e.gh.mergedSHAs("rak-apps/bakery")
	if len(vs) != 3 || len(merges) != 3 {
		t.Fatalf("versions %+v, merges %v", vs, merges)
	}
	for i, want := range []string{"Step 3 of 3: See the orders", "Step 2 of 3: Order a cake", "Step 1 of 3: "} {
		v := vs[i]
		if !strings.HasPrefix(v.Title, want) || v.Step != 3-i || v.Commit != merges[2-i] || v.Revision == 0 || v.Kind != store.VersionStep {
			t.Fatalf("version %d %+v", i, v)
		}
	}
	// Step 2 can be gone back to: the app has the server it had then.
	p := e.project1()
	if why := store.RestoreProblem(p, vs, vs[1]); why != "" && !strings.Contains(why, "server") {
		t.Fatalf("going back to step 2: %q", why)
	}
}
