package orchestrator

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
)

// A project's repository declares two applications (template.BuilderApplication):
// the builder alone, made and released at setup in a minute, and the app,
// made only once the builder's first pull request has merged. Making the
// app's application releases the merged branch, so its first release is
// the app's first version; the app's releases are what the release and
// smoke stages wait for, that first one and every later one.

// The app's releases asked of the platform, and the builder's.
func releasesAsked(calls []string) (app, builder int) {
	for _, c := range calls {
		switch c {
		case "Releases app-bakery":
			app++
		case "Releases app-bakery-builder":
			builder++
		}
	}
	return app, builder
}

func TestSetupMakesTheBuildersApplicationAlone(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	if names := []string{e.pf.made[0].Name, e.pf.made[1].Name}; !slices.Equal(names, []string{"bakery-builder", "bakery"}) {
		t.Fatalf("applications made %v", names)
	}
	// Before the run, setup made the builder's application and nothing of
	// the app's.
	before := e.pf.callsBefore("RunAgent")
	if len(before) == len(e.pf.calls) {
		t.Fatalf("no run was started: %v", e.pf.calls)
	}
	if !slices.Contains(before, "CreateApplication bakery-builder") || slices.Contains(before, "CreateApplication bakery") {
		t.Fatalf("before the run, the platform was asked %v", before)
	}
	if app, builder := releasesAsked(before); app != 0 || builder != 0 {
		t.Fatalf("before the run, the app's releases were read %d times and the builder's %d: %v", app, builder, before)
	}
	if run := e.pf.runs[0]; run.service != "svc-bakery-builder" {
		t.Fatalf("the run is of %s", run.service)
	}
	for svc := range e.pf.agentLooks {
		if svc != "svc-bakery-builder" {
			t.Errorf("the builder stage looked at %s", svc)
		}
	}
	// The app's application was made once the pull request had merged, and
	// the release that made it, of the merge, is the build's: the app's
	// first version. The builder's application was never asked.
	if a := e.pf.apps["app-bakery"]; a == nil || a.mergesAtCreate != 1 {
		t.Fatalf("the app's application is %+v", a)
	}
	if app, builder := releasesAsked(e.pf.calls); app == 0 || builder != 0 {
		t.Fatalf("the app's releases were read %d times and the builder's %d", app, builder)
	}
	if b.Revision != 1 {
		t.Fatalf("the build's release is %d", b.Revision)
	}
	lines := e.messages(b.ID)
	merged := slices.Index(lines, "merge: Merged the builder's pull request #1.")
	made := slices.Index(lines, "release: "+appMadeEntry)
	out := slices.Index(lines, "release: Release 1 is out.")
	if merged < 0 || made < merged || out < made || hasLine(lines, "app: Making the app on Inframan") {
		t.Fatalf("events:\n%s", strings.Join(lines, "\n"))
	}
	if e.pf.lastCreate.Name != "bakery" || e.pf.lastCreate.Namespace != "" {
		t.Fatalf("the app's application was made as %+v", e.pf.lastCreate)
	}
}

func TestTheReleaseStageWaitsForTheAppsFirstRelease(t *testing.T) {
	e := newEnv(t)
	// The release that made the app's application is pending for its first
	// six looks: its database installed, its images built.
	e.pf.releaseAfter = 6
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	app, builder := releasesAsked(e.pf.calls)
	if app < 7 || builder != 0 {
		t.Fatalf("the app's releases were read %d times and the builder's %d", app, builder)
	}
	if !hasLine(e.messages(b.ID), "release: Release 1 is out.") {
		t.Fatalf("events %v", e.messages(b.ID))
	}
	// The address the app went live at is the app's web service's.
	if p := e.project1(); p.LiveURL != "https://web-bakery.prod-1234abcd.inframan.live" {
		t.Fatalf("live at %q", p.LiveURL)
	}
}

