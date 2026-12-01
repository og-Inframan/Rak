package orchestrator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A steps run's limits and its owner's credits (docs/plans/builder-loop.md):
// a run that nears its time or its budget publishes what it has of its task
// as unfinished work, which RAK never merges; a run is given a task only
// while its owner's credits cover it; and a run stopped as its build fails is
// charged what it spent.

// unfinishedOf is the run's pull requests that were left unfinished.
func unfinishedOf(sr *stepsRun) []inframan.PullRequest {
	var out []inframan.PullRequest
	for _, pr := range sr.prs {
		if pr.Unfinished() {
			out = append(out, pr)
		}
	}
	return out
}

// A run that nears its limit as it builds a task publishes what it has as
// unfinished work (a draft): RAK merges none of it, whether or not the
// builder says it published it for the task, and a new run builds the task
// again, in full, from the step before it live.
func TestARunsUnfinishedWorkIsNeverMerged(t *testing.T) {
	for _, says := range []bool{false, true} {
		name := "the run ends"
		if says {
			name = "the builder says it published it"
		}
		t.Run(name, func(t *testing.T) {
			e := stepsEnv(t, fourSteps, true, true)
			e.pf.stepsScripts = []stepsRun{{partialAt: 2, saysPartial: says, end: inframan.RunTimedOut}}
			e.runAll(e.engine("w1"))
			if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded steps:3:succeeded" {
				t.Fatalf("the builds ran as %s", got)
			}
			runs := e.stepsRuns()
			if len(runs) != 2 || taskWords(runs[0]) != "step:2 step:3" || taskWords(runs[1]) != "step:3 step:4" {
				t.Fatalf("the steps runs: %d", len(runs))
			}
			left := unfinishedOf(runs[0])
			if len(left) != 1 {
				t.Fatalf("the first run's unfinished pull requests: %+v", runs[0].prs)
			}
			// Step 1's, step 2's, then step 3's and step 4's of the second
			// run: the unfinished one is left open, unmerged.
			if e.gh.merges != 4 {
				t.Fatalf("%d merges", e.gh.merges)
			}
			if pr, err := e.gh.prLocked(e.project1().RepoFullName, left[0].Number); err != nil || pr.Merged || pr.State != "open" {
				t.Fatalf("the unfinished pull request: %+v, %v", pr, err)
			}
			first := e.builds()[1]
			if first.LiveThrough != 2 || first.LastPR >= left[0].Number {
				t.Fatalf("the first steps build: %+v", first)
			}
			if !hasLine(e.messages(first.ID), "The builder's run ended before it finished step 3 of 4, See the orders: what it had is in pull request #") ||
				!hasLine(e.messages(first.ID), "The builder's run ended (it ran out of time) before step 3 of 4, See the orders: RAK goes on from there in a new run.") {
				t.Fatalf("events:\n%s", strings.Join(e.messages(first.ID), "\n"))
			}
			e.wantNotices(
				"Step 1 of 4, Browse cakes, is live: "+liveURL+". Now building step 2 of 4: Order a cake.",
				"Step 2 of 4, Order a cake, is live: "+liveURL+". Now building step 3 of 4: See the orders.",
				"Step 3 of 4, See the orders, is live: "+liveURL+". Now building step 4 of 4: Gallery.",
				"All 4 steps are live: "+liveURL+".",
			)
		})
	}
}

// A run whose first task is left unfinished is run once more, as one that
// opened nothing is; its unfinished work is not merged.
func TestARunWhoseFirstTaskIsLeftUnfinishedIsRunAgain(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.pf.stepsScripts = []stepsRun{{partialAt: 1, saysPartial: true, end: inframan.RunBudgetReached}}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	runs := e.stepsRuns()
	if len(runs) != 2 || taskWords(runs[0]) != "step:2" || taskWords(runs[1]) != "step:2 step:3" || len(unfinishedOf(runs[0])) != 1 {
		t.Fatalf("the steps runs: %d", len(runs))
	}
	if e.gh.merges != 3 {
		t.Fatalf("%d merges", e.gh.merges)
	}
	steps := e.builds()[1]
	if steps.Attempt != 2 || !hasLine(e.messages(steps.ID), retryPrefix+"it reached its budget."+retrySuffix) {
		t.Fatalf("the steps build: %+v\n%s", steps, strings.Join(e.messages(steps.ID), "\n"))
	}
}

