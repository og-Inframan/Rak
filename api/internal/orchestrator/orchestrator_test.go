package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/inframan-tech/inframan-go"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/store"
)

// checkLive is what a build that succeeded leaves: the project live at its
// web service's address, its applications (the app's and the builder's), one
// run of each attempt, one merge.
func (e *env) checkLive(b store.Build, runs, merges int) {
	e.t.Helper()
	p, _ := e.st.Project(context.Background(), e.project.ID)
	if p.Status != store.ProjectLive || p.LiveURL != "https://web-bakery.prod-1234abcd.inframan.live" || p.Error != "" {
		e.t.Fatalf("project = %+v", p)
	}
	if p.RepoFullName != "rak-apps/bakery" || p.AppID != "app-bakery" || p.BuilderAppID != e.builderAppID() || p.BuilderServiceID != "svc-bakery-builder" ||
		p.StepsServiceID != e.stepsServiceID() {
		e.t.Fatalf("project = %+v", p)
	}
	if b.Status != store.BuildSucceeded || b.Stage != store.StageDone || b.FinishedAt == nil || b.Error != "" {
		e.t.Fatalf("build = %+v", b)
	}
	if e.pf.created != e.appsPerProject() || e.gh.created != 1 {
		e.t.Fatalf("applications made %d, repositories made %d", e.pf.created, e.gh.created)
	}
	if len(e.pf.runs) != runs || e.gh.merges != merges {
		e.t.Fatalf("runs %d, merges %d; want %d, %d", len(e.pf.runs), e.gh.merges, runs, merges)
	}
	seen := map[string]bool{}
	for _, in := range e.pf.inputs() {
		m := in[strings.LastIndex(in, "\n")+1:]
		if seen[m] {
			e.t.Fatalf("two runs of one attempt: %q", m)
		}
		seen[m] = true
	}
}

func TestTheHappyPathEndToEnd(t *testing.T) {
	e := newEnv(t)
	start := e.clock.Now()
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	if b.Kind != store.BuildInitial || b.Attempt != 1 || b.RunID != "run-1" || b.PRNumber != 1 ||
		b.PRURL != "https://github.com/rak-apps/bakery/pull/1" || b.MergedSHA == "" || b.Revision != 1 || b.CostMicros != 2_920_000 {
		t.Fatalf("build = %+v", b)
	}
	// The repository: the template with its starter app, which releases;
	// then, at go, SPEC.md from the accepted spec (from before steps, so as
	// it is, with its kind: a spec from before kinds is a web app) and the
	// product brief, in a commit that releases nothing.
	if e.gh.commits != 2 || e.gh.file("rak-apps/bakery", "SPEC.md") != strings.TrimSpace(specMarkdown)+"\n\n"+kindSection(store.Spec{}) {
		t.Fatalf("commits %d, SPEC.md %q", e.gh.commits, e.gh.file("rak-apps/bakery", "SPEC.md"))
	}
	if !strings.Contains(e.gh.file("rak-apps/bakery", "inframan.yaml"), "application: bakery") ||
		!strings.Contains(e.gh.file("rak-apps/bakery", "README.md"), "bakery") ||
		e.gh.file("rak-apps/bakery", "frontend/package.json") == "" || e.gh.file("rak-apps/bakery", "backend/main.go") == "" {
		t.Fatalf("the template was not committed")
	}
	if strings.Contains(e.gh.messages[0], "[skip ci]") || !strings.Contains(e.gh.messages[1], "[skip ci]") {
		t.Fatalf("commit messages %q", e.gh.messages)
	}
	if got := strings.Join(e.gh.committed[1], " "); got != "PRODUCT.md SPEC.md" {
		t.Fatalf("the go commit wrote %s", got)
	}
	if len(e.builds()) != 1 {
		t.Fatalf("a spec from before steps was built in %d builds", len(e.builds()))
	}
	if in := e.pf.inputs()[0]; in != fmt.Sprintf("Build the app SPEC.md describes. %s%s\n\n(RAK build %s, run 1.)", buildtask.SpecStart, taskLines(1), b.ID) {
		t.Fatalf("input = %q", in)
	}
	// Two applications of the repository's two sections, each linked to the
	// pipeline and the GitHub App: the builder's at setup, the app's once
	// the first pull request has merged.
	app := inframan.CreateApplicationInput{Name: "bakery", Repository: "rak-apps/bakery", Branch: "main",
		InfrastructureID: "infra-prod", PipelineID: "pl-rak", GitHubAppID: "3"}
	// The builder's application deploys into RAK's own namespace, where
	// RAK's MCP server is.
	builderApp := app
	builderApp.Name, builderApp.Namespace = "bakery-builder", "rak"
	if made := e.pf.made; len(made) != 2 || made[0] != builderApp || made[1] != app {
		t.Fatalf("CreateApplication made %+v", made)
	}
	if e.asked.Load() != "web-bakery.prod-1234abcd.inframan.live" {
		t.Fatalf("the smoke stage asked %v", e.asked.Load())
	}
	lines := e.messages(b.ID)
	for _, want := range []string{
		"repo: Making the app's repository.",
		"repo: Wrote the app's template and its starter app to rak-apps/bakery.",
		"app: Making the app's builder on Inframan.",
		"builder: Waiting for the builder to be ready.",
		"builder: The builder is ready.",
		"go: Wrote SPEC.md to rak-apps/bakery.",
		"run: The builder is writing the app.",
		"run: The builder opened pull request #1.",
		"pull_request: The builder's pull request #1 changes 12 files.",
		"merge: Merged the builder's pull request #1.",
		"release: Making the app on Inframan: its first release puts the merged pull request live.",
		"release: Release 1 is out.",
		"smoke: Checking that the app answers.",
		"done: The app is live at https://web-bakery.prod-1234abcd.inframan.live.",
	} {
		if !hasLine(lines, want) {
			t.Errorf("no event %q in\n%s", want, strings.Join(lines, "\n"))
		}
	}
	for _, l := range lines {
		if strings.Contains(l, "package main") || strings.Contains(l, "I will start") {
			t.Errorf("an event carries more than a tool's line: %q", l)
		}
	}
	if took := e.clock.Now().Sub(start); took > 5*time.Minute {
		t.Errorf("the build took %s of the clock", took)
	}
	// The run was told whose it is.
	if e.pf.remembered["run-1"] != "svc-bakery-builder" {
		t.Errorf("remembered = %v", e.pf.remembered)
	}
	// A build that has ended is not claimed again.
	if ok, _ := e.engine("w1").RunOnce(context.Background()); ok {
		t.Fatal("a build ended was claimed again")
	}
}

