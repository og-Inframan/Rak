package orchestrator

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// A project of several apps (docs/plans/several-apps.md): its repository
// says them (inframan.yaml's auto_domain_names, the frontend's apps.json and
// apps.js), its builder is told them, and each release's addresses are kept.

var bakeryApps = []store.App{
	{Name: "partner", Title: "Partner app", For: "Shops that sell Ana's cakes take their orders."},
	{Name: "admin", Title: "Owner", For: "Ana runs the bakery."},
}

const (
	partnerURL = "https://partner-bakery.prod-1234abcd.inframan.live"
	adminURL   = "https://admin-bakery.prod-1234abcd.inframan.live"
)

// newAppsEnv is newEnv's project with its spec giving it bakeryApps.
func newAppsEnv(t *testing.T) *env {
	t.Helper()
	e := newBareEnv(t)
	ctx := context.Background()
	sp, err := e.st.ProposeSpec(ctx, e.project.ID, store.SpecWebApp, "Bakery", "Cakes, ordered online.", specMarkdown, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.SetSpecApps(ctx, sp.ID, bakeryApps); err != nil {
		t.Fatal(err)
	}
	if e.spec, err = e.st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	if e.build, err = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildInitial, SpecID: e.spec.ID}); err != nil {
		t.Fatal(err)
	}
	return e
}

// checkRepoApps says the repository holds apps: web served at their
// addresses, apps.json theirs (with the addresses given) and apps.js the
// template's.
func (e *env) checkRepoApps(apps []store.App) {
	e.t.Helper()
	file := []byte(e.gh.file(bakeryRepo, "inframan.yaml"))
	if _, changed, err := template.ApplyAppNames(file, "bakery", store.AppNames(apps)); err != nil || changed {
		e.t.Fatalf("inframan.yaml does not serve the apps %v: changed %v, %v\n%s", store.AppNames(apps), changed, err, file)
	}
	if got, want := e.gh.file(bakeryRepo, template.AppsJSONFile), string(template.AppsJSON(templateApps(apps))); got != want {
		e.t.Fatalf("apps.json is\n%s\nwant\n%s", got, want)
	}
	if e.gh.file(bakeryRepo, template.AppsJSFile) != string(template.AppsJS()) {
		e.t.Fatal("apps.js is not the template's")
	}
}

// withURLs is apps with the addresses the fake platform gives them.
func withURLs(apps []store.App) []store.App {
	out := append([]store.App{}, apps...)
	for i := range out {
		out[i].URL = "https://" + out[i].Name + "-bakery.prod-1234abcd.inframan.live"
	}
	return out
}

// A first build renders its apps with the template, its builder is told of
// them, and the release that puts it live gives each its address, which is
// kept; the go commit writes nothing of them again.
func TestAFirstBuildOfAProjectWithApps(t *testing.T) {
	e := newAppsEnv(t)
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	e.checkRepoApps(bakeryApps)
	if got := e.gh.committed[0]; !slices.Contains(got, template.AppsJSONFile) || !slices.Contains(got, template.AppsJSFile) ||
		!slices.Contains(got, "inframan.yaml") {
		t.Fatalf("the template's commit wrote %v", got)
	}
	for i, paths := range e.gh.committed[1:] {
		if slices.Contains(paths, template.AppsJSONFile) || slices.Contains(paths, "inframan.yaml") {
			t.Fatalf("commit %q wrote the apps again: %v", e.gh.messages[i+1], paths)
		}
	}
	in := e.pf.inputs()[0]
	section := buildtask.AppsOf(store.Project{Apps: bakeryApps}).Section()
	if !strings.Contains(in, "\n\n"+section+"\n\n"+buildtask.IDLine("t1")) {
		t.Fatalf("the builder was not told the apps: %q", in)
	}
	if p := e.project1(); !slices.Equal(p.Apps, withURLs(bakeryApps)) {
		t.Fatalf("the apps kept are %+v", p.Apps)
	}
	if !hasLine(e.messages(b.ID), "repo: Gave the app's repository the project's other apps, each at its own address: partner and admin.") {
		t.Fatalf("events %v", e.messages(b.ID))
	}
}

