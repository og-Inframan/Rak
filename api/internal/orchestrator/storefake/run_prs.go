package storefake

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// Builder runs' pull requests, as store.Postgres keeps them
// (store.RunPRStore).

var _ store.RunPRStore = (*Store)(nil)

type runPRs struct {
	prs  []store.RunPR
	seen time.Time
}

func (s *Store) KeepRunPRs(_ context.Context, runID string, prs []store.RunPR) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Not one of Fail's writes: the orchestrator keeps a run's pull requests
	// as it reads them, and a write that fails is only logged, so a build
	// never stops at one.
	if runID == "" || len(runID) > 200 {
		return errors.New("storefake: a run's pull requests are kept by its id, 1 to 200 characters")
	}
	if s.runPRs == nil {
		s.runPRs = map[string]runPRs{}
	}
	s.runPRs[runID] = runPRs{prs: slices.Clone(prs), seen: s.now()}
	return nil
}

func (s *Store) RunPRs(_ context.Context, runID string) ([]store.RunPR, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("RunPRs"); err != nil {
		return nil, time.Time{}, err
	}
	r, ok := s.runPRs[runID]
	if !ok {
		return nil, time.Time{}, store.ErrNotFound
	}
	return slices.Clone(r.prs), r.seen, nil
}
