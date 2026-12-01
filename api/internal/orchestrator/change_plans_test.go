package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Change plans (docs/plans/change-plans.md): a change is a plan of steps,
// each built through the first build's loop, one after another.

var sellerPortal = store.ChangePlan{Title: "Seller portal", Description: "Sellers run their own shop on the app.",
	Steps: []store.ChangeStep{
		{Title: "Sellers sign in", Description: "A sign-in page for sellers (/sell)."},
		{Title: "List your products", Description: "A page where a seller adds products (/sell/products)."},
		{Title: "Orders", Description: "The seller's orders (/sell/orders)."},
	}}

// livePlan makes the env's project one a first build made live, and accepts
// plan, its first step's build queued.
func (e *env) livePlan(plan store.ChangePlan) store.ChangeRequest {
	e.t.Helper()
	e.runAll(e.engine("w0"))
	if p, _ := e.reload(); p.Status != store.ProjectLive {
		e.t.Fatalf("the first build did not go live: %+v", p)
	}
	ctx := context.Background()
	c, err := e.st.ProposeChangePlan(ctx, e.project.ID, plan)
	if err != nil {
		e.t.Fatal(err)
	}
	c, b, err := e.st.QueueChangeBuild(ctx, c.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	e.build = b
	return c
}

// planKinds is each build of the project, oldest first, as kind, the step of
// its change (0 for none) and status.
func (e *env) planKinds() string {
	var out []string
	for _, b := range e.builds() {
		out = append(out, fmt.Sprintf("%s:%d:%s", b.Kind, store.StepOfChange(b), b.Status))
	}
	return strings.Join(out, " ")
}

func (e *env) change(id string) store.ChangeRequest {
	e.t.Helper()
	c, err := e.st.Change(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func TestAChangePlanIsBuiltStepByStep(t *testing.T) {
	e := newEnv(t)
	c := e.livePlan(sellerPortal)
	e.runAll(e.engine("w1"))
	if got := e.planKinds(); got != "initial:0:succeeded change:1:succeeded change:2:succeeded change:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	c = e.change(c.ID)
	if c.Status != store.ChangeDone || c.StepNow != 0 || len(c.Progress) != 3 {
		t.Fatalf("the plan %+v", c)
	}
	for k, st := range c.Progress {
		if st.State != store.StepLive || st.LiveAt == nil || st.PRURL == "" {
			t.Errorf("step %d %+v", k+1, st)
		}
	}
	// Each run builds its step alone, told the plan.
	inputs := e.pf.inputs()
	if len(inputs) != 4 {
		t.Fatalf("%d runs", len(inputs))
	}
	for k, st := range sellerPortal.Steps {
		in := inputs[k+1]
		if !strings.Contains(in, st.Description) || !strings.Contains(in, "Seller portal") {
			t.Errorf("step %d's input %q", k+1, in)
		}
		for j, other := range sellerPortal.Steps {
			if j > k && strings.Contains(in, other.Description) {
				t.Errorf("step %d's input holds step %d's description: %q", k+1, j+1, in)
			}
		}
	}
	// Each step's going live is told, then the plan's end.
	ns := e.wantNotices(
		"Your app is live: "+liveURL+".",
		"Seller portal: step 1 of 3, Sellers sign in, is live: "+liveURL+". Now building step 2 of 3: List your products.",
		"Seller portal: step 2 of 3, List your products, is live: "+liveURL+". Now building step 3 of 3: Orders.",
		"Seller portal is done: all 3 steps are live: "+liveURL+".",
	)
	for i, n := range ns[1:] {
		card := n.card
		if card.ChangeID != c.ID || card.ChangeStep != i+1 || card.ChangeSteps != 3 || card.ChangeTitle != "Seller portal" {
			t.Errorf("notice %d's card %+v", i+2, card)
		}
	}
	if ns[1].card.Event != store.NoticeChangeStepLive || ns[3].card.Event != store.NoticeChangeLive || ns[3].card.Next != nil {
		t.Fatalf("the cards %+v, %+v", ns[1].card, ns[3].card)
	}
	if next := ns[1].card.Next; next == nil || next.ChangeStep != 2 || next.ChangeSteps != 3 || next.ChangeTitle != "Seller portal" {
		t.Fatalf("step 1's next %+v", next)
	}
	// CHANGES.md has the plan once, its steps numbered.
	changes := e.gh.file(bakeryRepo, "CHANGES.md")
	if strings.Count(changes, "Seller portal") != 1 || !strings.Contains(changes, "2. **List your products**: A page where a seller adds products (/sell/products).") {
		t.Fatalf("CHANGES.md = %q", changes)
	}
}

// A step whose release fails is fixed (twice, the orchestrator's Fixes);
// still failing, the plan stops there, the steps after it waiting, until it
// is resumed.
func TestAStepThatFailsStopsThePlanUntilItIsResumed(t *testing.T) {
	e := newEnv(t)
	c := e.livePlan(sellerPortal)
	// The first build, step 1, then step 2 and its two fixes.
	e.pf.releases = []string{"succeeded", "succeeded", "failed", "failed", "failed"}
	e.runAll(e.engine("w1"))
	if got := e.planKinds(); got != "initial:0:succeeded change:1:succeeded change:2:failed fix:2:failed fix:2:failed" {
		t.Fatalf("the builds ran as %s", got)
	}
	c = e.change(c.ID)
	if c.Status != store.ChangeFailed || c.StepNow != 0 || c.Progress[0].State != store.StepLive ||
		c.Progress[1].State != store.StepFailed || c.Progress[1].Error == "" || c.Progress[2].State != store.StepPending || !store.Resumable(c) {
		t.Fatalf("the plan %+v", c)
	}
	p := e.project1()
	if p.Status != store.ProjectLive || p.LiveURL == "" {
		t.Fatalf("project %+v", p)
	}
	ns := e.notices()
	last := ns[len(ns)-1]
	if last.card.Event != store.NoticeFailed || last.card.ChangeID != c.ID || last.card.ChangeStep != 2 || last.card.ChangeSteps != 3 ||
		!strings.Contains(last.text, "Seller portal: step 2 of 3, List your products, did not go live") ||
		!strings.Contains(last.text, "you can try again from step 2") {
		t.Fatalf("the last notice %q %+v", last.text, last.card)
	}
	// Nothing builds it again by itself.
	e.clock.Add(time.Hour)
	e.runAll(e.engine("w1"))
	if n := len(e.builds()); n != 5 {
		t.Fatalf("%d builds", n)
	}
	// Resumed, it builds step 2 again, then step 3.
	c, b, err := e.st.ResumeChange(context.Background(), c.ID)
	if err != nil || b.ChangeStep != 2 || c.Status != store.ChangeAccepted {
		t.Fatalf("resumed: %v, %+v, %+v", err, b, c)
	}
	e.runAll(e.engine("w1"))
	if got := e.planKinds(); !strings.HasSuffix(got, "fix:2:failed change:2:succeeded change:3:succeeded") {
		t.Fatalf("the builds ran as %s", got)
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
}

// A step short of credits waits for them, the app live, and goes on once
// they come: the plan's steps are built as far as the credits pay.
func TestAPlansStepShortOfCreditsWaitsForThem(t *testing.T) {
	e := newEnv(t)
	c := e.livePlan(sellerPortal)
	// A run costs 25.7 credits, and Pro's builders need 10 to start.
	e.onPlan(plans.Pro, 30*plans.MilliPerCredit)
	e.runAll(e.engine("w1"))
	if got := e.planKinds(); got != "initial:0:succeeded change:1:succeeded change:2:queued" {
		t.Fatalf("the builds ran as %s", got)
	}
	c = e.change(c.ID)
	if c.Status != store.ChangeAccepted || c.StepNow != 2 || c.Progress[1].State != store.StepWaitingCredits || c.Progress[1].Error == "" {
		t.Fatalf("the plan %+v", c)
	}
	texts := e.noticeTexts()
	if last := texts[len(texts)-1]; !strings.Contains(last, "Seller portal: step 2 of 3, List your products, waits for credits") ||
		!strings.Contains(last, "It starts by itself once you have them.") {
		t.Fatalf("the notices %q", texts)
	}
	told := len(texts)
	e.clock.Add(6 * time.Minute)
	e.runAll(e.engine("w1"))
	if got := e.planKinds(); got != "initial:0:succeeded change:1:succeeded change:2:queued" || len(e.noticeTexts()) != told {
		t.Fatalf("the builds ran as %s, the notices %q", got, e.noticeTexts())
	}
	e.giveCredits(100)
	e.clock.Add(6 * time.Minute)
	e.runAll(e.engine("w1"))
	if got := e.planKinds(); got != "initial:0:succeeded change:1:succeeded change:2:succeeded change:3:succeeded" {
		t.Fatalf("with credits the builds ran as %s", got)
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
}

// An amendment accepted while a plan is built replaces its steps not
// started: the step being built stays, and the new steps follow it.
func TestAnAmendmentReplacesTheStepsLeft(t *testing.T) {
	e := newEnv(t)
	c := e.livePlan(sellerPortal)
	ctx := context.Background()
	a, err := e.st.ProposeChangePlan(ctx, e.project.ID, store.ChangePlan{Description: "Payouts in place of orders.", Amends: c.ID,
		Steps: []store.ChangeStep{
			{Title: "Payouts", Description: "What each seller is owed (/sell/payouts)."},
			{Title: "Reviews", Description: "Buyers review sellers (/sell/reviews)."},
		}})
	if err != nil {
		t.Fatal(err)
	}
	plan, b, err := e.st.QueueChangeBuild(ctx, a.ID)
	if err != nil || b.ID != e.build.ID || plan.ID != c.ID || len(plan.Steps) != 3 || plan.Steps[1].Title != "Payouts" {
		t.Fatalf("the amendment accepted: %v, %+v, %+v", err, b, plan)
	}
	if a = e.change(a.ID); a.Status != store.ChangeDone || a.AcceptedAt == nil {
		t.Fatalf("the amendment %+v", a)
	}
	e.runAll(e.engine("w1"))
	if got := e.planKinds(); got != "initial:0:succeeded change:1:succeeded change:2:succeeded change:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	inputs := e.pf.inputs()
	if !strings.Contains(inputs[2], "What each seller is owed") || !strings.Contains(inputs[3], "Buyers review sellers") ||
		strings.Contains(strings.Join(inputs, "\n"), "The seller's orders") {
		t.Fatalf("the inputs %q", inputs)
	}
	if c = e.change(c.ID); c.Status != store.ChangeDone {
		t.Fatalf("the plan %+v", c)
	}
}

// A change accepted while a plan is built waits until the plan is done.
func TestAChangeAcceptedDuringAPlanWaitsForIt(t *testing.T) {
	e := newEnv(t)
	plan := e.livePlan(store.ChangePlan{Title: "Seller portal", Description: "Sellers.", Steps: sellerPortal.Steps[:2]})
	ctx := context.Background()
	other, _ := e.st.ProposeChange(ctx, e.project.ID, "A bigger logo.")
	other, b, err := e.st.QueueChangeBuild(ctx, other.ID)
	if err != nil || b.ID != e.build.ID {
		t.Fatalf("accepted: %v, the build %+v", err, b)
	}
	e.runAll(e.engine("w1"))
	var got []string
	for _, b := range e.builds()[1:] {
		got = append(got, fmt.Sprintf("%s:%d", map[string]string{plan.ID: "plan", other.ID: "logo"}[b.ChangeID], store.StepOfChange(b)))
	}
	if strings.Join(got, " ") != "plan:1 plan:2 logo:1" {
		t.Fatalf("the builds ran as %v", got)
	}
	if e.change(plan.ID).Status != store.ChangeDone || e.change(other.ID).Status != store.ChangeDone {
		t.Fatal("a change is not done")
	}
}
