package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ProposedPullRequest is a pull request RAK opened from a branch of its
// own, as it stands: open, or closed with it merged or not.
type ProposedPullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	State  string `json:"state"` // open or closed
	Merged bool   `json:"merged"`
}

// PullRequestOf is the newest pull request whose head is head, a branch of
// repo, in any state; found is false where none was opened from it.
func (a *App) PullRequestOf(ctx context.Context, repo, head string) (pr ProposedPullRequest, found bool, err error) {
	rp, err := repoPath(repo)
	if err != nil {
		return ProposedPullRequest{}, false, err
	}
	if !proposalBranch(head) {
		return ProposedPullRequest{}, false, fmt.Errorf("githubapp: %q is not a branch RAK proposes from", head)
	}
	owner, _, _ := strings.Cut(repo, "/")
	var list []struct {
		Number   int    `json:"number"`
		HTMLURL  string `json:"html_url"`
		State    string `json:"state"`
		MergedAt string `json:"merged_at"`
		Head     struct {
			Ref string `json:"ref"`
		} `json:"head"`
	}
	q := url.Values{"head": {owner + ":" + head}, "state": {"all"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {"10"}}
	if err := a.call(ctx, http.MethodGet, rp+"/pulls?"+q.Encode(), nil, &list); err != nil {
		return ProposedPullRequest{}, false, err
	}
	for _, p := range list {
		// GitHub filters by head; a pull request of another branch is not
		// this one's, whatever an answer says.
		if p.Head.Ref != head {
			continue
		}
		return ProposedPullRequest{Number: p.Number, URL: p.HTMLURL, State: p.State, Merged: p.MergedAt != ""}, true, nil
	}
	return ProposedPullRequest{}, false, nil
}

// ProposeFiles opens a pull request into base of files (path → content),
// committed in one commit on head, a branch of RAK's own made at base's
// head; and returns the pull request. Where head has a pull request already
// (open, or closed whether merged or not) that one is returned and nothing
// is committed: a person's answer to it stands. A head left by a try that
// opened none is moved to base's head before the commit, so the pull request
// changes files alone.
func (a *App) ProposeFiles(ctx context.Context, repo, base, head string, files map[string][]byte, message, title, body string) (ProposedPullRequest, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return ProposedPullRequest{}, err
	}
	if !proposalBranch(head) || head == base {
		return ProposedPullRequest{}, fmt.Errorf("githubapp: %q is not a branch RAK proposes from", head)
	}
	if len(files) == 0 {
		return ProposedPullRequest{}, errors.New("githubapp: a pull request of no files")
	}
	if pr, found, err := a.PullRequestOf(ctx, repo, head); err != nil || found {
		return pr, err
	}
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/git/ref/heads/"+escapeRef(base), nil, &ref); err != nil {
		return ProposedPullRequest{}, err
	}
	at := ref.Object.SHA
	if at == "" {
		return ProposedPullRequest{}, fmt.Errorf("githubapp: %s's %s names no commit", repo, base)
	}
	err = a.call(ctx, http.MethodPost, rp+"/git/refs", map[string]any{"ref": "refs/heads/" + head, "sha": at}, nil)
	if StatusOf(err) == http.StatusUnprocessableEntity {
		// The branch is there, from a try that opened no pull request: put it
		// at base's head again.
		err = a.call(ctx, http.MethodPatch, rp+"/git/refs/heads/"+escapeRef(head), map[string]any{"sha": at, "force": true}, nil)
	}
	if err != nil {
		return ProposedPullRequest{}, err
	}
	sha, err := a.PutFiles(ctx, repo, head, files, message)
	if err != nil {
		return ProposedPullRequest{}, err
	}
	if sha == at {
		return ProposedPullRequest{}, fmt.Errorf("githubapp: %s's %s has these files already: nothing to propose", repo, base)
	}
	var made struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
		State   string `json:"state"`
	}
	err = a.call(ctx, http.MethodPost, rp+"/pulls", map[string]any{"title": title, "head": head, "base": base, "body": body}, &made)
	if StatusOf(err) == http.StatusUnprocessableEntity {
		// Opened meanwhile by another look.
		if pr, found, ferr := a.PullRequestOf(ctx, repo, head); ferr == nil && found {
			return pr, nil
		}
	}
	if err != nil {
		return ProposedPullRequest{}, err
	}
	return ProposedPullRequest{Number: made.Number, URL: made.HTMLURL, State: made.State}, nil
}

// proposalBranch says branch is one RAK proposes from: rak/ and a name of
// lower-case letters, digits, hyphens and slashes, never a default branch.
func proposalBranch(branch string) bool {
	name, ok := strings.CutPrefix(branch, "rak/")
	if !ok || name == "" || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "//") {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '/') {
			return false
		}
	}
	return true
}
