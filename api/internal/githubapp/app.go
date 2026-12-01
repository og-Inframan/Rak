package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type Config struct {
	AppID          int64
	InstallationID int64
	// PrivateKeyPEM is the App's private key.
	PrivateKeyPEM []byte
	// Org is the organization the App makes repositories in.
	Org string
	// APIURL is https://api.github.com unless set (tests).
	APIURL string
	// HTTPClient is the client every call goes through (30 s time-out unless
	// set).
	HTTPClient *http.Client
}

// MadeByRAK is in the description of every repository RAK makes: how
// CreateRepo tells a repository of its own from one a person made under the
// same name.
const MadeByRAK = "Made by RAK"

// Error is an answer of GitHub's that is not 2xx.
type Error struct {
	Method  string
	Path    string
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("github: %s %s: %d %s", e.Method, e.Path, e.Status, e.Message)
}

// HTTPStatus is GitHub's status of the answer.
func (e *Error) HTTPStatus() int { return e.Status }

// StatusOf is an error's HTTP status from GitHub, or 0.
func StatusOf(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// NewApp is GitHub as the App's installation.
func NewApp(cfg Config) (GitHub, error) {
	if cfg.AppID == 0 || cfg.InstallationID == 0 {
		return nil, errors.New("githubapp: the App's ID and its installation's ID are both needed")
	}
	if cfg.Org == "" {
		return nil, errors.New("githubapp: the organization the App makes repositories in is needed")
	}
	key, err := parsePrivateKey(cfg.PrivateKeyPEM)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(cfg.APIURL, "/")
	if base == "" {
		base = "https://api.github.com"
	}
	if _, err := url.Parse(base); err != nil {
		return nil, fmt.Errorf("githubapp: API URL %q: %w", cfg.APIURL, err)
	}
	h := cfg.HTTPClient
	if h == nil {
		h = &http.Client{Timeout: 30 * time.Second}
	}
	return &App{
		appID: cfg.AppID, installation: cfg.InstallationID, org: cfg.Org,
		key: key, base: base, http: h,
		now:   time.Now,
		sleep: sleepCtx,
	}, nil
}

// App is the GitHub App's installation in its organization.
type App struct {
	appID        int64
	installation int64
	org          string
	key          *rsa.PrivateKey
	base         string
	http         *http.Client

	// now and sleep are the clock (tests replace them).
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error

	mu      sync.Mutex
	token   string
	expires time.Time
}

func parsePrivateKey(raw []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(bytes.TrimSpace(raw))
	if block == nil {
		return nil, errors.New("githubapp: the App's private key is not PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("githubapp: the App's private key does not parse: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("githubapp: the App's private key is not an RSA key")
	}
	return rk, nil
}

// jwt is the App's own token: RS256, issued a minute back (GitHub's clock may
// be behind), good for nine minutes (GitHub takes ten at most).
func (a *App) jwt() (string, error) {
	now := a.now()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": strconv.FormatInt(a.appID, 10),
	})
	if err != nil {
		return "", err
	}
	signing := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("githubapp: sign the App's token: %w", err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// installationToken is the installation's token, kept until five minutes
// before it expires.
func (a *App) installationToken(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" && a.now().Before(a.expires.Add(-5*time.Minute)) {
		return a.token, nil
	}
	jwt, err := a.jwt()
	if err != nil {
		return "", err
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", a.installation)
	if err := a.send(ctx, http.MethodPost, path, "Bearer "+jwt, nil, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", errors.New("githubapp: GitHub gave the installation no token")
	}
	a.token, a.expires = out.Token, out.ExpiresAt
	if a.expires.IsZero() {
		a.expires = a.now().Add(time.Hour)
	}
	return a.token, nil
}

// Token is the installation's token now, made again five minutes before it
// ends: what RAK's reader of public repositories asks GitHub's API with
// (internal/reference), for the installation's rate limit.
func (a *App) Token(ctx context.Context) (string, error) { return a.installationToken(ctx) }

// call is a request as the installation.
func (a *App) call(ctx context.Context, method, path string, body, out any) error {
	tok, err := a.installationToken(ctx)
	if err != nil {
		return err
	}
	err = a.send(ctx, method, path, "token "+tok, body, out)
	if StatusOf(err) == http.StatusUnauthorized {
		// The token was revoked or ran out early: one more, with a new one.
		a.mu.Lock()
		a.token = ""
		a.mu.Unlock()
		if tok, err = a.installationToken(ctx); err != nil {
			return err
		}
		err = a.send(ctx, method, path, "token "+tok, body, out)
	}
	return err
}

func (a *App) send(ctx context.Context, method, path, auth string, body, out any) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "rak")
	req.Header.Set("Authorization", auth)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return fmt.Errorf("github: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("github: %s %s: read the answer: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := &Error{Method: method, Path: path, Status: resp.StatusCode}
		var msg struct {
			Message string `json:"message"`
			Errors  []struct {
				Message string `json:"message"`
				Code    string `json:"code"`
			} `json:"errors"`
		}
		if json.Unmarshal(raw, &msg) == nil && msg.Message != "" {
			e.Message = msg.Message
			for _, d := range msg.Errors {
				if d.Message != "" {
					e.Message += ": " + d.Message
				} else if d.Code != "" {
					e.Message += ": " + d.Code
				}
			}
		} else {
			e.Message = strings.TrimSpace(string(raw))
			if len(e.Message) > 300 {
				e.Message = e.Message[:300]
			}
		}
		return e
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("github: %s %s: decode the answer: %w", method, path, err)
	}
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type repoAnswer struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	HTMLURL       string `json:"html_url"`
	Description   string `json:"description"`
}