// Unfinished work the run goes on to finish (its next publish, into the same
// pull request, is not partial) is merged once finished, and the run goes
// on.
func TestUnfinishedWorkTheRunFinishesIsMergedOnceFinished(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.pf.stepsScripts = []stepsRun{{partialAt: 2, saysPartial: true, finishPartial: true}}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	runs := e.stepsRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "step:2 step:3" || len(runs[0].prs) != 2 || len(unfinishedOf(runs[0])) != 0 ||
		runs[0].status != inframan.RunSucceeded {
		t.Fatalf("the steps run: %+v", runs)
	}
	if e.gh.merges != 3 {
		t.Fatalf("%d merges", e.gh.merges)
	}
}

// A run is given its next task only while its owner's credits cover it: its
// tasks so far are counted at what a run needs to start, as it is charged
// only as it ends. Short of them, the run ends with its summary, it is
// charged, and the next step's build waits for the credits, then goes on in
// a run of its own.
func TestARunIsGivenATaskOnlyWhileTheCreditsCoverIt(t *testing.T) {
	e := stepsEnv(t, fourSteps, true, true)
	// Step 1 costs 25.7 credits and leaves 14.3, which starts the steps run
	// (Pro's builders need 10); step 2 counted at 10 leaves 4.3, short of
	// step 3's 10.
	e.onPlan(plans.Pro, 40*plans.MilliPerCredit)
	e.pf.stepsRun.cost = 500_000 // 4.4 credits
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded steps:3:queued" {
		t.Fatalf("the builds ran as %s", got)
	}
	runs := e.stepsRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "step:2" || runs[0].status != inframan.RunSucceeded {
		t.Fatalf("the steps run: %+v", runs)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[1].ID), "Step 3 of 4, See the orders, waits for credits: its builder needs 10 credits for it, and about 4.3 are left "+
		"once this run's work so far is charged. RAK ends this run here, and a new run starts it once they are there.") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(bs[1].ID), "\n"))
	}
	if got := chargeWords(e.runCharges()); got != "run-1 Building step 1, run-2 Building step 2" {
		t.Fatalf("the charges %s", got)
	}
	// 14.304 less the run's 4.4 is 9.904: the next build waits.
	if !strings.HasPrefix(bs[2].Error, "out_of_credits: The builder needs 10 credits to start, and 9.9 are left.") || bs[2].RunID != "" {
		t.Fatalf("step 3's build %+v", bs[2])
	}
	if p := e.project1(); p.Status != store.ProjectLive || !strings.HasPrefix(p.Error, "Waiting for credits:") {
		t.Fatalf("project %+v", p)
	}
	// Step 2 live, told with nothing after it, as the run had no next task;
	// then what was queued as the run ended, which waits, as a later step's
	// build short of credits is told.
	ns := e.noticeTexts()
	if len(ns) != 4 || ns[1] != "Step 2 of 4, Order a cake, is live: "+liveURL+"." || ns[2] != "Now building step 3 of 4: See the orders." ||
		!strings.HasPrefix(ns[3], "Step 3 of 4, See the orders, waits for credits, so RAK has not started building it.") {
		t.Fatalf("the notices:\n%s", strings.Join(ns, "\n"))
	}
	// The credits come: the steps after go on, in a run of their own.
	e.giveCredits(100)
	e.clock.Add(6 * time.Minute)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded steps:3:succeeded" {
		t.Fatalf("after the credits the builds ran as %s", got)
	}
	if runs := e.stepsRuns(); len(runs) != 2 || taskWords(runs[1]) != "step:3 step:4" {
		t.Fatalf("the steps runs: %d", len(runs))
	}
	if got := chargeWords(e.runCharges()); got != "run-1 Building step 1, run-2 Building step 2, run-3 Building steps 3 to 4" {
		t.Fatalf("the charges %s", got)
	}
}

// A change the customer accepts while the run builds is given to the run
// only while the credits cover it too: short of them, it is a change build
// of its own, which waits for them.
func TestAChangeIsGivenToTheRunOnlyWhileTheCreditsCoverIt(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	ctx := context.Background()
	e.onPlan(plans.Pro, 40*plans.MilliPerCredit)
	e.pf.stepsRun.cost = 500_000
	var change store.ChangeRequest
	e.pf.onTask = func(n int, _ buildtask.Answer) {
		if change.ID == "" {
			c, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the cakes' sizes.")
			change, _ = e.st.AcceptChange(ctx, c.ID)
		}
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded change:0:queued" {
		t.Fatalf("the builds ran as %s", got)
	}
	if runs := e.stepsRuns(); len(runs) != 1 || taskWords(runs[0]) != "step:2" {
		t.Fatalf("the steps runs: %d", len(runs))
	}
	if !hasLine(e.messages(e.builds()[1].ID), "The change the owner accepted waits for credits:") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(e.builds()[1].ID), "\n"))
	}
}

