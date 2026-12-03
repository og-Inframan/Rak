package orchestrator

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

func TestHaikuSpecStepsPrepareAndVerifyAcceptanceTests(t *testing.T) {
	for _, plan := range []plans.ID{plans.Showcase, plans.Pro} {
		t.Run(string(plan), func(t *testing.T) { testAcceptanceStepOrder(t, plan) })
	}
}

func testAcceptanceStepOrder(t *testing.T, plan plans.ID) {
	t.Helper()
	e := stepsEnv(t, bakerySteps[:2], true, true)
	e.acceptanceFirst = true
	planChecks = func(p plans.Plan) bool { return p.Checker }
	e.onPlan(plan, 500*plans.MilliPerCredit)

	ctx := context.Background()
	const script = "#!/bin/sh\nset -eu\ntest -f README.md\n"
	e.pf.checkerEnd = func(runID, _ string) {
		check, err := e.st.CheckOfRun(ctx, runID)
		if err != nil {
			t.Error(err)
			return
		}
		report := "Acceptance tests passed."
		if check.PreparesAcceptance() {
			report = script
		}
		if err := e.st.ReportCheck(ctx, check.ID, store.VerdictPass, report, nil); err != nil {
			t.Error(err)
		}
	}

	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded" {
		project, _ := e.reload()
		t.Fatalf("builds: %s (%s)", got, project.Error)
	}
	checker := "svc-bakery-checker"
	if got := strings.Join(e.services(), " "); got != strings.Join([]string{
		checker, firstBuilder, checker, checker, stepsBuilder, checker,
	}, " ") {
		t.Fatalf("run order: %s", got)
	}
	inputs := e.pf.inputs()
	for _, pair := range [][2]int{{1, 2}, {4, 5}} {
		if !strings.Contains(inputs[pair[0]], "fix failures, and run it again") ||
			!strings.Contains(inputs[pair[1]], "acceptance_passed: true") {
			t.Fatalf("acceptance suite missing from builder or verifier inputs")
		}
	}
}

func TestHaikuBuilderWaitsForAnAcceptanceReport(t *testing.T) {
	e := stepsEnv(t, bakerySteps[:2], true, true)
	e.acceptanceFirst = true
	e.onPlan(plans.Showcase, 500*plans.MilliPerCredit)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:failed" {
		t.Fatalf("builds: %s", got)
	}
	if got := e.services(); len(got) != 1 || got[0] != "svc-bakery-checker" {
		t.Fatalf("expected only the preparation checker, ran %v", got)
	}
}

func TestHaikuChangePlanPreparesEachStepSeparately(t *testing.T) {
	e, change := changeRunEnv(t)
	e.acceptanceFirst = true
	e.onPlan(plans.Showcase, 500*plans.MilliPerCredit)
	ctx := context.Background()
	e.pf.checkerEnd = func(runID, _ string) {
		check, err := e.st.CheckOfRun(ctx, runID)
		if err != nil {
			t.Error(err)
			return
		}
		report := "Acceptance tests passed."
		if check.PreparesAcceptance() {
			report = "#!/bin/sh\nset -eu\ntest -f README.md\n"
		}
		if err := e.st.ReportCheck(ctx, check.ID, store.VerdictPass, report, nil); err != nil {
			t.Error(err)
		}
	}
	e.runAll(e.engine("w1"))
	if got := e.changeKinds(); got != "change:1:succeeded change:2:succeeded change:3:succeeded" {
		t.Fatalf("change builds: %s", got)
	}
	for step := 1; step <= change.StepCount(); step++ {
		checks, err := e.st.ChecksOf(ctx, e.project.ID, store.AcceptanceSubject(store.CheckSubjectOfChange(change.ID, step)))
		if err != nil || len(checks) != 1 || checks[0].Status != store.CheckPassed {
			t.Fatalf("change step %d: checks %v, error %v", step, checks, err)
		}
	}
}
