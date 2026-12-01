// Package pg is the Postgres store: what an app runs on. It behaves as
// store/mem does for everything the engine asks (store.go says how), and
// the suite in store/storetest holds both to it.
//
// A collection is a table of its name in the schema "app"; the engine's own
// tables (sequences, the record of what Migrate applied) are in "engine".
// "public" is RAK Kit's, and nothing here touches it. A transaction is
// SERIALIZABLE, and is run again when Postgres cannot serialize it.
package pg

import (
	"context"
	crand "crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/engine/store"
)

// DefaultMaxConns is the pool's size when Open is given none: RAK's Free
// apps share small databases.
const DefaultMaxConns = 4

// Attempts is how many times Tx runs a transaction Postgres could not
// serialize before it gives up.
const Attempts = 6

// DB is a Postgres store.DB.
type DB struct {
	pool *pgxpool.Pool

	mu     sync.RWMutex
	tables map[string]*table     // as Migrate made them
	names  map[string]constraint // a unique index's or a foreign key's name -> what it is
}

// constraint is what a constraint's name says, for the error it raises.
type constraint struct{ coll, field string }

// table is a migrated collection.
type table struct {
	*store.Table
	q   string // "app"."orders"
	sel string // its columns, for a select list
}

// Open connects to url (DATABASE_URL) with a pool of at most maxConns
// (DefaultMaxConns for 0). It waits for the database, trying again (from
// a quarter second up to every five) until it answers or ctx is done; a URL
// that cannot be read is an error at once.
func Open(ctx context.Context, url string, maxConns int) (store.DB, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("pg: the database URL cannot be read: %w", err)
	}
	if maxConns <= 0 {
		maxConns = DefaultMaxConns
	}
	cfg.MaxConns = int32(maxConns)
	cfg.MinConns = 0
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.MaxConnLifetime = time.Hour
	if cfg.ConnConfig.ConnectTimeout == 0 {
		cfg.ConnConfig.ConnectTimeout = 10 * time.Second
	}
	if _, ok := cfg.ConnConfig.RuntimeParams["application_name"]; !ok {
		cfg.ConnConfig.RuntimeParams["application_name"] = "rak-engine"
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pg: %w", err)
	}
	wait := 250 * time.Millisecond
	for {
		err := pool.Ping(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			pool.Close()
			return nil, fmt.Errorf("pg: the database did not answer: %w", err)
		}
		slog.Default().Warn("pg: waiting for the database", "err", err.Error(), "retry_in", wait.String())
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, fmt.Errorf("pg: the database did not answer: %w", err)
		case <-time.After(wait):
		}
		if wait *= 2; wait > 5*time.Second {
			wait = 5 * time.Second
		}
	}
	return &DB{pool: pool, tables: map[string]*table{}, names: map[string]constraint{}}, nil
}

// Ping says the database answers.
func (d *DB) Ping(ctx context.Context) error { return d.pool.Ping(ctx) }

// Close closes the pool.
func (d *DB) Close() { d.pool.Close() }

func (d *DB) table(coll string) (*table, error) {
	d.mu.RLock()
	t, ok := d.tables[coll]
	d.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("pg: no collection %q (Migrate makes the app's)", coll)
	}
	return t, nil
}

// Tx runs fn in a SERIALIZABLE transaction, committed when fn returns nil.
// Where Postgres could not serialize it (or found a deadlock), it runs fn
// again, up to Attempts times, whatever fn made of the error.
func (d *DB) Tx(ctx context.Context, fn func(store.Tx) error) error {
	var err error
	for attempt := 1; ; attempt++ {
		var retry bool
		err, retry = d.try(ctx, fn)
		if err == nil || !retry || attempt >= Attempts || ctx.Err() != nil {
			return err
		}
		backoff := time.Duration(5<<attempt) * time.Millisecond
		backoff = backoff/2 + time.Duration(rand.Int64N(int64(backoff)))
		select {
		case <-ctx.Done():
			return err
		case <-time.After(backoff):
		}
	}
}

func (d *DB) try(ctx context.Context, fn func(store.Tx) error) (err error, retry bool) {
	ptx, err := d.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return fmt.Errorf("pg: %w", err), false
	}
	t := &tx{db: d, ctx: ctx, pt: ptx}
	done := false
	defer func() {
		if !done {
			_ = ptx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	ferr := fn(t)
	if t.retry {
		done = true
		_ = ptx.Rollback(context.WithoutCancel(ctx))
		if ferr == nil {
			ferr = t.retryErr
		}
		return ferr, true
	}
	if ferr != nil {
		done = true
		_ = ptx.Rollback(context.WithoutCancel(ctx))
		return ferr, false
	}
	done = true
	if err := ptx.Commit(ctx); err != nil {
		return fmt.Errorf("pg: %w", err), retryable(err)
	}
	return nil, false
}

// retryable is a failure of a transaction that running it again may not
// meet: a serialization failure or a deadlock.
func retryable(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code == "40001" || pe.Code == "40P01"
	}
	return false
}

// newID is a new row's id: a version 4 uuid, as text.
func newID() string {
	var b [16]byte
	_, _ = crand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
