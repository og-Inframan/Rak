package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A change's steps run (Build.ChangeRun, docs/plans/builder-loop.md) as
// Postgres keeps it: a steps build of a change's plan, made as its step
// before ends, moving through the plan's steps, each live as it goes.
func TestAChangesStepsRun(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "run@example.com"), "run")
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Title: "Seller portal", Description: "d", Steps: portalSteps}))
	c, first, err := st.QueueChangeBuild(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	// What a change's steps run cannot be is refused.
	for name, b := range map[string]Build{
		"a step of the spec": {ProjectID: pr.ID, Kind: BuildSteps, ChangeID: c.ID, ChangeStep: 2, Step: 2},
		"a first step":       {ProjectID: pr.ID, Kind: BuildSteps, ChangeID: c.ID, ChangeStep: 2, FirstStep: 2},
		"a step of no plan":  {ProjectID: pr.ID, Kind: BuildSteps, Step: 2, ChangeStep: 2},
		"step 7":             {ProjectID: pr.ID, Kind: BuildSteps, ChangeID: c.ID, ChangeStep: 7},
	} {
		if err := checkBuild(&b); err == nil {
			t.Errorf("%s was not refused", name)
		}
	}
	// Step 1 goes live; the rest are queued as one run, its first task the
	// plan's step 2. A change's steps run is the plan's own next step: no
	// change waiting takes its place.
	other := must(st.AcceptChange(ctx, must(st.ProposeChange(ctx, pr.ID, "A bigger logo.")).ID))
	claimed, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	if claimed.ID != first.ID {
		t.Fatalf("claimed %+v", claimed)
	}
	run := ended(t, st, claimed, BuildSucceeded, "", Build{Kind: BuildSteps, ChangeID: c.ID, ChangeStep: 2})
	if !run.ChangeRun() || run.ChangeID != c.ID || run.ChangeStep != 2 || run.Task != TaskChange || run.TaskChangeID != c.ID ||
		run.TaskSeq != 1 || run.Step != 0 || run.FirstStep != 0 || run.SpecID != "" || run.ChangeRunFirst() != 2 || run.ChangeRunLive() != 1 {
		t.Fatalf("the run %+v", run)
	}
	if StepOfChange(run) != 2 {
		t.Fatalf("its step %d", StepOfChange(run))
	}
	c = must(st.Change(ctx, c.ID))
	if c.StepNow != 2 || c.Progress[0].State != StepLive || c.Progress[1].State != StepBuilding || c.Progress[2].State != StepPending {
		t.Fatalf("the plan %+v", c.Progress)
	}
	if _, err := st.NextAcceptedChange(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a change waiting starts while the plan's run is queued: %v", err)
	}
	// Step 2 goes live, and the run moves on to step 3: the step it is at is
	// written, and the steps it put live are live.
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	if claimed.ID != run.ID {
		t.Fatalf("claimed %+v", claimed)
	}
	lctx := WithLeaseHolder(ctx, "w1")
	claimed.Stage, claimed.RunID, claimed.TasksLive, claimed.ChangeStep, claimed.TaskSeq, claimed.LastPR = StageRun, "run-1", 1, 3, 2, 5
	if err := st.UpdateBuild(lctx, claimed); err != nil {
		t.Fatal(err)
	}
	got := must(st.Build(ctx, run.ID))
	if got.ChangeStep != 3 || got.ChangeRunFirst() != 2 || got.ChangeRunLive() != 2 {
		t.Fatalf("the run moved on: %+v", got)
	}
	c = must(st.Change(ctx, c.ID))
	if c.StepNow != 3 || c.Progress[1].State != StepLive || c.Progress[2].State != StepBuilding || c.NextStep() != 3 {
		t.Fatalf("step 2 live %+v", c.Progress)
	}
	// A change build's step is never written over.
	firstNow := must(st.Build(ctx, first.ID))
	firstNow.ChangeStep = 3
	if err := st.UpdateBuild(ctx, firstNow); err != nil {
		t.Fatal(err)
	}
	if b := must(st.Build(ctx, first.ID)); b.ChangeStep != 1 {
		t.Fatalf("a change build's step became %d", b.ChangeStep)
	}
	// Short of credits for step 3, the run ends with it left: step 2 stays
	// live, step 3 is the next build's.
	claimed.ChangeStep, claimed.Task, claimed.TaskChangeID, claimed.TaskSeq = 2, "", "", 2
	next := ended(t, st, claimed, BuildSucceeded, "", Build{Kind: BuildSteps, ChangeID: c.ID, ChangeStep: 3})
	if next.ChangeStep != 3 || next.ChangeRunFirst() != 3 {
		t.Fatalf("the next run %+v", next)
	}
	c = must(st.Change(ctx, c.ID))
	if c.Progress[0].State != StepLive || c.Progress[1].State != StepLive || c.Progress[2].State != StepBuilding {
		t.Fatalf("after the run %+v", c.Progress)
	}
	// It fails at step 3: steps 1 and 2 stay live, step 3 failed.
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildFailed, "The app's release 9 failed.", Build{})
	if err := st.MarkChangeFailed(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	c = must(st.Change(ctx, c.ID))
	if c.Status != ChangeFailed || c.Progress[1].State != StepLive || c.Progress[2].State != StepFailed || c.NextStep() != 3 || !Resumable(c) {
		t.Fatalf("failed %+v", c.Progress)
	}
	// The plan failed, the change waiting is free to start.
	if got, err := st.NextAcceptedChange(ctx, pr.ID); err != nil || got.ID != other.ID {
		t.Fatalf("the change waiting: %+v, %v", got, err)
	}
}

// An amendment accepted while a change's steps run builds a step keeps the
// step it is at, and the run's next steps are the amendment's, building as
// it moves on to them.
func TestAnAmendmentKeepsTheStepAChangesRunIsAt(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "amendrun@example.com"), "amendrun")
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Title: "Seller portal", Description: "d", Steps: portalSteps}))
	c, _, err := st.QueueChangeBuild(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	claimed, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	run := ended(t, st, claimed, BuildSucceeded, "", Build{Kind: BuildSteps, ChangeID: c.ID, ChangeStep: 2})
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	if claimed.ID != run.ID {
		t.Fatalf("claimed %+v", claimed)
	}
	a := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Description: "Payouts.", Amends: c.ID,
		Steps: []ChangeStep{{Title: "Payouts", Description: "What each seller is owed."}, {Title: "Reviews", Description: "Reviews."}}}))
	plan, active, err := st.QueueChangeBuild(ctx, a.ID)
	if err != nil || active.ID != run.ID || len(plan.Steps) != 4 || plan.Steps[2].Title != "Payouts" || plan.Progress[1].State != StepBuilding {
		t.Fatalf("amended: %v, %+v, %+v", err, active, plan)
	}
	claimed.TasksLive, claimed.ChangeStep, claimed.TaskSeq = 1, 3, 2
	if err := st.UpdateBuild(WithLeaseHolder(ctx, "w1"), claimed); err != nil {
		t.Fatal(err)
	}
	c = must(st.Change(ctx, c.ID))
	if c.StepNow != 3 || c.Progress[1].State != StepLive || c.Progress[2].State != StepBuilding || c.Progress[3].State != StepPending {
		t.Fatalf("the amended plan %+v", c.Progress)
	}
}