// The first version's release failing is mended as any release's: the fix's
// merge releases the app again, found by its commit.
func TestAFailedReleaseIsReadFromTheApp(t *testing.T) {
	e := newEnv(t)
	e.pf.releases = []string{"failed", "succeeded"}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	if len(bs) != 2 || bs[1].Kind != store.BuildFix || bs[1].Status != store.BuildSucceeded {
		t.Fatalf("builds %+v", bs)
	}
	if bs[0].Revision != 1 || bs[1].Revision != 2 {
		t.Fatalf("the builds' releases are %d and %d", bs[0].Revision, bs[1].Revision)
	}
	// The fix was told the app's failure, and ran on the builder's
	// application's agent.
	if in := e.pf.inputs()[1]; !strings.Contains(in, `Service web: step "Build image" (build) failed.`) {
		t.Fatalf("the fix's input is %q", in)
	}
	for _, r := range e.pf.runs {
		if r.service != "svc-bakery-builder" {
			t.Fatalf("a run of %s", r.service)
		}
	}
	if _, builder := releasesAsked(e.pf.calls); builder != 0 {
		t.Fatalf("the builder's releases were read %d times", builder)
	}
	if failures := e.pf.callsWith("ReleaseFailure "); len(failures) == 0 || slices.ContainsFunc(failures, func(c string) bool { return c != "ReleaseFailure app-bakery" }) {
		t.Fatalf("the failure was read of %v", failures)
	}
	if e.pf.created != 2 || len(e.pf.callsWith("CreateApplication bakery")) != 2 {
		t.Fatalf("applications made %d, asked for %v: a fix makes none", e.pf.created, e.pf.callsWith("CreateApplication"))
	}
	if hasLine(e.messages(bs[1].ID), appMadeEntry) {
		t.Fatalf("the fix made the app again: %v", e.messages(bs[1].ID))
	}
}

