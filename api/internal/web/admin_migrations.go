package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/store"
)

// Moves onto rak-engine, as the admin console asks for them and reads them
// (docs/plans/engine-switch.md, part M; store.EngineMigrations): a Go app's
// move asked for with why, each asked for kept in the audit log, and the
// moves listed with where they stand. The moves run one at a time
// (orchestrator.RunEngineMigrations); asking queues them.

// maxMovesAsked is the most apps one ask moves.
const maxMovesAsked = 500

// minMoveReason is the shortest reason a move is asked for with.
const minMoveReason = 3

// adminMove is a move as the console reads it; its report only where one
// move is read.
type adminMove struct {
	ID           string               `json:"id"`
	ProjectID    string               `json:"project_id"`
	Project      *adminProjectRef     `json:"project,omitempty"`
	BuildID      string               `json:"build_id,omitempty"`
	State        store.MigrationState `json:"state"`
	Reason       string               `json:"reason"`
	AskedByEmail string               `json:"asked_by_email,omitempty"`
	OldTables    []string             `json:"old_tables"`
	Report       string               `json:"report,omitempty"`
	Error        string               `json:"error,omitempty"`
	Waiting      string               `json:"waiting,omitempty"`
	CostMicros   int64                `json:"cost_micros"`
	CostPaise    int64                `json:"cost_paise"`
	CreatedAt    time.Time            `json:"created_at"`
	StartedAt    *time.Time           `json:"started_at"`
	FinishedAt   *time.Time           `json:"finished_at"`
}

func (s *Server) adminMoveOf(m store.EngineMigration, withReport bool) adminMove {
	tables := m.OldTables
	if tables == nil {
		tables = []string{}
	}
	v := adminMove{
		ID: m.ID, ProjectID: m.ProjectID, BuildID: m.BuildID, State: m.State, Reason: m.Reason, AskedByEmail: m.AskedByEmail,
		OldTables: tables, Error: m.Error, Waiting: m.Waiting, CostMicros: m.CostMicros, CostPaise: costPaise(s.cfg.Rates, m.CostMicros),
		CreatedAt: m.CreatedAt, StartedAt: m.StartedAt, FinishedAt: m.FinishedAt,
	}
	if withReport {
		v.Report = m.Report
	}
	return v
}

// moves is the store's moves, nil where it keeps none.
func (s *Server) moves() store.EngineMigrations {
	m, _ := s.store.(store.EngineMigrations)
	return m
}

// movesOr is the store's moves, or the refusal said where it keeps none.
func (s *Server) movesOr(w http.ResponseWriter) store.EngineMigrations {
	m := s.moves()
	if m == nil {
		writeError(w, http.StatusNotFound, "not_found", "There is no such API route.")
	}
	return m
}

// withBackends gives each project row its backend and its newest move; a
// store that keeps no moves leaves them as they are.
func (s *Server) withBackends(ctx context.Context, rows []adminProjectRow) error {
	moves := s.moves()
	if moves == nil || len(rows) == 0 {
		return nil
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	backends, err := moves.ProjectBackends(ctx, ids)
	if err != nil {
		return err
	}
	latest, err := moves.LatestEngineMigrations(ctx, ids)
	if err != nil {
		return err
	}
	for i := range rows {
		rows[i].Backend = string(backends[rows[i].ID])
		if m, ok := latest[rows[i].ID]; ok {
			v := s.adminMoveOf(m, false)
			rows[i].Move = &v
		}
	}
	return nil
}

// handleAdminMoveToEngine asks for Go apps' moves onto the engine, with why:
// the projects named (?project_ids), or, with none named, every app still
// on Go. Each app's move is kept in the audit log; the ask is refused
// whole, and nothing queued, where one of them is not on Go. The first in
// line starts at once where nothing runs; the rest wait their turn.
func (s *Server) handleAdminMoveToEngine(w http.ResponseWriter, r *http.Request) {
	moves := s.movesOr(w)
	if moves == nil {
		return
	}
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
	if utf8.RuneCountInString(reason) < minMoveReason {
		writeError(w, http.StatusBadRequest, "invalid_reason", "Say why the apps are moved: a move is RAK's own work on a customer's live app.")
		return
	}
	ids, every := dedupe(body.ProjectIDs), len(body.ProjectIDs) == 0
	if every {
		var err error
		if ids, err = moves.GoProjectIDs(ctx); err != nil {
			s.failed(w, "the apps on Go could not be read", err)
			return
		}
		if len(ids) == 0 {
			writeError(w, http.StatusConflict, "nothing_to_move", "No app runs a Go backend: there is nothing to move.")
			return
		}
	}
	if len(ids) > maxMovesAsked {
		writeError(w, http.StatusBadRequest, "too_many", fmt.Sprintf("Ask for %d moves at most at once.", maxMovesAsked))
		return
	}
	admin, _ := auth.UserFrom(ctx)
	asks := make([]store.MigrationAsk, len(ids))
	for i, id := range ids {
		asks[i] = store.MigrationAsk{ProjectID: id, Reason: reason, AskedBy: admin.ID, AskedByEmail: admin.Email}
	}
	queued, err := moves.QueueEngineMigrations(ctx, asks)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "There is no such project.")
		return
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "not_go", s.notGoWords(ctx, moves, ids))
		return
	case err != nil:
		s.failed(w, "the moves could not be asked for", err)
		return
	}
	for _, m := range queued {
		owner := ""
		if pr, err := s.store.Project(ctx, m.ProjectID); err == nil {
			owner = pr.UserID
		}
		details, _ := json.Marshal(map[string]any{"move_id": m.ID, "state": m.State, "every_go_app": every})
		s.auditAfter(ctx, store.AuditEntry{Action: "engine.move", UserID: owner, ProjectID: m.ProjectID, Reason: reason, Details: details})
	}
	if _, _, err := moves.StartNextEngineMigration(ctx); err != nil {
		// The orchestrator's next look starts it.
		s.log.Warn("the first move asked for was not started; the orchestrator's next look starts it", "error", err.Error())
	}
	out := make([]adminMove, 0, len(queued))
	for _, m := range queued {
		if now, err := moves.EngineMigration(ctx, m.ID); err == nil {
			m = now
		}
		out = append(out, s.adminMoveOf(m, false))
	}
	s.withProjectRefs(ctx, out)
	s.log.Info("an admin asked for moves onto rak-engine", "admin", admin.ID, "moves", len(out))
	writeJSON(w, http.StatusAccepted, map[string]any{"moves": out})
}

