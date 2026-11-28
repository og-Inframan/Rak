package reference

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// The digest: what the planner reads of a repository, in Markdown, its
// sections in the order of what says most of what the app does, each cut to
// its share and the whole to the reader's limit.

// The most of each section, in characters, before the excerpts take what is
// left.
const (
	maxHeader  = 1200
	maxReadme  = 3000
	maxRoutes  = 2500
	maxKeeps   = 2500
	maxFiles   = 2000
	maxExcerpt = 1500
	// maxDeps is the most dependencies the header names of a manifest.
	maxDeps = 40
)

// compose is the snapshot's digest from what was read, at most max
// characters, and whether something was left out.
func compose(s Snapshot, pl plan, contents map[string]string, max int) (string, bool) {
	cut := s.TreeCut
	var parts []string

	// The repository, and what it is built with.
	var h strings.Builder
	fmt.Fprintf(&h, "# %s\n\n", s.Repo)
	if s.Description != "" {
		fmt.Fprintf(&h, "%s\n\n", oneLine(s.Description))
	}
	files := fmt.Sprintf("- Files: %d in its tree", s.Files)
	if s.Source == SourceUpload {
		file := "a .zip"
		if s.UploadName != "" {
			file = s.UploadName
		}
		fmt.Fprintf(&h, "- Uploaded by the customer as %s (SHA-256 %s), not read from GitHub\n", oneLine(file), short(s.Commit))
		h.WriteString("- Licence: unknown: an upload carries none RAK can read\n")
		files = fmt.Sprintf("- Files: %d in the upload", s.Files)
		if s.TreeCut {
			files += fmt.Sprintf(" (RAK listed the first %d: there are more)", MaxUploadFiles)
		}
	} else {
		fmt.Fprintf(&h, "- Address: %s (branch %s, commit %s)\n", s.URL, s.Branch, short(s.Commit))
		if s.License != "" {
			fmt.Fprintf(&h, "- Licence: %s\n", s.License)
		} else {
			h.WriteString("- Licence: none that GitHub names\n")
		}
		if s.TreeCut {
			files += " (GitHub cut the tree short: there are more)"
		}
	}
	h.WriteString(files + "\n")
	for _, p := range pl.read {
		if pl.kinds[p] != kindManifest {
			continue
		}
		if deps := dependencies(p, contents[p]); len(deps) > 0 {
			fmt.Fprintf(&h, "- Built with (%s): %s\n", p, strings.Join(deps, ", "))
		}
	}
	header, c := clip(h.String(), maxHeader)
	cut = cut || c
	parts = append(parts, header)

	// Its README.
	for _, p := range pl.read {
		if pl.kinds[p] == kindReadme && strings.TrimSpace(contents[p]) != "" {
			text, c := clip(cleanText(contents[p]), maxReadme)
			cut = cut || c
			parts = append(parts, "## README\n\n"+fence(text))
		}
	}

	// Its pages and routes: from where its files are, and from its code.
	routes := append([]route(nil), pl.routes...)
	for _, p := range pl.read {
		if k := pl.kinds[p]; k == kindRouter || k == kindPage {
			routes = append(routes, codeRoutes(p, contents[p])...)
		}
	}
	if lines := routeLines(routes); len(lines) > 0 {
		text, c := clipLines("## Pages and routes\n\n", lines, maxRoutes)
		cut = cut || c
		parts = append(parts, text)
	}

	// What it keeps.
	var keeps strings.Builder
	for _, p := range pl.read {
		if pl.kinds[p] != kindModel {
			continue
		}
		body, c := compact(contents[p], maxExcerpt)
		cut = cut || c
		if body != "" {
			fmt.Fprintf(&keeps, "### %s\n\n%s\n", p, fence(body))
		}
	}
	if keeps.Len() > 0 {
		text, c := clip("## What it keeps\n\n"+keeps.String(), maxKeeps)
		cut = cut || c
		parts = append(parts, text)
	}

	// The files RAK looked at.
	if len(pl.listed) > 0 {
		lines := make([]string, 0, len(pl.listed))
		for _, p := range pl.listed {
			lines = append(lines, "- "+p)
		}
		head := fmt.Sprintf("## Files\n\nThe %d of its %d files of code, pages and data RAK looked at", len(pl.listed), pl.considered)
		if len(pl.tooLarge) > 0 {
			head += fmt.Sprintf("; %d too large to read", len(pl.tooLarge))
		}
		text, c := clipLines(head+":\n\n", lines, maxFiles)
		cut = cut || c || pl.considered > len(pl.listed)
		parts = append(parts, text)
	}

	// Excerpts of its routers and pages, in what is left.
	used := 0
	for _, p := range parts {
		used += utf8.RuneCountInString(p) + 2
	}
	left := max - used - len("## Excerpts\n\n")
	var ex strings.Builder
	for _, p := range pl.read {
		if k := pl.kinds[p]; k != kindRouter && k != kindPage {
			continue
		}
		body, c := compact(contents[p], min(maxExcerpt, left-utf8.RuneCountInString(p)-20))
		if body == "" {
			cut = cut || c
			continue
		}
		block := fmt.Sprintf("### %s\n\n%s\n", p, fence(body))
		if n := utf8.RuneCountInString(block); n > left {
			cut = true
			break
		} else {
			left -= n
		}
		cut = cut || c
		ex.WriteString(block)
	}
	if ex.Len() > 0 {
		parts = append(parts, "## Excerpts\n\n"+ex.String())
	}

	for i, p := range parts {
		parts[i] = strings.TrimRight(p, "\n")
	}
	out, c := clip(strings.Join(parts, "\n\n")+"\n", max)
	return out, cut || c
}

