package store

import (
	"context"
	"errors"
	"time"
)

// A build's live feed (activity.go).

var _ ActivityStore = (*Postgres)(nil)

// AddActivity keeps the lines in one transaction, then lets go of the
// build's lines older than its newest KeptActivity.
func (p *Postgres) AddActivity(ctx context.Context, buildID string, lines []Activity) error {
	if !isID(buildID) {
		return ErrNotFound
	}
	if len(lines) == 0 {
		return nil
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	for _, l := range lines {
		var at *time.Time
		if !l.At.IsZero() {
			t := l.At
			at = &t
		}
		if _, err := tx.Exec(ctx, `INSERT INTO build_activity (build_id, run_id, seq, at, step, words, done)
			VALUES ($1, $2, $3, COALESCE($4, clock_timestamp()), $5, $6, $7)`,
			buildID, l.RunID, l.Seq, at, max(l.Step, 0), l.Words, l.Done); err != nil {
			return mapErr(err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM build_activity WHERE build_id = $1 AND id < (
		SELECT id FROM build_activity WHERE build_id = $1 ORDER BY id DESC OFFSET $2 LIMIT 1)`,
		buildID, KeptActivity-1); err != nil {
		return mapErr(err)
	}
	return mapErr(tx.Commit(ctx))
}

const activityCols = "id, build_id::text, run_id, seq, at, step, words, done"

// Activity is the build's feed after afterID, oldest first; from the start,
// its newest tail lines.
func (p *Postgres) Activity(ctx context.Context, buildID string, afterID int64, tail int) ([]Activity, error) {
	out := []Activity{}
	if !isID(buildID) {
		return out, nil
	}
	if tail <= 0 || tail > MaxActivity {
		tail = MaxActivity
	}
	query := `SELECT ` + activityCols + ` FROM build_activity WHERE build_id = $1 AND id > $2 ORDER BY id LIMIT $3`
	if afterID <= 0 {
		query = `SELECT * FROM (SELECT ` + activityCols + ` FROM build_activity WHERE build_id = $1 AND id > $2
			ORDER BY id DESC LIMIT $3) newest ORDER BY id`
	} else {
		tail = MaxActivity
	}
	rows, err := p.pool.Query(ctx, query, buildID, max(afterID, 0), tail)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.ID, &a.BuildID, &a.RunID, &a.Seq, &a.At, &a.Step, &a.Words, &a.Done); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// LastActivity is the newest line of the build's feed read from runID.
func (p *Postgres) LastActivity(ctx context.Context, buildID, runID string) (Activity, bool, error) {
	if !isID(buildID) {
		return Activity{}, false, nil
	}
	var a Activity
	err := p.pool.QueryRow(ctx, `SELECT `+activityCols+` FROM build_activity
		WHERE build_id = $1 AND run_id = $2 ORDER BY id DESC LIMIT 1`, buildID, runID).
		Scan(&a.ID, &a.BuildID, &a.RunID, &a.Seq, &a.At, &a.Step, &a.Words, &a.Done)
	switch err := mapErr(err); {
	case errors.Is(err, ErrNotFound):
		return Activity{}, false, nil
	case err != nil:
		return Activity{}, false, err
	}
	return a, true, nil
}

var _ PaceStore = (*Postgres)(nil)

// FirstStepTimes is how long the newest first builds that went live took
// from their go stage's "Wrote …" line (where the step begins) to their end.
func (p *Postgres) FirstStepTimes(ctx context.Context, limit int) ([]time.Duration, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := p.pool.Query(ctx, `SELECT EXTRACT(EPOCH FROM b.finished_at - e.at)::bigint
		FROM builds b
		JOIN LATERAL (SELECT at FROM build_events
			WHERE build_id = b.id AND stage = 'go' AND message LIKE 'Wrote %'
			ORDER BY id DESC LIMIT 1) e ON true
		WHERE b.kind = 'initial' AND b.status = 'succeeded' AND b.spec_id IS NOT NULL
			AND b.change_id IS NULL AND b.finished_at > e.at
		ORDER BY b.finished_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []time.Duration
	for rows.Next() {
		var s int64
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, time.Duration(s)*time.Second)
	}
	return out, rows.Err()
}
