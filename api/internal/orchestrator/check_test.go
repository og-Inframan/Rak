package orchestrator

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// checksOf is every check the store keeps of the project's step n.
func (e *env) checksOf(n int) []store.Check {
	e.t.Helper()
	out, err := e.st.ChecksOf(context.Background(), e.project.ID, store.CheckSubjectOfStep(e.spec.ID, n))
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// checkerInputs are the inputs of the checker's runs, in order.
func (e *env) checkerInputs() []string {
	e.pf.mu.Lock()
	defer e.pf.mu.Unlock()
	var out []string
	for _, r := range e.pf.runs {
		if r.checker {
			out = append(out, r.input)
		}
	}
	return out
}

// On a plan with a checker, the step just released is checked live: its
// issues go back to the builder as a fix, whose release is checked again;
// the check passes, and the step is live. The checker is written into the
// repository with the app's address as its egress, its runs charged as the
// builders' are.
func TestAStepIsCheckedAndItsIssuesGoBackToTheBuilder(t *testing.T) {
	e := newEnv(t)
	e.onPlan(plans.Showcase, 500*plans.MilliPerCredit)
	ctx := context.Background()
	checks := 0
	e.pf.checkerEnd = func(runID, _ string) {
		c, err := e.st.CheckOfRun(ctx, runID)
		if err != nil {
			t.Errorf("the checker's run is no check's: %v", err)
			return
		}
		checks++
		if checks == 1 {
			_ = e.st.ReportCheck(ctx, c.ID, store.VerdictIssues, "Tried the menu.", []store.CheckIssue{
				{What: "The menu shows no prices.", Where: "/menu", Reproduce: "Open /menu: no dish has a price."}})
			return
		}
		_ = e.st.ReportCheck(ctx, c.ID, store.VerdictPass, "The menu shows its prices.", nil)
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:failed fix:1:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if p, _ := e.reload(); p.Status != store.ProjectLive {
		t.Fatalf("the project is %+v", p)
	}
	all := e.checksOf(1)
	if len(all) != 2 || all[0].Status != store.CheckIssues || all[1].Status != store.CheckPassed || all[1].Round != 2 ||
		all[0].CostMicros != 220_000 {
		t.Fatalf("the checks: %+v", all)
	}
	// The checker's input: the step, the commit, the app's address.
	in := e.checkerInputs()
	if len(in) != 2 || !strings.Contains(in[0], "A check of a step just released") || !strings.Contains(in[0], "rak_report_check") ||
		!strings.Contains(in[0], "https://web-bakery.prod-1234abcd.inframan.live (the app)") || !strings.Contains(in[0], "git show --stat") {
		t.Fatalf("the checker was asked %q", in)
	}
	// The fix's builder is given the issues.
	inputs := e.pf.inputs()
	fix := ""
	for _, in := range inputs {
		if strings.Contains(in, buildtask.CheckIssuesLead) {
			fix = in
		}
	}
	if !strings.Contains(fix, "RAK's checker tried what you last built, live") || !strings.Contains(fix, "1. The menu shows no prices.") ||
		!strings.Contains(fix, "Where: /menu") || !strings.Contains(fix, "How to reproduce: Open /menu: no dish has a price.") {
		t.Fatalf("the fix's builder was given %q", fix)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[0].ID), "smoke: Checking step 1: RAK's checker tries it live.") ||
		!hasLine(e.messages(bs[0].ID), "smoke: RAK's checker found 1 issue in step 1, fixing (round 1 of 2). The first: The menu shows no prices. RAK asked the builder to fix them.") ||
		!hasLine(e.messages(bs[1].ID), "smoke: Checking step 1 again, after its fix: RAK's checker tries it live.") ||
		!hasLine(e.messages(bs[1].ID), "smoke: Step 1 checked: The menu shows its prices.") {
		t.Fatalf("the feed: %q\n%q", e.messages(bs[0].ID), e.messages(bs[1].ID))
	}
	file := e.gh.file("rak-apps/bakery", "inframan.yaml")
	if !strings.Contains(file, "      "+template.CheckerAgent("bakery")+":\n") || !strings.Contains(file, "            - web-bakery.prod-1234abcd.inframan.live\n") {
		t.Fatalf("the checker was not written with the app's address:\n%s", file)
	}
	// Each check's run charged, as a builder's is.
	entries, err := e.st.CreditEntries(ctx, e.project.UserID, 100)
	if err != nil {
		t.Fatal(err)
	}
	charged := 0
	for _, x := range entries {
		if x.Note == "Checking step 1" {
			charged++
		}
	}
	if charged != 2 {
		t.Fatalf("the checks were charged %d times: %+v", charged, entries)
	}
}

// A check that cannot be made (a plan without a checker never asks) holds
// nothing: a Free project's steps go live unchecked, and no checker is
// written.
func TestAPlanWithoutACheckerChecksNothing(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded" || len(e.checkerInputs()) != 0 || len(e.checksOf(1)) != 0 {
		t.Fatalf("the builds ran as %s, the checker %d times", got, len(e.checkerInputs()))
	}
	if strings.Contains(e.gh.file("rak-apps/bakery", "inframan.yaml"), template.CheckerAgent("bakery")) {
		t.Fatal("a plan without a checker was written one")
	}
}

