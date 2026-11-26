package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

// A brief is a spec as RAK's planner writes it (rak/planner/AGENT.md, "Proposing the spec"),
// in briefs/<name>/SPEC.md: what an eval asks the builder to build, as if the
// planner had proposed it and the customer had pressed Build it. Its kind,
// the planner's propose_spec kind, is briefs/<name>/KIND (landing_page or
// web_app), and a brief with none is a web app.

// Sections are a spec's sections, in their order. The planner's instructions
// define them, and the builder's prompt names them (brief_test.go holds both
// to this list).
var Sections = []string{
	"Overview", "Users", "Pages", "Data", "Admin", "Look and feel", "Sample content", "Out of scope",
}

// The bounds rak_propose_spec holds a spec to (docs/plans/rak-platform.md, C3).
const (
	MaxTitle    = 120
	MaxSummary  = 600
	MaxMarkdown = 20000
)

// Brief is one spec to build.
type Brief struct {
	// Name is its folder's name: bakery, salon, ….
	Name string
	// Kind is a landing page or a web app, as the planner proposes it.
	Kind     store.SpecKind
	Title    string
	Summary  string
	Markdown string
	// Sections are its sections' bodies by heading.
	Sections map[string]string
}

var (
	pageHeading   = regexp.MustCompile("^### (.+) \\(`(/[a-z0-9/:_-]*)`\\)$")
	entityHeading = regexp.MustCompile(`^### [A-Z][A-Za-z ]*$`)
	fieldLine     = regexp.MustCompile("^- `[a-z][a-z0-9_]*`: ")
	pinLine       = regexp.MustCompile(`(?m)^PIN: ([0-9]{6})$`)
	signInLine    = regexp.MustCompile(`(?m)^Access: Sign-in$`)
	// staffLine is a person who signs in to the admin page: a Google email
	// address or a phone number with its country code.
	staffLine = regexp.MustCompile(`(?m)^(Staff: |- )?.*([^\s@]+@[^\s@]+\.[a-z]{2,}|\+[0-9][0-9 ]{7,})`)
	briefName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,24}$`)
)

// ParseBrief reads a spec and says what is wrong with it: every problem,
// one sentence each. A brief with problems is not run.
func ParseBrief(name, markdown string) (Brief, []string) {
	b := Brief{Name: name, Markdown: markdown, Sections: map[string]string{}}
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	if !briefName.MatchString(name) {
		add("its folder %q is not a short lower-case name (letters, digits and hyphens)", name)
	}
	if !utf8.ValidString(markdown) {
		add("it is not text (UTF-8)")
		return b, problems
	}
	if n := len(markdown); n > MaxMarkdown {
		add("it is %d characters; a spec is at most %d", n, MaxMarkdown)
	}
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "# ") {
		add("its first line is not the app's name as a heading (# Name)")
	} else {
		b.Title = strings.TrimSpace(strings.TrimPrefix(lines[0], "# "))
		if b.Title == "" || utf8.RuneCountInString(b.Title) > MaxTitle {
			add("its title is empty or longer than %d characters", MaxTitle)
		}
	}

	// Its sections, in order, and nothing else at that level.
	var order []string
	current := ""
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "## ") {
			current = strings.TrimSpace(strings.TrimPrefix(line, "## "))
			if _, seen := b.Sections[current]; seen {
				add("its section %q is written twice", current)
			}
			b.Sections[current] = ""
			order = append(order, current)
			continue
		}
		if current == "" {
			if strings.TrimSpace(line) != "" {
				add("it has text before its first section: %q", line)
			}
			continue
		}
		b.Sections[current] += line + "\n"
	}
	if strings.Join(order, "|") != strings.Join(Sections, "|") {
		add("its sections are %q; a spec's are %q, in that order", order, Sections)
	}
	for _, s := range Sections {
		if strings.TrimSpace(b.Sections[s]) == "" {
			add("its section %q is empty", s)
		}
	}

	// The summary is the Overview's first paragraph, as the planner's
	// summary says it to the customer.
	if overview := strings.TrimSpace(b.Sections["Overview"]); overview != "" {
		b.Summary = strings.Join(strings.Fields(strings.SplitN(overview, "\n\n", 2)[0]), " ")
		if utf8.RuneCountInString(b.Summary) > MaxSummary {
			add("its Overview's first paragraph, its summary, is longer than %d characters", MaxSummary)
		}
		for _, key := range []string{"Business", "Location", "Time zone", "Currency", "Language"} {
			if !strings.Contains(overview, "- "+key+": ") {
				add("its Overview does not give its %s", key)
			}
		}
	}

	// Pages: each a heading with its path, what it shows and what it does.
	pages, paths := 0, map[string]bool{}
	for _, block := range subsections(b.Sections["Pages"]) {
		m := pageHeading.FindStringSubmatch(block.heading)
		if m == nil {
			add("its page heading %q is not \"### Name (`/path`)\"", block.heading)
			continue
		}
		pages++
		if paths[m[2]] {
			add("its path %s is two pages'", m[2])
		}
		paths[m[2]] = true
		if m[2] == "/admin" {
			add("its Pages list /admin, which is the Admin section's")
		}
		for _, part := range []string{"- **Shows:** ", "- **Does:** "} {
			if !strings.Contains(block.body, part) {
				add("its page %q has no %q line", m[1], strings.TrimSuffix(part, " "))
			}
		}
	}
	if pages == 0 {
		add("it has no page")
	} else if !paths["/"] {
		add("it has no home page at /")
	}

	// Data: each entity a heading and its fields.
	entities := 0
	for _, block := range subsections(b.Sections["Data"]) {
		if !entityHeading.MatchString(block.heading) {
			add("its entity heading %q is not \"### Name\"", block.heading)
			continue
		}
		entities++
		fields := 0
		for _, line := range strings.Split(block.body, "\n") {
			if fieldLine.MatchString(line) {
				fields++
			}
		}
		if fields == 0 {
			add("its entity %q has no field (- `field_name`: type, required — what it holds)", block.heading)
		}
	}
	if entities == 0 {
		add("it keeps no data")
	}

	// Admin: a PIN of six digits, sign-in with the staff who may, or None.
	admin := strings.TrimSpace(b.Sections["Admin"])
	switch {
	case admin == "None.", pinLine.MatchString(admin):
	case signInLine.MatchString(admin):
		if !staffLine.MatchString(strings.Replace(admin, "Access: Sign-in", "", 1)) {
			add("its Admin section signs the staff in but names no one: a Google email or a phone number with its country code")
		}
	default:
		add("its Admin section gives neither a PIN of six digits (PIN: 123456), Access: Sign-in with its staff, nor None.")
	}
	return b, problems
}

type subsection struct{ heading, body string }

// subsections are a section's ### parts.
func subsections(section string) []subsection {
	var out []subsection
	for _, line := range strings.Split(section, "\n") {
		if strings.HasPrefix(line, "### ") {
			out = append(out, subsection{heading: line})
			continue
		}
		if len(out) > 0 {
			out[len(out)-1].body += line + "\n"
		}
	}
	return out
}

// BriefKind is a brief's KIND, a web app where it has none.
func BriefKind(raw string) (store.SpecKind, error) {
	k := store.SpecKind(strings.TrimSpace(raw)).OrDefault()
	if !k.Valid() {
		return "", fmt.Errorf("its KIND is %q; a spec's kind is %q", strings.TrimSpace(raw), store.SpecKinds)
	}
	return k, nil
}

// LoadBriefs reads every briefs/<name>/SPEC.md under dir, by name, with its
// KIND, and the problems of each.
func LoadBriefs(dir string) ([]Brief, map[string][]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	var briefs []Brief
	problems := map[string][]string{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name(), "SPEC.md"))
		if err != nil {
			return nil, nil, fmt.Errorf("brief %s: %w", e.Name(), err)
		}
		b, p := ParseBrief(e.Name(), string(raw))
		kind, err := os.ReadFile(filepath.Join(dir, e.Name(), "KIND"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("brief %s: %w", e.Name(), err)
		}
		if b.Kind, err = BriefKind(string(kind)); err != nil {
			p = append(p, err.Error())
		}
		briefs = append(briefs, b)
		if len(p) > 0 {
			problems[b.Name] = p
		}
	}
	sort.Slice(briefs, func(i, j int) bool { return briefs[i].Name < briefs[j].Name })
	return briefs, problems, nil
}
