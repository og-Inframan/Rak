package storefake

import (
	"context"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// Checks of what builds released, as store.Postgres keeps them
// (store.CheckStore).

var _ store.CheckStore = (*Store)(nil)

func (s *Store) CreateCheck(_ context.Context, c store.Check) (store.Check, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("CreateCheck"); err != nil {
		return store.Check{}, err
	}
	if _, ok := s.projects[c.ProjectID]; !ok {
		return store.Check{}, store.ErrNotFound
	}
	if _, ok := s.builds[c.BuildID]; !ok {
		return store.Check{}, store.ErrNotFound
	}
	if strings.TrimSpace(c.Subject) == "" || c.Seq < 1 || c.Round < 1 {
		return store.Check{}, fmt.Errorf("storefake: a check names its subject, its task and its round")
	}
	for _, x := range s.checks {
		if x.ProjectID == c.ProjectID && x.Subject == c.Subject && x.Round == c.Round {
			return store.Check{}, fmt.Errorf("%w: checks_project_id_subject_round_key", store.ErrConflict)
		}
	}
	c.ID, c.Status, c.Verdict, c.Issues, c.Summary, c.CostMicros = newID(), store.CheckRunning, "", nil, "", 0
	c.CreatedAt, c.ReportedAt, c.FinishedAt = s.now(), nil, nil
	s.checks = append(s.checks, c)
	return c, nil
}

func (s *Store) ChecksOf(_ context.Context, projectID, subject string) ([]store.Check, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.Check{}
	for _, c := range s.checks {
		if c.ProjectID == projectID && c.Subject == subject {
			out = append(out, copyCheck(c))
		}
	}
	return out, nil
}

func (s *Store) CheckOfRun(_ context.Context, runID string) (store.Check, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.checks {
		if runID != "" && c.RunID == runID {
			return copyCheck(c), nil
		}
	}
	return store.Check{}, store.ErrNotFound
}

func (s *Store) SetCheckRun(_ context.Context, id, runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SetCheckRun"); err != nil {
		return err
	}
	for i := range s.checks {
		if s.checks[i].ID == id {
			s.checks[i].RunID = runID
			return nil
		}
	}
	return store.ErrNotFound
}

func (s *Store) ReportCheck(_ context.Context, id, verdict, summary string, issues []store.CheckIssue) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("ReportCheck"); err != nil {
		return err
	}
	if verdict != store.VerdictPass && verdict != store.VerdictIssues {
		return fmt.Errorf("storefake: %q is no verdict", verdict)
	}
	for i := range s.checks {
		c := &s.checks[i]
		if c.ID != id {
			continue
		}
		if c.Status != store.CheckRunning {
			return fmt.Errorf("%w: the check has ended (%s)", store.ErrConflict, c.Status)
		}
		t := s.now()
		c.Verdict, c.Summary, c.Issues, c.ReportedAt = verdict, summary, append([]store.CheckIssue(nil), issues...), &t
		return nil
	}
	return store.ErrNotFound
}

func (s *Store) FinishCheck(_ context.Context, id string, status store.CheckStatus, costMicros int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("FinishCheck"); err != nil {
		return err
	}
	if status == store.CheckRunning || status == "" {
		return fmt.Errorf("storefake: a check ends passed, with issues or with no verdict, not %q", status)
	}
	for i := range s.checks {
		c := &s.checks[i]
		if c.ID != id {
			continue
		}
		c.Status, c.CostMicros = status, max(costMicros, 0)
		if c.FinishedAt == nil {
			t := s.now()
			c.FinishedAt = &t
		}
		return nil
	}
	return store.ErrNotFound
}

// Checks is every check kept, oldest first (tests).
func (s *Store) Checks() []store.Check {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]store.Check, len(s.checks))
	for i, c := range s.checks {
		out[i] = copyCheck(c)
	}
	return out
}

func copyCheck(c store.Check) store.Check {
	c.Issues = append([]store.CheckIssue(nil), c.Issues...)
	return c
}
