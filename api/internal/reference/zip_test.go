package reference

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"
)

// zipEntry is a file of a test's zip: its name and text, and, where set, its
// mode or flags.
type zipEntry struct {
	name, text string
	mode       fs.FileMode
	flags      uint16
}

func makeZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.Modified = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		h.Flags |= e.flags
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A GitHub-style download: everything in one top folder, with the folders,
// packages and macOS copies a zip of a folder carries.
func shopZip(t *testing.T) []byte {
	return makeZip(t,
		zipEntry{name: "shop-main/"},
		zipEntry{name: "shop-main/README.md", text: "# Shop\n\nPeople order cakes and pick them up.\n"},
		zipEntry{name: "shop-main/package.json", text: `{"name":"shop","dependencies":{"react":"^19.0.0","express":"^5.0.0"}}`},
		zipEntry{name: "shop-main/src/App.jsx", text: `<Route path="/cakes" element={<Cakes/>} /> <Route path="/orders/:id" element={<Order/>} />`},
		zipEntry{name: "shop-main/src/pages/Cakes.jsx", text: "export default function Cakes() { return <h1>Our cakes</h1> }\n"},
		zipEntry{name: "shop-main/node_modules/left-pad/index.js", text: "module.exports = 'PACKAGE CODE'\n"},
		zipEntry{name: "shop-main/.git/config", text: "[core] SECRET-GIT\n"},
		zipEntry{name: "__MACOSX/shop-main/._README.md", text: "MAC RESOURCE"},
	)
}

func TestAnUploadedZipIsReadAsARepositoryIs(t *testing.T) {
	data := shopZip(t)
	snap, err := ReadZip(data, "shop-main.zip", DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Source != SourceUpload || snap.URL != "" || snap.Branch != "" || snap.License != "" {
		t.Errorf("an upload is no repository: %+v", snap)
	}
	if snap.Repo != "shop-main" || snap.UploadName != "shop-main.zip" {
		t.Errorf("Repo %q, UploadName %q", snap.Repo, snap.UploadName)
	}
	if len(snap.Commit) != 64 {
		t.Errorf("Commit %q is not a SHA-256", snap.Commit)
	}
	// Six files: the folder entry and macOS's copy are not files of the app.
	if snap.Files != 6 {
		t.Errorf("Files = %d, want 6", snap.Files)
	}
	for _, want := range []string{
		"# shop-main", "Uploaded by the customer as shop-main.zip", "not read from GitHub", "Licence: unknown",
		"Files: 6 in the upload", "People order cakes", "react", "/cakes", "Our cakes",
	} {
		if !strings.Contains(snap.Digest, want) {
			t.Errorf("the digest says nothing of %q:\n%s", want, snap.Digest)
		}
	}
	for _, never := range []string{"PACKAGE CODE", "SECRET-GIT", "MAC RESOURCE", "shop-main/src", "GitHub cut"} {
		if strings.Contains(snap.Digest, never) {
			t.Errorf("the digest holds %q:\n%s", never, snap.Digest)
		}
	}

	again, err := ReadZip(data, "other-name.zip", DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if again.Commit != snap.Commit {
		t.Error("the same upload reads to another commit")
	}
}

func TestAZipsPathsOutsideItAndItsLinksAreNeverRead(t *testing.T) {
	data := makeZip(t,
		zipEntry{name: "README.md", text: "# Bakery\n"},
		zipEntry{name: "../evil.js", text: "ESCAPED"},
		zipEntry{name: "/etc/passwd.js", text: "ABSOLUTE"},
		zipEntry{name: `src\..\..\up.js`, text: "BACKSLASH"},
		zipEntry{name: "src/link.js", text: "/etc/shadow", mode: fs.ModeSymlink | 0o777},
		zipEntry{name: "src/locked.js", text: "ENCRYPTED", flags: 0x1},
		zipEntry{name: "src/routes.js", text: "app.get('/menu', menu)"},
	)
	snap, err := ReadZip(data, "bakery.zip", DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Files != 2 {
		t.Errorf("Files = %d, want 2 (README.md and src/routes.js)", snap.Files)
	}
	for _, never := range []string{"ESCAPED", "ABSOLUTE", "BACKSLASH", "/etc/shadow", "ENCRYPTED", "evil", "passwd", "link.js"} {
		if strings.Contains(snap.Digest, never) {
			t.Errorf("the digest holds %q:\n%s", never, snap.Digest)
		}
	}
	if !strings.Contains(snap.Digest, "/menu") {
		t.Errorf("the digest lost the app's route:\n%s", snap.Digest)
	}
}

// A file that expands past what a file read may be is listed and never
// decompressed: a zip bomb costs RAK what its listing costs.
func TestAFileThatExpandsPastTheLimitIsNeverRead(t *testing.T) {
	huge := strings.Repeat("a", 40<<20)
	data := makeZip(t,
		zipEntry{name: "README.md", text: huge},
		zipEntry{name: "src/App.jsx", text: `<Route path="/shop" />`},
	)
	if len(data) > 1<<20 {
		t.Fatalf("the test's zip is %d bytes: it should compress to under a megabyte", len(data))
	}
	start := time.Now()
	snap, err := ReadZip(data, "bomb.zip", DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("reading took %s: the large file was decompressed", took)
	}
	if strings.Contains(snap.Digest, "aaaaaaaaaa") {
		t.Error("the digest holds the file that is too large")
	}
}

func TestAnUploadIsRefusedForWhatItIs(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		want error
	}{
		{"not a zip", []byte("this is a tarball, honest"), ErrUploadNotZip},
		{"cut short", shopZip(t)[:200], ErrUploadNotZip},
		{"empty", makeZip(t), ErrUploadEmpty},
		{"folders and links alone", makeZip(t,
			zipEntry{name: "app/"},
			zipEntry{name: "app/a.js", text: "x", mode: fs.ModeSymlink | 0o777},
		), ErrUploadEmpty},
		{"too large", make([]byte, MaxUploadBytes+1), ErrUploadTooLarge},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ReadZip(c.data, "app.zip", DefaultLimits); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestAnUploadsName(t *testing.T) {
	for _, c := range []struct{ file, top, want string }{
		{"shop-main.zip", "shop-main", "shop-main"},
		{`C:\Users\me\Downloads\My Bakery.ZIP`, "", "My Bakery"},
		{"../../weird\x00name.zip", "", "weirdname"},
		{".zip", "cafe-app", "cafe-app"},
		{"", "", "the uploaded app"},
		{"<script>.zip", "", "script"},
	} {
		if got := uploadName(c.file, c.top); got != c.want {
			t.Errorf("uploadName(%q, %q) = %q, want %q", c.file, c.top, got, c.want)
		}
	}
}

func TestAZipWithNoTopFolderKeepsItsPaths(t *testing.T) {
	if got := oneTopFolder([]string{"app/a.js", "app/b/c.js"}); got != "app" {
		t.Errorf("oneTopFolder = %q, want app", got)
	}
	if got := oneTopFolder([]string{"app/a.js", "README.md"}); got != "" {
		t.Errorf("oneTopFolder = %q, want none: a file is at the top", got)
	}
	if got := oneTopFolder([]string{"a/x.js", "b/y.js"}); got != "" {
		t.Errorf("oneTopFolder = %q, want none: two folders", got)
	}
}
