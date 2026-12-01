package whatsnew

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/og-inframan/rak/api/internal/store"
)

// TestEveryEntryIsWrittenRight holds the entries built in to their format:
// a file written wrong is passed over at start, and its line never told.
func TestEveryEntryIsWrittenRight(t *testing.T) {
	entries, problems := Entries()
	for _, p := range problems {
		t.Error(p)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if seen[e.ID] {
			t.Errorf("%s twice", e.ID)
		}
		seen[e.ID] = true
		for _, word := range []string{"pull request", "PR #"} {
			if strings.Contains(e.Line, word) {
				t.Errorf("entries/%s.txt says %q: a line is a customer's words", e.ID, word)
			}
		}
	}
}

func TestEntriesAreOneLineEach(t *testing.T) {
	fsys := fstest.MapFS{
		"README.md":         {Data: []byte("# What's new\n")},
		"roll-back.txt":     {Data: []byte("Roll back your app to an earlier version whenever you want.\n")},
		"own-domain.txt":    {Data: []byte("# PR 93\n\n  Use your own   domain for your app.  \n\n")},
		"two-lines.txt":     {Data: []byte("One.\nTwo.\n")},
		"empty.txt":         {Data: []byte("# only a comment\n")},
		"Bad_ID.txt":        {Data: []byte("A line.")},
		"x.txt":             {Data: []byte("An ID too short.")},
		"long.txt":          {Data: []byte(strings.Repeat("a", MaxLine+1))},
		"short.txt":         {Data: []byte("Hi")},
		"tab.txt":           {Data: []byte("A\x07bell.")},
		"notes.md":          {Data: []byte("not an entry")},
		"folder/inside.txt": {Data: []byte("In a folder.")},
	}
	entries, problems := ReadEntries(fsys)
	want := []store.WhatsNewEntry{
		{ID: "own-domain", Line: "Use your own domain for your app."},
		{ID: "roll-back", Line: "Roll back your app to an earlier version whenever you want."},
	}
	if len(entries) != len(want) {
		t.Fatalf("entries: %+v", entries)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Errorf("entry %d: %+v, want %+v", i, entries[i], want[i])
		}
	}
	joined := strings.Join(problems, "\n")
	for _, f := range []string{"two-lines.txt", "empty.txt", "Bad_ID.txt", "x.txt", "long.txt", "short.txt", "tab.txt", "notes.md", "folder"} {
		if !strings.Contains(joined, "entries/"+f) {
			t.Errorf("%s is not said: %s", f, joined)
		}
	}
	if strings.Contains(joined, "README.md") {
		t.Errorf("the README is said: %s", joined)
	}
}
