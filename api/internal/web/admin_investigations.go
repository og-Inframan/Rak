package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/store"
)

// RAK's investigator from the admin console (docs/plans/haiku-checker.md,
// mode 2): an operator names what is broken in a project's app, and RAK
// runs its investigator, which reproduces the bug against the app's engine
// in its run, finds its cause and reports it, changing nothing. RAK pays
// for it: its cost is counted in credits on the investigation, never
// charged to the project's owner. The same routes are the operator API, an
// admin's session as every admin route takes.
//
//	POST /api/admin/projects/{projectId}/investigations {"complaint": "…", "reason": "…"} → 202 {"investigation"}
//	GET  /api/admin/projects/{projectId}/investigations → 200 {"investigations": [...]}, newest first
//	GET  /api/admin/investigations/{investigationId}    → 200 {"investigation"}

// adminInvestigationRoutes are the investigations' routes.
func (s *Server) adminInvestigationRoutes(m *http.ServeMux) {
	m.Handle("POST /api/admin/projects/{projectId}/investigations", s.admin(s.handleAdminInvestigate))
	m.Handle("GET /api/admin/projects/{projectId}/investigations", s.admin(s.handleAdminInvestigations))
	m.Handle("GET /api/admin/investigations/{investigationId}", s.admin(s.handleAdminInvestigation))
}

// investigationsOr is the store's investigations, or 503 said.
func (s *Server) investigationsOr(w http.ResponseWriter) store.InvestigationStore {
	invs, ok := s.store.(store.InvestigationStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "no_investigations", "This store keeps no investigations.")
		return nil
	}
	return invs
}

func (s *Server) handleAdminInvestigate(w http.ResponseWriter, r *http.Request) {
	invs := s.investigationsOr(w)
	if invs == nil {
		return
	}
	ctx := r.Context()
	var body struct {
		Complaint string `json:"complaint"`
		Reason    string `json:"reason"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	complaint := strings.TrimSpace(body.Complaint)
	switch {
	case complaint == "":
		writeError(w, http.StatusBadRequest, "no_complaint", "Say what is broken: what someone did, what happened, and what should have.")
		return
	case utf8.RuneCountInString(complaint) > store.MaxComplaint:
		writeError(w, http.StatusBadRequest, "complaint_too_long", "What is broken is 4,000 characters at most.")
		return
	}
	reason, ok := reasonOf(body.Reason)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_reason", "A reason is 500 characters at most.")
		return
	}
	pr, err := s.store.Project(ctx, r.PathValue("projectId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such project.")
		return
	}
	if err != nil {
		s.failed(w, "a project could not be read", err)
		return
	}
	if pr.BuilderAppID == "" || pr.RepoFullName == "" {
		writeError(w, http.StatusConflict, "no_investigator",
			"This project's builders are not an application of their own, so it has no investigator.")
		return
	}
	open, err := invs.InvestigationsOf(ctx, pr.ID, 20)
	if err != nil {
		s.failed(w, "the project's investigations could not be read", err)
		return
	}
	for _, v := range open {
		if v.Trigger == store.InvestigateOperator && !v.Status.Ended() {
			writeError(w, http.StatusConflict, "investigation_open", "An investigation of this project is under way already: wait for it.")
			return
		}
	}
	admin, _ := auth.UserFrom(ctx)
	inv, err := invs.CreateInvestigation(ctx, store.Investigation{ProjectID: pr.ID, Trigger: store.InvestigateOperator,
		RequestedBy: admin.ID, Complaint: complaint})
	if err != nil {
		s.failed(w, "the investigation could not be kept", err)
		return
	}
	details, _ := json.Marshal(map[string]any{"investigation": inv.ID})
	s.auditAfter(ctx, store.AuditEntry{Action: "investigation.start", UserID: pr.UserID, ProjectID: pr.ID, Reason: reason, Details: details})
	writeJSON(w, http.StatusAccepted, map[string]any{"investigation": inv})
}

func (s *Server) handleAdminInvestigations(w http.ResponseWriter, r *http.Request) {
	invs := s.investigationsOr(w)
	if invs == nil {
		return
	}
	list, err := invs.InvestigationsOf(r.Context(), r.PathValue("projectId"), 20)
	if err != nil {
		s.failed(w, "the project's investigations could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"investigations": list})
}

func (s *Server) handleAdminInvestigation(w http.ResponseWriter, r *http.Request) {
	invs := s.investigationsOr(w)
	if invs == nil {
		return
	}
	inv, err := invs.Investigation(r.Context(), r.PathValue("investigationId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such investigation.")
		return
	}
	if err != nil {
		s.failed(w, "the investigation could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"investigation": inv})
}
