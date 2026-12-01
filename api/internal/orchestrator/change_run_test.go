package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A change's steps after its first in one run (docs/plans/builder-loop.md):
// where the steps after the first are built in one run, a change plan's
// first step is a change build of its own, and as it goes live the rest are
// one change's steps run of the steps agent, each step its own pull request,
// released and told live as it goes.

// changeRunEnv is a new project live in all its steps (step 1 on the first
// builder, the rest in one run), RAK set to build in one run where the
// platform takes several, with sellerPortal accepted: its first step's
// change build queued.
func changeRunEnv(t *testing.T) (*env, store.ChangeRequest) {
	t.Helper()
	e := stepsEnv(t, bakerySteps, true, true)
	c := e.livePlan(sellerPortal)
	return e, c
}

// changeKinds is the project's builds after the app's own two (its step 1
// and its steps run), oldest first: a change's steps run as run:<the step it
// began at>, any other as kind:<its change's step>, each with its status.
func (e *env) changeKinds() string {
	var out []string
	for _, b := range e.builds()[2:] {
		if b.ChangeRun() {
			out = append(out, fmt.Sprintf("run:%d:%s", b.ChangeRunFirst(), b.Status))
			continue
		}
		out = append(out, fmt.Sprintf("%s:%d:%s", b.Kind, store.StepOfChange(b), b.Status))
	}
	return strings.Join(out, " ")
}

// changeRuns is the change's steps runs: every steps run after the app's.
func (e *env) changeRuns() []*stepsRun {
	return e.stepsRuns()[1:]
}

// The app's own notices, before the change.
var appLive = []string{
	"Step 1 of 3, Browse cakes, is live: " + liveURL + ". Now building step 2 of 3: Order a cake.",
	"Step 2 of 3, Order a cake, is live: " + liveURL + ". Now building step 3 of 3: See the orders.",
	"All 3 steps are live: " + liveURL + ".",
}

// sellerPortalLive is each of sellerPortal's steps told live, as a change
// build of each told it.
var sellerPortalLive = []string{
	"Seller portal: step 1 of 3, Sellers sign in, is live: " + liveURL + ". Now building step 2 of 3: List your products.",
	"Seller portal: step 2 of 3, List your products, is live: " + liveURL + ". Now building step 3 of 3: Orders.",
	"Seller portal is done: all 3 steps are live: " + liveURL + ".",
}

