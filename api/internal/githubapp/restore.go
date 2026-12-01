package githubapp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// RestoreFiles makes branch the files of commit from again, in one new
// commit on top of the branch's head (never a forced update: the history
// keeps everything that came between): every path is as from has it, but
// those keep names, which stay as the branch has them now, and files, which
// are written as given. A keep ending in "/" is every path under it. from
// may be a commit's full SHA or a short one. changed is false where the
// branch already had those files, and then no commit is made: sha is its
// head.
//
// It reads both trees whole (recursive), and refuses one GitHub lists
// truncated, as the restore would then not know every path.
func (a *App) RestoreFiles(ctx context.Context, repo, branch, from string, keep []string, files map[string][]byte, message string) (string, bool, error) {
	rp, err := repoPath(repo)
	if err != nil {
		return "", false, err
	}
	from = strings.ToLower(strings.TrimSpace(from))
	if len(from) < 7 || strings.ContainsFunc(from, func(r rune) bool { return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') }) {
		return "", false, fmt.Errorf("githubapp: %q is not a commit", from)
	}
	full := from
	if len(full) < 40 {
		// A short SHA (an Inframan release names one): the commit's own.
		var c struct {
			SHA string `json:"sha"`
		}
		if err := a.call(ctx, http.MethodGet, rp+"/commits/"+url.PathEscape(from), nil, &c); err != nil {
			return "", false, err
		}
		if c.SHA == "" {
			return "", false, fmt.Errorf("githubapp: GitHub named no commit for %s", from)
		}
		full = c.SHA
	}
	var lastErr error
	for try := 0; try < 3; try++ {
		sha, changed, err := a.restoreOnce(ctx, rp, branch, full, keep, files, message)
		if err == nil {
			return sha, changed, nil
		}
		lastErr = err
		var moved errMoved
		if !errors.As(err, &moved) {
			return "", false, err
		}
	}
	return "", false, lastErr
}

// treeEntry is an entry of a tree as GitHub lists it recursively.
type treeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
}

// treeOfCommit is a commit's tree: its SHA, and its entries (blobs and
// submodules) by path.
func (a *App) treeOfCommit(ctx context.Context, rp, sha string) (string, map[string]treeEntry, error) {
	var commit struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/git/commits/"+sha, nil, &commit); err != nil {
		return "", nil, err
	}
	var tree struct {
		Tree      []treeEntry `json:"tree"`
		Truncated bool        `json:"truncated"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/git/trees/"+commit.Tree.SHA+"?recursive=1", nil, &tree); err != nil {
		return "", nil, err
	}
	if tree.Truncated {
		return "", nil, &Error{Method: http.MethodGet, Path: rp + "/git/trees/" + commit.Tree.SHA, Status: http.StatusUnprocessableEntity,
			Message: "the repository's tree is too large for GitHub to list whole, so it is not restored"}
	}
	out := map[string]treeEntry{}
	for _, e := range tree.Tree {
		if e.Type == "blob" || e.Type == "commit" {
			out[e.Path] = e
		}
	}
	return commit.Tree.SHA, out, nil
}

// kept says path is one of keep's: named, or under a directory of it.
func kept(path string, keep []string) bool {
	for _, k := range keep {
		if k == path || (strings.HasSuffix(k, "/") && strings.HasPrefix(path, k)) {
			return true
		}
	}
	return false
}

func (a *App) restoreOnce(ctx context.Context, rp, branch, from string, keep []string, files map[string][]byte, message string) (string, bool, error) {
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := a.call(ctx, http.MethodGet, rp+"/git/ref/heads/"+escapeRef(branch), nil, &ref); err != nil {
		return "", false, err
	}
	head := ref.Object.SHA
	headTree, now, err := a.treeOfCommit(ctx, rp, head)
	if err != nil {
		return "", false, err
	}
	fromTree, then, err := a.treeOfCommit(ctx, rp, from)
	if err != nil {
		return "", false, err
	}
	// On from's tree: each kept path as the branch has it, or taken out where
	// it has it not; then each file given.
	var entries []map[string]any
	paths := make([]string, 0, len(now)+len(then))
	seen := map[string]bool{}
	for p := range now {
		paths, seen[p] = append(paths, p), true
	}
	for p := range then {
		if !seen[p] {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	for _, p := range paths {
		if !kept(p, keep) {
			continue
		}
		if _, put := files[p]; put {
			continue
		}
		cur, has := now[p]
		old, had := then[p]
		switch {
		case has && had && cur.SHA == old.SHA && cur.Mode == old.Mode:
		case has:
			entries = append(entries, map[string]any{"path": p, "mode": cur.Mode, "type": cur.Type, "sha": cur.SHA})
		case had:
			entries = append(entries, map[string]any{"path": p, "mode": "100644", "type": "blob", "sha": nil})
		}
	}
	names := make([]string, 0, len(files))
	for p := range files {
		names = append(names, p)
	}
	sort.Strings(names)
	inline := 0
	for _, p := range names {
		content := files[p]
		if old, had := then[p]; had && old.SHA == blobSHA(content) {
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
			return "", false, err
		}
		entries = append(entries, map[string]any{"path": p, "mode": "100644", "type": "blob", "sha": blob.SHA})
	}
	tree := fromTree
	if len(entries) > 0 {
		var made struct {
			SHA string `json:"sha"`
		}
		if err := a.call(ctx, http.MethodPost, rp+"/git/trees", map[string]any{"base_tree": fromTree, "tree": entries}, &made); err != nil {
			return "", false, err
		}
		tree = made.SHA
	}
	if tree == headTree {
		return head, false, nil
	}
	var made struct {
		SHA string `json:"sha"`
	}
	if err := a.call(ctx, http.MethodPost, rp+"/git/commits", map[string]any{
		"message": message, "tree": tree, "parents": []string{head},
	}, &made); err != nil {
		return "", false, err
	}
	if err := a.call(ctx, http.MethodPatch, rp+"/git/refs/heads/"+escapeRef(branch), map[string]any{
		"sha": made.SHA, "force": false,
	}, nil); err != nil {
		if StatusOf(err) == http.StatusUnprocessableEntity {
			return "", false, errMoved{err}
		}
		return "", false, err
	}
	return made.SHA, true, nil
}
