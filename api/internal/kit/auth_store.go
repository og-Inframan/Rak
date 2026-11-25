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

// AuthStore keeps a sign-in between its steps: the pending one (the app, its
// return_to, its state and its PKCE challenge, and the kit's own nonce and
// verifier with Google) by the hash of the kit's own state, and the one-time
// code the app exchanges for who signed in, by the code's hash. A take
// deletes what it reads, so each is used once; neither looks at the expiry,
// which the kit checks against its own clock.
type AuthStore interface {
	// SavePending keeps a sign-in sent to Google.
	SavePending(ctx context.Context, p PendingSignIn) error
	// TakePending is the pending sign-in of a state's hash, deleted:
	// ErrNotFound for none.
	TakePending(ctx context.Context, stateHash []byte) (PendingSignIn, error)
	// SaveCode keeps a one-time code.
	SaveCode(ctx context.Context, c SignInCode) error
	// TakeCode is the code of a hash, deleted: ErrNotFound for none.
	TakeCode(ctx context.Context, codeHash []byte) (SignInCode, error)
	// Sweep deletes the pending sign-ins and codes that expired before.
	Sweep(ctx context.Context, before time.Time) error
}

// PendingSignIn is a sign-in sent to Google and not back yet.
type PendingSignIn struct {
	StateHash     []byte
	Slug          string
	ReturnTo      string
	AppState      string
	CodeChallenge string
	Nonce         string
	Verifier      string
	ExpiresAt     time.Time
}

// SignInCode is the one-time code a sign-in hands the app: whose it is,
// the challenge its verifier must meet, and who signed in.
type SignInCode struct {
	CodeHash      []byte
	Slug          string
	CodeChallenge string
	Identity      Identity
	ExpiresAt     time.Time
}

// Identity is who signed in, as the exchange answers it.
type Identity struct {
	Provider      string `json:"provider"`
	Subject       string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	Picture       string `json:"picture"`
}

// MemoryAuthStore is an AuthStore in memory, for tests. Its zero value is
// ready.
type MemoryAuthStore struct {
	mu      sync.Mutex
	pending map[string]PendingSignIn
	codes   map[string]SignInCode
}

func (m *MemoryAuthStore) init() {
	if m.pending == nil {
		m.pending = map[string]PendingSignIn{}
		m.codes = map[string]SignInCode{}
	}
}

func (m *MemoryAuthStore) SavePending(_ context.Context, p PendingSignIn) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	if _, dup := m.pending[string(p.StateHash)]; dup {
		return errors.New("kit: a sign-in of that state is kept already")
	}
	p.StateHash = append([]byte(nil), p.StateHash...)
	m.pending[string(p.StateHash)] = p
	return nil
}

func (m *MemoryAuthStore) TakePending(_ context.Context, stateHash []byte) (PendingSignIn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	p, ok := m.pending[string(stateHash)]
	if !ok {
		return PendingSignIn{}, ErrNotFound
	}
	delete(m.pending, string(stateHash))
	return p, nil
}

func (m *MemoryAuthStore) SaveCode(_ context.Context, c SignInCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	if _, dup := m.codes[string(c.CodeHash)]; dup {
		return errors.New("kit: a code of that hash is kept already")
	}
	c.CodeHash = append([]byte(nil), c.CodeHash...)
	m.codes[string(c.CodeHash)] = c
	return nil
}

func (m *MemoryAuthStore) TakeCode(_ context.Context, codeHash []byte) (SignInCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	c, ok := m.codes[string(codeHash)]
	if !ok {
		return SignInCode{}, ErrNotFound
	}
	delete(m.codes, string(codeHash))
	return c, nil
}

func (m *MemoryAuthStore) Sweep(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	for k, p := range m.pending {
		if p.ExpiresAt.Before(before) {
			delete(m.pending, k)
		}
	}
	for k, c := range m.codes {
		if c.ExpiresAt.Before(before) {
			delete(m.codes, k)
		}
	}
	return nil
}

// Kept is how many pending sign-ins and codes the store holds.
func (m *MemoryAuthStore) Kept() (pending, codes int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pending), len(m.codes)
}

// PostgresAuthStore is the AuthStore in kit_signins and kit_signin_codes.
type PostgresAuthStore struct {
	pool *pgxpool.Pool
}

// NewPostgresAuthStore keeps sign-ins in the database pool is of (migrated:
// Migrate).
func NewPostgresAuthStore(pool *pgxpool.Pool) *PostgresAuthStore {
	return &PostgresAuthStore{pool: pool}
}

func (p *PostgresAuthStore) SavePending(ctx context.Context, s PendingSignIn) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO kit_signins
		(state_hash, slug, return_to, app_state, code_challenge, nonce, verifier, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		s.StateHash, s.Slug, s.ReturnTo, s.AppState, s.CodeChallenge, s.Nonce, s.Verifier, s.ExpiresAt)
	if err != nil {
		return fmt.Errorf("kit: a sign-in could not be kept: %w", err)
	}
	return nil
}

func (p *PostgresAuthStore) TakePending(ctx context.Context, stateHash []byte) (PendingSignIn, error) {
	s := PendingSignIn{StateHash: stateHash}
	err := p.pool.QueryRow(ctx, `DELETE FROM kit_signins WHERE state_hash = $1
		RETURNING slug, return_to, app_state, code_challenge, nonce, verifier, expires_at`, stateHash).
		Scan(&s.Slug, &s.ReturnTo, &s.AppState, &s.CodeChallenge, &s.Nonce, &s.Verifier, &s.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PendingSignIn{}, ErrNotFound
	}
	if err != nil {
		return PendingSignIn{}, fmt.Errorf("kit: a sign-in could not be read: %w", err)
	}
	return s, nil
}

func (p *PostgresAuthStore) SaveCode(ctx context.Context, c SignInCode) error {
	id := c.Identity
	_, err := p.pool.Exec(ctx, `INSERT INTO kit_signin_codes
		(code_hash, slug, code_challenge, provider, sub, email, email_verified, name, picture, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		c.CodeHash, c.Slug, c.CodeChallenge, id.Provider, id.Subject, id.Email, id.EmailVerified, id.Name, id.Picture, c.ExpiresAt)
	if err != nil {
		return fmt.Errorf("kit: a sign-in's code could not be kept: %w", err)
	}
	return nil
}

func (p *PostgresAuthStore) TakeCode(ctx context.Context, codeHash []byte) (SignInCode, error) {
	c := SignInCode{CodeHash: codeHash}
	id := &c.Identity
	err := p.pool.QueryRow(ctx, `DELETE FROM kit_signin_codes WHERE code_hash = $1
		RETURNING slug, code_challenge, provider, sub, email, email_verified, name, picture, expires_at`, codeHash).
		Scan(&c.Slug, &c.CodeChallenge, &id.Provider, &id.Subject, &id.Email, &id.EmailVerified, &id.Name, &id.Picture, &c.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SignInCode{}, ErrNotFound
	}
	if err != nil {
		return SignInCode{}, fmt.Errorf("kit: a sign-in's code could not be read: %w", err)
	}
	return c, nil
}

func (p *PostgresAuthStore) Sweep(ctx context.Context, before time.Time) error {
	if _, err := p.pool.Exec(ctx, "DELETE FROM kit_signins WHERE expires_at < $1", before); err != nil {
		return fmt.Errorf("kit: expired sign-ins could not be deleted: %w", err)
	}
	if _, err := p.pool.Exec(ctx, "DELETE FROM kit_signin_codes WHERE expires_at < $1", before); err != nil {
		return fmt.Errorf("kit: expired sign-in codes could not be deleted: %w", err)
	}
	return nil
}