// A build that could not make the app's application after its merge (the
// platform did not answer) is left for the next claim, which makes it once
// and finds its first release.
func TestABuildStoppedBeforeMakingTheAppMakesItOnItsNextClaim(t *testing.T) {
	e := newEnv(t)
	e.pf.createFails = map[string]int{"bakery": tries}
	ok, err := e.engine("w1").RunOnce(context.Background())
	if !ok || err == nil {
		t.Fatalf("the first claim went through: %v, %v", ok, err)
	}
	p, b := e.reload()
	if b.Stage != store.StageRelease || b.MergedSHA == "" || p.AppID != "" {
		t.Fatalf("build %+v, project %+v", b, p)
	}
	// Once its claim's lease has run out, another replica takes it.
	e.clock.Add(3 * time.Minute)
	e.runAll(e.engine("w2"))
	p, b = e.reload()
	e.checkLive(b, 1, 1)
	if b.Revision != 1 || p.AppID != "app-bakery" {
		t.Fatalf("build %+v, project %+v", b, p)
	}
	n := 0
	for _, l := range e.messages(b.ID) {
		if l == "release: "+appMadeEntry {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d events of making the app:\n%s", n, strings.Join(e.messages(b.ID), "\n"))
	}
}

// The release the app's application was made with names no commit; the
// stage takes it as the merge's only where this build made it, and goes by
// the merge's commit otherwise.
func TestTheFirstReleaseIsTheOneWithNoCommit(t *testing.T) {
	rels := []inframan.Release{
		{Revision: 3, Commit: "abc1234", Status: "pending"},
		{Revision: 2, Commit: "", Status: "succeeded"}, // a release no push made
		{Revision: 1, Commit: "", Status: "succeeded"},
	}
	if r, ok := firstRelease(rels); !ok || r.Revision != 1 {
		t.Fatalf("the first release is %+v, %v", r, ok)
	}
	if _, ok := firstRelease([]inframan.Release{{Revision: 2, Commit: "abc1234"}}); ok {
		t.Fatal("a release of a commit was taken for the first")
	}
	if r, ok := releaseOf(rels, "abc1234deadbeef"); !ok || r.Revision != 3 {
		t.Fatalf("the merge's release is %+v, %v", r, ok)
	}
}

// madeWithOneApplication makes the project one made before builders had
// applications of their own: its repository, from an inframan.yaml of one
// application, and that application, holding the builder beside the app,
// made at setup. A new project's setup makes no such thing any more.
func (e *env) madeWithOneApplication() {
	e.t.Helper()
	e.pf.oneApp = true
	ctx := context.Background()
	repo, _ := e.gh.CreateRepo(ctx, e.project.Slug, githubapp.MadeByRAK+" for "+e.project.Name+".")
	app, err := e.pf.CreateApplication(ctx, inframanInput(e.project.Slug, repo.FullName))
	if err != nil {
		e.t.Fatal(err)
	}
	p := e.project1()
	p.RepoFullName, p.AppID = repo.FullName, app.ID
	if err := e.st.UpdateProject(ctx, p); err != nil {
		e.t.Fatal(err)
	}
}

// A project made before has one application holding both, from a repository
// whose inframan.yaml declares one: it is built as before, and no builder's
// application is asked for.
func TestAProjectWithOneApplicationIsBuiltAsBefore(t *testing.T) {
	e := newEnv(t)
	e.madeWithOneApplication()
	first := e.build
	ch := e.liveProject("Add a gallery of cakes to the home page.")
	p, _ := e.reload()
	if p.BuilderAppID != "" || p.AppID != "app-bakery" || p.BuilderServiceID != "svc-bakery-builder" {
		t.Fatalf("project %+v", p)
	}
	if e.pf.creates != 1 || len(e.pf.made) != 1 || e.pf.made[0].Name != "bakery" {
		t.Fatalf("CreateApplication asked %d times, made %+v", e.pf.creates, e.pf.made)
	}
	if hasLine(e.messages(first.ID), "Making the app") || !hasLine(e.messages(first.ID), "builder: The builder is ready.") {
		t.Fatalf("events %v", e.messages(first.ID))
	}
	// Its first release was the starter's, made at setup: the merge's is
	// found by its commit.
	if b := e.build1(first.ID); b.Revision != 2 {
		t.Fatalf("the first build's release is %d", b.Revision)
	}

	// A change of the live app: nothing made, the builder run in the one
	// application, its release read there.
	creates, runs := e.pf.creates, len(e.pf.runs)
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	if b.Status != store.BuildSucceeded || p.Status != store.ProjectLive || p.BuilderAppID != "" || p.AppID != "app-bakery" {
		t.Fatalf("build %+v, project %+v", b, p)
	}
	if got, _ := e.st.Change(context.Background(), ch.ID); got.Status != store.ChangeDone {
		t.Fatalf("change %+v", got)
	}
	if e.pf.creates != creates || len(e.pf.runs) != runs+1 || e.pf.runs[runs].service != "svc-bakery-builder" {
		t.Fatalf("creates %d, runs %d", e.pf.creates, len(e.pf.runs))
	}
	if app, builder := releasesAsked(e.pf.calls); app == 0 || builder != 0 {
		t.Fatalf("the app's releases were read %d times and a builder's %d", app, builder)
	}
}

// A project from before whose build stopped between making its one
// application and recording its builder finds the builder there, and asks
// for no builder's application.
func TestAProjectFromBeforeResumedAtItsAppStageFindsItsBuilder(t *testing.T) {
	e := newEnv(t)
	e.madeWithOneApplication()
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	e.checkLive(b, 1, 1)
	if p.BuilderAppID != "" || p.BuilderServiceID != "svc-bakery-builder" || e.pf.creates != 1 {
		t.Fatalf("project %+v, CreateApplication asked %d times", p, e.pf.creates)
	}
}

// A project made before whose build stopped between its two applications,
// made then the app's first, makes the builder's on its next claim, and the
// app's only once.
func TestABuildStoppedBetweenTheTwoApplicationsMakesTheBuilders(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	repo, _ := e.gh.CreateRepo(ctx, "bakery", githubapp.MadeByRAK+" for Bakery.")
	app, err := e.pf.CreateApplication(ctx, inframanInput("bakery", repo.FullName))
	if err != nil {
		t.Fatal(err)
	}
	p := e.project1()
	p.RepoFullName, p.AppID = repo.FullName, app.ID
	if err := e.st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	e.checkLive(b, 1, 1)
	if len(e.pf.made) != 2 || e.pf.made[1].Name != "bakery-builder" || p.BuilderAppID != "app-bakery-builder" {
		t.Fatalf("made %+v, project %+v", e.pf.made, p)
	}
	if hasLine(e.messages(b.ID), appMadeEntry) {
		t.Fatalf("the app was made again: %v", e.messages(b.ID))
	}
}

// inframanInput is what the app stage asks of CreateApplication for name.
func inframanInput(name, repo string) inframan.CreateApplicationInput {
	return inframan.CreateApplicationInput{Name: name, Repository: repo, Branch: "main", InfrastructureID: "infra-prod",
		PipelineID: "pl-rak", GitHubAppID: "3"}
}

// What the builder's own application saves: in one application, the
// builder is not released until the app's first release is, and the build
// waits for it; in its own, nothing of the app is even made before the
// builder has built it (TestSetupMakesTheBuildersApplicationAlone).
func TestABuilderInTheAppsApplicationWaitsForTheAppsFirstRelease(t *testing.T) {
	e := newEnv(t)
	e.madeWithOneApplication()
	e.pf.firstRelease = "pending"
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	if b.Status != store.BuildFailed || b.Stage != store.StageBuilder ||
		b.Error != "The builder was not ready after 20 minutes. No release of it has served yet." || len(e.pf.runs) != 0 {
		t.Fatalf("build %+v, runs %d", b, len(e.pf.runs))
	}
}
