package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Change plans (docs/plans/change-plans.md): a change to a live app is a plan
// of one to six steps, built one after another. The web app reads each with
// its steps, each step's state (progress), the step it is at (step_now) and
// what it is likely to cost (estimate), and lists the project's plans, newest
// first; a plan a step of which failed is tried again from that step.

// changeJSON is a change as the web app reads it: the store's change, and
// about what its steps not live yet cost.
type changeJSON struct {
	store.ChangeRequest
	Estimate changeEstimate `json:"estimate"`
}

// changeEstimate is about how many credits a plan's steps left cost, low to
// high (plans.StepCredits, by the agents that build the project).
type changeEstimate struct {
	CreditsLow  int64 `json:"credits_low"`
	CreditsHigh int64 `json:"credits_high"`
}

// agentsOf is the agents the project's steps are built by: those its
// repository was written with, else its owner's plan's. A plan that cannot
// be read is the light agents', the cheaper estimate.
func (s *Server) agentsOf(ctx context.Context, pr store.Project) plans.Agents {
	if shape, ok := plans.ParseShape(pr.AppliedShape); ok {
		return shape.Agents
	}
	a, err := s.store.Account(ctx, pr.UserID, s.cfg.Now())
	if err != nil {
		s.log.Warn("the plan of a change's estimate could not be read", "project", pr.ID, "error", err.Error())
		return plans.AgentsLite
	}
	return plans.Of(a.Plan).Agents
}

// changeView is c as the web app reads it, its estimate by agents.
func changeView(c store.ChangeRequest, agents plans.Agents) changeJSON {
	left := 0
	for _, st := range c.Progress {
		if st.State != store.StepLive {
			left++
		}
	}
	if len(c.Progress) == 0 {
		left = c.StepCount()
	}
	low, high := plans.StepCredits(agents)
	if c.Status == store.ChangeDone || c.Status == store.ChangeSuperseded {
		left = 0
	}
	return changeJSON{ChangeRequest: c, Estimate: changeEstimate{CreditsLow: low * int64(left), CreditsHigh: high * int64(left)}}
}

// shownChange is the project's change the web app shows: its newest, but
// for an amendment accepted, which is its plan's steps now: the plan.
func (s *Server) shownChange(ctx context.Context, projectID string) (store.ChangeRequest, error) {
	c, err := s.store.LatestChange(ctx, projectID)
	if err != nil || c.Amends == "" || c.Status == store.ChangeProposed || c.Status == store.ChangeSuperseded {
		return c, err
	}
	plan, err := s.store.Change(ctx, c.Amends)
	if errors.Is(err, store.ErrNotFound) {
		return c, nil
	}
	return plan, err
}

// handleListChanges is the project's change plans, newest first, each with
// its progress: the plan view's history.
func (s *Server) handleListChanges(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	cs, err := s.store.ChangesOf(ctx, pr.ID)
	if err != nil {
		s.failed(w, "change plans could not be read", err)
		return
	}
	agents := s.agentsOf(ctx, pr)
	out := make([]changeJSON, 0, len(cs))
	for _, c := range cs {
		out = append(out, changeView(c, agents))
	}
	writeJSON(w, http.StatusOK, map[string]any{"changes": out})
}

// changeResumer is the store's resume of a failed plan in one transaction,
// which the Postgres store has.
type changeResumer interface {
	ResumeChange(ctx context.Context, id string) (store.ChangeRequest, store.Build, error)
}

// handleResumeChange is the customer's Try again from step k: a plan a step
// of which failed builds that step again, the steps after it following. It
// is refused while another build of the project runs, and where the plan
// has nothing to build again.
func (s *Server) handleResumeChange(w http.ResponseWriter, r *http.Request) {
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
	if pr.Status != store.ProjectLive && pr.Status != store.ProjectChanging {
		writeError(w, http.StatusConflict, "project_not_live", "A change is made to a live app, and this one is not live.")
		return
	}
	if !store.Resumable(change) {
		writeError(w, http.StatusConflict, "change_not_resumable", "This change has no step to try again: it is being built, or done.")
		return
	}
	if s.refuseWhileActive(ctx, w, pr) {
		return
	}
	if s.refuseBuild(ctx, w, pr) {
		return
	}
	resumer, ok := s.store.(changeResumer)
	if !ok {
		s.failed(w, "a change could not be resumed", errors.New("the store resumes no change"))
		return
	}
	change, build, err := resumer.ResumeChange(ctx, change.ID)
	switch {
	case errors.Is(err, store.ErrNotResumable):
		writeError(w, http.StatusConflict, "change_not_resumable", "This change has no step to try again: it is being built, or done.")
		return
	case s.refusedQueue(w, err, "change_not_resumable", "This change has no step to try again: it is being built, or done."):
		return
	}
	step := store.StepOfChange(build)
	s.note(ctx, pr.ID, "Change resumed: RAK builds its step "+strconv.Itoa(step)+" again.")
	s.log.Info("change resumed", "project", pr.ID, "change", change.ID, "build", build.ID, "step", step)
	writeJSON(w, http.StatusAccepted, map[string]any{"change": changeView(change, s.agentsOf(ctx, pr)), "build": build})
}
