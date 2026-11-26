package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// The planner's tools hold the project to its owner's plan
// (docs/plans/plans-and-credits.md, The MCP server holds the limits).

func TestGetProjectSaysThePlan(t *testing.T) {
	for _, tc := range []struct {
		plan plans.ID
		want map[string]any
	}{
		{plans.Free, map[string]any{"id": "free", "name": "Free", "designs": 1.0, "max_steps": 1.0}},
		{plans.GoLive, map[string]any{"id": "go_live", "name": "Go Live", "designs": 1.0, "max_steps": 1.0}},
		{plans.Pro, map[string]any{"id": "pro", "name": "Pro", "designs": 3.0, "max_steps": 6.0}},
	} {
		f := newFixtureOn(t, tc.plan)
		_, _, res := toolResult(t, f.post(t, call("get_project", nil), nil))
		got := res["plan"].(map[string]any)
		for k, v := range tc.want {
			if got[k] != v {
				t.Errorf("%s: plan %v", tc.plan, got)
			}
		}
	}
}

// Every plan plans the whole app, frontend first, in one to six steps; a
// plan's max_steps is how many of them it builds (docs/plans/live-build.md).
func TestEveryPlanPlansTheWholeApp(t *testing.T) {
	for _, plan := range []plans.ID{plans.Free, plans.GoLive, plans.Pro} {
		f := newFixtureOn(t, plan)
		ctx := context.Background()
		four := map[string]any{"kind": "web_app", "title": "Bakery", "summary": "Cakes.", "markdown": "# Bakery", "steps": []any{
			map[string]any{"title": "See the cakes", "description": "The home page and the cakes."},
			map[string]any{"title": "Order a cake", "description": "An order form, saved.", "backend": true},
			map[string]any{"title": "The orders", "description": "The admin page of orders.", "backend": true},
			map[string]any{"title": "Photos", "description": "Ana uploads the cakes' photos.", "backend": true},
		}}
		text, isErr, res := toolResult(t, f.post(t, call("propose_spec", four), nil))
		if isErr || !strings.Contains(res["note"].(string), "The spec and its 4 steps are shown") {
			t.Fatalf("%s: four steps: %v %q", plan, isErr, text)
		}
		sp, err := f.st.LatestSpec(ctx, f.project.ID)
		if err != nil || len(sp.Steps) != 4 || sp.Steps[0].Backend || !sp.Steps[1].Backend || !sp.Steps[3].Backend {
			t.Fatalf("%s: spec %+v, %v", plan, sp.Steps, err)
		}
		// get_project says which need the server.
		_, _, res = toolResult(t, f.post(t, call("get_project", nil), nil))
		steps := res["spec"].(map[string]any)["steps"].([]any)
		if steps[0].(map[string]any)["backend"] != false || steps[1].(map[string]any)["backend"] != true {
			t.Fatalf("%s: get_project's steps %v", plan, steps)
		}
		if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", map[string]any{"title": "Bakery", "summary": "s", "markdown": "m"}), nil)); !isErr ||
			text != "steps is required." {
			t.Fatalf("%s: no steps: %q", plan, text)
		}
	}
}

// Step 1 is the frontend alone, but on a plan of one step, where it is all
// that is built and the app's smallest version may need to save what people
// send.
func TestStepOneNeedsTheServerOnlyOnAPlanOfOne(t *testing.T) {
	needs := map[string]any{"kind": "web_app", "title": "Bakery", "summary": "Cakes.", "markdown": "# Bakery", "steps": []any{
		map[string]any{"title": "Order a cake", "description": "The cakes and an order form, saved.", "backend": true},
		map[string]any{"title": "The orders", "description": "The admin page of orders.", "backend": true},
	}}
	for _, plan := range []plans.ID{plans.Free, plans.GoLive} {
		f := newFixtureOn(t, plan)
		if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", needs), nil)); isErr {
			t.Errorf("%s: %q", plan, text)
		}
	}
	f := newFixtureOn(t, plans.Pro)
	text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", needs), nil))
	if !isErr || text != "steps[0].backend is true, and on the customer's Pro plan step 1 is the frontend alone (backend false), "+
		"its sample content in the pages themselves, so it goes live fast. Move what needs the server to a later step, with "+
		"backend true, and send steps again." {
		t.Fatalf("step 1 on the server on Pro: %v %q", isErr, text)
	}
	if _, err := f.st.LatestSpec(context.Background(), f.project.ID); err == nil {
		t.Fatal("a refused spec was kept")
	}
}

