package core

import (
	"context"
	"log/slog"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// refDepth is how many refs deep an expression may read from a row
// (address.area.kind is two).
const refDepth = 4

// rowScope is a row as an expression reads it: its columns by name (refs
// as Refs), its computed values (worked out on first use), the collections
// that refer to it by their names (order_items of an order, read on first
// use), and me, now, input, lookups and record.
type rowScope struct {
	e     *Engine
	ctx   context.Context
	tx    store.Tx
	me    Me
	coll  *spec.Collection
	row   store.Row // nil: no row (a view's or a report's names only)
	input Record
	depth int

	now      map[string]any
	computed map[string]any
	busy     map[string]bool
	lists    map[string][]any
	record   map[string]any
}

func (e *Engine) newScope(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row, input Record, depth int) *rowScope {
	return &rowScope{e: e, ctx: ctx, tx: tx, me: me, coll: coll, row: row, input: input, depth: depth}
}

// reserved are the names a scope answers before a row's own.
func (s *rowScope) reserved(name string) (any, bool) {
	switch name {
	case "me":
		return meValue(s.me), true
	case "now":
		if s.now == nil {
			s.now = s.e.nowValue()
		}
		return s.now, true
	case "input":
		if s.input == nil {
			return map[string]any{}, true
		}
		return map[string]any(s.input), true
	case "lookups":
		if s.e.App.Lookups == nil {
			return map[string]any{}, true
		}
		return s.e.App.Lookups, true
	case "record":
		if s.row == nil {
			return nil, false
		}
		if s.record == nil {
			s.record = s.rowMap()
		}
		return s.record, true
	}
	return nil, false
}

// Lookup answers a name.
func (s *rowScope) Lookup(name string) (any, bool) {
	if v, ok := s.reserved(name); ok {
		return v, true
	}
	return s.field(name)
}

// field is a column, a computed value or a referring collection of the row.
func (s *rowScope) field(name string) (any, bool) {
	if s.coll == nil {
		return nil, false
	}
	if f := s.coll.Field(name); f != nil {
		if s.row == nil {
			return nil, true
		}
		return s.e.exprValue(s.ctx, s.tx, s.me, f, s.row[f.Name], s.depth), true
	}
	if s.row != nil {
		if v, ok := s.row[name]; ok {
			return v, true // id, created_at, a flow, <flow>_since, a total, user
		}
	}
	for _, c := range s.coll.Computed {
		if c.Name == name {
			return s.computedValue(c)
		}
	}
	if s.row != nil && s.depth > 0 {
		if v, ok := s.referring(name); ok {
			return v, true
		}
	}
	if isColumn(s.coll, name) {
		return nil, true // a column the row does not hold yet (a create's candidate)
	}
	return nil, false
}

func (s *rowScope) computedValue(c *spec.NamedExpr) (any, bool) {
	if v, ok := s.computed[c.Name]; ok {
		return v, true
	}
	if s.busy[c.Name] {
		return nil, false // a computed value that reads itself
	}
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	s.busy[c.Name] = true
	v, err := s.e.Expr.Value(c.Expr, s)
	delete(s.busy, c.Name)
	if err != nil {
		s.e.logf(slog.LevelWarn, "computed value failed", "collection", s.coll.Name, "name", c.Name, "error", err)
		v = nil
	}
	if s.computed == nil {
		s.computed = map[string]any{}
	}
	s.computed[c.Name] = v
	return v, true
}

// referring is the rows of the collection named that refer to this row,
// each a map of its fields with its refs as Refs.
func (s *rowScope) referring(name string) (any, bool) {
	if v, ok := s.lists[name]; ok {
		return v, true
	}
	c := s.e.App.Collection(name)
	if c == nil {
		return nil, false
	}
	f := refFieldTo(c, s.coll.Name)
	if f == nil {
		return nil, false
	}
	key := storedKey(s.coll, s.row)
	if key == nil {
		return []any{}, true
	}
	order, _ := s.e.orderOf(c, c.Order)
	rows, err := s.tx.Find(s.ctx, c.Name, store.Query{Where: filter.EqOf(f.Name, key), Order: order})
	if err != nil {
		s.e.logf(slog.LevelWarn, "reading a referring collection failed", "collection", c.Name, "error", err)
		return nil, false
	}
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.e.newScope(s.ctx, s.tx, s.me, c, r, nil, s.depth-1).rowMap())
	}
	if s.lists == nil {
		s.lists = map[string][]any{}
	}
	s.lists[name] = out
	return out, true
}

// rowMap is the row as a map: its columns (refs as Refs) and its computed
// values.
func (s *rowScope) rowMap() map[string]any {
	out := map[string]any{}
	for k, v := range s.row {
		if f := s.coll.Field(k); f != nil {
			out[k] = s.e.exprValue(s.ctx, s.tx, s.me, f, v, s.depth)
		} else {
			out[k] = v
		}
	}
	for _, f := range s.coll.Fields {
		if _, ok := out[f.Name]; !ok {
			out[f.Name] = nil
		}
	}
	for _, c := range s.coll.Computed {
		v, _ := s.computedValue(c)
		out[c.Name] = v
	}
	return out
}

