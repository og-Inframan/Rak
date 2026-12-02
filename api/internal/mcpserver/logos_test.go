package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// logo is one of propose_logos' logos.
func logo(app, idea, background, foreground string) map[string]any {
	return map[string]any{"app": app, "idea": idea, "background": background, "foreground": foreground}
}

var leaf = store.Palette{Name: "Leaf", Mood: "Fresh", Colors: store.PaletteColors{Background: "#fbf8f1", Surface: "#ffffff",
	Text: "#1c1917", Muted: "#57534e", Primary: "#136c3a", Accent: "#f2a516"}, Fonts: store.Fonts{Heading: "Baloo 2", Body: "Hind"}}

// Each app gets a logo of its own in the design round: one of each of the
// spec's apps and the main app, each its own idea and colour, its mark
// readable on its colour; kept with the spec, shown by get_project, and
// carried with the look when the spec changes but its look does not.
func TestProposeLogos(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	propose := func(logos ...any) (string, bool, map[string]any) {
		t.Helper()
		return toolResult(t, f.post(t, call("propose_logos", map[string]any{"logos": logos}), nil))
	}
	main := logo("main", "A shopping bag with a leaf", "#136c3a", "#fbf3e4")
	partner := logo("partner", "A scooter with a parcel", "#1f2a44", "#f2a516")
	if text, isErr, _ := propose(main); !isErr || !strings.Contains(text, "no spec yet") {
		t.Fatalf("with no spec: %q", text)
	}
	sp := must(f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Shops", "s", "m", nil))
	must(f.st.SetSpecApps(ctx, sp.ID, []store.App{{Name: "partner", Title: "Partner app", For: "Shopkeepers and riders."}}))
	if text, isErr, _ := propose(main, partner); !isErr || !strings.Contains(text, "has not chosen a palette yet") {
		t.Fatalf("before a palette: %q", text)
	}
	chooses(t, f, sp.ID, leaf)

	for _, c := range []struct {
		logos []any
		says  string
	}{
		{[]any{main}, "logos has no logo of partner (Partner app): give every app one of its own."},
		{[]any{main, partner, logo("rider", "A bike", "#000000", "#ffffff")}, `logos[2].app is "rider", which is none of this project's apps: main (the main app), partner (Partner app).`},
		{[]any{main, main}, `logos[1].app is "main", whose logo is given already`},
		{[]any{main, logo("partner", "A scooter", "#1f2a44", "#26324f")}, "logos[1]: its mark #26324f on its colour #1f2a44 is"},
		{[]any{main, logo("partner", "A scooter", "#147040", "#ffffff")}, "main and partner have one colour (#136c3a and #147040)"},
		{[]any{main, logo("partner", "a shopping bag with a LEAF", "#1f2a44", "#f2a516")}, "main and partner have one idea"},
		{[]any{main, logo("partner", "A scooter", "navy", "#ffffff")}, `logos[1].background is a colour written #rrggbb`},
		{[]any{main, map[string]any{"app": "partner", "idea": "x", "background": "#1f2a44", "foreground": "#ffffff", "letter": "P"}}, "logos[1] takes no field letter"},
	} {
		if text, isErr, _ := propose(c.logos...); !isErr || !strings.Contains(text, c.says) {
			t.Errorf("logos %v: %q, not %q", c.logos, text, c.says)
		}
	}
	if got := must(f.st.LatestSpec(ctx, f.project.ID)); len(got.Logos) != 0 {
		t.Fatalf("a refusal kept %+v", got.Logos)
	}

	text, isErr, res := propose(logo("PARTNER", " A scooter with a parcel ", "#1F2A44", "#F2A516"), main)
	if isErr || !strings.Contains(res["note"].(string), "the builder draws it") {
		t.Fatalf("propose_logos: %q", text)
	}
	got := must(f.st.LatestSpec(ctx, f.project.ID))
	want := []store.AppLogo{
		{App: "", Idea: "A shopping bag with a leaf", Background: "#136c3a", Foreground: "#fbf3e4"},
		{App: "partner", Idea: "A scooter with a parcel", Background: "#1f2a44", Foreground: "#f2a516"},
	}
	if len(got.Logos) != 2 || got.Logos[0] != want[0] || got.Logos[1] != want[1] {
		t.Fatalf("kept %+v", got.Logos)
	}
	_, _, view := toolResult(t, f.post(t, call("get_project", map[string]any{}), nil))
	logos := view["spec"].(map[string]any)["logos"].([]any)
	if len(logos) != 2 || logos[0].(map[string]any)["app"] != "main" || logos[1].(map[string]any)["background"] != "#1f2a44" {
		t.Fatalf("get_project's logos: %v", logos)
	}

	// A spec changed with its look kept keeps them; an app it drops leaves
	// its logo behind.
	text, isErr, _ = toolResult(t, f.post(t, call("propose_spec", map[string]any{
		"edits": []any{map[string]any{"find": "m", "replace": "m2"}}, "keep_look": true, "apps": []any{},
	}), nil))
	if isErr {
		t.Fatal(text)
	}
	if kept := must(f.st.LatestSpec(ctx, f.project.ID)); len(kept.Logos) != 1 || kept.Logos[0] != want[0] {
		t.Fatalf("the logos with the look kept: %+v", kept.Logos)
	}
}

// A project of one app gives its main app a logo of its own.
func TestProposeLogosOfOneApp(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	sp := must(f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Cakes", "s", "m", nil))
	chooses(t, f, sp.ID, leaf)
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_logos", map[string]any{"logos": []any{
		logo("main", "A cake with one candle", "#7a1f3d", "#fde7ef")}}), nil)); isErr {
		t.Fatal(text)
	}
	if got := must(f.st.LatestSpec(ctx, f.project.ID)); len(got.Logos) != 1 || got.Logos[0].App != "" || got.Logos[0].Background != "#7a1f3d" {
		t.Fatalf("kept %+v", got.Logos)
	}
}
