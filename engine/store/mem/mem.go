// Package mem is a store in memory, for tests: the same behaviour as
// Postgres for everything the engine asks of a store (store.go says what).
// One transaction at a time; a transaction that fails leaves nothing behind.
package mem

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// DB is an in-memory store.DB.
type DB struct {
	mu     sync.Mutex
	tables map[string][]store.Row
	seqs   map[string]int64
	n      int64                        // rows inserted: a row's store.InsertOrder
	model  map[string]*store.Table      // the tables as last migrated
	order  []string                     // their names, in the app's order
	kinds  map[string]map[string]string // every column a table has had, and its kind: none is dropped
	// imported is what imports wrote (store.Importing), in the order kept.
	imported []store.ImportedRow
	Clock    func() time.Time
}

// New is an empty store.
func New() *DB {
	return &DB{tables: map[string][]store.Row{}, seqs: map[string]int64{}, model: map[string]*store.Table{},
		kinds: map[string]map[string]string{}, Clock: func() time.Time { return time.Now().UTC() }}
}

// Migrate makes the app's tables: a new table or column is added (existing
// rows take the column's default), one gone is kept, and a change that the
// rows already there would break is refused, naming each.
func (d *DB) Migrate(_ context.Context, app *spec.App) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tables, err := store.Tables(app)
	if err != nil {
		return err
	}
	now := store.Instant(d.Clock())
	// The rows as they would be, new columns filled.
	next := map[string][]store.Row{}
	for _, t := range tables {
		rows := d.tables[t.Name]
		cp := make([]store.Row, len(rows))
		for i, r := range rows {
			c := clone(r)
			for _, col := range t.Columns {
				if _, ok := c[col.Name]; !ok {
					c[col.Name] = fill(col, now)
				}
				if c[col.Name] == nil && col.NotNull && col.Kind == store.KindText && col.Ref == nil {
					c[col.Name] = "" // a text never nil: its nils are ""
				}
			}
			cp[i] = c
		}
		next[t.Name] = cp
	}
	var problems []string
	for _, t := range tables {
		had := d.kinds[t.Name]
		old := d.model[t.Name]
		rows := next[t.Name]
		for _, col := range t.Columns {
			was, existed := had[col.Name]
			if existed && was != col.Kind {
				problems = append(problems, t.ProblemKind(col, was))
				continue
			}
			if col.NotNull {
				for _, r := range rows {
					if r[col.Name] == nil {
						problems = append(problems, t.ProblemEmpty(col))
						break
					}
				}
			}
			if len(col.Values) > 0 && existed {
				held := map[string]bool{}
				var list []string
				for _, r := range rows {
					s, _ := r[col.Name].(string)
					if s == "" || held[s] || contains(col.Values, s) {
						continue
					}
					held[s] = true
					list = append(list, s)
				}
				if len(list) > 0 {
					sort.Strings(list)
					problems = append(problems, t.ProblemEnum(col, list))
				}
			}
			if col.Ref != nil && existed && !(old != nil && old.Column(col.Name) != nil && sameRef(old.Column(col.Name).Ref, col.Ref)) {
				for _, r := range rows {
					v := r[col.Name]
					if v == nil {
						continue
					}
					if !holds(next[col.Ref.To], col.Ref.Column, v) {
						problems = append(problems, t.ProblemRef(col))
						break
					}
				}
			}
		}
		for _, u := range t.Uniques {
			if clash(t, u, rows, nil, "") {
				problems = append(problems, t.ProblemUnique(u))
			}
		}
	}
	if len(problems) > 0 {
		return &store.MigrateError{Problems: problems}
	}
	d.order = d.order[:0]
	for _, t := range tables {
		d.tables[t.Name] = next[t.Name]
		d.model[t.Name] = t
		d.order = append(d.order, t.Name)
		if d.kinds[t.Name] == nil {
			d.kinds[t.Name] = map[string]string{}
		}
		for _, col := range t.Columns {
			d.kinds[t.Name][col.Name] = col.Kind
		}
	}
	return nil
}

