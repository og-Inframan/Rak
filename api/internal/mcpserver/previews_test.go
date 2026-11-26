package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

var sunrise = store.Palette{Name: "Sunrise", Mood: "warm", Colors: store.PaletteColors{Background: "#fff8f0", Surface: "#ffffff",
	Text: "#2b1d14", Muted: "#7a6a5d", Primary: "#c2410c", Accent: "#0f766e"}, Fonts: store.Fonts{Heading: "Fraunces", Body: "Inter"}}

// previewFixture is a Free project whose spec, of two steps, has Sunrise
// chosen, and its Pro preview's conversation, preview-1.
func previewFixture(t *testing.T) (*fixture, store.Spec, store.ProPreview) {
	t.Helper()
	f := newFixtureOn(t, plans.Free)
	ctx := context.Background()
	sp := must(f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Ana's Bakery", "Cakes, ordered online.",
		"# Ana's Bakery\n\n## Pages\n### Home (`/`)\n- **Shows:** the cakes.\n",
		[]store.Step{{Title: "See the cakes", Description: "The home page."}, {Title: "Order a cake", Description: "An order form.", Backend: true}}))
	chooses(t, f, sp.ID, sunrise)
	pv, claim, err := f.st.ClaimProPreview(ctx, store.ProPreview{ProjectID: f.project.ID, SpecID: sp.ID, Palette: sunrise,
		Wanted: store.PreviewDesigns}, 100)
	if err != nil || claim != store.PreviewMade {
		t.Fatalf("claim %s, %v", claim, err)
	}
	if err := f.st.SetProPreviewConversation(ctx, pv.ID, "preview-1"); err != nil {
		t.Fatal(err)
	}
	return f, sp, pv
}

func asPreview() map[string]string { return map[string]string{ConversationHeader: "preview-1"} }

func designArg(name string) map[string]any {
	return map[string]any{"name": name, "idea": name + ": the cakes, the way Pro would show them.", "html": goodDesign}
}

// A preview's conversation is told what to make, and the spec in full: its
// planner did not write it.
func TestAPreviewsGetProjectSaysWhatToMake(t *testing.T) {
	f, _, _ := previewFixture(t)
	text, isErr, res := toolResult(t, f.post(t, call("get_project", nil), asPreview()))
	if isErr {
		t.Fatalf("get_project: %q", text)
	}
	pv := res["preview"].(map[string]any)
	if pv["designs"] != 2.0 || pv["designs_left"] != 2.0 || len(pv["kept"].([]any)) != 0 ||
		pv["palette"].(map[string]any)["name"] != "Sunrise" ||
		!strings.Contains(pv["note"].(string), "call propose_design twice") {
		t.Fatalf("preview %v", pv)
	}
	spec := res["spec"].(map[string]any)
	if spec["title"] != "Ana's Bakery" || !strings.Contains(spec["markdown"].(string), "the cakes") || len(spec["steps"].([]any)) != 2 {
		t.Fatalf("spec %v", spec)
	}
	// No plan: the preview says what to make, not the customer's plan.
	if _, ok := res["plan"]; ok {
		t.Fatalf("a preview's get_project says a plan: %v", res["plan"])
	}
}