// crashAt makes the n-th write of the store fail, as a process that stopped
// there; it says how many writes there were.
func crashAt(st *storefake.Store, n int) *int {
	count := 0
	var mu sync.Mutex
	st.Fail = func(string) error {
		mu.Lock()
		defer mu.Unlock()
		count++
		if count == n {
			return storefake.ErrInjected
		}
		return nil
	}
	return &count
}

func TestABuildResumesAfterACrashAtEveryStep(t *testing.T) {
	// How many writes a happy build makes.
	e := newEnv(t)
	writes := crashAt(e.st, 0)
	e.runAll(e.engine("w1"))
	total := *writes
	if total < 20 {
		t.Fatalf("only %d writes", total)
	}
	stagesCrashed := map[store.BuildStage]bool{}
	for n := 1; n <= total; n++ {
		e := newEnv(t)
		crashAt(e.st, n)
		ok, err := e.engine("w1").RunOnce(context.Background())
		if !ok || !errors.Is(err, storefake.ErrInjected) {
			t.Fatalf("write %d: the first replica did not stop at it: %v, %v", n, ok, err)
		}
		_, b := e.reload()
		stagesCrashed[b.Stage] = true
		e.st.Fail = nil
		// Another replica, once the lease has run out.
		if ok, _ := e.engine("w2").RunOnce(context.Background()); ok {
			t.Fatalf("write %d: a build was taken while its lease held", n)
		}
		e.clock.Add(3 * time.Minute)
		e.runAll(e.engine("w2"))
		_, b = e.reload()
		e.checkLive(b, 1, 1)
		if b.CostMicros != 2_920_000 || e.gh.commits != 2 {
			t.Fatalf("write %d: cost %d, commits %d", n, b.CostMicros, e.gh.commits)
		}
	}
	for _, s := range []store.BuildStage{store.StageRepo, store.StageApp, store.StageBuilder, store.StageGo, store.StageRun,
		store.StagePullRequest, store.StageMerge, store.StageRelease, store.StageSmoke, store.StageDone} {
		if !stagesCrashed[s] {
			t.Errorf("no crash at stage %s", s)
		}
	}
}

