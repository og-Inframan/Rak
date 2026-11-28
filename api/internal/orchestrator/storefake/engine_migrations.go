package storefake

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

// The moves onto rak-engine (store.EngineMigrations) in memory, as the
// Postgres store keeps them: one queued or running a project, one running
// at all, a move build started with its move in one step, and a move ended
// live setting its project's backend.

var _ store.EngineMigrations = (*Store)(nil)

type moveFake struct {
	moves    []*store.EngineMigration // in the order asked
	backends map[string]string
}

// movesLocked is the fake's moves, made on first use, under the lock.
func (s *Store) movesLocked() *moveFake {
	if s.moves == nil {
		s.moves = &moveFake{backends: map[string]string{}}
	}
	return s.moves
}

func (s *Store) QueueEngineMigrations(_ context.Context, asks []store.MigrationAsk) ([]store.EngineMigration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("QueueEngineMigrations"); err != nil {
		return nil, err
	}
	mf := s.movesLocked()
	// One step: every ask is checked before any is kept.
	var made []*store.EngineMigration
	out := make([]store.EngineMigration, 0, len(asks))
	for _, a := range asks {
		if _, ok := s.projects[a.ProjectID]; !ok {
			return nil, store.ErrNotFound
		}
		if open := mf.openOf(a.ProjectID); open != nil {
			out = append(out, *open)
			continue
		}
		for _, m := range made {
			if m.ProjectID == a.ProjectID {
				return nil, fmt.Errorf("%w: engine_migrations_one_open", store.ErrConflict)
			}
		}
		if b := mf.backends[a.ProjectID]; b != store.BackendGo {
			return nil, fmt.Errorf("%w: project %s's backend is %q, not go", store.ErrConflict, a.ProjectID, b)
		}
		now := s.now()
		m := &store.EngineMigration{ID: newID(), ProjectID: a.ProjectID, State: store.MigrationQueued,
			Reason: strings.TrimSpace(a.Reason), AskedBy: a.AskedBy, AskedByEmail: a.AskedByEmail,
			OldTables: []string{}, CreatedAt: now, UpdatedAt: now}
		made = append(made, m)
		out = append(out, *m)
	}
	mf.moves = append(mf.moves, made...)
	return out, nil
}

func (mf *moveFake) openOf(projectID string) *store.EngineMigration {
	for _, m := range mf.moves {
		if m.ProjectID == projectID && !m.State.Ended() {
			return m
		}
	}
	return nil
}

func (mf *moveFake) byID(id string) *store.EngineMigration {
	for _, m := range mf.moves {
		if m.ID == id {
			return m
		}
	}
	return nil
}

func copyMove(m *store.EngineMigration) store.EngineMigration {
	out := *m
	out.OldTables = append([]string{}, m.OldTables...)
	return out
}

func (s *Store) EngineMigration(_ context.Context, id string) (store.EngineMigration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.movesLocked().byID(id)
	if m == nil {
		return store.EngineMigration{}, store.ErrNotFound
	}
	return copyMove(m), nil
}

func (s *Store) EngineMigrationOfBuild(_ context.Context, buildID string) (store.EngineMigration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mf := s.movesLocked()
	for i := len(mf.moves) - 1; i >= 0; i-- {
		if buildID != "" && mf.moves[i].BuildID == buildID {
			return copyMove(mf.moves[i]), nil
		}
	}
	return store.EngineMigration{}, store.ErrNotFound
}

func (s *Store) LatestEngineMigrations(_ context.Context, projectIDs []string) (map[string]store.EngineMigration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := map[string]bool{}
	for _, id := range projectIDs {
		want[id] = true
	}
	out := map[string]store.EngineMigration{}
	for _, m := range s.movesLocked().moves {
		if want[m.ProjectID] {
			out[m.ProjectID] = copyMove(m)
		}
	}
	return out, nil
}

func (s *Store) EngineMigrations(_ context.Context, q store.EngineMigrationQuery) ([]store.EngineMigration, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []store.EngineMigration
	mf := s.movesLocked()
	for i := len(mf.moves) - 1; i >= 0; i-- {
		m := mf.moves[i]
		if (q.State == "" || m.State == q.State) && (q.ProjectID == "" || m.ProjectID == q.ProjectID) {
			all = append(all, copyMove(m))
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].CreatedAt.After(all[j].CreatedAt) })
	limit, page := q.Limit, max(q.Page.Page, 1)
	if limit <= 0 {
		limit = store.DefaultAdminLimit
	}
	limit = min(limit, store.MaxAdminLimit)
	from := min((page-1)*limit, len(all))
	to := min(from+limit, len(all))
	return append([]store.EngineMigration{}, all[from:to]...), len(all), nil
}

