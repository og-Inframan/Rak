package orchestrator

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
)

// A project's repository declares two applications (template.BuilderApplication):
// the app, whose first release installs its database and builds its images,
// and the builder alone, released in a minute. The builder writes code once
// its own application's release serves, whatever the app's is doing; the
// app's releases are what the release and smoke stages wait for.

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

func TestANewProjectMakesTwoApplicationsAndBuildsWithoutWaitingForTheApp(t *testing.T) {
	e := newEnv(t)
	// The starter app's first release is still running, and stays so: the
	// database being installed, the images built.
	e.pf.firstRelease = "pending"
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	if names := []string{e.pf.made[0].Name, e.pf.made[1].Name}; !slices.Equal(names, []string{"bakery", "bakery-builder"}) {
		t.Fatalf("applications made %v", names)
	}
	// The run was started on the builder's application's agent, and
	// nothing before it asked how the app's release was going.
	before := e.pf.callsBefore("RunAgent")
	if len(before) == len(e.pf.calls) {
		t.Fatalf("no run was started: %v", e.pf.calls)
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
	// Once the pull request merged, the app's release of the merge is what
	// was waited for, and the builder's application was never asked.
	if app, builder := releasesAsked(e.pf.calls); app == 0 || builder != 0 {
		t.Fatalf("the app's releases were read %d times and the builder's %d", app, builder)
	}
	if b.Revision != 2 {
		t.Fatalf("the build's release is %d", b.Revision)
	}
}

func TestTheReleaseStageWaitsForTheAppsReleaseOfTheMerge(t *testing.T) {
	e := newEnv(t)
	// The merge's release is pending for its first six looks: the app's
	// first release, of the starter, still running ahead of it.
	e.pf.firstRelease = "pending"
	e.pf.releaseAfter = 6
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	app, builder := releasesAsked(e.pf.calls)
	if app < 7 || builder != 0 {
		t.Fatalf("the app's releases were read %d times and the builder's %d", app, builder)
	}
	if !hasLine(e.messages(b.ID), "release: Release 2 is out.") {
		t.Fatalf("events %v", e.messages(b.ID))
	}
	// The address the app went live at is the app's web service's.
	if p := e.project1(); p.LiveURL != "https://web-bakery.prod-1234abcd.inframan.live" {
		t.Fatalf("live at %q", p.LiveURL)
	}
}

func TestAFailedReleaseIsReadFromTheApp(t *testing.T) {
	e := newEnv(t)
	e.pf.releases = []string{"failed", "succeeded"}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	if len(bs) != 2 || bs[1].Kind != store.BuildFix || bs[1].Status != store.BuildSucceeded {
		t.Fatalf("builds %+v", bs)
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
	if e.pf.created != 2 {
		t.Fatalf("applications made %d: a fix makes none", e.pf.created)
	}
}

// A project made before has one application holding both, from a repository
// whose inframan.yaml declares one: it is built as before, and no builder's
// application is asked for.
func TestAProjectWithOneApplicationIsBuiltAsBefore(t *testing.T) {
	e := newEnv(t)
	e.pf.oneApp = true
	first := e.build
	ch := e.liveProject("Add a gallery of cakes to the home page.")
	p, _ := e.reload()
	if p.BuilderAppID != "" || p.AppID != "app-bakery" || p.BuilderServiceID != "svc-bakery-builder" {
		t.Fatalf("project %+v", p)
	}
	if e.pf.creates != 1 || len(e.pf.made) != 1 || e.pf.made[0].Name != "bakery" {
		t.Fatalf("CreateApplication asked %d times, made %+v", e.pf.creates, e.pf.made)
	}
	if hasLine(e.messages(first.ID), "Making the app's builder") || !hasLine(e.messages(first.ID), "builder: The builder is ready.") {
		t.Fatalf("events %v", e.messages(first.ID))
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
	e.pf.oneApp = true
	ctx := context.Background()
	// The repository and the application made, the builder not recorded.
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
	if p.BuilderAppID != "" || p.BuilderServiceID != "svc-bakery-builder" || e.pf.creates != 1 {
		t.Fatalf("project %+v, CreateApplication asked %d times", p, e.pf.creates)
	}
}

// A new project's build that stopped between its two applications makes the
// builder's on its next claim, and the app's only once.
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
}

// inframanInput is what the app stage asks of CreateApplication for name.
func inframanInput(name, repo string) inframan.CreateApplicationInput {
	return inframan.CreateApplicationInput{Name: name, Repository: repo, Branch: "main", InfrastructureID: "infra-prod",
		PipelineID: "pl-rak", GitHubAppID: "3"}
}

// What the builder's own application saves: in one application, the
// builder is not released until the app's first release is, and the build
// waits for it; in its own, the same first release still running holds
// nothing up (TestANewProjectMakesTwoApplicationsAndBuildsWithoutWaitingForTheApp).
func TestABuilderInTheAppsApplicationWaitsForTheAppsFirstRelease(t *testing.T) {
	e := newEnv(t)
	e.pf.oneApp = true
	e.pf.firstRelease = "pending"
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	if b.Status != store.BuildFailed || b.Stage != store.StageBuilder ||
		b.Error != "The builder was not ready after 20 minutes. No release of it has served yet." || len(e.pf.runs) != 0 {
		t.Fatalf("build %+v, runs %d", b, len(e.pf.runs))
	}
}