func TestAChangesStepsAfterItsFirstAreOneRun(t *testing.T) {
	e, c := changeRunEnv(t)
	e.pf.stepsScripts = []stepsRun{{cost: 1_500_000}}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	if got := strings.Join(e.services()[2:], " "); got != stepsBuilder+" "+stepsBuilder {
		t.Fatalf("the change's runs were of %s", got)
	}
	// Step 1 was its own run; steps 2 and 3 one run, each its own task.
	runs := e.changeRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "change:2 change:3" || len(runs[0].prs) != 2 || runs[0].status != inframan.RunSucceeded {
		t.Fatalf("the change's steps runs: %d", len(runs))
	}
	in := e.pf.inputs()
	if len(in) != 4 {
		t.Fatalf("%d runs", len(in))
	}
	if !strings.Contains(in[2], "Make step 1 of 3 of a change the owner asked for") || !strings.Contains(in[2], buildtask.ReuseLine) {
		t.Fatalf("step 1's input: %q", in[2])
	}
	run := in[3]
	for _, want := range []string{
		`This run builds steps 2 to 3 of a change the owner asked for, "Seller portal", one task at a time, each its own pull request`,
		"Make step 2 of 3 of a change the owner asked for", sellerPortal.Steps[1].Description,
		"the later steps are this run's next tasks, once this one is live, so build nothing of them now", buildtask.ReuseLine,
		`Open its pull request titled "Change step 2: …", then call rak_next_task with it.`,
	} {
		if !strings.Contains(run, want) {
			t.Fatalf("the run's input lacks %q: %q", want, run)
		}
	}
	if strings.Contains(run, sellerPortal.Steps[2].Description) {
		t.Fatalf("the run's input holds step 3's description: %q", run)
	}
	if next := runs[0].tasks[1]; next.Step != 3 || next.Of != 3 || next.Title != "Orders" ||
		!strings.Contains(next.WhatToDo, `"Change step 3: …", then call rak_next_task`) {
		t.Fatalf("the run's second task: %+v", next)
	}
	// Each step went live as it went, and is told as a change build's.
	ns := e.wantNotices(append(append([]string{}, appLive...), sellerPortalLive...)...)
	b := e.builds()[3]
	if b.ChangeStep != 3 || b.Task != "" || b.TasksLive != 2 || b.ChangeRunFirst() != 2 || b.ChangeRunLive() != 3 ||
		b.Step != 0 || b.SpecID != "" || b.FirstStep != 0 || b.LiveThrough != 0 {
		t.Fatalf("the change's steps run: %+v", b)
	}
	if card := ns[3].card; card.Next == nil || card.Next.BuildID != b.ID || card.Next.BuildKind != store.BuildSteps ||
		card.Next.ChangeStep != 2 || card.Next.ChangeSteps != 3 {
		t.Fatalf("step 1's notice: %+v", card)
	}
	if card := ns[4].card; card.Event != store.NoticeChangeStepLive || card.BuildID != b.ID || card.ChangeID != c.ID ||
		card.ChangeStep != 2 || card.Next == nil || card.Next.BuildID != b.ID || card.Next.ChangeStep != 3 {
		t.Fatalf("step 2's notice: %+v", card)
	}
	if card := ns[5].card; card.Event != store.NoticeChangeLive || card.ChangeStep != 3 || card.Next != nil {
		t.Fatalf("the last notice: %+v", card)
	}
	c = e.change(c.ID)
	if c.Status != store.ChangeDone || c.StepNow != 0 {
		t.Fatalf("the plan %+v", c)
	}
	for k, st := range c.Progress {
		if st.State != store.StepLive {
			t.Errorf("step %d %+v", k+1, st)
		}
	}
	// Step 1's merge, then steps 2's and 3's, after the app's three.
	if e.gh.merges != 6 {
		t.Fatalf("%d merges", e.gh.merges)
	}
	msgs := e.messages(b.ID)
	for _, want := range []string{
		"The builder is building steps 2 to 3 of Seller portal in one run, beginning with step 2 of 3 of Seller portal, List your products.",
		"The builder opened pull request #5: step 2 of 3 of Seller portal, List your products.",
		"Seller portal: step 2 of 3, List your products, is live at " + liveURL + ".",
		"Seller portal: step 3 of 3, Orders, is live at " + liveURL + ".",
		"The builder's run has ended: steps 2 to 3 of Seller portal are live.",
	} {
		if !hasLine(msgs, want) {
			t.Fatalf("no %q in\n%s", want, strings.Join(msgs, "\n"))
		}
	}
	if got := chargeWords(e.runCharges()); got != "run-1 Building step 1, run-3 Making a change, step 1 of 3, run-4 Making a change, steps 2 to 3 of 3" {
		t.Fatalf("the charges %s", got)
	}
	// CHANGES.md has the plan once, as its first step's build wrote it.
	changes := e.gh.file(bakeryRepo, "CHANGES.md")
	if strings.Count(changes, "Seller portal") != 1 || !strings.Contains(changes, "3. **Orders**: The seller's orders (/sell/orders).") {
		t.Fatalf("CHANGES.md = %q", changes)
	}
	if p := e.project1(); p.Status != store.ProjectLive || p.Error != "" {
		t.Fatalf("project %+v", p)
	}
	if ok, _ := e.engine("w1").RunOnce(context.Background()); ok {
		t.Fatal("a build after the change")
	}
}

