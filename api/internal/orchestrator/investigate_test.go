package orchestrator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

const dukaanBug = "I registered as a delivery partner in the Partner app, but it never reached the owner for approval."

// reportsReproduced is a checker that reports every investigation
// reproduced, as rak_report_investigation would.
func (e *env) reportsReproduced() {
	ctx := context.Background()
	e.pf.checkerEnd = func(runID, _ string) {
		inv, err := e.st.InvestigationOfRun(ctx, runID)
		if err != nil {
			e.t.Errorf("the checker's run is no investigation's: %v", err)
			return
		}
		_ = e.st.ReportInvestigation(ctx, inv.ID, store.InvestigationReport{Reproduced: true,
			Cause:    "partner_accounts lets only its own row be listed: the owner's list is empty.",
			Evidence: []string{"POST /api/c/partner_accounts as delivery: 201", "GET /api/c/partner_accounts as owner: 200 {\"items\": []}"},
			FixTask:  "In backend/app.yaml give owner list on partner_accounts; check the owner lists the delivery partner's row.",
			Summary:  "Registered as delivery, listed as owner."})
	}
}

// An operator's investigation runs the checker with what is reported, the
// app's addresses and its server's state; its report is kept, and its cost
// is RAK's: counted in credits, charged to no one.
func TestAnOperatorsInvestigationIsReportedAndRAKs(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	inv, err := e.st.CreateInvestigation(ctx, store.Investigation{ProjectID: e.project.ID, Trigger: store.InvestigateOperator,
		RequestedBy: "boss", Complaint: dukaanBug})
	if err != nil {
		t.Fatal(err)
	}
	e.reportsReproduced()
	before, _ := e.st.CreditEntries(ctx, e.project.UserID, 100)
	eng := e.engine("w1")
	claimed, ok, err := e.st.ClaimInvestigation(ctx, "w1", time.Minute)
	if err != nil || !ok || claimed.ID != inv.ID {
		t.Fatalf("the claim: %v %v", ok, err)
	}
	if err := eng.Investigate(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	got, _ := e.st.Investigation(ctx, inv.ID)
	if got.Status != store.InvestigationReported || got.Reproduced == nil || !*got.Reproduced || got.CostMicros != 220_000 ||
		got.CreditsMilli <= 0 || got.FinishedAt == nil || got.RunID == "" {
		t.Fatalf("the investigation: %+v", got)
	}
	in := e.checkerInputs()
	if len(in) != 1 || !strings.Contains(in[0], "An investigation of a reported bug") || !strings.Contains(in[0], "> "+dukaanBug) ||
		!strings.Contains(in[0], "RAK's operator") || !strings.Contains(in[0], "https://web-bakery.prod-1234abcd.inframan.live (the app)") ||
		!strings.Contains(in[0], "rak_report_investigation") || !strings.HasSuffix(in[0], investigationMarker(inv.ID)) {
		t.Fatalf("the investigator was asked %q", in)
	}
	if after, _ := e.st.CreditEntries(ctx, e.project.UserID, 100); len(after) != len(before) {
		t.Fatalf("an operator's investigation was charged to the owner: %+v", after)
	}
	if !strings.Contains(e.gh.file("rak-apps/bakery", "inframan.yaml"), "      "+template.CheckerAgent("bakery")+":\n") {
		t.Fatal("the investigator was not written into the repository")
	}
	// Run again (a worker that stopped after it ended): nothing more.
	if _, ok, _ := e.st.ClaimInvestigation(ctx, "w2", time.Minute); ok {
		t.Fatal("an ended investigation was claimed again")
	}
}

// A change that fixes a customer's bug report waits for its investigation,
// and its builder is given what the investigator found; the run is
// charged to the customer, and the build's feed says how it went.
func TestAChangeOfABugReportIsInvestigatedFirst(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	ch, err := e.st.ProposeChangePlan(ctx, e.project.ID, store.ChangePlan{Description: "Partners who register reach the owner.",
		BugReport: dukaanBug})
	if err != nil {
		t.Fatal(err)
	}
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.reportsReproduced()
	// The change's investigation, queued as it is accepted and run by the
	// investigations' worker before the build's claim.
	queued, err := e.st.CreateInvestigation(ctx, store.Investigation{ProjectID: e.project.ID, ChangeID: ch.ID,
		Trigger: store.InvestigateReport, Complaint: dukaanBug})
	if err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := e.st.ClaimInvestigation(ctx, "w9", time.Minute)
	if err != nil || !ok || claimed.ID != queued.ID {
		t.Fatalf("the claim: %v %v", ok, err)
	}
	if err := e.engine("w9").Investigate(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1"))

	inv, err := e.st.InvestigationOfChange(ctx, ch.ID)
	if err != nil || inv.Status != store.InvestigationReported || inv.Trigger != store.InvestigateReport || inv.Complaint != dukaanBug {
		t.Fatalf("the change's investigation: %+v %v", inv, err)
	}
	builder := ""
	for _, in := range e.pf.inputs() {
		if strings.Contains(in, "Partners who register reach the owner.") {
			builder = in
		}
	}
	if !strings.Contains(builder, buildtask.InvestigationText(inv, nil)) || !strings.Contains(builder, "The cause: partner_accounts lets only") {
		t.Fatalf("the change's builder was given %q", builder)
	}
	msgs := e.messages(b.ID)
	told := false
	for _, m := range msgs {
		told = told || strings.Contains(m, "RAK's investigator reproduced the reported bug and found its cause: partner_accounts")
	}
	if !told {
		t.Fatalf("the investigation's end was not told: %q", msgs)
	}
	charged := false
	entries, _ := e.st.CreditEntries(ctx, e.project.UserID, 100)
	for _, x := range entries {
		charged = charged || (x.Note == "Investigating a reported bug" && x.RefID == inv.RunID)
	}
	if !charged {
		t.Fatalf("the customer's investigation was not charged: %+v", entries)
	}
}

// A change's investigation that does not end in time never holds its build:
// the builder goes on from the report as it was made.
func TestAnInvestigationThatTakesTooLongHoldsNothing(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	ch, _ := e.st.ProposeChangePlan(ctx, e.project.ID, store.ChangePlan{Description: "Fix the partners.", BugReport: dukaanBug})
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	b, _ := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	e.runAll(e.engine("w1")) // no investigations' worker: it never ends
	got, _ := e.st.Build(ctx, b.ID)
	if got.Status != store.BuildSucceeded ||
		!hasLine(e.messages(b.ID), "run: RAK's investigator reproduces the reported bug before the builder fixes it: "+dukaanBug) ||
		!hasLine(e.messages(b.ID), "run: RAK's investigator did not finish in time: the builder goes on from the report as it was made.") {
		t.Fatalf("the build: %+v %q", got, e.messages(b.ID))
	}
}
