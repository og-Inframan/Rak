package orchestrator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// An investigation is part of the project's history: a change's bug report
// is investigated from the earlier finding the planner named, or else from
// the newest unused one of the last three days, and reuses the one named
// where it reproduced the bug on the app's code as it is still. The builder
// is given the earlier finding either way.

const (
	operatorCause = "partner_accounts lets only its own row be listed: the owner's list is empty."
	changeCause   = "The owner role is missing from partner_accounts' list access."
)

// reportsByWho is a checker that reports every investigation reproduced,
// an operator's with operatorCause and a change's with changeCause.
func (e *env) reportsByWho() {
	ctx := context.Background()
	e.pf.checkerEnd = func(runID, _ string) {
		inv, err := e.st.InvestigationOfRun(ctx, runID)
		if err != nil {
			e.t.Errorf("the checker's run is no investigation's: %v", err)
			return
		}
		cause := operatorCause
		if inv.ChangeID != "" {
			cause = changeCause
		}
		_ = e.st.ReportInvestigation(ctx, inv.ID, store.InvestigationReport{Reproduced: true, Cause: cause,
			Evidence: []string{"GET /api/c/partner_accounts as owner: 200 {\"items\": []}"},
			FixTask:  "In backend/app.yaml give owner list on partner_accounts.", Summary: "Registered as delivery, listed as owner."})
	}
}

// operatorInvestigation is an operator's investigation of what, run to its
// end: reported, on the commit the app is at.
func (e *env) operatorInvestigation(what string) store.Investigation {
	e.t.Helper()
	ctx := context.Background()
	inv, err := e.st.CreateInvestigation(ctx, store.Investigation{ProjectID: e.project.ID, Trigger: store.InvestigateOperator,
		RequestedBy: "boss", Complaint: what})
	if err != nil {
		e.t.Fatal(err)
	}
	claimed, ok, err := e.st.ClaimInvestigation(ctx, "w9", time.Minute)
	if err != nil || !ok || claimed.ID != inv.ID {
		e.t.Fatalf("the claim: %v %v", ok, err)
	}
	if err := e.engine("w9").Investigate(ctx, claimed); err != nil {
		e.t.Fatal(err)
	}
	got, _ := e.st.Investigation(ctx, inv.ID)
	if got.Status != store.InvestigationReported || got.CommitSHA == "" || got.CommitSHA != e.mainHead() {
		e.t.Fatalf("the operator's investigation: %+v, main at %s", got, e.mainHead())
	}
	return got
}

func (e *env) mainHead() string {
	sha, _ := e.gh.BranchHead(context.Background(), bakeryRepo, "main")
	return sha
}

// investigatingEngine is engine worker, whose waits run the investigations
// queued, as the investigations' worker beside it does.
func (e *env) investigatingEngine(worker string) *Engine {
	cfg := e.config(worker)
	investigator := e.engine(worker + "-investigations")
	cfg.Sleep = func(ctx context.Context, d time.Duration) error {
		if inv, ok, err := e.st.ClaimInvestigation(ctx, worker+"-investigations", time.Minute); err == nil && ok {
			if err := investigator.Investigate(ctx, inv); err != nil {
				e.t.Errorf("the investigation stopped short: %v", err)
			}
		}
		return e.clock.Sleep(ctx, d)
	}
	return New(cfg, e.st, e.pf, e.gh)
}

// buildChange is a change of plan accepted and its build run, by an engine
// whose waits run the investigations queued: its build, and the builder's
// input.
func (e *env) buildChange(plan store.ChangePlan) (store.ChangeRequest, store.Build, string) {
	e.t.Helper()
	ctx := context.Background()
	ch, err := e.st.ProposeChangePlan(ctx, e.project.ID, plan)
	if err != nil {
		e.t.Fatal(err)
	}
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	e.runAll(e.investigatingEngine("w1"))
	builder := ""
	for _, in := range e.pf.inputs() {
		if strings.Contains(in, plan.Description) {
			builder = in
		}
	}
	return ch, b, builder
}

