package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/store"
)

// The steps after the first (docs/plans/builder-loop.md): a new project's
// builder application holds builder-<slug>, which builds step 1, and
// steps-<slug>, which builds the rest; with StepsInOneRun set and a platform
// that lets a run publish several pull requests, the rest are one build and
// one run.

const (
	firstBuilder = "svc-bakery-builder"
	stepsBuilder = "svc-bakery-steps"
)

// fourSteps is a spec of four steps, for a run that ends with some left.
var fourSteps = append(append([]store.Step{}, bakerySteps...), store.Step{Title: "Gallery", Description: "The cakes Ana made."})

// stepsEnv is a new project in steps, its first build queued with its
// design, RAK set to build the steps after the first in one run where
// several is the platform's.
func stepsEnv(t *testing.T, steps []store.Step, inOneRun, several bool) *env {
	t.Helper()
	e := newBareEnv(t)
	e.stepsInOneRun, e.pf.severalPRs = inOneRun, several
	e.proposeWithSteps(steps)
	e.build = e.buildWithDesign()
	return e
}

// kinds is the project's builds as kind:step (first step for a steps build),
// oldest first.
func (e *env) kinds() string {
	var out []string
	for _, b := range e.builds() {
		n := b.Step
		if b.Kind == store.BuildSteps {
			n = b.FirstStep
		}
		out = append(out, fmt.Sprintf("%s:%d:%s", b.Kind, n, b.Status))
	}
	return strings.Join(out, " ")
}

// services is the agent each run was started on, in order.
func (e *env) services() []string {
	e.pf.mu.Lock()
	defer e.pf.mu.Unlock()
	var out []string
	for _, r := range e.pf.runs {
		out = append(out, r.service)
	}
	return out
}

// stepsRuns is every steps run, in order.
func (e *env) stepsRuns() []*stepsRun {
	e.pf.mu.Lock()
	defer e.pf.mu.Unlock()
	var out []*stepsRun
	for _, r := range e.pf.runs {
		if r.steps != nil {
			out = append(out, r.steps)
		}
	}
	return out
}

// taskWords is a steps run's tasks as kind:step.
func taskWords(sr *stepsRun) string {
	var out []string
	for _, a := range sr.tasks {
		out = append(out, fmt.Sprintf("%s:%d", a.Task, a.Step))
	}
	return strings.Join(out, " ")
}

// Off (the default): step 1 is the first builder's run, and every later
// step a run of its own on the steps agent, as a step build was.
func TestWithTheSwitchOffEachLaterStepIsARunOfTheStepsAgent(t *testing.T) {
	e := stepsEnv(t, bakerySteps, false, true)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if got := strings.Join(e.services(), " "); got != firstBuilder+" "+stepsBuilder+" "+stepsBuilder {
		t.Fatalf("the runs were of %s", got)
	}
	p := e.project1()
	if p.BuilderServiceID != firstBuilder || p.StepsServiceID != stepsBuilder || p.Status != store.ProjectLive {
		t.Fatalf("project %+v", p)
	}
	in := e.pf.inputs()
	if !strings.HasPrefix(in[1], "Build step 2 of 3: Order a cake.") || !strings.HasPrefix(in[2], "Build step 3 of 3: See the orders.") {
		t.Fatalf("the later steps' inputs: %q", in[1:])
	}
	if len(e.stepsRuns()) != 0 {
		t.Fatal("a steps run with the switch off")
	}
}

// On, but on a platform from before (a run's answer lists no pull
// requests): one run cannot publish a second pull request after its first
// merged, so each later step is its own run, as with the switch off.
func TestWithTheSwitchOnBeforeThePlatformTakesSeveralEachStepIsARun(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, false)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if got := strings.Join(e.services(), " "); got != firstBuilder+" "+stepsBuilder+" "+stepsBuilder {
		t.Fatalf("the runs were of %s", got)
	}
}

