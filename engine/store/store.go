// Package store is where an app's rows live. pg is Postgres, what an app
// runs on; mem is in memory, for tests. Both behave alike, and the
// conformance suite runs on both.
//
// A collection is a table of its name in the schema "app" (pg); the
// engine's own tables (sequences, applied schema) are in "engine". RAK
// Kit's tables (users, sessions) stay in "public". Every row has `id` (a
// uuid as text) and `created_at`; a collection with Timestamps has
// `updated_at`; a flow has its state column of its name and `<flow>_since`;
// a profile collection (ProfileOf) has `user`; a checkout's totals are
// money columns of their names.
//
// Values in and out are Go values: string, int64, float64, bool, time.Time
// (UTC) and nil. An optional number is nil when empty, never 0. A ref holds
// its target's key where the target has a single-field Key, else its id.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
)

var (
	// ErrNotFound is a row that is not there.
	ErrNotFound = errors.New("store: not found")
	// ErrUnique is a write that would give two rows one unique value; the
	// error wrapping it names the field (UniqueError).
	ErrUnique = errors.New("store: unique value taken")
	// ErrRefused is a write the database refused for a ref: a row it names
	// is not there, or a row others name was deleted.
	ErrRefused = errors.New("store: refused by a reference")
)

// UniqueError is a unique value taken, on Field.
type UniqueError struct{ Collection, Field string }

func (e *UniqueError) Error() string { return "store: " + e.Collection + "." + e.Field + " is taken" }
func (e *UniqueError) Unwrap() error { return ErrUnique }

// Row is a row.
type Row map[string]any

// Order is one key of an order.
type Order struct {
	Field string
	Desc  bool
}

// Query is a read of rows.
type Query struct {
	Where  *filter.Filter // nil is every row
	Order  []Order        // id last, always, so pages are stable
	Limit  int            // 0 is no limit
	Offset int
}

// DB is an app's database.
type DB interface {
	// Migrate makes and changes the tables to match the app: new tables,
	// new columns, new indexes and checks. It refuses, naming each, a change
	// that would lose data (a column dropped, a type narrowed); those are a
	// migration of their own, later.
	Migrate(ctx context.Context, app *spec.App) error
	// Tx runs fn in a transaction, committed when fn returns nil.
	Tx(ctx context.Context, fn func(Tx) error) error
	// Close closes it.
	Close()
}

// Tx is what a transaction may do.
type Tx interface {
	Get(ctx context.Context, coll, id string) (Row, error)
	// GetBy is the first row whose field holds value (a keyed row by its
	// key, an order by its order_code), ErrNotFound for none.
	GetBy(ctx context.Context, coll, field string, value any) (Row, error)
	Find(ctx context.Context, coll string, q Query) ([]Row, error)
	Count(ctx context.Context, coll string, where *filter.Filter) (int64, error)
	// Insert writes a new row and answers it as stored (id, created_at and
	// defaults filled). A row given an id keeps it.
	Insert(ctx context.Context, coll string, r Row) (Row, error)
	// Update sets the fields given and answers the row as stored.
	Update(ctx context.Context, coll, id string, set Row) (Row, error)
	Delete(ctx context.Context, coll, id string) error
	// Lock locks rows for the transaction, in the order given (sort the
	// ids first, so two transactions never wait on each other).
	Lock(ctx context.Context, coll string, ids []string) error
	// NextSequence is a sequence's next number, Start first.
	NextSequence(ctx context.Context, name string, start int64) (int64, error)
	// TryLock takes an advisory lock for the transaction; false where
	// another holds it (timers run once across replicas).
	TryLock(ctx context.Context, key int64) (bool, error)
	// Now is the database's time, for timestamps written in the
	// transaction.
	Now() time.Time
}