// Where the steps after the first are not built in one run (RAK not set to,
// a platform from before, or the light builders, whose budget is a step's
// work), each step of a change is a change build and a run of its own, as
// it was.
func TestAChangeIsBuiltAStepARunWhereTheStepsAreNotOneRun(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(e *env)
	}{
		{"the switch off", func(e *env) { e.stepsInOneRun = false }},
		{"a platform from before", func(e *env) { e.pf.severalPRs = false }},
		{"the light builders", func(e *env) { e.onPlan(plans.GoLive, 1000*plans.MilliPerCredit) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, _ := changeRunEnv(t)
			c.set(e)
			e.runAll(e.engine("w1"))
			if got := e.changeKinds(); got != "change:1:succeeded change:2:succeeded change:3:succeeded" {
				t.Fatalf("the change's builds ran as %s", got)
			}
			if len(e.changeRuns()) != 0 {
				t.Fatal("a change's steps run")
			}
			e.wantNotices(append(append([]string{}, appLive...), sellerPortalLive...)...)
		})
	}
}

// A change whose next step was queued as a change build of its own by the
// code before goes on as queued: that step is its own run, and the steps
// after it one run, each built once.
func TestAChangeStepQueuedBeforeGoesOnAsQueued(t *testing.T) {
	e, c := changeRunEnv(t)
	ctx := context.Background()
	e.stepsInOneRun = false
	if ok, err := e.engine("w1").RunOnce(ctx); !ok || err != nil {
		t.Fatalf("step 1: %v, %v", ok, err)
	}
	if got := e.changeKinds(); got != "change:1:succeeded change:2:queued" {
		t.Fatalf("the builds before: %s", got)
	}
	e.stepsInOneRun = true
	e.runAll(e.engine("w2"))
	if got := e.changeKinds(); got != "change:1:succeeded change:2:succeeded run:3:succeeded" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	in := e.pf.inputs()
	if len(in) != 5 || !strings.Contains(in[3], "the later steps are for later runs") ||
		!strings.HasPrefix(in[4], `This run builds step 3 of a change the owner asked for, "Seller portal"`) {
		t.Fatalf("the inputs: %q", in[2:])
	}
	if runs := e.changeRuns(); len(runs) != 1 || taskWords(runs[0]) != "change:3" {
		t.Fatalf("the change's steps runs: %d", len(runs))
	}
	if e.gh.merges != 6 {
		t.Fatalf("%d merges", e.gh.merges)
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
	e.wantNotices(append(append([]string{}, appLive...), sellerPortalLive...)...)
}

// A step's release that fails while the run goes on is the run's next task,
// a fix, its failure quoted; once it is live, the run goes on to the next
// step. The failed release tells nothing: its fix is the same work going on.
func TestAChangeStepsReleaseThatFailsIsFixedInTheRun(t *testing.T) {
	e, c := changeRunEnv(t)
	// The app's three merges and step 1's, then step 2's (fails), its fix's
	// and step 3's.
	e.pf.releases = []string{"succeeded", "succeeded", "succeeded", "succeeded", "failed"}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	runs := e.changeRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "change:2 fix:0 change:3" {
		t.Fatalf("the change's steps run: tasks %s", taskWords(runs[0]))
	}
	fix := runs[0].tasks[1]
	if !strings.Contains(fix.Error, "npm ERR! build failed") ||
		!strings.Contains(fix.WhatToDo, `The release of step 2 of 3 of the change "Seller portal", List your products, failed`) ||
		!strings.Contains(fix.WhatToDo, `"Fix: …"`) {
		t.Fatalf("the fix task: %+v", fix)
	}
	b := e.builds()[3]
	if !hasLine(e.messages(b.ID), "RAK asked the builder's run to fix step 2 of 3 of Seller portal, List your products (fix 1 of 2).") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(b.ID), "\n"))
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
	e.wantNotices(append(append([]string{}, appLive...), sellerPortalLive...)...)
}

