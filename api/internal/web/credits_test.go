package web

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Plans and credits in the routes (docs/plans/plans-and-credits.md, Track
// B): a plan's projects, the gates before work, each planner's turn charged,
// and the planner a plan's projects are planned by.

// spend takes milli-credits from the customer, as an admin would.
func (c *customer) spend(milli int64) {
	c.rig.t.Helper()
	ref := fmt.Sprintf("test-%d", time.Now().UnixNano())
	if _, _, err := c.rig.store.Charge(context.Background(), store.CreditEntry{UserID: c.user.ID, Milli: milli,
		Ref: store.RefAdmin, RefID: ref, Note: "Taken by a test"}, time.Now()); err != nil {
		c.rig.t.Fatal(err)
	}
}

// balance is the customer's milli-credits left.
func (c *customer) balance() int64 {
	c.rig.t.Helper()
	p, err := c.rig.store.CurrentPeriod(context.Background(), c.user.ID, time.Now())
	if err != nil {
		c.rig.t.Fatal(err)
	}
	return p.BalanceMilli()
}

func (c *customer) refusedWith(method, path string, body any) (int, map[string]any) {
	c.rig.t.Helper()
	var out map[string]any
	status := c.do(method, path, body, &out)
	return status, out
}

func TestAPlansProjects(t *testing.T) {
	r := newRig(t, options{})
	free := r.customer("free@example.com")
	free.project("one")
	status, out := free.refusedWith("POST", "/api/projects", map[string]string{"name": "two"})
	if status != 403 || out["code"] != "plan_limit" || out["upgrade"] != true ||
		out["error"] != "Your Free plan has room for 1 app, across your projects. Pro has room for 3: upgrade to make another." {
		t.Fatalf("Free's second project: %d %v", status, out)
	}

	// Pro has three, below RAK's own limit, and no plan gives more: its
	// fourth is refused with no upgrade to offer.
	pro := r.customer("pro@example.com")
	pro.onPlan(plans.Pro)
	for i := 0; i < 3; i++ {
		pro.project(fmt.Sprint("p", i))
	}
	if status, out := pro.refusedWith("POST", "/api/projects", map[string]string{"name": "four"}); status != 403 ||
		out["code"] != "plan_limit" || out["upgrade"] != false ||
		out["error"] != "Your Pro plan has room for 3 apps, across your projects. Delete a project to make room." {
		t.Fatalf("Pro's fourth: %d %v", status, out)
	}

	// A plan lowered keeps what was made, and makes no more.
	pro.onPlan(plans.Free)
	if status, out := pro.refusedWith("POST", "/api/projects", map[string]string{"name": "four"}); status != 403 || out["code"] != "plan_limit" {
		t.Fatalf("past the lowered plan: %d %v", status, out)
	}
	var list struct{ Projects []store.Project }
	if pro.do("GET", "/api/projects", nil, &list); len(list.Projects) != 3 {
		t.Fatalf("the projects made before: %d", len(list.Projects))
	}
}

func TestAPlansProjectsInAStoreWithoutItsOwnCount(t *testing.T) {
	r := newRig(t, options{plain: true, plan: plans.GoLive})
	c := r.customer("golive@example.com")
	c.project("one")
	if status, out := c.refusedWith("POST", "/api/projects", map[string]string{"name": "two"}); status != 403 || out["code"] != "plan_limit" ||
		!strings.Contains(out["error"].(string), "Your Go Live plan has room for 1 app, across your projects.") {
		t.Fatalf("Go Live's second: %d %v", status, out)
	}
}

func TestEachTurnIsChargedAndItsBalanceSent(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("turn@example.com")
	pr := c.project("p")
	r.planner.then(says("Noted."))
	events := c.chat(pr.ID, "I sell bread")
	credits, ok := eventNamed(events, "credits")
	if !ok {
		t.Fatalf("no credits event: %v", events)
	}
	// 1200 micro-dollars at ₹88 is 10.56 paise: 11 milli-credits, rounded up.
	if credits.data["balance"] != 7.989 || credits.data["balance_words"] != "7.9" {
		t.Fatalf("credits %v", credits.data)
	}
	// It comes before done, which ends the answer for the web app.
	var at, doneAt int
	for i, e := range events {
		switch e.name {
		case "credits":
			at = i
		case "done":
			doneAt = i
		}
	}
	if at > doneAt {
		t.Fatalf("credits after done: %v", names(events))
	}
	entries, err := r.store.CreditEntries(context.Background(), c.user.ID, 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %+v %v", entries, err)
	}
	msgs, _ := r.store.Messages(context.Background(), pr.ID, 0)
	e := entries[0]
	if e.Milli != 11 || e.Ref != store.RefPlannerTurn || e.RefID != fmt.Sprintf("CONV1/%d", msgs[0].ID) ||
		e.Note != "Planning chat" || e.ProjectID != pr.ID {
		t.Fatalf("the charge %+v", e)
	}

	// A turn with no done is not charged; one that cost nothing is not
	// either, and sends no balance.
	r.planner.then(func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "text", Delta: "Half"})
		emit(planner.Event{Kind: "error", Code: "budget_reached", Message: "This conversation's budget is spent."})
		return nil
	})
	events = c.chat(pr.ID, "again")
	if _, ok := eventNamed(events, "credits"); ok {
		t.Fatalf("a turn with no done was charged: %v", events)
	}
	events = c.chat(pr.ID, "free of charge") // the fake's default answer costs nothing
	if _, ok := eventNamed(events, "credits"); ok {
		t.Fatalf("a turn of no cost sent a balance: %v", events)
	}
	if entries, _ := r.store.CreditEntries(context.Background(), c.user.ID, 10); len(entries) != 1 {
		t.Fatalf("entries %+v", entries)
	}
}