// On, where the platform takes several: step 1 is the first builder's run,
// then ONE run of the steps agent builds steps 2 and 3, each its own pull
// request, merged and released while the run goes on, and each told live as
// it goes.
func TestTheStepsAfterTheFirstAreOneRun(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if got := strings.Join(e.services(), " "); got != firstBuilder+" "+stepsBuilder {
		t.Fatalf("the runs were of %s", got)
	}
	in := e.pf.inputs()
	if !strings.HasPrefix(in[1], "This run builds steps 2 to 3 of the app, one task at a time, each its own pull request") ||
		!strings.Contains(in[1], "Build step 2 of 3: Order a cake.") {
		t.Fatalf("the steps run's input: %q", in[1])
	}
	runs := e.stepsRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "step:2 step:3" || len(runs[0].prs) != 2 || runs[0].status != inframan.RunSucceeded {
		t.Fatalf("the steps run: %+v", runs)
	}
	steps := e.builds()[1]
	if steps.FirstStep != 2 || steps.LiveThrough != 3 || steps.TasksLive != 2 || steps.Step != 3 || steps.Task != "" ||
		steps.LastPR != runs[0].prs[1].Number || steps.PRNumber != 0 {
		t.Fatalf("the steps build: %+v", steps)
	}
	// Each pull request was checked, merged, released and found live before
	// the run was given its next task, the run going on throughout.
	var seq []string
	for _, line := range e.messages(steps.ID) {
		for _, w := range []string{"opened pull request", "Merged", "is out", "is live at", "run has ended"} {
			if strings.Contains(line, w) {
				seq = append(seq, w)
			}
		}
	}
	want := "opened pull request,Merged,is out,is live at,opened pull request,Merged,is out,is live at,run has ended"
	if got := strings.Join(seq, ","); got != want {
		t.Fatalf("the steps build went %s\n%s", got, strings.Join(e.messages(steps.ID), "\n"))
	}
	if e.gh.merges != 3 {
		t.Fatalf("%d merges", e.gh.merges)
	}
	ns := e.wantNotices(
		"Step 1 of 3, Browse cakes, is live: "+liveURL+". Now building step 2 of 3: Order a cake.",
		"Step 2 of 3, Order a cake, is live: "+liveURL+". Now building step 3 of 3: See the orders.",
		"All 3 steps are live: "+liveURL+".",
	)
	if c := ns[1].card; c.Event != store.NoticeLive || c.BuildID != steps.ID || c.BuildKind != store.BuildSteps || c.Step != 2 ||
		c.Next == nil || c.Next.BuildID != steps.ID || c.Next.BuildKind != store.BuildSteps || c.Next.Step != 3 || c.Next.Title != "See the orders" {
		t.Fatalf("step 2's notice: %+v", c)
	}
	if c := ns[2].card; c.Event != store.NoticeAllLive || c.Step != 3 || c.Next != nil {
		t.Fatalf("the last notice: %+v", c)
	}
	if p := e.project1(); p.Status != store.ProjectLive || p.Error != "" {
		t.Fatalf("project %+v", p)
	}
	if ok, _ := e.engine("w1").RunOnce(context.Background()); ok {
		t.Fatal("a build after the last step")
	}
}

// The project reads changing while the run has a step to build, and live
// once it has none, though its run is still ending.
func TestTheProjectIsChangingWhileTheRunBuilds(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	var seen []string
	e.pf.onTask = func(n int, _ buildtask.Answer) {
		p, _ := e.st.Project(context.Background(), e.project.ID)
		seen = append(seen, string(p.Status))
	}
	e.runAll(e.engine("w1"))
	if got := strings.Join(seen, " "); got != "changing changing" {
		t.Fatalf("as the run took each task the project was %s", got)
	}
}