func (r repoAnswer) repo() Repo {
	return Repo{FullName: r.FullName, DefaultBranch: r.DefaultBranch, HTMLURL: r.HTMLURL}
}

// CreateRepo makes a private repository in the organization, with one commit
// on its default branch. One of that name already there is returned when its
// description says RAK made it, and refused when not.
func (a *App) CreateRepo(ctx context.Context, name, description string) (Repo, error) {
	if !strings.Contains(description, MadeByRAK) {
		description = strings.TrimSpace(strings.TrimSpace(description) + " (" + MadeByRAK + ")")
	}
	var made repoAnswer
	err := a.call(ctx, http.MethodPost, "/orgs/"+url.PathEscape(a.org)+"/repos", map[string]any{
		"name": name, "description": description, "private": true, "auto_init": true,
	}, &made)
	if err == nil {
		return made.repo(), nil
	}
	if StatusOf(err) != http.StatusUnprocessableEntity {
		return Repo{}, err
	}
	// 422: the name is taken (or invalid). One RAK made is RAK's to use again.
	var there repoAnswer
	if gerr := a.call(ctx, http.MethodGet, "/repos/"+url.PathEscape(a.org)+"/"+url.PathEscape(name), nil, &there); gerr != nil {
		if StatusOf(gerr) == http.StatusNotFound {
			return Repo{}, err
		}
		return Repo{}, gerr
	}
	if !strings.Contains(there.Description, MadeByRAK) {
		return Repo{}, fmt.Errorf("githubapp: %s/%s already exists and RAK did not make it", a.org, name)
	}
	return there.repo(), nil
}

// blobSHA is git's ID of a file's content.
func blobSHA(content []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(content))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

func repoPath(repo string) (string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("githubapp: %q is not owner/name", repo)
	}
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name), nil
}

// PutFiles commits files to branch in one commit through the Git data API,
// and returns the branch's commit. Files whose content is already there are
// left; when nothing differs no commit is made and the branch's head is
// returned.
//
// A text file's content goes in the tree itself, which GitHub makes its blob
// of: a new repository's template is about a hundred files, and a blob
// written for each would pass GitHub's limit of 80 requests that make
// content a minute. A file that is not UTF-8 text, or past what one tree
// takes inline (inlineFileMax, inlineTotalMax), is a blob of its own.
func (a *App) PutFiles(ctx context.Context, repo, branch string, files map[string][]byte, message string) (string, error) {
	return a.CommitFiles(ctx, repo, branch, files, nil, message)
}

// CommitFiles is PutFiles that also deletes each path of remove the branch
// has, in the same commit (a tree entry of no blob takes a path out).
func (a *App) CommitFiles(ctx context.Context, repo, branch string, files map[string][]byte, remove []string, message string) (string, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return "", err
	}
	var lastErr error
	for try := 0; try < 3; try++ {
		sha, err := a.putFilesOnce(ctx, rp, branch, files, remove, message)
		if err == nil {
			return sha, nil
		}
		lastErr = err
		// The branch moved under the commit (422 on the ref's update): make
		// it again on the new head.
		var moved errMoved
		if !errors.As(err, &moved) {
			return "", err
		}
	}
	return "", lastErr
}

