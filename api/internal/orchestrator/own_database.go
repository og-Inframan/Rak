package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// Moving the apps off the Postgres the Free apps shared
// (Config.FreeDBInstall) once apps are given databases of their own
// (Config.OwnAppDatabases): each app still on it is moved to a database of
// its own in the infrastructure's shared Postgres, its data with it, in two
// pull requests RAK opens on the app's repository and a person merges
// (template.ApplyOwnDatabase, template.DropOldDatabase):
//
//   - The move (ownDatabaseBranch): the app's own database declared, its
//     DATABASE_URL pointed there, and the old one kept as
//     template.OldDatabaseEnv. Its merge releases the app; the release's
//     pre-deploy step on Inframan (the step of RAK's apps' pipeline that
//     reads both) copies the old database into the new one before the new
//     version starts, makes the old one read-only, and checks every table's
//     rows.
//   - The follow-up (ownDatabaseDoneBranch), opened once a release of the
//     moved file has served: the old connection taken out, so nothing of
//     the app connects to the old Postgres and it can be deleted.
//
// A pull request a person closed without merging is never opened again. An
// app whose release of the move failed is left, and logged: its old
// database stays read-only until a release succeeds, which copies nothing
// again.

// Branches the two pull requests are opened from.
const (
	ownDatabaseBranch     = "rak/own-database"
	ownDatabaseDoneBranch = "rak/own-database-done"
)

// PullRequestProposer is a GitHub that opens a pull request of files from a
// branch of RAK's own (githubapp.App.ProposeFiles), and finds the one a
// branch has.
type PullRequestProposer interface {
	ProposeFiles(ctx context.Context, repo, base, head string, files map[string][]byte, message, title, body string) (githubapp.ProposedPullRequest, error)
	PullRequestOf(ctx context.Context, repo, head string) (githubapp.ProposedPullRequest, bool, error)
}

// MoveOffFreeDatabase is one look of the move: each project whose app is on
// the Free apps' Postgres has the move proposed, and each whose move has
// served the follow-up. It returns how many pull requests it opened; a
// project that fails is logged, and looked at again. said keeps what was
// logged of a project, so a look that finds it as it was says nothing.
func (e *Engine) MoveOffFreeDatabase(ctx context.Context, said map[string]string) (int, error) {
	install := e.cfg.FreeDBInstall
	if install == "" || !e.cfg.OwnAppDatabases {
		return 0, nil
	}
	prop, ok := e.github.(PullRequestProposer)
	if !ok {
		return 0, nil
	}
	commits, _ := e.github.(CommitReader)
	accounts, err := e.store.AccountSummaries(ctx, e.cfg.Now())
	if err != nil {
		return 0, err
	}
	opened := 0
	for _, a := range accounts {
		if a.Projects == 0 {
			continue
		}
		projects, err := e.store.ProjectsOf(ctx, a.User.ID)
		if err != nil {
			e.cfg.Log.Error("orchestrator: the move off the Free database could not read a customer's projects", "user", a.User.ID, "err", err)
			continue
		}
		for _, p := range projects {
			if p.RepoFullName == "" || p.AppID == "" {
				continue
			}
			switch _, err := e.store.ActiveBuild(ctx, p.ID); {
			case err == nil:
				continue // its build writes the repository: a later look
			case !errors.Is(err, store.ErrNotFound):
				e.cfg.Log.Error("orchestrator: the move off the Free database could not read a project's build", "project", p.ID, "err", err)
				continue
			}
			note, pr, err := e.moveOneOffFreeDatabase(ctx, p, install, prop, commits)
			if err != nil {
				note = "failed: " + err.Error()
			}
			if pr != nil {
				opened++
			}
			if note == said[p.ID] {
				continue
			}
			said[p.ID] = note
			switch {
			case err != nil:
				e.cfg.Log.Error("orchestrator: an app could not be moved off the Free database", "project", p.ID,
					"repository", p.RepoFullName, "install", install, "err", err)
			case note != "":
				e.cfg.Log.Info("orchestrator: an app's move off the Free database", "project", p.ID,
					"repository", p.RepoFullName, "install", install, "state", note)
			}
		}
	}
	return opened, nil
}

// moveOneOffFreeDatabase is moveOffFreeDatabase, a panic of it this
// project's failure: one repository's file never stops the plan sync.
func (e *Engine) moveOneOffFreeDatabase(ctx context.Context, p store.Project, install string, prop PullRequestProposer, commits CommitReader) (note string, pr *githubapp.ProposedPullRequest, err error) {
	defer func() {
		if v := recover(); v != nil {
			note, pr, err = "", nil, fmt.Errorf("the move stopped: %v", v)
		}
	}()
	return e.moveOffFreeDatabase(ctx, p, install, prop, commits)
}

// moveOffFreeDatabase looks at one project: what it opened, if anything,
// and what its move stands at, in a few words ("" where the app is not on
// install).
func (e *Engine) moveOffFreeDatabase(ctx context.Context, p store.Project, install string, prop PullRequestProposer, commits CommitReader) (string, *githubapp.ProposedPullRequest, error) {
	file, err := e.github.File(ctx, p.RepoFullName, e.cfg.Branch, shapeFile)
	if err != nil {
		if githubapp.StatusOf(err) == 404 {
			return "", nil, nil
		}
		return "", nil, fmt.Errorf("read %s: %w", shapeFile, err)
	}
	st, err := template.FreeDatabaseOf(file, p.Slug, install)
	if err != nil {
		return "", nil, err
	}
	switch {
	case len(st.On) > 0:
		return e.proposeMove(ctx, p, install, file, st.On, prop)
	case len(st.Moving) > 0:
		return e.proposeMoveDone(ctx, p, install, file, prop, commits)
	}
	return "", nil, nil
}

