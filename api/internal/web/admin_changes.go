package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A change the planner proposed to a live app, accepted from the admin
// console on the customer's behalf: RAK's support does what the customer's
// Make this change does (handleAcceptChange), with the same checks, the same
// refusals and the same queueing. The change is the customer's work, so
// their plan and credits pay for it, as if they had accepted it themselves:
// nothing is waived, unlike an admin's Retry. The acceptance is kept in the
// audit log, with who accepted which change of which project, and the chat's
// note says RAK support accepted it, so the customer sees who started it.

// adminChangeRoutes is the admin console's routes of a project's pending
// change.
func (s *Server) adminChangeRoutes(m *http.ServeMux) {
	m.Handle("GET /api/admin/projects/{projectId}/changes/pending", s.admin(s.adminProject(s.handleAdminPendingChange)))
	m.Handle("POST /api/admin/projects/{projectId}/changes/{changeId}/accept", s.admin(s.adminProject(s.handleAdminAcceptChange)))
}

// adminPendingChange is the change the planner proposed and the customer has
// not accepted yet, as the admin console shows it: what it is, and about
// what its steps cost the customer. The customer's own words of a bug it
// fixes are not given (fixes_report says there are some).
type adminPendingChange struct {
	ID          string             `json:"id"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	Steps       []store.ChangeStep `json:"steps"`
	Apps        []store.App        `json:"apps"`
	// Amends is the plan whose steps not started yet it replaces, "" for a
	// plan of its own.
	Amends      string         `json:"amends,omitempty"`
	FixesReport bool           `json:"fixes_report"`
	CreatedAt   time.Time      `json:"created_at"`
	Estimate    changeEstimate `json:"estimate"`
}

// handleAdminPendingChange is the project's pending change: {change} (null
// where the newest change is not one proposed), and, with one, the owner's
// plan and credits left (balance), which pay for it once accepted.
func (s *Server) handleAdminPendingChange(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	c, err := s.store.LatestChange(ctx, pr.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && c.Status != store.ChangeProposed) {
		writeJSON(w, http.StatusOK, map[string]any{"change": nil})
		return
	}
	if err != nil {
		s.failed(w, "a change request could not be read", err)
		return
	}
	acct, err := s.accountOf(ctx, pr.UserID)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return
	}
	view := changeView(c, s.agentsOf(ctx, pr))
	pending := adminPendingChange{
		ID: c.ID, Title: c.Title, Description: c.Description, Steps: c.Steps, Apps: c.Apps, Amends: c.Amends,
		FixesReport: c.BugReport != "", CreatedAt: c.CreatedAt, Estimate: view.Estimate,
	}
	if pending.Steps == nil {
		pending.Steps = []store.ChangeStep{}
	}
	if pending.Apps == nil {
		pending.Apps = []store.App{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"change": pending, "plan": acct.Plan.ID, "balance": plans.CreditsFloat(acct.Period.BalanceMilli()),
	})
}

// handleAdminAcceptChange is RAK's support accepting the {changeId} change on
// the customer's behalf: answered as the customer's accept is answered, its
// refusals with the same JSON, and kept in the audit log once accepted.
func (s *Server) handleAdminAcceptChange(w http.ResponseWriter, r *http.Request) {
	s.acceptChange(w, r, projectOf(r), s.acceptBySupport())
}

// The chat's notes of a change RAK's support accepted for the customer.
const (
	supportChangeStarted = "Change started by RAK support, on your behalf."
	supportChangeWaits   = "Change accepted by RAK support, on your behalf: it runs once the build under way is done."
	supportChangeAmended = "Change accepted by RAK support, on your behalf: the steps left of the change being built " +
		"are replaced with it."
)

// acceptBySupport is an admin accepting a change for the customer: the
// chat's notes say so, and the acceptance is kept in the audit log (its row
// that cannot be kept is logged, and the change stands, as accepted).
func (s *Server) acceptBySupport() changeAcceptance {
	return changeAcceptance{
		amended: supportChangeAmended,
		waits:   supportChangeWaits,
		started: supportChangeStarted,
		accepted: func(ctx context.Context, pr store.Project, a acceptedChange) {
			details := map[string]any{"change_id": a.asked, "outcome": a.outcome}
			switch a.outcome {
			case changeAmended:
				details["plan_id"], details["build_id"] = a.change.ID, a.build.ID
			case changeWaits:
				details["waits_for"] = a.build.ID
			default:
				details["build_id"] = a.build.ID
			}
			if a.change.Title != "" {
				details["title"] = a.change.Title
			}
			raw, _ := json.Marshal(details)
			s.auditAfter(ctx, store.AuditEntry{Action: "change.accept", UserID: pr.UserID, ProjectID: pr.ID, Details: raw})
			admin, _ := auth.UserFrom(ctx)
			s.log.Info("an admin accepted a change for the customer", "project", pr.ID, "change", a.asked,
				"outcome", a.outcome, "admin", admin.ID)
		},
	}
}
