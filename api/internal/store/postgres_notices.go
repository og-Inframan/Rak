package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ---- Notices (notice.go) ----

// MessagesAfter is the project's messages after afterID, oldest first, at
// most MaxMessagesAfter; kind "" is every kind. A message a retry replaced is
// left out.
func (p *Postgres) MessagesAfter(ctx context.Context, projectID string, afterID int64, kind MessageKind) ([]Message, error) {
	if !isID(projectID) {
		return []Message{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+messageCols+` FROM messages
		WHERE project_id = $1 AND id > $2 AND ($3 = '' OR kind = $3) AND `+inTranscript+` ORDER BY id LIMIT $4`,
		projectID, afterID, string(kind), MaxMessagesAfter)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddNotice keeps a notice once by its key.
func (p *Postgres) AddNotice(ctx context.Context, n Notice) (Message, bool, error) {
	return insertNotice(ctx, p.pool, n)
}

// FinishBuildAndNotify is FinishBuildAndQueue with the build's notice kept in
// its transaction.
func (p *Postgres) FinishBuildAndNotify(ctx context.Context, finished Build, next Build, notice NoticeFunc) (Build, error) {
	return p.finishBuild(ctx, finished, next, notice)
}

// keepNoticeOf keeps, in the transaction that finishes a build, the notice
// it ends with: worked out from the build made after it, and its change.
func keepNoticeOf(ctx context.Context, tx pgx.Tx, projectID string, made Build, notice NoticeFunc) error {
	if notice == nil {
		return nil
	}
	var change *ChangeRequest
	if (made.Kind == BuildChange || made.ChangeRun()) && made.ChangeID != "" {
		c, err := scanChange(tx.QueryRow(ctx, "SELECT "+changeCols+" FROM changes WHERE id = $1", made.ChangeID))
		switch {
		case err == nil:
			change = &c
		case !errors.Is(err, ErrNotFound):
			return err
		}
	}
	n := notice(made, change)
	if n == nil {
		return nil
	}
	switch n.Message.ProjectID {
	case "":
		n.Message.ProjectID = projectID
	case projectID:
	default:
		return errors.New("store: a build's notice is of another project")
	}
	_, _, err := insertNotice(ctx, tx, *n)
	return err
}

// checkNotice fills a notice's kind and role, and refuses one that is not a
// notice or has no key.
func checkNotice(n *Notice) error {
	n.Key = strings.TrimSpace(n.Key)
	if n.Key == "" || len(n.Key) > MaxNoticeKey {
		return fmt.Errorf("store: a notice's key is 1 to %d characters", MaxNoticeKey)
	}
	if n.Message.Kind == "" {
		n.Message.Kind = KindNotice
	}
	if n.Message.Role == "" {
		n.Message.Role = RoleAssistant
	}
	if n.Message.Kind != KindNotice {
		return fmt.Errorf("store: a notice is a message of kind %s, not %s", KindNotice, n.Message.Kind)
	}
	return checkMessage(&n.Message)
}

// insertNotice keeps the notice where its key is not kept yet, else reads the
// one that is: one statement, so two at once keep one.
func insertNotice(ctx context.Context, q querier, n Notice) (Message, bool, error) {
	if err := checkNotice(&n); err != nil {
		return Message{}, false, err
	}
	if !isID(n.Message.ProjectID) {
		return Message{}, false, ErrNotFound
	}
	m, err := scanMessage(q.QueryRow(ctx, `INSERT INTO messages (project_id, user_id, role, kind, text, data, notice_key)
		SELECT id, user_id, $2, $3, $4, $5::jsonb, $6 FROM projects WHERE id = $1
		ON CONFLICT (project_id, notice_key) WHERE notice_key IS NOT NULL DO NOTHING
		RETURNING `+messageCols,
		n.Message.ProjectID, string(n.Message.Role), string(n.Message.Kind), n.Message.Text, nullJSON(n.Message.Data), n.Key))
	if err == nil {
		return m, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Message{}, false, err
	}
	// Kept already, or no such project.
	m, err = scanMessage(q.QueryRow(ctx, "SELECT "+messageCols+" FROM messages WHERE project_id = $1 AND notice_key = $2",
		n.Message.ProjectID, n.Key))
	return m, false, err
}
