package store

import (
	"context"
	"errors"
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
	tag, err := p.pool.Exec(ctx, `UPDATE builds SET published_pr = $3, published_seq = $2
		WHERE id = $1 AND task_seq = $2`, buildID, seq, pr)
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