// exprValue is a stored value as an expression reads it: a ref as a Ref
// (nil when empty), anything else as it is.
func (e *Engine) exprValue(ctx context.Context, tx store.Tx, me Me, f *spec.Field, v any, depth int) any {
	if f.Type != spec.TypeRef {
		return v
	}
	key, _ := v.(string)
	if key == "" {
		return nil
	}
	to := e.App.Collection(f.To)
	if to == nil {
		return key
	}
	return &refValue{e: e, ctx: ctx, tx: tx, me: me, to: to, key: key, depth: depth}
}

// refValue is a ref field's value: it compares by its key (or id) and
// reads the row it points to on first use.
type refValue struct {
	e     *Engine
	ctx   context.Context
	tx    store.Tx
	me    Me
	to    *spec.Collection
	key   string
	depth int

	loaded bool
	scope  *rowScope
}

var _ expr.Ref = (*refValue)(nil)

func (r *refValue) Key() string { return r.key }

// ID is the target's id: the ref's own value where the target is not
// keyed, else read (once a transaction) from the row it names.
func (r *refValue) ID() string {
	if len(r.to.Key) != 1 || r.to.Key[0] == "id" {
		return r.key
	}
	if s := r.load(); s != nil {
		id, _ := s.row["id"].(string)
		return id
	}
	return ""
}

func (r *refValue) load() *rowScope {
	if r.loaded {
		return r.scope
	}
	r.loaded = true
	row, err := r.e.rowByStored(r.ctx, r.tx, r.to, r.key)
	if err != nil || row == nil {
		return nil
	}
	r.scope = r.e.newScope(r.ctx, r.tx, r.me, r.to, row, nil, r.depth-1)
	return r.scope
}

func (r *refValue) Field(name string) (any, bool) {
	if r.depth <= 0 {
		return nil, false
	}
	s := r.load()
	if s == nil {
		return nil, false
	}
	return s.field(name)
}

// String is the ref's key, for a log line or a message.
func (r *refValue) String() string { return r.key }

// rowByStored is the row a ref's stored value names: by the target's
// single-field key, else by id. It is read through the transaction's
// cache (rowcache.go): a row many refs point to is read once a
// transaction.
func (e *Engine) rowByStored(ctx context.Context, tx store.Tx, to *spec.Collection, v string) (store.Row, error) {
	if len(to.Key) == 1 && to.Key[0] != "id" {
		return refRow(ctx, tx, to.Name, to.Key[0], v, to.Key[0])
	}
	return refRow(ctx, tx, to.Name, "id", v, "")
}

// storedKey is what a ref to row holds: its single-field key, else its id.
func storedKey(c *spec.Collection, row store.Row) any {
	if row == nil {
		return nil
	}
	if len(c.Key) == 1 {
		if v, ok := row[c.Key[0]]; ok && v != nil && v != "" {
			return v
		}
	}
	if id, ok := row["id"].(string); ok && id != "" {
		return id
	}
	return nil
}

// refFieldTo is c's first ref field to the collection named.
func refFieldTo(c *spec.Collection, to string) *spec.Field {
	for _, f := range c.Fields {
		if f.Type == spec.TypeRef && f.To == to {
			return f
		}
	}
	return nil
}

// meValue is me as an expression reads it.
func meValue(m Me) map[string]any {
	roles := make([]any, len(m.Roles))
	for i, r := range m.Roles {
		roles[i] = r
	}
	scope := map[string]any{}
	for k, v := range m.Scope {
		scope[k] = v
	}
	return map[string]any{
		"id":        m.User.ID,
		"name":      m.User.Name,
		"email":     m.User.Email,
		"phone":     m.User.Phone,
		"roles":     roles,
		"scope":     scope,
		"profile":   m.Profile,
		"signed_in": m.User.ID != "",
	}
}

// constScope is the names a row filter reads that are not columns.
func (e *Engine) constScope(me Me, input Record) expr.Scope {
	in := map[string]any{}
	for k, v := range input {
		in[k] = v
	}
	lookups := e.App.Lookups
	if lookups == nil {
		lookups = map[string]any{}
	}
	return expr.Map{"me": meValue(me), "now": e.nowValue(), "input": in, "lookups": lookups}
}

func (e *Engine) nowValue() map[string]any {
	if e.Expr == nil {
		return map[string]any{"at": e.Clock()}
	}
	if v := e.Expr.Now(e.Clock()); v != nil {
		return v
	}
	return map[string]any{"at": e.Clock()}
}

// isColumn says whether name is one of c's columns beyond its fields.
func isColumn(c *spec.Collection, name string) bool {
	switch name {
	case "id", "created_at", "updated_at":
		return true
	case "user":
		return c.ProfileOf != ""
	}
	for _, f := range c.Flows {
		if name == f.Name || name == f.Name+"_since" {
			return true
		}
	}
	if c.Checkout != nil {
		for _, t := range c.Checkout.Totals {
			if t.Name == name {
				return true
			}
		}
	}
	return false
}