func TestAMessageNeedsCredits(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("broke@example.com")
	pr := c.project("p")
	c.spend(8 * plans.MilliPerCredit)
	status, out := c.refusedWith("POST", "/api/projects/"+pr.ID+"/messages", map[string]string{"text": "hello"})
	if status != 402 || out["code"] != "out_of_credits" || out["balance"] != 0.0 || out["plan"] != "free" ||
		!strings.Contains(out["error"].(string), "You have used this month's credits.") {
		t.Fatalf("no credits: %d %v", status, out)
	}
	if len(r.planner.sentMessages()) != 0 {
		t.Fatal("the planner was asked")
	}
	if msgs, _ := r.store.Messages(context.Background(), pr.ID, 0); len(msgs) != 0 {
		t.Fatalf("a refused message was kept: %+v", msgs)
	}
	// Anything above nothing is enough to ask.
	c.spend(-1)
	if events := c.chat(pr.ID, "hello"); names(events) != "message,text,done" {
		t.Fatalf("with a milli-credit: %s", names(events))
	}
}

func TestFreeWorkWaitsWhileRAKsCapIsReached(t *testing.T) {
	r := newRig(t, options{freeDayCapPaise: 100, plan: plans.Free})
	spender := r.customer("spender@example.com")
	other := r.customer("other@example.com")
	pr := other.project("p")
	// ₹1 of Free work today: 100 milli-credits at ₹10 a credit.
	spender.spend(100)
	status, out := other.refusedWith("POST", "/api/projects/"+pr.ID+"/messages", map[string]string{"text": "hello"})
	if status != 503 || out["code"] != "rak_busy" || !strings.Contains(out["error"].(string), "RAK has done all the free building it can for now") {
		t.Fatalf("Free past RAK's cap: %d %v", status, out)
	}
	// Build is held the same way.
	spec, _ := r.store.ProposeSpec(context.Background(), pr.ID, store.SpecWebApp, "Bakery", "s", "m", nil)
	if status, out := other.refusedWith("POST", "/api/projects/"+pr.ID+"/build", map[string]any{"spec_id": spec.ID, "design_id": designable(t, r, pr.ID, spec.ID)}); status != 503 || out["code"] != "rak_busy" {
		t.Fatalf("Build past RAK's cap: %d %v", status, out)
	}
	// A paid plan pays for its own work, and is never held by it.
	other.onPlan(plans.GoLive)
	if events := other.chat(pr.ID, "hello"); names(events) != "message,text,done" {
		t.Fatalf("Go Live past RAK's Free cap: %s", names(events))
	}
}