// The order the run is given its tasks: a fix of a release that failed
// first, then a change the customer accepted meanwhile, then the next step,
// then done. Step 2's release fails while the run goes on (a fix task, in
// the same run, its failure quoted), and the change accepted as the run
// built step 2 waits for the fix.
func TestTheRunsTasksAreAFixThenAChangeThenTheNextStep(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	ctx := context.Background()
	// Merges: step 1's, step 2's (fails), its fix's, the change's, step 3's.
	e.pf.releases = []string{"succeeded", "failed"}
	var change store.ChangeRequest
	e.pf.onTask = func(n int, a buildtask.Answer) {
		if change.ID == "" {
			c, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the cakes' sizes.")
			change, _ = e.st.AcceptChange(ctx, c.ID)
		}
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	runs := e.stepsRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "step:2 fix:2 change:0 step:3" || runs[0].status != inframan.RunSucceeded {
		t.Fatalf("the steps runs: %d, tasks %s", len(runs), taskWords(runs[0]))
	}
	fix := runs[0].tasks[1]
	if !strings.Contains(fix.Error, "npm ERR! build failed") || !strings.Contains(fix.WhatToDo, "The release of step 2 of 3, Order a cake, failed") ||
		!strings.Contains(fix.WhatToDo, `"Fix step 2: …"`) {
		t.Fatalf("the fix task: %+v", fix)
	}
	if ch := runs[0].tasks[2]; ch.Change != "Show the cakes' sizes." {
		t.Fatalf("the change task: %+v", ch)
	}
	if c, _ := e.st.Change(ctx, change.ID); c.Status != store.ChangeDone {
		t.Fatalf("the change is %s", c.Status)
	}
	steps := e.builds()[1]
	if steps.LiveThrough != 3 || steps.TasksLive != 3 || steps.RunFixes != 0 {
		t.Fatalf("the steps build: %+v", steps)
	}
	if !hasLine(e.messages(steps.ID), "RAK asked the builder's run to fix step 2 of 3, Order a cake (fix 1 of 2).") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(steps.ID), "\n"))
	}
	// The failed release tells nothing (its fix is the same work going on);
	// each task live does.
	e.wantNotices(
		"Step 1 of 3, Browse cakes, is live: "+liveURL+". Now building step 2 of 3: Order a cake.",
		"Step 2 of 3, Order a cake, is live: "+liveURL+". Now making your change: Show the cakes' sizes.",
		"Your change is live: "+liveURL+". Now building step 3 of 3: See the orders.",
		"All 3 steps are live: "+liveURL+".",
	)
	if p := e.project1(); p.Status != store.ProjectLive {
		t.Fatalf("project %s", p.Status)
	}
}

// A release that fails mid-run, its fixes spent, fails the build for good:
// the customer is told the step did not go live and the app stays live with
// the steps before it, and the run is stopped.
func TestAReleaseThatFailsForGoodMidRunIsTold(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.pf.releases = []string{"succeeded", "failed", "failed", "failed"}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:failed" {
		t.Fatalf("the builds ran as %s", got)
	}
	runs := e.stepsRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "step:2 fix:2 fix:2" {
		t.Fatalf("the steps run's tasks: %s", taskWords(runs[0]))
	}
	if len(e.pf.stopped) != 1 {
		t.Fatalf("runs stopped: %v", e.pf.stopped)
	}
	p := e.project1()
	if p.Status != store.ProjectLive || !strings.HasPrefix(p.Error, "Step 2 of 3, Order a cake, did not go live: The app's release 4 failed, and RAK's 2 fixes did not mend it: Service web") {
		t.Fatalf("project %+v", p)
	}
	ns := e.wantNotices(
		"Step 1 of 3, Browse cakes, is live: "+liveURL+". Now building step 2 of 3: Order a cake.",
		"Step 2 of 3, Order a cake, did not go live: The app's release 4 failed, and RAK's 2 fixes did not mend it. Your app stays live with the steps before it: "+liveURL+". You can try again from step 2 on your project page.",
	)
	if c := ns[1].card; c.Event != store.NoticeFailed || c.BuildKind != store.BuildSteps || c.Step != 2 || c.Steps != 3 {
		t.Fatalf("the failure's notice: %+v", c)
	}
	if ok, _ := e.engine("w1").RunOnce(context.Background()); ok {
		t.Fatal("a build after the step that failed for good")
	}
}

// A run that ends with steps left (it ran out of time, or reached its
// budget) is followed by a new steps build, and a new run, from the next
// step not live: the customer told once, as each step goes live.
func TestARunThatEndsWithStepsLeftGoesOnInANewRun(t *testing.T) {
	e := stepsEnv(t, fourSteps, true, true)
	e.pf.stepsScripts = []stepsRun{{stopAfter: 1, end: inframan.RunTimedOut, cost: 1_500_000}, {stopAfter: 1, end: inframan.RunBudgetReached}}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded steps:3:succeeded steps:4:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if got := strings.Join(e.services(), " "); got != firstBuilder+" "+stepsBuilder+" "+stepsBuilder+" "+stepsBuilder {
		t.Fatalf("the runs were of %s", got)
	}
	bs := e.builds()
	if bs[1].LiveThrough != 2 || bs[1].CostMicros < 1_500_000 || bs[2].FirstStep != 3 || bs[2].LiveThrough != 3 || bs[3].FirstStep != 4 {
		t.Fatalf("the steps builds: %+v", bs[1:])
	}
	if !hasLine(e.messages(bs[1].ID), "The builder's run ended (it ran out of time) before step 3 of 4, See the orders: RAK goes on from there in a new run.") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(bs[1].ID), "\n"))
	}
	if !hasLine(e.messages(bs[2].ID), "The builder's run ended (it reached its budget) before step 4 of 4, Gallery:") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(bs[2].ID), "\n"))
	}
	in := e.pf.inputs()
	if !strings.HasPrefix(in[2], "This run builds steps 3 to 4 of the app") || !strings.HasPrefix(in[3], "This run builds step 4 of the app") {
		t.Fatalf("the later runs' inputs: %q", in[2:])
	}
	e.wantNotices(
		"Step 1 of 4, Browse cakes, is live: "+liveURL+". Now building step 2 of 4: Order a cake.",
		"Step 2 of 4, Order a cake, is live: "+liveURL+". Now building step 3 of 4: See the orders.",
		"Step 3 of 4, See the orders, is live: "+liveURL+". Now building step 4 of 4: Gallery.",
		"All 4 steps are live: "+liveURL+".",
	)
}

