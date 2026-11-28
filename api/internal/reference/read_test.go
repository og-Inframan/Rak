package reference

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

const commit = "0123456789abcdef0123456789abcdef01234567"

// fakeGitHub is GitHub's API and its raw files for one repository, keeping
// what it was asked and with which credential.
type fakeGitHub struct {
	mu sync.Mutex
	// repo is GET /repos/acme/cafe's answer (nil: 404); files its tree's
	// blobs and their text.
	repo  map[string]any
	files map[string]string
	// tokenRefused answers a request carrying a token 404, as GitHub may
	// for a repository outside an App's installation.
	tokenRefused bool
	// busy answers the API 403 with no requests left.
	busy bool
	// empty answers the commit 409, and noBranch 422.
	empty, noBranch bool
	asked           []string
	withToken       map[string]bool
	rawAuth         bool
	// customer is the one token the fake takes (a private repository's
	// owner's): another, or none, is 404, and expired is 401. auth is every
	// API request's Authorization.
	customer, expired string
	auth              []string
}

func newFake() *fakeGitHub {
	return &fakeGitHub{
		repo: map[string]any{"full_name": "Acme/cafe", "private": false, "visibility": "public", "default_branch": "main",
			"description": "A café's menu and table bookings.", "license": map[string]any{"spdx_id": "MIT"}},
		files: map[string]string{
			"README.md":    "# Cafe\n\nOrder from the menu, book a table.\n\n```sh\nnpm start\n```\n",
			"package.json": `{"dependencies": {"react": "18", "react-router-dom": "6"}}`,
			"src/App.jsx": "import React from 'react';\n<Routes><Route index element={<Home />} /><Route path=\"/menu\" element={<Menu />} />" +
				"<Route path=\"/book\" element={<Book />} /></Routes>",
			"src/pages/Home.jsx":   "export default function Home() { return <h1>Welcome</h1>; }",
			"src/pages/Menu.jsx":   "export default function Menu() { return <ul>{items.map(i => <li>{i.name}</li>)}</ul>; }",
			"src/pages/Book.jsx":   "export default function Book() { return <form>Pick a time</form>; }",
			"prisma/schema.prisma": "model Booking {\n  id Int @id\n  time DateTime\n  people Int\n}\n",
			"public/logo.png":      "\x89PNG",
		},
		withToken: map[string]bool{},
	}
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, r.URL.Path)
	token := r.Header.Get("Authorization") != ""
	if strings.HasPrefix(r.URL.Path, "/raw/") {
		f.rawAuth = f.rawAuth || token
		p := strings.TrimPrefix(r.URL.Path, "/raw/Acme/cafe/"+commit+"/")
		text, ok := f.files[p]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(text))
		return
	}
	f.withToken[r.URL.Path] = token
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	if f.customer != "" {
		switch auth := r.Header.Get("Authorization"); {
		case f.expired != "" && auth == "token "+f.expired:
			w.WriteHeader(http.StatusUnauthorized)
			return
		case auth != "token "+f.customer:
			http.NotFound(w, r)
			return
		}
	}
	if token && f.tokenRefused {
		http.NotFound(w, r)
		return
	}
	if f.busy {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "0")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	switch {
	case r.URL.Path == "/api/repos/acme/cafe" || r.URL.Path == "/api/repos/Acme/cafe":
		if f.repo == nil {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(f.repo)
	case strings.HasPrefix(r.URL.Path, "/api/repos/Acme/cafe/commits/"):
		switch {
		case f.empty:
			w.WriteHeader(http.StatusConflict)
		case f.noBranch:
			w.WriteHeader(http.StatusUnprocessableEntity)
		case r.Header.Get("Accept") != "application/vnd.github.sha":
			w.WriteHeader(http.StatusBadRequest)
		default:
			_, _ = w.Write([]byte(commit))
		}
	case strings.HasPrefix(r.URL.Path, "/api/repos/Acme/cafe/contents/"):
		if r.URL.Query().Get("ref") != commit || r.Header.Get("Accept") != "application/vnd.github.raw+json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		text, ok := f.files[strings.TrimPrefix(r.URL.Path, "/api/repos/Acme/cafe/contents/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(text))
	case r.URL.Path == "/api/repos/Acme/cafe/git/trees/"+commit:
		var tree []map[string]any
		for p, text := range f.files {
			tree = append(tree, map[string]any{"path": p, "type": "blob", "size": len(text)})
		}
		tree = append(tree, map[string]any{"path": "src", "type": "tree"})
		_ = json.NewEncoder(w).Encode(map[string]any{"tree": tree, "truncated": false})
	default:
		http.NotFound(w, r)
	}
}

