package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/store"
)

// MaxProjectName is the longest a project's name may be, in characters.
const MaxProjectName = 80

// MaxTranscript is the most messages GET …/messages answers with: the newest.
const MaxTranscript = 1000

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	projects, err := s.store.ProjectsOf(r.Context(), u.ID)
	if err != nil {
		s.failed(w, "projects could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": projects})
}

// projectsWithin is the store's count-and-create in one, which the Postgres
// store has, so two creates at once cannot pass the limit.
type projectsWithin interface {
	CreateProjectWithin(ctx context.Context, userID, name string, max int) (store.Project, error)
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	name := strings.Join(strings.Fields(body.Name), " ")
	if name == "" || utf8.RuneCountInString(name) > MaxProjectName {
		writeError(w, http.StatusBadRequest, "invalid_name", fmt.Sprintf("A project needs a name of 1 to %d characters.", MaxProjectName))
		return
	}
	var pr store.Project
	var err error
	if within, ok := s.store.(projectsWithin); ok {
		pr, err = within.CreateProjectWithin(r.Context(), u.ID, name, s.cfg.MaxProjects)
	} else {
		var mine []store.Project
		if mine, err = s.store.ProjectsOf(r.Context(), u.ID); err == nil {
			if len(mine) >= s.cfg.MaxProjects {
				err = store.ErrLimit
			} else {
				pr, err = s.store.CreateProject(r.Context(), u.ID, name)
			}
		}
	}
	if errors.Is(err, store.ErrLimit) {
		writeError(w, http.StatusConflict, "project_limit", fmt.Sprintf("You can have %d projects at most.", s.cfg.MaxProjects))
		return
	}
	if err != nil {
		s.failed(w, "a project could not be made", err)
		return
	}
	s.log.Info("project made", "project", pr.ID, "slug", pr.Slug, "user", u.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"project": pr})
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	out := map[string]any{"project": pr}
	spec, err := s.store.LatestSpec(ctx, pr.ID)
	switch {
	case err == nil:
		out["spec"] = spec
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "a spec could not be read", err)
		return
	}
	change, err := s.store.LatestChange(ctx, pr.ID)
	switch {
	case err == nil:
		out["change"] = change
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "a change request could not be read", err)
		return
	}
	builds, err := s.store.BuildsOf(ctx, pr.ID)
	if err != nil {
		s.failed(w, "builds could not be read", err)
		return
	}
	if builds == nil {
		builds = []store.Build{}
	}
	out["builds"] = builds // newest first
	// The build is the one queued or running; with none, there is none.
	active, err := s.store.ActiveBuild(ctx, pr.ID)
	switch {
	case err == nil:
		out["build"] = active
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "the active build could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	msgs, err := s.store.Messages(r.Context(), projectOf(r).ID, MaxTranscript)
	if err != nil {
		s.failed(w, "messages could not be read", err)
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

// buildQueuer is the store's accept-and-queue in one transaction, which the
// Postgres store has.
type buildQueuer interface {
	QueueSpecBuild(ctx context.Context, specID string) (store.Spec, store.Build, error)
	QueueChangeBuild(ctx context.Context, changeID string) (store.ChangeRequest, store.Build, error)
}

// handleBuild is the customer's Build it: the spec accepted and its first
// build queued together, the project building.
func (s *Server) handleBuild(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	var body struct {
		SpecID string `json:"spec_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	spec, err := s.store.Spec(ctx, body.SpecID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && spec.ProjectID != pr.ID) {
		writeError(w, http.StatusNotFound, "spec_not_found", "This project has no such spec.")
		return
	}
	if err != nil {
		s.failed(w, "a spec could not be read", err)
		return
	}
	if pr.Status == store.ProjectLive || pr.Status == store.ProjectChanging {
		writeError(w, http.StatusConflict, "project_live", "This app is live already: ask the planner for a change instead.")
		return
	}
	if refused := s.refuseWhileActive(ctx, w, pr); refused {
		return
	}
	latest, err := s.store.LatestSpec(ctx, pr.ID)
	if err != nil {
		s.failed(w, "a spec could not be read", err)
		return
	}
	if spec.Status != store.SpecProposed || latest.ID != spec.ID {
		writeError(w, http.StatusConflict, "spec_not_current", "This spec is no longer the newest one proposed: build the newest.")
		return
	}

	var build store.Build
	if q, ok := s.store.(buildQueuer); ok {
		_, build, err = q.QueueSpecBuild(ctx, spec.ID)
	} else {
		build, err = s.acceptAndQueue(ctx, pr, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial, SpecID: spec.ID, Attempt: 1},
			store.ProjectBuilding, func() error { _, err := s.store.AcceptSpec(ctx, spec.ID); return err })
	}
	if s.refusedQueue(w, err, "spec_not_current", "This spec is no longer the newest one proposed: build the newest.") {
		return
	}
	s.note(ctx, pr.ID, fmt.Sprintf("Build started: %s.", spec.Title))
	s.log.Info("build queued", "project", pr.ID, "build", build.ID, "kind", build.Kind)
	writeJSON(w, http.StatusAccepted, map[string]any{"build": build})
}

// handleAcceptChange is the customer accepting a change request to their live
// app: the change accepted and its build queued together, the project
// changing.
func (s *Server) handleAcceptChange(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	change, err := s.store.Change(ctx, r.PathValue("changeId"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && change.ProjectID != pr.ID) {
		writeError(w, http.StatusNotFound, "change_not_found", "This project has no such change request.")
		return
	}
	if err != nil {
		s.failed(w, "a change request could not be read", err)
		return
	}
	if refused := s.refuseWhileActive(ctx, w, pr); refused {
		return
	}
	if pr.Status != store.ProjectLive {
		writeError(w, http.StatusConflict, "project_not_live", "A change is made to a live app, and this one is not live.")
		return
	}
	latest, err := s.store.LatestChange(ctx, pr.ID)
	if err != nil {
		s.failed(w, "a change request could not be read", err)
		return
	}
	if change.Status != store.ChangeProposed || latest.ID != change.ID {
		writeError(w, http.StatusConflict, "change_not_current", "This change request is no longer the newest one proposed.")
		return
	}

	var build store.Build
	if q, ok := s.store.(buildQueuer); ok {
		_, build, err = q.QueueChangeBuild(ctx, change.ID)
	} else {
		build, err = s.acceptAndQueue(ctx, pr, store.Build{ProjectID: pr.ID, Kind: store.BuildChange, ChangeID: change.ID, Attempt: 1},
			store.ProjectChanging, func() error { _, err := s.store.AcceptChange(ctx, change.ID); return err })
	}
	if s.refusedQueue(w, err, "change_not_current", "This change request is no longer the newest one proposed.") {
		return
	}
	s.note(ctx, pr.ID, "Change started.")
	s.log.Info("build queued", "project", pr.ID, "build", build.ID, "kind", build.Kind)
	writeJSON(w, http.StatusAccepted, map[string]any{"build": build})
}

// refuseWhileActive answers 409 build_running while the project has a build
// queued or running.
func (s *Server) refuseWhileActive(ctx context.Context, w http.ResponseWriter, pr store.Project) bool {
	active, err := s.store.ActiveBuild(ctx, pr.ID)
	switch {
	case err == nil:
		writeJSON(w, http.StatusConflict, map[string]any{"error": "A build of this project is running: wait for it to finish.",
			"code": "build_running", "build": active})
		return true
	case errors.Is(err, store.ErrNotFound):
		return false
	default:
		s.failed(w, "the active build could not be read", err)
		return true
	}
}

// refusedQueue answers what queueing a build refused: a build that began
// meanwhile, or a proposal that is no longer the newest.
func (s *Server) refusedQueue(w http.ResponseWriter, err error, staleCode, staleMessage string) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrConflict) && strings.Contains(err.Error(), "builds_one_active"):
		writeError(w, http.StatusConflict, "build_running", "A build of this project is running: wait for it to finish.")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, staleCode, staleMessage)
	default:
		s.failed(w, "a build could not be queued", err)
	}
	return true
}

// acceptAndQueue accepts and queues one after the other, for a store with no
// transaction of both: the build is made only once the proposal is
// accepted.
func (s *Server) acceptAndQueue(ctx context.Context, pr store.Project, b store.Build, status store.ProjectStatus, accept func() error) (store.Build, error) {
	if err := accept(); err != nil {
		return store.Build{}, err
	}
	build, err := s.store.CreateBuild(ctx, b)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return store.Build{}, fmt.Errorf("%w: builds_one_active", store.ErrConflict)
		}
		return store.Build{}, err
	}
	pr.Status, pr.Error = status, ""
	if err := s.store.UpdateProject(ctx, pr); err != nil {
		return store.Build{}, err
	}
	return build, nil
}

// note keeps RAK's own line in the project's transcript; one that cannot be
// kept is logged, the request going on.
func (s *Server) note(ctx context.Context, projectID, text string) {
	if _, err := s.store.AddMessage(ctx, store.Message{ProjectID: projectID, Role: store.RoleSystem, Text: text}); err != nil {
		s.log.Warn("a note could not be kept", "project", projectID, "error", err.Error())
	}
}

func (s *Server) handleBuildEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	build, err := s.store.Build(ctx, r.PathValue("buildId"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && build.ProjectID != pr.ID) {
		writeError(w, http.StatusNotFound, "build_not_found", "This project has no such build.")
		return
	}
	if err != nil {
		s.failed(w, "a build could not be read", err)
		return
	}
	var after int64
	if v := r.URL.Query().Get("after"); v != "" {
		if after, err = strconv.ParseInt(v, 10, 64); err != nil || after < 0 {
			writeError(w, http.StatusBadRequest, "invalid_after", "after is the ID of the last event read, a whole number.")
			return
		}
	}
	events, err := s.store.BuildEvents(ctx, build.ID, after)
	if err != nil {
		s.failed(w, "build events could not be read", err)
		return
	}
	if events == nil {
		events = []store.BuildEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"build": build, "events": events})
}
