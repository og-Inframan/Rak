package kit

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MemoryOTPStore is OTPStore in memory, for tests. Its zero value is ready.
type MemoryOTPStore struct {
	mu    sync.Mutex
	codes map[memoryOTPKey]*memoryOTP
}

type memoryOTPKey struct{ slug, phone string }

type memoryOTP struct {
	id       string
	hash     []byte
	expires  time.Time
	attempts int
}

var _ OTPStore = (*MemoryOTPStore)(nil)

func (m *MemoryOTPStore) Put(_ context.Context, code OTPCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.codes == nil {
		m.codes = map[memoryOTPKey]*memoryOTP{}
	}
	for k, c := range m.codes {
		if !code.Sent.Before(c.expires) {
			delete(m.codes, k)
		}
	}
	m.codes[memoryOTPKey{code.Slug, code.Phone}] = &memoryOTP{
		id: code.ID, hash: append([]byte(nil), code.Hash...), expires: code.Expires,
	}
	return nil
}

func (m *MemoryOTPStore) Try(_ context.Context, slug, phone string, hash []byte, now time.Time, maxTries int) (OTPTry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := memoryOTPKey{slug, phone}
	c, ok := m.codes[k]
	if !ok {
		return OTPTry{Expired: true}, nil
	}
	res, after := judgeTry(c.hash, c.expires, c.attempts, hash, now, maxTries)
	if after == dropCode {
		delete(m.codes, k)
	} else {
		c.attempts++
	}
	return res, nil
}

// Hash is what the store keeps of the app's phone's code, nil for none.
func (m *MemoryOTPStore) Hash(slug, phone string) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.codes[memoryOTPKey{slug, phone}]; ok {
		return append([]byte(nil), c.hash...)
	}
	return nil
}

// ID is the ID of the code the store keeps for the app's phone, "" for none.
func (m *MemoryOTPStore) ID(slug, phone string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.codes[memoryOTPKey{slug, phone}]; ok {
		return c.id
	}
	return ""
}

// NewPostgresOTPStore is OTPStore on Postgres: a row an app and phone in
// kit_otp_codes (migrations/0002_otp.sql).
func NewPostgresOTPStore(pool *pgxpool.Pool) OTPStore {
	return &postgresOTPStore{pool: pool}
}

type postgresOTPStore struct {
	pool *pgxpool.Pool
}

// Put keeps the code, and sweeps every other code that has stopped working
// (none is of use, and each phone's would only wait for its next send).
func (p *postgresOTPStore) Put(ctx context.Context, code OTPCode) error {
	_, err := p.pool.Exec(ctx, `
		WITH swept AS (
			DELETE FROM kit_otp_codes
			WHERE expires_at <= $5 AND NOT (app = $1 AND phone = $2)
		)
		INSERT INTO kit_otp_codes (app, phone, code_hash, expires_at, attempts, sent_at, id)
		VALUES ($1, $2, $3, $4, 0, $5, $6)
		ON CONFLICT (app, phone) DO UPDATE
		SET code_hash = EXCLUDED.code_hash, expires_at = EXCLUDED.expires_at,
		    attempts = 0, sent_at = EXCLUDED.sent_at, id = EXCLUDED.id`,
		code.Slug, code.Phone, code.Hash, code.Expires, code.Sent, nullUUID(code.ID))
	if err != nil {
		return fmt.Errorf("kit: a one-time code could not be kept: %w", err)
	}
	return nil
}

// nullUUID is an ID as its uuid column takes it: NULL for none.
func nullUUID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// Try holds the code's row while it judges the try, so two tries at once
// are counted one after the other.
func (p *postgresOTPStore) Try(ctx context.Context, slug, phone string, hash []byte, now time.Time, maxTries int) (OTPTry, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return OTPTry{}, fmt.Errorf("kit: a one-time code could not be checked: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var (
		stored   []byte
		expires  time.Time
		attempts int
	)
	err = tx.QueryRow(ctx, `
		SELECT code_hash, expires_at, attempts FROM kit_otp_codes
		WHERE app = $1 AND phone = $2 FOR UPDATE`, slug, phone).Scan(&stored, &expires, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return OTPTry{Expired: true}, nil
	}
	if err != nil {
		return OTPTry{}, fmt.Errorf("kit: a one-time code could not be read: %w", err)
	}
	res, after := judgeTry(stored, expires, attempts, hash, now, maxTries)
	if after == dropCode {
		_, err = tx.Exec(ctx, `DELETE FROM kit_otp_codes WHERE app = $1 AND phone = $2`, slug, phone)
	} else {
		_, err = tx.Exec(ctx, `UPDATE kit_otp_codes SET attempts = attempts + 1 WHERE app = $1 AND phone = $2`, slug, phone)
	}
	if err != nil {
		return OTPTry{}, fmt.Errorf("kit: a try at a one-time code could not be recorded: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return OTPTry{}, fmt.Errorf("kit: a try at a one-time code could not be recorded: %w", err)
	}
	return res, nil
}