// designable is a design the spec can be built with: its palette chosen, and
// a design made in it.
func designable(t *testing.T, r *rig, projectID, specID string) int64 {
	t.Helper()
	chosen(t, r, projectID, specID, sunrise)
	return designCard(t, r, projectID, "Search first", sunrise).ID
}

func TestBuildNeedsThePlansCreditsToBuild(t *testing.T) {
	for _, tc := range []struct {
		plan plans.ID
		// left is what is left, just short of the plan's MinToBuild.
		left int64
	}{
		{plans.Free, plans.MinToBuildLite - 1},
		{plans.Pro, plans.MinToBuildFull - 1},
	} {
		t.Run(string(tc.plan), func(t *testing.T) {
			r := newRig(t, options{})
			ctx := context.Background()
			c := r.customer("build-" + string(tc.plan) + "@example.com")
			c.onPlan(tc.plan)
			pr := c.project("p")
			c.spend(c.balance() - tc.left)
			spec, _ := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", nil)
			design := designable(t, r, pr.ID, spec.ID)
			status, out := buildIt(c, pr.ID, spec.ID, design)
			if status != 402 || out["code"] != "out_of_credits" {
				t.Fatalf("Build short of credits: %d %v", status, out)
			}
			if got, _ := r.store.Spec(ctx, spec.ID); got.Status != store.SpecProposed {
				t.Fatalf("a refused Build accepted the spec: %s", got.Status)
			}
			if _, err := r.store.ActiveBuild(ctx, pr.ID); err == nil {
				t.Fatal("a refused Build queued a build")
			}
			// A message still goes: it needs anything above nothing.
			c.chat(pr.ID, "what now?")
			c.spend(-plans.MilliPerCredit)
			if status, out := buildIt(c, pr.ID, spec.ID, design); status != 202 {
				t.Fatalf("Build with the credits: %d %v", status, out)
			}
		})
	}
}

func TestAcceptingAChangeNeedsCredits(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("change-credits@example.com")
	pr := c.project("p")
	p, _ := r.store.Project(ctx, pr.ID)
	p.Status, p.LiveURL = store.ProjectLive, "https://web-p.example"
	_ = r.store.UpdateProject(ctx, p)
	ch, _ := r.store.ProposeChange(ctx, pr.ID, "a red button")
	c.spend(c.balance() - plans.MinToBuildLite + 1)
	status, out := c.refusedWith("POST", "/api/projects/"+pr.ID+"/changes/"+ch.ID+"/accept", nil)
	if status != 402 || out["code"] != "out_of_credits" {
		t.Fatalf("a change short of credits: %d %v", status, out)
	}
	if got, _ := r.store.Change(ctx, ch.ID); got.Status != store.ChangeProposed {
		t.Fatalf("a refused change was accepted: %s", got.Status)
	}
	c.spend(-1)
	if status, out := c.refusedWith("POST", "/api/projects/"+pr.ID+"/changes/"+ch.ID+"/accept", nil); status != 202 {
		t.Fatalf("with the credits: %d %v", status, out)
	}
}