// A project given apps by a change has them written before its builder
// runs, in a commit Inframan releases (its section changed), whose release
// of the builder is not waited for; its builder is told them, and the
// release keeps their addresses. The next build writes them into apps.json;
// the one after has nothing to write.
func TestAChangeThatGivesAProjectAppsWritesThem(t *testing.T) {
	e := newEnv(t)
	c := e.livePlan(store.ChangePlan{Title: "Partners", Description: "Shops sell Ana's cakes.",
		Steps: []store.ChangeStep{{Title: "A partner app", Description: "Shops take orders in the partner app."}},
		Apps:  bakeryApps[:1]})
	if p := e.project1(); len(p.Apps) != 1 {
		t.Fatalf("the change gave the project %+v", p.Apps)
	}
	commits := len(e.gh.messages)
	_, builderBefore := releasesAsked(e.pf.calls)
	runsBefore := len(e.pf.runs)
	e.runAll(e.engine("w1"))
	if ch := e.change(c.ID); ch.Status != store.ChangeDone {
		t.Fatalf("the change is %s", ch.Status)
	}
	i := slices.Index(e.gh.messages[commits:], appsMessage)
	if i < 0 || !slices.Equal(e.gh.committed[commits+i], []string{template.AppsJSONFile, "inframan.yaml"}) {
		t.Fatalf("commits %q, of %q", e.gh.messages[commits:], e.gh.committed[commits:])
	}
	if slices.Contains(e.gh.messages, instructionsMessage) {
		t.Fatal("the builders' instructions were written, up to date")
	}
	if _, builder := releasesAsked(e.pf.calls); builder != builderBefore {
		t.Fatalf("the builder's releases were read %d times", builder-builderBefore)
	}
	e.checkRepoApps(bakeryApps[:1])
	in := e.pf.inputs()[runsBefore]
	section := buildtask.AppsOf(store.Project{LiveURL: "https://web-bakery.prod-1234abcd.inframan.live", Apps: bakeryApps[:1]}).Section()
	if !strings.Contains(in, "\n\n"+section+"\n\n"+buildtask.IDLine("t1")) {
		t.Fatalf("the builder was not told the apps: %q", in)
	}
	if p := e.project1(); !slices.Equal(p.Apps, withURLs(bakeryApps[:1])) {
		t.Fatalf("the apps kept are %+v", p.Apps)
	}
	lines := e.messages(e.build.ID)
	if !hasLine(lines, "builder: Gave the app's repository the project's other apps, each at its own address: partner.") ||
		hasLine(lines, "Brought the builder's instructions") {
		t.Fatalf("events %v", lines)
	}

	// The next build: apps.json with the address, a commit that releases
	// nothing; then nothing to write.
	ctx := context.Background()
	for n := 0; n < 2; n++ {
		ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the prices in bold.")
		ch, _ = e.st.AcceptChange(ctx, ch.ID)
		e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
		before := len(e.gh.messages)
		e.runAll(e.engine("w1"))
		wrote := slices.Index(e.gh.messages[before:], appsMessage+skipCI)
		switch {
		case n == 0 && (wrote < 0 || !slices.Equal(e.gh.committed[before+wrote], []string{template.AppsJSONFile})):
			t.Fatalf("commits %q, of %q", e.gh.messages[before:], e.gh.committed[before:])
		case n == 1 && slices.ContainsFunc(e.gh.messages[before:], func(m string) bool { return strings.HasPrefix(m, appsMessage) }):
			t.Fatalf("the apps were written again: %q", e.gh.messages[before:])
		}
		e.checkRepoApps(withURLs(bakeryApps[:1]))
	}
}

// A project of one app built before several apps (no apps.json) is given
// nothing; one whose repository has an apps.js of before is given the
// template's.
func TestAProjectOfOneAppIsGivenNothing(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	e.gh.mu.Lock()
	files := e.gh.repos[bakeryRepo].files
	delete(files, template.AppsJSONFile)
	delete(files, template.AppsJSFile)
	e.gh.mu.Unlock()
	ctx := context.Background()
	change := func() {
		ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
		ch, _ = e.st.AcceptChange(ctx, ch.ID)
		e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
		e.runAll(e.engine("w1"))
	}
	change()
	if e.gh.file(bakeryRepo, template.AppsJSONFile) != "" || e.gh.file(bakeryRepo, template.AppsJSFile) != "" {
		t.Fatal("a project of one app from before was given the files of several")
	}
	if strings.Contains(e.gh.file(bakeryRepo, "inframan.yaml"), template.AppNamesKey) {
		t.Fatal("a project of one app was given more addresses")
	}
	for _, m := range e.gh.messages {
		if strings.HasPrefix(m, appsMessage) {
			t.Fatalf("commits %q", e.gh.messages)
		}
	}

	e.gh.mu.Lock()
	files[template.AppsJSONFile] = template.AppsJSON(nil)
	files[template.AppsJSFile] = []byte("export const APPS = [];\n")
	e.gh.mu.Unlock()
	before := len(e.gh.messages)
	change()
	i := slices.Index(e.gh.messages[before:], appsMessage+skipCI)
	if i < 0 || !slices.Equal(e.gh.committed[before+i], []string{template.AppsJSFile}) {
		t.Fatalf("commits %q, of %q", e.gh.messages[before:], e.gh.committed[before:])
	}
	if e.gh.file(bakeryRepo, template.AppsJSFile) != string(template.AppsJS()) {
		t.Fatal("apps.js is not the template's")
	}
}

