package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// sunrisePalette is the palette the live app of the redesign tests was
// built in.
var sunrisePalette = store.Palette{Name: "Sunrise", Mood: "warm", Colors: store.PaletteColors{Background: "#fff8f0", Surface: "#ffffff",
	Text: "#2b1d14", Muted: "#7a6a5d", Primary: "#c2410c", Accent: "#0f766e"}, Fonts: store.Fonts{Heading: "Fraunces", Body: "Inter"}}

// liveWithDesign is f's project live, built from a spec in sunrisePalette
// with a design chosen.
func liveWithDesign(t *testing.T, f *fixture) store.Spec {
	t.Helper()
	ctx := context.Background()
	sp, err := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Shops", "s", "m", nil)
	if err != nil {
		t.Fatal(err)
	}
	chooses(t, f, sp.ID, sunrisePalette)
	d := store.ChosenDesign{DesignCard: store.DesignCard{Name: "Search first", Idea: "One box.", Palette: sunrisePalette,
		HTML: goodDesign}}
	if sp, _, err = f.st.QueueDesignBuild(ctx, sp.ID, d); err != nil {
		t.Fatal(err)
	}
	f.status(t, store.ProjectLive)
	return sp
}

func redesignDesign(name string) map[string]any {
	return map[string]any{"name": name, "idea": "Big photos of the cakes, and few words.", "html": goodDesign}
}

// lastDesignID is the newest design card of f's project.
func lastDesignID(t *testing.T, f *fixture) int64 {
	t.Helper()
	msgs, _ := f.st.Messages(context.Background(), f.project.ID, 0)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Kind == store.KindDesign {
			return msgs[i].ID
		}
	}
	t.Fatal("no design card")
	return 0
}

