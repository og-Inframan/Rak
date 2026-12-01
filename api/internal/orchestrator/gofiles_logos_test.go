package orchestrator

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// DESIGN.md's Logos says each app's logo as the design round settled it,
// one line an app, the main app's first, and names an app it settled none
// for; a spec of no logos asks the builder for one of each, each its own.
func TestDESIGNmdSaysEachAppsLogo(t *testing.T) {
	sp := kindSpec(store.SpecWebApp)
	sp.Apps = []store.App{{Name: "partner", Title: "Partner app"}, {Name: "rider", Title: "Rider app"}}
	sp.Logos = []store.AppLogo{
		{App: "", Idea: "A shopping bag | with a leaf", Background: "#136c3a", Foreground: "#fbf3e4"},
		{App: "partner", Idea: "A scooter with a parcel", Background: "#1f2a44", Foreground: "#f2a516"},
	}
	design := string(goFiles(sp)["DESIGN.md"])
	for _, want := range []string{
		"## Logos\n\nEach app has a logo of its own, never another app's",
		"then run `sh .rak/icons.sh` (.rak/guide.md's Icons)",
		"| main (the main app) | frontend/logos/main.svg | A shopping bag / with a leaf | `#136c3a` | `#fbf3e4` |",
		"| partner (Partner app) | frontend/logos/partner.svg | A scooter with a parcel | `#1f2a44` | `#f2a516` |",
		"never letters or words. rider has none here: give it a mark and a colour of its own.",
		"- Do give each app its own logo, in its own colour, as Logos says",
	} {
		if !strings.Contains(design, want) {
			t.Errorf("DESIGN.md does not say %q:\n%s", want, design)
		}
	}
	if strings.Index(design, "## Logos") > strings.Index(design, "## Do's and Don'ts") {
		t.Error("Logos is not before the Do's and Don'ts")
	}

	sp.Logos = nil
	design = string(goFiles(sp)["DESIGN.md"])
	if !strings.Contains(design, "The owner settled none with the plan: give each app a mark for what its people do there, in a colour of its own") ||
		strings.Contains(design, "| App |") {
		t.Errorf("DESIGN.md of no logos:\n%s", design)
	}
}