type errMoved struct{ err error }

func (e errMoved) Error() string { return e.err.Error() }
func (e errMoved) Unwrap() error { return e.err }

func (a *App) putFilesOnce(ctx context.Context, rp, branch string, files map[string][]byte, remove []string, message string) (string, error) {
	refPath := rp + "/git/ref/heads/" + escapeRef(branch)
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	// A repository made a moment ago may not have its first commit's ref yet.
	for wait := 0; ; wait++ {
		err := a.call(ctx, http.MethodGet, refPath, nil, &ref)
		if err == nil {
			break
		}
		if st := StatusOf(err); (st == http.StatusNotFound || st == http.StatusConflict) && wait < 5 {
			if serr := a.sleep(ctx, time.Duration(wait+1)*time.Second); serr != nil {
				return "", serr
			}
			continue
		}
		return "", err
	}
	head := ref.Object.SHA
	var commit struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/git/commits/"+head, nil, &commit); err != nil {
		return "", err
	}
	baseTree := commit.Tree.SHA

	var tree struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"tree"`
		Truncated bool `json:"truncated"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/git/trees/"+baseTree+"?recursive=1", nil, &tree); err != nil {
		return "", err
	}
	have := map[string]string{}
	for _, e := range tree.Tree {
		if e.Type == "blob" {
			have[e.Path] = e.SHA
		}
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var entries []map[string]any
	inline := 0
	for _, p := range paths {
		content := files[p]
		if !tree.Truncated && have[p] == blobSHA(content) {
			continue
		}
		if inlineable(content) && len(content) <= inlineFileMax && inline+len(content) <= inlineTotalMax {
			inline += len(content)
			entries = append(entries, map[string]any{"path": p, "mode": "100644", "type": "blob", "content": string(content)})
			continue
		}
		var blob struct {
			SHA string `json:"sha"`
		}
		if err := a.call(ctx, http.MethodPost, rp+"/git/blobs", map[string]any{
			"content": base64.StdEncoding.EncodeToString(content), "encoding": "base64",
		}, &blob); err != nil {
			return "", err
		}
		entries = append(entries, map[string]any{"path": p, "mode": "100644", "type": "blob", "sha": blob.SHA})
	}
	gone := append([]string{}, remove...)
	sort.Strings(gone)
	for i, p := range gone {
		if _, put := files[p]; put || (i > 0 && gone[i-1] == p) {
			continue
		}
		if _, there := have[p]; !there {
			// Not on the branch (as far as its tree is listed): deleting it
			// would be refused.
			continue
		}
		// A blob of null takes the path out of the tree.
		entries = append(entries, map[string]any{"path": p, "mode": "100644", "type": "blob", "sha": nil})
	}
	if len(entries) == 0 {
		return head, nil
	}
	var newTree struct {
		SHA string `json:"sha"`
	}
	if err := a.call(ctx, http.MethodPost, rp+"/git/trees", map[string]any{"base_tree": baseTree, "tree": entries}, &newTree); err != nil {
		return "", err
	}
	if newTree.SHA == baseTree {
		return head, nil
	}
	var made struct {
		SHA string `json:"sha"`
	}
	if err := a.call(ctx, http.MethodPost, rp+"/git/commits", map[string]any{
		"message": message, "tree": newTree.SHA, "parents": []string{head},
	}, &made); err != nil {
		return "", err
	}
	if err := a.call(ctx, http.MethodPatch, rp+"/git/refs/heads/"+escapeRef(branch), map[string]any{
		"sha": made.SHA, "force": false,
	}, nil); err != nil {
		if StatusOf(err) == http.StatusUnprocessableEntity {
			return "", errMoved{err}
		}
		return "", err
	}
	return made.SHA, nil
}

// What one tree takes inline: a file of 1 MiB at most, 4 MiB in all.
const (
	inlineFileMax  = 1 << 20
	inlineTotalMax = 4 << 20
)

// inlineable says content is text a tree's entry carries as it is: UTF-8,
// with no NUL.
func inlineable(content []byte) bool {
	return utf8.Valid(content) && bytes.IndexByte(content, 0) < 0
}

