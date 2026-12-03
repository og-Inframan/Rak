package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A step's checks: each round its own, its run's report kept while it runs
// and refused once it has ended.
func TestChecksOfAStepAreKeptRoundByRound(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "rosa@example.com"), "Bakery")
	b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildStep, Step: 2, Stage: StageSmoke}))
	subject := CheckSubjectOfStep("spec-1", 2)
	c := must(st.CreateCheck(ctx, Check{ProjectID: pr.ID, BuildID: b.ID, Seq: 1, Subject: subject, Round: 1, DesignRequired: true}))
	if c.Status != CheckRunning || len(c.Issues) != 0 || !c.DesignRequired {
		t.Fatalf("a new check is %+v", c)
	}
	if _, err := st.CreateCheck(ctx, Check{ProjectID: pr.ID, BuildID: b.ID, Seq: 1, Subject: subject, Round: 1}); !errors.Is(err, ErrConflict) {
		t.Fatalf("the same round twice: %v", err)
	}
	if err := st.SetCheckRun(ctx, c.ID, "run-9"); err != nil {
		t.Fatal(err)
	}
	issues := []CheckIssue{{What: "The menu shows no prices.", Where: "/menu", Reproduce: "Open /menu: each dish has no price."}}
	if err := st.ReportCheck(ctx, c.ID, VerdictIssues, "Tried the menu.", issues); err != nil {
		t.Fatal(err)
	}
	got := must(st.CheckOfRun(ctx, "run-9"))
	if got.ID != c.ID || !got.DesignRequired || got.Verdict != VerdictIssues || len(got.Issues) != 1 || got.Issues[0].Where != "/menu" || got.ReportedAt == nil {
		t.Fatalf("the check of the run is %+v", got)
	}
	if err := st.FinishCheck(ctx, c.ID, CheckIssues, 210_000); err != nil {
		t.Fatal(err)
	}
	if err := st.ReportCheck(ctx, c.ID, VerdictPass, "Again.", nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("a report of an ended check: %v", err)
	}
	must(st.CreateCheck(ctx, Check{ProjectID: pr.ID, BuildID: b.ID, Seq: 2, Subject: subject, Round: 2}))
	all := must(st.ChecksOf(ctx, pr.ID, subject))
	if len(all) != 2 || all[0].Round != 1 || all[0].Status != CheckIssues || all[0].CostMicros != 210_000 || all[1].Round != 2 || all[1].DesignRequired {
		t.Fatalf("the step's checks: %+v", all)
	}
	if _, err := st.CheckOfRun(ctx, "run-none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a run of no check: %v", err)
	}
}

// Investigations: one a change, claimed by one worker at a time and taken
// over once its lease lapses, the investigator's report kept while it runs.
func TestInvestigationsAreClaimedAndReported(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "rosa@example.com"), "Apni Dukaan")
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Description: "Partners reach the owner.",
		BugReport: "I registered as a delivery partner, and it never reached the owner."}))
	if got := must(st.Change(ctx, c.ID)); got.BugReport != "I registered as a delivery partner, and it never reached the owner." {
		t.Fatalf("the change's bug report is %q", got.BugReport)
	}
	if _, err := st.CreateInvestigation(ctx, Investigation{ProjectID: pr.ID, Trigger: InvestigateReport, Complaint: "x"}); err == nil {
		t.Fatal("a customer's report with no change was kept")
	}
	inv := must(st.CreateInvestigation(ctx, Investigation{ProjectID: pr.ID, ChangeID: c.ID, Trigger: InvestigateReport,
		Complaint: c.BugReport}))
	if _, err := st.CreateInvestigation(ctx, Investigation{ProjectID: pr.ID, ChangeID: c.ID, Trigger: InvestigateReport,
		Complaint: "again"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("a change's second investigation: %v", err)
	}
	op := must(st.CreateInvestigation(ctx, Investigation{ProjectID: pr.ID, Trigger: InvestigateOperator, RequestedBy: "boss",
		Complaint: "The owner's partners page is empty."}))

	got, ok, err := st.ClaimInvestigation(ctx, "w1", time.Minute)
	if err != nil || !ok || got.ID != inv.ID || got.Status != InvestigationRunning || got.ClaimedBy != "w1" || got.StartedAt == nil {
		t.Fatalf("the first claim: %+v %v %v", got, ok, err)
	}
	if next, ok, _ := st.ClaimInvestigation(ctx, "w2", time.Minute); !ok || next.ID != op.ID {
		t.Fatalf("the second claim: %+v %v", next, ok)
	}
	if _, ok, _ := st.ClaimInvestigation(ctx, "w3", time.Minute); ok {
		t.Fatal("a third claim found one while both are held")
	}
	got.RunID = "run-7"
	if err := st.SaveInvestigation(ctx, got, time.Minute); err != nil {
		t.Fatal(err)
	}
	stolen := got
	stolen.ClaimedBy = "w9"
	if err := st.SaveInvestigation(ctx, stolen, time.Minute); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("a save by another worker: %v", err)
	}
	r := InvestigationReport{Reproduced: true, Cause: "partner_accounts has no access for the owner's list.",
		Evidence: []string{"GET /api/c/partner_accounts as owner: 200 {items: []}"}, FixTask: "Give owner list in backend/app.yaml.",
		Summary: "Registered as delivery, listed as owner."}
	if err := st.ReportInvestigation(ctx, inv.ID, InvestigationReport{Reproduced: true, Summary: "x"}); err == nil {
		t.Fatal("a reproduced bug with no cause was kept")
	}
	if err := st.ReportInvestigation(ctx, inv.ID, r); err != nil {
		t.Fatal(err)
	}
	of := must(st.InvestigationOfRun(ctx, "run-7"))
	if of.Reproduced == nil || !*of.Reproduced || of.Cause != r.Cause || len(of.Evidence) != 1 || of.ReportedAt == nil {
		t.Fatalf("the report: %+v", of)
	}
	done := time.Now()
	got.Status, got.CostMicros, got.CreditsMilli, got.FinishedAt = InvestigationReported, 300_000, 2640, &done
	if err := st.SaveInvestigation(ctx, got, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := st.ReportInvestigation(ctx, inv.ID, r); !errors.Is(err, ErrConflict) {
		t.Fatalf("a report of an ended investigation: %v", err)
	}
	if one := must(st.InvestigationOfChange(ctx, c.ID)); one.Status != InvestigationReported || one.CreditsMilli != 2640 {
		t.Fatalf("the change's investigation: %+v", one)
	}
	list := must(st.InvestigationsOf(ctx, pr.ID, 10))
	if len(list) != 2 || list[0].ID != op.ID {
		t.Fatalf("the project's investigations, newest first: %+v", list)
	}
}
