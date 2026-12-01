package storefake

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// Investigations of reported bugs, as store.Postgres keeps them
// (store.InvestigationStore).

var _ store.InvestigationStore = (*Store)(nil)

func (s *Store) CreateInvestigation(_ context.Context, inv store.Investigation) (store.Investigation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("CreateInvestigation"); err != nil {
		return store.Investigation{}, err
	}
	if _, ok := s.projects[inv.ProjectID]; !ok {
		return store.Investigation{}, store.ErrNotFound
	}
	if why := store.InvestigationProblem(inv); why != "" {
		return store.Investigation{}, errors.New("storefake: " + why)
	}
	lead := inv.LeadID == ""
	for _, v := range s.investigations {
		if inv.ChangeID != "" && v.ChangeID == inv.ChangeID {
			return store.Investigation{}, store.ErrConflict
		}
		lead = lead || (v.ID == inv.LeadID && v.ProjectID == inv.ProjectID)
	}
	if !lead {
		return store.Investigation{}, store.ErrNotFound
	}
	v := store.Investigation{ID: newID(), ProjectID: inv.ProjectID, ChangeID: inv.ChangeID, Trigger: inv.Trigger,
		RequestedBy: inv.RequestedBy, Complaint: strings.TrimSpace(inv.Complaint), Status: store.InvestigationQueued,
		CommitSHA: inv.CommitSHA, LeadID: inv.LeadID, Evidence: []string{},
		CreatedAt: s.now().Add(time.Duration(len(s.investigations)))}
	if inv.Status == store.InvestigationReused {
		// Ended as it is kept, with the report of its lead.
		reproduced, now := *inv.Reproduced, s.now()
		v.Status, v.Reproduced, v.Cause, v.FixTask, v.Summary = store.InvestigationReused, &reproduced,
			strings.TrimSpace(inv.Cause), strings.TrimSpace(inv.FixTask), strings.TrimSpace(inv.Summary)
		v.ReportedAt, v.FinishedAt = &now, &now
		for _, e := range inv.Evidence {
			if e = strings.TrimSpace(e); e != "" {
				v.Evidence = append(v.Evidence, e)
			}
		}
	}
	s.investigations = append(s.investigations, v)
	return v, nil
}

func (s *Store) Investigation(_ context.Context, id string) (store.Investigation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.investigations {
		if v.ID == id {
			return v, nil
		}
	}
	return store.Investigation{}, store.ErrNotFound
}

func (s *Store) InvestigationsOf(_ context.Context, projectID string, limit int) ([]store.Investigation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.Investigation{}
	for i := len(s.investigations) - 1; i >= 0; i-- {
		if v := s.investigations[i]; v.ProjectID == projectID {
			out = append(out, v)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) InvestigationOfChange(_ context.Context, changeID string) (store.Investigation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.investigations {
		if changeID != "" && v.ChangeID == changeID {
			return v, nil
		}
	}
	return store.Investigation{}, store.ErrNotFound
}

func (s *Store) InvestigationOfRun(_ context.Context, runID string) (store.Investigation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.investigations {
		if runID != "" && v.RunID == runID {
			return v, nil
		}
	}
	return store.Investigation{}, store.ErrNotFound
}

func (s *Store) ClaimInvestigation(_ context.Context, worker string, lease time.Duration) (store.Investigation, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("ClaimInvestigation"); err != nil {
		return store.Investigation{}, false, err
	}
	now := s.now()
	for i := range s.investigations {
		v := &s.investigations[i]
		if v.Status.Ended() || (v.LeaseUntil != nil && v.LeaseUntil.After(now)) {
			continue
		}
		until := now.Add(lease)
		v.Status, v.ClaimedBy, v.LeaseUntil = store.InvestigationRunning, worker, &until
		if v.StartedAt == nil {
			v.StartedAt = &now
		}
		return *v, true, nil
	}
	return store.Investigation{}, false, nil
}

func (s *Store) SaveInvestigation(_ context.Context, inv store.Investigation, lease time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail("SaveInvestigation"); err != nil {
		return err
	}
	for i := range s.investigations {
		v := &s.investigations[i]
		if v.ID != inv.ID {
			continue
		}
		if v.ClaimedBy != inv.ClaimedBy || v.Status != store.InvestigationRunning {
			return store.ErrLeaseLost
		}
		v.Status, v.RunID, v.Error, v.CostMicros, v.CreditsMilli, v.FinishedAt, v.CommitSHA = inv.Status, inv.RunID, inv.Error,
			inv.CostMicros, inv.CreditsMilli, inv.FinishedAt, inv.CommitSHA
		v.LeaseUntil = nil
		if lease > 0 && !inv.Status.Ended() {
			until := s.now().Add(lease)
			v.LeaseUntil = &until
		}
		return nil
	}
	return store.ErrNotFound
}

func (s *Store) ReportInvestigation(_ context.Context, id string, r store.InvestigationReport) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if why := store.ReportProblem(r); why != "" {
		return errors.New("storefake: " + why)
	}
	for i := range s.investigations {
		v := &s.investigations[i]
		if v.ID != id {
			continue
		}
		if v.Status.Ended() {
			return store.ErrConflict
		}
		reproduced, now := r.Reproduced, s.now()
		v.Reproduced, v.Cause, v.FixTask, v.Summary, v.ReportedAt = &reproduced, strings.TrimSpace(r.Cause),
			strings.TrimSpace(r.FixTask), strings.TrimSpace(r.Summary), &now
		v.Evidence = []string{}
		for _, e := range r.Evidence {
			if e = strings.TrimSpace(e); e != "" {
				v.Evidence = append(v.Evidence, e)
			}
		}
		return nil
	}
	return store.ErrNotFound
}

// Investigations is every investigation kept, oldest first.
func (s *Store) Investigations() []store.Investigation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]store.Investigation(nil), s.investigations...)
}