// A plan with the light agents is planned by the light planner; a plan
// changed to the other starts a fresh conversation with its planner, told
// what was said.
func TestTheLightPlansAreRoutedToTheLightPlanner(t *testing.T) {
	r := newRig(t, options{lite: true})
	ctx := context.Background()
	c := r.customer("routed@example.com")
	pr := c.project("p")
	r.lite.then(says("A small bakery app."))
	c.chat(pr.ID, "I sell bread")
	if sent := r.lite.sentMessages(); len(sent) != 1 || sent[0].conv != "LITE1" || sent[0].text != "I sell bread" {
		t.Fatalf("the light planner was sent %+v", sent)
	}
	if len(r.planner.sentMessages()) != 0 {
		t.Fatal("Free reached the full planner")
	}
	if cur, _ := r.store.CurrentConversation(ctx, pr.ID); cur.ID != "LITE1" || cur.Planner != store.PlannerLite {
		t.Fatalf("current %+v", cur)
	}
	// Its turn is charged to its conversation.
	entries, _ := r.store.CreditEntries(ctx, c.user.ID, 1)
	if len(entries) != 1 || !strings.HasPrefix(entries[0].RefID, "LITE1/") {
		t.Fatalf("entries %+v", entries)
	}

	// Pro: the full planner, in a fresh conversation told what was said.
	c.onPlan(plans.Pro)
	r.planner.then(says("Six steps, then."))
	c.chat(pr.ID, "I paid")
	sent := r.planner.sentMessages()
	want := SeedHeader + "\n\nCustomer: I sell bread\n\nPlanner: A small bakery app.\n\nI paid"
	if len(sent) != 1 || sent[0].conv != "CONV1" || sent[0].text != want {
		t.Fatalf("the full planner was sent %+v", sent)
	}
	if cur, _ := r.store.CurrentConversation(ctx, pr.ID); cur.ID != "CONV1" || plannerOfConversation(cur) != store.PlannerFull {
		t.Fatalf("current %+v", cur)
	}
	// Within the plan, the conversation goes on.
	c.chat(pr.ID, "and cakes")
	if sent := r.planner.sentMessages(); len(sent) != 2 || sent[1].conv != "CONV1" || sent[1].text != "and cakes" {
		t.Fatalf("sent %+v", sent)
	}

	// Back to Free: the light planner again, freshly.
	c.onPlan(plans.Free)
	c.chat(pr.ID, "I stopped paying")
	if sent := r.lite.sentMessages(); len(sent) != 2 || sent[1].conv != "LITE2" || !strings.HasPrefix(sent[1].text, SeedHeader) {
		t.Fatalf("the light planner was sent %+v", sent)
	}
}

// Without a light planner every plan is planned by the full one.
func TestWithoutALightPlannerEveryPlanIsTheFulls(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("nolite@example.com")
	pr := c.project("p")
	c.chat(pr.ID, "I sell bread")
	if sent := r.planner.sentMessages(); len(sent) != 1 || sent[0].conv != "CONV1" {
		t.Fatalf("sent %+v", sent)
	}
	if cur, _ := r.store.CurrentConversation(context.Background(), pr.ID); plannerOfConversation(cur) != store.PlannerFull {
		t.Fatalf("current %+v", cur)
	}
}

// A conversation the planner lost is started again with the plan's planner.
func TestALostLightConversationIsStartedAgainWithTheLightPlanner(t *testing.T) {
	r := newRig(t, options{lite: true})
	c := r.customer("lostlite@example.com")
	pr := c.project("p")
	c.chat(pr.ID, "I sell bread")
	r.lite.then(func(string, string, func(planner.Event)) error { return planner.ErrConversationNotFound }, says("Again."))
	if events := c.chat(pr.ID, "and cakes"); names(events) != "message,text,done" {
		t.Fatalf("events %s", names(events))
	}
	if sent := r.lite.sentMessages(); len(sent) != 3 || sent[2].conv != "LITE2" {
		t.Fatalf("sent %+v", sent)
	}
	if len(r.planner.sentMessages()) != 0 {
		t.Fatal("the full planner was asked")
	}
}

