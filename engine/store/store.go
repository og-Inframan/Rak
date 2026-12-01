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
//
// The columns, their defaults and their checks are Tables' (columns.go),
// and both stores keep them alike:
//   - A row read has every column of its collection, nil where empty. A
//     flow's state and a required field are never nil (expr reads them so):
//     a text one stores nil as "", any other refuses it.
//   - A column Insert is not given takes its default: the field's literal
//     default, else "" for a text (an enum's empty value too), 0 for a number
//     and false for a bool; nil for a ref, a timestamp and an optional
//     number; the transaction's time for created_at, updated_at and
//     `<flow>_since` (the engine sets `<flow>_since` with each step).
//   - A value is stored as its column's kind (an int64 for an int given an
//     int, money rounded to paise, a time in UTC to the microsecond); a value
//     of another kind, an enum value not listed, an unknown column, and an
//     update of id are errors.
//   - A ref is checked by the store: a value must name a row (ErrRefused,
//     *RefusedError otherwise); "" stores as nil; deleting a row cascades,
//     empties the refs naming it, or is refused, as the ref's OnDelete says;
//     changing a key changes the refs naming it.
//   - Unique values are checked by the store (*UniqueError); an empty value
//     ("" or nil) never clashes, except in a key, where "" is a value.
//   - Text orders and compares by bytes (Postgres's "C" collation); nil
//     orders first ascending and last descending; Find orders by Query.Order,
//     then created_at, then the order rows were inserted in (InsertOrder:
//     the rows of one transaction share created_at), so rows inserted
//     together come back as they were inserted.
//   - A filter is two-valued, never SQL's unknown: a comparison of a nil
//     field is false, ne included (nil is never "not v": expr writes
//     `x != v` on a column that may be empty as isnull or ne); eq nil is
//     "is null" and ne nil "is not null"; in holds for nil where its values
//     hold nil; and not inverts what it is given, so `not (status in [...])`
//     holds for a nil status.
//   - A failed write (ErrUnique, ErrRefused) leaves the transaction as it
//     was before it: the transaction may go on.
//   - fn may run more than once: DB.Tx runs it again when Postgres finds two
//     transactions it cannot serialize. fn does nothing outside the store.
package store

import (
	"context"
	"errors"
	"fmt"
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
	Order  []Order        // created_at, then insertion order, last, always, so pages are stable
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

// Import is a file of SQL run once, after Migrate and before seeds: an
// app's rows moved from the tables its old backend kept (which stay where
// they are) into the engine's (app.<collection>). Name is where the file
// came from, for what is logged and refused. Added additively.
type Import struct {
	Name string
	SQL  []byte
}

// Importer is a store that can run an Import (pg; mem cannot run SQL).
//
// Import runs imp's SQL once, in one transaction of its own: recorded by
// the file's sha256 in engine.migrations, so the same file a second time
// is a no-op (Ran false), whichever replica runs it first. In the same
// transaction every sequence field's sequence is advanced past the
// largest number the field holds ("AD-1042" holds 1042), so the next row
// made takes the number after the imported ones. A file that ends the
// transaction itself (BEGIN, COMMIT, ROLLBACK) is refused before it runs;
// one the database refuses changes nothing. Either is an *ImportError.
type Importer interface {
	Import(ctx context.Context, app *spec.App, imp Import) (ImportResult, error)
}

// ImportResult is what Import did.
type ImportResult struct {
	Ran    bool   // run now; false where the same file had run before, or holds no statement
	SHA256 string // the file's, in hex
	// Sequences is each sequence advanced, by its name (orders.order_code),
	// to the largest number its field holds.
	Sequences map[string]int64
}

// ImportError is an import that could not run: the file's own error, as
// the database said it, with the line of the file it is on where that is
// known (0 where not).
type ImportError struct {
	Name string
	Line int
	Err  error
}

func (e *ImportError) Error() string {
	where := e.Name
	if where == "" {
		where = "the import"
	}
	if e.Line > 0 {
		where += fmt.Sprintf(", line %d", e.Line)
	}
	return where + ": " + e.Err.Error()
}

func (e *ImportError) Unwrap() error { return e.Err }

// Importing is what a transaction of a store that keeps imports may do
// (pg and mem; added additively): which rows an import RAK ran wrote, so
// the whole import can be undone, the rows it made known by the id they
// had in the app they came from, and a sequence moved past the numbers
// the rows brought. core.ImportRows and core.UndoImport use it.
type Importing interface {
	// LogImported keeps that an import wrote a row: made it (Made), or
	// changed it (Before: the fields it changed, as they were before the
	// import first changed them). The same import, collection, row and
	// source a second time is kept once, as it was first kept.
	LogImported(ctx context.Context, r ImportedRow) error
	// ImportedRows are the rows the import wrote, in the order it first
	// wrote them; none for an import that wrote none.
	ImportedRows(ctx context.Context, importID string) ([]ImportedRow, error)
	// SourceRow is the id of the row of coll the import wrote for source,
	// "" where it wrote none.
	SourceRow(ctx context.Context, importID, coll, source string) (string, error)
	// ForgetImport forgets every row the import wrote: its undo is done.
	ForgetImport(ctx context.Context, importID string) error
	// AdvanceSequence moves a sequence on to at least value: the next row
	// made takes a number after it. It never moves a sequence back.
	AdvanceSequence(ctx context.Context, name string, value int64) error
}

// ImportedRow is one row an import wrote.
type ImportedRow struct {
	Import     string
	Collection string
	ID         string
	// Source is the row's id in the app it came from, as the import named
	// it ("" for none).
	Source string
	// Made says the import made the row; else it changed a row that was
	// there, and Before holds the fields it changed, as they were.
	Made   bool
	Before Row
}