func readerOf(t *testing.T, f *fakeGitHub) *Reader {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return &Reader{API: srv.URL + "/api", Raw: srv.URL + "/raw"}
}

var cafe = Repo{Owner: "acme", Name: "cafe"}

func TestReadDigestsAPublicRepository(t *testing.T) {
	f := newFake()
	r := readerOf(t, f)
	r.Token = func(context.Context) (string, error) { return "the-apps-token", nil }
	snap, err := r.Read(context.Background(), cafe, "")
	if err != nil {
		t.Fatal(err)
	}
	if testing.Verbose() {
		t.Log("\n" + snap.Digest)
	}
	if snap.Repo != "Acme/cafe" || snap.URL != "https://github.com/Acme/cafe" || snap.Branch != "main" || snap.Commit != commit ||
		snap.License != "MIT" || snap.Files != 8 || snap.Description == "" {
		t.Fatalf("snapshot = %+v", snap)
	}
	for _, want := range []string{
		"# Acme/cafe", "- Address: https://github.com/Acme/cafe (branch main, commit 0123456)", "- Licence: MIT",
		"- Built with (package.json): react, react-router-dom", "## README", "Order from the menu, book a table.",
		"## Pages and routes", "- / (src/App.jsx)", "- /menu (src/App.jsx)", "- /book (src/App.jsx)",
		"## What it keeps", "### prisma/schema.prisma", "model Booking {",
		"## Files", "- src/pages/Book.jsx", "## Excerpts", "### src/pages/Menu.jsx", "items.map",
	} {
		if !strings.Contains(snap.Digest, want) {
			t.Errorf("the digest does not say %q:\n%s", want, snap.Digest)
		}
	}
	for _, never := range []string{"import React", "PNG", "```sh"} {
		if strings.Contains(snap.Digest, never) {
			t.Errorf("the digest says %q", never)
		}
	}
	if snap.DigestCut {
		t.Error("a small repository's digest is cut")
	}
	// The API was asked with the App's token; its files never were.
	if !f.withToken["/api/repos/acme/cafe"] || f.rawAuth {
		t.Errorf("the token went to the API %v, to raw files %v", f.withToken, f.rawAuth)
	}
}

func TestReadKeepsItsDigestWithinItsLimit(t *testing.T) {
	f := newFake()
	for i := 0; i < 60; i++ {
		f.files["src/pages/p"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+".jsx"] = strings.Repeat("export const a = <div>Big page</div>;\n", 200)
	}
	f.files["README.md"] = strings.Repeat("A long README line about the app.\n", 400)
	r := readerOf(t, f)
	r.Limits = Limits{Digest: 4000}
	snap, err := r.Read(context.Background(), cafe, "")
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(snap.Digest); n > 4000 || !snap.DigestCut {
		t.Errorf("the digest is %d characters, cut %v", n, snap.DigestCut)
	}
	if !strings.Contains(snap.Digest, "## Pages and routes") {
		t.Error("the routes were left out before the excerpts")
	}
	full, err := (&Reader{API: r.API, Raw: r.Raw}).Read(context.Background(), cafe, "")
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(full.Digest); n > MaxDigest || n < 4000 {
		t.Errorf("the default digest is %d characters", n)
	}
}