func usesOf(t *testing.T, e *env) map[string][]store.InvestigationUse {
	t.Helper()
	list, err := e.st.InvestigationsOf(context.Background(), e.project.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	return store.InvestigationUses(list)
}

// The investigation the planner named, which reproduced the bug on the
// app's code as it is still (RAK's records aside), is reused: no
// investigator runs, the builder is given its finding, the feed says so, and
// the earlier investigation reads as used by the change.
func TestANamedInvestigationOnTheSameCommitIsReused(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	e.reportsByWho()
	x := e.operatorInvestigation(dukaanBug)
	runs := len(e.checkerInputs())
	ch, b, builder := e.buildChange(store.ChangePlan{Description: "Partners who register reach the owner.",
		BugReport: dukaanBug + "\n\nRAK found: " + operatorCause, InvestigationID: x.ID})

	inv, err := e.st.InvestigationOfChange(ctx, ch.ID)
	if err != nil || inv.Status != store.InvestigationReused || inv.LeadID != x.ID || inv.Reproduced == nil || !*inv.Reproduced ||
		inv.Cause != operatorCause || inv.FixTask != x.FixTask || inv.RunID != "" || inv.CostMicros != 0 {
		t.Fatalf("the change's investigation: %+v %v", inv, err)
	}
	// Between the two, the change's build committed its CHANGES.md alone:
	// RAK's record, no change of the app's code.
	if since, err := e.gh.ChangedFiles(ctx, bakeryRepo, x.CommitSHA, inv.CommitSHA); err != nil || strings.Join(since, ",") != "CHANGES.md" {
		t.Fatalf("since the operator's investigation: %v %v", since, err)
	}
	if n := len(e.checkerInputs()); n != runs {
		t.Fatalf("the investigator ran %d times more", n-runs)
	}
	for _, want := range []string{"reproduced the reported bug in an earlier investigation, on 2026-11-25, and the app's code has not " +
		"changed since, so it was not investigated again", "The cause: " + operatorCause, "The fix: In backend/app.yaml give owner list"} {
		if !strings.Contains(builder, want) {
			t.Errorf("the builder was not given %q:\n%s", want, builder)
		}
	}
	if !hasLine(e.messages(b.ID), "RAK's investigator reproduced this bug on 2026-11-25, and the app has not changed since: the builder "+
		"is given what it found, with no new investigation: partner_accounts lets only its own row be listed") {
		t.Fatalf("the feed: %q", e.messages(b.ID))
	}
	if got := usesOf(t, e)[x.ID]; len(got) != 1 || got[0] != (store.InvestigationUse{ChangeID: ch.ID, How: store.UsedReused}) {
		t.Fatalf("the operator's investigation was used by %+v", got)
	}
	entries, _ := e.st.CreditEntries(ctx, e.project.UserID, 100)
	for _, x := range entries {
		if x.Note == "Investigating a reported bug" {
			t.Fatalf("a reused finding was charged: %+v", x)
		}
	}
}

// Where the app changed since the investigation the planner named, the
// change's bug report is investigated again with that one as its lead, and
// the builder is given both.
func TestANamedInvestigationOfAnOlderCommitIsALead(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	e.reportsByWho()
	x := e.operatorInvestigation(dukaanBug)
	if _, err := e.gh.PutFiles(ctx, bakeryRepo, "main", map[string][]byte{"frontend/src/Partners.jsx": []byte("// a new page\n")},
		"Add the partners page"); err != nil {
		t.Fatal(err)
	}
	runs := len(e.checkerInputs())
	ch, b, builder := e.buildChange(store.ChangePlan{Description: "Partners who register reach the owner.", BugReport: dukaanBug,
		InvestigationID: x.ID})

	inv, err := e.st.InvestigationOfChange(ctx, ch.ID)
	if err != nil || inv.Status != store.InvestigationReported || inv.LeadID != x.ID || inv.Cause != changeCause || inv.RunID == "" {
		t.Fatalf("the change's investigation: %+v %v", inv, err)
	}
	in := e.checkerInputs()
	if len(in) != runs+1 || !strings.Contains(in[runs], "## An earlier investigation: a lead") ||
		!strings.Contains(in[runs], "Its cause: "+operatorCause) || !strings.Contains(in[runs], "RAK's operator asked") ||
		!strings.Contains(in[runs], "report what you find now") {
		t.Fatalf("the investigator was asked %q", in[runs:])
	}
	for _, want := range []string{"The cause: " + changeCause, "An earlier investigation of what may be the same problem (2026-11-25, " +
		"RAK's operator asked", "Its cause: " + operatorCause, "what was found now is of the app as it is"} {
		if !strings.Contains(builder, want) {
			t.Errorf("the builder was not given %q:\n%s", want, builder)
		}
	}
	if strings.Index(builder, changeCause) > strings.Index(builder, operatorCause) {
		t.Error("the builder is given the earlier finding before the one found now")
	}
	if !hasLine(e.messages(b.ID), "from an earlier investigation's finding: "+dukaanBug) {
		t.Fatalf("the feed: %q", e.messages(b.ID))
	}
	if got := usesOf(t, e)[x.ID]; len(got) != 1 || got[0] != (store.InvestigationUse{ChangeID: ch.ID, How: store.UsedLead}) {
		t.Fatalf("the operator's investigation was used by %+v", got)
	}
	if got := usesOf(t, e)[inv.ID]; len(got) != 1 || got[0] != (store.InvestigationUse{ChangeID: ch.ID, How: store.UsedOwn}) {
		t.Fatalf("the change's investigation was used by %+v", got)
	}
}

// With none named, the newest investigation of the last three days that no
// change has used is a lead, never reused, however the app stands; an older
// one, or one a change used, is none.
func TestTheNewestUnusedInvestigationIsALeadAlone(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	e.reportsByWho()
	x := e.operatorInvestigation(dukaanBug)
	ch, _, builder := e.buildChange(store.ChangePlan{Description: "Partners who register reach the owner.", BugReport: dukaanBug})
	inv, err := e.st.InvestigationOfChange(ctx, ch.ID)
	if err != nil || inv.Status != store.InvestigationReported || inv.LeadID != x.ID || inv.RunID == "" {
		t.Fatalf("the change's investigation, unnamed: %+v %v", inv, err)
	}
	if !strings.Contains(builder, "Its cause: "+operatorCause) {
		t.Fatalf("the builder was not given the lead:\n%s", builder)
	}

	// x is used now: the next report starts from nothing.
	ch2, _, _ := e.buildChange(store.ChangePlan{Description: "Riders who register reach the owner.", BugReport: "Riders vanish."})
	if inv, _ := e.st.InvestigationOfChange(ctx, ch2.ID); inv.LeadID != "" {
		t.Fatalf("an investigation a change used was a lead again: %+v", inv)
	}
	// Nor is one older than three days.
	y := e.operatorInvestigation("Orders vanish.")
	e.clock.Add(leadWindow + time.Hour)
	ch3, _, _ := e.buildChange(store.ChangePlan{Description: "Orders stay.", BugReport: "Orders vanish."})
	if inv, _ := e.st.InvestigationOfChange(ctx, ch3.ID); inv.LeadID != "" {
		t.Fatalf("an investigation of %s was a lead at %s: %+v", y.CreatedAt, e.clock.Now(), inv)
	}
}

// A change's investigation that does not end in time leaves the builder its
// lead alone, said to be no answer.
func TestALeadReachesTheBuilderWhenTheInvestigationDoesNot(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	e.reportsByWho()
	x := e.operatorInvestigation(dukaanBug)
	ch, _ := e.st.ProposeChangePlan(ctx, e.project.ID, store.ChangePlan{Description: "Fix the partners.", BugReport: dukaanBug})
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	if _, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID}); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w1")) // no investigations' worker: it never ends
	builder := ""
	for _, in := range e.pf.inputs() {
		if strings.Contains(in, "Fix the partners.") {
			builder = in
		}
	}
	for _, want := range []string{"RAK's investigator did not report on this bug in time", "your lead, not the answer",
		"Its cause: " + operatorCause} {
		if !strings.Contains(builder, want) {
			t.Errorf("the builder was not given %q:\n%s", want, builder)
		}
	}
	if inv, _ := e.st.InvestigationOfChange(ctx, ch.ID); inv.LeadID != x.ID || inv.Status.Ended() {
		t.Fatalf("the change's investigation: %+v", inv)
	}
}
