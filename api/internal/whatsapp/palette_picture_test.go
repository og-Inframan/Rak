package whatsapp

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/planner"
	"github.com/og-inframan/rak/api/internal/store"
)

// A palette is sent as a picture of its colours, with its button, and never
// as a link to RAK's web page.
func TestPalettesAreSentAsPictures(t *testing.T) {
	shooter := newFakeShots(t)
	r := newRig(t, withShots(shooter))
	r.say(rosie, "hi")

	var projectID string
	var palettes store.Message
	r.pl.then(func(conv, _ string, emit func(planner.Event)) error {
		projectID = r.projectOf(conv).ID
		if _, err := r.st.ProposeSpec(context.Background(), projectID, store.SpecWebApp, "Rosie's Cakes", "Order a cake.", "# Rosie's Cakes",
			[]store.Step{{Title: "Browse cakes", Description: "The menu."}}); err != nil {
			return err
		}
		palettes = r.card(projectID, store.KindPalettes, "Proposed 2 palettes", store.PalettesCard{Palettes: []store.Palette{harbour, bakehouse}})
		emit(planner.Event{Kind: "text", Delta: "Two looks for your bakery."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	sent := r.say(rosie, "I want an app for my bakery in Pune")
	pics := pictures(sent)
	if len(pics) != 2 {
		t.Fatalf("%d palettes as pictures:\n%s", len(pics), bodies(sent))
	}
	for i, pal := range []store.Palette{harbour, bakehouse} {
		in := pics[i].Interactive
		if in.Type != "button" || len(in.Action.Buttons) != 1 || in.Action.Buttons[0].Reply.Title != "Use these colours" {
			t.Fatalf("palette %d: %+v", i, in)
		}
		if id := in.Action.Buttons[0].Reply.ID; id != fmt.Sprintf("pal:%s:%d:%d", projectID, palettes.ID, i) {
			t.Fatalf("palette %d picks %q", i, id)
		}
		if want := "*" + pal.Name + "*\n" + pal.Mood; in.Body.Text != want {
			t.Fatalf("palette %d says %q", i, in.Body.Text)
		}
		if !strings.HasPrefix(in.Header.Image.Link, publicURL+PalettePath) {
			t.Fatalf("palette %d's picture at %s", i, in.Header.Image.Link)
		}
		status, kind, body := r.fetch(in.Header.Image.Link)
		if status != 200 || kind != "image/jpeg" || !bytes.Equal(body, shooter.jpeg) {
			t.Fatalf("palette %d's picture: %d %s", i, status, kind)
		}
	}
	// Each picture is of its own palette, its colours on it, each once.
	pages := shooter.taken()
	if len(pages) != 2 {
		t.Fatalf("%d pictures taken", len(pages))
	}
	for _, pal := range []store.Palette{harbour, bakehouse} {
		n := 0
		for _, page := range pages {
			if strings.Contains(page, "<h1>"+pal.Name+"</h1>") {
				n++
				if !strings.Contains(page, strings.ToLower(pal.Colors.Primary)) || !strings.Contains(page, strings.ToLower(pal.Colors.Background)) {
					t.Fatalf("%s's page lacks its colours", pal.Name)
				}
			}
		}
		if n != 1 {
			t.Fatalf("%s pictured %d times", pal.Name, n)
		}
	}
	mustSay(t, sent, "Tap *Use these colours* under the one you like, or tell me what to change.")
	// No palette's message is a link to the web (the plan's own message
	// links the whole plan, apart).
	for _, m := range sent {
		if b := m.Body(); strings.Contains(b, "colours") || strings.Contains(b, harbour.Name) || strings.Contains(b, bakehouse.Name) {
			if strings.Contains(b, SignInPage) || strings.Contains(b, "/projects/") {
				t.Fatalf("a palette's message links to the web: %q", b)
			}
		}
	}

	// A design's token is no palette's, nor a palette's a design's.
	design, _ := ShotToken(shotSecret, projectID, palettes.ID, time.Now().Add(time.Hour))
	if status, _, _ := r.fetch(publicURL + PalettePath + design + ".jpg"); status != 404 {
		t.Fatalf("a design's token at a palette's address: %d", status)
	}
	pal, _ := PaletteToken(shotSecret, projectID, palettes.ID, 0, time.Now().Add(time.Hour))
	if status, _, _ := r.fetch(publicURL + ShotPath + pal + ".jpg"); status != 404 {
		t.Fatalf("a palette's token at a design's address: %d", status)
	}
	// A palette the card does not have is no picture.
	none, _ := PaletteToken(shotSecret, projectID, palettes.ID, 5, time.Now().Add(time.Hour))
	if status, _, _ := r.fetch(publicURL + PalettePath + none + ".jpg"); status != 404 {
		t.Fatalf("a sixth palette of two: %d", status)
	}
	// Tapping one picks it, as before.
	r.pl.then(func(_, _ string, emit func(planner.Event)) error {
		emit(planner.Event{Kind: "text", Delta: "Bakehouse it is."})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	mustSay(t, r.tap(rosie, pics[1].Interactive.Action.Buttons[0].Reply.ID, "Use these colours"), "Bakehouse it is.")
}

// Where no picture can be taken, the palettes are sent in words with their
// colours, a button each, still with no link to the web.
func TestPalettesAreSentInWordsWhereNoPictureIsTaken(t *testing.T) {
	shooter := newFakeShots(t)
	shooter.down = true
	r := newRig(t, withShots(shooter))
	r.say(rosie, "hi")
	r.pl.then(func(conv, _ string, emit func(planner.Event)) error {
		r.card(r.projectOf(conv).ID, store.KindPalettes, "Proposed 2 palettes", store.PalettesCard{Palettes: []store.Palette{harbour, bakehouse}})
		emit(planner.Event{Kind: "done"})
		return nil
	})
	sent := r.say(rosie, "I want an app for my bakery in Pune")
	if len(pictures(sent)) != 0 {
		t.Fatal("pictures where none was taken")
	}
	mustSay(t, sent, "🎨 Pick the colours you like:", "*Harbour*: Calm blues",
		"Main "+strings.ToLower(harbour.Colors.Primary))
	buttonOf(t, sent, "pal:")
	if all := bodies(sent); strings.Contains(all, SignInPage) || strings.Contains(all, "/projects/") {
		t.Fatalf("a link to the web:\n%s", all)
	}
}

// The page a palette is drawn from: its colours, its fonts asked of Google
// Fonts, and nothing of its words read as HTML.
func TestThePalettesPage(t *testing.T) {
	page := PalettePage(store.Palette{
		Name: `Night <b>& "Day"</b>`, Mood: "Dark <script>x</script>",
		Colors: store.PaletteColors{Background: "#101820", Surface: "#1C2833", Text: "#F2F2F2", Muted: "#9AA5B1", Primary: "#F2AA4C", Accent: "red; x:y"},
		Fonts:  store.Fonts{Heading: "Playfair Display", Body: "Inter\"><script>"},
	})
	for _, want := range []string{"#101820", "#f2aa4c", "family=Playfair+Display", "&lt;b&gt;&amp; &#34;Day&#34;&lt;/b&gt;", "Dark &lt;script&gt;"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, bad := range []string{"<script>", "red; x:y", "Inter\""} {
		if strings.Contains(page, bad) {
			t.Errorf("the page has %q", bad)
		}
	}
	if onColor("#f2aa4c") != "#141414" || onColor("#101820") != "#ffffff" {
		t.Fatalf("on colours %s %s", onColor("#f2aa4c"), onColor("#101820"))
	}
}