func TestARunStartedButNotRecordedIsFound(t *testing.T) {
	e := newEnv(t)
	// The reply to run_agent is lost, though the run started.
	e.pf.loseOne = true
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
}

func TestATransientRunAgentFailureIsTriedAgain(t *testing.T) {
	e := newEnv(t)
	e.pf.runAgentErr = []error{&sdk.Error{Status: 503, Message: "Service Unavailable"}}
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
}

func TestARunThatFailsIsTriedOnceMore(t *testing.T) {
	e := newEnv(t)
	first := runScript{status: inframan.RunFailed, err: "The run reached its limit of 60 turns: raise max_turns.", cost: 1_000_000, polls: 2}
	e.pf.scripts = []runScript{first, success}
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 2, 1)
	if b.Attempt != 2 || b.CostMicros != 1_000_000+2_920_000 || b.RunID != "run-2" {
		t.Fatalf("build = %+v", b)
	}
	in := e.pf.inputs()[1]
	want := "Build the app SPEC.md describes. " + buildtask.SpecStart + "\n\nYour last run ended without a pull request: The run reached its limit of 60 turns: raise max_turns." + taskLines(2) + "\n\n(RAK build " + b.ID + ", run 2.)"
	if in != want {
		t.Fatalf("the second run's input:\n%q\nwant\n%q", in, want)
	}
	if !hasLine(e.messages(b.ID), "run: The builder's run ended without a pull request: The run reached its limit of 60 turns: raise max_turns. RAK runs it once more.") {
		t.Fatalf("events = %v", e.messages(b.ID))
	}
}

func TestARunThatFailsTwiceFailsTheBuild(t *testing.T) {
	e := newEnv(t)
	e.pf.scripts = []runScript{
		{status: inframan.RunTimedOut, cost: 500_000, polls: 1},
		{status: inframan.RunBudgetReached, err: "This run's budget of $3.00 is spent.", cost: 3_000_000, polls: 1},
	}
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	want := "The builder could not finish the app: This run's budget of $3.00 is spent."
	if b.Status != store.BuildFailed || b.Error != want || b.Stage != store.StageRun || b.CostMicros != 3_500_000 {
		t.Fatalf("build = %+v", b)
	}
	if p.Status != store.ProjectFailed || p.Error != want {
		t.Fatalf("project = %+v", p)
	}
	if !strings.Contains(e.pf.inputs()[1], "Your last run ended without a pull request: it ran out of time.") {
		t.Fatalf("input = %q", e.pf.inputs()[1])
	}
}

func TestARunWithNoPullRequest(t *testing.T) {
	e := newEnv(t)
	none := runScript{status: inframan.RunSucceeded, cost: 100, polls: 1}
	e.pf.scripts = []runScript{none, none}
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	want := "The builder could not finish the app: it finished without opening a pull request."
	if b.Status != store.BuildFailed || b.Error != want || p.Status != store.ProjectFailed || p.Error != want || len(e.pf.runs) != 2 {
		t.Fatalf("build %+v, project %+v", b, p)
	}
}

func TestAPullRequestThatChangesNothingOrIsClosed(t *testing.T) {
	e := newEnv(t)
	e.pf.scripts = []runScript{{status: inframan.RunSucceeded, pr: true, files: 0, polls: 1}}
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	if b.Status != store.BuildFailed || b.Error != "The builder's pull request #1 changes no files." || b.Stage != store.StagePullRequest {
		t.Fatalf("build = %+v", b)
	}
	p, _ := e.st.Project(context.Background(), e.project.ID)
	if p.Status != store.ProjectFailed || p.Error != b.Error {
		t.Fatalf("project = %+v", p)
	}
}

func TestAClosedPullRequestFailsTheBuild(t *testing.T) {
	e := newEnv(t)
	e.pf.scripts = []runScript{{status: inframan.RunSucceeded, pr: true, files: 2, polls: 1}}
	// The builder's pull request is closed before RAK looks at it.
	eng := New(e.config("w1"), e.st, e.pf, &closingGitHub{fakeGitHub: e.gh})
	e.runAll(eng)
	_, b := e.reload()
	if b.Status != store.BuildFailed || b.Error != "The builder's pull request #1 was closed without being merged." || e.gh.merges != 0 {
		t.Fatalf("build = %+v", b)
	}
}

