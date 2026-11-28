package reference

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Limits are how much of a repository a read takes.
type Limits struct {
	// Files is how many files are read (README, manifests, routers, models
	// and pages, in that order).
	Files int
	// FileBytes is the largest file read: a larger one is listed, not read.
	FileBytes int
	// ReadBytes is every file read together.
	ReadBytes int
	// Digest is the most the digest may be, in characters.
	Digest int
	// Timeout is the longest the whole read may take.
	Timeout time.Duration
}

// DefaultLimits are a read's limits (docs/plans/adapt-existing-app.md).
var DefaultLimits = Limits{Files: 30, FileBytes: 64 << 10, ReadBytes: 1 << 20, Digest: MaxDigest, Timeout: 30 * time.Second}

// MaxDigest is the most a digest is, in characters: about 4,000 tokens.
const MaxDigest = 16000

// maxTreeBytes is the most of a tree's answer read: GitHub's own limit on
// one is 7 MB.
const maxTreeBytes = 8 << 20

// Reader reads repositories from GitHub: a public one anonymously or with
// RAK's GitHub App, a private one with the customer's own token.
type Reader struct {
	// API is GitHub's REST API (https://api.github.com unless set), and Raw
	// where files are read from (https://raw.githubusercontent.com unless
	// set).
	API, Raw string
	// HTTP is the client every request goes through (a 15 s time-out each
	// unless set).
	HTTP *http.Client
	// Token is RAK's GitHub App's installation token, sent to the API alone
	// and never to Raw; nil asks anonymously. Where the API answers a
	// request with it 401, 403 or 404 (the token may not read outside the
	// App's installation), it is asked again anonymously. A read with the
	// customer's own token never sends the App's.
	Token func(ctx context.Context) (string, error)
	// Limits are the read's; DefaultLimits where zero.
	Limits Limits
}

// Snapshot is a repository as it was read, or an uploaded .zip of an app's
// code (ReadZip).
type Snapshot struct {
	// Source is where the code came from: SourceGitHub, or SourceUpload.
	Source string
	// Repo is owner/name as GitHub writes it, and URL its address; an
	// upload's Repo is the app's name, and it has no URL.
	Repo, URL string
	// UploadName is an upload's own file name, as the customer's computer
	// named it; "" for a repository.
	UploadName string
	// Branch is the branch read, and Commit the commit it was at; an upload
	// has no branch, and its Commit is the SHA-256 of the zip.
	Branch, Commit string
	// License is GitHub's SPDX identifier of its licence, "" for none GitHub
	// knows (GitHub's NOASSERTION, a licence it cannot name, is "").
	License     string
	Description string
	// Private says GitHub does not show the repository to everyone: it was
	// read with the customer's token.
	Private bool
	// Files is how many files the tree has, and TreeCut says GitHub cut the
	// tree short.
	Files   int
	TreeCut bool
	// Digest is what the planner reads, and DigestCut says something was
	// left out of it.
	Digest    string
	DigestCut bool
}

func (r *Reader) limits() Limits {
	l := r.Limits
	if l.Files <= 0 {
		l.Files = DefaultLimits.Files
	}
	if l.FileBytes <= 0 {
		l.FileBytes = DefaultLimits.FileBytes
	}
	if l.ReadBytes <= 0 {
		l.ReadBytes = DefaultLimits.ReadBytes
	}
	if l.Digest <= 0 {
		l.Digest = DefaultLimits.Digest
	}
	if l.Timeout <= 0 {
		l.Timeout = DefaultLimits.Timeout
	}
	return l
}

