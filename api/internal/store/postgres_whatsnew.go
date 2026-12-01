package store

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

var _ WhatsNew = (*Postgres)(nil)

// whatsNewLock is the advisory lock a batch is made under, so two replicas
// told of one release at once make one batch of its entries.
const whatsNewLock int64 = 0x72616b5f6e657773 // "rak_news"

// validWhatsNewID is an entry's ID, as whats_new_entries checks it.
var validWhatsNewID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

func (p *Postgres) TellWhatsNew(ctx context.Context, entries []WhatsNewEntry, revision int, now time.Time) (WhatsNewBatch, bool, error) {
	ids := make([]string, 0, len(entries))
	seen := map[string]bool{}
	for _, e := range entries {
		if !validWhatsNewID.MatchString(e.ID) {
			return WhatsNewBatch{}, false, fmt.Errorf("store: %q is not a what's-new entry's ID", e.ID)
		}
		if seen[e.ID] {
			return WhatsNewBatch{}, false, fmt.Errorf("store: the what's-new entry %s is given twice", e.ID)
		}
		seen[e.ID] = true
		ids = append(ids, e.ID)
	}
	if len(ids) == 0 {
		return WhatsNewBatch{}, false, nil
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return WhatsNewBatch{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", whatsNewLock); err != nil {
		return WhatsNewBatch{}, false, err
	}
	told := map[string]bool{}
	rows, err := tx.Query(ctx, "SELECT id FROM whats_new_entries WHERE id = ANY($1)", ids)
	if err != nil {
		return WhatsNewBatch{}, false, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return WhatsNewBatch{}, false, err
		}
		told[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return WhatsNewBatch{}, false, err
	}
	b := WhatsNewBatch{Revision: revision}
	for _, e := range entries {
		if !told[e.ID] {
			b.Entries = append(b.Entries, e.ID)
			b.Lines = append(b.Lines, e.Line)
		}
	}
	if len(b.Entries) == 0 {
		return WhatsNewBatch{}, false, nil
	}
	var rev any
	if revision > 0 {
		rev = revision
	}
	if err := tx.QueryRow(ctx, `INSERT INTO whats_new_batches (entries, lines, revision, started_at)
		VALUES ($1, $2, $3, $4) RETURNING id, started_at`, b.Entries, b.Lines, rev, dbTime(now)).Scan(&b.ID, &b.StartedAt); err != nil {
		return WhatsNewBatch{}, false, mapErr(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO whats_new_entries (id, batch_id, told_at)
		SELECT unnest($1::text[]), $2, $3`, b.Entries, b.ID, dbTime(now)); err != nil {
		return WhatsNewBatch{}, false, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return WhatsNewBatch{}, false, err
	}
	return b, true, nil
}

func (p *Postgres) WhatsNewBatchesSince(ctx context.Context, since time.Time) ([]WhatsNewBatch, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, entries, lines, COALESCE(revision, 0), started_at
		FROM whats_new_batches WHERE started_at >= $1 ORDER BY started_at, id`, dbTime(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WhatsNewBatch{}
	for rows.Next() {
		var b WhatsNewBatch
		if err := rows.Scan(&b.ID, &b.Entries, &b.Lines, &b.Revision, &b.StartedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// validChannel says the channel is one the table takes.
func validChannel(c WhatsNewChannel) bool { return c == WhatsNewEmail || c == WhatsNewWhatsApp }

func (p *Postgres) WhatsNewCandidates(ctx context.Context, batchID int64, channel WhatsNewChannel, limit int) ([]WhatsNewRecipient, error) {
	if !validChannel(channel) {
		return nil, fmt.Errorf("store: %q is not a channel of what's new", channel)
	}
	if limit <= 0 {
		limit = 100
	}
	// An email goes to an account with an address; a WhatsApp message to one
	// with a number. Each only to an account made by the batch's start: news
	// is told to those who were here before it.
	join, cond := "LEFT JOIN", "u.email <> ''"
	if channel == WhatsNewWhatsApp {
		join, cond = "JOIN", "TRUE"
	}
	rows, err := p.pool.Query(ctx, `SELECT u.id::text, u.email, u.email_notices,
			COALESCE(w.phone, ''), COALESCE(w.opted_out, false), w.last_inbound_at
		FROM whats_new_batches b
		JOIN users u ON u.created_at <= b.started_at
		`+join+` whatsapp_numbers w ON w.user_id = u.id
		WHERE b.id = $1 AND `+cond+`
		  AND NOT EXISTS (SELECT 1 FROM whats_new_sends s
		                  WHERE s.batch_id = b.id AND s.user_id = u.id AND s.channel = $2)
		ORDER BY u.created_at, u.id LIMIT $3`, batchID, string(channel), limit)
	if err != nil {
		return nil, err
	}
	return scanRecipients(rows)
}

func scanRecipients(rows pgx.Rows) ([]WhatsNewRecipient, error) {
	defer rows.Close()
	out := []WhatsNewRecipient{}
	for rows.Next() {
		var r WhatsNewRecipient
		if err := rows.Scan(&r.UserID, &r.Email, &r.EmailNotices, &r.Phone, &r.OptedOut, &r.LastInboundAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *Postgres) KeepWhatsNew(ctx context.Context, batchID int64, userID string, channel WhatsNewChannel, state WhatsNewState, note string, now time.Time) (bool, error) {
	if !isID(userID) {
		return false, ErrNotFound
	}
	if !validChannel(channel) {
		return false, fmt.Errorf("store: %q is not a channel of what's new", channel)
	}
	attempts := 0
	switch state {
	case WhatsNewSending:
		attempts = 1
	case WhatsNewSkipped:
	default:
		return false, fmt.Errorf("store: a what's-new row is kept as sending or skipped, not %q", state)
	}
	tag, err := p.pool.Exec(ctx, `INSERT INTO whats_new_sends (batch_id, user_id, channel, state, attempts, note, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7) ON CONFLICT DO NOTHING`,
		batchID, userID, string(channel), string(state), attempts, cutRunes(note, 300), dbTime(now))
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() == 1, nil
}

func (p *Postgres) RetryWhatsNew(ctx context.Context, batchID int64, channel WhatsNewChannel, maxAttempts int, triedBy, now time.Time, limit int) ([]WhatsNewRecipient, error) {
	if !validChannel(channel) {
		return nil, fmt.Errorf("store: %q is not a channel of what's new", channel)
	}
	if limit <= 0 {
		return []WhatsNewRecipient{}, nil
	}
	rows, err := p.pool.Query(ctx, `WITH claimed AS (
			UPDATE whats_new_sends s SET state = 'sending', attempts = s.attempts + 1, updated_at = $5
			WHERE (s.batch_id, s.user_id, s.channel) IN (
				SELECT batch_id, user_id, channel FROM whats_new_sends
				WHERE batch_id = $1 AND channel = $2 AND state = 'failed' AND attempts < $3 AND updated_at <= $4
				ORDER BY updated_at, user_id LIMIT $6 FOR UPDATE SKIP LOCKED)
			RETURNING s.user_id, s.attempts)
		SELECT c.user_id::text, u.email, u.email_notices,
			COALESCE(w.phone, ''), COALESCE(w.opted_out, false), w.last_inbound_at, c.attempts
		FROM claimed c JOIN users u ON u.id = c.user_id
		LEFT JOIN whatsapp_numbers w ON w.user_id = c.user_id
		ORDER BY c.user_id`, batchID, string(channel), maxAttempts, dbTime(triedBy), dbTime(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WhatsNewRecipient{}
	for rows.Next() {
		var r WhatsNewRecipient
		if err := rows.Scan(&r.UserID, &r.Email, &r.EmailNotices, &r.Phone, &r.OptedOut, &r.LastInboundAt, &r.Attempts); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *Postgres) FinishWhatsNew(ctx context.Context, batchID int64, userID string, channel WhatsNewChannel, state WhatsNewState, note string, now time.Time) error {
	if !isID(userID) {
		return ErrNotFound
	}
	switch state {
	case WhatsNewSent, WhatsNewSkipped, WhatsNewFailed:
	default:
		return fmt.Errorf("store: a what's-new row ends sent, skipped or failed, not %q", state)
	}
	var sentAt any
	if state == WhatsNewSent {
		sentAt = dbTime(now)
	}
	tag, err := p.pool.Exec(ctx, `UPDATE whats_new_sends SET state = $4, note = $5, updated_at = $6, sent_at = $7
		WHERE batch_id = $1 AND user_id = $2 AND channel = $3 AND state = 'sending'`,
		batchID, userID, string(channel), string(state), cutRunes(note, 300), dbTime(now), sentAt)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: no what's-new row is being sent for the account", ErrNotFound)
	}
	return nil
}

func (p *Postgres) WhatsNewEmailsSince(ctx context.Context, since time.Time) (int, error) {
	var n int
	err := p.pool.QueryRow(ctx, `SELECT count(*) FROM whats_new_sends
		WHERE channel = 'email' AND state IN ('sending', 'sent') AND updated_at >= $1`, dbTime(since)).Scan(&n)
	return n, err
}

func (p *Postgres) WhatsNewTally(ctx context.Context, batchID int64) (map[WhatsNewChannel]map[WhatsNewState]int, error) {
	rows, err := p.pool.Query(ctx, `SELECT channel, state, count(*) FROM whats_new_sends
		WHERE batch_id = $1 GROUP BY channel, state`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[WhatsNewChannel]map[WhatsNewState]int{}
	for rows.Next() {
		var channel, state string
		var n int
		if err := rows.Scan(&channel, &state, &n); err != nil {
			return nil, err
		}
		c := WhatsNewChannel(channel)
		if out[c] == nil {
			out[c] = map[WhatsNewState]int{}
		}
		out[c][WhatsNewState(state)] = n
	}
	return out, rows.Err()
}
