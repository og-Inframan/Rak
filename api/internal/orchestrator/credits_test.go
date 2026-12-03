package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// Plans and credits in a build (docs/plans/plans-and-credits.md): each run
// charged as it ends, a run started only on the credits its plan's builders
// need, and a new repository in its plan's shape.

// onPlan puts the env's customer on plan from now, with left milli-credits:
// the credits given before are another period's.
func (e *env) onPlan(plan plans.ID, left int64) {
	e.t.Helper()
	ctx := context.Background()
	var until *time.Time
	if plan != plans.Free {
		u := e.clock.Now().AddDate(1, 0, 0)
		until = &u
	}
	_, period, err := e.st.SetPlan(ctx, e.project.UserID, plan, until, e.clock.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	if _, _, err := e.st.Charge(ctx, store.CreditEntry{UserID: e.project.UserID, Milli: period.BalanceMilli() - left,
		Ref: store.RefAdmin, RefID: "on-plan-" + string(plan), Note: "Set by a test"}, e.clock.Now()); err != nil {
		e.t.Fatal(err)
	}
}

// giveCredits gives the env's customer n more credits now, as a top-up does.
func (e *env) giveCredits(n int64) {
	e.t.Helper()
	if _, _, err := e.st.Charge(context.Background(), store.CreditEntry{UserID: e.project.UserID, Milli: -n * plans.MilliPerCredit,
		Ref: store.RefAdmin, RefID: fmt.Sprintf("top-up-%d", e.clock.Now().UnixNano()), Note: "Given by a test"}, e.clock.Now()); err != nil {
		e.t.Fatal(err)
	}
}

// runCharges is the customer's runs' charges, oldest first.
func (e *env) runCharges() []store.CreditEntry {
	e.t.Helper()
	all, err := e.st.CreditEntries(context.Background(), e.project.UserID, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []store.CreditEntry
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Ref == store.RefBuildRun {
			out = append(out, all[i])
		}
	}
	return out
}

func chargeWords(es []store.CreditEntry) string {
	var out []string
	for _, e := range es {
		out = append(out, e.RefID+" "+e.Note)
	}
	return strings.Join(out, ", ")
}

func TestEachRunIsChargedAsItEnds(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.pf.stepsRun.cost = 1_500_000
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	got := e.runCharges()
	if chargeWords(got) != "run-1 Building step 1, run-2 Building steps 2 to 3" {
		t.Fatalf("the charges %s", chargeWords(got))
	}
	// $2.92 at ₹88 is ₹256.96, 25.696 credits of ₹10; $1.50 is 13.2.
	if got[0].Milli != 25_696 || got[1].Milli != 13_200 || got[0].ProjectID != e.project.ID {
		t.Fatalf("the charges %+v", got)
	}
}

func TestAChangeAndAFixAreChargedAsWhatTheyDid(t *testing.T) {
	e := newEnv(t)
	e.liveProject("a red button")
	e.pf.releases = []string{"succeeded", "failed", "succeeded"}
	e.runAll(e.engine("w1"))
	if got := chargeWords(e.runCharges()); got != "run-1 Building step 1, run-2 Making a change, run-3 Fixing the release" {
		t.Fatalf("the charges %s", got)
	}
}

// A charge that cannot be made leaves the build at its run, which the next
// claim follows to its end and charges once.
func TestAChargeThatFailsIsMadeOnceTheBuildResumes(t *testing.T) {
	e := newEnv(t)
	failed := false
	e.st.Fail = func(m string) error {
		if m == "Charge" && !failed {
			failed = true
			return storefake.ErrInjected
		}
		return nil
	}
	ok, err := e.engine("w1").RunOnce(context.Background())
	if !ok || !errors.Is(err, storefake.ErrInjected) {
		t.Fatalf("the first replica did not stop at the charge: %v %v", ok, err)
	}
	if _, b := e.reload(); b.Stage != store.StageRun || b.RunID != "run-1" {
		t.Fatalf("left at %s with run %q", b.Stage, b.RunID)
	}
	e.st.Fail = nil
	e.clock.Add(3 * time.Minute)
	e.runAll(e.engine("w2"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	if got := e.runCharges(); len(got) != 1 || got[0].RefID != "run-1" || b.CostMicros != 2_920_000 {
		t.Fatalf("charges %+v, cost %d", got, b.CostMicros)
	}
}

func TestAFirstBuildShortOfCreditsWaitsForThem(t *testing.T) {
	e := newEnv(t)
	e.onPlan(plans.Free, plans.MinToBuildLite-1_000) // 1 credit
	e.runAll(e.engine("w1"))
	p, b := e.reload()
	const sentence = "The builder needs 2 credits to start, and 1.0 are left. Your Free plan gives 8 more on 25 December, or upgrade for more now."
	if b.Status != store.BuildFailed || b.Error != "out_of_credits: "+sentence || b.RunID != "" {
		t.Fatalf("build %+v", b)
	}
	if p.Status != store.ProjectFailed || p.Error != "Waiting for credits: "+sentence {
		t.Fatalf("project %+v", p)
	}
	if runs := e.pf.callsWith("RunAgent"); len(runs) != 0 {
		t.Fatalf("a run was started: %v", runs)
	}
	e.wantNotices("Your app waits for credits, so RAK has not started building it. " + sentence +
		" Once you have them, tell the planner, and it can help you try again.")
	if n := e.notices()[0]; n.card.Event != store.NoticeFailed || n.card.BuildID != b.ID {
		t.Fatalf("the notice's card %+v", n.card)
	}
	if !hasLine(e.messages(b.ID), "run: Waiting for credits: "+sentence) {
		t.Fatalf("events %q", e.messages(b.ID))
	}
	// Nothing is tried again by itself.
	if len(e.builds()) != 1 {
		t.Fatalf("builds %s", e.kinds())
	}
	if ok, _ := e.engine("w1").RunOnce(context.Background()); ok {
		t.Fatal("a build waiting for credits was claimed again")
	}
}

// A later step short of credits waits for them, the app live as it was,
// and goes on by itself once they come: none of it is charged meanwhile.
func TestALaterStepShortOfCreditsWaitsForThem(t *testing.T) {
	e := stepsEnv(t, bakerySteps, false, true)
	// Step 1 costs 25.7 credits, and leaves 4.3: Pro's builders need 10.
	e.onPlan(plans.Pro, 30*plans.MilliPerCredit)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:queued" {
		t.Fatalf("the builds ran as %s", got)
	}
	bs := e.builds()
	const sentence = "The builder needs 10 credits to start, and 4.3 are left. Your next 100 come on 25 December."
	if bs[1].Error != "out_of_credits: "+sentence || bs[1].RunID != "" || bs[1].NotBefore == nil {
		t.Fatalf("step 2 %+v", bs[1])
	}
	p := e.project1()
	if p.Status != store.ProjectLive || p.LiveURL == "" || p.Error != "Waiting for credits: "+sentence {
		t.Fatalf("project %+v", p)
	}
	texts := e.noticeTexts()
	want := "Step 2 of 3, Order a cake, waits for credits, so RAK has not started building it. " + sentence +
		" It starts by itself once you have them. Your app stays live with the steps before it: " + p.LiveURL + "."
	if len(texts) != 2 || texts[1] != want {
		t.Fatalf("the notices %q", texts)
	}
	if n := e.notices()[1]; n.card.Event != store.NoticeFailed || n.card.BuildID != bs[1].ID || n.card.Step != 2 {
		t.Fatalf("the notice's card %+v", n.card)
	}
	if got := chargeWords(e.runCharges()); got != "run-1 Building step 1" {
		t.Fatalf("the charges %s", got)
	}
	// It is not claimed before its next look, and not told twice.
	if ok, _ := e.engine("w1").RunOnce(context.Background()); ok {
		t.Fatal("a build waiting for credits was claimed before its next look")
	}
	e.clock.Add(6 * time.Minute)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:queued" || len(e.noticeTexts()) != 2 {
		t.Fatalf("the builds ran as %s, the notices %q", got, e.noticeTexts())
	}
	// A top-up: the step goes on, and the one after it.
	e.giveCredits(100)
	e.clock.Add(6 * time.Minute)
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("with credits the builds ran as %s", got)
	}
	if got := chargeWords(e.runCharges()); got != "run-1 Building step 1, run-2 Building step 2, run-3 Building step 3" {
		t.Fatalf("the charges %s", got)
	}
}

