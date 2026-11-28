// Package mem is a store in memory, for tests: the same behaviour as
// Postgres for everything the engine asks of a store. One transaction at a
// time; a transaction that fails leaves nothing behind.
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
	unique map[string][]string // collection -> fields that are unique
	Clock  func() time.Time
}

// New is an empty store.
func New() *DB {
	return &DB{tables: map[string][]store.Row{}, seqs: map[string]int64{}, unique: map[string][]string{},
		Clock: func() time.Time { return time.Now().UTC() }}
}

// Migrate records the app's collections and their unique fields.
func (d *DB) Migrate(_ context.Context, app *spec.App) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range app.Collections {
		if _, ok := d.tables[c.Name]; !ok {
			d.tables[c.Name] = nil
		}
		var u []string
		for _, f := range c.Fields {
			if f.Unique || f.Type == spec.TypeSequence {
				u = append(u, f.Name)
			}
		}
		if len(c.Key) == 1 {
			u = append(u, c.Key[0])
		}
		d.unique[c.Name] = u
	}
	return nil
}

// Tx runs fn on a copy of the tables, kept when fn returns nil.
func (d *DB) Tx(ctx context.Context, fn func(store.Tx) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := &tx{d: d, tables: map[string][]store.Row{}, seqs: map[string]int64{}}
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
	d.tables, d.seqs = t.tables, t.seqs
	return nil
}

// Close does nothing.
func (d *DB) Close() {}

type tx struct {
	d      *DB
	tables map[string][]store.Row
	seqs   map[string]int64
}

func clone(r store.Row) store.Row {
	out := make(store.Row, len(r))
	for k, v := range r {
		out[k] = v
	}
	return out
}

func (t *tx) table(coll string) ([]store.Row, error) {
	rows, ok := t.tables[coll]
	if !ok {
		return nil, fmt.Errorf("mem: no collection %q", coll)
	}
	return rows, nil
}

func (t *tx) Now() time.Time { return t.d.Clock() }

func (t *tx) Get(_ context.Context, coll, id string) (store.Row, error) {
	rows, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r["id"] == id {
			return clone(r), nil
		}
	}
	return nil, store.ErrNotFound
}

func (t *tx) GetBy(_ context.Context, coll, field string, value any) (store.Row, error) {
	rows, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if equal(r[field], value) {
			return clone(r), nil
		}
	}
	return nil, store.ErrNotFound
}

func (t *tx) Find(_ context.Context, coll string, q store.Query) ([]store.Row, error) {
	rows, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	var out []store.Row
	for _, r := range rows {
		ok, err := Holds(q.Where, r)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, clone(r))
		}
	}
	order := append(append([]store.Order{}, q.Order...), store.Order{Field: "created_at"}, store.Order{Field: "id"})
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

func (t *tx) checkUnique(coll string, r store.Row, self string) error {
	for _, f := range t.d.unique[coll] {
		v, ok := r[f]
		if !ok || v == nil || v == "" {
			continue
		}
		for _, o := range t.tables[coll] {
			if o["id"] != self && equal(o[f], v) {
				return &store.UniqueError{Collection: coll, Field: f}
			}
		}
	}
	return nil
}

func (t *tx) Insert(_ context.Context, coll string, r store.Row) (store.Row, error) {
	if _, err := t.table(coll); err != nil {
		return nil, err
	}
	row := clone(r)
	if id, _ := row["id"].(string); id == "" {
		row["id"] = newID()
	}
	now := t.Now()
	if _, ok := row["created_at"]; !ok {
		row["created_at"] = now
	}
	if _, ok := row["updated_at"]; !ok {
		row["updated_at"] = now
	}
	if err := t.checkUnique(coll, row, ""); err != nil {
		return nil, err
	}
	t.tables[coll] = append(t.tables[coll], row)
	return clone(row), nil
}

func (t *tx) Update(_ context.Context, coll, id string, set store.Row) (store.Row, error) {
	rows, err := t.table(coll)
	if err != nil {
		return nil, err
	}
	for i, r := range rows {
		if r["id"] != id {
			continue
		}
		next := clone(r)
		for k, v := range set {
			next[k] = v
		}
		next["updated_at"] = t.Now()
		if err := t.checkUnique(coll, next, id); err != nil {
			return nil, err
		}
		rows[i] = next
		return clone(next), nil
	}
	return nil, store.ErrNotFound
}

func (t *tx) Delete(_ context.Context, coll, id string) error {
	rows, err := t.table(coll)
	if err != nil {
		return err
	}
	for i, r := range rows {
		if r["id"] == id {
			t.tables[coll] = append(rows[:i:i], rows[i+1:]...)
			return nil
		}
	}
	return store.ErrNotFound
}

func (t *tx) Lock(context.Context, string, []string) error { return nil }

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

// Holds says whether a row meets a filter, as Postgres would read it.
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
		return r[f.Field] != nil && equal(r[f.Field], f.Value), nil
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