// A preview's designs are kept as the preview's, locked (Preview pro), two
// at most, never as the customer's cards; and the customer's own planner
// still makes the one design their plan shows.
func TestAPreviewsDesignsAreKeptLockedAndNotCounted(t *testing.T) {
	f, _, pv := previewFixture(t)
	ctx := context.Background()
	text, isErr, res := toolResult(t, f.post(t, call("propose_design", designArg("Gallery first")), asPreview()))
	if isErr || res["designs_kept"] != 1.0 || !strings.Contains(res["note"].(string), "Make the next one now") {
		t.Fatalf("the first: %v %q", isErr, text)
	}
	text, isErr, res = toolResult(t, f.post(t, call("propose_design", designArg("Order first")), asPreview()))
	if isErr || res["designs_kept"] != 2.0 || !strings.HasPrefix(res["note"].(string), "Both of Pro's designs are kept") {
		t.Fatalf("the second: %v %q", isErr, text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_design", designArg("List first")), asPreview())); !isErr || text != PreviewWhole {
		t.Fatalf("a third: %v %q", isErr, text)
	}
	got := must(f.st.ProPreviewOf(ctx, f.project.ID))
	if got.ID != pv.ID || got.Status != store.PreviewReady || len(got.Designs) != 2 {
		t.Fatalf("the preview %+v", got)
	}
	for _, d := range got.Designs {
		if d.Preview != store.PreviewPro || d.Palette != sunrise || !d.HasHTML {
			t.Fatalf("a preview's design %+v", d)
		}
	}
	// None is a message of the project's.
	for _, m := range must(f.st.Messages(ctx, f.project.ID, 0)) {
		if m.Kind == store.KindDesign {
			t.Fatalf("a preview's design is a message: %+v", m)
		}
	}
	// The customer's conversation makes its one design, and no second.
	if text, isErr, res := toolResult(t, f.post(t, call("propose_design", designArg("Search first")), nil)); isErr || res["designs_shown"] != 1.0 {
		t.Fatalf("the customer's one design: %v %q", isErr, text)
	}
	if _, isErr, _ := toolResult(t, f.post(t, call("propose_design", designArg("Cards")), nil)); !isErr {
		t.Fatal("a second design on Free")
	}
	// The preview's get_project names the designs kept.
	_, _, res = toolResult(t, f.post(t, call("get_project", nil), asPreview()))
	if p := res["preview"].(map[string]any); p["designs_left"] != 0.0 || len(p["kept"].([]any)) != 2 || p["note"] != PreviewWhole {
		t.Fatalf("a whole preview's get_project %v", p)
	}
}

// A design a preview is sent is checked as any design is.
func TestAPreviewsDesignIsCheckedAsAnyDesign(t *testing.T) {
	f, _, _ := previewFixture(t)
	bad := designArg("Scripted")
	bad["html"] = "<!doctype html><html><body><script>alert(1)</script></body></html>"
	if _, isErr, _ := toolResult(t, f.post(t, call("propose_design", bad), asPreview())); !isErr {
		t.Fatal("a design with a script was kept")
	}
	if _, isErr, _ := toolResult(t, f.post(t, call("propose_design", map[string]any{"name": "x", "idea": "y", "html": goodDesign, "extra": 1}), asPreview())); !isErr {
		t.Fatal("an argument it does not take")
	}
	if got := must(f.st.ProPreviewOf(context.Background(), f.project.ID)); len(got.Designs) != 0 {
		t.Fatalf("kept %+v", got.Designs)
	}
}

// designOfLength is goodDesign padded to n characters, still a design the
// checks keep.
func designOfLength(t *testing.T, n int) string {
	t.Helper()
	pad := n - len(goodDesign) - len("<p></p>")
	if pad < 0 {
		t.Fatalf("%d is shorter than the design", n)
	}
	page := strings.Replace(goodDesign, "<main>", "<main><p>"+strings.Repeat("a", pad)+"</p>", 1)
	if len(page) != n {
		t.Fatalf("padded to %d, not %d", len(page), n)
	}
	return page
}

// A preview's design is held to 15,000 characters of HTML, the refusal
// saying so and to make it shorter; a customer's design still takes up to
// 30,000.
func TestAPreviewsDesignIsHeldToFifteenThousandCharacters(t *testing.T) {
	f, _, _ := previewFixture(t)
	ctx := context.Background()
	long := designArg("Long")
	long["html"] = designOfLength(t, store.MaxPreviewDesignHTML+1)
	text, isErr, _ := toolResult(t, f.post(t, call("propose_design", long), asPreview()))
	if !isErr || text != PreviewTooLong(store.MaxPreviewDesignHTML+1) ||
		!strings.Contains(text, "at most 15,000 characters of HTML; this one is 15,001") || !strings.Contains(text, "Make it shorter") {
		t.Fatalf("a preview's design past 15,000: %v %q", isErr, text)
	}
	if got := must(f.st.ProPreviewOf(ctx, f.project.ID)); len(got.Designs) != 0 {
		t.Fatalf("kept %+v", got.Designs)
	}
	whole := designArg("Just right")
	whole["html"] = designOfLength(t, store.MaxPreviewDesignHTML)
	if text, isErr, res := toolResult(t, f.post(t, call("propose_design", whole), asPreview())); isErr || res["designs_kept"] != 1.0 {
		t.Fatalf("a preview's design of 15,000: %v %q", isErr, text)
	}
	// get_project says the limit too.
	_, _, res := toolResult(t, f.post(t, call("get_project", nil), asPreview()))
	if note := res["preview"].(map[string]any)["note"].(string); !strings.Contains(note, "at most 15,000 characters of HTML") ||
		!strings.Contains(note, "search for nothing") {
		t.Fatalf("the note %q", note)
	}

	// The customer's own design of 25,000 is kept: theirs is held to 30,000.
	own := designArg("Search first")
	own["html"] = designOfLength(t, 25000)
	if text, isErr, res := toolResult(t, f.post(t, call("propose_design", own), nil)); isErr || res["designs_shown"] != 1.0 {
		t.Fatalf("the customer's design of 25,000: %v %q", isErr, text)
	}
	if MaxDesignHTML != 30000 || store.MaxPreviewDesignHTML != 15000 {
		t.Fatalf("the limits are %d and %d", MaxDesignHTML, store.MaxPreviewDesignHTML)
	}
}

// Every tool but get_project and propose_design is refused in a preview's
// conversation: it asks nothing and proposes nothing.
func TestAPreviewsConversationIsRefusedEveryOtherTool(t *testing.T) {
	f, _, _ := previewFixture(t)
	for _, c := range []struct {
		name string
		args any
	}{
		{"ask_questions", map[string]any{"questions": []any{map[string]any{"id": "who", "text": "Who?",
			"options": []any{map[string]any{"label": "A"}, map[string]any{"label": "B"}}}}}},
		{"propose_spec", map[string]any{"kind": "web_app", "title": "x", "summary": "y", "markdown": "z"}},
		{"propose_palettes", map[string]any{"palettes": threePalettes()}},
		{"propose_change", map[string]any{"description": "Make it blue."}},
		{"get_build_status", nil},
	} {
		text, isErr, _ := toolResult(t, f.post(t, call(c.name, c.args), asPreview()))
		if !isErr || text != PreviewOnly {
			t.Errorf("%s in a preview's conversation: %v %q", c.name, isErr, text)
		}
	}
	if sp, _ := f.st.LatestSpec(context.Background(), f.project.ID); sp.Title != "Ana's Bakery" {
		t.Fatalf("the spec was changed: %+v", sp)
	}
}
