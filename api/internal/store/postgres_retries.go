package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ---- Retries (retries.go) ----

var _ ChatRetries = (*Postgres)(nil)

const retryCols = `id, project_id::text, user_id::text, message_id, by_admin, COALESCE(admin_id::text, ''), admin_email,
	after_message_id, status, COALESCE(reply_id, 0), cost_micros, started_at, finished_at`

func scanRetry(row pgx.Row) (ChatRetry, error) {
	var r ChatRetry
	var status string
	err := row.Scan(&r.ID, &r.ProjectID, &r.UserID, &r.MessageID, &r.ByAdmin, &r.AdminID, &r.AdminEmail,
		&r.AfterMessageID, &status, &r.ReplyID, &r.CostMicros, &r.StartedAt, &r.FinishedAt)
	r.Status = RetryStatus(status)
	return r, mapErr(err)
}

// lastCustomerMessage is the project's newest message of the customer's, as
// q reads it.
func lastCustomerMessage(ctx context.Context, q db, projectID string) (Message, error) {
	return scanMessage(q.QueryRow(ctx, "SELECT "+messageCols+` FROM messages
		WHERE project_id = $1 AND role = 'user' AND `+inTranscript+` ORDER BY id DESC LIMIT 1`, projectID))
}

// LastExchange is the project's last exchange: its customer's newest message,
// the messages after it still in the transcript, its newest retry, and the
// specs and changes proposed since it was kept (and specs built with a design
// made since).
func (p *Postgres) LastExchange(ctx context.Context, projectID string) (Exchange, error) {
	if !isID(projectID) {
		return Exchange{}, ErrNotFound
	}
	var ex Exchange
	var err error
	if ex.Message, err = lastCustomerMessage(ctx, p.pool, projectID); err != nil {
		return Exchange{}, err
	}
	rows, err := p.pool.Query(ctx, "SELECT "+messageCols+` FROM messages
		WHERE project_id = $1 AND id > $2 AND `+inTranscript+` ORDER BY id LIMIT $3`, projectID, ex.Message.ID, MaxExchangeAfter)
	if err != nil {
		return Exchange{}, err
	}
	ex.After = []Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			rows.Close()
			return Exchange{}, err
		}
		ex.After = append(ex.After, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Exchange{}, err
	}
	r, err := scanRetry(p.pool.QueryRow(ctx, "SELECT "+retryCols+` FROM chat_retries
		WHERE project_id = $1 AND message_id = $2 ORDER BY id DESC LIMIT 1`, projectID, ex.Message.ID))
	switch {
	case err == nil:
		ex.Retry = &r
	case !errors.Is(err, ErrNotFound):
		return Exchange{}, err
	}
	specRows, err := p.pool.Query(ctx, "SELECT "+specCols+` FROM specs
		WHERE project_id = $1 AND (created_at >= $2 OR COALESCE((design->>'message_id')::bigint, 0) > $3)
		ORDER BY version`, projectID, ex.Message.CreatedAt, ex.Message.ID)
	if err != nil {
		return Exchange{}, err
	}
	ex.Specs = []Spec{}
	for specRows.Next() {
		s, err := scanSpec(specRows)
		if err != nil {
			specRows.Close()
			return Exchange{}, err
		}
		ex.Specs = append(ex.Specs, s)
	}
	specRows.Close()
	if err := specRows.Err(); err != nil {
		return Exchange{}, err
	}
	changeRows, err := p.pool.Query(ctx, "SELECT "+changeCols+` FROM changes
		WHERE project_id = $1 AND created_at >= $2 ORDER BY seq`, projectID, ex.Message.CreatedAt)
	if err != nil {
		return Exchange{}, err
	}
	ex.Changes = []ChangeRequest{}
	for changeRows.Next() {
		c, err := scanChange(changeRows)
		if err != nil {
			changeRows.Close()
			return Exchange{}, err
		}
		ex.Changes = append(ex.Changes, c)
	}
	changeRows.Close()
	return ex, changeRows.Err()
}

