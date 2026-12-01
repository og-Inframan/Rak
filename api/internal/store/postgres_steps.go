package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
// seq (Build.ReportSeq), while the build's task is still seq: a builder that
// asks again after its task moved on writes nothing. No lease is checked or
// renewed.
func (p *Postgres) PublishTask(ctx context.Context, buildID string, seq, pr int) error {
	if seq <= 0 || pr <= 0 {
		if !isID(buildID) {
			return ErrNotFound
		}
		return errors.New("store: a published task is a task's number and a pull request's, each 1 or more")
	}
	return p.publish(ctx, buildID, seq, pr, "")
}

// PublishNone keeps the builder's word that it changed nothing for task seq,
// and why, as PublishTask keeps a pull request.
func (p *Postgres) PublishNone(ctx context.Context, buildID string, seq int, why string) error {
	if seq <= 0 || strings.TrimSpace(why) == "" {
		if !isID(buildID) {
			return ErrNotFound
		}
		return errors.New("store: a report of nothing changed is a task's number, 1 or more, and why")
	}
	return p.publish(ctx, buildID, seq, 0, strings.TrimSpace(why))
}

// publish keeps a report of task seq: a pull request, or why there is none.
func (p *Postgres) publish(ctx context.Context, buildID string, seq, pr int, none string) error {
	if !isID(buildID) {
		return ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, `UPDATE builds SET published_pr = $3, published_seq = $2, published_none = $4,
		published_where = '', published_screens = '{}'
		WHERE id = $1 AND (CASE WHEN kind = 'steps' THEN task_seq ELSE attempt END) = $2`, buildID, seq, pr, none)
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

// PublishWhere keeps where the builder said task seq's change is found, and
// the walkthrough's screens on the way to it, while the build's task is
// still seq, as publish keeps a report.
func (p *Postgres) PublishWhere(ctx context.Context, buildID string, seq int, where string, screens []string) error {
	if !isID(buildID) {
		return ErrNotFound
	}
	if seq <= 0 {
		return errors.New("store: where a task's change is found is a task's, 1 or more")
	}
	where, screens, err := WhereOf(where, screens)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	tag, err := p.pool.Exec(ctx, `UPDATE builds SET published_where = $3, published_screens = $4
		WHERE id = $1 AND (CASE WHEN kind = 'steps' THEN task_seq ELSE attempt END) = $2`, buildID, seq, where, screens)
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
