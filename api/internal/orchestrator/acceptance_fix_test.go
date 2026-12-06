package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Waggle's step 1: the checker's acceptance tests grep "uncaught", which the
// clean console report says, so they fail on a correct app. The fix's
// builder finds nothing to change and says so (a fix of the checker's
// issues may); RAK checks again, the checker corrects its tests, RAK puts
// them on the main branch, and the build goes on to step 2.
func TestAWrongAcceptanceTestIsCorrectedAndTheBuildGoesOn(t *testing.T) {
	e := stepsEnv(t, bakerySteps[:2], true, true)
	e.acceptanceFirst = true
	planChecks = func(p plans.Plan) bool { return p.Checker }
	e.onPlan(plans.Showcase, 500*plans.MilliPerCredit)
	e.pf.scripts = []runScript{success,
		{status: inframan.RunSucceeded, cost: 1, polls: 1, none: "The test greps \"uncaught\", which the clean report says."}}

	ctx := context.Background()
	const wrong = "#!/bin/sh\nset -eu\ninframan-browser console / | grep -qi uncaught && exit 1\n"
	const fixed = "#!/bin/sh\nset -eu\ninframan-browser console /\n"
	step1 := store.CheckSubjectOfStep(e.spec.ID, 1)
	e.pf.checkerEnd = func(runID, _ string) {
		c, err := e.st.CheckOfRun(ctx, runID)
		if err != nil {
			t.Error(err)
			return
		}
		switch {
		case c.PreparesAcceptance():
			_ = e.st.ReportCheck(ctx, c.ID, store.VerdictPass, wrong, nil)
		case c.Subject == step1 && c.Round == 1:
			_ = e.st.ReportCheck(ctx, c.ID, store.VerdictIssues, "The test failed.",
				[]store.CheckIssue{{What: "FAIL: page errors on /"}})
		case c.Subject == step1:
			// As rak_report_check keeps an acceptance_fix.
			suites, _ := e.st.ChecksOf(ctx, e.project.ID, store.AcceptanceSubject(step1))
			kept, err := e.st.CreateCheck(ctx, store.Check{ProjectID: e.project.ID, BuildID: c.BuildID, Seq: c.Seq,
				Subject: store.AcceptanceSubject(step1), Round: len(suites) + 1})
			if err != nil {
				t.Error(err)
				return
			}
			_ = e.st.ReportCheck(ctx, kept.ID, store.VerdictPass, fixed, nil)
			_ = e.st.FinishCheck(ctx, kept.ID, store.CheckPassed, 0)
			_ = e.st.ReportCheck(ctx, c.ID, store.VerdictPass, "The test was wrong; corrected, it passes.", nil)
		default:
			_ = e.st.ReportCheck(ctx, c.ID, store.VerdictPass, "Fine.", nil)
		}
	}

	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:failed fix:1:succeeded step:2:succeeded" {
		p, _ := e.reload()
		t.Fatalf("builds: %s (%s)", got, p.Error)
	}
	path := fmt.Sprintf(".rak/acceptance/%s-step-1.sh", e.spec.ID)
	if got := e.gh.file("rak-apps/bakery", path); got != fixed {
		t.Fatalf("the main branch's tests: %q", got)
	}
	bs := e.builds()
	if !hasLine(e.messages(bs[1].ID), "found a mistake in the acceptance tests") {
		t.Fatalf("the fix's feed: %q", e.messages(bs[1].ID))
	}
	inputs := strings.Join(e.checkerInputs(), "\n")
	if !strings.Contains(inputs, "acceptance_fix") {
		t.Fatal("the checker was not told it may correct its tests")
	}
}
