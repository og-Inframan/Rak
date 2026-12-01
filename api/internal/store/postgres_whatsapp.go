package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var _ WhatsApp = (*Postgres)(nil)

// whatsappLock is the advisory lock a claim of a WhatsApp message takes, so
// two replicas never take two messages of one number at once.
const whatsappLock int64 = 0x72616b5f77615f71 // "rak_wa_q"

// whatsappPhoneLock, with a number's hash, is the lock a message of that
// number is counted under as it is received.
const whatsappPhoneLock int32 = 0x77615f6e // "wa_n"

// validPhone is a WhatsApp number as WhatsApp writes it: digits alone, its
// country's code first, 8 to 15 of them.
var validPhone = regexp.MustCompile(`^[1-9][0-9]{7,14}$`)

// ValidWhatsAppPhone says phone is a number as WhatsApp gives one.
func ValidWhatsAppPhone(phone string) bool { return validPhone.MatchString(phone) }

const waNumberCols = `phone, user_id::text, COALESCE(project_id::text, ''), opted_out, last_inbound_at,
	credits_warned_at, linked_at`

func scanWhatsAppNumber(row pgx.Row) (WhatsAppNumber, error) {
	var n WhatsAppNumber
	err := row.Scan(&n.Phone, &n.UserID, &n.ProjectID, &n.OptedOut, &n.LastInboundAt, &n.CreditsWarnedAt, &n.LinkedAt)
	return n, mapErr(err)
}

func (p *Postgres) WhatsAppPerson(ctx context.Context, phone, name string) (WhatsAppNumber, User, bool, error) {
	if !validPhone.MatchString(phone) {
		return WhatsAppNumber{}, User{}, false, errors.New("store: a WhatsApp number is 8 to 15 digits, its country's code first")
	}
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	// Two messages of a new number at once make one account: the second
	// waits for the first's transaction and finds its link.
	for attempt := 0; attempt < 3; attempt++ {
		n, err := scanWhatsAppNumber(p.pool.QueryRow(ctx, "SELECT "+waNumberCols+" FROM whatsapp_numbers WHERE phone = $1", phone))
		if err == nil {
			u, err := p.User(ctx, n.UserID)
			return n, u, false, err
		}
		if !errors.Is(err, ErrNotFound) {
			return WhatsAppNumber{}, User{}, false, err
		}
		n, u, err := p.makeWhatsAppPerson(ctx, phone, name)
		if errors.Is(err, ErrConflict) {
			continue
		}
		return n, u, err == nil, err
	}
	return WhatsAppNumber{}, User{}, false, fmt.Errorf("%w: the number's account could not be made", ErrConflict)
}

