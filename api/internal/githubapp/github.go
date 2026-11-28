// Package githubapp is RAK's GitHub App in the organization that holds its
// customers' repositories: it makes a project's repository, commits RAK's
// files to it, and merges the builder's pull request. Inframan's own GitHub
// App, installed on the same organization, reads and releases it.
package githubapp

import "context"

type Repo struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	HTMLURL       string `json:"html_url"`
}

type PullRequest struct {
	Number int    `json:"number"`
	State  string `json:"state"` // open or closed
	Merged bool   `json:"merged"`
	// Mergeable is nil while GitHub has not worked it out.
	Mergeable *bool  `json:"mergeable"`
	HeadSHA   string `json:"head_sha"`
	MergeSHA  string `json:"merge_sha,omitempty"`
	Title     string `json:"title"`
	// Files are the paths the pull request changes.
	Files []string `json:"files"`
}

type GitHub interface {
	// CreateRepo makes a private repository in the App's organization, with
	// one commit on main so it has a branch; one of that name already there is
	// returned when RAK made it (its description says so), and refused when
	// not.
	CreateRepo(ctx context.Context, name, description string) (Repo, error)
	// PutFiles commits files (path → content) to branch in one commit, and
	// returns the commit's SHA. A file whose content is already there is left.
	PutFiles(ctx context.Context, repo, branch string, files map[string][]byte, message string) (string, error)
	// CommitFiles is PutFiles that also takes paths out, in the same one
	// commit: each of remove the branch has is deleted, and one it has not
	// is passed over. A path both put and removed is put.
	CommitFiles(ctx context.Context, repo, branch string, files map[string][]byte, remove []string, message string) (string, error)
	PullRequest(ctx context.Context, repo string, number int) (PullRequest, error)
	// MergePullRequest squash-merges and returns the merge commit's SHA.
	MergePullRequest(ctx context.Context, repo string, number int, title string) (string, error)
	// File is a file's content on branch; an *Error of status 404 where the
	// repository, the branch or the file is not there.
	File(ctx context.Context, repo, branch, path string) ([]byte, error)
}