// closingGitHub closes every pull request as it is read.
type closingGitHub struct{ *fakeGitHub }

func (c *closingGitHub) PullRequest(ctx context.Context, repo string, n int) (githubapp.PullRequest, error) {
	c.mu.Lock()
	if r := c.repos[repo]; r != nil && r.prs[n] != nil {
		r.prs[n].pr.State = "closed"
	}
	c.mu.Unlock()
	return c.fakeGitHub.PullRequest(ctx, repo, n)
}

func TestAMergeThatFailsIsTriedAgain(t *testing.T) {
	e := newEnv(t)
	e.gh.mergeFails = 2
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)

	e = newEnv(t)
	e.gh.mergeFails = 100
	e.runAll(e.engine("w1"))
	_, b = e.reload()
	if b.Status != store.BuildFailed || !strings.HasPrefix(b.Error, "RAK could not merge the builder's pull request #1: Base branch was modified") {
		t.Fatalf("build = %+v", b)
	}
}

func TestAFailedReleaseStartsFixBuildsUpToTwo(t *testing.T) {
	e := newEnv(t)
	e.pf.releases = []string{"failed", "failed", "failed"}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	if len(bs) != 3 || bs[0].Kind != store.BuildInitial || bs[1].Kind != store.BuildFix || bs[2].Kind != store.BuildFix {
		t.Fatalf("builds = %+v", bs)
	}
	for i, b := range bs {
		if b.Status != store.BuildFailed {
			t.Fatalf("build %d = %+v", i, b)
		}
		// The first's release is the app's first, which made its
		// application; each fix's merge releases it again.
		if b.SpecID != e.spec.ID || b.Revision != i+1 {
			t.Fatalf("build %d carries %q, revision %d", i, b.SpecID, b.Revision)
		}
	}
	if !strings.HasPrefix(bs[0].Error, `Release 1 failed: Service web: step "Build image" (build) failed. RAK asked the builder to fix it (fix 1 of 2).`) {
		t.Fatalf("the first's error = %q", bs[0].Error)
	}
	if !strings.Contains(bs[1].Error, "(fix 2 of 2)") {
		t.Fatalf("the second's error = %q", bs[1].Error)
	}
	want := `The app's release 3 failed, and RAK's 2 fixes did not mend it: Service web: step "Build image" (build) failed.`
	if bs[2].Error != want {
		t.Fatalf("the last's error = %q", bs[2].Error)
	}
	p, _ := e.st.Project(context.Background(), e.project.ID)
	if p.Status != store.ProjectFailed || p.Error != want {
		t.Fatalf("project = %+v", p)
	}
	ins := e.pf.inputs()
	if len(ins) != 3 || !strings.Contains(ins[1], "npm ERR! build failed") || !strings.Contains(ins[1], "Release 1 (") ||
		!strings.Contains(ins[2], "Release 2 (") || !strings.HasSuffix(ins[1], "(RAK build "+bs[1].ID+", run 1.)") {
		t.Fatalf("inputs = %q", ins)
	}
	if e.gh.merges != 3 {
		t.Fatalf("merges = %d", e.gh.merges)
	}
}

func TestAFixThatWorksMakesTheAppLive(t *testing.T) {
	e := newEnv(t)
	e.pf.releases = []string{"failed", "succeeded"}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	if len(bs) != 2 || bs[1].Kind != store.BuildFix || bs[1].Status != store.BuildSucceeded || bs[1].Revision != 2 {
		t.Fatalf("builds = %+v", bs)
	}
	p, _ := e.st.Project(context.Background(), e.project.ID)
	if p.Status != store.ProjectLive || p.Error != "" || p.LiveURL == "" {
		t.Fatalf("project = %+v", p)
	}
	// While the fix ran the project was still being built.
	if !hasLine(e.messages(bs[1].ID), "run: The builder is fixing the release.") {
		t.Fatalf("events = %v", e.messages(bs[1].ID))
	}
}