// A run that ends with a fix still to make (a release failed, and the run
// ran out of time before it published the fix) has a fix build mend it on
// the steps agent, and the steps go on after it in a new run.
func TestARunThatEndsBeforeItsFixQueuesAFixBuild(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.pf.releases = []string{"succeeded", "failed"}
	e.pf.stepsScripts = []stepsRun{{endAtTask: 2, end: inframan.RunTimedOut}}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:failed fix:2:succeeded steps:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if got := strings.Join(e.services(), " "); got != firstBuilder+" "+stepsBuilder+" "+stepsBuilder+" "+stepsBuilder {
		t.Fatalf("the runs were of %s", got)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[1].ID), "The builder's run ended before it fixed release 2 (it ran out of time). RAK asked the builder to fix it (fix 1 of 2).") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(bs[1].ID), "\n"))
	}
	if in := e.pf.inputs()[2]; !strings.HasPrefix(in, "You were building step 2 of 3, Order a cake, and its release failed.") {
		t.Fatalf("the fix's input: %q", in)
	}
	e.wantNotices(
		"Step 1 of 3, Browse cakes, is live: "+liveURL+". Now building step 2 of 3: Order a cake.",
		"Step 2 of 3, Order a cake, is live: "+liveURL+". Now building step 3 of 3: See the orders.",
		"All 3 steps are live: "+liveURL+".",
	)
}

// A release that fails after the run has ended queues a fix build on the
// steps agent, as for any build.
func TestAReleaseThatFailsAfterTheRunEndedQueuesAFixBuild(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.pf.releases = []string{"succeeded", "failed"}
	e.pf.stepsScripts = []stepsRun{{stopAfter: 1, end: inframan.RunBudgetReached}}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:failed fix:2:succeeded steps:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if got := strings.Join(e.services(), " "); got != firstBuilder+" "+stepsBuilder+" "+stepsBuilder+" "+stepsBuilder {
		t.Fatalf("the runs were of %s", got)
	}
}

