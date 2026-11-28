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
	if !meHoldsAny(me, v.By) {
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
			rows, err := e.findRows(ctx, tx, me, c, nil, "", nil, readOpts{where: inc.Where, order: order})
			if err != nil {
				return err
			}
			var refs refTargets
			if len(inc.Fields) > 0 {
				if refs, err = e.readRefsAhead(ctx, tx, c, rows, projectionSources(inc.Fields)); err != nil {
					return err
				}
			}
			items := make([]Record, 0, len(rows))
			for _, r := range rows {
				var rec Record
				if len(inc.Fields) == 0 {
					rec, err = e.Answer(ctx, tx, me, c, r)
				} else {
					rec, err = e.projectRow(inc.Fields, rowScope{coll: c, row: r, fields: e.Scope(ctx, tx, me, c, r, nil), refs: refs})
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
func (e *Engine) findRows(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, in Record, scope string, extra *filter.Filter, o readOpts) ([]store.Row, error) {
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
	q := store.Query{Where: filter.AndOf(fs...), Order: storeOrder(o.order)}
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
			meHolds, err := e.Expr.Bool(src, sc)
			if err != nil {
				return nil, fmt.Errorf("%s: %q: %w", c.Name, src, err)
			}
			if !meHolds {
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
func storeOrder(keys []string) []store.Order {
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
func (e *Engine) listRow(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, r store.Row, computed []string) map[string]any {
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
// the row), then the rest of fields (me, now, lookups). A ref whose target
// was read ahead (refs) answers that row's columns without a read of its
// own.
type rowScope struct {
	coll   *spec.Collection
	row    store.Row
	first  expr.Scope
	fields expr.Scope
	names  expr.Scope
	refs   refTargets
}

func (s rowScope) Lookup(name string) (any, bool) {
	if s.first != nil {
		if v, ok := s.first.Lookup(name); ok {
			return v, true
		}
	}
	if s.coll != nil && (readColumns(s.coll)[name] || hasComputed(s.coll, name)) {
		v, ok := s.fields.Lookup(name)
		if t := s.refs[name]; ok && t != nil {
			if r, isRef := v.(expr.Ref); isRef && r != nil {
				return readRef{Ref: r, to: t.to, row: t.rows[fmt.Sprint(s.row[name])]}, true
			}
		}
		if ok {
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

// refTargets are, per ref field of a collection, the rows it points to,
// read ahead in one read for every row a projection runs over.
type refTargets map[string]*refRows

type refRows struct {
	to   *spec.Collection
	rows map[string]store.Row // by the value a ref holds (the target's key, or its id)
}

// readRef is a ref whose target row was read ahead: its plain columns are
// that row's, and the rest (its refs, its computed values) the ref's own.
type readRef struct {
	expr.Ref
	to  *spec.Collection
	row store.Row
}

func (r readRef) Field(name string) (any, bool) {
	if r.row != nil && plainColumn(r.to, name) {
		return r.row[name], true
	}
	return r.Ref.Field(name)
}

// plainColumn says whether name is a column of c that is no ref: what a
// stored row holds as its value.
func plainColumn(c *spec.Collection, name string) bool {
	if c.ProfileOf != "" && name == "user" {
		return false
	}
	if f := c.Field(name); f != nil {
		return f.Type != spec.TypeRef
	}
	return readColumns(c)[name]
}

// readRefsAhead reads, for each ref field of c whose target's columns
// srcs select (shop.slug), the rows rows point to, in one read a field.
func (e *Engine) readRefsAhead(ctx context.Context, tx store.Tx, c *spec.Collection, rows []store.Row, srcs []string) (refTargets, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	selected := map[string]bool{}
	for _, src := range srcs {
		if n := exprInfo(src); n != nil {
			for id, fields := range n.selects {
				for f := range fields {
					selected[id+"."+f] = true
				}
			}
		}
	}
	out := refTargets{}
	for _, f := range c.Fields {
		if f.Type != spec.TypeRef {
			continue
		}
		to := e.App.Collection(f.To)
		if to == nil {
			continue
		}
		wanted := false
		for _, tf := range append([]string{"id", "created_at", "updated_at"}, fieldNamesOf(to)...) {
			if selected[f.Name+"."+tf] && plainColumn(to, tf) {
				wanted = true
				break
			}
		}
		if !wanted {
			continue
		}
		by := "id"
		if len(to.Key) == 1 {
			by = to.Key[0]
		}
		seen := map[string]bool{}
		var vals []any
		for _, r := range rows {
			v := r[f.Name]
			if v == nil || v == "" {
				continue
			}
			if k := fmt.Sprint(v); !seen[k] {
				seen[k] = true
				vals = append(vals, v)
			}
		}
		t := &refRows{to: to, rows: map[string]store.Row{}}
		for i := 0; i < len(vals); i += 1000 {
			got, err := tx.Find(ctx, to.Name, store.Query{Where: &filter.Filter{Op: filter.In, Field: by, Values: vals[i:min(i+1000, len(vals))]}})
			if err != nil {
				return nil, err
			}
			for _, r := range got {
				t.rows[fmt.Sprint(r[by])] = r
			}
		}
		out[f.Name] = t
	}
	return out, nil
}

func fieldNamesOf(c *spec.Collection) []string {
	out := make([]string, len(c.Fields))
	for i, f := range c.Fields {
		out[i] = f.Name
	}
	return out
}

func projectionSources(ps []*spec.Projection) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Expr
	}
	return out
}

// project is a row's projection: each named expression's value.
func (e *Engine) projectRow(fields []*spec.Projection, sc expr.Scope) (Record, error) {
	rec := make(Record, len(fields))
	for _, p := range fields {
		v, err := e.Expr.Value(p.Expr, sc)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		rec[p.Name] = answerValue(v)
	}
	return rec, nil
}

// plain is an expression's value as an answer holds it: a ref as its key
// (or id), lists and maps of them likewise.
func answerValue(v any) any {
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
			out[i] = answerValue(el)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, el := range x {
			out[k] = answerValue(el)
		}
		return out
	case store.Row:
		out := make(map[string]any, len(x))
		for k, el := range x {
			out[k] = answerValue(el)
		}
		return out
	case time.Time:
		return x.UTC()
	}
	return v
}