func TestAChoiceAsksForThePlansDesigns(t *testing.T) {
	one := choiceWords(sunrise, 1)
	if !strings.HasSuffix(one, "Now make one design of the home screen in this palette: call propose_design once.") ||
		strings.Contains(one, "three") {
		t.Fatalf("one design: %q", one)
	}
	three := choiceWords(sunrise, 3)
	if !strings.HasSuffix(three, "Now make three designs of the home screen in this palette, each a different idea: call propose_design three times.") {
		t.Fatalf("three designs: %q", three)
	}
	// Each app's logo first, in the palette chosen, the designs after it.
	for _, words := range []string{one, three} {
		if !strings.Contains(words, "First give each app of the plan a logo of its own that fits this palette: call propose_logos once.\nNow make") {
			t.Errorf("no logos asked for first: %q", words)
		}
	}
}

func TestAFreeChoiceAsksForOneDesign(t *testing.T) {
	r := newRig(t, options{})
	ctx := context.Background()
	c := r.customer("onedesign@example.com")
	pr := c.project("bakery")
	_, _ = r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", nil)
	pc := palettesCard(t, r, pr.ID)
	c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 0}})
	sent := r.planner.sentMessages()
	if len(sent) != 1 || !strings.Contains(sent[0].text, "call propose_design once") {
		t.Fatalf("sent %+v", sent)
	}
}

// With FullDesignsForLite, a light plan's palette choice (its design turn) is
// answered by the full planner, charged at most LiteDesignChargeMicros; the
// next message goes back to the light planner, told what was said.
func TestALightPlansDesignTurnIsTheFullPlanners(t *testing.T) {
	r := newRig(t, options{lite: true, fullDesigns: true})
	ctx := context.Background()
	c := r.customer("design@example.com")
	pr := c.project("bakery")
	c.chat(pr.ID, "I sell bread")
	if _, err := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps); err != nil {
		t.Fatal(err)
	}
	pc := palettesCard(t, r, pr.ID)

	r.planner.then(func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "text", Delta: "Here is your home screen."})
		emit(planner.Event{Kind: "done", CostMicros: 400_000}) // $0.40 of Opus
		return nil
	})
	c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 0}})
	full := r.planner.sentMessages()
	if len(full) != 1 || full[0].conv != "CONV1" || !strings.HasPrefix(full[0].text, SeedHeader) {
		t.Fatalf("the full planner was sent %+v", full)
	}
	if len(r.lite.sentMessages()) != 1 {
		t.Fatalf("the light planner was sent the design turn: %+v", r.lite.sentMessages())
	}
	entries, _ := r.store.CreditEntries(ctx, c.user.ID, 10)
	var designMilli int64 = -1
	for _, e := range entries {
		if strings.HasPrefix(e.RefID, "CONV1/") {
			designMilli = e.Milli
		}
	}
	if want := plans.DefaultRates.MilliOfMicros(LiteDesignChargeMicros); designMilli != want {
		t.Fatalf("the design turn was charged %d milli-credits, not %d: %+v", designMilli, want, entries)
	}

	// The next message is the light planner's again.
	c.chat(pr.ID, "make the buttons bigger")
	lite := r.lite.sentMessages()
	if len(lite) != 2 || lite[1].conv != "LITE2" || !strings.HasPrefix(lite[1].text, SeedHeader) {
		t.Fatalf("the light planner was sent %+v", lite)
	}
	if len(r.planner.sentMessages()) != 1 {
		t.Fatal("a later message reached the full planner")
	}
}

// Without FullDesignsForLite, a light plan's design turn stays the light
// planner's.
func TestALightPlansDesignTurnStaysLightWhenNotAsked(t *testing.T) {
	r := newRig(t, options{lite: true})
	ctx := context.Background()
	c := r.customer("lightdesign@example.com")
	pr := c.project("bakery")
	if _, err := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps); err != nil {
		t.Fatal(err)
	}
	pc := palettesCard(t, r, pr.ID)
	c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 0}})
	if len(r.planner.sentMessages()) != 0 || len(r.lite.sentMessages()) != 1 {
		t.Fatalf("full %+v, lite %+v", r.planner.sentMessages(), r.lite.sentMessages())
	}
}
