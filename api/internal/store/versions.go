package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Versions are what a project's app has been, as its customer reads them
// (going back to an earlier version): each step of the spec, each step of a
// change, the move onto RAK's engine and each going back that went live, in
// the order they did. A project's live version is its newest. Going back to
// one makes the repository's main branch its code again in one new commit
// (the files RAK keeps current stay as they are), releases it, and marks the
// versions after it undone: they stay in the list, and in the repository's
// history, but the app has them no more.

// VersionKind is what put a version live.
type VersionKind string

const (
	// VersionStep is a step of the spec (or its fix), or the spec built in
	// one.
	VersionStep VersionKind = "step"
	// VersionChange is a step of a change plan (or its fix), or a change of
	// one step.
	VersionChange VersionKind = "change"
	// VersionMove is the app moved onto RAK's engine.
	VersionMove VersionKind = "move"
	// VersionRestore is the app taken back to an earlier version: Restores
	// is the version it put back.
	VersionRestore VersionKind = "restore"
)

// Version is a version of a project's app that went live.
type Version struct {
	ID        string      `json:"id"`
	ProjectID string      `json:"project_id"`
	BuildID   string      `json:"build_id,omitempty"`
	Kind      VersionKind `json:"kind"`
	// Title is the version in the customer's words: "Step 2 of 4: The
	// menu", "Seller portal, step 1 of 3: Add the products page", "Went
	// back to: Step 1 of 4: Book a cut".
	Title string `json:"title"`
	// SpecID and Step are the spec's step it built; ChangeID and ChangeStep
	// the change plan's step. None for a move or a going back.
	SpecID     string `json:"spec_id,omitempty"`
	Step       int    `json:"step,omitempty"`
	ChangeID   string `json:"change_id,omitempty"`
	ChangeStep int    `json:"change_step,omitempty"`
	// Commit is the repository's commit that went live (the merge, or the
	// going back's own); "" for a version recorded before versions were,
	// found by its time among the app's releases. Revision is the app's
	// Inframan release that served it, 0 where it is not known.
	Commit   string `json:"commit,omitempty"`
	Revision int    `json:"revision,omitempty"`
	// Backend is what the app had for a server then: going back is to a
	// version of the server it has now.
	Backend Backend `json:"backend"`
	// Restores is the version a going back put back.
	Restores string    `json:"restores,omitempty"`
	LiveAt   time.Time `json:"live_at"`
	// UndoneAt is when a going back to an earlier version undid it, and
	// UndoneBy that going back (a version of kind restore); nil while the
	// app has it.
	UndoneAt *time.Time `json:"undone_at,omitempty"`
	UndoneBy string     `json:"undone_by,omitempty"`
}

// Undone says a going back to an earlier version undid it.
func (v Version) Undone() bool { return v.UndoneAt != nil }

// RestoreStatus is where a going back is.
type RestoreStatus string

const (
	RestoreRunning RestoreStatus = "running"
	RestoreDone    RestoreStatus = "done"
	RestoreFailed  RestoreStatus = "failed"
)