// short is a commit's first seven characters.
func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clip is s at most max characters, cut at a line where it can be, and
// whether it was cut.
func clip(s string, max int) (string, bool) {
	if max <= 0 {
		return "", s != ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s, false
	}
	r := []rune(s)[:max-1]
	t := string(r)
	if i := strings.LastIndexByte(t, '\n'); i > len(t)/2 {
		t = t[:i]
	}
	return strings.TrimRight(t, " \n") + "\n…\n", true
}

// clipLines is head and as many of lines as fit in max characters, with how
// many were left out.
func clipLines(head string, lines []string, max int) (string, bool) {
	var b strings.Builder
	b.WriteString(head)
	n := utf8.RuneCountInString(head)
	for i, l := range lines {
		ln := utf8.RuneCountInString(l) + 1
		if n+ln > max-30 {
			fmt.Fprintf(&b, "- … and %d more\n", len(lines)-i)
			return b.String(), true
		}
		b.WriteString(l + "\n")
		n += ln
	}
	return b.String(), false
}

// routeLines are the routes, each once with the files that say it, in order.
func routeLines(routes []route) []string {
	files := map[string][]string{}
	var order []string
	for _, r := range routes {
		p := cleanLine(r.path, 120)
		if p == "" {
			continue
		}
		if _, ok := files[p]; !ok {
			order = append(order, p)
		}
		if f := files[p]; len(f) < 2 && !contains(f, r.file) {
			files[p] = append(f, r.file)
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return routeKey(order[i]) < routeKey(order[j]) })
	if len(order) > MaxRoutes {
		order = order[:MaxRoutes]
	}
	out := make([]string, 0, len(order))
	for _, p := range order {
		out = append(out, fmt.Sprintf("- %s (%s)", p, strings.Join(files[p], ", ")))
	}
	return out
}

// routeKey orders routes by their path, a method before it read past.
func routeKey(r string) string {
	if i := strings.IndexByte(r, ' '); i > 0 && strings.ToUpper(r[:i]) == r[:i] {
		return r[i+1:] + " " + r[:i]
	}
	return r
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// importish and commentish are the lines an excerpt leaves out: they say
// little of what the app does.
var (
	importRE  = regexp.MustCompile(`^(import\b|import\{|export \* from|export \{[^}]*\} from|from \S+ import|const \S+ = require\(|use [A-Za-z\\]|package |#include|@import|require_once|require ['"]|require\(['"])`)
	commentRE = regexp.MustCompile(`^(//|/\*|\*|\*/|<!--|-->|#(?:[^\[{!]|$)|--\s)`)
	fenceRE   = regexp.MustCompile("^\\s*(`{3,}|~{3,})")
)

// compact is a file's code with its imports, comments and blank lines taken
// out, each line its indentation at most four spaces and 200 characters at
// most, the whole at most max characters, and whether it was cut.
func compact(src string, max int) (string, bool) {
	if max <= 0 {
		return "", strings.TrimSpace(src) != ""
	}
	var b strings.Builder
	n := 0
	for _, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || importRE.MatchString(t) || commentRE.MatchString(t) || fenceRE.MatchString(t) {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		l := strings.Repeat(" ", min(indent, 4)) + cleanLine(t, 200)
		ln := utf8.RuneCountInString(l) + 1
		if n+ln > max {
			if n == 0 {
				r := []rune(l)
				b.WriteString(string(r[:max-1]) + "…")
			} else {
				b.WriteString("…")
			}
			return b.String(), true
		}
		b.WriteString(l + "\n")
		n += ln
	}
	return strings.TrimRight(b.String(), "\n"), false
}

// cleanLine is one line, its control characters taken out, at most max
// characters.
func cleanLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max-1]) + "…"
	}
	return s
}