func TestTimeouts(t *testing.T) {
	cases := []struct {
		name  string
		setup func(e *env)
		stage store.BuildStage
		want  string
		took  time.Duration
	}{
		{"the builder", func(e *env) {
			e.pf.status, e.pf.statusWhy = "not_connected", "Its infrastructure has no model connection."
		},
			store.StageBuilder, "The builder was not ready after 20 minutes. Its infrastructure has no model connection.", 20 * time.Minute},
		{"the release", func(e *env) { e.pf.releases = []string{"never"} },
			store.StageRelease, "The release of the builder's change did not finish within 30 minutes.", 30 * time.Minute},
		{"the smoke", func(e *env) { e.page.Store(502) },
			store.StageSmoke, "The app was released, but after 5 minutes https://web-bakery.prod-1234abcd.inframan.live/ still answered 502, not 200.", 5 * time.Minute},
	}
	for _, c := range cases {
		e := newEnv(t)
		c.setup(e)
		e.runAll(e.engine("w1"))
		p, b := e.reload()
		if b.Status != store.BuildFailed || b.Stage != c.stage || b.Error != c.want || p.Status != store.ProjectFailed || p.Error != c.want {
			t.Errorf("%s: build %+v, project %+v", c.name, b, p)
			continue
		}
		var start time.Time
		for _, ev := range e.events(b.ID) {
			if ev.Stage == c.stage {
				start = ev.At
				break
			}
		}
		if took := b.FinishedAt.Sub(start); took < c.took || took > c.took+time.Minute {
			t.Errorf("%s: it waited %s", c.name, took)
		}
	}
}

func TestATimeoutKeepsItsDeadlineOnAnotherReplica(t *testing.T) {
	e := newEnv(t)
	e.pf.status = "not_released"
	// The first replica waits ten minutes for the builder, then stops.
	n := 0
	e.st.Fail = func(m string) error {
		if m == "UpdateBuild" && e.clock.Now().Sub(e.build.CreatedAt) > 10*time.Minute {
			n++
			if n == 1 {
				return storefake.ErrInjected
			}
		}
		return nil
	}
	if _, err := e.engine("w1").RunOnce(context.Background()); !errors.Is(err, storefake.ErrInjected) {
		t.Fatal(err)
	}
	e.st.Fail = nil
	e.clock.Add(3 * time.Minute)
	e.runAll(e.engine("w2"))
	_, b := e.reload()
	var start time.Time
	for _, ev := range e.events(b.ID) {
		if ev.Stage == store.StageBuilder {
			start = ev.At
			break
		}
	}
	if b.Status != store.BuildFailed || b.FinishedAt.Sub(start) > 21*time.Minute {
		t.Fatalf("the deadline moved: %s after the stage began (%+v)", b.FinishedAt.Sub(start), b)
	}
}

func TestABuilderThatFailsEndsTheBuild(t *testing.T) {
	e := newEnv(t)
	e.pf.status, e.pf.statusWhy = "failing", "Its newest release failed: the image could not be pulled."
	e.runAll(e.engine("w1"))
	_, b := e.reload()
	if b.Error != "The builder could not be released: its newest release failed: the image could not be pulled." {
		t.Fatalf("error = %q", b.Error)
	}
}

func TestARefusalOfInframansIsTheCustomersSentence(t *testing.T) {
	e := newEnv(t)
	e.pf.createErr = &sdk.Error{Status: 400, Message: "invalid inframan.yaml: services.builder.agent.model is not a model"}
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	// The first application setup makes is the builder's.
	want := "Inframan could not make the app's builder: invalid inframan.yaml: services.builder.agent.model is not a model."
	if b.Error != want || p.Error != want || p.Status != store.ProjectFailed || e.pf.creates != 1 {
		t.Fatalf("build %q, project %+v, creates %d", b.Error, p, e.pf.creates)
	}
}

func TestATransientFailureLeavesTheBuildForTheNextClaim(t *testing.T) {
	e := newEnv(t)
	e.pf.createErr = &sdk.Error{Status: 503, Message: "Service Unavailable"}
	ok, err := e.engine("w1").RunOnce(context.Background())
	if !ok || sdk.StatusOf(err) != 503 {
		t.Fatalf("%v %v", ok, err)
	}
	_, b := e.reload()
	if b.Status != store.BuildRunning || b.Stage != store.StageApp || e.pf.creates != tries {
		t.Fatalf("build %+v, creates %d", b, e.pf.creates)
	}
	e.pf.mu.Lock()
	e.pf.createErr = nil
	e.pf.mu.Unlock()
	e.clock.Add(3 * time.Minute)
	e.runAll(e.engine("w2"))
	_, b = e.reload()
	e.checkLive(b, 1, 1)
}

