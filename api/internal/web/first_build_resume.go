package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/store"
)

// A first build that stopped part-way, step 1 live and a later step of the
// spec failed (a cluster that could not be reached, say), is tried again from
// the first step not live: by its owner's Try again from step N, or by RAK's
// support from the admin console on the owner's behalf. The project's read
// says whether there is such a build and from which step
// (first_build_resume); the planner reads the same, and tells the owner of
// the button only where it is there.

// firstBuildResumer is the store's try again of a stopped first build in one
// transaction, which the Postgres store has.
type firstBuildResumer interface {
	ResumeFirstBuild(ctx context.Context, projectID string) (store.Build, error)
}

// firstBuildResumeView is what the project's read says of a first build to
// try again: the step it goes on from, of how many the spec has.
type firstBuildResumeView struct {
	Step  int `json:"step"`
	Steps int `json:"steps"`
}

// firstBuildResumeOf is the first build of builds bs (the project's) to try
// again (store.FirstBuildResume), nil where there is none or the spec it
// built cannot be read (logged).
func (s *Server) firstBuildResumeOf(ctx context.Context, bs []store.Build) *firstBuildResumeView {
	if _, ok := s.store.(firstBuildResumer); !ok {
		return nil
	}
	last, ok := store.LastSpecBuild(bs)
	if !ok {
		return nil
	}
	sp, err := s.store.Spec(ctx, last.SpecID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Warn("a build's spec could not be read", "project", last.ProjectID, "err", err)
		}
		return nil
	}
	b, ok := store.FirstBuildResume(bs, sp)
	if !ok {
		return nil
	}
	return &firstBuildResumeView{Step: b.Step, Steps: sp.StepCount()}
}

// The refusals of a first build tried again.
const (
	nothingToResumeCode    = "nothing_to_resume"
	nothingToResumeMessage = "This build has no step to try again: it finished, or never put a step live."
)

// handleResumeBuild is the owner's Try again from step N: the first build that
// stopped part-way queued again from the step not live, 202 {build}. 409
// build_running while a build is queued or running, nothing_to_resume where
// nothing stopped; the owner's plan and credits are checked as for any build.
func (s *Server) handleResumeBuild(w http.ResponseWriter, r *http.Request) {
	pr := projectOf(r)
	build, ok := s.resumeFirstBuild(w, r, pr)
	if !ok {
		return
	}
	s.note(r.Context(), pr.ID, "Build tried again: RAK builds step "+strconv.Itoa(build.Step)+" again.")
	s.log.Info("first build resumed", "project", pr.ID, "build", build.ID, "step", build.Step)
	writeJSON(w, http.StatusAccepted, map[string]any{"build": build})
}

// handleAdminResumeBuild is RAK's support trying a stopped first build again
// on the owner's behalf: answered as the owner's is, the owner's credits
// paying, the chat's note saying who started it, and kept in the audit log.
func (s *Server) handleAdminResumeBuild(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	build, ok := s.resumeFirstBuild(w, r, pr)
	if !ok {
		return
	}
	s.note(ctx, pr.ID, "Build tried again by RAK support, on your behalf: RAK builds step "+strconv.Itoa(build.Step)+" again.")
	details, _ := json.Marshal(map[string]any{"build_id": build.ID, "step": build.Step})
	s.auditAfter(ctx, store.AuditEntry{Action: "build.resume", UserID: pr.UserID, ProjectID: pr.ID, Details: details})
	admin, _ := auth.UserFrom(ctx)
	s.log.Info("an admin resumed a first build for the customer", "project", pr.ID, "build", build.ID,
		"step", build.Step, "admin", admin.ID)
	writeJSON(w, http.StatusAccepted, map[string]any{"build": build})
}

// resumeFirstBuild checks and queues project pr's stopped first build again,
// answering its refusals; ok is false where it answered one.
func (s *Server) resumeFirstBuild(w http.ResponseWriter, r *http.Request, pr store.Project) (store.Build, bool) {
	ctx := r.Context()
	resumer, ok := s.store.(firstBuildResumer)
	if !ok {
		s.failed(w, "a build could not be tried again", errors.New("the store tries no build again"))
		return store.Build{}, false
	}
	if s.refuseWhileActive(ctx, w, pr) {
		return store.Build{}, false
	}
	builds, err := s.store.BuildsOf(ctx, pr.ID)
	if err != nil {
		s.failed(w, "builds could not be read", err)
		return store.Build{}, false
	}
	if s.firstBuildResumeOf(ctx, builds) == nil {
		writeError(w, http.StatusConflict, nothingToResumeCode, nothingToResumeMessage)
		return store.Build{}, false
	}
	if s.refuseBuild(ctx, w, pr) {
		return store.Build{}, false
	}
	build, err := resumer.ResumeFirstBuild(ctx, pr.ID)
	switch {
	case errors.Is(err, store.ErrBuildActive):
		writeError(w, http.StatusConflict, "build_running", "A build of this project is running: wait for it to finish.")
		return store.Build{}, false
	case errors.Is(err, store.ErrNothingToResume):
		writeError(w, http.StatusConflict, nothingToResumeCode, nothingToResumeMessage)
		return store.Build{}, false
	case s.refusedQueue(w, err, nothingToResumeCode, nothingToResumeMessage):
		return store.Build{}, false
	}
	return build, true
}