// A change accepted while the run builds, whose release then fails for good
// in the run, fails as a change does: the customer told the change did not
// go live, and the steps go on in a new run; the change is failed, and not
// made again.
func TestAChangeThatFailsForGoodInTheRunLetsTheStepsGoOn(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	ctx := context.Background()
	// Merges: step 1's, step 2's, the change's and its two fixes' (all
	// failing), then step 3's.
	e.pf.releases = []string{"succeeded", "succeeded", "failed", "failed", "failed"}
	var change store.ChangeRequest
	e.pf.onTask = func(n int, a buildtask.Answer) {
		if change.ID == "" {
			c, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the cakes' sizes.")
			change, _ = e.st.AcceptChange(ctx, c.ID)
		}
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:failed steps:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if got := taskWords(e.stepsRuns()[0]); got != "step:2 change:0 fix:0 fix:0" {
		t.Fatalf("the first run's tasks: %s", got)
	}
	// The change failed: it can be tried again, and is not made again by
	// itself.
	if c, _ := e.st.Change(ctx, change.ID); c.Status != store.ChangeFailed || c.Progress[0].State != store.StepFailed {
		t.Fatalf("the change is %s, %+v", c.Status, c.Progress)
	}
	ns := e.noticeTexts()
	if len(ns) != 4 || !strings.HasPrefix(ns[2], "Your change did not go live:") || !strings.Contains(ns[2], "Now building step 3 of 3: See the orders.") ||
		ns[3] != "All 3 steps are live: "+liveURL+"." {
		t.Fatalf("the notices:\n%s", strings.Join(ns, "\n"))
	}
}

// What rak_next_task answers the run as it goes is the build's task: it
// waits while the task's pull request is checked, merged and released, and
// is never more than that one ahead.
func TestTheRunIsNeverGivenATaskBeforeTheLastIsLive(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	ctx := context.Background()
	var live []int
	e.pf.onTask = func(n int, a buildtask.Answer) {
		bs, _ := e.st.BuildsOf(ctx, e.project.ID)
		for _, b := range bs {
			if b.Kind == store.BuildSteps {
				live = append(live, liveStep(b))
			}
		}
	}
	e.runAll(e.engine("w1"))
	// Given step 2 with step 1 live, step 3 with step 2 live.
	if fmt.Sprint(live) != "[1 2]" {
		t.Fatalf("live as each task was given: %v", live)
	}
}

// A pull request the run opened before it built its task (a commit after
// its last was merged) is not taken for the task's until the builder says it
// published it: the task's work goes into it, and it is merged once, built.
func TestAPullRequestIsTheTasksOnceTheBuilderSaysSo(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.pf.stepsScripts = []stepsRun{{strayAt: 2, work: 4}}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	runs := e.stepsRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "step:2 step:3" || len(runs[0].prs) != 2 {
		t.Fatalf("the steps run: tasks %s, %d pull requests", taskWords(runs[0]), len(runs[0].prs))
	}
	if e.gh.merges != 3 {
		t.Fatalf("%d merges", e.gh.merges)
	}
	steps := e.builds()[1]
	if !hasLine(e.messages(steps.ID), "The builder opened pull request #3: step 3 of 3, See the orders.") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(steps.ID), "\n"))
	}
}

// A steps build resumes after a crash at any of its writes: on another
// replica, once the lease has run out, it goes on from where it was, each
// step merged and told once.
func TestAStepsBuildResumesAfterACrashAtEveryWrite(t *testing.T) {
	ctx := context.Background()
	// How many writes the steps build makes, once the first build is done.
	happy := stepsEnv(t, bakerySteps, true, true)
	if ok, err := happy.engine("w1").RunOnce(ctx); !ok || err != nil {
		t.Fatalf("the first build: %v, %v", ok, err)
	}
	writes := crashOrchestratorAt(happy.st, 0)
	if ok, err := happy.engine("w1").RunOnce(ctx); !ok || err != nil {
		t.Fatalf("the steps build: %v, %v", ok, err)
	}
	total := *writes
	if total < 20 {
		t.Fatalf("only %d writes", total)
	}
	for n := 1; n <= total; n++ {
		e := stepsEnv(t, bakerySteps, true, true)
		if ok, err := e.engine("w1").RunOnce(ctx); !ok || err != nil {
			t.Fatalf("write %d: the first build: %v, %v", n, ok, err)
		}
		crashOrchestratorAt(e.st, n)
		ok, err := e.engine("w1").RunOnce(ctx)
		if !ok || !errors.Is(err, storefake.ErrInjected) {
			t.Fatalf("write %d: the first replica did not stop at it: %v, %v", n, ok, err)
		}
		e.st.Fail = nil
		e.clock.Add(3 * time.Minute)
		e.runAll(e.engine("w2"))
		if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
			t.Fatalf("write %d: the builds ran as %s", n, got)
		}
		if e.gh.merges != 3 || len(e.stepsRuns()) != 1 {
			t.Fatalf("write %d: %d merges, %d steps runs", n, e.gh.merges, len(e.stepsRuns()))
		}
		e.wantNotices(
			"Step 1 of 3, Browse cakes, is live: "+liveURL+". Now building step 2 of 3: Order a cake.",
			"Step 2 of 3, Order a cake, is live: "+liveURL+". Now building step 3 of 3: See the orders.",
			"All 3 steps are live: "+liveURL+".",
		)
	}
}

