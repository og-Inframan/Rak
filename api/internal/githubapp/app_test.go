package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var testKey = func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
}()

func pkcs1PEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(testKey)})
}

func pkcs8PEM(t *testing.T) []byte {
	raw, err := x509.MarshalPKCS8PrivateKey(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})
}

// fakeGitHub is GitHub's REST API as the App uses it, over a git of its own.
type fakeGitHub struct {
	t   *testing.T
	now func() time.Time

	mu         sync.Mutex
	tokens     int
	tokenLife  time.Duration
	issued     string
	calls      []string
	repos      map[string]*fakeRepo // full name
	refUpdates int
	// emptyFor answers a new repository's ref 409 this many times.
	emptyFor int
	merges   []map[string]any
	prs      map[int]fakePR
	sha      int
}

type fakeRepo struct {
	desc    string
	refs    map[string]string // branch → commit
	commits map[string]fakeCommit
	trees   map[string]map[string]string // tree → path → blob
	blobs   map[string][]byte
}

type fakeCommit struct {
	tree, parent, message string
}

type fakePR struct {
	state  string
	merged bool
	files  int
	sha    string
	// What a pull request RAK opened (ProposeFiles) holds.
	head, base, title, body string
}

func newFakeGitHub(t *testing.T, now func() time.Time) (*fakeGitHub, *httptest.Server) {
	f := &fakeGitHub{t: t, now: now, tokenLife: time.Hour, repos: map[string]*fakeRepo{}, prs: map[int]fakePR{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeGitHub) nextSHA() string {
	f.sha++
	return fmt.Sprintf("%040x", f.sha)
}

func (f *fakeGitHub) newRepo(full, desc string) *fakeRepo {
	r := &fakeRepo{desc: desc, refs: map[string]string{}, commits: map[string]fakeCommit{},
		trees: map[string]map[string]string{}, blobs: map[string][]byte{}}
	readme := []byte("# hello\n")
	b := blobSHA(readme)
	r.blobs[b] = readme
	tree := f.treeOf(r, map[string]string{"README.md": b})
	c := f.nextSHA()
	r.commits[c] = fakeCommit{tree: tree, message: "Initial commit"}
	r.refs["main"] = c
	f.repos[full] = r
	return r
}

// treeOf files the tree under a sha of its content, so the same files are
// the same tree.
func (f *fakeGitHub) treeOf(r *fakeRepo, files map[string]string) string {
	h := sha256.New()
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sortStringsTest(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "%s=%s;", k, files[k])
	}
	sha := fmt.Sprintf("%x", h.Sum(nil))[:40]
	r.trees[sha] = files
	return sha
}

func sortStringsTest(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func (f *fakeGitHub) json(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeGitHub) checkJWT(auth string) bool {
	tok, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok {
		return false
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return false
	}
	head, _ := base64.RawURLEncoding.DecodeString(parts[0])
	if !strings.Contains(string(head), `"RS256"`) {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&testKey.PublicKey, crypto.SHA256, digest[:], sig) != nil {
		return false
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c struct {
		IAT int64  `json:"iat"`
		EXP int64  `json:"exp"`
		ISS string `json:"iss"`
	}
	if json.Unmarshal(raw, &c) != nil || c.ISS != "42" {
		return false
	}
	now := f.now().Unix()
	return c.IAT == now-60 && c.EXP == now+9*60
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
	if r.Header.Get("Accept") != "application/vnd.github+json" || r.Header.Get("X-GitHub-Api-Version") == "" {
		f.json(w, 400, map[string]string{"message": "headers"})
		return
	}
	var body map[string]any
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			f.json(w, 400, map[string]string{"message": "not json"})
			return
		}
	}
	path := r.URL.Path
	if r.Method == http.MethodPost && path == "/app/installations/7/access_tokens" {
		if !f.checkJWT(r.Header.Get("Authorization")) {
			f.json(w, 401, map[string]string{"message": "bad jwt"})
			return
		}
		f.tokens++
		f.issued = "tok-" + strconv.Itoa(f.tokens)
		f.json(w, 201, map[string]any{"token": f.issued, "expires_at": f.now().Add(f.tokenLife).UTC().Format(time.RFC3339)})
		return
	}
	if r.Header.Get("Authorization") != "token "+f.issued || f.issued == "" {
		f.json(w, 401, map[string]string{"message": "Bad credentials"})
		return
	}
	switch {
	case r.Method == http.MethodPost && path == "/orgs/acme/repos":
		name, _ := body["name"].(string)
		if body["private"] != true || body["auto_init"] != true {
			f.json(w, 400, map[string]string{"message": "must be private and initialised"})
			return
		}
		full := "acme/" + name
		if _, ok := f.repos[full]; ok {
			f.json(w, 422, map[string]any{"message": "Repository creation failed.", "errors": []map[string]string{{"message": "name already exists on this account"}}})
			return
		}
		desc, _ := body["description"].(string)
		f.newRepo(full, desc)
		f.json(w, 201, map[string]any{"full_name": full, "default_branch": "main", "html_url": "https://github.com/" + full, "description": desc})
		return
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/repos/") && strings.Count(path, "/") == 3:
		full := strings.TrimPrefix(path, "/repos/")
		repo, ok := f.repos[full]
		if !ok {
			f.json(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		f.json(w, 200, map[string]any{"full_name": full, "default_branch": "main", "html_url": "https://github.com/" + full, "description": repo.desc})
		return
	}
	// The git data API and the pull requests of acme/app.
	rest, ok := strings.CutPrefix(path, "/repos/acme/app/")
	repo := f.repos["acme/app"]
	if !ok || repo == nil {
		f.json(w, 404, map[string]string{"message": "Not Found"})
		return
	}
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(rest, "contents/"):
		c, ok := repo.commits[repo.refs[r.URL.Query().Get("ref")]]
		if !ok {
			f.json(w, 404, map[string]string{"message": "No commit found for the ref"})
			return
		}
		blob, ok := repo.trees[c.tree][strings.TrimPrefix(rest, "contents/")]
		if !ok {
			f.json(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		// GitHub writes the base64 in lines of 60.
		enc := base64.StdEncoding.EncodeToString(repo.blobs[blob])
		var lines []string
		for len(enc) > 60 {
			lines, enc = append(lines, enc[:60]), enc[60:]
		}
		lines = append(lines, enc)
		f.json(w, 200, map[string]any{"type": "file", "encoding": "base64", "content": strings.Join(lines, "\n") + "\n"})
	case r.Method == http.MethodGet && strings.HasPrefix(rest, "git/ref/heads/"):
		if f.emptyFor > 0 {
			f.emptyFor--
			f.json(w, 409, map[string]string{"message": "Git Repository is empty."})
			return
		}
		branch := strings.TrimPrefix(rest, "git/ref/heads/")
		sha, ok := repo.refs[branch]
		if !ok {
			f.json(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		f.json(w, 200, map[string]any{"ref": "refs/heads/" + branch, "object": map[string]string{"sha": sha, "type": "commit"}})
	case r.Method == http.MethodGet && strings.HasPrefix(rest, "commits/"):
		// A commit by its SHA, or a short one.
		short := strings.TrimPrefix(rest, "commits/")
		var found []string
		for sha := range repo.commits {
			if strings.HasPrefix(sha, short) {
				found = append(found, sha)
			}
		}
		if len(found) != 1 {
			f.json(w, 422, map[string]string{"message": "No commit found for SHA: " + short})
			return
		}
		f.json(w, 200, map[string]any{"sha": found[0]})
	case r.Method == http.MethodGet && strings.HasPrefix(rest, "compare/"):
		base, head, _ := strings.Cut(strings.TrimPrefix(rest, "compare/"), "...")
		if _, ok := repo.commits[base]; !ok {
			f.json(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		status := "diverged"
		for c := head; c != ""; c = repo.commits[c].parent {
			if c == base {
				status = "ahead"
				break
			}
		}
		files := []map[string]string{}
		was, is := repo.trees[repo.commits[base].tree], repo.trees[repo.commits[head].tree]
		for p, b := range is {
			if was[p] != b {
				files = append(files, map[string]string{"filename": p})
			}
		}
		for p := range was {
			if _, ok := is[p]; !ok {
				files = append(files, map[string]string{"filename": p})
			}
		}
		f.json(w, 200, map[string]any{"status": status, "files": files})
	case r.Method == http.MethodGet && strings.HasPrefix(rest, "git/commits/"):
		c, ok := repo.commits[strings.TrimPrefix(rest, "git/commits/")]
		if !ok {
			f.json(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		parents := []map[string]string{}
		if c.parent != "" {
			parents = append(parents, map[string]string{"sha": c.parent})
		}
		f.json(w, 200, map[string]any{"tree": map[string]string{"sha": c.tree}, "parents": parents})
	case r.Method == http.MethodGet && strings.HasPrefix(rest, "git/trees/"):
		if r.URL.Query().Get("recursive") != "1" {
			f.json(w, 400, map[string]string{"message": "recursive"})
			return
		}
		files, ok := repo.trees[strings.TrimPrefix(rest, "git/trees/")]
		if !ok {
			f.json(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		var entries []map[string]string
		for p, b := range files {
			entries = append(entries, map[string]string{"path": p, "type": "blob", "sha": b, "mode": "100644"})
		}
		f.json(w, 200, map[string]any{"tree": entries, "truncated": false})
	case r.Method == http.MethodPost && rest == "git/blobs":
		raw, err := base64.StdEncoding.DecodeString(body["content"].(string))
		if err != nil || body["encoding"] != "base64" {
			f.json(w, 400, map[string]string{"message": "blob"})
			return
		}
		b := blobSHA(raw)
		repo.blobs[b] = raw
		f.json(w, 201, map[string]string{"sha": b})
	case r.Method == http.MethodPost && rest == "git/trees":
		base, ok := repo.trees[body["base_tree"].(string)]
		if !ok {
			f.json(w, 422, map[string]string{"message": "base tree"})
			return
		}
		files := map[string]string{}
		for p, b := range base {
			files[p] = b
		}
		for _, e := range body["tree"].([]any) {
			m := e.(map[string]any)
			if m["mode"] != "100644" || m["type"] != "blob" {
				f.json(w, 422, map[string]string{"message": "entry"})
				return
			}
			// An entry of a null blob takes its path out, as GitHub's does.
			if v, named := m["sha"]; named && v == nil {
				if _, hasContent := m["content"]; hasContent {
					f.json(w, 422, map[string]string{"message": "sha or content"})
					return
				}
				delete(files, m["path"].(string))
				continue
			}
			// An entry names its blob, or carries its content, which GitHub
			// makes the blob of; never both.
			sha, hasSHA := m["sha"].(string)
			content, hasContent := m["content"].(string)
			switch {
			case hasSHA == hasContent:
				f.json(w, 422, map[string]string{"message": "sha or content"})
				return
			case hasContent:
				sha = blobSHA([]byte(content))
				repo.blobs[sha] = []byte(content)
			}
			files[m["path"].(string)] = sha
		}
		f.json(w, 201, map[string]string{"sha": f.treeOf(repo, files)})
	case r.Method == http.MethodPost && rest == "git/commits":
		parents := body["parents"].([]any)
		c := f.nextSHA()
		repo.commits[c] = fakeCommit{tree: body["tree"].(string), parent: parents[0].(string), message: body["message"].(string)}
		f.json(w, 201, map[string]string{"sha": c})
	case r.Method == http.MethodPatch && strings.HasPrefix(rest, "git/refs/heads/"):
		branch := strings.TrimPrefix(rest, "git/refs/heads/")
		sha := body["sha"].(string)
		if body["force"] == true {
			if _, ok := repo.refs[branch]; !ok {
				f.json(w, 422, map[string]string{"message": "Reference does not exist"})
				return
			}
			f.refUpdates++
			repo.refs[branch] = sha
			f.json(w, 200, map[string]any{"object": map[string]string{"sha": sha}})
			return
		}
		if body["force"] != false || repo.commits[sha].parent != repo.refs[branch] {
			f.json(w, 422, map[string]string{"message": "Update is not a fast forward"})
			return
		}
		f.refUpdates++
		repo.refs[branch] = sha
		f.json(w, 200, map[string]any{"object": map[string]string{"sha": sha}})
	case r.Method == http.MethodGet && strings.HasPrefix(rest, "pulls/") && !strings.Contains(strings.TrimPrefix(rest, "pulls/"), "/"):
		n, _ := strconv.Atoi(strings.TrimPrefix(rest, "pulls/"))
		pr, ok := f.prs[n]
		if !ok {
			f.json(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		mergeable := true
		f.json(w, 200, map[string]any{
			"number": n, "state": pr.state, "merged": pr.merged, "mergeable": mergeable,
			"merge_commit_sha": pr.sha, "title": "Build the app", "head": map[string]string{"sha": "head1"},
		})
	case r.Method == http.MethodGet && strings.HasSuffix(rest, "/files"):
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rest, "pulls/"), "/files"))
		q := r.URL.Query()
		per, _ := strconv.Atoi(q.Get("per_page"))
		page, _ := strconv.Atoi(q.Get("page"))
		if per != 100 || page < 1 {
			f.json(w, 400, map[string]string{"message": "paging"})
			return
		}
		pr := f.prs[n]
		var files []map[string]string
		for i := (page - 1) * per; i < pr.files && i < page*per; i++ {
			files = append(files, map[string]string{"filename": fmt.Sprintf("f%03d.go", i)})
		}
		if files == nil {
			files = []map[string]string{}
		}
		f.json(w, 200, files)
	case r.Method == http.MethodPut && strings.HasSuffix(rest, "/merge"):
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rest, "pulls/"), "/merge"))
		f.merges = append(f.merges, body)
		pr := f.prs[n]
		if pr.state != "open" {
			f.json(w, 405, map[string]string{"message": "Pull Request is not mergeable"})
			return
		}
		pr.state, pr.merged, pr.sha = "closed", true, "abc1234def"
		f.prs[n] = pr
		f.json(w, 200, map[string]any{"sha": pr.sha, "merged": true, "message": "Pull Request successfully merged"})
	case r.Method == http.MethodPost && rest == "git/refs":
		ref, _ := body["ref"].(string)
		branch, ok := strings.CutPrefix(ref, "refs/heads/")
		sha, _ := body["sha"].(string)
		if _, there := repo.commits[sha]; !ok || !there {
			f.json(w, 422, map[string]string{"message": "Invalid request"})
			return
		}
		if _, there := repo.refs[branch]; there {
			f.json(w, 422, map[string]string{"message": "Reference already exists"})
			return
		}
		repo.refs[branch] = sha
		f.json(w, 201, map[string]any{"ref": ref, "object": map[string]string{"sha": sha}})
	case r.Method == http.MethodGet && rest == "pulls":
		q := r.URL.Query()
		owner, head, _ := strings.Cut(q.Get("head"), ":")
		if owner != "acme" || q.Get("state") != "all" {
			f.json(w, 400, map[string]string{"message": "head and state"})
			return
		}
		list := []map[string]any{}
		for n := len(f.prs) + 100; n > 0; n-- {
			pr, ok := f.prs[n]
			if !ok || pr.head != head {
				continue
			}
			merged := any(nil)
			if pr.merged {
				merged = "2026-12-09T10:00:00Z"
			}
			list = append(list, map[string]any{"number": n, "state": pr.state, "merged_at": merged,
				"html_url": fmt.Sprintf("https://github.com/acme/app/pull/%d", n), "head": map[string]string{"ref": pr.head}})
		}
		f.json(w, 200, list)
	case r.Method == http.MethodPost && rest == "pulls":
		head, _ := body["head"].(string)
		base, _ := body["base"].(string)
		if _, ok := repo.refs[head]; !ok || repo.refs[head] == repo.refs[base] {
			f.json(w, 422, map[string]string{"message": "No commits between " + base + " and " + head})
			return
		}
		for _, pr := range f.prs {
			if pr.head == head && pr.state == "open" {
				f.json(w, 422, map[string]string{"message": "A pull request already exists"})
				return
			}
		}
		n := len(f.prs) + 1
		title, _ := body["title"].(string)
		text, _ := body["body"].(string)
		f.prs[n] = fakePR{state: "open", head: head, base: base, title: title, body: text}
		f.json(w, 201, map[string]any{"number": n, "state": "open", "html_url": fmt.Sprintf("https://github.com/acme/app/pull/%d", n)})
	default:
		f.json(w, 404, map[string]string{"message": "Not Found: " + r.Method + " " + rest})
	}
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestApp(t *testing.T, key []byte) (*App, *fakeGitHub, *testClock) {
	t.Helper()
	clock := &testClock{t: time.Unix(1_800_000_000, 0)}
	f, srv := newFakeGitHub(t, clock.now)
	gh, err := NewApp(Config{AppID: 42, InstallationID: 7, PrivateKeyPEM: key, Org: "acme", APIURL: srv.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	a := gh.(*App)
	a.now = clock.now
	a.sleep = func(context.Context, time.Duration) error { return nil }
	return a, f, clock
}

func TestNewAppRefusesWhatItCannotUse(t *testing.T) {
	cases := map[string]Config{
		"no app id":       {InstallationID: 7, PrivateKeyPEM: pkcs1PEM(), Org: "acme"},
		"no installation": {AppID: 42, PrivateKeyPEM: pkcs1PEM(), Org: "acme"},
		"no org":          {AppID: 42, InstallationID: 7, PrivateKeyPEM: pkcs1PEM()},
		"no key":          {AppID: 42, InstallationID: 7, Org: "acme"},
		"not a key":       {AppID: 42, InstallationID: 7, Org: "acme", PrivateKeyPEM: []byte("-----BEGIN RSA PRIVATE KEY-----\nAAAA\n-----END RSA PRIVATE KEY-----\n")},
	}
	for name, cfg := range cases {
		if _, err := NewApp(cfg); err == nil {
			t.Errorf("%s: NewApp took it", name)
		}
	}
}

func TestTheInstallationTokenIsKeptUntilFiveMinutesBeforeItEnds(t *testing.T) {
	for _, key := range map[string][]byte{"pkcs1": pkcs1PEM(), "pkcs8": pkcs8PEM(t)} {
		a, f, clock := newTestApp(t, key)
		ctx := context.Background()
		f.newRepo("acme/app", "x")
		f.prs[1] = fakePR{state: "open", files: 1}
		for i := 0; i < 3; i++ {
			if _, err := a.PullRequest(ctx, "acme/app", 1); err != nil {
				t.Fatal(err)
			}
		}
		if f.tokens != 1 {
			t.Fatalf("tokens = %d, want 1 kept", f.tokens)
		}
		clock.add(54 * time.Minute) // 6 minutes left
		if _, err := a.PullRequest(ctx, "acme/app", 1); err != nil {
			t.Fatal(err)
		}
		if f.tokens != 1 {
			t.Fatalf("tokens = %d with six minutes left, want 1", f.tokens)
		}
		clock.add(2 * time.Minute) // 4 minutes left
		if _, err := a.PullRequest(ctx, "acme/app", 1); err != nil {
			t.Fatal(err)
		}
		if f.tokens != 2 {
			t.Fatalf("tokens = %d with four minutes left, want a new one", f.tokens)
		}
	}
}

func TestATokenRefusedIsReplacedOnce(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	f.newRepo("acme/app", "x")
	f.prs[1] = fakePR{state: "open"}
	if _, err := a.PullRequest(context.Background(), "acme/app", 1); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.issued = "revoked-elsewhere"
	f.mu.Unlock()
	if _, err := a.PullRequest(context.Background(), "acme/app", 1); err != nil {
		t.Fatalf("a revoked token was not replaced: %v", err)
	}
	if f.tokens != 2 {
		t.Fatalf("tokens = %d, want 2", f.tokens)
	}
}

func TestCreateRepo(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	repo, err := a.CreateRepo(ctx, "bakery", "Made by RAK for Bakery.")
	if err != nil {
		t.Fatal(err)
	}
	if repo.FullName != "acme/bakery" || repo.DefaultBranch != "main" || repo.HTMLURL == "" {
		t.Fatalf("repo = %+v", repo)
	}
	// Again: RAK's own is returned.
	again, err := a.CreateRepo(ctx, "bakery", "Made by RAK for Bakery.")
	if err != nil || again.FullName != "acme/bakery" {
		t.Fatalf("again = %+v, %v", again, err)
	}
	// A description without the mark is given it.
	if _, err := a.CreateRepo(ctx, "plain", "A shop"); err != nil {
		t.Fatal(err)
	}
	if d := f.repos["acme/plain"].desc; !strings.Contains(d, MadeByRAK) {
		t.Fatalf("description %q does not say RAK made it", d)
	}
	// One a person made is refused.
	f.newRepo("acme/theirs", "Our own thing")
	if _, err := a.CreateRepo(ctx, "theirs", "Made by RAK for Theirs."); err == nil || !strings.Contains(err.Error(), "RAK did not make it") {
		t.Fatalf("someone else's repository was taken: %v", err)
	}
	if !contains(f.calls, "POST /orgs/acme/repos") || !contains(f.calls, "GET /repos/acme/theirs") {
		t.Fatalf("calls = %v", f.calls)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestPutFilesMakesOneCommitAndLeavesWhatIsThere(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	repo := f.newRepo("acme/app", "Made by RAK")
	f.emptyFor = 2 // a repository made a moment ago
	start := repo.refs["main"]
	files := map[string][]byte{"SPEC.md": []byte("# Spec\n"), "inframan.yaml": []byte("version: v1\n"), "README.md": []byte("# hello\n")}
	sha, err := a.PutFiles(ctx, "acme/app", "main", files, "RAK: the template")
	if err != nil {
		t.Fatal(err)
	}
	if sha == start || repo.refs["main"] != sha || f.refUpdates != 1 {
		t.Fatalf("sha %s, head %s, updates %d", sha, repo.refs["main"], f.refUpdates)
	}
	c := repo.commits[sha]
	if c.parent != start || c.message != "RAK: the template" {
		t.Fatalf("commit = %+v", c)
	}
	tree := repo.trees[c.tree]
	if string(repo.blobs[tree["SPEC.md"]]) != "# Spec\n" || string(repo.blobs[tree["inframan.yaml"]]) != "version: v1\n" {
		t.Fatalf("tree = %v", tree)
	}
	// Text goes in the tree itself: no blob written, and one tree.
	if n := f.count("POST /repos/acme/app/git/blobs"); n != 0 {
		t.Fatalf("blobs written = %d, want 0", n)
	}
	if n := f.count("POST /repos/acme/app/git/trees"); n != 1 {
		t.Fatalf("trees written = %d, want 1", n)
	}
	// Nothing changed: no commit, the head answered.
	again, err := a.PutFiles(ctx, "acme/app", "main", files, "RAK: the template")
	if err != nil || again != sha || f.refUpdates != 1 {
		t.Fatalf("again = %s, %v, updates %d", again, err, f.refUpdates)
	}
	// One file changed: one more commit, on the last.
	files["SPEC.md"] = []byte("# Spec v2\n")
	third, err := a.PutFiles(ctx, "acme/app", "main", files, "RAK: v2")
	if err != nil || third == sha || repo.commits[third].parent != sha {
		t.Fatalf("third = %s, %v", third, err)
	}
}

func (f *fakeGitHub) count(call string) int {
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

// A hundred files make three requests that write, whatever their number:
// the tree, the commit and the ref. What is not text is a blob of its own.
func TestPutFilesWritesTextInTheTree(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	repo := f.newRepo("acme/app", "Made by RAK")
	files := map[string][]byte{"logo.png": {0x89, 'P', 'N', 'G', 0, 1, 2}, "bad.txt": {0xff, 0xfe, 'a'}}
	for i := 0; i < 100; i++ {
		files[fmt.Sprintf("src/f%03d.js", i)] = []byte(fmt.Sprintf("export const n = %d; // é\n", i))
	}
	sha, err := a.PutFiles(ctx, "acme/app", "main", files, "RAK: the template")
	if err != nil {
		t.Fatal(err)
	}
	if n := f.count("POST /repos/acme/app/git/blobs"); n != 2 {
		t.Fatalf("blobs written = %d, want the two that are not text", n)
	}
	tree := repo.trees[repo.commits[sha].tree]
	for name, want := range files {
		if got := repo.blobs[tree[name]]; !bytes.Equal(got, want) {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
}

// CommitFiles takes paths out in the commit that puts the others: one the
// branch has is deleted, one it has not passed over, and one put too is put.
func TestCommitFilesRemovesInTheSameCommit(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	repo := f.newRepo("acme/app", "Made by RAK")
	start, err := a.PutFiles(ctx, "acme/app", "main", map[string][]byte{
		"backend/main.go": []byte("package main\n"), "backend/go.mod": []byte("module app\n"), "README.md": []byte("# app\n"),
	}, "RAK: the template")
	if err != nil {
		t.Fatal(err)
	}
	sha, err := a.CommitFiles(ctx, "acme/app", "main", map[string][]byte{
		"backend/app.yaml": []byte("app: app\n"), "README.md": []byte("# app, again\n"),
	}, []string{"backend/main.go", "backend/go.mod", "backend/go.mod", "backend/not-there.go", "README.md"}, "RAK: the engine")
	if err != nil {
		t.Fatal(err)
	}
	c := repo.commits[sha]
	if c.parent != start || c.message != "RAK: the engine" {
		t.Fatalf("commit = %+v", c)
	}
	tree := repo.trees[c.tree]
	if _, ok := tree["backend/main.go"]; ok {
		t.Fatalf("backend/main.go is still there: %v", tree)
	}
	if _, ok := tree["backend/go.mod"]; ok {
		t.Fatalf("backend/go.mod is still there: %v", tree)
	}
	if string(repo.blobs[tree["backend/app.yaml"]]) != "app: app\n" || string(repo.blobs[tree["README.md"]]) != "# app, again\n" {
		t.Fatalf("tree = %v", tree)
	}
	if n := f.count("POST /repos/acme/app/git/trees"); n != 2 {
		t.Fatalf("trees written = %d, want one a commit", n)
	}
	// Nothing left to put or take out: no commit.
	again, err := a.CommitFiles(ctx, "acme/app", "main", map[string][]byte{"backend/app.yaml": []byte("app: app\n")},
		[]string{"backend/main.go"}, "RAK: the engine")
	if err != nil || again != sha {
		t.Fatalf("again = %s, %v", again, err)
	}
}

func TestPutFilesOnABranchThatIsNotThere(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	f.newRepo("acme/app", "Made by RAK")
	if _, err := a.PutFiles(context.Background(), "acme/app", "trunk", map[string][]byte{"a": []byte("b")}, "m"); StatusOf(err) != 404 {
		t.Fatalf("err = %v", err)
	}
	if _, err := a.PutFiles(context.Background(), "not-a-repo", "main", nil, "m"); err == nil {
		t.Fatal("a repo with no owner was taken")
	}
}

func TestPullRequestPagesItsFiles(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	f.newRepo("acme/app", "Made by RAK")
	f.prs[5] = fakePR{state: "open", files: 230, sha: "testmerge"}
	pr, err := a.PullRequest(context.Background(), "acme/app", 5)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 5 || pr.State != "open" || pr.Merged || pr.Mergeable == nil || !*pr.Mergeable || pr.HeadSHA != "head1" || pr.Title != "Build the app" {
		t.Fatalf("pr = %+v", pr)
	}
	if pr.MergeSHA != "" {
		t.Fatalf("an open pull request's test merge %q was taken as its merge", pr.MergeSHA)
	}
	if len(pr.Files) != 230 || pr.Files[0] != "f000.go" || pr.Files[229] != "f229.go" {
		t.Fatalf("files = %d", len(pr.Files))
	}
	pages := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "GET /repos/acme/app/pulls/5/files?") {
			pages++
		}
	}
	if pages != 3 {
		t.Fatalf("pages = %d", pages)
	}
	// A pull request with exactly a page's files reads one more, empty page.
	f.prs[6] = fakePR{state: "open", files: 100}
	pr6, err := a.PullRequest(context.Background(), "acme/app", 6)
	if err != nil || len(pr6.Files) != 100 {
		t.Fatalf("pr6 = %d files, %v", len(pr6.Files), err)
	}
}

func TestMergePullRequestSquashes(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	f.newRepo("acme/app", "Made by RAK")
	f.prs[5] = fakePR{state: "open", files: 3}
	sha, err := a.MergePullRequest(context.Background(), "acme/app", 5, "Build the app (#5)")
	if err != nil || sha != "abc1234def" {
		t.Fatalf("sha = %q, %v", sha, err)
	}
	if m := f.merges[0]; m["merge_method"] != "squash" || m["commit_title"] != "Build the app (#5)" {
		t.Fatalf("merge = %v", m)
	}
	pr, err := a.PullRequest(context.Background(), "acme/app", 5)
	if err != nil || !pr.Merged || pr.MergeSHA != "abc1234def" {
		t.Fatalf("after: %+v, %v", pr, err)
	}
	if _, err := a.MergePullRequest(context.Background(), "acme/app", 5, ""); StatusOf(err) != 405 {
		t.Fatalf("a second merge: %v", err)
	}
}

func TestRevertHeadPutsTheBranchBackAsItWas(t *testing.T) {
	a, f, _ := newTestApp(t, pkcs1PEM())
	ctx := context.Background()
	repo := f.newRepo("acme/app", "Made by RAK")
	before, err := a.PutFiles(ctx, "acme/app", "main", map[string][]byte{"main.go": []byte("package main\n")}, "the Go server")
	if err != nil {
		t.Fatal(err)
	}
	moved, err := a.PutFiles(ctx, "acme/app", "main", map[string][]byte{"backend/app.yaml": []byte("app: bakery\n")}, "Move to rak-engine (#4)")
	if err != nil {
		t.Fatal(err)
	}
	back, err := a.RevertHead(ctx, "acme/app", "main", moved, "RAK: put back")
	if err != nil {
		t.Fatal(err)
	}
	c := repo.commits[back]
	if back == moved || repo.refs["main"] != back || c.parent != moved || c.message != "RAK: put back" {
		t.Fatalf("the revert %s %+v, head %s", back, c, repo.refs["main"])
	}
	if c.tree != repo.commits[before].tree {
		t.Fatal("the revert's tree is not the tree before the move")
	}
	// Another commit since: refused, the branch left as it is.
	if _, err := a.RevertHead(ctx, "acme/app", "main", moved, "RAK: put back"); StatusOf(err) != http.StatusConflict {
		t.Fatalf("a branch that moved on was put back: %v", err)
	}
	if repo.refs["main"] != back {
		t.Fatal("a refused revert moved the branch")
	}
}
