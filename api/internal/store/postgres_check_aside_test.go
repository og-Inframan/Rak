package store

import (
	"context"
	"testing"
	"time"
)

// checkOf keeps a check of subject, ended with status (and a script as its
// summary where it is an acceptance suite that passed).
func checkOf(t *testing.T, st *Postgres, projectID, buildID, subject string, round int, status CheckStatus) Check {
	t.Helper()
	ctx := context.Background()
	c := must(st.CreateCheck(ctx, Check{ProjectID: projectID, BuildID: buildID, Seq: 1, Subject: subject, Round: round}))
	verdict := VerdictIssues
	if status == CheckPassed {
		verdict = VerdictPass
	}
	var issues []CheckIssue
	if verdict == VerdictIssues {
		issues = []CheckIssue{{What: "the script's grep matches the clean report"}}
	}
	if err := st.ReportCheck(ctx, c.ID, verdict, "#!/bin/sh\nexit 1\n", issues); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCheck(ctx, c.ID, status, 0); err != nil {
		t.Fatal(err)
	}
	return c
}

// An amendment's steps are new words: what tested the words they replace, and
// its fix rounds, are set aside (kept, renamed), and the steps kept keep
// theirs. Dukaan's step 1 was tested for Razorpay, the step it was before
// the plan was amended.
func TestAnAmendmentSetsAsideTheReplacedStepsChecks(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "amendchecks@example.com"), "amendchecks")
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Title: "Seller portal", Description: "d", Steps: portalSteps}))
	c, b, _ := st.QueueChangeBuild(ctx, c.ID)
	step1, step2 := CheckSubjectOfChange(c.ID, 1), CheckSubjectOfChange(c.ID, 2)
	checkOf(t, st, pr.ID, b.ID, AcceptanceSubject(step1), 1, CheckPassed)
	checkOf(t, st, pr.ID, b.ID, AcceptanceSubject(step2), 1, CheckPassed)
	checkOf(t, st, pr.ID, b.ID, step2, 1, CheckIssues)
	running := must(st.CreateCheck(ctx, Check{ProjectID: pr.ID, BuildID: b.ID, Seq: 1, Subject: step2, Round: 2}))

	// Step 1 builds; the amendment replaces steps 2 on.
	a := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Description: "Payouts.", Amends: c.ID, Steps: []ChangeStep{
		{Title: "Payouts", Description: "What each seller is owed."}}}))
	if _, _, err := st.QueueChangeBuild(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if got := must(st.ChecksOf(ctx, pr.ID, AcceptanceSubject(step1))); len(got) != 1 {
		t.Fatalf("step 1, kept, keeps its tests: %+v", got)
	}
	if got := must(st.ChecksOf(ctx, pr.ID, AcceptanceSubject(step2))); len(got) != 0 {
		t.Fatalf("step 2, replaced, keeps its old tests: %+v", got)
	}
	got := must(st.ChecksOf(ctx, pr.ID, step2))
	if len(got) != 1 || got[0].ID != running.ID {
		t.Fatalf("step 2's checks: a running one stays, the rest go: %+v", got)
	}
	var n int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM checks WHERE project_id = $1 AND subject LIKE 'replaced:%'`, pr.ID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("set aside, kept: %d, %v", n, err)
	}
}

// A step tried again gets its fix rounds afresh, as they are what stopped
// it, and keeps its acceptance tests (which the checker corrects where they
// are wrong).
func TestAStepTriedAgainGetsItsFixRoundsAfresh(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "resumechecks@example.com"), "resumechecks")
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Title: "Seller portal", Description: "d", Steps: portalSteps}))
	c, _, _ = st.QueueChangeBuild(ctx, c.ID)
	claimed, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildSucceeded, "", Build{Kind: BuildChange, ChangeID: c.ID, ChangeStep: 2})
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	step2 := CheckSubjectOfChange(c.ID, 2)
	checkOf(t, st, pr.ID, claimed.ID, AcceptanceSubject(step2), 1, CheckPassed)
	checkOf(t, st, pr.ID, claimed.ID, step2, 1, CheckIssues)
	checkOf(t, st, pr.ID, claimed.ID, step2, 2, CheckIssues)
	checkOf(t, st, pr.ID, claimed.ID, step2, 3, CheckPassed)
	ended(t, st, claimed, BuildFailed, "The checker still found issues.", Build{})
	if err := st.MarkChangeFailed(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	_, resumed, err := st.ResumeChange(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := must(st.ChecksOf(ctx, pr.ID, AcceptanceSubject(step2))); len(got) != 1 {
		t.Fatalf("its tests stay: %+v", got)
	}
	got := must(st.ChecksOf(ctx, pr.ID, step2))
	if len(got) != 1 || got[0].Status != CheckPassed {
		t.Fatalf("its rounds go, a pass stays: %+v", got)
	}
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	if claimed.ID != resumed.ID {
		t.Fatalf("claimed %s, not the step tried again", claimed.ID)
	}
	ended(t, st, claimed, BuildSucceeded, "", Build{})

	// A first build that stopped at step 1 after releasing it is tried
	// again as a fix of step 1, carrying what stopped it, its rounds afresh.
	other := newProject(t, st, newUser(t, st, "waggle@example.com"), "waggle")
	sp := must(st.ProposeSpec(ctx, other.ID, SpecWebApp, "Waggle", "s", "m", resumeSpec.Steps))
	if _, _, err := st.QueueSpecBuild(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	var b Build
	claimed.Revision = 2
	issues := "RAK's checker tried what was just released, live, and found these issues in step 1 of 3, Classes:\n\n1. FAIL: page errors on /"
	claimed.TaskError = issues
	subject := CheckSubjectOfStep(sp.ID, 1)
	checkOf(t, st, other.ID, claimed.ID, subject, 1, CheckIssues)
	ended(t, st, claimed, BuildFailed, "The checker found issues.", Build{})
	b, err = st.ResumeFirstBuild(ctx, other.ID)
	if err != nil || b.Kind != BuildFix || b.Step != 1 || b.SpecID != sp.ID || b.TaskError != issues {
		t.Fatalf("tried again: %v, %+v", err, b)
	}
	if got := must(st.ChecksOf(ctx, other.ID, subject)); len(got) != 0 {
		t.Fatalf("its rounds stay: %+v", got)
	}
}