func TestReadAsksAnonymouslyWhereTheTokenIsRefused(t *testing.T) {
	f := newFake()
	f.tokenRefused = true
	r := readerOf(t, f)
	r.Token = func(context.Context) (string, error) { return "the-apps-token", nil }
	if _, err := r.Read(context.Background(), cafe, ""); err != nil {
		t.Fatal(err)
	}
}

func TestReadRefusesWhatIsNotPublic(t *testing.T) {
	for name, set := range map[string]func(f *fakeGitHub){
		"none there": func(f *fakeGitHub) { f.repo = nil },
		"private":    func(f *fakeGitHub) { f.repo["private"] = true },
		"internal":   func(f *fakeGitHub) { f.repo["visibility"] = "internal" },
	} {
		f := newFake()
		set(f)
		_, err := readerOf(t, f).Read(context.Background(), cafe, "")
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
		for _, p := range f.asked {
			if strings.Contains(p, "/commits/") || strings.Contains(p, "/raw/") {
				t.Errorf("%s: asked %s of a repository that is not public", name, p)
			}
		}
	}
}

func TestReadSaysWhyItCouldNot(t *testing.T) {
	f := newFake()
	f.empty = true
	if _, err := readerOf(t, f).Read(context.Background(), cafe, ""); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty: %v", err)
	}
	f = newFake()
	f.noBranch = true
	if _, err := readerOf(t, f).Read(context.Background(), Repo{Owner: "acme", Name: "cafe", Branch: "nope"}, ""); !errors.Is(err, ErrNoBranch) {
		t.Errorf("no branch: %v", err)
	}
	f = newFake()
	f.busy = true
	var busy *BusyError
	if _, err := readerOf(t, f).Read(context.Background(), cafe, ""); !errors.As(err, &busy) || busy.RetryAfter <= 0 || busy.RetryAfter > time.Hour {
		t.Errorf("busy: %v", err)
	}
	r := &Reader{API: "http://127.0.0.1:1", Raw: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: time.Second}}
	if _, err := r.Read(context.Background(), cafe, ""); !errors.Is(err, ErrUnreachable) {
		t.Errorf("unreachable: %v", err)
	}
}

type fakeFiles map[string]string

type notThereErr struct{}

func (notThereErr) Error() string   { return "404" }
func (notThereErr) HTTPStatus() int { return 404 }

func (f fakeFiles) File(_ context.Context, repo, branch, path string) ([]byte, error) {
	if repo != "Rak/bakery" || branch != "main" {
		return nil, errors.New("wrong repository")
	}
	text, ok := f[path]
	if !ok {
		return nil, notThereErr{}
	}
	return []byte(text), nil
}

func TestReadAppReadsTheProjectsRoutesAndNotes(t *testing.T) {
	now, err := ReadApp(context.Background(), fakeFiles{
		AppRoutesFile: `<Route index element={<Home />} /><Route path="/order" element={<Order />} />`,
		AppNotesFile:  "## Code map\n- frontend/src/pages/Order.jsx: the order form\n",
	}, "Rak/bakery", "main")
	if err != nil || len(now.Routes) != 2 || now.Routes[1] != "/order" || !strings.Contains(now.Notes, "the order form") {
		t.Fatalf("%+v, %v", now, err)
	}
	// A starter app with no notes yet reads its routes alone.
	now, err = ReadApp(context.Background(), fakeFiles{AppRoutesFile: `<Route index element={<Home />} />`}, "Rak/bakery", "main")
	if err != nil || len(now.Routes) != 1 || now.Notes != "" {
		t.Fatalf("%+v, %v", now, err)
	}
	if _, err := ReadApp(context.Background(), fakeFiles{}, "Rak/other", "main"); err == nil {
		t.Error("a read that failed is not said")
	}
}