// A release that fails while the run goes on, its owner short of credits for
// the fix, is a fix build's, which waits for them: the run is stopped, and
// charged what it spent.
func TestAFixTheCreditsDoNotCoverIsAFixBuilds(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.onPlan(plans.Pro, 40*plans.MilliPerCredit)
	e.pf.releases = []string{"succeeded", "failed"}
	e.pf.stepsRun.cost = 500_000
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:failed fix:2:queued" {
		t.Fatalf("the builds ran as %s", got)
	}
	runs := e.stepsRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "step:2" || len(e.pf.stopped) != 1 {
		t.Fatalf("the steps runs: %d, stopped %v", len(runs), e.pf.stopped)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[1].ID), "Its fix waits for credits: its builder needs 10 credits for it, and about 4.3 are left once this run's work so far is charged. RAK asked the builder to fix it (fix 1 of 2).") {
		t.Fatalf("events:\n%s", strings.Join(e.messages(bs[1].ID), "\n"))
	}
	if got := chargeWords(e.runCharges()); got != "run-1 Building step 1, run-2 Building step 2" {
		t.Fatalf("the charges %s", got)
	}
	if !strings.HasPrefix(bs[2].Error, "out_of_credits: ") {
		t.Fatalf("the fix build %+v", bs[2])
	}
}

// A run stopped as its build fails for good is charged what it spent: the
// tasks it built before (some of them live) are its owner's.
func TestARunStoppedAsItsBuildFailsIsCharged(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.pf.releases = []string{"succeeded", "failed", "failed", "failed"}
	e.pf.stepsRun.cost = 1_500_000
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:failed" {
		t.Fatalf("the builds ran as %s", got)
	}
	if len(e.pf.stopped) != 1 {
		t.Fatalf("runs stopped: %v", e.pf.stopped)
	}
	got := e.runCharges()
	if chargeWords(got) != "run-1 Building step 1, run-2 Building step 2" || got[1].Milli != 13_200 {
		t.Fatalf("the charges %+v", got)
	}
}

// A project on the light builders (Free, Go Live) builds each later step in a
// run of its own, with the switch on: a light run's budget is about one
// step's work, which one run of several steps would reach partway through
// its second.
func TestALightProjectBuildsEachLaterStepInARunOfItsOwn(t *testing.T) {
	for _, id := range []plans.ID{plans.Free, plans.GoLive} {
		t.Run(string(id), func(t *testing.T) {
			e := stepsEnv(t, bakerySteps, true, true)
			e.onPlan(id, 1000*plans.MilliPerCredit)
			e.runAll(e.engine("w1"))
			if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
				t.Fatalf("the builds ran as %s", got)
			}
			if got := strings.Join(e.services(), " "); got != firstBuilder+" "+stepsBuilder+" "+stepsBuilder {
				t.Fatalf("the runs were of %s", got)
			}
			if len(e.stepsRuns()) != 0 {
				t.Fatal("a steps run on the light builders")
			}
		})
	}
}

// A project on the Haiku builders (Showcase) builds the steps after the
// first in one run, as on the full builders: its steps agent has their
// budget.
func TestAHaikuProjectBuildsTheStepsInOneRun(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.onPlan(plans.Showcase, 1000*plans.MilliPerCredit)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if runs := e.stepsRuns(); len(runs) != 1 || taskWords(runs[0]) != "step:2 step:3" {
		t.Fatalf("the steps runs: %d", len(runs))
	}
}

// A change the run made as one of its tasks has no change build of its own,
// and is listed in CHANGES.md with the rest all the same, oldest first, as
// the next change build writes it.
func TestAChangeTheRunMadeIsInChangesMD(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	ctx := context.Background()
	var change store.ChangeRequest
	e.pf.onTask = func(n int, _ buildtask.Answer) {
		if change.ID == "" {
			c, _ := e.st.ProposeChange(ctx, e.project.ID, "Show the cakes' sizes.")
			change, _ = e.st.AcceptChange(ctx, c.ID)
		}
	}
	e.runAll(e.engine("w1"))
	if got := taskWords(e.stepsRuns()[0]); got != "step:2 change:0 step:3" {
		t.Fatalf("the run's tasks: %s", got)
	}
	e.clock.Add(time.Hour)
	later, err := e.st.ProposeChange(ctx, e.project.ID, "Show prices in rupees.")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.QueueChangeBuild(ctx, later.ID); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded change:0:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	md := e.gh.file(e.project1().RepoFullName, "CHANGES.md")
	sizes, rupees := strings.Index(md, "Show the cakes' sizes."), strings.Index(md, "Show prices in rupees.")
	if sizes < 0 || rupees < sizes {
		t.Fatalf("CHANGES.md = %q", md)
	}
}
