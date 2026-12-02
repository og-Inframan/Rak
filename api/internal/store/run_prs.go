package store

import (
	"context"
	"time"
)

// RunPR is one of a builder's run's pull requests as Inframan last listed it
// to the orchestrator (KeepRunPRs): what RAK's MCP server checks a pull
// request the builder reports against (rak_next_task's published.pr)
// before it keeps the report, as the MCP server has no way to Inframan of
// its own (docs/plans/builder-loop.md).
type RunPR struct {
	Number int    `json:"number"`
	Branch string `json:"branch,omitempty"`
	// State is open, merged or closed, "" where the platform did not say.
	State string `json:"state,omitempty"`
	// Unfinished is a partial publish or a draft, which RAK never merges.
	Unfinished bool `json:"unfinished,omitempty"`
}

// RunPRStore keeps each builder run's pull requests as the orchestrator
// last read them. Postgres is one; a Store that is not keeps none.
type RunPRStore interface {
	// KeepRunPRs writes the run's pull requests, every one of them, as
	// Inframan lists them now, and when: each write replaces the last.
	KeepRunPRs(ctx context.Context, runID string, prs []RunPR) error
	// RunPRs is the run's pull requests as last kept, and when they were;
	// ErrNotFound where none were kept for it.
	RunPRs(ctx context.Context, runID string) (prs []RunPR, seen time.Time, err error)
}