// A run found started already is followed, whatever is left: the gate is
// before a run starts.
func TestARunStartedBeforeTheCreditsRanOutIsFollowed(t *testing.T) {
	e := newEnv(t)
	// The run starts, and the process stops before it records it.
	failed := false
	e.st.Fail = func(m string) error {
		if m == "UpdateBuild" && !failed && len(e.pf.callsWith("RunAgent")) == 1 {
			failed = true
			return storefake.ErrInjected
		}
		return nil
	}
	if _, err := e.engine("w1").RunOnce(context.Background()); !errors.Is(err, storefake.ErrInjected) {
		t.Fatalf("the first claim did not stop as the run started: %v", err)
	}
	e.st.Fail = nil
	e.onPlan(plans.Free, 0)
	e.clock.Add(3 * time.Minute)
	e.runAll(e.engine("w2"))
	_, b := e.reload()
	e.checkLive(b, 1, 1)
	if runs := e.pf.callsWith("RunAgent"); len(runs) != 1 {
		t.Fatalf("runs %v", runs)
	}
}

func TestANewRepositoryIsWrittenInItsPlansShape(t *testing.T) {
	for _, tc := range []struct {
		plan    plans.ID
		knative bool
		want    string
	}{
		{plans.Free, false, "lite/always_on"},
		{plans.Free, true, "lite/scale_to_zero"},
		{plans.GoLive, true, "lite/always_on"},
		{plans.Pro, true, "haiku/always_on"},
	} {
		t.Run(tc.want+"/"+string(tc.plan), func(t *testing.T) {
			var rendered []plans.Shape
			renderTemplate = func(app string, vars template.Vars, shape plans.Shape) (map[string][]byte, error) {
				rendered = append(rendered, shape)
				return template.RenderShape(app, vars, shape)
			}
			t.Cleanup(func() { renderTemplate = template.RenderShape })
			e := newEnv(t)
			e.onPlan(tc.plan, 50*plans.MilliPerCredit)
			c := e.config("w1")
			c.KnativeReady = tc.knative
			e.runAll(New(c, e.st, e.pf, e.gh))
			p, b := e.reload()
			e.checkLive(b, 1, 1)
			if len(rendered) != 1 || rendered[0].String() != tc.want || p.AppliedShape != tc.want {
				t.Fatalf("rendered %v, applied %q", rendered, p.AppliedShape)
			}
		})
	}
}
