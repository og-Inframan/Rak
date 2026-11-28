package web

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Opus is for UI design alone (docs/plans/opus-for-designs.md): a design
// turn, the customer's palette choice, is the designer's where RAK has one;
// every other turn is the plan's planner's.

// chargedOn is what the customer was charged for the turns of conversation
// conv, in milli-credits; -1 for none.
func chargedOn(t *testing.T, r *rig, userID, conv string) int64 {
	t.Helper()
	entries, err := r.store.CreditEntries(context.Background(), userID, 50)
	if err != nil {
		t.Fatal(err)
	}
	var milli int64 = -1
	for _, e := range entries {
		if e.Ref == store.RefPlannerTurn && strings.HasPrefix(e.RefID, conv+"/") {
			if milli < 0 {
				milli = 0
			}
			milli += e.Milli
		}
	}
	return milli
}

// designAnswer is the designer's answer to a design turn, at Opus's cost.
func designAnswer(costMicros int64) func(string, string, func(planner.Event)) error {
	return func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "text", Delta: "Here are three home screens."})
		emit(planner.Event{Kind: "done", CostMicros: costMicros})
		return nil
	}
}

// A Pro plan's design turn is the designer's, in a conversation of its own
// recorded as the designer's and told what was said, and its customer pays
// what it cost; the next message is the Pro planner's again, in a fresh
// conversation told what was said.
func TestAProPlansDesignTurnIsTheDesigners(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro, lite: true, designer: true})
	ctx := context.Background()
	c := r.customer("prodesign@example.com")
	pr := c.project("bakery")
	c.chat(pr.ID, "I sell bread")
	if sent := r.planner.sentMessages(); len(sent) != 1 || sent[0].conv != "CONV1" {
		t.Fatalf("the planner was sent %+v", sent)
	}
	if _, err := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps); err != nil {
		t.Fatal(err)
	}
	pc := palettesCard(t, r, pr.ID)

	r.designer.then(designAnswer(900_000)) // $0.90 of Opus: three designs
	if events := c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 0}}); !strings.HasSuffix(names(events), "done") {
		t.Fatalf("the design turn's events %s", names(events))
	}
	design := r.designer.sentMessages()
	if len(design) != 1 || design[0].conv != "DESIGN1" || !strings.HasPrefix(design[0].text, SeedHeader) ||
		!strings.Contains(design[0].text, "Customer: I sell bread") || !strings.Contains(design[0].text, "three designs") {
		t.Fatalf("the designer was sent %+v", design)
	}
	if len(r.planner.sentMessages()) != 1 || len(r.lite.sentMessages()) != 0 {
		t.Fatalf("the design turn reached the planner %+v or the light planner %+v", r.planner.sentMessages(), r.lite.sentMessages())
	}
	// Recorded as the designer's, in the database itself.
	if cur, err := r.pg.CurrentConversation(ctx, pr.ID); err != nil || cur.ID != "DESIGN1" || cur.Planner != store.PlannerDesign {
		t.Fatalf("the current conversation %+v, %v", cur, err)
	}
	// A Pro customer is charged what the designer's turn cost, with no cap.
	if got, want := chargedOn(t, r, c.user.ID, "DESIGN1"), plans.DefaultRates.MilliOfMicros(900_000); got != want {
		t.Fatalf("the design turn was charged %d milli-credits, not %d", got, want)
	}

	// The next message is the planner's, in a fresh conversation told what
	// was said.
	c.chat(pr.ID, "make the buttons bigger")
	full := r.planner.sentMessages()
	if len(full) != 2 || full[1].conv != "CONV2" || !strings.HasPrefix(full[1].text, SeedHeader) ||
		!strings.HasSuffix(full[1].text, "make the buttons bigger") {
		t.Fatalf("the planner was sent %+v", full)
	}
	if len(r.designer.sentMessages()) != 1 {
		t.Fatal("a text turn reached the designer")
	}
	if cur, err := r.pg.CurrentConversation(ctx, pr.ID); err != nil || cur.ID != "CONV2" || plannerOfConversation(cur) != store.PlannerFull {
		t.Fatalf("the current conversation %+v, %v", cur, err)
	}
}

// A Pro plan's text turns are the planner's, in one conversation, whether or
// not RAK has a designer.
func TestAProPlansTextTurnIsThePlanners(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro, designer: true})
	ctx := context.Background()
	c := r.customer("protext@example.com")
	pr := c.project("bakery")
	c.chat(pr.ID, "I sell bread")
	c.chat(pr.ID, "and cakes")
	sent := r.planner.sentMessages()
	if len(sent) != 2 || sent[0].conv != "CONV1" || sent[1].conv != "CONV1" || sent[1].text != "and cakes" {
		t.Fatalf("the planner was sent %+v", sent)
	}
	if len(r.designer.sentMessages()) != 0 {
		t.Fatalf("the designer was sent %+v", r.designer.sentMessages())
	}
	if cur, _ := r.pg.CurrentConversation(ctx, pr.ID); plannerOfConversation(cur) != store.PlannerFull {
		t.Fatalf("the current conversation %+v", cur)
	}
}

