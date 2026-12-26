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

// MemoryMediaStore is MediaStore in memory, for tests and local runs. Its
// zero value is ready.
type MemoryMediaStore struct {
	mu      sync.Mutex
	tickets map[string]time.Time // nonce → expiry
	media   map[string]Media     // object → upload
}

// NewMemoryMediaStore is an empty MemoryMediaStore.
func NewMemoryMediaStore() *MemoryMediaStore { return &MemoryMediaStore{} }

func (m *MemoryMediaStore) UseTicket(_ context.Context, t MediaTicket, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tickets == nil {
		m.tickets = map[string]time.Time{}
	}
	if _, used := m.tickets[t.Nonce]; used {
		return false, nil
	}
	m.tickets[t.Nonce] = t.Expires
	return true, nil
}

// Sweep forgets the nonces of used tickets that expired before before.
func (m *MemoryMediaStore) Sweep(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for nonce, exp := range m.tickets {
		if exp.Before(before) {
			delete(m.tickets, nonce)
		}
	}
	return nil
}

func (m *MemoryMediaStore) AddMedia(_ context.Context, md Media) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.media == nil {
		m.media = map[string]Media{}
	}
	if _, ok := m.media[md.Object]; ok {
		return fmt.Errorf("kit: the upload %s is recorded already", md.Object)
	}
	m.media[md.Object] = md
	return nil
}

func (m *MemoryMediaStore) Media(_ context.Context, object string) (Media, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	md, ok := m.media[object]
	if !ok {
		return Media{}, ErrNoMedia
	}
	return md, nil
}

func (m *MemoryMediaStore) RemoveMedia(_ context.Context, object string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.media, object)
	return nil
}

// All is every upload recorded, for tests.
func (m *MemoryMediaStore) All() []Media {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Media, 0, len(m.media))
	for _, md := range m.media {
		out = append(out, md)
	}
	return out
}

// PostgresMediaStore is MediaStore in RAK's database: kit_media and
// kit_media_tickets (migrations/0003_media.sql).
type PostgresMediaStore struct {
	pool *pgxpool.Pool
}

// NewPostgresMediaStore is the media store over pool, whose database the
// kit's migrations have been applied to.
func NewPostgresMediaStore(pool *pgxpool.Pool) *PostgresMediaStore {
	return &PostgresMediaStore{pool: pool}
}

func (p *PostgresMediaStore) UseTicket(ctx context.Context, t MediaTicket, now time.Time) (bool, error) {
	tag, err := p.pool.Exec(ctx, `
		INSERT INTO kit_media_tickets (nonce, app_slug, expires_at, used_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (nonce) DO NOTHING`,
		t.Nonce, t.Slug, t.Expires.UTC(), now.UTC())
	if err != nil {
		return false, fmt.Errorf("kit: the ticket could not be recorded: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Sweep forgets the nonces of used tickets that expired before before.
func (p *PostgresMediaStore) Sweep(ctx context.Context, before time.Time) error {
	if _, err := p.pool.Exec(ctx, `DELETE FROM kit_media_tickets WHERE expires_at < $1`, before.UTC()); err != nil {
		return fmt.Errorf("kit: used tickets could not be swept: %w", err)
	}
	return nil
}

func (p *PostgresMediaStore) AddMedia(ctx context.Context, m Media) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO kit_media (object, app_slug, content_type, width, height, bytes, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		m.Object, m.Slug, m.ContentType, m.Width, m.Height, m.Bytes, m.CreatedAt.UTC())
	if err != nil {
		return fmt.Errorf("kit: the upload could not be recorded: %w", err)
	}
	return nil
}

func (p *PostgresMediaStore) Media(ctx context.Context, object string) (Media, error) {
	var m Media
	err := p.pool.QueryRow(ctx, `
		SELECT object, app_slug, content_type, width, height, bytes, created_at
		FROM kit_media WHERE object = $1`, object).
		Scan(&m.Object, &m.Slug, &m.ContentType, &m.Width, &m.Height, &m.Bytes, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Media{}, ErrNoMedia
	}
	if err != nil {
		return Media{}, fmt.Errorf("kit: the upload could not be read: %w", err)
	}
	return m, nil
}

func (p *PostgresMediaStore) RemoveMedia(ctx context.Context, object string) error {
	if _, err := p.pool.Exec(ctx, `DELETE FROM kit_media WHERE object = $1`, object); err != nil {
		return fmt.Errorf("kit: the upload could not be forgotten: %w", err)
	}
	return nil
}