// A background build commits its template before its spec gives it apps:
// they are written with the go commit, which releases nothing.
func TestABackgroundBuildWritesItsAppsAtGo(t *testing.T) {
	e := newBareEnv(t)
	ctx := context.Background()
	e.proposeWithSteps(bakerySteps)
	bg, _, err := e.st.PrewarmBuild(ctx, e.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.build = bg
	e.runAll(e.engine("w1"))
	if e.gh.file(bakeryRepo, template.AppsJSONFile) != string(template.AppsJSON(nil)) {
		t.Fatal("the template's apps.json is not the template's")
	}
	if _, err := e.st.SetSpecApps(ctx, e.spec.ID, bakeryApps); err != nil {
		t.Fatal(err)
	}
	e.buildWithDesign()
	if _, err := e.engine("w1").RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if b := e.build1(bg.ID); b.Status != store.BuildSucceeded {
		t.Fatalf("the build is %+v", b)
	}
	if !strings.HasPrefix(e.gh.messages[1], "RAK: the spec") || !strings.Contains(e.gh.messages[1], "[skip ci]") ||
		!slices.Contains(e.gh.committed[1], template.AppsJSONFile) || !slices.Contains(e.gh.committed[1], "inframan.yaml") {
		t.Fatalf("the go commit is %q of %v", e.gh.messages[1], e.gh.committed[1])
	}
	e.checkRepoApps(bakeryApps)
	if !strings.Contains(e.pf.inputs()[0], "- partner (Partner app): Shops that sell Ana's cakes take their orders. No address yet") {
		t.Fatalf("the builder was not told the apps: %q", e.pf.inputs()[0])
	}
	if !hasLine(e.messages(bg.ID), "go: Gave the app's repository the project's other apps, each at its own address: partner and admin.") {
		t.Fatalf("events %v", e.messages(bg.ID))
	}
	if p := e.project1(); !slices.Equal(p.Apps, withURLs(bakeryApps)) {
		t.Fatalf("the apps kept are %+v", p.Apps)
	}
}

// A steps build's run is told the apps with its first task, their
// addresses as the first build's release gave them, and the steps it puts
// live keep them.
func TestAStepsRunIsToldTheApps(t *testing.T) {
	e := newBareEnv(t)
	e.stepsInOneRun, e.pf.severalPRs = true, true
	e.proposeWithSteps(bakerySteps)
	if _, err := e.st.SetSpecApps(context.Background(), e.spec.ID, bakeryApps); err != nil {
		t.Fatal(err)
	}
	e.build = e.buildWithDesign()
	e.runAll(e.engine("w1"))
	var steps string
	for _, in := range e.pf.inputs() {
		if strings.HasPrefix(in, "This run builds ") {
			steps = in
		}
	}
	section := buildtask.AppsOf(store.Project{LiveURL: "https://web-bakery.prod-1234abcd.inframan.live", Apps: withURLs(bakeryApps)}).Section()
	if steps == "" || !strings.Contains(steps, "\n\n"+section+"\n\nThis task's id is ") {
		t.Fatalf("the steps run was asked %q", steps)
	}
	if p := e.project1(); !slices.Equal(p.Apps, withURLs(bakeryApps)) {
		t.Fatalf("the apps kept are %+v", p.Apps)
	}
}

// A fix of a project with apps is told them before its release's failure.
func TestAFixOfAProjectWithAppsIsToldThemBeforeTheFailure(t *testing.T) {
	e := newAppsEnv(t)
	e.pf.releases = []string{"failed", "succeeded"}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	if len(bs) != 2 || bs[1].Kind != store.BuildFix || bs[1].Status != store.BuildSucceeded {
		t.Fatalf("builds %+v", bs)
	}
	in := e.pf.inputs()[1]
	at, failure := strings.Index(in, "This project is more than one app"), strings.Index(in, "Release 1 (Push")
	if at < 0 || failure < at {
		t.Fatalf("the fix was asked %q", in)
	}
	if bs[1].TaskError == "" || strings.Contains(bs[1].TaskError, "This project is more than one app") {
		t.Fatalf("the fix's task error is %q", bs[1].TaskError)
	}
}