// A run that ends before it fixed a step's release that failed has a fix
// build mend it, as a change build's step is mended; the steps after it go
// on in a new run once the fix is live.
func TestAChangesRunThatEndsBeforeItsFixQueuesAFixBuild(t *testing.T) {
	e, c := changeRunEnv(t)
	e.pf.releases = []string{"succeeded", "succeeded", "succeeded", "succeeded", "failed"}
	e.pf.stepsScripts = []stepsRun{{endAtTask: 2, end: inframan.RunTimedOut}}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:failed fix:2:succeeded run:3:succeeded" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	if got := strings.Join(e.services()[2:], " "); got != strings.TrimSpace(strings.Repeat(stepsBuilder+" ", 4)) {
		t.Fatalf("the change's runs were of %s", got)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[3].ID), "The builder's run ended before it fixed release 5 (it ran out of time). RAK asked the builder to fix it (fix 1 of 2).") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(bs[3].ID), "\n"))
	}
	if in := e.pf.inputs()[4]; !strings.HasPrefix(in, `You were building step 2 of 3 of the change "Seller portal", List your products, and its release failed.`) {
		t.Fatalf("the fix's input: %q", in)
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
	e.wantNotices(append(append([]string{}, appLive...), sellerPortalLive...)...)
}

// A change accepted while a plan's steps run builds waits until the plan is
// done, as it waits for a plan built a step a build: then it is a build of
// its own, which writes it to CHANGES.md.
func TestAChangeAcceptedDuringAChangesRunWaitsForIt(t *testing.T) {
	e, plan := changeRunEnv(t)
	ctx := context.Background()
	other, _ := e.st.ProposeChange(ctx, e.project.ID, "A bigger logo.")
	other, b, err := e.st.QueueChangeBuild(ctx, other.ID)
	if err != nil || b.ID != e.build.ID {
		t.Fatalf("accepted: %v, the build %+v", err, b)
	}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded change:1:succeeded" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	if bs := e.builds(); bs[3].ChangeID != plan.ID || bs[4].ChangeID != other.ID {
		t.Fatalf("the builds %+v", bs[2:])
	}
	if e.change(plan.ID).Status != store.ChangeDone || e.change(other.ID).Status != store.ChangeDone {
		t.Fatal("a change is not done")
	}
	if md := e.gh.file(bakeryRepo, "CHANGES.md"); !strings.Contains(md, "A bigger logo.") {
		t.Fatalf("CHANGES.md = %q", md)
	}
	e.wantNotices(append(append(append([]string{}, appLive...), sellerPortalLive...),
		"Now making your next change: A bigger logo.",
		"Your change is live: "+liveURL+".")...)
}

// A step whose release fails mid-run, its fixes spent, fails the run's build
// for good, as a change build's step does: the plan stops there, the steps
// after it waiting, the run stopped, the customer told; resumed, the step is
// built again, and the steps after it in one run.
func TestAChangeStepThatFailsForGoodInTheRunStopsThePlan(t *testing.T) {
	e, c := changeRunEnv(t)
	e.pf.releases = []string{"succeeded", "succeeded", "succeeded", "succeeded", "failed", "failed", "failed"}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:failed" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	if taskWords(e.changeRuns()[0]) != "change:2 fix:0 fix:0" || len(e.pf.stopped) != 1 {
		t.Fatalf("the run's tasks %s, stopped %v", taskWords(e.changeRuns()[0]), e.pf.stopped)
	}
	c = e.change(c.ID)
	if c.Status != store.ChangeFailed || c.StepNow != 0 || c.Progress[0].State != store.StepLive ||
		c.Progress[1].State != store.StepFailed || c.Progress[1].Error == "" || c.Progress[2].State != store.StepPending || !store.Resumable(c) {
		t.Fatalf("the plan %+v", c)
	}
	p := e.project1()
	if p.Status != store.ProjectLive || !strings.HasPrefix(p.Error, "Seller portal: step 2 of 3, List your products, did not go live: The app's release") {
		t.Fatalf("project %+v", p)
	}
	ns := e.notices()
	last := ns[len(ns)-1]
	if last.card.Event != store.NoticeFailed || last.card.ChangeID != c.ID || last.card.ChangeStep != 2 || last.card.ChangeSteps != 3 ||
		!strings.Contains(last.text, "Seller portal: step 2 of 3, List your products, did not go live") ||
		!strings.Contains(last.text, "you can try again from step 2") {
		t.Fatalf("the last notice %q %+v", last.text, last.card)
	}
	// Nothing builds it again by itself.
	e.clock.Add(time.Hour)
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:failed" {
		t.Fatalf("the builds ran as %s", got)
	}
	c, b, err := e.st.ResumeChange(context.Background(), c.ID)
	if err != nil || b.ChangeStep != 2 {
		t.Fatalf("resumed: %v, %+v", err, b)
	}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:failed change:2:succeeded run:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
}

