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

func TestChosenHomeIsCheckedBeforeAndAfterTheBuilder(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps[:1])
	e.build = e.buildWithDesign()
	e.acceptanceFirst = true
	e.onPlan(plans.Showcase, 500*plans.MilliPerCredit)
	ctx := context.Background()

	e.pf.checkerEnd = func(runID, _ string) {
		check, err := e.st.CheckOfRun(ctx, runID)
		if err != nil {
			t.Error(err)
			return
		}
		report := "Compared the home at 390 and 1280 pixels."
		if check.PreparesAcceptance() {
			if check.DesignRequired {
				t.Error("a preparation run must report a script, not a design verdict")
			}
			report = "#!/bin/sh\nset -eu\ntest -f design/home.html\n"
		} else if !check.DesignRequired {
			t.Error("the released home must have a design verdict")
		}
		if err := e.st.ReportCheck(ctx, check.ID, store.VerdictPass, report, nil); err != nil {
			t.Error(err)
		}
	}

	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded" {
		t.Fatalf("builds: %s (%s)", got, e.project1().Error)
	}
	in := e.pf.inputs()
	if len(in) != 3 ||
		!strings.Contains(in[0], `The owner selected "Counter"`) ||
		!strings.Contains(in[0], "executable assertions on the rendered home") ||
		!strings.Contains(in[1], "fix failures, and run it again") ||
		!strings.Contains(in[2], "390 and 1280 CSS pixels") ||
		!strings.Contains(in[2], "design_reviewed: true") {
		t.Fatalf("missing the selected mockup in the check-build-check sequence: %q", in)
	}
}

func TestAReplacementMockupCannotBeMerged(t *testing.T) {
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps[:1])
	e.build = e.buildWithDesign()
	script := success
	script.put = map[string][]byte{chosenHomePath: []byte("<h1>A different design</h1>")}
	e.pf.scripts = []runScript{script}

	e.runAll(e.engine("w1"))
	if got := e.build1(e.build.ID); got.Status != store.BuildFailed ||
		!strings.Contains(got.Error, "changed the owner's selected design") || e.gh.merges != 0 {
		t.Fatalf("the replacement mockup was not rejected before merge: %+v", got)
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
