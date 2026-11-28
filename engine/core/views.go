package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// View is a view's collections for me, each filtered by its where (in the
// store), ordered and projected. The view's By says who may read it; its
// includes say which rows, in place of the collections' own access.
func (e *Engine) View(ctx context.Context, me Me, name string) (map[string][]Record, error) {
	var v *spec.View
	for _, x := range e.App.Views {
		if x.Name == name {
			v = x
		}
	}
	if v == nil {
		return nil, Refuse(404, CodeNotFound, "There is no view named "+name+".")
	}
	if !holdsAny(me, v.By) {
		return nil, Refuse(403, CodeForbidden, "You may not see that.")
	}
	out := map[string][]Record{}
	err := e.DB.Tx(ctx, func(tx store.Tx) error {
		for _, inc := range v.Include {
			c := e.App.Collection(inc.Collection)
			if c == nil {
				return fmt.Errorf("view %s: no collection %q", v.Name, inc.Collection)
			}
			order := inc.Order
			if len(order) == 0 {
				order = c.Order
			}
			rows, err := e.readRows(ctx, tx, me, c, nil, "", nil, readOpts{where: inc.Where, order: order})
			if err != nil {
				return err
			}
			items := make([]Record, 0, len(rows))
			for _, r := range rows {
				var rec Record
				if len(inc.Fields) == 0 {
					rec, err = e.Answer(ctx, tx, me, c, r)
				} else {
					rec, err = e.project(inc.Fields, e.Scope(ctx, tx, me, c, r, nil))
				}
				if err != nil {
					return fmt.Errorf("view %s, %s: %w", v.Name, c.Name, err)
				}
				items = append(items, rec)
			}
			out[inc.Collection] = items
		}
		return nil
	})
	if err != nil {
		return nil, e.Refused(err)
	}
	return out, nil
}

// ── reading rows, shared by views, reports and exports ──────────────────────

// readOpts shape a read: a condition beside the scope, an order, a limit.
type readOpts struct {
	where string   // an expression on the rows
	order []string // "position", "-id"
	limit int
}

// readRows reads c's rows where scope (an expression, "" for none), extra
// (a filter) and o.where hold, in o.order, at most o.limit. Each condition
// is a store filter (expr.Filter): one read. A condition that is not a row
// filter (ErrNotSQL) is held per row, on the rows the others read.
func (e *Engine) readRows(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, in Record, scope string, extra *filter.Filter, o readOpts) ([]store.Row, error) {
	consts := e.Scope(ctx, tx, me, c, nil, in)
	fs := []*filter.Filter{extra}
	var perRow []string
	for _, src := range []string{scope, o.where} {
		if strings.TrimSpace(src) == "" {
			continue
		}
		f, err := e.Expr.Filter(c, src, consts)
		if errors.Is(err, expr.ErrNotSQL) {
			perRow = append(perRow, src)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %q: %w", c.Name, src, err)
		}
		fs = append(fs, f)
	}
	q := store.Query{Where: filter.AndOf(fs...), Order: orderOf(o.order)}
	if len(perRow) == 0 {
		q.Limit = o.limit
	}
	if q.Where.Op == filter.False {
		return nil, nil
	}
	if q.Where.Op == filter.True {
		q.Where = nil
	}
	rows, err := tx.Find(ctx, c.Name, q)
	if err != nil {
		return nil, err
	}
	if len(perRow) == 0 {
		return rows, nil
	}
	var kept []store.Row
	for _, r := range rows {
		sc := e.Scope(ctx, tx, me, c, r, in)
		ok := true
		for _, src := range perRow {
			holds, err := e.Expr.Bool(src, sc)
			if err != nil {
				return nil, fmt.Errorf("%s: %q: %w", c.Name, src, err)
			}
			if !holds {
				ok = false
				break
			}
		}
		if ok {
			kept = append(kept, r)
			if o.limit > 0 && len(kept) == o.limit {
				break
			}
		}
	}
	return kept, nil
}

// orderOf is a file's order ("-id") as a store's.
func orderOf(keys []string) []store.Order {
	var out []store.Order
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if strings.HasPrefix(k, "-") {
			out = append(out, store.Order{Field: k[1:], Desc: true})
		} else {
			out = append(out, store.Order{Field: strings.TrimPrefix(k, "+")})
		}
	}
	return out
}

// rowValue is a row as an expression's list holds it (orders in a report,
// order_items of an order): its columns, its refs as Refs, and the computed
// values named.
func (e *Engine) rowValue(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, r store.Row, computed []string) map[string]any {
	sc := e.Scope(ctx, tx, me, c, r, nil)
	m := make(map[string]any, len(r)+len(computed))
	for k, v := range r {
		m[k] = v
	}
	if c.ProfileOf != "" {
		delete(m, "user") // hidden
	}
	for _, f := range c.Fields {
		if f.Type != spec.TypeRef {
			continue
		}
		if v, ok := sc.Lookup(f.Name); ok {
			m[f.Name] = v
		}
	}
	for _, n := range computed {
		if v, ok := sc.Lookup(n); ok {
			m[n] = v
		}
	}
	return m
}

// rowScope is what a projection over a row of coll sees: first (record,
// input), then the row's columns and computed values (fields), then other
// names (a report's collections, an export's lists of rows referring to
// the row), then the rest of fields (me, now, lookups).
type rowScope struct {
	coll   *spec.Collection
	first  expr.Scope
	fields expr.Scope
	names  expr.Scope
}

func (s rowScope) Lookup(name string) (any, bool) {
	if s.first != nil {
		if v, ok := s.first.Lookup(name); ok {
			return v, true
		}
	}
	if s.coll != nil && (columnsOf(s.coll)[name] || isComputed(s.coll, name)) {
		if v, ok := s.fields.Lookup(name); ok {
			return v, true
		}
	}
	if s.names != nil {
		if v, ok := s.names.Lookup(name); ok {
			return v, true
		}
	}
	return s.fields.Lookup(name)
}

// project is a row's projection: each named expression's value.
func (e *Engine) project(fields []*spec.Projection, sc expr.Scope) (Record, error) {
	rec := make(Record, len(fields))
	for _, p := range fields {
		v, err := e.Expr.Value(p.Expr, sc)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		rec[p.Name] = plain(v)
	}
	return rec, nil
}

// plain is an expression's value as an answer holds it: a ref as its key
// (or id), lists and maps of them likewise.
func plain(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case expr.Ref:
		if k := x.Key(); k != "" {
			return k
		}
		return nil
	case []any:
		out := make([]any, len(x))
		for i, el := range x {
			out[i] = plain(el)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, el := range x {
			out[k] = plain(el)
		}
		return out
	case store.Row:
		out := make(map[string]any, len(x))
		for k, el := range x {
			out[k] = plain(el)
		}
		return out
	case time.Time:
		return x.UTC()
	}
	return v
}