// A light plan's design turn is the designer's only where RAK sends a light
// plan's design on (FullDesignsForLite), at most LiteDesignChargeMicros to
// its customer; otherwise the light planner keeps it, and the designer is
// sent nothing.
func TestALightPlansDesignTurnFollowsFullDesignsForLite(t *testing.T) {
	t.Run("sent on", func(t *testing.T) {
		r := newRig(t, options{lite: true, fullDesigns: true, designer: true})
		ctx := context.Background()
		c := r.customer("litedesigner@example.com")
		pr := c.project("bakery")
		c.chat(pr.ID, "I sell bread")
		if _, err := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps); err != nil {
			t.Fatal(err)
		}
		pc := palettesCard(t, r, pr.ID)
		r.designer.then(designAnswer(400_000))
		c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 0}})
		if d := r.designer.sentMessages(); len(d) != 1 || d[0].conv != "DESIGN1" || !strings.HasPrefix(d[0].text, SeedHeader) {
			t.Fatalf("the designer was sent %+v", d)
		}
		if len(r.planner.sentMessages()) != 0 || len(r.lite.sentMessages()) != 1 {
			t.Fatalf("the planner %+v, the light planner %+v", r.planner.sentMessages(), r.lite.sentMessages())
		}
		if cur, _ := r.pg.CurrentConversation(ctx, pr.ID); cur.Planner != store.PlannerDesign {
			t.Fatalf("the current conversation %+v", cur)
		}
		if got, want := chargedOn(t, r, c.user.ID, "DESIGN1"), plans.DefaultRates.MilliOfMicros(LiteDesignChargeMicros); got != want {
			t.Fatalf("the design turn was charged %d milli-credits, not %d", got, want)
		}
		// The next message is the light planner's again.
		c.chat(pr.ID, "make the buttons bigger")
		if lite := r.lite.sentMessages(); len(lite) != 2 || lite[1].conv != "LITE2" || !strings.HasPrefix(lite[1].text, SeedHeader) {
			t.Fatalf("the light planner was sent %+v", lite)
		}
		if len(r.designer.sentMessages()) != 1 {
			t.Fatal("a text turn reached the designer")
		}
	})
	t.Run("kept light", func(t *testing.T) {
		r := newRig(t, options{lite: true, designer: true})
		ctx := context.Background()
		c := r.customer("litekept@example.com")
		pr := c.project("bakery")
		if _, err := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps); err != nil {
			t.Fatal(err)
		}
		pc := palettesCard(t, r, pr.ID)
		c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 0}})
		if len(r.designer.sentMessages()) != 0 || len(r.planner.sentMessages()) != 0 || len(r.lite.sentMessages()) != 1 {
			t.Fatalf("designer %+v, planner %+v, light %+v", r.designer.sentMessages(), r.planner.sentMessages(), r.lite.sentMessages())
		}
		if cur, _ := r.pg.CurrentConversation(ctx, pr.ID); cur.Planner != store.PlannerLite {
			t.Fatalf("the current conversation %+v", cur)
		}
	})
}

// With no designer every turn is as it was: a Pro plan's design turn is the
// Pro planner's, in the conversation it is having, at what it cost.
func TestWithNoDesignerAProDesignTurnStaysThePlanners(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro, lite: true, fullDesigns: true})
	ctx := context.Background()
	c := r.customer("nodesigner@example.com")
	pr := c.project("bakery")
	c.chat(pr.ID, "I sell bread")
	if _, err := r.store.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "Bakery", "s", "m", twoSteps); err != nil {
		t.Fatal(err)
	}
	pc := palettesCard(t, r, pr.ID)
	r.planner.then(designAnswer(900_000))
	c.send(pr.ID, map[string]any{"choose": map[string]any{"message_id": pc.ID, "index": 0}})
	sent := r.planner.sentMessages()
	if len(sent) != 2 || sent[1].conv != "CONV1" || strings.HasPrefix(sent[1].text, SeedHeader) {
		t.Fatalf("the planner was sent %+v", sent)
	}
	if len(r.lite.sentMessages()) != 0 {
		t.Fatalf("the light planner was sent %+v", r.lite.sentMessages())
	}
	if cur, _ := r.pg.CurrentConversation(ctx, pr.ID); cur.ID != "CONV1" || plannerOfConversation(cur) != store.PlannerFull {
		t.Fatalf("the current conversation %+v", cur)
	}
	if got, want := chargedOn(t, r, c.user.ID, "CONV1"), plans.DefaultRates.MilliOfMicros(900_000); got != want {
		t.Fatalf("the planner's turns were charged %d milli-credits, not %d", got, want)
	}
}