// cleanText is a README's text, its control characters and fences taken
// out and its blank lines one.
func cleanText(s string) string {
	var out []string
	blank := false
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if fenceRE.MatchString(line) {
			continue
		}
		t := strings.TrimRight(strings.Map(func(r rune) rune {
			if r == '\t' {
				return ' '
			}
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, line), " ")
		if t == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		out = append(out, cleanLine(t, 300))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// fence puts text in a fence of its own, which nothing in it can close (its
// own fences are taken out).
func fence(text string) string { return "````\n" + strings.TrimRight(text, "\n") + "\n````\n" }

var (
	goRequireRE = regexp.MustCompile(`^\s*(?:require\s+)?([a-z0-9][\w.-]*\.[a-z]{2,}/[\w./-]+)\s+v[\w.+-]+`)
	reqLineRE   = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9_.-]*)`)
	gemRE       = regexp.MustCompile(`^\s*gem\s+["']([\w.-]+)["']`)
	tomlKeyRE   = regexp.MustCompile(`^\s*([A-Za-z0-9][\w.-]*)\s*=`)
	yamlKeyRE   = regexp.MustCompile(`^  ([A-Za-z0-9][\w.-]*):`)
	quotedRE    = regexp.MustCompile(`^\s*["']([A-Za-z0-9][A-Za-z0-9_.-]*)`)
)

// dependencies are the packages a manifest names: what the app is built
// with. A JavaScript app's dependencies (not its dev tools), Go's required
// modules, Python's, Ruby's gems, PHP's, Rust's and Dart's; at most maxDeps
// of them.
func dependencies(file, text string) []string {
	var deps []string
	seen := map[string]bool{}
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" || seen[d] || strings.HasPrefix(d, "@types/") || len(d) > 80 {
			return
		}
		seen[d] = true
		deps = append(deps, d)
	}
	switch strings.ToLower(path.Base(file)) {
	case "package.json":
		var pkg struct {
			Dependencies map[string]string `json:"dependencies"`
		}
		if json.Unmarshal([]byte(text), &pkg) == nil {
			names := make([]string, 0, len(pkg.Dependencies))
			for n := range pkg.Dependencies {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				add(n)
			}
		}
	case "composer.json":
		var pkg struct {
			Require map[string]string `json:"require"`
		}
		if json.Unmarshal([]byte(text), &pkg) == nil {
			names := make([]string, 0, len(pkg.Require))
			for n := range pkg.Require {
				if n != "php" && !strings.HasPrefix(n, "ext-") {
					names = append(names, n)
				}
			}
			sort.Strings(names)
			for _, n := range names {
				add(n)
			}
		}
	case "go.mod":
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "// indirect") {
				continue
			}
			if m := goRequireRE.FindStringSubmatch(line); m != nil {
				add(m[1])
			}
		}
	case "requirements.txt":
		for _, line := range strings.Split(text, "\n") {
			if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "-") {
				if m := reqLineRE.FindStringSubmatch(t); m != nil {
					add(m[1])
				}
			}
		}
	case "gemfile":
		for _, line := range strings.Split(text, "\n") {
			if m := gemRE.FindStringSubmatch(line); m != nil {
				add(m[1])
			}
		}
	case "pyproject.toml", "cargo.toml":
		in := false
		for _, line := range strings.Split(text, "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "[") {
				in = strings.Contains(t, "dependencies") && !strings.Contains(t, "dev")
				continue
			}
			if strings.HasPrefix(t, "dependencies") && strings.Contains(t, "[") {
				in = true // [project] dependencies = [ … ]
			}
			if !in {
				continue
			}
			if m := quotedRE.FindStringSubmatch(t); m != nil {
				add(m[1])
			} else if m := tomlKeyRE.FindStringSubmatch(t); m != nil && m[1] != "python" && m[1] != "dependencies" {
				add(m[1])
			}
			if strings.HasPrefix(t, "]") {
				in = false
			}
		}
	case "pubspec.yaml":
		in := false
		for _, line := range strings.Split(text, "\n") {
			if !strings.HasPrefix(line, " ") && strings.TrimSpace(line) != "" {
				in = strings.HasPrefix(line, "dependencies:")
				continue
			}
			if m := yamlKeyRE.FindStringSubmatch(line); in && m != nil && m[1] != "flutter" {
				add(m[1])
			}
		}
	}
	if len(deps) > maxDeps {
		rest := len(deps) - maxDeps
		deps = append(deps[:maxDeps], fmt.Sprintf("and %d more", rest))
	}
	return deps
}