// liveProject makes the env's project one a first build made live, and
// queues a change build of desc.
func (e *env) liveProject(desc string) store.ChangeRequest {
	e.t.Helper()
	e.runAll(e.engine("w0"))
	if p, _ := e.reload(); p.Status != store.ProjectLive {
		e.t.Fatalf("the first build did not go live: %+v", p)
	}
	// The builder's own inframan.yaml, which a change must leave.
	e.gh.mu.Lock()
	e.gh.repos["rak-apps/bakery"].files["inframan.yaml"] = []byte("application: bakery\nservices:\n  builder: {}\n  api: {}\n  web: {}\n")
	e.gh.mu.Unlock()
	ctx := context.Background()
	ch, _ := e.st.ProposeChange(ctx, e.project.ID, desc)
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	e.build = b
	return ch
}

func TestAChangeBuild(t *testing.T) {
	e := newEnv(t)
	ch := e.liveProject("Add a gallery of cakes to the home page.")
	commits := e.gh.commits
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	if b.Status != store.BuildSucceeded || p.Status != store.ProjectLive || p.Error != "" {
		t.Fatalf("build %+v, project %+v", b, p)
	}
	if got, _ := e.st.Change(context.Background(), ch.ID); got.Status != store.ChangeDone {
		t.Fatalf("change = %+v", got)
	}
	changes := e.gh.file("rak-apps/bakery", "CHANGES.md")
	if !strings.Contains(changes, "## "+ch.CreatedAt.UTC().Format("2006-01-02")+"\n\nAdd a gallery of cakes to the home page.\n") {
		t.Fatalf("CHANGES.md = %q", changes)
	}
	if e.gh.commits != commits+1 || !strings.Contains(e.gh.file("rak-apps/bakery", "inframan.yaml"), "web: {}") {
		t.Fatal("a change wrote more than CHANGES.md")
	}
	// The change as the owner asked for it, then where to start from.
	if in := e.pf.inputs()[1]; in != "Add a gallery of cakes to the home page.\n\n"+buildtask.ChangeStart+taskLines(1)+"\n\n(RAK build "+b.ID+", run 1.)" {
		t.Fatalf("input = %q", in)
	}
	if !hasLine(e.messages(b.ID), "run: The builder is making the change.") {
		t.Fatalf("events = %v", e.messages(b.ID))
	}

	// A second change: CHANGES.md has both, oldest first, and writing it
	// again changes nothing.
	ctx := context.Background()
	ch2, _ := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	ch2, _ = e.st.AcceptChange(ctx, ch2.ID)
	e.build, _ = e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch2.ID})
	e.runAll(e.engine("w1"))
	changes = e.gh.file("rak-apps/bakery", "CHANGES.md")
	if i, j := strings.Index(changes, "gallery"), strings.Index(changes, "rupees"); i < 0 || j < i {
		t.Fatalf("CHANGES.md = %q", changes)
	}
}

// A change Inframan does not release, as it changes nothing the app runs,
// is no wait for a release that never comes: the release serving is its
// outcome, and the build goes on to the smoke test.
func TestAChangeInframanSkipsGoesOnAsServed(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Fix a typo in the README.")
	e.pf.skipReleases = true
	start := e.clock.Now()
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	if b.Status != store.BuildSucceeded || p.Status != store.ProjectLive || p.Error != "" {
		t.Fatalf("build %+v, project %+v", b, p)
	}
	if b.Revision != 1 || !hasLine(e.messages(b.ID), "release: Inframan did not release the change, as it changes nothing the app runs: release 1 goes on serving.") {
		t.Fatalf("revision %d, events %v", b.Revision, e.messages(b.ID))
	}
	if took := e.clock.Now().Sub(start); took > 10*time.Minute {
		t.Fatalf("it waited %s", took)
	}
}

func TestAFailedChangeLeavesTheAppLive(t *testing.T) {
	e := newEnv(t)
	ch := e.liveProject("Add a gallery.")
	e.pf.scripts = []runScript{{status: inframan.RunFailed, polls: 1}, {status: inframan.RunFailed, err: "The model refused the request.", polls: 1}}
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	want := "The builder could not finish the change: The model refused the request."
	if b.Status != store.BuildFailed || b.Error != want {
		t.Fatalf("build = %+v", b)
	}
	if p.Status != store.ProjectLive || p.Error != want || p.LiveURL == "" {
		t.Fatalf("project = %+v", p)
	}
	// It failed for good: it waits to be tried again (ResumeChange).
	if got, _ := e.st.Change(context.Background(), ch.ID); got.Status != store.ChangeFailed || got.Progress[0].State != store.StepFailed ||
		got.Progress[0].Error != want || got.StepNow != 0 || got.NextStep() != 1 {
		t.Fatalf("change = %+v", got)
	}
}

