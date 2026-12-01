package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/orchestrator"
	"github.com/og-inframan/rak/api/internal/store"
)

// A project's builders are told how to build by what RAK keeps in its
// repository, and RAK brings it to the template's before every build after
// the first (orchestrator.refreshBuilders). A project that builds no more
// keeps what it had: here an admin brings it up to date without a build,
// with the same commit (orchestrator.RefreshBuilderFiles). Its push releases
// the builder's application, so a change the builders' agents take (a new
// setting of theirs, as `cache: false`) reaches them before their next run.

// maxBuilderRefreshes is the most projects one ask refreshes.
const maxBuilderRefreshes = 50

// minBuilderRefreshReason is the shortest reason a refresh is asked for with.
const minBuilderRefreshReason = 3

// The states of a project's refresh.
const (
	refreshCommitted = "committed"
	refreshUpToDate  = "up_to_date"
	refreshSkipped   = "skipped"
	refreshFailed    = "failed"
)

// adminBuilderRefresh is one project's refresh as the console reads it.
type adminBuilderRefresh struct {
	Project *adminProjectRef `json:"project,omitempty"`
	ID      string           `json:"project_id"`
	State   string           `json:"state"`
	Commit  string           `json:"commit,omitempty"`
	Files   []string         `json:"files"`
	Why     string           `json:"why,omitempty"`
}

// handleAdminRefreshBuilders brings the projects named (project_ids) to the
// template's builder instructions and tools, with why. Each is taken in
// turn: one with no builder application of its own, or with a build under
// way (which brings them up to date itself), is passed over and said; one
// whose commit fails is said, and the rest go on. Each project taken is
// kept in the audit log, with its commit.
func (s *Server) handleAdminRefreshBuilders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body struct {
		ProjectIDs []string `json:"project_ids"`
		Reason     string   `json:"reason"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	reason, ok := reasonOf(body.Reason)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_reason", fmt.Sprintf("A reason is %d characters at most.", store.MaxAuditReason))
		return
	}
	if utf8.RuneCountInString(reason) < minBuilderRefreshReason {
		writeError(w, http.StatusBadRequest, "invalid_reason", "Say why the builders are refreshed: it is a commit to a customer's repository.")
		return
	}
	ids := dedupe(body.ProjectIDs)
	switch {
	case len(ids) == 0:
		writeError(w, http.StatusBadRequest, "no_projects", "Name the projects whose builders to refresh.")
		return
	case len(ids) > maxBuilderRefreshes:
		writeError(w, http.StatusBadRequest, "too_many", fmt.Sprintf("Refresh %d projects' builders at most at once.", maxBuilderRefreshes))
		return
	}
	if s.cfg.BuilderGitHub == nil {
		writeError(w, http.StatusServiceUnavailable, "no_github", "RAK's GitHub App is not configured here, so no repository can be written.")
		return
	}
	admin, _ := auth.UserFrom(ctx)
	out := make([]adminBuilderRefresh, 0, len(ids))
	for _, id := range ids {
		res := adminBuilderRefresh{ID: id, Files: []string{}}
		pr, err := s.store.Project(ctx, id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			res.State, res.Why = refreshSkipped, "There is no such project."
			out = append(out, res)
			continue
		case err != nil:
			s.failed(w, "a project could not be read", err)
			return
		}
		res.Project = &adminProjectRef{ID: pr.ID, Name: pr.Name, Slug: pr.Slug}
		switch _, err := s.store.ActiveBuild(ctx, pr.ID); {
		case err == nil:
			res.State, res.Why = refreshSkipped, "A build is under way: it brings the builders up to date itself."
			out = append(out, res)
			continue
		case !errors.Is(err, store.ErrNotFound):
			s.failed(w, "a project's build could not be read", err)
			return
		}
		got, err := orchestrator.RefreshBuilderFiles(ctx, s.cfg.BuilderGitHub, builderBranch, pr, s.log)
		switch {
		case errors.Is(err, orchestrator.ErrNoBuilderApp):
			res.State, res.Why = refreshSkipped, "Its builders are not an application of their own, so nothing refreshes them."
		case err != nil:
			s.log.Error("an admin's refresh of a project's builders failed", "project", pr.ID, "error", err.Error())
			res.State, res.Why = refreshFailed, "The commit could not be made: "+err.Error()
		case got.Commit == "":
			res.State = refreshUpToDate
		default:
			res.State, res.Commit, res.Files = refreshCommitted, got.Commit, got.Files
		}
		if res.State != refreshSkipped {
			details, _ := json.Marshal(map[string]any{"state": res.State, "commit": res.Commit, "files": res.Files})
			s.auditAfter(ctx, store.AuditEntry{Action: "builders.refresh", UserID: pr.UserID, ProjectID: pr.ID, Reason: reason, Details: details})
		}
		out = append(out, res)
	}
	s.log.Info("an admin refreshed projects' builders", "admin", admin.ID, "projects", len(out))
	writeJSON(w, http.StatusOK, map[string]any{"refreshes": out})
}

// builderBranch is the branch a project's builders are refreshed on: the
// default branch, which every project's repository has as main.
const builderBranch = "main"