// Restore is a going back to an earlier version: the customer's ask, run as
// a build of its own (BuildRestore), so nothing else of the project builds
// while it runs.
type Restore struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	BuildID   string `json:"build_id"`
	// VersionID is the version it goes back to, FromVersionID the one live
	// as it was asked.
	VersionID     string        `json:"version_id"`
	FromVersionID string        `json:"from_version_id,omitempty"`
	UserID        string        `json:"user_id,omitempty"`
	Status        RestoreStatus `json:"status"`
	// Commit is the commit that made main the version's code again, once
	// made.
	Commit     string     `json:"commit,omitempty"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Versions keeps a project's versions and its goings back. Postgres is one;
// a Store that is not keeps none, and its builds record none.
type Versions interface {
	// AddVersion keeps a version that went live, once by its commit: one of
	// the project's with that commit is returned, and nothing is kept. One
	// with no LiveAt is now.
	AddVersion(ctx context.Context, v Version) (Version, error)
	// VersionsOf is the project's versions, newest first.
	VersionsOf(ctx context.Context, projectID string) ([]Version, error)
	Version(ctx context.Context, id string) (Version, error)
	// QueueRestore is the customer's Go back to this version, in one
	// transaction: the project read, the version checked (RestoreProblem's
	// refusal is ErrNotRestorable, its words its message), a build of kind
	// restore queued (ErrConflict where the project has a build queued or
	// running) and the going back kept.
	QueueRestore(ctx context.Context, projectID, versionID, userID string) (Restore, Build, error)
	// RestoreOfBuild is the going back a build of kind restore runs.
	RestoreOfBuild(ctx context.Context, buildID string) (Restore, error)
	// LatestRestore is the project's newest going back, ErrNotFound for none.
	LatestRestore(ctx context.Context, projectID string) (Restore, error)
	// SetRestoreCommit keeps the commit a going back made main with.
	SetRestoreCommit(ctx context.Context, restoreID, commit string) error
	// CompleteRestore ends a going back that went live, in one transaction:
	// v kept as its version (kind restore, restoring the version gone back
	// to), every version of the project that went live after the one gone
	// back to and is not undone marked undone by it, and each change of
	// those marked undone from its first step undone. A going back done
	// already is returned as it is, with its version.
	CompleteRestore(ctx context.Context, restoreID string, v Version) (Restore, Version, error)
	// FailRestore ends a going back that did not go live, saying why.
	FailRestore(ctx context.Context, restoreID, why string) error
}

// ErrNotRestorable is a version a project cannot go back to now; its message
// says why (RestoreProblem).
var ErrNotRestorable = fmt.Errorf("%w: the version cannot be gone back to", ErrConflict)

// LiveVersion is the project's live version of vs (newest first): the
// newest; ok is false where there is none.
func LiveVersion(vs []Version) (Version, bool) {
	if len(vs) == 0 {
		return Version{}, false
	}
	newest := vs[0]
	for _, v := range vs[1:] {
		if v.LiveAt.After(newest.LiveAt) {
			newest = v
		}
	}
	return newest, true
}

// ContentOf is the version whose code v is: the version a going back put
// back (followed through goings back of goings back), else v itself.
func ContentOf(vs []Version, v Version) Version {
	byID := make(map[string]Version, len(vs))
	for _, x := range vs {
		byID[x.ID] = x
	}
	for i := 0; i < len(vs) && v.Kind == VersionRestore && v.Restores != ""; i++ {
		next, ok := byID[v.Restores]
		if !ok {
			break
		}
		v = next
	}
	return v
}

// RestoreProblem is why project p cannot go back to version target of its
// versions vs now, in the customer's words; "" where it can. A build running
// is the caller's to refuse: the store refuses one with ErrConflict.
func RestoreProblem(p Project, vs []Version, target Version) string {
	if p.RepoFullName == "" || p.AppID == "" || p.LiveURL == "" {
		return "Your app is not live yet, so there is no earlier version to go back to."
	}
	if target.ProjectID != p.ID {
		return "This project has no such version."
	}
	if target.Undone() {
		return "This version was undone by going back to an earlier one. Ask the planner to build it again instead."
	}
	live, ok := LiveVersion(vs)
	if !ok {
		return "This project has no versions yet."
	}
	if live.ID == target.ID {
		return "This is the version live now."
	}
	if ContentOf(vs, live).ID == ContentOf(vs, target).ID {
		return "Your app is already this version."
	}
	if !target.LiveAt.Before(live.LiveAt) {
		return "Only an earlier version can be gone back to."
	}
	if target.Backend != p.Backend {
		switch {
		case target.Backend == BackendNone:
			return "Your app got its server and database after this version, so RAK cannot take it back past that."
		case p.Backend == BackendEngine:
			return "Your app moved onto RAK's new engine after this version, so RAK cannot take it back past that."
		default:
			return "Your app's server changed after this version, so RAK cannot take it back past that."
		}
	}
	return ""
}

// UndoneBy is the versions of vs a going back to target undoes: every one
// that went live after it and is not undone yet, newest first, the going
// back's own version (except) left out.
func UndoneBy(vs []Version, target Version, except string) []Version {
	var out []Version
	for _, v := range vs {
		if v.ID == target.ID || v.ID == except || v.Undone() || !v.LiveAt.After(target.LiveAt) {
			continue
		}
		out = append(out, v)
	}
	return out
}

// MaxVersionTitle is the longest a version's title is kept.
const MaxVersionTitle = 300

// SpecStepTitle is the title of step n of spec sp: "Step 2 of 4: The menu",
// or the spec's title for a spec built in one.
func SpecStepTitle(sp Spec, n int) string {
	if len(sp.Steps) == 0 || n < 1 || n > len(sp.Steps) {
		return clipTitle(firstNonEmpty(sp.Title, "Your app"))
	}
	return clipTitle(fmt.Sprintf("Step %d of %d: %s", n, len(sp.Steps), strings.TrimSpace(sp.Steps[n-1].Title)))
}

// ChangeStepTitle is the title of step k of change c: "Seller portal, step 1
// of 3: Add the products page", a change of one step's title, or its
// description's first words.
func ChangeStepTitle(c ChangeRequest, k int) string {
	title := strings.TrimSpace(c.Title)
	if c.StepCount() > 1 && k >= 1 && k <= len(c.Steps) {
		head := firstNonEmpty(title, "A change")
		step := strings.TrimSpace(c.Steps[k-1].Title)
		if step == "" {
			return clipTitle(fmt.Sprintf("%s, step %d of %d", head, k, c.StepCount()))
		}
		return clipTitle(fmt.Sprintf("%s, step %d of %d: %s", head, k, c.StepCount(), step))
	}
	if title != "" {
		return clipTitle(title)
	}
	words := strings.Join(strings.Fields(c.Description), " ")
	if r := []rune(words); len(r) > 80 {
		words = strings.TrimSpace(string(r[:80])) + "…"
	}
	return clipTitle(firstNonEmpty(words, "A change"))
}

// MoveTitle is a move onto the engine's title.
const MoveTitle = "Moved onto RAK's new engine"

// RestoreTitle is the title of going back to target.
func RestoreTitle(target Version) string {
	return clipTitle("Went back to: " + strings.TrimPrefix(target.Title, "Went back to: "))
}

func clipTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxVersionTitle {
		return string(r[:MaxVersionTitle-1]) + "…"
	}
	return s
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if strings.TrimSpace(x) != "" {
			return strings.TrimSpace(x)
		}
	}
	return ""
}

// ChangeUndone says from which step change c was undone by going back to an
// earlier version (UndoneFrom), and when: none while every step it put live
// is in the app.
func (c ChangeRequest) ChangeUndone() bool { return c.UndoneFrom > 0 }
