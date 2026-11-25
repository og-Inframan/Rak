package kit

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Limits keeps the tries the kit's rate limits count. AllowAll records a try
// against every rule's key only if each is within its max a window, so a try
// one limit refuses counts against none: wait is the longest a refusing rule
// asks for, refusing that rule's index (-1 when allowed). undo takes the
// recorded tries back, for a try refused after the limits (the quota).
//
// The kit runs more than one replica, so cmd/kit gives it the Postgres one,
// which every replica counts in together; the memory one is for tests.
type Limits interface {
	AllowAll(ctx context.Context, rules []limitRule, now time.Time) (ok bool, wait time.Duration, refusing int, undo func(), err error)
	// Tries is how many tries of key the window before now holds: what a
	// limit that allowed a try has left to give.
	Tries(ctx context.Context, key string, window time.Duration, now time.Time) (int, error)
}

// memoryLimits is Limits in this process alone.
type memoryLimits struct{ l *limiter }

// NewMemoryLimits is Limits in memory, its clock now.
func NewMemoryLimits(now func() time.Time) Limits { return memoryLimits{newLimiter(now)} }

func (m memoryLimits) AllowAll(_ context.Context, rules []limitRule, _ time.Time) (bool, time.Duration, int, func(), error) {
	ok, wait, refusing, undo := m.l.allowAll(rules)
	return ok, wait, refusing, undo, nil
}

func (m memoryLimits) Tries(_ context.Context, key string, window time.Duration, _ time.Time) (int, error) {
	return m.l.tries(key, window), nil
}

// PostgresLimits is Limits in kit_rate_hits (migration 0004).
type PostgresLimits struct{ pool *pgxpool.Pool }

// NewPostgresLimits is Limits every replica of the kit counts in together.
func NewPostgresLimits(pool *pgxpool.Pool) *PostgresLimits { return &PostgresLimits{pool: pool} }

// AllowAll reads and records the tries in one transaction, holding each
// key's advisory lock (taken in the keys' order, so two tries never wait on
// each other's), so two replicas asked at once count as one count.
func (p *PostgresLimits) AllowAll(ctx context.Context, rules []limitRule, now time.Time) (ok bool, wait time.Duration, refusing int, undo func(), err error) {
	refusing = -1
	none := func() {}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, 0, -1, none, fmt.Errorf("kit: the rate limits could not be read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	keys := make([]string, 0, len(rules))
	for _, rule := range rules {
		keys = append(keys, rule.key)
	}
	sort.Strings(keys)
	for i, key := range keys {
		if i > 0 && keys[i-1] == key {
			continue
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "kit-rate:"+key); err != nil {
			return false, 0, -1, none, fmt.Errorf("kit: the rate limits could not be read: %w", err)
		}
	}
	for i, rule := range rules {
		var n int
		var oldest *time.Time
		if err := tx.QueryRow(ctx,
			`SELECT count(*), min(at) FROM kit_rate_hits WHERE key = $1 AND at > $2`,
			rule.key, now.Add(-rule.window)).Scan(&n, &oldest); err != nil {
			return false, 0, -1, none, fmt.Errorf("kit: the rate limits could not be read: %w", err)
		}
		if n >= rule.max && oldest != nil {
			if w := rule.window - now.Sub(*oldest); refusing < 0 || w > wait {
				wait, refusing = w, i
			}
		}
	}
	if refusing >= 0 {
		return false, wait, refusing, none, nil
	}
	ids := make([]int64, 0, len(rules))
	for _, rule := range rules {
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO kit_rate_hits (key, at) VALUES ($1, $2) RETURNING id`, rule.key, now).Scan(&id); err != nil {
			return false, 0, -1, none, fmt.Errorf("kit: a try could not be counted: %w", err)
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, 0, -1, none, fmt.Errorf("kit: a try could not be counted: %w", err)
	}
	return true, 0, -1, func() {
		// Taken back even when the request that asked is gone: a try that
		// sent nothing counts against no limit.
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = p.pool.Exec(uctx, `DELETE FROM kit_rate_hits WHERE id = ANY($1)`, ids)
	}, nil
}

// Tries counts the key's tries in the window.
func (p *PostgresLimits) Tries(ctx context.Context, key string, window time.Duration, now time.Time) (int, error) {
	var n int
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM kit_rate_hits WHERE key = $1 AND at > $2`,
		key, now.Add(-window)).Scan(&n); err != nil {
		return 0, fmt.Errorf("kit: the rate limits could not be read: %w", err)
	}
	return n, nil
}

// Sweep deletes the tries older than before: no window is longer than an
// hour, and the sweep is given an hour ago.
func (p *PostgresLimits) Sweep(ctx context.Context, before time.Time) error {
	if _, err := p.pool.Exec(ctx, `DELETE FROM kit_rate_hits WHERE at < $1`, before); err != nil {
		return fmt.Errorf("kit: old rate-limit tries could not be deleted: %w", err)
	}
	return nil
}