// StartRetry begins a retry of the project's last message (ChatRetries).
func (p *Postgres) StartRetry(ctx context.Context, in RetryStart) (ChatRetry, error) {
	if !isID(in.ProjectID) || in.MessageID <= 0 {
		return ChatRetry{}, ErrNotFound
	}
	if in.ByAdmin != (in.AdminEmail != "") || (in.AdminID != "" && !isID(in.AdminID)) {
		return ChatRetry{}, errors.New("store: an admin's retry names its admin, and only an admin's does")
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ChatRetry{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	status, err := lockProject(ctx, tx, in.ProjectID)
	if err != nil {
		return ChatRetry{}, err
	}
	// A retry whose process stopped is ended, as lost.
	if _, err := tx.Exec(ctx, `UPDATE chat_retries SET status = 'failed', finished_at = clock_timestamp()
		WHERE project_id = $1 AND finished_at IS NULL AND started_at < $2`, in.ProjectID, in.StaleBefore); err != nil {
		return ChatRetry{}, err
	}
	var running bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM chat_retries WHERE project_id = $1 AND finished_at IS NULL)",
		in.ProjectID).Scan(&running); err != nil {
		return ChatRetry{}, err
	}
	if running {
		return ChatRetry{}, ErrRetryRunning
	}
	last, err := lastCustomerMessage(ctx, tx, in.ProjectID)
	if errors.Is(err, ErrNotFound) {
		return ChatRetry{}, ErrRetryMoved
	}
	if err != nil {
		return ChatRetry{}, err
	}
	if last.ID != in.MessageID {
		return ChatRetry{}, ErrRetryMoved
	}
	var newer bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM messages
		WHERE project_id = $1 AND id > $2 AND kind <> 'notice' AND `+inTranscript+`)`,
		in.ProjectID, max(in.Through, last.ID)).Scan(&newer); err != nil {
		return ChatRetry{}, err
	}
	if newer {
		return ChatRetry{}, ErrRetryMoved
	}
	// What the answer proposed and the customer accepted is built, or being
	// built, from it: that answer stays.
	var accepted bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM specs WHERE project_id = $1 AND status = 'accepted'
			AND (created_at >= $2 OR COALESCE((design->>'message_id')::bigint, 0) > $3))
		OR EXISTS (SELECT 1 FROM changes WHERE project_id = $1 AND status IN ('accepted', 'done', 'failed')
			AND created_at >= $2)`, in.ProjectID, last.CreatedAt, last.ID).Scan(&accepted); err != nil {
		return ChatRetry{}, err
	}
	if accepted {
		return ChatRetry{}, ErrRetryAccepted
	}
	var through int64
	if err := tx.QueryRow(ctx, "SELECT COALESCE(max(id), 0) FROM messages WHERE project_id = $1", in.ProjectID).Scan(&through); err != nil {
		return ChatRetry{}, err
	}
	var adminID any
	if in.AdminID != "" {
		adminID = in.AdminID
	}
	r, err := scanRetry(tx.QueryRow(ctx, `INSERT INTO chat_retries (project_id, user_id, message_id, by_admin, admin_id, admin_email, after_message_id)
		SELECT id, user_id, $2, $3, $4, $5, $6 FROM projects WHERE id = $1 RETURNING `+retryCols,
		in.ProjectID, in.MessageID, in.ByAdmin, adminID, in.AdminEmail, through))
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.ConstraintName == "chat_retries_one_running" {
			return ChatRetry{}, ErrRetryRunning
		}
		return ChatRetry{}, err
	}
	if len(in.Replace) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE messages SET replaced_at = $3, replaced_by = $4
			WHERE project_id = $1 AND id > $2 AND id = ANY($5) AND `+inTranscript,
			in.ProjectID, last.ID, r.StartedAt, r.ID, in.Replace); err != nil {
			return ChatRetry{}, err
		}
	}
	// The cards the answer proposed are not to be built or applied.
	superseded, err := tx.Exec(ctx, `UPDATE specs SET status = 'superseded'
		WHERE project_id = $1 AND status = 'proposed' AND created_at >= $2`, in.ProjectID, last.CreatedAt)
	if err != nil {
		return ChatRetry{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE changes SET status = 'superseded'
		WHERE project_id = $1 AND status = 'proposed' AND created_at >= $2`, in.ProjectID, last.CreatedAt); err != nil {
		return ChatRetry{}, err
	}
	if superseded.RowsAffected() > 0 && status == ProjectSpecProposed {
		if _, err := tx.Exec(ctx, `UPDATE projects SET status = 'chatting', updated_at = clock_timestamp()
			WHERE id = $1 AND status = 'spec_proposed'
				AND NOT EXISTS (SELECT 1 FROM specs WHERE project_id = $1 AND status = 'proposed')`, in.ProjectID); err != nil {
			return ChatRetry{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return ChatRetry{}, mapErr(err)
	}
	return r, nil
}

// FinishRetry ends a retry (ChatRetries).
func (p *Postgres) FinishRetry(ctx context.Context, id int64, status RetryStatus, replyID, costMicros int64) error {
	if status != RetryAnswered && status != RetryFailed {
		return fmt.Errorf("store: a retry ends answered or failed, not %q", status)
	}
	if costMicros < 0 {
		costMicros = 0
	}
	var reply any
	if replyID > 0 {
		reply = replyID
	}
	_, err := p.pool.Exec(ctx, `UPDATE chat_retries SET status = $2, reply_id = $3, cost_micros = $4,
		finished_at = clock_timestamp() WHERE id = $1 AND finished_at IS NULL`, id, string(status), reply, costMicros)
	return mapErr(err)
}

// RunningRetry is the project's retry running, begun at or after since.
func (p *Postgres) RunningRetry(ctx context.Context, projectID string, since time.Time) (ChatRetry, bool, error) {
	if !isID(projectID) {
		return ChatRetry{}, false, nil
	}
	r, err := scanRetry(p.pool.QueryRow(ctx, "SELECT "+retryCols+` FROM chat_retries
		WHERE project_id = $1 AND finished_at IS NULL AND started_at >= $2`, projectID, since))
	if errors.Is(err, ErrNotFound) {
		return ChatRetry{}, false, nil
	}
	if err != nil {
		return ChatRetry{}, false, err
	}
	return r, true, nil
}

// RetriesOf is the project's retries, oldest first, its newest limit (0 is
// all).
func (p *Postgres) RetriesOf(ctx context.Context, projectID string, limit int) ([]ChatRetry, error) {
	if !isID(projectID) {
		return []ChatRetry{}, nil
	}
	if limit <= 0 {
		limit = 1 << 30
	}
	rows, err := p.pool.Query(ctx, `SELECT * FROM (SELECT `+retryCols+` FROM chat_retries
		WHERE project_id = $1 ORDER BY id DESC LIMIT $2) newest ORDER BY id`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatRetry{}
	for rows.Next() {
		r, err := scanRetry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MessagesWithReplaced is the project's messages, those retries replaced in
// their places, oldest first, its newest limit (0 is all).
func (p *Postgres) MessagesWithReplaced(ctx context.Context, projectID string, limit int) ([]Message, error) {
	return p.messages(ctx, projectID, limit, false)
}