func sameRef(a, b *store.Ref) bool {
	return a != nil && b != nil && a.To == b.To && a.Column == b.Column
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Tx runs fn on a copy of the tables, kept when fn returns nil.
func (d *DB) Tx(ctx context.Context, fn func(store.Tx) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := &tx{d: d, tables: map[string][]store.Row{}, seqs: map[string]int64{}, n: d.n, now: store.Instant(d.Clock()),
		imported: append([]store.ImportedRow(nil), d.imported...)}
	for k, rows := range d.tables {
		cp := make([]store.Row, len(rows))
		for i, r := range rows {
			cp[i] = clone(r)
		}
		t.tables[k] = cp
	}
	for k, v := range d.seqs {
		t.seqs[k] = v
	}
	if err := fn(t); err != nil {
		return err
	}
	d.tables, d.seqs, d.n, d.imported = t.tables, t.seqs, t.n, t.imported
	return nil
}

// Close does nothing.
func (d *DB) Close() {}

type tx struct {
	d        *DB
	tables   map[string][]store.Row
	seqs     map[string]int64
	n        int64
	now      time.Time
	imported []store.ImportedRow
}

func clone(r store.Row) store.Row {
	out := make(store.Row, len(r))
	for k, v := range r {
		out[k] = v
	}
	return out
}

func fill(col *store.Column, now time.Time) any {
	if col.DefaultNow {
		return now
	}
	return col.Default
}

func (t *tx) table(coll string) (*store.Table, error) {
	m, ok := t.d.model[coll]
	if !ok {
		return nil, fmt.Errorf("mem: no collection %q", coll)
	}
	return m, nil
}

// answer is a row as read: its table's columns (a column gone from the app
// keeps its values, unread).
func answer(m *store.Table, r store.Row) store.Row {
	out := make(store.Row, len(m.Columns))
	for _, c := range m.Columns {
		out[c.Name] = r[c.Name]
	}
	return out
}

func (t *tx) Now() time.Time { return t.now }

func (t *tx) Get(_ context.Context, coll, id string) (store.Row, error) {
	m, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	for _, r := range t.tables[coll] {
		if r["id"] == id {
			return answer(m, r), nil
		}
	}
	return nil, store.ErrNotFound
}

func (t *tx) GetBy(ctx context.Context, coll, field string, value any) (store.Row, error) {
	rows, err := t.Find(ctx, coll, store.Query{Where: filter.EqOf(field, value), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, store.ErrNotFound
	}
	return rows[0], nil
}

func (t *tx) Find(_ context.Context, coll string, q store.Query) ([]store.Row, error) {
	m, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	where, err := m.CheckFilter(q.Where)
	if err != nil {
		return nil, err
	}
	if err := m.CheckOrder(q.Order); err != nil {
		return nil, err
	}
	var out []store.Row
	for _, r := range t.tables[coll] {
		ok, err := Holds(where, r)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, r)
		}
	}
	order := append(append([]store.Order{}, q.Order...), store.Order{Field: "created_at"}, store.Order{Field: store.InsertOrder})
	sort.SliceStable(out, func(i, j int) bool {
		for _, o := range order {
			c := compare(out[i][o.Field], out[j][o.Field])
			if c == 0 {
				continue
			}
			if o.Desc {
				return c > 0
			}
			return c < 0
		}
		return false
	})
	if q.Offset > 0 {
		if q.Offset >= len(out) {
			return nil, nil
		}
		out = out[q.Offset:]
	}
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	for i, r := range out {
		out[i] = answer(m, r)
	}
	return out, nil
}