// escapeRef escapes each segment of a branch name.
func escapeRef(branch string) string {
	parts := strings.Split(branch, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// filesPerPage is how many of a pull request's files GitHub gives a page,
// at most; it gives 3000 in all.
const filesPerPage = 100

// PullRequest is a pull request with the paths it changes.
func (a *App) PullRequest(ctx context.Context, repo string, number int) (PullRequest, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return PullRequest{}, err
	}
	var pr struct {
		Number         int    `json:"number"`
		State          string `json:"state"`
		Merged         bool   `json:"merged"`
		Mergeable      *bool  `json:"mergeable"`
		MergeCommitSHA string `json:"merge_commit_sha"`
		Title          string `json:"title"`
		Head           struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/pulls/"+strconv.Itoa(number), nil, &pr); err != nil {
		return PullRequest{}, err
	}
	out := PullRequest{
		Number: pr.Number, State: pr.State, Merged: pr.Merged, Mergeable: pr.Mergeable,
		HeadSHA: pr.Head.SHA, Title: pr.Title, Files: []string{},
	}
	if pr.Merged {
		// Before a merge GitHub's merge_commit_sha is a test merge's.
		out.MergeSHA = pr.MergeCommitSHA
	}
	for page := 1; page <= 30; page++ {
		var files []struct {
			Filename string `json:"filename"`
		}
		path := fmt.Sprintf("%s/pulls/%d/files?per_page=%d&page=%d", rp, number, filesPerPage, page)
		if err := a.call(ctx, http.MethodGet, path, nil, &files); err != nil {
			return PullRequest{}, err
		}
		for _, f := range files {
			out.Files = append(out.Files, f.Filename)
		}
		if len(files) < filesPerPage {
			break
		}
	}
	return out, nil
}

// File is a file's content on branch, through the contents API: a file of
// 1 MiB at most, which inframan.yaml and every file RAK reads are.
func (a *App) File(ctx context.Context, repo, branch, path string) ([]byte, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	path = strings.Trim(path, "/")
	if path == "" || strings.Contains(path, "..") {
		return nil, fmt.Errorf("githubapp: %q is not a file's path", path)
	}
	var out struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/contents/"+escapeRef(path)+"?ref="+url.QueryEscape(branch), nil, &out); err != nil {
		return nil, err
	}
	if out.Type != "file" {
		return nil, fmt.Errorf("githubapp: %s in %s is a %s, not a file", path, repo, out.Type)
	}
	if out.Encoding != "base64" {
		return nil, fmt.Errorf("githubapp: %s in %s is too large to read through the contents API", path, repo)
	}
	// GitHub breaks its base64 into lines.
	content, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(out.Content), ""))
	if err != nil {
		return nil, fmt.Errorf("githubapp: %s in %s: its content does not decode: %w", path, repo, err)
	}
	return content, nil
}

// Entry is a file or a folder of a repository's folder, as Dir lists it:
// its path, git's id of it (a file's blob) and its size in bytes.
type Entry struct {
	Path string `json:"path"`
	Type string `json:"type"` // file, dir, symlink or submodule
	SHA  string `json:"sha"`
	Size int    `json:"size"`
}

// Dir lists a folder of the repository at ref (a branch, or a commit),
// through the contents API (its first 1,000 entries); an *Error of status 404
// where the repository, the ref or the folder is not there.
func (a *App) Dir(ctx context.Context, repo, ref, path string) ([]Entry, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	path = strings.Trim(path, "/")
	if path == "" || strings.Contains(path, "..") {
		return nil, fmt.Errorf("githubapp: %q is not a folder's path", path)
	}
	var out []Entry
	if err := a.call(ctx, http.MethodGet, rp+"/contents/"+escapeRef(path)+"?ref="+url.QueryEscape(ref), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// BlobSHA is git's id of a file of content, as Dir names one.
func BlobSHA(content []byte) string { return blobSHA(content) }

// BranchHead is the commit branch's head is at: what RAK's investigator ran
// on, which ChangedFiles compares with later.
func (a *App) BranchHead(ctx context.Context, repo, branch string) (string, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return "", err
	}
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/git/ref/heads/"+escapeRef(branch), nil, &ref); err != nil {
		return "", err
	}
	if ref.Object.SHA == "" {
		return "", fmt.Errorf("githubapp: %s's %s names no commit", repo, branch)
	}
	return ref.Object.SHA, nil
}

// maxCompareFiles is the most files GitHub lists of a comparison: one that
// lists as many may have changed more.
const maxCompareFiles = 300