// A run that ends with a step of the change left (its time, its budget) is
// followed by a new change's steps run from that step: each step told once.
func TestAChangesRunThatEndsWithAStepLeftGoesOnInANewRun(t *testing.T) {
	e, c := changeRunEnv(t)
	e.pf.stepsScripts = []stepsRun{{stopAfter: 1, end: inframan.RunTimedOut}}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded run:3:succeeded" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[3].ID), "The builder's run ended (it ran out of time) before step 3 of 3 of Seller portal, Orders: RAK goes on from there in a new run.") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(bs[3].ID), "\n"))
	}
	if in := e.pf.inputs(); !strings.HasPrefix(in[4], `This run builds step 3 of a change the owner asked for, "Seller portal"`) {
		t.Fatalf("the second run's input: %q", in[4])
	}
	if runs := e.changeRuns(); len(runs) != 2 || taskWords(runs[0]) != "change:2" || taskWords(runs[1]) != "change:3" {
		t.Fatalf("the change's steps runs: %d", len(runs))
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
	e.wantNotices(append(append([]string{}, appLive...), sellerPortalLive...)...)
}

// A run that ends with its step unfinished (Inframan's partial publish, a
// draft) has that work left unmerged, and a new run builds the step again,
// as a run of the spec's steps does.
func TestAChangesRunWhoseStepIsLeftUnfinishedBuildsItAgain(t *testing.T) {
	e, c := changeRunEnv(t)
	e.pf.stepsScripts = []stepsRun{{partialAt: 2, saysPartial: true, end: inframan.RunTimedOut}}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded run:3:succeeded" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	runs := e.changeRuns()
	left := unfinishedOf(runs[0])
	if len(runs) != 2 || len(left) != 1 || taskWords(runs[1]) != "change:3" {
		t.Fatalf("the change's steps runs: %d", len(runs))
	}
	if e.gh.merges != 6 {
		t.Fatalf("%d merges", e.gh.merges)
	}
	if pr, err := e.gh.prLocked(e.project1().RepoFullName, left[0].Number); err != nil || pr.Merged || pr.State != "open" {
		t.Fatalf("the unfinished pull request: %+v, %v", pr, err)
	}
	if !hasLine(e.messages(e.builds()[3].ID), "The builder's run ended before it finished step 3 of 3 of Seller portal, Orders: what it had is in pull request #") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(e.builds()[3].ID), "\n"))
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
}