// proposeMove opens the move's pull request, where its branch has none.
func (e *Engine) proposeMove(ctx context.Context, p store.Project, install string, file []byte, services []string, prop PullRequestProposer) (string, *githubapp.ProposedPullRequest, error) {
	if pr, found, err := prop.PullRequestOf(ctx, p.RepoFullName, ownDatabaseBranch); err != nil {
		return "", nil, err
	} else if found {
		return "move " + prState(pr), nil, nil
	}
	app, err := e.infra.Application(ctx, p.AppID)
	if err != nil {
		return "", nil, fmt.Errorf("read the app's application: %w", err)
	}
	if app.Status != "" && app.Status != "active" {
		// A push releases no inactive application, so the copy would never
		// run: its data stays where it is, for a person.
		return "not moved: its application is " + app.Status, nil, nil
	}
	out, changed, err := template.ApplyOwnDatabase(file, p.Slug, install)
	if err != nil || !changed {
		return "", nil, err
	}
	db := template.AppDatabase(p.Slug)
	title := "Move the app's data to a database of its own"
	body := "RAK gives every app a database of its own in the infrastructure's shared Postgres. This app's is still on `" + install +
		"`, the Postgres the Free apps shared, which is to be deleted.\n\n" +
		"This declares the app's own database, `" + db + "`, and points " + strings.Join(codeNames(services), " and ") + " at it. " +
		"The old database stays connected as `" + template.OldDatabaseEnv + "` for one release.\n\n" +
		"**When this merges,** the release copies the app's data before its new version starts: the step of the pipeline that reads both " +
		"makes the old database read-only, copies it into `" + db + "`, and checks that every table has the same rows. " +
		"Writes to the app fail for the minute or two until the new version serves; nothing written is lost. " +
		"If the copy fails, the old database takes writes again and the release fails, with the app as it was.\n\n" +
		"Once the release has served, RAK opens a second pull request taking `" + template.OldDatabaseEnv + "` out."
	pr, err := prop.ProposeFiles(ctx, p.RepoFullName, e.cfg.Branch, ownDatabaseBranch, map[string][]byte{shapeFile: out},
		"RAK: move the app's data to a database of its own", title, body)
	if err != nil {
		return "", nil, fmt.Errorf("open the move's pull request: %w", err)
	}
	return "move opened: " + pr.URL, &pr, nil
}

// proposeMoveDone opens the follow-up once a release of the moved file has
// served: the newest release succeeded, and inframan.yaml is as it was then.
func (e *Engine) proposeMoveDone(ctx context.Context, p store.Project, install string, file []byte, prop PullRequestProposer, commits CommitReader) (string, *githubapp.ProposedPullRequest, error) {
	if pr, found, err := prop.PullRequestOf(ctx, p.RepoFullName, ownDatabaseDoneBranch); err != nil {
		return "", nil, err
	} else if found {
		return "follow-up " + prState(pr), nil, nil
	}
	if commits == nil {
		return "moved: RAK's GitHub reads no commits, so it cannot tell the move served", nil, nil
	}
	rels, err := e.infra.Releases(ctx, p.AppID)
	if err != nil {
		return "", nil, fmt.Errorf("read the app's releases: %w", err)
	}
	if len(rels) == 0 || rels[0].Commit == "" {
		return "moved: waiting for its release", nil, nil
	}
	newest := rels[0]
	switch newest.Status {
	case "succeeded":
	case "failed":
		return "moved: its newest release (" + newest.Commit + ") failed; the next release copies the data, or finds it copied", nil, nil
	default:
		return "moved: waiting for its release", nil, nil
	}
	head, err := commits.BranchHead(ctx, p.RepoFullName, e.cfg.Branch)
	if err != nil {
		return "", nil, fmt.Errorf("read the app's branch: %w", err)
	}
	changed, err := commits.ChangedFiles(ctx, p.RepoFullName, newest.Commit, head)
	if err != nil {
		return "", nil, fmt.Errorf("compare the released commit with the branch: %w", err)
	}
	if slices.Contains(changed, shapeFile) {
		// The release served a file from before the move: the move's own
		// release is still to come.
		return "moved: waiting for its release", nil, nil
	}
	out, dropped, err := template.DropOldDatabase(file, p.Slug, install)
	if err != nil || !dropped {
		return "", nil, err
	}
	body := "The app's data was copied to its own database, `" + template.AppDatabase(p.Slug) + "`, by the release of " + newest.Commit +
		", which has served.\n\nThis takes the old connection, `" + template.OldDatabaseEnv + "`, out of inframan.yaml, so nothing of the app connects to `" +
		install + "` any more. Its release copies nothing again."
	pr, err := prop.ProposeFiles(ctx, p.RepoFullName, e.cfg.Branch, ownDatabaseDoneBranch, map[string][]byte{shapeFile: out},
		"RAK: the app's old database, no longer connected", "Stop connecting to the old database", body)
	if err != nil {
		return "", nil, fmt.Errorf("open the follow-up pull request: %w", err)
	}
	return "follow-up opened: " + pr.URL, &pr, nil
}

// prState is a pull request in a few words.
func prState(pr githubapp.ProposedPullRequest) string {
	switch {
	case pr.Merged:
		return "merged: " + pr.URL
	case pr.State == "closed":
		return "closed without merging, not opened again: " + pr.URL
	}
	return "waiting to be merged: " + pr.URL
}

func codeNames(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "`" + n + "`"
	}
	return out
}