func (p *Postgres) makeWhatsAppPerson(ctx context.Context, phone, name string) (WhatsAppNumber, User, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return WhatsAppNumber{}, User{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// An account a number made before, whose link was taken away (unlinked
	// from the web), is that number's again.
	u, err := scanUser(tx.QueryRow(ctx, `
		INSERT INTO users (id, email, name, google_sub) VALUES ($1, '', $2, $3)
		ON CONFLICT (google_sub) DO UPDATE SET name = CASE WHEN users.name = '' THEN EXCLUDED.name ELSE users.name END
		RETURNING `+userCols, newID(), name, WhatsAppOnlySub+phone))
	if err != nil {
		return WhatsAppNumber{}, User{}, err
	}
	// Its window opened with the message that made it, received before.
	n, err := scanWhatsAppNumber(tx.QueryRow(ctx, `INSERT INTO whatsapp_numbers (phone, user_id, last_inbound_at)
		VALUES ($1, $2, (SELECT max(received_at) FROM whatsapp_inbox WHERE phone = $1))
		RETURNING `+waNumberCols, phone, u.ID))
	if err != nil {
		return WhatsAppNumber{}, User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return WhatsAppNumber{}, User{}, mapErr(err)
	}
	return n, u, nil
}

func (p *Postgres) WhatsAppOf(ctx context.Context, userID string) (WhatsAppNumber, error) {
	if !isID(userID) {
		return WhatsAppNumber{}, ErrNotFound
	}
	return scanWhatsAppNumber(p.pool.QueryRow(ctx, "SELECT "+waNumberCols+" FROM whatsapp_numbers WHERE user_id = $1", userID))
}

func (p *Postgres) SetWhatsAppProject(ctx context.Context, phone, projectID string) error {
	if projectID != "" && !isID(projectID) {
		return ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, `UPDATE whatsapp_numbers SET project_id = $2 WHERE phone = $1`, phone, nullID(projectID))
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) SetWhatsAppOptOut(ctx context.Context, phone string, out bool) error {
	tag, err := p.pool.Exec(ctx, `UPDATE whatsapp_numbers SET opted_out = $2 WHERE phone = $1`, phone, out)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) HoldWhatsAppText(ctx context.Context, phone, text string, now time.Time) error {
	tag, err := p.pool.Exec(ctx, `UPDATE whatsapp_numbers SET held_text = $2, held_at = $3 WHERE phone = $1`,
		phone, cutRunes(text, MaxWhatsAppText), dbTime(now))
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) TakeWhatsAppHeld(ctx context.Context, phone string, since time.Time) (string, error) {
	var (
		text string
		at   *time.Time
	)
	err := p.pool.QueryRow(ctx, `WITH old AS (
			SELECT phone, held_text, held_at FROM whatsapp_numbers WHERE phone = $1 FOR UPDATE)
		UPDATE whatsapp_numbers w SET held_text = '', held_at = NULL FROM old WHERE w.phone = old.phone
		RETURNING old.held_text, old.held_at`, phone).Scan(&text, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", mapErr(err)
	}
	if at == nil || at.Before(dbTime(since)) {
		return "", nil
	}
	return text, nil
}

func (p *Postgres) WarnWhatsAppCredits(ctx context.Context, phone string, now time.Time) (bool, error) {
	now = dbTime(now)
	tag, err := p.pool.Exec(ctx, `UPDATE whatsapp_numbers SET credits_warned_at = $2
		WHERE phone = $1 AND (credits_warned_at IS NULL OR credits_warned_at <= $2::timestamptz - interval '1 day')`, phone, now)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ---- Link codes ----

// linkAlphabet is what a link code is written in: no 0, O, 1 or I, which
// read alike on a phone.
const linkAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

// LinkCodeLen is how many letters a link code has after "RAK-": 50 bits.
const LinkCodeLen = 10

// linkCodePattern finds a link code in a message.
var linkCodePattern = regexp.MustCompile(`(?i)\bRAK[-\s]?([` + linkAlphabet + strings.ToLower(linkAlphabet) + `]{` + fmt.Sprint(LinkCodeLen) + `})\b`)

// FindLinkCode is the link code in a message's text, written as RAK writes
// one (RAK-XXXXXXXXXX); "" where there is none.
func FindLinkCode(text string) string {
	m := linkCodePattern.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	return "RAK-" + strings.ToUpper(m[1])
}

func linkCodeHash(code string) []byte {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.TrimPrefix(strings.TrimPrefix(code, "RAK-"), "RAK")
	return hashSecret("whatsapp-link:" + code)
}

func (p *Postgres) NewWhatsAppLinkCode(ctx context.Context, userID string, ttl time.Duration, now time.Time) (string, time.Time, error) {
	if !isID(userID) {
		return "", time.Time{}, ErrNotFound
	}
	if ttl <= 0 {
		return "", time.Time{}, errors.New("store: a link code needs a lifetime")
	}
	var raw [LinkCodeLen]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	letters := make([]byte, LinkCodeLen)
	for i, b := range raw {
		letters[i] = linkAlphabet[int(b)%len(linkAlphabet)] // 256 is a multiple of 32: no bias
	}
	code := "RAK-" + string(letters)
	expires := dbTime(now.Add(ttl))
	_, err := p.pool.Exec(ctx, `INSERT INTO whatsapp_link_codes (code_hash, user_id, expires_at) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET code_hash = EXCLUDED.code_hash, expires_at = EXCLUDED.expires_at,
			created_at = clock_timestamp()`, linkCodeHash(code), userID, expires)
	if err != nil {
		return "", time.Time{}, mapErr(err)
	}
	return code, expires, nil
}

func (p *Postgres) LinkWhatsApp(ctx context.Context, code, phone string, now time.Time) (LinkOutcome, User, error) {
	if !validPhone.MatchString(phone) {
		return LinkBadCode, User{}, nil
	}
	now = dbTime(now)
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return "", User{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// The code is spent as it is read, whatever comes of it.
	var userID string
	var good bool
	err = tx.QueryRow(ctx, `DELETE FROM whatsapp_link_codes WHERE code_hash = $1 RETURNING user_id::text, expires_at > $2`,
		linkCodeHash(code), now).Scan(&userID, &good)
	if errors.Is(err, pgx.ErrNoRows) {
		return LinkBadCode, User{}, nil
	}
	if err != nil {
		return "", User{}, err
	}
	if !good {
		return LinkBadCode, User{}, tx.Commit(ctx)
	}
	u, err := scanUser(tx.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id = $1 FOR UPDATE", userID))
	if err != nil {
		return "", User{}, err
	}
	cur, err := scanWhatsAppNumber(tx.QueryRow(ctx, "SELECT "+waNumberCols+" FROM whatsapp_numbers WHERE phone = $1 FOR UPDATE", phone))
	switch {
	case err == nil && cur.UserID == userID:
		return LinkAlready, u, tx.Commit(ctx)
	case err == nil:
		// The number is another account's. One the number itself made, with
		// no app and nothing paid, is let go of for this one; any other keeps
		// it.
		var free bool
		if err := tx.QueryRow(ctx, `SELECT u.google_sub LIKE $2 || '%'
				AND NOT EXISTS (SELECT 1 FROM projects WHERE user_id = u.id)
				AND NOT EXISTS (SELECT 1 FROM payments WHERE user_id = u.id)
			FROM users u WHERE u.id = $1 FOR UPDATE`, cur.UserID, WhatsAppOnlySub).Scan(&free); err != nil {
			return "", User{}, mapErr(err)
		}
		if !free {
			return LinkTaken, u, tx.Commit(ctx)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM users WHERE id = $1", cur.UserID); err != nil {
			return "", User{}, err
		}
	case !errors.Is(err, ErrNotFound):
		return "", User{}, err
	}
	// The account's number before, if any, is replaced; the code came from
	// this one just now, so its window is open.
	if _, err := tx.Exec(ctx, "DELETE FROM whatsapp_numbers WHERE user_id = $1", userID); err != nil {
		return "", User{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO whatsapp_numbers (phone, user_id, last_inbound_at) VALUES ($1, $2, $3)`,
		phone, userID, now); err != nil {
		return "", User{}, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", User{}, mapErr(err)
	}
	return LinkDone, u, nil
}

func (p *Postgres) UnlinkWhatsApp(ctx context.Context, userID string) (bool, error) {
	if !isID(userID) {
		return false, nil
	}
	tag, err := p.pool.Exec(ctx, "DELETE FROM whatsapp_numbers WHERE user_id = $1", userID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ---- Sign-in links ----

func signInHash(token string) []byte { return hashSecret("whatsapp-signin:" + token) }

// safeSignInNext is where a sign-in link may open: a path of RAK's own site.
func safeSignInNext(next string) string {
	if len(next) < 2 || len(next) > 300 || next[0] != '/' || next[1] == '/' || next[1] == '\\' || strings.ContainsAny(next, "\r\n") {
		return "/projects"
	}
	return next
}

func (p *Postgres) NewWhatsAppSignIn(ctx context.Context, userID, next string, ttl time.Duration, now time.Time) (string, error) {
	if !isID(userID) {
		return "", ErrNotFound
	}
	if ttl <= 0 {
		return "", errors.New("store: a sign-in link needs a lifetime")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	_, err := p.pool.Exec(ctx, `INSERT INTO whatsapp_signins (token_hash, user_id, next, expires_at) VALUES ($1, $2, $3, $4)`,
		signInHash(token), userID, safeSignInNext(next), dbTime(now.Add(ttl)))
	if err != nil {
		return "", mapErr(err)
	}
	return token, nil
}

func (p *Postgres) UseWhatsAppSignIn(ctx context.Context, token string, now time.Time) (string, string, error) {
	if token == "" || len(token) > 100 {
		return "", "", ErrNotFound
	}
	var userID, next string
	err := p.pool.QueryRow(ctx, `UPDATE whatsapp_signins SET used_at = $2
		WHERE token_hash = $1 AND used_at IS NULL AND expires_at > $2
		RETURNING user_id::text, next`, signInHash(token), dbTime(now)).Scan(&userID, &next)
	if err != nil {
		return "", "", mapErr(err)
	}
	return userID, next, nil
}

// ---- The inbox ----

func (p *Postgres) EnqueueWhatsApp(ctx context.Context, m WhatsAppInbound, limits WhatsAppLimits) (EnqueueOutcome, error) {
	if m.ID == "" || len(m.ID) > 300 {
		return "", errors.New("store: a WhatsApp message needs its ID")
	}
	if !validPhone.MatchString(m.Phone) {
		return "", errors.New("store: a WhatsApp number is 8 to 15 digits, its country's code first")
	}
	switch m.Kind {
	case InboundText, InboundReply, InboundOther:
	default:
		return "", fmt.Errorf("store: a WhatsApp message's kind is text, reply or other, not %q", m.Kind)
	}
	at := dbTime(m.ReceivedAt)
	if m.ReceivedAt.IsZero() {
		at = dbTime(time.Now())
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// One number's messages are counted one at a time.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2))", whatsappPhoneLock, m.Phone); err != nil {
		return "", err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO whatsapp_inbox (id, phone, name, kind, text, reply_id, sent_at, received_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (id) DO NOTHING`,
		m.ID, m.Phone, cutRunes(strings.TrimSpace(m.Name), 200), string(m.Kind), cutRunes(m.Text, MaxWhatsAppText),
		cutRunes(m.ReplyID, 300), m.SentAt, at)
	if err != nil {
		return "", mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return Duplicate, nil
	}
	// The window opens with any message, the dropped among them.
	if _, err := tx.Exec(ctx, `UPDATE whatsapp_numbers SET last_inbound_at = GREATEST(COALESCE(last_inbound_at, $2), $2)
		WHERE phone = $1`, m.Phone, at); err != nil {
		return "", err
	}
	out := Enqueued
	var minute, hour, droppedMinute int
	if err := tx.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE received_at > $2::timestamptz - interval '1 minute'),
			count(*),
			count(*) FILTER (WHERE received_at > $2::timestamptz - interval '1 minute' AND state = 'dropped' AND note = 'over the limits')
		FROM whatsapp_inbox WHERE phone = $1 AND received_at > $2::timestamptz - interval '1 hour' AND id <> $3`,
		m.Phone, at, m.ID).Scan(&minute, &hour, &droppedMinute); err != nil {
		return "", err
	}
	if (limits.PerMinute > 0 && minute >= limits.PerMinute) || (limits.PerHour > 0 && hour >= limits.PerHour) {
		out = Limited
		if droppedMinute == 0 {
			out = FirstLimited
		}
		if _, err := tx.Exec(ctx, `UPDATE whatsapp_inbox SET state = 'dropped', text = '', note = 'over the limits', done_at = $2
			WHERE id = $1`, m.ID, at); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", mapErr(err)
	}
	return out, nil
}

const waInboxCols = `id, phone, name, kind, text, reply_id, sent_at, received_at, state, attempts`

func scanWhatsAppInbound(row pgx.Row) (WhatsAppInbound, error) {
	var m WhatsAppInbound
	var kind, state string
	err := row.Scan(&m.ID, &m.Phone, &m.Name, &kind, &m.Text, &m.ReplyID, &m.SentAt, &m.ReceivedAt, &state, &m.Attempts)
	m.Kind, m.State = InboundKind(kind), InboxState(state)
	return m, mapErr(err)
}

// maxWhatsAppAttempts is how many times a message is handled before it is
// given up: a handler that died with it leaves it to one more.
const maxWhatsAppAttempts = 2

func (p *Postgres) ClaimWhatsApp(ctx context.Context, lease, stale time.Duration, now time.Time) (WhatsAppInbound, bool, error) {
	if lease <= 0 {
		return WhatsAppInbound{}, false, errors.New("store: a claim needs a lease")
	}
	now = dbTime(now)
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return WhatsAppInbound{}, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", whatsappLock); err != nil {
		return WhatsAppInbound{}, false, err
	}
	// A handler that let its lease run out died with its message: it is
	// handled again, once.
	if _, err := tx.Exec(ctx, `UPDATE whatsapp_inbox SET
			state = CASE WHEN attempts >= $2 THEN 'failed' ELSE 'pending' END,
			note = CASE WHEN attempts >= $2 THEN 'its handler stopped' ELSE note END,
			text = CASE WHEN attempts >= $2 THEN '' ELSE text END,
			done_at = CASE WHEN attempts >= $2 THEN $1 ELSE done_at END,
			lease_until = NULL
		WHERE state = 'working' AND lease_until <= $1`, now, maxWhatsAppAttempts); err != nil {
		return WhatsAppInbound{}, false, err
	}
	if stale > 0 {
		if _, err := tx.Exec(ctx, `UPDATE whatsapp_inbox SET state = 'dropped', note = 'queued too long', text = '', done_at = $1
			WHERE state = 'pending' AND received_at <= $2`, now, now.Add(-stale)); err != nil {
			return WhatsAppInbound{}, false, err
		}
	}
	m, err := scanWhatsAppInbound(tx.QueryRow(ctx, `UPDATE whatsapp_inbox SET state = 'working', attempts = attempts + 1,
			lease_until = $1::timestamptz + $2::bigint * interval '1 microsecond'
		WHERE id = (
			SELECT i.id FROM whatsapp_inbox i
			WHERE i.state = 'pending' AND NOT EXISTS (
				SELECT 1 FROM whatsapp_inbox w WHERE w.phone = i.phone AND w.state = 'working')
			ORDER BY i.received_at, i.id LIMIT 1)
		RETURNING `+waInboxCols, now, lease.Microseconds()))
	if errors.Is(err, ErrNotFound) {
		return WhatsAppInbound{}, false, tx.Commit(ctx)
	}
	if err != nil {
		return WhatsAppInbound{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return WhatsAppInbound{}, false, mapErr(err)
	}
	return m, true, nil
}

func (p *Postgres) FinishWhatsApp(ctx context.Context, id string, state InboxState, note string, now time.Time) error {
	if state != InboxDone && state != InboxFailed {
		return fmt.Errorf("store: a message is finished done or failed, not %q", state)
	}
	tag, err := p.pool.Exec(ctx, `UPDATE whatsapp_inbox SET state = $2, note = $3, text = '', lease_until = NULL, done_at = $4
		WHERE id = $1`, id, string(state), cutRunes(note, 300), dbTime(now))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- What was sent ----

func (p *Postgres) KeepWhatsAppSent(ctx context.Context, s WhatsAppSent) error {
	if s.ID == "" {
		return errors.New("store: a message sent needs its ID")
	}
	status := s.Status
	if status == "" {
		status = "accepted"
	}
	var at *time.Time
	if !s.At.IsZero() {
		t := dbTime(s.At)
		at = &t
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO whatsapp_sent (id, phone, kind, ref, status, created_at)
		VALUES ($1, $2, $3, $4, $5, COALESCE($6, clock_timestamp())) ON CONFLICT (id) DO NOTHING`,
		cutRunes(s.ID, 300), s.Phone, cutRunes(s.Kind, 40), cutRunes(s.Ref, 100), cutRunes(status, 40), at)
	return mapErr(err)
}

func (p *Postgres) SetWhatsAppStatus(ctx context.Context, id, status, errText string) (bool, error) {
	tag, err := p.pool.Exec(ctx, `UPDATE whatsapp_sent SET status = $2, error = $3, updated_at = clock_timestamp()
		WHERE id = $1`, id, cutRunes(status, 40), cutRunes(errText, 300))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (p *Postgres) WhatsAppSentSince(ctx context.Context, phone, refPrefix string, since time.Time) (int, error) {
	var n int
	err := p.pool.QueryRow(ctx, `SELECT count(*) FROM whatsapp_sent WHERE phone = $1 AND created_at > $2
		AND left(ref, length($3)) = $3`, phone, dbTime(since), refPrefix).Scan(&n)
	return n, err
}

func (p *Postgres) SetMomentWhatsApp(ctx context.Context, messageID int64, sent bool, note string) error {
	_, err := p.pool.Exec(ctx, `UPDATE notify_moments SET whatsapp_sent = $2, whatsapp_note = $3 WHERE message_id = $1`,
		messageID, sent, cutRunes(note, 200))
	return err
}

func (p *Postgres) PruneWhatsApp(ctx context.Context, before time.Time) error {
	before = dbTime(before)
	for _, q := range []string{
		`DELETE FROM whatsapp_inbox WHERE state IN ('done', 'dropped', 'failed') AND received_at < $1`,
		`DELETE FROM whatsapp_sent WHERE created_at < $1`,
		`DELETE FROM whatsapp_link_codes WHERE expires_at < $1`,
		`DELETE FROM whatsapp_signins WHERE expires_at < $1`,
		`UPDATE whatsapp_numbers SET held_text = '', held_at = NULL WHERE held_at < $1`,
	} {
		if _, err := p.pool.Exec(ctx, q, before); err != nil {
			return err
		}
	}
	return nil
}

// cutRunes is s at most max runes long.
func cutRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}