// A project made before the steps agent (one application, or a builder's
// application holding builder alone) is built as it was, a run of its one
// builder a step, with the switch on and a platform that takes several.
func TestAProjectFromBeforeIsBuiltAsItWasWithTheSwitchOn(t *testing.T) {
	for _, from := range []string{"one application", "the builder's own application"} {
		t.Run(from, func(t *testing.T) {
			e := newBareEnv(t)
			e.stepsInOneRun, e.pf.severalPRs = true, true
			if from == "one application" {
				e.madeWithOneApplication()
			} else {
				e.pf.oldBuilder = true
			}
			e.proposeWithSteps(bakerySteps)
			e.build = e.buildWithDesign()
			e.runAll(e.engine("w1"))
			if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
				t.Fatalf("the builds ran as %s", got)
			}
			if got := strings.Join(e.services(), " "); got != strings.Repeat(firstBuilder+" ", 2)+firstBuilder {
				t.Fatalf("the runs were of %s", got)
			}
			if p := e.project1(); p.StepsServiceID != "" || p.BuilderServiceID != firstBuilder || p.Status != store.ProjectLive {
				t.Fatalf("project %+v", p)
			}
			if in := e.pf.inputs(); !strings.HasPrefix(in[1], "Build step 2 of 3: Order a cake.") {
				t.Fatalf("step 2's input: %q", in[1])
			}
		})
	}
}

// A project from before whose step build was running as RAK was released
// (its row as the code before wrote it: no steps agent, a step build at its
// run) goes on as it was, on its one builder, and the step after it too.
func TestAProjectFromBeforeMidStepGoesOnAsItWas(t *testing.T) {
	e := newBareEnv(t)
	e.madeWithOneApplication()
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	ctx := context.Background()
	// Step 1, and step 2's build begun by the code before: its run started,
	// the build at its run stage.
	if ok, err := e.engine("w1").RunOnce(ctx); !ok || err != nil {
		t.Fatalf("step 1: %v, %v", ok, err)
	}
	step2 := e.builds()[1]
	run, err := e.pf.RunAgent(ctx, firstBuilder, stepInput(e.spec, 2, serverNone)+"\n\n"+runMarker(step2.ID, 1))
	if err != nil {
		t.Fatal(err)
	}
	step2, ok, err := e.st.ClaimBuild(ctx, "old", time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	step2.Status, step2.Stage, step2.RunID = store.BuildRunning, store.StageRun, run.ID
	if err := e.st.UpdateBuild(store.WithLeaseHolder(ctx, "old"), step2); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(3 * time.Minute)
	// RAK, released with the switch on, the platform taking several.
	e.stepsInOneRun, e.pf.severalPRs = true, true
	e.runAll(e.engine("w2"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if got := strings.Join(e.services(), " "); got != strings.Repeat(firstBuilder+" ", 2)+firstBuilder {
		t.Fatalf("the runs were of %s", got)
	}
	if got := e.builds()[1]; got.RunID != run.ID {
		t.Fatalf("step 2 ran %s, not its own run %s", got.RunID, run.ID)
	}
}

// Step 1, and a fix of it, are the first builder's; every later step,
// change and fix the steps agent's.
func TestWhichAgentEachBuildRuns(t *testing.T) {
	p := store.Project{BuilderServiceID: firstBuilder, StepsServiceID: stepsBuilder}
	old := store.Project{BuilderServiceID: firstBuilder}
	for _, c := range []struct {
		b         store.Build
		new, from string
	}{
		{store.Build{Kind: store.BuildInitial}, firstBuilder, firstBuilder},
		{store.Build{Kind: store.BuildFix, Step: 1}, firstBuilder, firstBuilder},
		{store.Build{Kind: store.BuildStep, Step: 2}, stepsBuilder, firstBuilder},
		{store.Build{Kind: store.BuildSteps, Step: 2}, stepsBuilder, firstBuilder},
		{store.Build{Kind: store.BuildFix, Step: 2}, stepsBuilder, firstBuilder},
		{store.Build{Kind: store.BuildChange, ChangeID: "c"}, stepsBuilder, firstBuilder},
		{store.Build{Kind: store.BuildFix, ChangeID: "c"}, stepsBuilder, firstBuilder},
	} {
		if got := (&work{p: p, b: c.b}).agentService(); got != c.new {
			t.Errorf("%s step %d of a new project runs %s", c.b.Kind, c.b.Step, got)
		}
		if got := (&work{p: old, b: c.b}).agentService(); got != c.from {
			t.Errorf("%s step %d of a project from before runs %s", c.b.Kind, c.b.Step, got)
		}
	}
}

// crashOrchestratorAt is crashAt of the orchestrator's writes alone: RAK's
// MCP server, which keeps what the builder says it published, is another
// process.
func crashOrchestratorAt(st *storefake.Store, n int) *int {
	count := 0
	var mu sync.Mutex
	st.Fail = func(method string) error {
		if method == "PublishTask" {
			return nil
		}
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
