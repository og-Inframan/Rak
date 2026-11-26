package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// The sixteen briefs the evals run, one of them a landing page.
var wantBriefs = []string{
	"bakery", "car-wash", "cleaning-service", "clinic", "dentist", "florist", "food-truck", "gym",
	"pet-groomer", "photographer", "print-shop", "real-estate", "restaurant", "salon", "tutor", "yoga-studio",
}

// The briefs that are landing pages; every other is a web app.
var wantLandingPages = map[string]bool{"photographer": true}

func TestEveryBriefIsASpecThePlannerWouldPropose(t *testing.T) {
	briefs, problems, err := LoadBriefs("briefs")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, b := range briefs {
		names = append(names, b.Name)
		if b.Title == "" || b.Summary == "" {
			t.Errorf("%s has no title or summary", b.Name)
		}
	}
	if !reflect.DeepEqual(names, wantBriefs) {
		t.Errorf("the briefs are %v, not %v", names, wantBriefs)
	}
	for _, b := range briefs {
		want := store.SpecWebApp
		if wantLandingPages[b.Name] {
			want = store.SpecLandingPage
		}
		if b.Kind != want {
			t.Errorf("%s is of kind %q, not %q", b.Name, b.Kind, want)
		}
		// A landing page is the home page alone.
		if b.Kind == store.SpecLandingPage {
			if pages := subsections(b.Sections["Pages"]); len(pages) != 1 || !strings.Contains(pages[0].heading, "(`/`)") {
				t.Errorf("%s is a landing page of %d pages", b.Name, len(pages))
			}
		}
	}
	for name, p := range problems {
		for _, problem := range p {
			t.Errorf("%s: %s", name, problem)
		}
	}
}

// The planner's instructions define the spec's structure, and the builder's
// prompt reads it: both say the sections the evals hold briefs to.
func TestThePlannerAndTheBuilderAgreeOnTheSpec(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "planner", "AGENT.md"))
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile("(?s)```markdown\n(.*?)```").FindStringSubmatch(string(raw))
	if block == nil {
		t.Fatal("rak/planner/AGENT.md shows no spec in a ```markdown block")
	}
	var sections []string
	for _, line := range strings.Split(block[1], "\n") {
		if strings.HasPrefix(line, "## ") {
			sections = append(sections, strings.TrimPrefix(line, "## "))
		}
	}
	if !reflect.DeepEqual(sections, Sections) {
		t.Errorf("the planner's spec has the sections %q; the evals hold briefs to %q", sections, Sections)
	}
	for _, want := range []string{"rak_ask_questions", "rak_propose_spec", "rak_propose_palettes", "rak_propose_design",
		"rak_get_project", "rak_get_build_status", "rak_propose_change", "**Build with this design**"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the planner's instructions do not say %s", want)
		}
	}

	tmpl, err := os.ReadFile(filepath.Join("..", "api", "internal", "template", "files", "inframan.yaml.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	// The prompt's words, as one line (it is wrapped in the file).
	prompt := strings.Join(strings.Fields(string(tmpl)), " ")
	for _, s := range append(append([]string{}, Sections...), "Steps") {
		if !strings.Contains(prompt, s) {
			t.Errorf("the builder's prompt does not name the spec's section %q", s)
		}
	}
}

// The staff can sign in to the admin page by Google or a phone code, in place
// of a PIN.
func TestABriefWhoseStaffSignInIsTaken(t *testing.T) {
	good, err := os.ReadFile(filepath.Join("briefs", "bakery", "SPEC.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, staff := range []string{
		"Staff: Asha — asha.bakes@gmail.com (owner)",
		"Staff: Ravi — +91 98765 43210",
		"Staff:\n- Asha — asha.bakes@gmail.com (owner)\n- Ravi — +91 98765 43210",
	} {
		spec := strings.Replace(string(good), "PIN: 284619", "Access: Sign-in\n"+staff, 1)
		if _, p := ParseBrief("bakery", spec); len(p) > 0 {
			t.Errorf("a brief whose staff sign in (%q) was refused: %v", staff, p)
		}
	}
}

func TestABriefThatIsNoSpecIsRefused(t *testing.T) {
	_, problems := ParseBrief("Bad Name", "Bakery\n\n## Overview\nToo short.\n\n## Pages\n### Home\nno lines\n")
	got := strings.Join(problems, "\n")
	for _, want := range []string{
		"not a short lower-case name",
		"first line is not the app's name",
		"its sections are",
		`its section "Data" is empty`,
		"does not give its Time zone",
		`is not "### Name (`,
		"it has no page",
		"neither a PIN",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("a bad brief's problems do not say %q:\n%s", want, got)
		}
	}

	good, err := os.ReadFile(filepath.Join("briefs", "bakery", "SPEC.md"))
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(string) string{
		"no home page": func(s string) string { return strings.Replace(s, "### Home (`/`)", "### Home (`/home`)", 1) },
		"admin in Pages": func(s string) string {
			return strings.Replace(s, "### Find my order (`/find`)", "### Admin (`/admin`)", 1)
		},
		"a short PIN":   func(s string) string { return strings.Replace(s, "PIN: 284619", "PIN: 1234", 1) },
		"a field badly": func(s string) string { return strings.ReplaceAll(s, "- `", "- ") },
		"too long":      func(s string) string { return s + strings.Repeat("x", MaxMarkdown) },
		"no Shows line": func(s string) string {
			return strings.Replace(s, "- **Shows:** a form for the reference", "- a form for the reference", 1)
		},
		"two Overviews":  func(s string) string { return s + "\n## Overview\nAgain.\n" },
		"unknown header": func(s string) string { return strings.Replace(s, "## Look and feel", "## Style", 1) },
		"sign-in with no one": func(s string) string {
			return strings.Replace(s, "PIN: 284619", "Access: Sign-in\nStaff: the owner", 1)
		},
	} {
		if _, p := ParseBrief("bakery", mutate(string(good))); len(p) == 0 {
			t.Errorf("a brief with %s was taken", name)
		}
	}
}

// A brief's KIND is the planner's kind: a web app where there is none, and
// refused where it is neither.
func TestABriefsKind(t *testing.T) {
	for raw, want := range map[string]store.SpecKind{"": store.SpecWebApp, "web_app\n": store.SpecWebApp,
		" landing_page \n": store.SpecLandingPage} {
		if got, err := BriefKind(raw); err != nil || got != want {
			t.Errorf("KIND %q is %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"landing page", "website", "Landing_Page"} {
		if _, err := BriefKind(raw); err == nil {
			t.Errorf("KIND %q was taken", raw)
		}
	}
	dir := t.TempDir()
	good, err := os.ReadFile(filepath.Join("briefs", "bakery", "SPEC.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bakery"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "bakery", "SPEC.md"), good, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "bakery", "KIND"), []byte("shop\n"), 0o644)
	if _, problems, err := LoadBriefs(dir); err != nil || len(problems["bakery"]) != 1 || !strings.Contains(problems["bakery"][0], `its KIND is "shop"`) {
		t.Errorf("a brief of no kind: %v, %v", problems, err)
	}
}
