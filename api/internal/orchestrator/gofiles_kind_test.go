package orchestrator

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// kindSpec is a spec of the kind, with a palette and a design, as Build with
// this design commits it.
func kindSpec(kind store.SpecKind) store.Spec {
	pal := store.Palette{Name: "Warm crust", Mood: "Fresh bread in the morning.",
		Colors: store.PaletteColors{Background: "#fbf7f2", Surface: "#f3ece3", Text: "#2b1d12", Muted: "#6b5a4b",
			Primary: "#9a3412", Accent: "#d97706"},
		Fonts: store.Fonts{Heading: "Young Serif", Body: "Work Sans"}}
	return store.Spec{Kind: kind, Title: "Crumb & Co.", Summary: "The bakery on one page.",
		Markdown: "# Crumb & Co.\n\n## Overview\nA bakery in Pune.\n\n## Users\n- **Neighbours**: find the bakery and call.\n",
		Steps:    []store.Step{{Title: "The page", Description: "The home page and its sections."}},
		Palette:  &pal,
		Design:   &store.ChosenDesign{DesignCard: store.DesignCard{Name: "Classic hero", Idea: "The bread first, then the story.", Palette: pal}}}
}

// A landing page's DESIGN.md says Persuade and names landing-page-design,
// and where the skill gives way to the owner's choices; a web app's says
// Operate and names Impeccable, as before.
func TestDESIGNmdFollowsTheKind(t *testing.T) {
	landing := goFiles(kindSpec(store.SpecLandingPage))
	design := string(landing["DESIGN.md"])
	for _, want := range []string{
		"Surface mode (Impeccable's word for it): **Persuade**", "This is a landing page (SPEC.md's Kind)",
		"## Skills\n\nRead .rak/skills/frontend-design/SKILL.md, then .rak/skills/landing-page-design/SKILL.md",
		"Impeccable's skill is not this page's; its detector still runs",
		"they replace the skill's font list (B1), its dark backgrounds (B4) and its hero heading's gradient (B5)",
		"never invent it, and never show a placeholder", "There is no Tailwind", "IntersectionObserver",
		"never a link to a page that does not exist", "It shows the top of the page: build the sections below it",
		"- Do give the page one primary action, the same at its top and its bottom.",
		// What every DESIGN.md says.
		"The home screen follows design/home.html", "Take every colour from them", "- Don't change theme.css's values",
	} {
		if !strings.Contains(design, want) {
			t.Errorf("a landing page's DESIGN.md does not say %q:\n%s", want, design)
		}
	}
	for _, banned := range []string{"**Operate**", ".rak/skills/impeccable/SKILL.md", "craft-floor"} {
		if strings.Contains(design, banned) {
			t.Errorf("a landing page's DESIGN.md says %q", banned)
		}
	}

	for _, kind := range []store.SpecKind{store.SpecWebApp, ""} {
		design := string(goFiles(kindSpec(kind))["DESIGN.md"])
		for _, want := range []string{
			"Surface mode (Impeccable): **Operate** for every screen",
			"## Skills\n\nRead .rak/skills/frontend-design/SKILL.md, then .rak/skills/impeccable/SKILL.md and its reference/craft-floor.md",
		} {
			if !strings.Contains(design, want) {
				t.Errorf("a web app's DESIGN.md (kind %q) does not say %q:\n%s", kind, want, design)
			}
		}
		for _, banned := range []string{"Persuade**", "landing-page-design", "one primary action"} {
			if strings.Contains(design, banned) {
				t.Errorf("a web app's DESIGN.md (kind %q) says %q", kind, banned)
			}
		}
	}
}

// SPEC.md says its kind, between the spec and its steps, so a build with no
// DESIGN.md (no palette chosen) knows it too; a spec from before kinds says
// it is a web app.
func TestSPECmdSaysItsKind(t *testing.T) {
	sp := kindSpec(store.SpecLandingPage)
	spec := string(goFiles(sp)["SPEC.md"])
	if !strings.HasPrefix(spec, strings.TrimSpace(sp.Markdown)+"\n\n## Kind\n\nA landing page: one page, the home page,") ||
		!strings.Contains(spec, ".rak/skills/landing-page-design/SKILL.md") ||
		!strings.Contains(spec, "keep what visitors send.\n\n## Steps\n") {
		t.Errorf("a landing page's SPEC.md:\n%s", spec)
	}
	sp.Kind, sp.Steps = "", nil
	if spec := specFile(sp); spec != strings.TrimSpace(sp.Markdown)+"\n\n## Kind\n\nA web app: people come to it to get something "+
		"done (find, order, book, sign in, look something up) on the pages Pages lists. It is designed with Impeccable "+
		"(.rak/skills/impeccable/SKILL.md).\n" {
		t.Errorf("an old spec's SPEC.md:\n%s", spec)
	}
}