// A step the builder says needs no change (rak_next_task's published.none)
// is counted live, and the run goes on to the next: nothing new went live,
// so the customer is told nothing of it.
func TestAChangesStepThatNeedsNoChangeIsCountedDone(t *testing.T) {
	e, c := changeRunEnv(t)
	e.pf.stepsScripts = []stepsRun{{noneAt: 1}}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	if runs := e.changeRuns(); len(runs) != 1 || taskWords(runs[0]) != "change:2 change:3" || len(runs[0].prs) != 1 {
		t.Fatalf("the change's steps run: %d", len(runs))
	}
	b := e.builds()[3]
	if !hasLine(e.messages(b.ID), "The builder opened no pull request for step 2 of 3 of Seller portal, List your products, as it needed no change: The app does it already.") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(b.ID), "\n"))
	}
	if e.gh.merges != 5 {
		t.Fatalf("%d merges", e.gh.merges)
	}
	c = e.change(c.ID)
	if c.Status != store.ChangeDone || c.Progress[1].State != store.StepLive {
		t.Fatalf("the plan %+v", c)
	}
	e.wantNotices(append(append([]string{}, appLive...), sellerPortalLive[0], sellerPortalLive[2])...)
}

// A change's steps run is given its next step only while its owner's credits
// cover it, as a run of the spec's steps is: short of them, the run ends and
// is charged, and the step's build waits for the credits, then goes on.
func TestAChangesRunIsGivenAStepOnlyWhileTheCreditsCoverIt(t *testing.T) {
	e, c := changeRunEnv(t)
	// Step 1 costs 25.7 and leaves 14.3, which starts the run (Pro's builders
	// need 10); step 2 counted at 10 leaves 4.3, short of step 3's 10.
	e.onPlan(plans.Pro, 40*plans.MilliPerCredit)
	e.pf.stepsRun.cost = 500_000 // 4.4 credits
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded run:3:queued" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[3].ID), "Seller portal: step 3 of 3, Orders, waits for credits: its builder needs 10 credits for it, and about 4.3 "+
		"are left once this run's work so far is charged. RAK ends this run here, and a new run starts it once they are there.") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(bs[3].ID), "\n"))
	}
	if !strings.HasPrefix(bs[4].Error, "out_of_credits: The builder needs 10 credits to start, and 9.9 are left.") || bs[4].RunID != "" {
		t.Fatalf("step 3's build %+v", bs[4])
	}
	c = e.change(c.ID)
	if c.Status != store.ChangeAccepted || c.StepNow != 3 || c.Progress[1].State != store.StepLive || c.Progress[2].State != store.StepWaitingCredits {
		t.Fatalf("the plan %+v", c)
	}
	ns := e.noticeTexts()[len(appLive):]
	if len(ns) != 4 || ns[0] != sellerPortalLive[0] || ns[1] != "Seller portal: step 2 of 3, List your products, is live: "+liveURL+"." ||
		ns[2] != "Now building step 3 of 3: Orders." || !strings.HasPrefix(ns[3], "Seller portal: step 3 of 3, Orders, waits for credits, so RAK has not started it.") {
		t.Fatalf("the notices:\n%s", strings.Join(ns, "\n"))
	}
	e.giveCredits(100)
	e.clock.Add(6 * time.Minute)
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded run:3:succeeded" {
		t.Fatalf("after the credits the builds ran as %s", got)
	}
	if got := chargeWords(e.runCharges()); got != "run-1 Building step 1, run-3 Making a change, step 1 of 3, run-4 Making a change, step 2 of 3, "+
		"run-5 Making a change, step 3 of 3" {
		t.Fatalf("the charges %s", got)
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
}

