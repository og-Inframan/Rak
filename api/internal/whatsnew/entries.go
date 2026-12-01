package whatsnew

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

// entryFiles are the entries, one file each (entries/README.md says how
// they are written), built into the binary: a release tells what it carries.
//
//go:embed entries
var entryFiles embed.FS

// validID is an entry's ID: its file's name, as whats_new_entries checks it.
var validID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

// The shortest and longest an entry's line may be, in characters.
const (
	MinLine = 3
	MaxLine = 200
)

// Entries are the entries built into the binary, in the order of their IDs,
// and what is wrong with each file that is not one (passed over: a file
// written wrong never stops the api).
func Entries() ([]store.WhatsNewEntry, []string) {
	sub, err := fs.Sub(entryFiles, "entries")
	if err != nil {
		return nil, []string{"whatsnew: the entries could not be read: " + err.Error()}
	}
	return ReadEntries(sub)
}

// ReadEntries reads the entries of fsys's top directory: <id>.txt, each one
// line; README.md is the directory's own.
func ReadEntries(fsys fs.FS) ([]store.WhatsNewEntry, []string) {
	files, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, []string{"whatsnew: the entries could not be read: " + err.Error()}
	}
	var out []store.WhatsNewEntry
	var problems []string
	for _, f := range files {
		name := f.Name()
		switch {
		case name == "README.md":
			continue
		case f.IsDir():
			problems = append(problems, fmt.Sprintf("whatsnew: entries/%s is a folder: an entry is a file, entries/<id>.txt", name))
			continue
		case path.Ext(name) != ".txt":
			problems = append(problems, fmt.Sprintf("whatsnew: entries/%s is not an entry: an entry is entries/<id>.txt", name))
			continue
		}
		id := strings.TrimSuffix(name, ".txt")
		if !validID.MatchString(id) {
			problems = append(problems, fmt.Sprintf("whatsnew: entries/%s: an ID is lower-case letters, digits and hyphens, 2 to 63, a letter or digit first", name))
			continue
		}
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			problems = append(problems, fmt.Sprintf("whatsnew: entries/%s could not be read: %v", name, err))
			continue
		}
		line, problem := entryLine(string(body))
		if problem != "" {
			problems = append(problems, fmt.Sprintf("whatsnew: entries/%s %s", name, problem))
			continue
		}
		out = append(out, store.WhatsNewEntry{ID: id, Line: line})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, problems
}

// entryLine is a file's one line, or what is wrong with it.
func entryLine(body string) (string, string) {
	if !utf8.ValidString(body) {
		return "", "is not UTF-8 text"
	}
	var lines []string
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		lines = append(lines, l)
	}
	switch {
	case len(lines) == 0:
		return "", "has no line"
	case len(lines) > 1:
		return "", fmt.Sprintf("has %d lines: an entry is one line (the others may be comments, starting with #)", len(lines))
	}
	line := strings.Join(strings.Fields(lines[0]), " ")
	if n := utf8.RuneCountInString(line); n < MinLine || n > MaxLine {
		return "", fmt.Sprintf("is %d characters: a line is %d to %d", n, MinLine, MaxLine)
	}
	for _, r := range line {
		if unicode.IsControl(r) {
			return "", "has a control character"
		}
	}
	return line, ""
}