func (r *Reader) client() *http.Client {
	if r.HTTP != nil {
		return r.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func base(s, def string) string {
	if s = strings.TrimSuffix(strings.TrimSpace(s), "/"); s == "" {
		return def
	}
	return s
}

// repoAnswer is what GitHub says of a repository.
type repoAnswer struct {
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	Private       bool   `json:"private"`
	Visibility    string `json:"visibility"`
	DefaultBranch string `json:"default_branch"`
	Description   string `json:"description"`
	License       *struct {
		SPDXID string `json:"spdx_id"`
	} `json:"license"`
}

type treeAnswer struct {
	Truncated bool        `json:"truncated"`
	Tree      []treeEntry `json:"tree"`
}

// reading is one read of a repository: the reader, and the customer's own
// token where they gave one ("" for a public repository).
type reading struct {
	*Reader
	customer string
}

type treeEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size int    `json:"size"`
}

// Read reads the repository: whether it is public, the commit its branch is
// at, its tree, and the files that say what the app does, within the
// reader's limits, into a Snapshot and its digest.
//
// token is the customer's own token ("" for none): with it the repository
// may be private, every request goes to GitHub's API with it and with
// nothing else, and the files are read through the API rather than raw.
// Without it a repository that is not public is ErrNotFound before a file of
// it is read. A token that is not a GitHub token is ErrTokenRefused before
// GitHub is asked.
func (r *Reader) Read(ctx context.Context, repo Repo, token string) (Snapshot, error) {
	if token != "" && !ValidToken(token) {
		return Snapshot{}, ErrTokenRefused
	}
	rd := &reading{Reader: r, customer: token}
	lim := r.limits()
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()

	var info repoAnswer
	if err := rd.apiJSON(ctx, "/repos/"+pathOf(repo.Owner, repo.Name), &info); err != nil {
		return Snapshot{}, err
	}
	private := info.Private || (info.Visibility != "" && info.Visibility != "public")
	if private && token == "" {
		return Snapshot{}, ErrNotFound
	}
	full := info.FullName
	owner, name, ok := strings.Cut(full, "/")
	if !ok || owner == "" || name == "" {
		owner, name, full = repo.Owner, repo.Name, repo.FullName()
	}
	branch := repo.Branch
	if branch == "" {
		branch = info.DefaultBranch
	}
	if branch == "" {
		return Snapshot{}, ErrEmpty
	}
	commit, err := rd.commitOf(ctx, owner, name, branch)
	if err != nil {
		return Snapshot{}, err
	}
	var tree treeAnswer
	if err := rd.apiJSON(ctx, "/repos/"+pathOf(owner, name)+"/git/trees/"+url.PathEscape(commit)+"?recursive=1", &tree); err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrTokenCannotRead) {
			return Snapshot{}, ErrEmpty
		}
		return Snapshot{}, err
	}
	var blobs []treeEntry
	for _, e := range tree.Tree {
		if e.Type == "blob" && e.Path != "" {
			blobs = append(blobs, e)
		}
	}
	if len(blobs) == 0 {
		return Snapshot{}, ErrEmpty
	}

	license := ""
	if info.License != nil && info.License.SPDXID != "NOASSERTION" {
		license = strings.TrimSpace(info.License.SPDXID)
	}
	snap := Snapshot{
		Source: SourceGitHub, Repo: full, URL: "https://github.com/" + full, Branch: branch, Commit: commit,
		License: license, Description: strings.TrimSpace(info.Description), Private: private, Files: len(blobs), TreeCut: tree.Truncated,
	}
	plan := choose(blobs, lim)
	contents := rd.readFiles(ctx, owner, name, commit, plan.read, lim)
	snap.Digest, snap.DigestCut = compose(snap, plan, contents, lim.Digest)
	return snap, nil
}

// pathOf is owner/name, each escaped for a path.
func pathOf(owner, name string) string { return url.PathEscape(owner) + "/" + url.PathEscape(name) }

// commitOf is the commit branch is at.
func (r *reading) commitOf(ctx context.Context, owner, name, branch string) (string, error) {
	body, status, err := r.api(ctx, "/repos/"+pathOf(owner, name)+"/commits/"+url.PathEscape(branch), "application/vnd.github.sha", 4<<10)
	switch {
	case err != nil:
		return "", err
	case status == http.StatusUnauthorized && r.customer != "":
		return "", ErrTokenRefused
	case status == http.StatusConflict:
		// GitHub's "Git Repository is empty."
		return "", ErrEmpty
	case status == http.StatusNotFound, status == http.StatusUnprocessableEntity:
		return "", ErrNoBranch
	case status < 200 || status > 299:
		return "", fmt.Errorf("%w: GitHub answered %d for the branch's commit", ErrUnreachable, status)
	}
	sha := strings.TrimSpace(string(body))
	if len(sha) < 7 || len(sha) > 64 || strings.Trim(sha, "0123456789abcdef") != "" {
		return "", fmt.Errorf("%w: GitHub answered no commit for the branch", ErrUnreachable)
	}
	return sha, nil
}

// apiJSON is an API request's JSON answer, read into out; 404 (and 403
// that is no rate limit) is ErrNotFound, or, asked with the customer's
// token, ErrTokenCannotRead, and 401 with it ErrTokenRefused.
func (r *reading) apiJSON(ctx context.Context, path string, out any) error {
	body, status, err := r.api(ctx, path, "application/vnd.github+json", maxTreeBytes)
	switch {
	case err != nil:
		return err
	case r.customer != "" && status == http.StatusUnauthorized:
		return ErrTokenRefused
	case r.customer != "" && (status == http.StatusNotFound || status == http.StatusForbidden ||
		status == http.StatusUnavailableForLegalReasons):
		return ErrTokenCannotRead
	case status == http.StatusNotFound, status == http.StatusForbidden, status == http.StatusUnavailableForLegalReasons,
		status == http.StatusUnauthorized:
		return ErrNotFound
	case status == http.StatusConflict:
		return ErrEmpty
	case status < 200 || status > 299:
		return fmt.Errorf("%w: GitHub answered %d", ErrUnreachable, status)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: GitHub's answer does not read: %v", ErrUnreachable, err)
	}
	return nil
}