// Issues found after RAK's two fixes are said, and the build moves on.
func TestACheckerFindsIssuesThreeTimesAndRAKMovesOn(t *testing.T) {
	e := newEnv(t)
	e.onPlan(plans.Showcase, 500*plans.MilliPerCredit)
	ctx := context.Background()
	e.pf.checkerEnd = func(runID, _ string) {
		c, _ := e.st.CheckOfRun(ctx, runID)
		_ = e.st.ReportCheck(ctx, c.ID, store.VerdictIssues, "Tried it.", []store.CheckIssue{{What: "The form sends nothing."}})
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:failed fix:1:failed fix:1:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if n := len(e.checksOf(1)); n != 3 {
		t.Fatalf("%d checks", n)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[2].ID), "smoke: RAK's checker still found 1 issue in step 1 after 2 fixes: RAK moves on. The first: The form sends nothing.") {
		t.Fatalf("the last build's feed: %q", e.messages(bs[2].ID))
	}
}

// In a steps build the checker's issues are the run's next task, a fix,
// which rak_next_task answers with them; its release is checked again.
func TestAStepsRunIsGivenTheCheckersIssuesAsItsNextTask(t *testing.T) {
	e := stepsEnv(t, mustSave, true, true)
	e.onPlan(plans.Showcase, 500*plans.MilliPerCredit)
	ctx := context.Background()
	var tasks []buildtask.Answer
	e.pf.onTask = func(_ int, a buildtask.Answer) { tasks = append(tasks, a) }
	n := 0
	e.pf.checkerEnd = func(runID, _ string) {
		c, _ := e.st.CheckOfRun(ctx, runID)
		n++
		if c.Subject == store.CheckSubjectOfStep(e.spec.ID, 2) && c.Round == 1 {
			_ = e.st.ReportCheck(ctx, c.ID, store.VerdictIssues, "Tried the orders page.",
				[]store.CheckIssue{{What: "The orders page lists no orders.", Where: "/admin/orders"}})
			return
		}
		_ = e.st.ReportCheck(ctx, c.ID, store.VerdictPass, "Fine.", nil)
	}
	e.runAll(e.engine("w1"))
	if p, _ := e.reload(); p.Status != store.ProjectLive {
		t.Fatalf("the project is %+v (builds %s)", p, e.kinds())
	}
	var fix *buildtask.Answer
	for i := range tasks {
		if tasks[i].Task == buildtask.KindFix && buildtask.IsCheckIssues(tasks[i].Error) {
			fix = &tasks[i]
		}
	}
	if fix == nil || !strings.Contains(fix.Error, "The orders page lists no orders.") || fix.ID == "" ||
		!strings.Contains(fix.WhatToDo, "RAK's checker tried") {
		t.Fatalf("the run's tasks: %+v (builds %s)", tasks, e.kinds())
	}
	if got := e.checksOf(2); len(got) != 2 || got[0].Status != store.CheckIssues || got[1].Status != store.CheckPassed {
		t.Fatalf("step 2's checks: %+v", got)
	}
}

// A Pro project's step is checked as a Showcase project's is: the checker
// runs on the step just released, and its pass makes the step live.
func TestAProProjectsStepIsChecked(t *testing.T) {
	e := newEnv(t)
	planChecks = func(p plans.Plan) bool { return p.Checker }
	e.onPlan(plans.Pro, 500*plans.MilliPerCredit)
	ctx := context.Background()
	e.pf.checkerEnd = func(runID, _ string) {
		c, err := e.st.CheckOfRun(ctx, runID)
		if err != nil {
			t.Errorf("the checker's run is no check's: %v", err)
			return
		}
		_ = e.st.ReportCheck(ctx, c.ID, store.VerdictPass, "It works.", nil)
	}
	e.runAll(e.engine("w1"))
	if n := len(e.checkerInputs()); n != 1 {
		t.Fatalf("the checker ran %d times, want 1", n)
	}
	if cs := e.checksOf(1); len(cs) != 1 || cs[0].Verdict != store.VerdictPass {
		t.Fatalf("the step's checks are %+v", cs)
	}
	if !strings.Contains(e.gh.file("rak-apps/bakery", "inframan.yaml"), template.CheckerAgent("bakery")) {
		t.Fatal("a Pro project was written no checker")
	}
}
