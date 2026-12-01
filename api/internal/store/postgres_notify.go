package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- Notifications (notify.go) ----

var _ Notifications = (*Postgres)(nil)

const pushSubscriptionCols = "id::text, user_id::text, endpoint, p256dh, auth, user_agent, created_at, last_sent_at"

func scanPushSubscription(row pgx.Row) (PushSubscription, error) {
	var s PushSubscription
	err := row.Scan(&s.ID, &s.UserID, &s.Endpoint, &s.P256DH, &s.Auth, &s.UserAgent, &s.CreatedAt, &s.LastSentAt)
	return s, mapErr(err)
}

func checkPushSubscription(s PushSubscription) error {
	switch {
	case !isID(s.UserID):
		return ErrNotFound
	case s.Endpoint == "" || len(s.Endpoint) > 2048:
		return errors.New("store: a push subscription's endpoint is 1 to 2048 characters")
	case s.P256DH == "" || len(s.P256DH) > 200 || s.Auth == "" || len(s.Auth) > 100:
		return errors.New("store: a push subscription needs its two keys")
	}
	return nil
}

func (p *Postgres) SavePushSubscription(ctx context.Context, s PushSubscription) (PushSubscription, error) {
	if err := checkPushSubscription(s); err != nil {
		return PushSubscription{}, err
	}
	if len(s.UserAgent) > 300 {
		s.UserAgent = s.UserAgent[:300]
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return PushSubscription{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	saved, err := scanPushSubscription(tx.QueryRow(ctx, `INSERT INTO push_subscriptions (id, user_id, endpoint, p256dh, auth, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (endpoint) DO UPDATE SET user_id = EXCLUDED.user_id, p256dh = EXCLUDED.p256dh,
			auth = EXCLUDED.auth, user_agent = EXCLUDED.user_agent, updated_at = clock_timestamp()
		RETURNING `+pushSubscriptionCols,
		newID(), s.UserID, s.Endpoint, s.P256DH, s.Auth, s.UserAgent))
	if err != nil {
		return PushSubscription{}, err
	}
	// The customer's newest are kept.
	if _, err := tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE user_id = $1 AND id NOT IN
		(SELECT id FROM push_subscriptions WHERE user_id = $1 ORDER BY updated_at DESC, id LIMIT $2)`,
		s.UserID, MaxPushSubscriptions); err != nil {
		return PushSubscription{}, err
	}
	return saved, mapErr(tx.Commit(ctx))
}

func (p *Postgres) DeletePushSubscription(ctx context.Context, userID, endpoint string) (bool, error) {
	if !isID(userID) {
		return false, nil
	}
	tag, err := p.pool.Exec(ctx, "DELETE FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2", userID, endpoint)
	return tag.RowsAffected() > 0, mapErr(err)
}

func (p *Postgres) ForgetPushSubscription(ctx context.Context, id string) error {
	if !isID(id) {
		return nil
	}
	_, err := p.pool.Exec(ctx, "DELETE FROM push_subscriptions WHERE id = $1", id)
	return mapErr(err)
}

func (p *Postgres) PushSubscriptionsOf(ctx context.Context, userID string) ([]PushSubscription, error) {
	out := []PushSubscription{}
	if !isID(userID) {
		return out, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+pushSubscriptionCols+` FROM push_subscriptions
		WHERE user_id = $1 ORDER BY updated_at DESC, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		s, err := scanPushSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (p *Postgres) PushSent(ctx context.Context, id string, at time.Time) error {
	if !isID(id) {
		return nil
	}
	_, err := p.pool.Exec(ctx, "UPDATE push_subscriptions SET last_sent_at = $2 WHERE id = $1", id, at)
	return mapErr(err)
}

func (p *Postgres) EmailNotices(ctx context.Context, userID string) (bool, error) {
	if !isID(userID) {
		return false, ErrNotFound
	}
	var on bool
	err := p.pool.QueryRow(ctx, "SELECT email_notices FROM users WHERE id = $1", userID).Scan(&on)
	return on, mapErr(err)
}

func (p *Postgres) SetEmailNotices(ctx context.Context, userID string, on bool) error {
	if !isID(userID) {
		return ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, "UPDATE users SET email_notices = $2 WHERE id = $1", userID, on)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) SeenProject(ctx context.Context, userID, projectID string, visible bool, at time.Time) error {
	if !isID(userID) || !isID(projectID) {
		return ErrNotFound
	}
	col := "hidden_at"
	if visible {
		col = "visible_at"
	}
	// A beat that arrives late never moves the time back.
	_, err := p.pool.Exec(ctx, `INSERT INTO project_presence (user_id, project_id, `+col+`) VALUES ($1, $2, $3)
		ON CONFLICT (user_id, project_id) DO UPDATE SET `+col+` = GREATEST(project_presence.`+col+`, EXCLUDED.`+col+`)`,
		userID, projectID, at)
	return mapErr(err)
}

func (p *Postgres) PresenceOf(ctx context.Context, userID, projectID string) (Presence, error) {
	var pr Presence
	if !isID(userID) || !isID(projectID) {
		return pr, nil
	}
	err := p.pool.QueryRow(ctx, "SELECT visible_at, hidden_at FROM project_presence WHERE user_id = $1 AND project_id = $2",
		userID, projectID).Scan(&pr.VisibleAt, &pr.HiddenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Presence{}, nil
	}
	return pr, mapErr(err)
}

// MomentSources reads notices, and the planner's answers whose turn (the
// messages after the customer's last before it) holds a card. What a retry
// replaced is no moment, and no card of one (retries.go).
func (p *Postgres) MomentSources(ctx context.Context, since time.Time, limit int) ([]MomentSource, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := p.pool.Query(ctx, `
		SELECT id, project_id, user_id, kind, text, data, created_at, cards FROM (
			SELECT m.id, m.project_id::text AS project_id, m.user_id::text AS user_id, m.kind, m.text,
				CASE WHEN m.kind = 'notice' THEN m.data END AS data, m.created_at,
				CASE WHEN m.kind = 'text' THEN (
					SELECT array_agg(c.kind ORDER BY c.id) FROM messages c
					WHERE c.project_id = m.project_id AND c.id < m.id AND c.role = 'assistant'
						AND c.kind IN ('questions', 'palettes', 'design') AND c.replaced_at IS NULL
						AND c.id > COALESCE((SELECT max(u.id) FROM messages u
							WHERE u.project_id = m.project_id AND u.id < m.id AND u.role = 'user'), 0)
				) END AS cards
			FROM messages m
			WHERE m.role = 'assistant' AND m.kind IN ('notice', 'text') AND m.replaced_at IS NULL
				AND m.created_at > GREATEST($1::timestamptz, (SELECT started_at FROM notify_state))
				AND NOT EXISTS (SELECT 1 FROM notify_moments n WHERE n.message_id = m.id)
		) s
		WHERE kind = 'notice' OR cards IS NOT NULL
		ORDER BY id LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MomentSource{}
	for rows.Next() {
		var s MomentSource
		var kind string
		var data []byte
		var cards []string
		if err := rows.Scan(&s.MessageID, &s.ProjectID, &s.UserID, &kind, &s.Text, &data, &s.At, &cards); err != nil {
			return nil, err
		}
		s.Kind = MessageKind(kind)
		if len(data) > 0 {
			s.Data = json.RawMessage(data)
		}
		for _, c := range cards {
			s.Cards = append(s.Cards, MessageKind(c))
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func validMomentKind(k MomentKind) bool {
	switch k {
	case MomentLive, MomentAllLive, MomentChangeLive, MomentFailed, MomentCredits, MomentWaits, MomentMoved, MomentNone:
		return true
	}
	return false
}

func validEmailState(s EmailState) bool {
	switch s {
	case EmailNone, EmailDue, EmailSending, EmailSent, EmailSkipped, EmailFailed:
		return true
	}
	return false
}

func (p *Postgres) ClaimMoment(ctx context.Context, m Moment) (bool, error) {
	if !validMomentKind(m.Kind) {
		return false, fmt.Errorf("store: a moment's kind %q is not one", m.Kind)
	}
	if m.EmailState == "" {
		m.EmailState = EmailNone
	}
	if !validEmailState(m.EmailState) {
		return false, fmt.Errorf("store: a moment's email state %q is not one", m.EmailState)
	}
	if !isID(m.ProjectID) || !isID(m.UserID) {
		return false, ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, `INSERT INTO notify_moments
		(message_id, project_id, user_id, kind, at, words, pushed, push_note, email_state, email_due_at, email_note)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10, $11)
		ON CONFLICT (message_id) DO NOTHING`,
		m.MessageID, m.ProjectID, m.UserID, string(m.Kind), m.At, nullJSON(m.Words), m.Pushed, m.PushNote,
		string(m.EmailState), m.EmailDueAt, m.EmailNote)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() == 1, nil
}

func (p *Postgres) SetMomentPush(ctx context.Context, messageID int64, pushed int, note string) error {
	_, err := p.pool.Exec(ctx, "UPDATE notify_moments SET pushed = $2, push_note = $3 WHERE message_id = $1",
		messageID, max(pushed, 0), cutNote(note))
	return mapErr(err)
}

func (p *Postgres) PushedSince(ctx context.Context, projectID string, since time.Time) (int, error) {
	if !isID(projectID) {
		return 0, nil
	}
	var n int
	err := p.pool.QueryRow(ctx, "SELECT count(*) FROM notify_moments WHERE project_id = $1 AND pushed > 0 AND created_at > $2",
		projectID, since).Scan(&n)
	return n, mapErr(err)
}

const momentCols = `message_id, project_id::text, user_id::text, kind, at, words, pushed, push_note,
	email_state, email_due_at, email_attempts, email_sent_at, email_note`

func scanMoment(row pgx.Row) (Moment, error) {
	var m Moment
	var kind, state string
	var words []byte
	err := row.Scan(&m.MessageID, &m.ProjectID, &m.UserID, &kind, &m.At, &words, &m.Pushed, &m.PushNote,
		&state, &m.EmailDueAt, &m.EmailAttempts, &m.EmailSentAt, &m.EmailNote)
	m.Kind, m.EmailState = MomentKind(kind), EmailState(state)
	if len(words) > 0 {
		m.Words = json.RawMessage(words)
	}
	return m, mapErr(err)
}

func (p *Postgres) ClaimDueEmails(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Moment, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := p.pool.Query(ctx, `UPDATE notify_moments SET email_state = 'sending', email_lease_until = $2
		WHERE message_id IN (
			SELECT message_id FROM notify_moments
			WHERE (email_state = 'due' AND email_due_at <= $1) OR (email_state = 'sending' AND email_lease_until < $1)
			ORDER BY email_due_at, message_id LIMIT $3 FOR UPDATE SKIP LOCKED)
		RETURNING `+momentCols, now, now.Add(lease), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Moment{}
	for rows.Next() {
		m, err := scanMoment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// emailLockSpace is the advisory locks' first key for a project's emails;
// the second is the project's.
const emailLockSpace = 0x72616b6d // "rakm"

func (p *Postgres) ReserveEmail(ctx context.Context, messageID int64, projectID string, max int, window time.Duration, now time.Time) (bool, error) {
	if !isID(projectID) {
		return false, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2))", emailLockSpace, projectID); err != nil {
		return false, err
	}
	var sent int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM notify_moments
		WHERE project_id = $1 AND email_state = 'sent' AND email_sent_at > $2`, projectID, now.Add(-window)).Scan(&sent); err != nil {
		return false, err
	}
	if sent >= max {
		if _, err := tx.Exec(ctx, `UPDATE notify_moments SET email_state = 'skipped', email_note = 'throttled',
			email_lease_until = NULL WHERE message_id = $1 AND email_state = 'sending'`, messageID); err != nil {
			return false, err
		}
		return false, mapErr(tx.Commit(ctx))
	}
	tag, err := tx.Exec(ctx, `UPDATE notify_moments SET email_state = 'sent', email_sent_at = $2, email_lease_until = NULL,
		email_attempts = email_attempts + 1 WHERE message_id = $1 AND email_state = 'sending'`, messageID, now)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		// Another replica holds it (its lease ran out under this one).
		return false, nil
	}
	return true, mapErr(tx.Commit(ctx))
}

func (p *Postgres) SetMomentEmail(ctx context.Context, messageID int64, state EmailState, note string, at *time.Time) error {
	switch state {
	case EmailSkipped, EmailFailed:
		_, err := p.pool.Exec(ctx, `UPDATE notify_moments SET email_state = $2, email_note = $3, email_lease_until = NULL
			WHERE message_id = $1`, messageID, string(state), cutNote(note))
		return mapErr(err)
	case EmailDue:
		if at == nil {
			return errors.New("store: an email due needs when")
		}
		_, err := p.pool.Exec(ctx, `UPDATE notify_moments SET email_state = 'due', email_due_at = $2, email_note = $3,
			email_lease_until = NULL WHERE message_id = $1`, messageID, *at, cutNote(note))
		return mapErr(err)
	}
	return fmt.Errorf("store: a moment's email is set due, skipped or failed, not %s", state)
}

// cutNote is a note of at most 300 characters, on one line.
func cutNote(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300])
	}
	return s
}