// api asks GitHub's API: with the customer's token alone where they gave
// one; else with the App's token where the reader has one, and anonymously
// after a refusal of it. A rate limit is a *BusyError, and a network failure
// or a server error ErrUnreachable. It answers the body and the status of
// the last ask.
func (r *reading) api(ctx context.Context, path, accept string, limit int64) ([]byte, int, error) {
	if r.customer != "" {
		return r.ask(ctx, base(r.API, "https://api.github.com")+path, accept, r.customer, limit)
	}
	token := ""
	if r.Token != nil {
		if t, err := r.Token(ctx); err == nil {
			token = t
		}
	}
	body, status, err := r.ask(ctx, base(r.API, "https://api.github.com")+path, accept, token, limit)
	if err == nil && token != "" && (status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound) {
		body, status, err = r.ask(ctx, base(r.API, "https://api.github.com")+path, accept, "", limit)
	}
	return body, status, err
}

func (r *Reader) ask(ctx context.Context, target, accept, token string, limit int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "rak")
	if token != "" {
		req.Header.Set("Authorization", "token "+token)
	}
	resp, err := r.client().Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if wait, busy := rateLimited(resp); busy {
		return nil, resp.StatusCode, &BusyError{RetryAfter: wait}
	}
	if resp.StatusCode >= 500 {
		return nil, resp.StatusCode, fmt.Errorf("%w: GitHub answered %d", ErrUnreachable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if int64(len(body)) > limit {
		return nil, resp.StatusCode, fmt.Errorf("%w: GitHub's answer is larger than RAK reads", ErrUnreachable)
	}
	return body, resp.StatusCode, nil
}

// rateLimited is GitHub's rate limit, and how long it asks RAK to wait: a
// 429, or a 403 with no requests left.
func rateLimited(resp *http.Response) (time.Duration, bool) {
	if resp.StatusCode != http.StatusTooManyRequests &&
		!(resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0") {
		return 0, false
	}
	wait := time.Minute
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		wait = time.Duration(s) * time.Second
	} else if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		if d := time.Until(time.Unix(reset, 0)); d > 0 {
			wait = d
		}
	}
	return min(wait, time.Hour), true
}

// readFiles reads the files chosen, at most four at once, within the
// limits; a file that cannot be read, is larger than a file may be, or is
// not text is left out. It answers each read file's text by its path.
func (r *reading) readFiles(ctx context.Context, owner, name, commit string, paths []string, lim Limits) map[string]string {
	out := map[string]string{}
	var mu sync.Mutex
	total := 0
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, p := range paths {
		wg.Add(1)
		sem <- struct{}{}
		go func(p string) {
			defer wg.Done()
			defer func() { <-sem }()
			text, ok := r.raw(ctx, owner, name, commit, p, lim.FileBytes)
			if !ok {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if total+len(text) > lim.ReadBytes {
				return
			}
			total += len(text)
			out[p] = text
		}(p)
	}
	wg.Wait()
	return out
}

// raw is a file's text at the commit, anonymously, or through the API with
// the customer's token where they gave one (so the token goes to the API
// alone); false for one that cannot be read, is larger than max bytes, or
// is not text.
func (r *reading) raw(ctx context.Context, owner, name, commit, path string, max int) (string, bool) {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	if r.customer != "" {
		body, status, err := r.ask(ctx, base(r.API, "https://api.github.com")+"/repos/"+pathOf(owner, name)+"/contents/"+
			strings.Join(segs, "/")+"?ref="+url.QueryEscape(commit), "application/vnd.github.raw+json", r.customer, int64(max))
		if err != nil || status != http.StatusOK || bytes.IndexByte(body, 0) >= 0 || !utf8.Valid(body) {
			return "", false
		}
		return string(body), true
	}
	target := base(r.Raw, "https://raw.githubusercontent.com") + "/" + pathOf(owner, name) + "/" + url.PathEscape(commit) + "/" + strings.Join(segs, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", "rak")
	resp, err := r.client().Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(max)+1))
	if err != nil || len(body) > max || bytes.IndexByte(body, 0) >= 0 || !utf8.Valid(body) {
		return "", false
	}
	return string(body), true
}