// notGoWords says which of the projects asked for does not run a Go backend.
func (s *Server) notGoWords(ctx context.Context, moves store.EngineMigrations, ids []string) string {
	backends, err := moves.ProjectBackends(ctx, ids)
	if err == nil {
		for _, id := range ids {
			if b := backends[id]; b != store.BackendGo {
				name := id
				if pr, err := s.store.Project(ctx, id); err == nil {
					name = pr.Name
				}
				switch b {
				case store.BackendEngine:
					return fmt.Sprintf("%s runs on rak-engine already. Nothing was asked for.", name)
				case store.BackendNone:
					return fmt.Sprintf("%s has no server to move. Nothing was asked for.", name)
				}
				return fmt.Sprintf("%s does not run a Go backend. Nothing was asked for.", name)
			}
		}
	}
	return "An app asked for does not run a Go backend. Nothing was asked for."
}

// dedupe is ids trimmed, empty ones and repeats left out, in order.
func dedupe(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// withProjectRefs names each move's project.
func (s *Server) withProjectRefs(ctx context.Context, moves []adminMove) {
	names := map[string]*adminProjectRef{}
	for i := range moves {
		id := moves[i].ProjectID
		ref, ok := names[id]
		if !ok {
			if pr, err := s.store.Project(ctx, id); err == nil {
				ref = &adminProjectRef{ID: pr.ID, Name: pr.Name, Slug: pr.Slug}
			}
			names[id] = ref
		}
		moves[i].Project = ref
	}
}

// handleAdminMoves is a page of the moves, the newest first, in a state
// (?state=) or of a project (?project_id=), with how many are in each state
// and how many apps are still on Go.
func (s *Server) handleAdminMoves(w http.ResponseWriter, r *http.Request) {
	moves := s.movesOr(w)
	if moves == nil {
		return
	}
	ctx := r.Context()
	page, ok := adminPageOf(w, r)
	if !ok {
		return
	}
	state := store.MigrationState(strings.TrimSpace(r.URL.Query().Get("state")))
	if state != "" && !state.Valid() {
		writeError(w, http.StatusBadRequest, "invalid_state", "?state is queued, running, live, failed or stopped.")
		return
	}
	rows, total, err := moves.EngineMigrations(ctx, store.EngineMigrationQuery{
		State: state, ProjectID: strings.TrimSpace(r.URL.Query().Get("project_id")), Page: page,
	})
	if err != nil {
		s.failed(w, "the moves could not be read", err)
		return
	}
	counts, err := moves.EngineMigrationCounts(ctx)
	if err != nil {
		s.failed(w, "the moves could not be counted", err)
		return
	}
	onGo, err := moves.GoProjectIDs(ctx)
	if err != nil {
		s.failed(w, "the apps on Go could not be read", err)
		return
	}
	out := make([]adminMove, 0, len(rows))
	for _, m := range rows {
		out = append(out, s.adminMoveOf(m, false))
	}
	s.withProjectRefs(ctx, out)
	answer := listAnswer("moves", out, page, total, moreThan(page, total))
	byState := map[store.MigrationState]int{}
	for _, st := range store.MigrationStates {
		byState[st] = counts[st]
	}
	answer["counts"] = byState
	answer["on_go"] = len(onGo)
	writeJSON(w, http.StatusOK, answer)
}

// handleAdminMove is one move, with its report.
func (s *Server) handleAdminMove(w http.ResponseWriter, r *http.Request) {
	moves := s.movesOr(w)
	if moves == nil {
		return
	}
	ctx := r.Context()
	m, err := moves.EngineMigration(ctx, r.PathValue("moveId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such move.")
		return
	}
	if err != nil {
		s.failed(w, "a move could not be read", err)
		return
	}
	out := []adminMove{s.adminMoveOf(m, true)}
	s.withProjectRefs(ctx, out)
	writeJSON(w, http.StatusOK, map[string]any{"move": out[0]})
}