// ChangedFiles are the paths that differ between two commits of a
// repository, head being base or after it (a renamed file by both its
// names); an error where head is not after base, or where more changed than
// GitHub lists.
func (a *App) ChangedFiles(ctx context.Context, repo, base, head string) ([]string, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	if base == "" || head == "" || strings.ContainsAny(base+head, "/.") {
		return nil, fmt.Errorf("githubapp: %q and %q are not two commits", base, head)
	}
	if base == head {
		return []string{}, nil
	}
	var out struct {
		Status string `json:"status"`
		Files  []struct {
			Filename         string `json:"filename"`
			PreviousFilename string `json:"previous_filename"`
		} `json:"files"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/compare/"+url.PathEscape(base)+"..."+url.PathEscape(head), nil, &out); err != nil {
		return nil, err
	}
	if out.Status != "ahead" && out.Status != "identical" {
		return nil, fmt.Errorf("githubapp: %s is not after %s in %s (%s)", head, base, repo, out.Status)
	}
	if len(out.Files) >= maxCompareFiles {
		return nil, fmt.Errorf("githubapp: %s and %s in %s differ in more files than GitHub lists", base, head, repo)
	}
	files := []string{}
	for _, f := range out.Files {
		files = append(files, f.Filename)
		if f.PreviousFilename != "" {
			files = append(files, f.PreviousFilename)
		}
	}
	return files, nil
}

// MergePullRequest squash-merges the pull request and returns the commit it
// made.
func (a *App) MergePullRequest(ctx context.Context, repo string, number int, title string) (string, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return "", err
	}
	body := map[string]any{"merge_method": "squash"}
	if title != "" {
		body["commit_title"] = title
	}
	var out struct {
		SHA     string `json:"sha"`
		Merged  bool   `json:"merged"`
		Message string `json:"message"`
	}
	if err := a.call(ctx, http.MethodPut, rp+"/pulls/"+strconv.Itoa(number)+"/merge", body, &out); err != nil {
		return "", err
	}
	if !out.Merged || out.SHA == "" {
		return "", fmt.Errorf("github: pull request #%d was not merged: %s", number, out.Message)
	}
	return out.SHA, nil
}

// RevertHead puts branch back as it was before sha, the commit at its head:
// a new commit of sha's first parent's tree on top of sha, so the branch's
// history keeps both and nothing is forced. It refuses, with 409, where the
// branch's head is no longer sha: another commit came since, and putting the
// tree back would undo it too.
func (a *App) RevertHead(ctx context.Context, repo, branch, sha, message string) (string, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return "", err
	}
	refPath := rp + "/git/ref/heads/" + escapeRef(branch)
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := a.call(ctx, http.MethodGet, refPath, nil, &ref); err != nil {
		return "", err
	}
	if ref.Object.SHA != sha {
		return "", &Error{Method: http.MethodGet, Path: refPath, Status: http.StatusConflict,
			Message: fmt.Sprintf("%s has moved on from %s, so it is not put back", branch, sha)}
	}
	type commit struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	var head commit
	if err := a.call(ctx, http.MethodGet, rp+"/git/commits/"+sha, nil, &head); err != nil {
		return "", err
	}
	if len(head.Parents) == 0 || head.Parents[0].SHA == "" {
		return "", &Error{Method: http.MethodGet, Path: rp + "/git/commits/" + sha, Status: http.StatusUnprocessableEntity,
			Message: "the commit has no parent to put back"}
	}
	var parent commit
	if err := a.call(ctx, http.MethodGet, rp+"/git/commits/"+head.Parents[0].SHA, nil, &parent); err != nil {
		return "", err
	}
	if parent.Tree.SHA == head.Tree.SHA {
		return sha, nil // the commit changed nothing: nothing to put back
	}
	var made struct {
		SHA string `json:"sha"`
	}
	if err := a.call(ctx, http.MethodPost, rp+"/git/commits", map[string]any{
		"message": message, "tree": parent.Tree.SHA, "parents": []string{sha},
	}, &made); err != nil {
		return "", err
	}
	if err := a.call(ctx, http.MethodPatch, rp+"/git/refs/heads/"+escapeRef(branch), map[string]any{
		"sha": made.SHA, "force": false,
	}, nil); err != nil {
		return "", err
	}
	return made.SHA, nil
}