func TestAChangeThatNeedsNoChangeSucceeds(t *testing.T) {
	e := newEnv(t)
	ch := e.liveProject("Add a gallery.")
	merges := e.gh.merges
	e.pf.scripts = []runScript{{status: inframan.RunSucceeded, polls: 1, none: "the home page has a gallery already"}}
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	if b.Status != store.BuildSucceeded || b.Error != "" || b.PRNumber != 0 || b.ReportedNone() == "" {
		t.Fatalf("build = %+v", b)
	}
	if p.Status != store.ProjectLive || p.Error != "" || p.LiveURL == "" {
		t.Fatalf("project = %+v", p)
	}
	if got, _ := e.st.Change(context.Background(), ch.ID); got.Status != store.ChangeDone {
		t.Fatalf("change = %+v", got)
	}
	if !hasLine(e.messages(b.ID), "The builder opened no pull request for the change, as it needed no change: the home page has a gallery already") {
		t.Fatalf("events = %v", e.messages(b.ID))
	}
	if e.gh.merges != merges || len(e.pf.inputs()) != 2 {
		t.Fatalf("merges %d (was %d), runs %d", e.gh.merges, merges, len(e.pf.inputs()))
	}
}

func TestARunWithNeitherAPullRequestNorNoneStillFails(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Add a gallery.")
	e.pf.scripts = []runScript{{status: inframan.RunSucceeded, polls: 1}, {status: inframan.RunSucceeded, polls: 1}}
	e.runAll(e.engine("w1"))
	if _, b := e.reload(); b.Status != store.BuildFailed {
		t.Fatalf("build = %+v", b)
	}
}

func TestTitleSteps(t *testing.T) {
	for title, want := range map[string]int{
		"Steps 3-5: Bookings, reviews and the admin": 5,
		"Steps 3–5: en dash":                         5,
		"steps 2 to 4: lower case":                   4,
		"Steps 3, 4 and 5: listed":                   5,
		"Steps 3 & 4: an ampersand":                  4,
		"Step 3: Bookings":                           3,
		"  Step 2 : spaced":                          2,
		"Change: Show prices in rupees":              0,
		"Fix step 3: the form":                       0,
		"Steps 3-5 without a colon":                  0,
		"Step three: words":                          0,
		"Step 0: nothing":                            0,
		"Steps: none named":                          0,
		"":                                           0,
	} {
		if got := titleSteps(title); got != want {
			t.Errorf("titleSteps(%q) = %d, want %d", title, got, want)
		}
	}
}

func TestAChangesFailedReleaseIsFixedAsAChange(t *testing.T) {
	e := newEnv(t)
	ch := e.liveProject("Add a gallery.")
	e.pf.releases = []string{"succeeded", "failed", "succeeded"}
	e.runAll(e.engine("w1"))
	bs := e.builds()
	last := bs[len(bs)-1]
	if len(bs) != 3 || last.Kind != store.BuildFix || last.ChangeID != ch.ID || last.Status != store.BuildSucceeded {
		t.Fatalf("builds = %+v", bs)
	}
	if got, _ := e.st.Change(context.Background(), ch.ID); got.Status != store.ChangeDone {
		t.Fatalf("change = %+v", got)
	}
	if !hasLine(e.messages(bs[1].ID), "Release 2 failed") {
		t.Fatalf("events = %v", e.messages(bs[1].ID))
	}
}