func TestStartRedesignIsOfALiveApp(t *testing.T) {
	f := newFixture(t)
	if text, isErr, _ := toolResult(t, f.post(t, call("start_redesign", nil), nil)); !isErr || !strings.Contains(text, "A redesign is of a live app") {
		t.Fatalf("before the app is built: %v %q", isErr, text)
	}
	liveWithDesign(t, f)
	if text, isErr, _ := toolResult(t, f.post(t, call("start_redesign", map[string]any{"keep_palette": "yes"}), nil)); !isErr ||
		!strings.Contains(text, "true or false") {
		t.Fatalf("keep_palette a word: %q", text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("start_redesign", map[string]any{"palette": "x"}), nil)); !isErr ||
		!strings.Contains(text, "takes no argument palette") {
		t.Fatalf("an extra argument: %q", text)
	}
	// A live app's cards wait for a redesign.
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_palettes", map[string]any{"palettes": threePalettes()}), nil)); !isErr ||
		!strings.Contains(text, "start_redesign") {
		t.Fatalf("palettes with no redesign: %q", text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_design", redesignDesign("x")), nil)); !isErr ||
		!strings.Contains(text, "start_redesign") {
		t.Fatalf("a design with no redesign: %q", text)
	}
}

func TestARedesignFromPalettesToTheChange(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	liveWithDesign(t, f)

	text, isErr, res := toolResult(t, f.post(t, call("start_redesign", nil), nil))
	if isErr {
		t.Fatal(text)
	}
	id, _ := res["redesign_id"].(string)
	if id == "" || res["palette"] != nil || !strings.Contains(res["note"].(string), "references") ||
		!strings.Contains(res["note"].(string), "no pictures of the app's screens") {
		t.Fatalf("started %v", res)
	}
	// Its designs wait for a palette.
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_design", redesignDesign("x")), nil)); !isErr ||
		!strings.Contains(text, "has not chosen a palette") {
		t.Fatalf("a design before the palette: %q", text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_palettes", map[string]any{"palettes": threePalettes()}), nil)); isErr {
		t.Fatalf("palettes: %q", text)
	}
	// The customer chooses Harbour, as the web API keeps it.
	harbour := sunrisePalette
	harbour.Name, harbour.Colors.Background = "Harbour", "#0b1220"
	if _, err := f.st.ChooseRedesignPalette(ctx, id, harbour); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AddMessage(ctx, store.Message{ProjectID: f.project.ID, Role: store.RoleUser, Kind: store.KindChoice,
		Text: "I choose Harbour", Data: must(json.Marshal(store.ChoiceCard{MessageID: 1, Palette: harbour}))}); err != nil {
		t.Fatal(err)
	}
	// propose_change waits for the design.
	change := map[string]any{"title": "A new look", "description": "The app in Harbour, its cakes big.", "redesign_id": id}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", change), nil)); !isErr || !strings.Contains(text, "not chosen a design") {
		t.Fatalf("a change before the design: %q", text)
	}
	for i, name := range []string{"Photos", "Cards", "Menu"} {
		text, isErr, res := toolResult(t, f.post(t, call("propose_design", redesignDesign(name)), nil))
		if isErr || res["designs_shown"] != float64(i+1) {
			t.Fatalf("design %d: %q", i+1, text)
		}
		if i == 2 && (!strings.Contains(res["note"].(string), "redesign_id") || !strings.Contains(res["note"].(string), "End your turn")) {
			t.Fatalf("the last design's note: %v", res["note"])
		}
		var card store.DesignCard
		msgs, _ := f.st.Messages(ctx, f.project.ID, 0)
		if json.Unmarshal(msgs[len(msgs)-1].Data, &card); card.Palette != harbour {
			t.Fatalf("design %d is in %s", i+1, card.Palette.Name)
		}
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_design", redesignDesign("Fourth")), nil)); !isErr {
		t.Fatalf("a fourth: %q", text)
	}
	if _, err := f.st.PickRedesignDesign(ctx, id, lastDesignID(t, f)); err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"another id":  {map[string]any{"title": "A new look", "description": "d", "redesign_id": "nope"}, "names no redesign"},
		"with amends": {map[string]any{"title": "A new look", "description": "d", "redesign_id": id, "amends": "x"}, "leave amends"},
		"a bug report": {map[string]any{"title": "A new look", "description": "d", "redesign_id": id, "bug_report": "it is ugly"},
			"leave amends and bug_report out"},
		"a long id": {map[string]any{"title": "A new look", "description": "d", "redesign_id": strings.Repeat("r", 65)}, "at most 64"},
	} {
		if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", c.args), nil)); !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %v %q", name, isErr, text)
		}
	}

	text, isErr, res = toolResult(t, f.post(t, call("propose_change", change), nil))
	if isErr || !strings.Contains(res["note"].(string), "DESIGN.md") || !strings.Contains(res["note"].(string), "Menu") {
		t.Fatalf("the change: %v %q", isErr, text)
	}
	r, err := f.st.RedesignOfChange(ctx, res["change_id"].(string))
	if err != nil || r.ID != id || r.Status != store.RedesignProposed || r.Design == nil || r.Design.Name != "Menu" || r.Design.HTML == "" {
		t.Fatalf("the change's redesign: %+v %v", r, err)
	}

	// Picking again while the change is proposed is still the redesign's.
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_design", redesignDesign("Fourth")), nil)); !isErr {
		t.Fatalf("a fourth once proposed: %q", text)
	}
	// Once its change is accepted, it is being built, and no other starts.
	if _, _, err := f.st.QueueChangeBuild(ctx, res["change_id"].(string)); err != nil {
		t.Fatal(err)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("start_redesign", nil), nil)); !isErr || !strings.Contains(text, "being built") {
		t.Fatalf("a redesign while one builds: %v %q", isErr, text)
	}
}

func TestARedesignKeepsThePalette(t *testing.T) {
	f := newFixtureOn(t, plans.Free)
	liveWithDesign(t, f)
	text, isErr, res := toolResult(t, f.post(t, call("start_redesign", map[string]any{"keep_palette": true}), nil))
	if isErr {
		t.Fatal(text)
	}
	if pal, _ := res["palette"].(map[string]any); pal["name"] != "Sunrise" || !strings.Contains(res["note"].(string), "kept") {
		t.Fatalf("kept %v", res)
	}
	// The palette's designs before the redesign are not counted, and a free
	// plan shows its one design.
	text, isErr, res = toolResult(t, f.post(t, call("propose_design", redesignDesign("Photos")), nil))
	if isErr || res["designs_shown"] != float64(1) || !strings.Contains(res["note"].(string), "redesign_id") {
		t.Fatalf("the design: %q", text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_design", redesignDesign("Cards")), nil)); !isErr {
		t.Fatalf("a second on the free plan: %q", text)
	}
}

func TestARedesignOfAnAppWithNoPaletteCannotKeepIt(t *testing.T) {
	f := newFixture(t)
	f.status(t, store.ProjectLive)
	if text, isErr, _ := toolResult(t, f.post(t, call("start_redesign", map[string]any{"keep_palette": true}), nil)); !isErr ||
		!strings.Contains(text, "no palette") {
		t.Fatalf("keeping none: %v %q", isErr, text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("start_redesign", nil), nil)); isErr {
		t.Fatalf("without keeping: %q", text)
	}
}
