package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Runs' pull requests (run_prs.go) on Postgres: a row of run_pull_requests
// each run (migration 0053).

var _ RunPRStore = (*Postgres)(nil)

// KeepRunPRs writes the run's pull requests as Inframan lists them now.
func (p *Postgres) KeepRunPRs(ctx context.Context, runID string, prs []RunPR) error {
	if runID == "" || len(runID) > 200 {
		return errors.New("store: a run's pull requests are kept by its id, 1 to 200 characters")
	}
	if prs == nil {
		prs = []RunPR{}
	}
	raw, err := json.Marshal(prs)
	if err != nil {
		return fmt.Errorf("store: a run's pull requests: %w", err)
	}
	_, err = p.pool.Exec(ctx, `INSERT INTO run_pull_requests (run_id, prs, seen_at) VALUES ($1, $2, now())
		ON CONFLICT (run_id) DO UPDATE SET prs = EXCLUDED.prs, seen_at = EXCLUDED.seen_at`, runID, raw)
	return mapErr(err)
}

// RunPRs is the run's pull requests as last kept, and when.
func (p *Postgres) RunPRs(ctx context.Context, runID string) ([]RunPR, time.Time, error) {
	var raw []byte
	var seen time.Time
	err := p.pool.QueryRow(ctx, "SELECT prs, seen_at FROM run_pull_requests WHERE run_id = $1", runID).Scan(&raw, &seen)
	if err != nil {
		return nil, time.Time{}, mapErr(err)
	}
	var prs []RunPR
	if err := json.Unmarshal(raw, &prs); err != nil {
		return nil, time.Time{}, fmt.Errorf("store: a run's pull requests: %w", err)
	}
	return prs, seen, nil
}
