package buildtask

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/og-inframan/rak/api/internal/store"
)

// What a builder starts a task from, so it does not explore: the app's code
// map (.rak/map.sh, which the template commits), then only the parts of
// SPEC.md and of the code the task needs, read by the map's line ranges. A
// step names its own sections of SPEC.md, the pages and data its words name.

// MapCommand is how a builder runs the code map.
const MapCommand = "sh .rak/map.sh"

// StepStart is how a step of sp, the nth, begins.
func StepStart(sp store.Spec, n int) string {
	pages, data, admin := StepSections(sp, n)
	var named []string
	if admin {
		named = append(named, "Admin")
	}
	if len(pages) > 0 {
		named = append(named, "Pages "+strings.Join(pages, ", "))
	}
	if len(data) > 0 {
		named = append(named, "Data "+strings.Join(data, ", "))
	}
	sections := "the sections of this step's pages and data"
	if len(named) > 0 {
		sections = "this step's sections (" + strings.Join(named, "; ") + ")"
	}
	return "Start from the code map: run `" + MapCommand + "`. Of SPEC.md, read only its Overview, its Rules for the whole app and " +
		sections + ", by the line ranges the map gives; read the code by its ranges too, never a whole file you do not change. " +
		"What this run read already is still in context unless the harness compacted it."
}

// SpecStart is how a spec with no steps, built whole, begins.
const SpecStart = "Start from the code map: run `" + MapCommand + "`, then read SPEC.md section by section and the code by the " +
	"line ranges the map gives, never a whole file you do not change."

// ChangeStart is how a change, or a fix, begins: from the code map, the code
// it touches read by range.
const ChangeStart = "Start from the code map: run `" + MapCommand + "`, then read only the code this touches (and SPEC.md's " +
	"sections, where it needs them) by the line ranges the map gives."

// FixStart is how a fix begins: from the failure, the code it names found
// in the code map and read by range.
const FixStart = "Start from the failure: run `" + MapCommand + "` to find the code it names, and read that code by the line " +
	"ranges the map gives."

// specHeadingRE is a "## Name" or "### Name" line of SPEC.md.
var specHeadingRE = regexp.MustCompile(`^(#{2,3})\s+(.*\S)\s*$`)

// pathInHeadingRE is a page heading's path: "Checkout (`/checkout`)".
var pathInHeadingRE = regexp.MustCompile("\\(`?(/[^`)\\s]*)`?\\)")

// StepSections are the pages ("Checkout (/checkout)") and the data
// ("Order") of SPEC.md's Pages and Data that step n's title and description
// name, a page by its path or its name, an entity by its name or its plural;
// and whether they name the admin page, which SPEC.md's Admin says. A spec
// with no such sections, or a step naming none, has none.
func StepSections(sp store.Spec, n int) (pages, data []string, admin bool) {
	if n < 1 || n > len(sp.Steps) {
		return nil, nil, false
	}
	st := sp.Steps[n-1]
	words := st.Title + " " + st.Description
	admin = namesPath(words, "/admin") || namesWord(words, "admin", true)
	section := ""
	fence := false
	for _, line := range strings.Split(sp.Markdown, "\n") {
		if strings.HasPrefix(line, "```") {
			fence = !fence
		}
		if fence {
			continue
		}
		m := specHeadingRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if m[1] == "##" {
			section = strings.TrimSpace(m[2])
			continue
		}
		heading := strings.ReplaceAll(m[2], "**", "")
		switch {
		case strings.EqualFold(section, "Pages"):
			name, path := heading, ""
			if p := pathInHeadingRE.FindStringSubmatchIndex(heading); p != nil {
				name, path = strings.TrimSpace(heading[:p[0]]), heading[p[2]:p[3]]
			}
			if (path != "" && namesPath(words, path)) || namesWord(words, name, false) {
				shown := name
				if path != "" {
					shown += " (" + path + ")"
				}
				pages = append(pages, shown)
			}
		case strings.EqualFold(section, "Data"):
			name := heading
			if i := strings.IndexAny(name, "(—:"); i > 0 {
				name = strings.TrimSpace(name[:i])
			}
			if namesWord(words, name, true) {
				data = append(data, name)
			}
		}
	}
	return pages, data, admin
}

// namesPath says words name path: "/orders" in "(/orders)" or "/orders;",
// never as the start of "/orders/:id". The home page's "/" is named only in
// parentheses, "Home (/)".
func namesPath(words, path string) bool {
	if path == "/" {
		return strings.Contains(words, "(/)") || strings.Contains(words, "(`/`)")
	}
	for i := 0; ; {
		j := strings.Index(words[i:], path)
		if j < 0 {
			return false
		}
		at := i + j
		end := at + len(path)
		before := at == 0 || !pathRune(rune(words[at-1]))
		after := end == len(words) || !pathRune(rune(words[end]))
		if before && after {
			return true
		}
		i = at + 1
	}
}

func pathRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("/:-_.", r)
}

// namesWord says words name name as words of their own: case-sensitive for
// a page ("Cart"), case-insensitive and its plural too for an entity
// ("orders", "categories").
func namesWord(words, name string, entity bool) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	forms := []string{name}
	if entity {
		words = strings.ToLower(words)
		lower := strings.ToLower(name)
		forms = []string{lower, lower + "s", lower + "es"}
		if strings.HasSuffix(lower, "y") {
			forms = append(forms, strings.TrimSuffix(lower, "y")+"ies")
		}
	}
	for _, f := range forms {
		re := regexp.MustCompile(`(^|[^\p{L}\p{N}])` + regexp.QuoteMeta(f) + `($|[^\p{L}\p{N}])`)
		if re.MatchString(words) {
			return true
		}
	}
	return false
}