// A spec proposed on a plan of one step, its step 1 on the server, edited
// once the plan builds several, is held to the new plan's rule.
func TestAnEditOfASpecFromAPlanOfOneStep(t *testing.T) {
	f := newFixtureOn(t, plans.Pro)
	ctx := context.Background()
	_, _ = f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Bakery", "Cakes.", "# Bakery\n\nCakes.",
		[]store.Step{{Title: "a", Description: "a", Backend: true}, {Title: "b", Description: "b"}})
	edit := map[string]any{"edits": []any{map[string]any{"find": "Cakes.", "replace": "Bread."}}}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", edit), nil))
	if !isErr || !strings.HasPrefix(text, "The spec proposed now has a step 1 that needs the server (backend true), and on the customer's Pro plan") {
		t.Fatalf("an edit keeping step 1 on the server: %v %q", isErr, text)
	}
	edit["steps"] = []any{map[string]any{"title": "See the bread", "description": "The bread."},
		map[string]any{"title": "Order bread", "description": "An order form.", "backend": true}}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", edit), nil)); isErr {
		t.Fatalf("an edit with step 1 the frontend alone: %q", text)
	}
	if sp, _ := f.st.LatestSpec(ctx, f.project.ID); len(sp.Steps) != 2 || sp.Steps[0].Backend || !sp.Steps[1].Backend || !strings.Contains(sp.Markdown, "Bread.") {
		t.Fatalf("spec %+v", sp)
	}
}

func TestAPlanOfOneDesignShowsOne(t *testing.T) {
	f := newFixtureOn(t, plans.Free)
	ctx := context.Background()
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Shops", "s", "m", nil)
	text, isErr, res := toolResult(t, f.post(t, call("propose_palettes", map[string]any{"palettes": threePalettes()}), nil))
	if isErr || !strings.HasSuffix(res["note"].(string), "and then you propose one design in it.") {
		t.Fatalf("palettes on Free: %q", text)
	}
	sunrise := store.Palette{Name: "Sunrise", Mood: "warm", Colors: store.PaletteColors{Background: "#fff8f0", Surface: "#ffffff",
		Text: "#2b1d14", Muted: "#7a6a5d", Primary: "#c2410c", Accent: "#0f766e"}, Fonts: store.Fonts{Heading: "Fraunces", Body: "Inter"}}
	chooses(t, f, sp.ID, sunrise)
	design := func(name string) map[string]any {
		return map[string]any{"name": name, "idea": "Search first: one big box that finds any cake.", "html": goodDesign}
	}
	text, isErr, res = toolResult(t, f.post(t, call("propose_design", design("Search first")), nil))
	if isErr || res["designs_shown"] != 1.0 || res["note"] != "The design is shown to the customer, with a Build with this design "+
		"button: their Free plan shows one design a palette. End your turn now: the build starts when they choose it." {
		t.Fatalf("the one design: %v %q %v", isErr, text, res)
	}
	text, isErr, _ = toolResult(t, f.post(t, call("propose_design", design("Cards")), nil))
	if !isErr || text != "The customer has a design in the palette Sunrise already, and a second is not taken: their Free plan "+
		"shows one design a palette. End your turn: they build with it, or tell you what to change, or choose another palette." {
		t.Fatalf("a second on Free: %v %q", isErr, text)
	}
	// Another palette chosen: one more.
	harbour := sunrise
	harbour.Name, harbour.Colors.Background = "Harbour", "#0b1220"
	chooses(t, f, sp.ID, harbour)
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_design", design("Dark")), nil)); isErr {
		t.Fatalf("after another choice: %q", text)
	}
}

// The plan read is the plan now: one that ended reads as Free.
func TestAPlanThatEndedIsHeldToFree(t *testing.T) {
	f := newFixtureOn(t, plans.Free)
	ctx := context.Background()
	past := time.Now().Add(-time.Hour)
	if _, _, err := f.st.SetPlan(ctx, f.project.UserID, plans.Pro, &past, time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, _, res := toolResult(t, f.post(t, call("get_project", nil), nil))
	if res["plan"].(map[string]any)["id"] != "free" {
		t.Fatalf("plan %v", res["plan"])
	}
}