func TestAFirstBuildAgainWritesOnlyTheSpec(t *testing.T) {
	e := newEnv(t)
	e.pf.scripts = []runScript{{status: inframan.RunFailed, polls: 1}, {status: inframan.RunFailed, polls: 1}}
	e.runAll(e.engine("w1"))
	// The builder's application is made; the app's waits for a merge.
	if p, _ := e.reload(); p.Status != store.ProjectFailed || p.BuilderAppID == "" || p.AppID != "" {
		t.Fatalf("project = %+v", p)
	}
	// What the builder made of the template, which a second first build
	// must leave.
	e.gh.mu.Lock()
	e.gh.repos["rak-apps/bakery"].files["inframan.yaml"] = []byte("application: bakery\nservices:\n  builder: {}\n  web: {}\n")
	e.gh.mu.Unlock()
	ctx := context.Background()
	sp, _ := e.st.ProposeSpec(ctx, e.project.ID, store.SpecWebApp, "Bakery", "Cakes.", "# Ana's Bakery, again\n", nil)
	sp, _ = e.st.AcceptSpec(ctx, sp.ID)
	b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildInitial, SpecID: sp.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.build = b
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	if b.Status != store.BuildSucceeded || p.Status != store.ProjectLive {
		t.Fatalf("build %+v, project %+v", b, p)
	}
	if e.gh.file("rak-apps/bakery", "SPEC.md") != "# Ana's Bakery, again\n\n"+kindSection(sp) || !strings.Contains(e.gh.file("rak-apps/bakery", "inframan.yaml"), "web: {}") {
		t.Fatal("the template was written over the builder's inframan.yaml")
	}
	if last := e.gh.committed[len(e.gh.committed)-1]; strings.Join(last, " ") != "PRODUCT.md SPEC.md" {
		t.Fatalf("the second first build wrote %v", last)
	}
	if e.pf.created != e.appsPerProject() || e.gh.created != 1 {
		t.Fatalf("apps %d, repos %d", e.pf.created, e.gh.created)
	}
}

func TestTwoEnginesClaimingAtOnce(t *testing.T) {
	e := newEnv(t)
	e.real = true
	ctx := context.Background()
	u, _ := e.st.UpsertGoogleUser(ctx, "b@example.com", "B", "sub-b")
	e.wellOff(u.ID)
	var ids []string
	ids = append(ids, e.build.ID)
	for _, name := range []string{"Florist", "Garage", "Tailor"} {
		p, _ := e.st.CreateProject(ctx, u.ID, name)
		sp, _ := e.st.ProposeSpec(ctx, p.ID, store.SpecWebApp, name, "s", "# "+name, nil)
		_, _ = e.st.AcceptSpec(ctx, sp.ID)
		b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: p.ID, Kind: store.BuildInitial, SpecID: sp.ID})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, b.ID)
	}
	e.pf.webHost = "web.example"
	run, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, w := range []string{"a", "b"} {
		c := e.config(w)
		c.Builds = 2
		eng := New(c, e.st, e.pf, e.gh)
		wg.Add(1)
		go func() { defer wg.Done(); _ = eng.Run(run) }()
	}
	for {
		done := 0
		for _, id := range ids {
			if b, _ := e.st.Build(ctx, id); b.Status == store.BuildSucceeded || b.Status == store.BuildFailed {
				done++
			}
		}
		if done == len(ids) || run.Err() != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	wg.Wait()
	for _, id := range ids {
		b, _ := e.st.Build(ctx, id)
		if b.Status != store.BuildSucceeded {
			t.Fatalf("build %s = %+v", id, b)
		}
	}
	if len(e.pf.runs) != 4 || e.pf.created != 4*e.appsPerProject() || e.gh.merges != 4 || e.gh.created != 4 {
		t.Fatalf("runs %d, apps %d, merges %d, repos %d", len(e.pf.runs), e.pf.created, e.gh.merges, e.gh.created)
	}
	seen := map[string]bool{}
	for _, in := range e.pf.inputs() {
		if seen[in] {
			t.Fatalf("a run was started twice: %q", in)
		}
		seen[in] = true
	}
}

func TestRunReturnsWhenItsContextEnds(t *testing.T) {
	e := newEnv(t)
	e.pf.status = "not_released" // the build waits for good
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	cfg := e.config("w1")
	cfg.Sleep = func(ctx context.Context, d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
			e.clock.Add(d)
			return nil
		}
	}
	cfg.BuilderWait = 1000 * time.Hour
	eng := New(cfg, e.st, e.pf, e.gh)
	go func() { done <- eng.Run(ctx) }()
	for i := 0; i < 1000; i++ {
		if _, b := e.reload(); b.Stage == store.StageBuilder {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
	if _, b := e.reload(); b.Status != store.BuildRunning {
		t.Fatalf("a build stopped by its context was ended: %+v", b)
	}
}

// taskLines is what a run's input says of its task n before its marker: its
// id, and what to do first after a restart.
func taskLines(n int) string {
	return "\n\n" + buildtask.IDLine(fmt.Sprintf("t%d", n)) + " " + buildtask.RestartLine
}
