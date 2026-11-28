// Package reference reads an existing app's GitHub repository, which a
// customer attaches to their project for RAK to adapt its features
// (docs/plans/adapt-existing-app.md), into a digest the planner reads: what
// the app is built with, its README, its pages and routes, what it keeps, the
// files RAK looked at and excerpts of them, within a size the planner can
// afford. The planner never reads the repository itself, and the builder
// never reads it at all.
//
// An app's code can also be uploaded as a .zip (ReadZip), for a customer who
// would rather not connect GitHub: read in memory and kept nowhere, into the
// same digest.
//
// A public repository is read anonymously or with RAK's GitHub App, and
// GitHub's own answer says it is public before a file of it is read. A
// private one is read only with the customer's own token, a read-only one
// they make for that repository: RAK sends it to GitHub's API alone, uses it
// for that one read, and keeps it nowhere.
package reference

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Where an app's code came from.
const (
	// SourceGitHub is a repository on GitHub.
	SourceGitHub = "github"
	// SourceUpload is a .zip of the code the customer uploaded.
	SourceUpload = "upload"
)

// Repo is a GitHub repository, as an address names it.
type Repo struct {
	Owner, Name string
	// Branch is the branch or tag the address named (…/tree/<branch>), ""
	// for the repository's default.
	Branch string
}

// FullName is owner/name.
func (r Repo) FullName() string { return r.Owner + "/" + r.Name }

// URL is the repository's address on GitHub.
func (r Repo) URL() string { return "https://github.com/" + r.FullName() }

// Address is the repository's address without its scheme, as a spec or a
// change would hold it: github.com/owner/name.
func (r Repo) Address() string { return "github.com/" + r.FullName() }

var (
	ownerRE  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	nameRE   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	branchRE = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

// ErrNotGitHub is an address that is not a GitHub repository's.
var ErrNotGitHub = errors.New("reference: not a GitHub repository's address")

// ParseURL is the repository an address names: https://github.com/owner/name,
// with or without its scheme, www, a trailing .git or slash, and anything
// after the name (…/tree/<branch> names a branch; issues, a file's page and
// the rest are the repository's); and git@github.com:owner/name.git. Any
// other host, and an address with no owner and name, is ErrNotGitHub.
func ParseURL(raw string) (Repo, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 500 || strings.ContainsAny(s, " \t\r\n") {
		return Repo{}, ErrNotGitHub
	}
	if rest, ok := strings.CutPrefix(s, "git@github.com:"); ok {
		s = "https://github.com/" + rest
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Port() != "" {
		return Repo{}, ErrNotGitHub
	}
	if host := strings.ToLower(u.Hostname()); host != "github.com" && host != "www.github.com" {
		return Repo{}, ErrNotGitHub
	}
	// Split before unescaping, so a branch's escaped slash (release%2F2) is
	// the branch's.
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(parts) < 2 {
		return Repo{}, ErrNotGitHub
	}
	owner, name := parts[0], strings.TrimSuffix(parts[1], ".git")
	if !ownerRE.MatchString(owner) || strings.Contains(owner, "--") || !nameRE.MatchString(name) || name == "." || name == ".." {
		return Repo{}, ErrNotGitHub
	}
	r := Repo{Owner: owner, Name: name}
	if len(parts) >= 4 && (parts[2] == "tree" || parts[2] == "blob") {
		b, err := url.PathUnescape(parts[3])
		if err != nil || !branchRE.MatchString(b) || strings.Contains(b, "..") {
			return Repo{}, ErrNotGitHub
		}
		r.Branch = b
	}
	return r, nil
}

// The ways a read is refused. Each is a sentence the customer can read once
// it is wrapped in the web API's refusal.
var (
	// ErrNotFound is no such repository, or one that is not public: RAK
	// reads public repositories alone.
	ErrNotFound = errors.New("reference: no public repository there")
	// ErrNoBranch is a branch the repository does not have.
	ErrNoBranch = errors.New("reference: no such branch")
	// ErrEmpty is a repository with no files.
	ErrEmpty = errors.New("reference: the repository has no files")
	// ErrUnreachable is GitHub not answering, or answering an error of its
	// own.
	ErrUnreachable = errors.New("reference: GitHub could not be reached")
	// ErrTokenRefused is a customer's token GitHub does not take: not a
	// token, expired, deleted, or pasted in part.
	ErrTokenRefused = errors.New("reference: GitHub refused the token")
	// ErrTokenCannotRead is a customer's token that cannot read the
	// repository: made for other repositories, without read access to its
	// contents, or not yet approved by the organization it is in.
	ErrTokenCannotRead = errors.New("reference: the token cannot read the repository")
)

// tokenRE is a GitHub personal access token: a fine-grained one
// (github_pat_…) or a classic one (ghp_…). Nothing else is sent to GitHub as
// a customer's token, so nothing else reaches a request's header.
var tokenRE = regexp.MustCompile(`^(?:github_pat_[A-Za-z0-9_]{20,240}|ghp_[A-Za-z0-9]{20,240})$`)

// ValidToken says s reads as a GitHub personal access token.
func ValidToken(s string) bool { return tokenRE.MatchString(s) }

// BusyError is GitHub asking RAK to wait before it asks again: its rate
// limit, until RetryAfter from now.
type BusyError struct{ RetryAfter time.Duration }

func (e *BusyError) Error() string {
	return fmt.Sprintf("reference: GitHub asked RAK to wait %s", e.RetryAfter.Round(time.Second))
}
