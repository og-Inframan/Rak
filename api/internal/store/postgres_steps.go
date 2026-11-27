package store

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// Steps builds (docs/plans/builder-loop.md): a steps build's run asks RAK's
// MCP server for its tasks, which knows the build by its run.

// BuildOfRun is the newest build whose run is runID.
func (p *Postgres) BuildOfRun(ctx context.Context, runID string) (Build, error) {
	if runID == "" {
		return Build{}, ErrNotFound
	}
	return scanBuild(p.pool.QueryRow(ctx, "SELECT "+buildCols+
		" FROM builds WHERE run_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1", runID))
}

// PublishTask keeps the pull request the builder said it opened for task
// seq, while the build's task is still seq: a builder that asks again
// after its task moved on writes nothing. No lease is checked or renewed.
func (p *Postgres) PublishTask(ctx context.Context, buildID string, seq, pr int) error {
	if !isID(buildID) {
		return ErrNotFound
	}
	if seq <= 0 || pr <= 0 {
		return errors.New("store: a published task is a task's number and a pull request's, each 1 or more")
	}
	tag, err := p.pool.Exec(ctx, `UPDATE builds SET published_pr = $3, published_seq = $2, published_none = ''
		WHERE id = $1 AND task_seq = $2`, buildID, seq, pr)
	return p.publishedOf(ctx, buildID, tag, err)
}

// ReportNone keeps the builder's word that task seq needed no change, and
// why, while the build's task is still seq. The pull request published
// before is kept: a steps build's last one handled is LastPR, which the
// word of a later task does not change.
func (p *Postgres) ReportNone(ctx context.Context, buildID string, seq int, reason string) error {
	if !isID(buildID) {
		return ErrNotFound
	}
	if seq <= 0 || strings.TrimSpace(reason) == "" {
		return errors.New("store: a task reported done with no change is a task's number and why")
	}
	tag, err := p.pool.Exec(ctx, `UPDATE builds SET published_none = $3, published_seq = $2
		WHERE id = $1 AND task_seq = $2`, buildID, seq, strings.TrimSpace(reason))
	return p.publishedOf(ctx, buildID, tag, err)
}

// publishedOf is the outcome of a write of what the builder published:
// ErrNotFound where the build is gone, nil where its task moved on.
func (p *Postgres) publishedOf(ctx context.Context, buildID string, tag pgconn.CommandTag, err error) error {
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		var one int
		if err := p.pool.QueryRow(ctx, "SELECT 1 FROM builds WHERE id = $1", buildID).Scan(&one); err != nil {
			return mapErr(err)
		}
	}
	return nil
}
