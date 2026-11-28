// Package expr is the app.yaml's expressions: CEL (cel.dev/cel-go), with the
// engine's few functions, evaluated against a record and the request.
// Owner: the expr agent.
//
// # Names an expression sees
//
// A record's fields by name (`status`, `shop`), its computed values, and,
// where the context gives them: `me` (roles, scope, profile, email, phone),
// `now`, `input` (what a transition, action, report or export was sent),
// `record` (the row a report list's projection is about), `lookups`, `items`
// and `lines` (a checkout's lines), and in a report every collection's name
// as a list of its rows the report's scope keeps.
//
// # Values
//
//   - A ref field is a Ref: it equals (==, in) its id or key as a string,
//     and reads the row it points to on selection (shop.open_now,
//     address.area.kind), loaded on first use and at most Depth deep.
//   - A row a list holds (orders in a report, order_items of an order) is
//     a map of its fields with its refs as Refs.
//   - Timestamps are CEL timestamps. `now` is a map: now.at (a timestamp),
//     now.time ("HH:MM" in the app's zone), now.day and now.month (the
//     zone's start of today and of this month, as timestamps).
//   - Money is a double, an int an int; comparisons and arithmetic between
//     them work (heterogeneous numeric equality and ordering on).
//
// # Functions, beside CEL's own and its strings and math extensions
//
//   - list.sum(): the sum of a list of numbers (0 for none), as a double
//     rounded to paise when any is a double.
//   - keyword_match(text, table, fallback): the first key of table (a
//     lookups map of key -> list of words) one of whose words is a whole
//     word of text, lower-cased; fallback where none.
//   - date(ts), time(ts): "YYYY-MM-DD" and "HH:MM" in the app's zone.
//   - string(x) for numbers prints 40, 40.5, never 40.000000.
//
// Lists are written with CEL's own macros: orders.filter(o, o.status ==
// 'pending').size(), lines.map(l, l.price * l.qty).sum(),
// [a, b].filter(s, s != ”).join(', ').
package expr

import (
	"errors"
	"time"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
)

// ErrNotBuilt is what the skeleton answers.
var ErrNotBuilt = errors.New("expr: not built yet")

// ErrNotSQL is a condition a store cannot read rows by: Filter refuses it,
// and the spec agent's Validate reports it where a list needs a filter
// (an access `where`, a named filter, a view's or report's `where` may be
// evaluated per row instead).
var ErrNotSQL = errors.New("expr: not a row filter")

// Env compiles and runs an app's expressions.
type Env struct {
	App  *spec.App
	Zone *time.Location
}

// New is the environment for an app.
func New(app *spec.App) (*Env, error) { return nil, ErrNotBuilt }

// Program is a compiled expression.
type Program struct{ Source string }

// Scope is the names an expression sees (package doc).
type Scope interface {
	Lookup(name string) (any, bool)
}

// Ref is a ref field's value.
type Ref interface {
	// Key is what it is compared by: the target's key, or its id.
	Key() string
	// ID is the target row's id.
	ID() string
	// Field is a field of the row it points to, loading it on first use.
	Field(name string) (any, bool)
}

// Map is a Scope of a map.
type Map map[string]any

// Lookup is the map's value.
func (m Map) Lookup(name string) (any, bool) { v, ok := m[name]; return v, ok }

// Layered is scopes read in order: the first that has a name answers it.
type Layered []Scope

// Lookup is the first scope's value.
func (l Layered) Lookup(name string) (any, bool) {
	for _, s := range l {
		if s == nil {
			continue
		}
		if v, ok := s.Lookup(name); ok {
			return v, true
		}
	}
	return nil, false
}

// Compile checks src and keeps it (compiled once, run many times). Names
// are resolved when it runs, against the scope it is given.
func (e *Env) Compile(src string) (*Program, error) { return nil, ErrNotBuilt }

// Eval runs p against s. The answer is a Go value: string, int64, float64,
// bool, time.Time, nil, []any, map[string]any, or a Ref.
func (e *Env) Eval(p *Program, s Scope) (any, error) { return nil, ErrNotBuilt }

// Bool compiles (or reuses) and runs a condition.
func (e *Env) Bool(src string, s Scope) (bool, error) { return false, ErrNotBuilt }

// Value compiles (or reuses) and runs an expression.
func (e *Env) Value(src string, s Scope) (any, error) { return nil, ErrNotBuilt }

// Template fills a message's {expression} pieces.
func (e *Env) Template(msg string, s Scope) (string, error) { return "", ErrNotBuilt }

// Filter compiles a condition on a collection's rows into a row filter.
// consts answers the names that are not the collection's columns (me,
// now, input, lookups): they are evaluated now and become values. A
// condition that is not a comparison of columns with values joined by &&,
// || and !, `col in [...]`, a bool column, or `col == null`, is ErrNotSQL.
func (e *Env) Filter(coll *spec.Collection, src string, consts Scope) (*filter.Filter, error) {
	return nil, ErrNotBuilt
}

// Now is `now` at t in the app's zone.
func (e *Env) Now(t time.Time) map[string]any { return nil }