// An amendment accepted while the run builds a step replaces the steps not
// started: the run builds the amendment's steps next, in the same run, and
// CHANGES.md is written again with the plan as it is now, as the next
// step's own build would write it.
func TestAnAmendmentIsBuiltByTheChangesRunAtItsNextStep(t *testing.T) {
	e, c := changeRunEnv(t)
	ctx := context.Background()
	amended := false
	e.pf.onTask = func(n int, a buildtask.Answer) {
		if amended || a.Task != buildtask.KindChange {
			return
		}
		amended = true
		x, err := e.st.ProposeChangePlan(ctx, e.project.ID, store.ChangePlan{Description: "Payouts in place of orders.", Amends: c.ID,
			Steps: []store.ChangeStep{
				{Title: "Payouts", Description: "What each seller is owed (/sell/payouts)."},
				{Title: "Reviews", Description: "Buyers review sellers (/sell/reviews)."},
			}})
		if err != nil {
			t.Error(err)
			return
		}
		if plan, _, err := e.st.QueueChangeBuild(ctx, x.ID); err != nil || plan.ID != c.ID || len(plan.Steps) != 4 {
			t.Errorf("the amendment accepted: %v, %+v", err, plan)
		}
	}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded" {
		t.Fatalf("the change's builds ran as %s", got)
	}
	runs := e.changeRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "change:2 change:3 change:4" || runs[0].tasks[1].Title != "Payouts" || runs[0].tasks[2].Title != "Reviews" {
		t.Fatalf("the change's steps run: %d", len(runs))
	}
	md := e.gh.file(bakeryRepo, "CHANGES.md")
	if !strings.Contains(md, "3. **Payouts**") || !strings.Contains(md, "4. **Reviews**") || strings.Contains(md, "**Orders**") {
		t.Fatalf("CHANGES.md = %q", md)
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone || len(c.Progress) != 4 {
		t.Fatalf("the plan %+v", c)
	}
	e.wantNotices(append(append([]string{}, appLive...),
		sellerPortalLive[0],
		"Seller portal: step 2 of 4, List your products, is live: "+liveURL+". Now building step 3 of 4: Payouts.",
		"Seller portal: step 3 of 4, Payouts, is live: "+liveURL+". Now building step 4 of 4: Reviews.",
		"Seller portal is done: all 4 steps are live: "+liveURL+".",
	)...)
}

// A change's steps run resumes after a crash at any of its writes: on
// another replica, once the lease has run out, it goes on from where it was,
// each step merged and told once.
func TestAChangesRunResumesAfterACrashAtEveryWrite(t *testing.T) {
	ctx := context.Background()
	// How many writes the change's steps run makes, once step 1 is live.
	happy, _ := changeRunEnv(t)
	if ok, err := happy.engine("w1").RunOnce(ctx); !ok || err != nil {
		t.Fatalf("step 1: %v, %v", ok, err)
	}
	writes := crashOrchestratorAt(happy.st, 0)
	if ok, err := happy.engine("w1").RunOnce(ctx); !ok || err != nil {
		t.Fatalf("the run: %v, %v", ok, err)
	}
	total := *writes
	if total < 20 {
		t.Fatalf("only %d writes", total)
	}
	for n := 1; n <= total; n++ {
		e, c := changeRunEnv(t)
		if ok, err := e.engine("w1").RunOnce(ctx); !ok || err != nil {
			t.Fatalf("write %d: step 1: %v, %v", n, ok, err)
		}
		crashOrchestratorAt(e.st, n)
		ok, err := e.engine("w1").RunOnce(ctx)
		if !ok || !errors.Is(err, storefake.ErrInjected) {
			t.Fatalf("write %d: the first replica did not stop at it: %v, %v", n, ok, err)
		}
		e.st.Fail = nil
		e.clock.Add(3 * time.Minute)
		e.runAll(e.engine("w2"))
		if got := e.changeKinds(); got != "change:1:succeeded run:2:succeeded" {
			t.Fatalf("write %d: the change's builds ran as %s", n, got)
		}
		if e.gh.merges != 6 || len(e.changeRuns()) != 1 {
			t.Fatalf("write %d: %d merges, %d change runs", n, e.gh.merges, len(e.changeRuns()))
		}
		if c = e.change(c.ID); c.Status != store.ChangeDone {
			t.Fatalf("write %d: the plan %+v", n, c)
		}
		e.wantNotices(append(append([]string{}, appLive...), sellerPortalLive...)...)
	}
}