func (t *tx) Count(ctx context.Context, coll string, where *filter.Filter) (int64, error) {
	rows, err := t.Find(ctx, coll, store.Query{Where: where})
	return int64(len(rows)), err
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// values is r as stored in m: each value its column's kind.
func values(m *store.Table, r store.Row) (store.Row, error) {
	out := make(store.Row, len(r))
	for k, v := range r {
		col := m.Column(k)
		if col == nil {
			return nil, fmt.Errorf("store: %s has no column %q", m.Name, k)
		}
		nv, err := m.Value(col, v)
		if err != nil {
			return nil, err
		}
		out[k] = nv
	}
	return out, nil
}

// clash says two rows of rows (with r in place of the row self, where r is
// given) hold the same values of u.
func clash(m *store.Table, u *store.Unique, rows []store.Row, r store.Row, self string) bool {
	key := func(row store.Row) (string, bool) {
		parts := make([]string, len(u.Columns))
		for i, c := range u.Columns {
			v := row[c]
			if v == nil {
				return "", false
			}
			if s, ok := v.(string); ok && s == "" && !u.Key {
				return "", false
			}
			parts[i] = fmt.Sprintf("%T:%v", v, v)
			if tm, ok := v.(time.Time); ok {
				parts[i] = "t:" + tm.UTC().Format(time.RFC3339Nano)
			}
			if f, ok := v.(float64); ok && f == float64(int64(f)) {
				parts[i] = fmt.Sprintf("n:%d", int64(f))
			} else if n, ok := v.(int64); ok {
				parts[i] = fmt.Sprintf("n:%d", n)
			}
		}
		return strings.Join(parts, "\x00"), true
	}
	seen := map[string]bool{}
	if r != nil {
		k, ok := key(r)
		if !ok {
			return false
		}
		for _, o := range rows {
			if o["id"] == self {
				continue
			}
			if ko, ok := key(o); ok && ko == k {
				return true
			}
		}
		return false
	}
	for _, o := range rows {
		k, ok := key(o)
		if !ok {
			continue
		}
		if seen[k] {
			return true
		}
		seen[k] = true
	}
	return false
}

func (t *tx) checkUnique(m *store.Table, r store.Row, self string) error {
	for _, u := range m.Uniques {
		if clash(m, u, t.tables[m.Name], r, self) {
			return &store.UniqueError{Collection: m.Name, Field: u.Name}
		}
	}
	return nil
}

// holds says a row of rows holds v in column.
func holds(rows []store.Row, column string, v any) bool {
	for _, r := range rows {
		if r[column] != nil && equal(r[column], v) {
			return true
		}
	}
	return false
}

// checkRefs says each ref of r that changed names a row.
func (t *tx) checkRefs(m *store.Table, r, was store.Row) error {
	for _, col := range m.Columns {
		if col.Ref == nil {
			continue
		}
		v := r[col.Name]
		if v == nil || (was != nil && equal(was[col.Name], v)) {
			continue
		}
		target := t.tables[col.Ref.To]
		if col.Ref.To == m.Name {
			target = append(append([]store.Row{}, target...), r)
		}
		if !holds(target, col.Ref.Column, v) {
			return &store.RefusedError{Collection: m.Name, Field: col.Name}
		}
	}
	return nil
}

func (t *tx) Insert(_ context.Context, coll string, r store.Row) (store.Row, error) {
	m, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	row, err := values(m, r)
	if err != nil {
		return nil, err
	}
	if id, _ := row["id"].(string); id == "" {
		row["id"] = newID()
	}
	for _, col := range m.Columns {
		if _, ok := row[col.Name]; !ok {
			if col.Missing() {
				return nil, m.Empty(col)
			}
			row[col.Name] = fill(col, t.now)
		}
	}
	if err := t.checkUnique(m, row, ""); err != nil {
		return nil, err
	}
	if err := t.checkRefs(m, row, nil); err != nil {
		return nil, err
	}
	t.n++
	row[store.InsertOrder] = t.n
	t.tables[coll] = append(t.tables[coll], row)
	return answer(m, row), nil
}

func (t *tx) Update(_ context.Context, coll, id string, set store.Row) (store.Row, error) {
	m, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	vals, err := values(m, set)
	if err != nil {
		return nil, err
	}
	if v, ok := vals["id"]; ok && v != id {
		return nil, fmt.Errorf("store: an update cannot change a row's id (%s)", coll)
	}
	rows := t.tables[coll]
	for i, r := range rows {
		if r["id"] != id {
			continue
		}
		next := clone(r)
		for k, v := range vals {
			next[k] = v
		}
		if len(vals) > 0 && m.HasUpdatedAt() {
			next["updated_at"] = t.now
		}
		if err := t.checkUnique(m, next, id); err != nil {
			return nil, err
		}
		if err := t.checkRefs(m, next, r); err != nil {
			return nil, err
		}
		rows[i] = next
		t.cascadeKey(m, r, next)
		return answer(m, next), nil
	}
	return nil, store.ErrNotFound
}

// cascadeKey changes the refs naming row by a column that changed.
func (t *tx) cascadeKey(m *store.Table, was, now store.Row) {
	for _, name := range t.d.order {
		u := t.d.model[name]
		for _, col := range u.Columns {
			if col.Ref == nil || col.Ref.To != m.Name {
				continue
			}
			old, nv := was[col.Ref.Column], now[col.Ref.Column]
			if old == nil || equal(old, nv) {
				continue
			}
			for _, r := range t.tables[name] {
				if r[col.Name] != nil && equal(r[col.Name], old) {
					r[col.Name] = nv
				}
			}
		}
	}
}

type rowRef struct {
	coll string
	id   any
}

func (t *tx) Delete(_ context.Context, coll, id string) error {
	m, err := t.table(coll)
	if err != nil {
		return err
	}
	var row store.Row
	for _, r := range t.tables[coll] {
		if r["id"] == id {
			row = r
		}
	}
	if row == nil {
		return store.ErrNotFound
	}
	// The rows the delete takes (cascades), the refs it empties, and the
	// refs that would refuse it, as Postgres's foreign keys do.
	gone := map[rowRef]bool{{coll, id}: true}
	type naming struct {
		coll, field string
		row         store.Row
	}
	var nulls, refusals []naming
	queue := []struct {
		m *store.Table
		r store.Row
	}{{m, row}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, name := range t.d.order {
			u := t.d.model[name]
			for _, col := range u.Columns {
				if col.Ref == nil || col.Ref.To != cur.m.Name {
					continue
				}
				v := cur.r[col.Ref.Column]
				if v == nil {
					continue
				}
				for _, r := range t.tables[name] {
					if r[col.Name] == nil || !equal(r[col.Name], v) {
						continue
					}
					switch col.Ref.OnDelete {
					case store.OnDeleteCascade:
						k := rowRef{name, r["id"]}
						if !gone[k] {
							gone[k] = true
							queue = append(queue, struct {
								m *store.Table
								r store.Row
							}{u, r})
						}
					case store.OnDeleteSetNull:
						nulls = append(nulls, naming{name, col.Name, r})
					default:
						refusals = append(refusals, naming{name, col.Name, r})
					}
				}
			}
		}
	}
	for _, n := range refusals {
		if !gone[rowRef{n.coll, n.row["id"]}] {
			return &store.RefusedError{Collection: n.coll, Field: n.field}
		}
	}
	for _, n := range nulls {
		if !gone[rowRef{n.coll, n.row["id"]}] {
			n.row[n.field] = nil
		}
	}
	for name := range t.tables {
		rows := t.tables[name]
		kept := rows[:0:0]
		for _, r := range rows {
			if !gone[rowRef{name, r["id"]}] {
				kept = append(kept, r)
			}
		}
		t.tables[name] = kept
	}
	return nil
}

// Lock does nothing more than check the collection: one transaction runs
// at a time.
func (t *tx) Lock(_ context.Context, coll string, _ []string) error {
	_, err := t.table(coll)
	return err
}

func (t *tx) NextSequence(_ context.Context, name string, start int64) (int64, error) {
	v, ok := t.seqs[name]
	if !ok {
		v = start - 1
	}
	v++
	t.seqs[name] = v
	return v, nil
}

func (t *tx) TryLock(context.Context, int64) (bool, error) { return true, nil }

// Holds says whether a row meets a filter, as the store reads it (store.go):
// a comparison of a nil field is false (ne too: nil is never "not v"), eq
// nil is "is null" and ne nil "is not null", in holds for nil where its
// values hold nil, and not inverts what it is given (two-valued: never
// SQL's unknown).
func Holds(f *filter.Filter, r store.Row) (bool, error) {
	if f == nil {
		return true, nil
	}
	switch f.Op {
	case filter.True:
		return true, nil
	case filter.False:
		return false, nil
	case filter.And:
		for _, a := range f.Args {
			ok, err := Holds(a, r)
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	case filter.Or:
		for _, a := range f.Args {
			ok, err := Holds(a, r)
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return false, nil
	case filter.Not:
		if len(f.Args) != 1 {
			return false, fmt.Errorf("mem: a not of %d parts", len(f.Args))
		}
		ok, err := Holds(f.Args[0], r)
		return !ok, err
	case filter.IsNull:
		return r[f.Field] == nil, nil
	case filter.In:
		for _, v := range f.Values {
			if equal(r[f.Field], v) {
				return true, nil
			}
		}
		return false, nil
	case filter.Eq:
		return equal(r[f.Field], f.Value), nil
	case filter.Ne:
		return r[f.Field] != nil && !equal(r[f.Field], f.Value), nil
	case filter.Lt, filter.Le, filter.Gt, filter.Ge:
		if r[f.Field] == nil || f.Value == nil {
			return false, nil
		}
		c := compare(r[f.Field], f.Value)
		switch f.Op {
		case filter.Lt:
			return c < 0, nil
		case filter.Le:
			return c <= 0, nil
		case filter.Gt:
			return c > 0, nil
		}
		return c >= 0, nil
	}
	return false, fmt.Errorf("mem: unknown filter op %q", f.Op)
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

func equal(a, b any) bool { return compare(a, b) == 0 && (a == nil) == (b == nil) }

func compare(a, b any) int {
	if x, ok := a.(int64); ok {
		if y, ok := b.(int64); ok {
			switch {
			case x < y:
				return -1
			case x > y:
				return 1
			}
			return 0
		}
	}
	if x, ok := num(a); ok {
		if y, ok := num(b); ok {
			switch {
			case x < y:
				return -1
			case x > y:
				return 1
			}
			return 0
		}
	}
	switch x := a.(type) {
	case time.Time:
		if y, ok := b.(time.Time); ok {
			return x.Compare(y)
		}
	case bool:
		if y, ok := b.(bool); ok {
			if x == y {
				return 0
			}
			if !x {
				return -1
			}
			return 1
		}
	case nil:
		if b == nil {
			return 0
		}
		return -1
	}
	if b == nil {
		return 1
	}
	return strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
}