func (s *Store) EngineMigrationCounts(context.Context) (map[store.MigrationState]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[store.MigrationState]int{}
	for _, st := range store.MigrationStates {
		out[st] = 0
	}
	for _, m := range s.movesLocked().moves {
		out[m.State]++
	}
	return out, nil
}

// waitsForBuild is the Postgres store's word of a queued move whose
// project's build is under way.
const waitsForBuild = "It waits for the app's build under way to end."

func (s *Store) StartNextEngineMigration(context.Context) (store.EngineMigration, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("StartNextEngineMigration"); err != nil {
		return store.EngineMigration{}, false, err
	}
	mf := s.movesLocked()
	for _, m := range mf.moves {
		if m.State == store.MigrationRunning {
			return store.EngineMigration{}, false, nil
		}
	}
	for _, m := range mf.moves {
		if m.State != store.MigrationQueued {
			continue
		}
		now := s.now()
		if b := mf.backends[m.ProjectID]; b != store.BackendGo {
			m.State, m.Error, m.Waiting = store.MigrationFailed, "The app's backend is not the Go backend a move takes it from.", ""
			m.FinishedAt, m.UpdatedAt = &now, now
			continue
		}
		if s.activeBuild(m.ProjectID, "") != nil {
			m.Waiting, m.UpdatedAt = waitsForBuild, now
			return store.EngineMigration{}, false, nil
		}
		b, err := s.insertBuild(store.Build{ProjectID: m.ProjectID, Kind: store.BuildMoveToEngine})
		if err != nil {
			return store.EngineMigration{}, false, err
		}
		m.State, m.BuildID, m.Waiting, m.StartedAt, m.UpdatedAt = store.MigrationRunning, b.ID, "", &now, now
		return copyMove(m), true, nil
	}
	return store.EngineMigration{}, false, nil
}

func (s *Store) SetEngineMigrationTables(_ context.Context, id string, tables []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetEngineMigrationTables"); err != nil {
		return err
	}
	m := s.movesLocked().byID(id)
	if m == nil {
		return store.ErrNotFound
	}
	m.OldTables, m.UpdatedAt = append([]string{}, tables...), s.now()
	return nil
}

func (s *Store) FinishEngineMigration(_ context.Context, id string, state store.MigrationState, report, why string, costMicros int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("FinishEngineMigration"); err != nil {
		return err
	}
	if !state.Ended() {
		return fmt.Errorf("storefake: a move ends live, failed or stopped, not %q", state)
	}
	mf := s.movesLocked()
	m := mf.byID(id)
	if m == nil {
		return store.ErrNotFound
	}
	if m.State.Ended() {
		return nil
	}
	if utf8.RuneCountInString(report) > store.MaxMigrationReport {
		report = string([]rune(report)[:store.MaxMigrationReport-1]) + "…"
	}
	if state == store.MigrationLive {
		why = ""
		mf.backends[m.ProjectID] = store.BackendEngine
	}
	now := s.now()
	m.State, m.Report, m.Error, m.CostMicros, m.Waiting = state, report, strings.TrimSpace(why), max(costMicros, 0), ""
	m.FinishedAt, m.UpdatedAt = &now, now
	return nil
}

func (s *Store) ProjectBackend(_ context.Context, projectID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[projectID]; !ok {
		return "", store.ErrNotFound
	}
	return s.movesLocked().backends[projectID], nil
}

func (s *Store) SetProjectBackend(_ context.Context, projectID, backend string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetProjectBackend"); err != nil {
		return err
	}
	if !store.KnownBackend(backend) {
		return fmt.Errorf("storefake: %q is no backend", backend)
	}
	if _, ok := s.projects[projectID]; !ok {
		return store.ErrNotFound
	}
	s.movesLocked().backends[projectID] = backend
	return nil
}

func (s *Store) ProjectBackends(_ context.Context, projectIDs []string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for _, id := range projectIDs {
		if _, ok := s.projects[id]; ok {
			out[id] = s.movesLocked().backends[id]
		}
	}
	return out, nil
}

func (s *Store) GoProjectIDs(context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ps []*store.Project
	for id, p := range s.projects {
		if s.movesLocked().backends[id] == store.BackendGo && p.RepoFullName != "" {
			ps = append(ps, p)
		}
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].CreatedAt.Before(ps[j].CreatedAt) })
	out := []string{}
	for _, p := range ps {
		out = append(out, p.ID)
	}
	return out, nil
}
