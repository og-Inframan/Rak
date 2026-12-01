// Package storetest is the suite every store passes: what store.go says a
// store does, checked the same way on store/mem and store/pg.
//
//	func TestStore(t *testing.T) { storetest.Run(t, func(t *testing.T) store.DB { … }) }
package storetest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// App is the suite's app: a collection of every kind of value (with a field
// named order, a word SQL keeps), refs of each on_delete, keys single and
// composite, a profile, a flow, a checkout's total, and rows to lock.
func App() *spec.App {
	lit := func(v any) *spec.Value { return &spec.Value{Literal: v} }
	return &spec.App{Name: "storetest", Collections: []*spec.Collection{
		{Name: "cats", Key: []string{"slug"}, Fields: []*spec.Field{
			{Name: "slug", Type: spec.TypeSlug},
			{Name: "name", Type: spec.TypeText},
		}},
		{Name: "parents", Fields: []*spec.Field{
			{Name: "name", Type: spec.TypeText, Unique: true},
		}},
		{Name: "things", Timestamps: true, Fields: []*spec.Field{
			{Name: "title", Type: spec.TypeText},
			{Name: "code", Type: spec.TypeText, Unique: true},
			{Name: "kind", Type: spec.TypeEnum, Values: []string{"a", "b"}},
			{Name: "count", Type: spec.TypeInt},
			{Name: "maybe", Type: spec.TypeInt, Optional: true},
			{Name: "price", Type: spec.TypeMoney},
			{Name: "mrp", Type: spec.TypeMoney, Optional: true},
			{Name: "on", Type: spec.TypeBool},
			{Name: "lit", Type: spec.TypeBool, Default: lit(true)},
			{Name: "opens", Type: spec.TypeTimeOfDay, Default: lit("07:00")},
			{Name: "at", Type: spec.TypeTimestamp},
			{Name: "order", Type: spec.TypeInt},
			{Name: "cat", Type: spec.TypeRef, To: "cats"},
			{Name: "parent", Type: spec.TypeRef, To: "parents", OnDelete: "set_null"},
			{Name: "number", Type: spec.TypeSequence, Prefix: "T-", Start: 1},
		},
			Flows:    []*spec.Flow{{Name: "status", Initial: spec.Value{Literal: "new"}}},
			Checkout: &spec.Checkout{Totals: []*spec.NamedExpr{{Name: "total", Expr: "0"}}},
		},
		{Name: "children", Fields: []*spec.Field{
			{Name: "parent", Type: spec.TypeRef, To: "parents", OnDelete: "cascade"},
			{Name: "label", Type: spec.TypeText},
		}},
		{Name: "holds", Fields: []*spec.Field{
			{Name: "parent", Type: spec.TypeRef, To: "parents"},
		}},
		{Name: "pairs", Key: []string{"a", "b"}, Fields: []*spec.Field{
			{Name: "a", Type: spec.TypeText},
			{Name: "b", Type: spec.TypeText},
		}},
		{Name: "people", ProfileOf: "users", Fields: []*spec.Field{
			{Name: "name", Type: spec.TypeText},
		}},
		{Name: "counters", Fields: []*spec.Field{
			{Name: "n", Type: spec.TypeInt},
		}},
		{Name: "musts", Fields: []*spec.Field{
			{Name: "name", Type: spec.TypeText, Required: true},
			{Name: "n", Type: spec.TypeInt, Required: true},
			{Name: "at", Type: spec.TypeTimestamp, Required: true},
			{Name: "cat", Type: spec.TypeRef, To: "cats", Required: true},
		}},
	}}
}

// Run runs the suite on the stores newDB makes: each a fresh, empty
// database, not yet migrated.
func Run(t *testing.T, newDB func(t *testing.T) store.DB) {
	s := &suite{newDB: newDB}
	for _, c := range []struct {
		name string
		fn   func(*testing.T)
	}{
		{"Migrate", s.migrate},
		{"Values", s.values},
		{"Defaults", s.defaults},
		{"Kinds", s.kinds},
		{"NotFound", s.notFound},
		{"Filters", s.filters},
		{"Order", s.order},
		{"InsertOrder", s.insertOrder},
		{"Required", s.required},
		{"Unique", s.unique},
		{"Refs", s.refs},
		{"Rollback", s.rollback},
		{"Sequences", s.sequences},
		{"Lock", s.lock},
		{"Now", s.now},
		{"TryLock", s.tryLock},
		{"MigrateChanges", s.migrateChanges},
		{"Sidhpura", s.sidhpura},
	} {
		t.Run(c.name, c.fn)
	}
}

type suite struct{ newDB func(t *testing.T) store.DB }

var bg = context.Background()

// open is a fresh store with the suite's app migrated.
func (s *suite) open(t *testing.T) store.DB {
	t.Helper()
	db := s.newDB(t)
	t.Cleanup(db.Close)
	if err := db.Migrate(bg, App()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return db
}

// in runs fn in a transaction, failing t if it fails.
func in(t *testing.T, db store.DB, fn func(tx store.Tx) error) {
	t.Helper()
	if err := db.Tx(bg, fn); err != nil {
		t.Fatalf("Tx: %v", err)
	}
}

func insert(t *testing.T, db store.DB, coll string, r store.Row) store.Row {
	t.Helper()
	var out store.Row
	in(t, db, func(tx store.Tx) error {
		var err error
		out, err = tx.Insert(bg, coll, r)
		return err
	})
	return out
}

func columnsOf(t *testing.T, coll string) []string {
	t.Helper()
	tables, err := store.Tables(App())
	if err != nil {
		t.Fatal(err)
	}
	for _, tb := range tables {
		if tb.Name == coll {
			var names []string
			for _, c := range tb.Columns {
				names = append(names, c.Name)
			}
			return names
		}
	}
	t.Fatalf("no table %s", coll)
	return nil
}

// same says got holds want's values, each of the type want gives (a time
// Equal and in UTC).
func same(t *testing.T, what string, got store.Row, want map[string]any) {
	t.Helper()
	for k, w := range want {
		g, ok := got[k]
		if !ok {
			t.Errorf("%s: no %s (has %v)", what, k, keys(got))
			continue
		}
		if !equalValue(g, w) {
			t.Errorf("%s: %s is %#v (%T), want %#v (%T)", what, k, g, g, w, w)
		}
	}
}

func equalValue(g, w any) bool {
	if wt, ok := w.(time.Time); ok {
		gt, ok := g.(time.Time)
		return ok && gt.Equal(wt) && gt.Location() == time.UTC
	}
	return reflect.DeepEqual(g, w)
}

// hasColumns says r has exactly coll's columns.
func hasColumns(t *testing.T, what string, r store.Row, coll string) {
	t.Helper()
	want := columnsOf(t, coll)
	sort.Strings(want)
	got := keys(r)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: columns %v, want %v", what, got, want)
	}
}

func keys(r store.Row) []string {
	var ks []string
	for k := range r {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func (s *suite) migrate(t *testing.T) {
	db := s.open(t)
	if err := db.Migrate(bg, App()); err != nil {
		t.Fatalf("Migrate again: %v", err)
	}
	insert(t, db, "things", store.Row{"title": "after two migrations"})
	if err := db.Migrate(bg, App()); err != nil {
		t.Fatalf("Migrate with rows: %v", err)
	}
	if err := db.Tx(bg, func(tx store.Tx) error {
		_, err := tx.Get(bg, "nothing", "x")
		return err
	}); err == nil {
		t.Errorf("a collection the app does not have: no error")
	}
}

func (s *suite) values(t *testing.T) {
	db := s.open(t)
	insert(t, db, "cats", store.Row{"slug": "drinks", "name": "Drinks"})
	parent := insert(t, db, "parents", store.Row{"name": "P"})
	ist := time.FixedZone("IST", 5*3600+1800)
	at := time.Date(2026, 11, 28, 10, 30, 0, 123456789, ist)
	full := map[string]any{
		"title": "Thums Up", "code": "TU-1", "kind": "a", "count": int64(3), "maybe": int64(7),
		"price": 40.5, "mrp": 42.0, "on": true, "lit": false, "opens": "09:00",
		"at": at.UTC().Truncate(time.Microsecond), "order": int64(-2), "cat": "drinks",
		"parent": parent["id"], "number": "T-1", "status": "packed", "total": 82.5,
	}
	r := insert(t, db, "things", store.Row{
		"title": "Thums Up", "code": "TU-1", "kind": "a", "count": int64(3), "maybe": int64(7),
		"price": 40.5, "mrp": 42.0, "on": true, "lit": false, "opens": "09:00", "at": at,
		"order": int64(-2), "cat": "drinks", "parent": parent["id"], "number": "T-1",
		"status": "packed", "total": 82.5,
	})
	hasColumns(t, "inserted", r, "things")
	same(t, "inserted", r, full)
	id, _ := r["id"].(string)
	if len(id) != 36 {
		t.Errorf("id %q is not a uuid", id)
	}
	in(t, db, func(tx store.Tx) error {
		got, err := tx.Get(bg, "things", id)
		if err != nil {
			return err
		}
		hasColumns(t, "read", got, "things")
		same(t, "read", got, full)
		same(t, "read", got, map[string]any{"created_at": r["created_at"], "updated_at": r["updated_at"]})
		return nil
	})
	// Every optional value emptied.
	empty := map[string]any{"title": nil, "kind": nil, "maybe": nil, "mrp": nil, "at": nil, "cat": nil,
		"parent": nil, "count": nil, "price": nil, "on": nil}
	in(t, db, func(tx store.Tx) error {
		set := store.Row{}
		for k, v := range empty {
			set[k] = v
		}
		got, err := tx.Update(bg, "things", id, set)
		if err != nil {
			return err
		}
		hasColumns(t, "emptied", got, "things")
		same(t, "emptied", got, empty)
		same(t, "emptied", got, map[string]any{"code": "TU-1", "order": int64(-2), "created_at": r["created_at"]})
		again, err := tx.Get(bg, "things", id)
		if err != nil {
			return err
		}
		same(t, "emptied, read", again, empty)
		return nil
	})
	in(t, db, func(tx store.Tx) error {
		if err := tx.Delete(bg, "things", id); err != nil {
			return err
		}
		if _, err := tx.Get(bg, "things", id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get after Delete: %v, want ErrNotFound", err)
		}
		return nil
	})
	in(t, db, func(tx store.Tx) error {
		if _, err := tx.Get(bg, "things", id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get after Delete committed: %v, want ErrNotFound", err)
		}
		return nil
	})
	// A row given an id keeps it.
	given := "0a5f7c2e-4b44-4c3b-9a7e-2f3c1d0e9b8a"
	r = insert(t, db, "things", store.Row{"id": given, "title": "given"})
	if r["id"] != given {
		t.Errorf("a given id: %v", r["id"])
	}
}

func (s *suite) defaults(t *testing.T) {
	db := s.open(t)
	in(t, db, func(tx store.Tx) error {
		now := tx.Now()
		r, err := tx.Insert(bg, "things", store.Row{})
		if err != nil {
			return err
		}
		hasColumns(t, "defaults", r, "things")
		same(t, "defaults", r, map[string]any{
			"title": "", "code": "", "kind": "", "count": int64(0), "maybe": nil, "price": 0.0, "mrp": nil,
			"on": false, "lit": true, "opens": "07:00", "at": nil, "order": int64(0), "cat": nil, "parent": nil,
			"number": "", "status": "new", "status_since": now, "total": 0.0,
			"created_at": now, "updated_at": now,
		})
		p, err := tx.Insert(bg, "people", store.Row{"name": "Asha"})
		if err != nil {
			return err
		}
		hasColumns(t, "profile", p, "people")
		same(t, "profile", p, map[string]any{"user": "", "name": "Asha", "created_at": now})
		if _, ok := p["updated_at"]; ok {
			t.Errorf("a collection without timestamps has updated_at")
		}
		return nil
	})
}

func (s *suite) kinds(t *testing.T) {
	db := s.open(t)
	insert(t, db, "cats", store.Row{"slug": "drinks"})
	ok := func(what string, set store.Row, want map[string]any) {
		t.Helper()
		r := insert(t, db, "things", set)
		same(t, what, r, want)
	}
	ok("an int given an int", store.Row{"count": 5}, map[string]any{"count": int64(5)})
	ok("an int given a whole float", store.Row{"count": 3.0}, map[string]any{"count": int64(3)})
	ok("money given an int", store.Row{"price": int64(40)}, map[string]any{"price": 40.0})
	ok("money 1.005", store.Row{"price": 1.005}, map[string]any{"price": 1.01})
	ok("money 2.675", store.Row{"price": 2.675}, map[string]any{"price": 2.68})
	ok("money -1.005", store.Row{"price": -1.005}, map[string]any{"price": -1.01})
	ok("money 0.1+0.2", store.Row{"price": 0.1 + 0.2}, map[string]any{"price": 0.3})
	ok("money 123.454", store.Row{"price": 123.454}, map[string]any{"price": 123.45})
	ok("money 9999999999.99", store.Row{"price": 9999999999.99}, map[string]any{"price": 9999999999.99})
	ok("a time in another zone", store.Row{"at": time.Date(2026, 1, 2, 3, 4, 5, 6789, time.FixedZone("x", -7*3600))},
		map[string]any{"at": time.Date(2026, 1, 2, 10, 4, 5, 6000, time.UTC)})
	ok("an empty ref", store.Row{"cat": ""}, map[string]any{"cat": nil})
	ok("an enum's empty value", store.Row{"kind": ""}, map[string]any{"kind": ""})
	ok("a ref by its key", store.Row{"cat": "drinks"}, map[string]any{"cat": "drinks"})
	ok("text in Hindi", store.Row{"title": "थम्स अप"}, map[string]any{"title": "थम्स अप"})
	ok("text with quotes", store.Row{"title": `it's "x" \n`}, map[string]any{"title": `it's "x" \n`})
	bad := func(what string, set store.Row) {
		t.Helper()
		var id string
		err := db.Tx(bg, func(tx store.Tx) error {
			r, err := tx.Insert(bg, "things", store.Row{"title": "before"})
			if err != nil {
				return err
			}
			id = r["id"].(string)
			if _, err := tx.Insert(bg, "things", set); err == nil {
				t.Errorf("%s: no error", what)
			}
			if _, err := tx.Update(bg, "things", id, set); err == nil {
				t.Errorf("%s (update): no error", what)
			}
			return errors.New("rolled back")
		})
		if err == nil || err.Error() != "rolled back" {
			t.Errorf("%s: the transaction: %v", what, err)
		}
	}
	bad("an int given a fraction", store.Row{"count": 3.5})
	bad("an int given text", store.Row{"count": "3"})
	bad("text given an int", store.Row{"title": 3})
	bad("a bool given text", store.Row{"on": "true"})
	bad("a time given text", store.Row{"at": "2026-01-02"})
	bad("money past numeric(12,2)", store.Row{"price": 1e10})
	bad("an enum value not listed", store.Row{"kind": "z"})
	bad("a column that is not there", store.Row{"colour": "red"})
	bad("text with a NUL", store.Row{"title": "a\x00b"})
	bad("created_at emptied", store.Row{"created_at": nil})
	in(t, db, func(tx store.Tx) error {
		r, err := tx.Insert(bg, "things", store.Row{})
		if err != nil {
			return err
		}
		if _, err := tx.Update(bg, "things", r["id"].(string), store.Row{"id": "another"}); err == nil {
			t.Errorf("an update of id: no error")
		}
		got, err := tx.Update(bg, "things", r["id"].(string), store.Row{"id": r["id"], "title": "same id"})
		if err != nil {
			t.Errorf("an update naming its own id: %v", err)
		} else if got["title"] != "same id" {
			t.Errorf("an update naming its own id: %v", got)
		}
		return nil
	})
}

func (s *suite) notFound(t *testing.T) {
	db := s.open(t)
	missing := "7d2b8c1a-0000-4000-8000-000000000000"
	in(t, db, func(tx store.Tx) error {
		if _, err := tx.Get(bg, "things", missing); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get: %v", err)
		}
		if _, err := tx.Update(bg, "things", missing, store.Row{"title": "x"}); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Update: %v", err)
		}
		if err := tx.Delete(bg, "things", missing); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Delete: %v", err)
		}
		if _, err := tx.GetBy(bg, "things", "code", "nope"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("GetBy: %v", err)
		}
		if _, err := tx.GetBy(bg, "things", "colour", "red"); err == nil || errors.Is(err, store.ErrNotFound) {
			t.Errorf("GetBy a column that is not there: %v", err)
		}
		// The transaction goes on after each.
		_, err := tx.Insert(bg, "things", store.Row{"code": "after"})
		return err
	})
	in(t, db, func(tx store.Tx) error {
		t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		for i, title := range []string{"second", "first", "third"} {
			at := t0.Add(time.Duration([]int{2, 1, 3}[i]) * time.Hour)
			if _, err := tx.Insert(bg, "things", store.Row{"title": "same", "code": title, "created_at": at}); err != nil {
				return err
			}
		}
		r, err := tx.GetBy(bg, "things", "title", "same")
		if err != nil {
			return err
		}
		if r["code"] != "first" {
			t.Errorf("GetBy: the first by created_at is %v", r["code"])
		}
		r, err = tx.GetBy(bg, "things", "code", "after")
		if err != nil {
			return err
		}
		if r["code"] != "after" {
			t.Errorf("GetBy code: %v", r)
		}
		return nil
	})
}

// fixture is five things, made a second apart, named r1…r5 by their code.
func fixture(t *testing.T, db store.DB) (map[string]string, time.Time) {
	t.Helper()
	insert(t, db, "cats", store.Row{"slug": "drinks"})
	insert(t, db, "cats", store.Row{"slug": "snacks"})
	t0 := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }
	rows := []store.Row{
		{"code": "r1", "title": "apple", "count": 1, "maybe": 10, "price": 10.5, "on": true, "at": at(0), "kind": "a", "cat": "drinks"},
		{"code": "r2", "title": "Banana", "count": 2, "maybe": nil, "price": 20, "on": false, "at": at(1), "kind": "b", "cat": nil},
		{"code": "r3", "title": "cherry", "count": 3, "maybe": 30, "price": 0, "on": true, "at": nil, "kind": "", "cat": "snacks"},
		{"code": "r4", "title": "", "count": 2, "maybe": nil, "price": 5.25, "on": false, "at": at(2), "kind": "a", "cat": "drinks"},
		{"code": "r5", "title": nil, "count": 0, "maybe": nil, "price": 0, "on": nil, "at": nil, "kind": nil, "cat": nil, "status": nil},
	}
	ids := map[string]string{}
	in(t, db, func(tx store.Tx) error {
		for i, r := range rows {
			r["created_at"] = t0.Add(time.Duration(i) * time.Second)
			got, err := tx.Insert(bg, "things", r)
			if err != nil {
				return err
			}
			ids[got["code"].(string)] = got["id"].(string)
		}
		return nil
	})
	return ids, t0
}

func codes(rows []store.Row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, fmt.Sprint(r["code"]))
	}
	return out
}

func (s *suite) filters(t *testing.T) {
	db := s.open(t)
	ids, t0 := fixture(t, db)
	at := func(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }
	eq, ne := filter.EqOf, func(f string, v any) *filter.Filter { return &filter.Filter{Op: filter.Ne, Field: f, Value: v} }
	op := func(o, f string, v any) *filter.Filter { return &filter.Filter{Op: o, Field: f, Value: v} }
	not := func(f *filter.Filter) *filter.Filter {
		return &filter.Filter{Op: filter.Not, Args: []*filter.Filter{f}}
	}
	isNull := func(f string) *filter.Filter { return &filter.Filter{Op: filter.IsNull, Field: f} }
	inOf := func(f string, vs ...any) *filter.Filter { return &filter.Filter{Op: filter.In, Field: f, Values: vs} }
	and := func(fs ...*filter.Filter) *filter.Filter { return &filter.Filter{Op: filter.And, Args: fs} }
	or := func(fs ...*filter.Filter) *filter.Filter { return &filter.Filter{Op: filter.Or, Args: fs} }
	all := "r1 r2 r3 r4 r5"
	cases := []struct {
		name string
		f    *filter.Filter
		want string
	}{
		{"nil", nil, all},
		{"true", filter.All(), all},
		{"false", filter.None(), ""},
		{"text eq", eq("title", "apple"), "r1"},
		{"text eq nil is null", eq("title", nil), "r5"},
		{"text eq empty", eq("title", ""), "r4"},
		{"text ne: nil is not ne", ne("title", "apple"), "r2 r3 r4"},
		{"not text ne holds for nil", not(ne("title", "apple")), "r1 r5"},
		{"text isnull or ne, as expr writes != on a nullable column", or(isNull("title"), ne("title", "apple")), "r2 r3 r4 r5"},
		{"text ne empty: not empty", ne("title", ""), "r1 r2 r3"},
		{"text empty: isnull or eq empty", or(isNull("title"), eq("title", "")), "r4 r5"},
		{"not empty", not(or(isNull("title"), eq("title", ""))), "r1 r2 r3"},
		{"text ne nil is not null", ne("title", nil), "r1 r2 r3 r4"},
		{"text lt, by bytes", op(filter.Lt, "title", "b"), "r1 r2 r4"},
		{"text gt, by bytes", op(filter.Gt, "title", "Banana"), "r1 r3"},
		{"text le", op(filter.Le, "title", "apple"), "r1 r2 r4"},
		{"text ge", op(filter.Ge, "title", "apple"), "r1 r3"},
		{"not text lt holds for nil", not(op(filter.Lt, "title", "b")), "r3 r5"},
		{"lt nil is false", op(filter.Lt, "title", nil), ""},
		{"not lt nil is true", not(op(filter.Lt, "title", nil)), all},
		{"int eq", eq("count", int64(2)), "r2 r4"},
		{"int eq an int", eq("count", 2), "r2 r4"},
		{"int eq a whole float", eq("count", 2.0), "r2 r4"},
		{"int lt a fraction", op(filter.Lt, "count", 2.5), "r1 r2 r4 r5"},
		{"int ge", op(filter.Ge, "count", int64(2)), "r2 r3 r4"},
		{"optional int gt", op(filter.Gt, "maybe", int64(15)), "r3"},
		{"not optional int gt", not(op(filter.Gt, "maybe", int64(15))), "r1 r2 r4 r5"},
		{"isnull", isNull("maybe"), "r2 r4 r5"},
		{"not isnull", not(isNull("maybe")), "r1 r3"},
		{"money le", op(filter.Le, "price", 10.5), "r1 r3 r4 r5"},
		{"money ge an int", op(filter.Ge, "price", int64(10)), "r1 r2"},
		{"money eq", eq("price", 5.25), "r4"},
		{"money gt zero", op(filter.Gt, "price", 0), "r1 r2 r4"},
		{"bool eq", eq("on", true), "r1 r3"},
		{"bool ne", ne("on", true), "r2 r4"},
		{"not bool ne", not(ne("on", true)), "r1 r3 r5"},
		{"not bool eq", not(eq("on", true)), "r2 r4 r5"},
		{"bool lt: false is less", op(filter.Lt, "on", true), "r2 r4"},
		{"time ge", op(filter.Ge, "at", at(1)), "r2 r4"},
		{"time lt", op(filter.Lt, "at", at(1)), "r1"},
		{"not time lt", not(op(filter.Lt, "at", at(1))), "r2 r3 r4 r5"},
		{"time eq nil", eq("at", nil), "r3 r5"},
		{"time in another zone", eq("at", at(1).In(time.FixedZone("x", 3600))), "r2"},
		{"in", inOf("kind", "a"), "r1 r4"},
		{"in with nil", inOf("kind", "a", nil), "r1 r4 r5"},
		{"not in", not(inOf("kind", "a")), "r2 r3 r5"},
		{"not in with nil", not(inOf("kind", "a", nil)), "r2 r3"},
		{"in nothing", inOf("kind"), ""},
		{"not in nothing", not(inOf("kind")), all},
		{"in nil alone", inOf("kind", nil), "r5"},
		{"not in nil alone", not(inOf("kind", nil)), "r1 r2 r3 r4"},
		{"in ints", inOf("count", 1, int64(3)), "r1 r3"},
		{"and", and(eq("on", true), op(filter.Gt, "count", int64(1))), "r3"},
		{"or", or(eq("title", "apple"), eq("title", "cherry")), "r1 r3"},
		{"not and", not(and(eq("on", true), op(filter.Gt, "count", int64(1)))), "r1 r2 r4 r5"},
		{"not or", not(or(eq("title", "apple"), eq("title", "cherry"))), "r2 r4 r5"},
		{"and of none", and(), all},
		{"or of none", or(), ""},
		{"not not", not(not(eq("title", "apple"))), "r1"},
		{"not of or with nil compare", not(or(op(filter.Gt, "maybe", int64(5)), isNull("at"))), "r2 r4"},
		{"ref eq", eq("cat", "drinks"), "r1 r4"},
		{"ref ne", ne("cat", "drinks"), "r3"},
		{"not ref eq", not(eq("cat", "drinks")), "r2 r3 r5"},
		{"ref eq empty is null", eq("cat", ""), "r2 r5"},
		{"id eq", eq("id", ids["r3"]), "r3"},
		{"created_at", op(filter.Ge, "created_at", t0.Add(3*time.Second)), "r4 r5"},
		{"updated_at", op(filter.Le, "updated_at", time.Now().Add(time.Hour)), all},
		{"a flow", eq("status", "new"), "r1 r2 r3 r4"},
		{"not a flow in", not(inOf("status", "delivered", "cancelled")), all},
		{"a flow in", inOf("status", "new", "cancelled"), "r1 r2 r3 r4"},
		{"not a flow in, holding a row's state", not(inOf("status", "new")), "r5"},
		{"a flow ne: a nil state is stored as \"\"", ne("status", "delivered"), all},
		{"a flow's empty state", eq("status", ""), "r5"},
		{"not int eq holds for nil", not(eq("maybe", int64(10))), "r2 r3 r4 r5"},
		{"int ne: nil is not ne", ne("maybe", int64(10)), "r3"},
		{"money ne", ne("price", 0), "r1 r2 r4"},
		{"time ne", ne("at", at(1)), "r1 r4"},
		{"not time ne", not(ne("at", at(1))), "r2 r3 r5"},
		{"a total", eq("total", 0), all},
	}
	in(t, db, func(tx store.Tx) error {
		for _, c := range cases {
			rows, err := tx.Find(bg, "things", store.Query{Where: c.f})
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
				continue
			}
			got := codes(rows)
			sort.Strings(got)
			if strings.Join(got, " ") != c.want {
				t.Errorf("%s: %v, want %s", c.name, got, c.want)
			}
			n, err := tx.Count(bg, "things", c.f)
			if err != nil {
				t.Errorf("%s: Count: %v", c.name, err)
			} else if int(n) != len(rows) {
				t.Errorf("%s: Count %d, Find %d", c.name, n, len(rows))
			}
		}
		return nil
	})
	for _, c := range []struct {
		name string
		f    *filter.Filter
	}{
		{"a column that is not there", eq("colour", "red")},
		{"an int compared with text", eq("count", "2")},
		{"text compared with an int", eq("title", 2)},
		{"a bool compared with text", eq("on", "true")},
		{"a time compared with text", op(filter.Ge, "at", "2026-01-01")},
		{"an op the filter package does not have", &filter.Filter{Op: "like", Field: "title", Value: "a%"}},
		{"a not of two", &filter.Filter{Op: filter.Not, Args: []*filter.Filter{filter.All(), filter.All()}}},
	} {
		err := db.Tx(bg, func(tx store.Tx) error {
			_, err := tx.Find(bg, "things", store.Query{Where: c.f})
			return err
		})
		if err == nil {
			t.Errorf("%s: no error", c.name)
		}
	}
}

func (s *suite) order(t *testing.T) {
	db := s.open(t)
	fixture(t, db)
	cases := []struct {
		name string
		q    store.Query
		want string
	}{
		{"no order: created_at, id", store.Query{}, "r1 r2 r3 r4 r5"},
		{"text: nil first, then by bytes", store.Query{Order: []store.Order{{Field: "title"}}}, "r5 r4 r2 r1 r3"},
		{"text desc: nil last", store.Query{Order: []store.Order{{Field: "title", Desc: true}}}, "r3 r1 r2 r4 r5"},
		{"optional int: nil first, ties by created_at", store.Query{Order: []store.Order{{Field: "maybe"}}}, "r2 r4 r5 r1 r3"},
		{"optional int desc", store.Query{Order: []store.Order{{Field: "maybe", Desc: true}}}, "r3 r1 r2 r4 r5"},
		{"two keys", store.Query{Order: []store.Order{{Field: "count"}, {Field: "title", Desc: true}}}, "r5 r1 r2 r4 r3"},
		{"money", store.Query{Order: []store.Order{{Field: "price", Desc: true}}}, "r2 r1 r4 r3 r5"},
		{"bool: nil, false, true", store.Query{Order: []store.Order{{Field: "on"}}}, "r5 r2 r4 r1 r3"},
		{"time", store.Query{Order: []store.Order{{Field: "at", Desc: true}}}, "r4 r2 r1 r3 r5"},
		{"created_at desc", store.Query{Order: []store.Order{{Field: "created_at", Desc: true}}}, "r5 r4 r3 r2 r1"},
		{"limit", store.Query{Order: []store.Order{{Field: "count"}}, Limit: 2}, "r5 r1"},
		{"offset", store.Query{Order: []store.Order{{Field: "count"}}, Offset: 3}, "r4 r3"},
		{"limit and offset", store.Query{Order: []store.Order{{Field: "count"}}, Limit: 2, Offset: 1}, "r1 r2"},
		{"offset past the end", store.Query{Offset: 9}, ""},
		{"a filter, an order, a limit", store.Query{Where: filter.EqOf("on", false), Order: []store.Order{{Field: "price"}}, Limit: 1}, "r4"},
	}
	in(t, db, func(tx store.Tx) error {
		for _, c := range cases {
			rows, err := tx.Find(bg, "things", c.q)
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
				continue
			}
			if got := strings.Join(codes(rows), " "); got != c.want {
				t.Errorf("%s: %s, want %s", c.name, got, c.want)
			}
		}
		if _, err := tx.Find(bg, "things", store.Query{Order: []store.Order{{Field: "colour"}}}); err == nil {
			t.Errorf("an order by a column that is not there: no error")
		}
		return nil
	})
}

// A required field and a flow's state are never nil: a text one stores nil
// as "", any other refuses it (expr reads them as never NULL).
func (s *suite) required(t *testing.T) {
	db := s.open(t)
	insert(t, db, "cats", store.Row{"slug": "drinks"})
	at := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	in(t, db, func(tx store.Tx) error {
		for _, r := range []store.Row{{}, {"at": at}, {"cat": "drinks"}} {
			if _, err := tx.Insert(bg, "musts", r); err == nil || !strings.Contains(err.Error(), "cannot be empty") {
				t.Errorf("an insert without a required timestamp or ref %v: %v", r, err)
			}
		}
		r, err := tx.Insert(bg, "musts", store.Row{"at": at, "cat": "drinks"})
		if err != nil {
			return err
		}
		same(t, "required, with their defaults", r, map[string]any{"name": "", "n": int64(0), "at": at, "cat": "drinks"})
		r, err = tx.Insert(bg, "musts", store.Row{"at": at, "cat": "drinks", "name": nil})
		if err != nil {
			return err
		}
		same(t, "a required text given nil", r, map[string]any{"name": ""})
		id := r["id"].(string)
		for _, set := range []store.Row{{"n": nil}, {"at": nil}, {"cat": nil}, {"cat": ""}} {
			if _, err := tx.Update(bg, "musts", id, set); err == nil {
				t.Errorf("a required field emptied %v: no error", set)
			}
		}
		u, err := tx.Update(bg, "musts", id, store.Row{"name": nil})
		if err != nil {
			return err
		}
		same(t, "a required text emptied", u, map[string]any{"name": ""})
		th, err := tx.Insert(bg, "things", store.Row{"status": nil})
		if err != nil {
			return err
		}
		same(t, "a flow's state given nil", th, map[string]any{"status": ""})
		th, err = tx.Update(bg, "things", th["id"].(string), store.Row{"status": nil})
		if err != nil {
			return err
		}
		same(t, "a flow's state emptied", th, map[string]any{"status": ""})
		return nil
	})
	bad := &spec.App{Name: "bad", Collections: []*spec.Collection{
		{Name: "a", Fields: []*spec.Field{{Name: "x", Type: spec.TypeText}}},
		{Name: "b", Fields: []*spec.Field{{Name: "a", Type: spec.TypeRef, To: "a", Required: true, OnDelete: "set_null"}}},
	}}
	if _, err := store.Tables(bad); err == nil {
		t.Errorf("a required ref that a delete would empty: no error")
	}
}

// Rows inserted in one transaction share created_at: they come back in the
// order they were inserted, with no order and within an order's ties, and
// the store's own column for it is never answered.
func (s *suite) insertOrder(t *testing.T) {
	db := s.open(t)
	insert(t, db, "things", store.Row{"code": "before", "count": 1})
	codes1 := []string{"l1", "l2", "l3", "l4", "l5", "l6", "l7", "l8"}
	in(t, db, func(tx store.Tx) error {
		for i, c := range codes1 {
			if _, err := tx.Insert(bg, "things", store.Row{"code": c, "count": i % 3}); err != nil {
				return err
			}
		}
		return nil
	})
	insert(t, db, "things", store.Row{"code": "after", "count": 1})
	cases := []struct {
		name string
		q    store.Query
		want string
	}{
		{"no order", store.Query{}, "before l1 l2 l3 l4 l5 l6 l7 l8 after"},
		{"an order that ties", store.Query{Order: []store.Order{{Field: "count"}}}, "l1 l4 l7 before l2 l5 l8 after l3 l6"},
		{"an order that ties, descending", store.Query{Order: []store.Order{{Field: "count", Desc: true}}}, "l3 l6 before l2 l5 l8 after l1 l4 l7"},
		{"a filter", store.Query{Where: filter.EqOf("count", 0)}, "l1 l4 l7"},
		{"a page", store.Query{Limit: 3, Offset: 2}, "l2 l3 l4"},
	}
	check := func(when string) {
		in(t, db, func(tx store.Tx) error {
			for _, c := range cases {
				rows, err := tx.Find(bg, "things", c.q)
				if err != nil {
					t.Errorf("%s, %s: %v", when, c.name, err)
					continue
				}
				if got := strings.Join(codes(rows), " "); got != c.want {
					t.Errorf("%s, %s: %s, want %s", when, c.name, got, c.want)
				}
				for _, r := range rows {
					if _, ok := r[store.InsertOrder]; ok {
						t.Errorf("%s: the insertion order is answered as a field", c.name)
						break
					}
				}
			}
			r, err := tx.GetBy(bg, "things", "count", 2)
			if err != nil {
				return err
			}
			if r["code"] != "l3" {
				t.Errorf("%s: GetBy, among rows of one transaction: %v, want the first inserted, l3", when, r["code"])
			}
			return nil
		})
	}
	check("inserted")
	// An update keeps a row's place.
	in(t, db, func(tx store.Tx) error {
		r, err := tx.GetBy(bg, "things", "code", "l1")
		if err != nil {
			return err
		}
		_, err = tx.Update(bg, "things", r["id"].(string), store.Row{"title": "changed"})
		return err
	})
	check("updated")
	in(t, db, func(tx store.Tx) error {
		for _, bad := range []store.Query{
			{Where: filter.EqOf(store.InsertOrder, 1)},
			{Order: []store.Order{{Field: store.InsertOrder}}},
		} {
			if _, err := tx.Find(bg, "things", bad); err == nil {
				t.Errorf("a read by the insertion order: no error")
			}
		}
		if _, err := tx.Insert(bg, "things", store.Row{store.InsertOrder: int64(1)}); err == nil {
			t.Errorf("an insert of the insertion order: no error")
		}
		return nil
	})
	clash := &spec.App{Name: "x", Collections: []*spec.Collection{{Name: "a", Fields: []*spec.Field{{Name: store.InsertOrder, Type: spec.TypeInt}}}}}
	if _, err := store.Tables(clash); err == nil {
		t.Errorf("a field named %s: no error", store.InsertOrder)
	}
}

func uniqueErr(t *testing.T, what string, err error, coll, field string) {
	t.Helper()
	var ue *store.UniqueError
	if !errors.As(err, &ue) || !errors.Is(err, store.ErrUnique) {
		t.Errorf("%s: %v, want a UniqueError", what, err)
		return
	}
	if ue.Collection != coll || ue.Field != field {
		t.Errorf("%s: %s.%s taken, want %s.%s", what, ue.Collection, ue.Field, coll, field)
	}
}

func (s *suite) unique(t *testing.T) {
	db := s.open(t)
	insert(t, db, "things", store.Row{"code": "x"})
	in(t, db, func(tx store.Tx) error {
		_, err := tx.Insert(bg, "things", store.Row{"code": "x"})
		uniqueErr(t, "a unique field", err, "things", "code")
		// The transaction goes on, and keeps what it does after.
		_, err = tx.Insert(bg, "things", store.Row{"code": "y"})
		return err
	})
	in(t, db, func(tx store.Tx) error {
		n, err := tx.Count(bg, "things", filter.OrOf(filter.EqOf("code", "x"), filter.EqOf("code", "y")))
		if err != nil {
			return err
		}
		if n != 2 {
			t.Errorf("after a unique refusal: %d rows, want 2", n)
		}
		for _, v := range []any{"", "", nil, nil} {
			if _, err := tx.Insert(bg, "things", store.Row{"code": v}); err != nil {
				t.Errorf("empty values clash: %v", err)
			}
		}
		y, err := tx.GetBy(bg, "things", "code", "y")
		if err != nil {
			return err
		}
		_, err = tx.Update(bg, "things", y["id"].(string), store.Row{"code": "x"})
		uniqueErr(t, "an update to a taken value", err, "things", "code")
		if _, err := tx.Update(bg, "things", y["id"].(string), store.Row{"code": "y", "title": "its own"}); err != nil {
			t.Errorf("an update to its own value: %v", err)
		}
		_, err = tx.Insert(bg, "things", store.Row{"id": y["id"]})
		uniqueErr(t, "an id taken", err, "things", "id")
		_, err = tx.Insert(bg, "things", store.Row{"number": "T-1"})
		if err != nil {
			return err
		}
		_, err = tx.Insert(bg, "things", store.Row{"number": "T-1"})
		uniqueErr(t, "a sequence", err, "things", "number")

		if _, err := tx.Insert(bg, "cats", store.Row{"slug": "drinks"}); err != nil {
			return err
		}
		_, err = tx.Insert(bg, "cats", store.Row{"slug": "drinks"})
		uniqueErr(t, "a key", err, "cats", "slug")
		if _, err := tx.Insert(bg, "cats", store.Row{"slug": ""}); err != nil {
			return err
		}
		_, err = tx.Insert(bg, "cats", store.Row{"slug": ""})
		uniqueErr(t, "a key's empty value", err, "cats", "slug")

		if _, err := tx.Insert(bg, "pairs", store.Row{"a": "1", "b": "1"}); err != nil {
			return err
		}
		if _, err := tx.Insert(bg, "pairs", store.Row{"a": "1", "b": "2"}); err != nil {
			t.Errorf("a composite key, one part apart: %v", err)
		}
		_, err = tx.Insert(bg, "pairs", store.Row{"a": "1", "b": "1"})
		uniqueErr(t, "a composite key", err, "pairs", "a,b")
		for i := 0; i < 2; i++ {
			if _, err := tx.Insert(bg, "pairs", store.Row{"a": "1", "b": nil}); err != nil {
				t.Errorf("a composite key with a nil part: %v", err)
			}
		}
		if _, err := tx.Insert(bg, "pairs", store.Row{"a": "2"}); err != nil {
			return err
		}
		_, err = tx.Insert(bg, "pairs", store.Row{"a": "2"})
		uniqueErr(t, "a composite key's empty part", err, "pairs", "a,b")

		if _, err := tx.Insert(bg, "people", store.Row{"user": "u1"}); err != nil {
			return err
		}
		_, err = tx.Insert(bg, "people", store.Row{"user": "u1"})
		uniqueErr(t, "a profile's user", err, "people", "user")
		return nil
	})
}

func refusedErr(t *testing.T, what string, err error, coll, field string) {
	t.Helper()
	var re *store.RefusedError
	if !errors.As(err, &re) || !errors.Is(err, store.ErrRefused) {
		t.Errorf("%s: %v, want a RefusedError", what, err)
		return
	}
	if re.Collection != coll || re.Field != field {
		t.Errorf("%s: refused by %s.%s, want %s.%s", what, re.Collection, re.Field, coll, field)
	}
}

func (s *suite) refs(t *testing.T) {
	db := s.open(t)
	insert(t, db, "cats", store.Row{"slug": "drinks"})
	p := insert(t, db, "parents", store.Row{"name": "P"})["id"].(string)
	p2 := insert(t, db, "parents", store.Row{"name": "P2"})["id"].(string)
	var thing string
	in(t, db, func(tx store.Tx) error {
		_, err := tx.Insert(bg, "things", store.Row{"cat": "nope"})
		refusedErr(t, "a ref to a key that is not there", err, "things", "cat")
		_, err = tx.Insert(bg, "things", store.Row{"parent": "7d2b8c1a-0000-4000-8000-000000000000"})
		refusedErr(t, "a ref to an id that is not there", err, "things", "parent")
		r, err := tx.Insert(bg, "things", store.Row{"cat": "drinks", "parent": p})
		if err != nil {
			return err
		}
		thing = r["id"].(string)
		_, err = tx.Update(bg, "things", thing, store.Row{"cat": "nope"})
		refusedErr(t, "an update to a ref that is not there", err, "things", "cat")
		for _, l := range []string{"one", "two"} {
			if _, err := tx.Insert(bg, "children", store.Row{"parent": p, "label": l}); err != nil {
				return err
			}
		}
		if _, err := tx.Insert(bg, "children", store.Row{"parent": p2, "label": "other"}); err != nil {
			return err
		}
		_, err = tx.Insert(bg, "holds", store.Row{"parent": p2})
		return err
	})
	in(t, db, func(tx store.Tx) error {
		r, err := tx.Get(bg, "things", thing)
		if err != nil {
			return err
		}
		if r["cat"] != "drinks" {
			t.Errorf("after a refused update: cat %v", r["cat"])
		}
		if err := tx.Delete(bg, "parents", p); err != nil {
			return fmt.Errorf("a delete that cascades and empties: %w", err)
		}
		n, err := tx.Count(bg, "children", filter.EqOf("parent", p))
		if err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("cascade: %d children left", n)
		}
		r, err = tx.Get(bg, "things", thing)
		if err != nil {
			return err
		}
		if r["parent"] != nil {
			t.Errorf("set_null: parent %v", r["parent"])
		}
		err = tx.Delete(bg, "parents", p2)
		refusedErr(t, "a delete a ref refuses", err, "holds", "parent")
		// Refused, it left nothing changed, and the transaction goes on.
		if _, err := tx.Get(bg, "parents", p2); err != nil {
			t.Errorf("after a refused delete: %v", err)
		}
		if n, _ := tx.Count(bg, "children", filter.EqOf("parent", p2)); n != 1 {
			t.Errorf("after a refused delete: %d children of P2, want 1", n)
		}
		// A key changed: the refs naming it follow.
		c, err := tx.GetBy(bg, "cats", "slug", "drinks")
		if err != nil {
			return err
		}
		if _, err := tx.Update(bg, "cats", c["id"].(string), store.Row{"slug": "beverages"}); err != nil {
			return fmt.Errorf("a key changed: %w", err)
		}
		r, err = tx.Get(bg, "things", thing)
		if err != nil {
			return err
		}
		if r["cat"] != "beverages" {
			t.Errorf("a key changed: the ref is %v", r["cat"])
		}
		return nil
	})
	in(t, db, func(tx store.Tx) error {
		if _, err := tx.Get(bg, "parents", p); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a deleted parent: %v", err)
		}
		hs, err := tx.Find(bg, "holds", store.Query{})
		if err != nil {
			return err
		}
		for _, h := range hs {
			if err := tx.Delete(bg, "holds", h["id"].(string)); err != nil {
				return err
			}
		}
		if err := tx.Delete(bg, "parents", p2); err != nil {
			t.Errorf("a delete no ref refuses: %v", err)
		}
		return nil
	})
}

func (s *suite) rollback(t *testing.T) {
	db := s.open(t)
	stop := errors.New("stop")
	err := db.Tx(bg, func(tx store.Tx) error {
		if _, err := tx.Insert(bg, "things", store.Row{"code": "gone"}); err != nil {
			return err
		}
		if _, err := tx.NextSequence(bg, "orders", 1001); err != nil {
			return err
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("Tx: %v, want the error fn returned", err)
	}
	in(t, db, func(tx store.Tx) error {
		if _, err := tx.GetBy(bg, "things", "code", "gone"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a row of a rolled back transaction: %v", err)
		}
		n, err := tx.NextSequence(bg, "orders", 1001)
		if err != nil {
			return err
		}
		if n != 1001 {
			t.Errorf("a sequence moved in a rolled back transaction: %d", n)
		}
		return nil
	})
	// A failed write and then an error: still nothing.
	err = db.Tx(bg, func(tx store.Tx) error {
		if _, err := tx.Insert(bg, "things", store.Row{"code": "kept?"}); err != nil {
			return err
		}
		_, err := tx.Insert(bg, "things", store.Row{"cat": "nope"})
		return err
	})
	if !errors.Is(err, store.ErrRefused) {
		t.Errorf("Tx: %v, want ErrRefused", err)
	}
	in(t, db, func(tx store.Tx) error {
		if _, err := tx.GetBy(bg, "things", "code", "kept?"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a row of a transaction that failed: %v", err)
		}
		return nil
	})
}

func (s *suite) sequences(t *testing.T) {
	db := s.open(t)
	next := func(tx store.Tx, name string, start int64) int64 {
		n, err := tx.NextSequence(bg, name, start)
		if err != nil {
			t.Fatalf("NextSequence: %v", err)
		}
		return n
	}
	in(t, db, func(tx store.Tx) error {
		if a, b := next(tx, "orders.order_code", 1001), next(tx, "orders.order_code", 1001); a != 1001 || b != 1002 {
			t.Errorf("1001, 1002: %d, %d", a, b)
		}
		if n := next(tx, "other", 1); n != 1 {
			t.Errorf("another sequence: %d", n)
		}
		return nil
	})
	in(t, db, func(tx store.Tx) error {
		if n := next(tx, "orders.order_code", 1001); n != 1003 {
			t.Errorf("the next transaction: %d", n)
		}
		if n := next(tx, "other", 500); n != 2 {
			t.Errorf("a start once begun is not read: %d", n)
		}
		if n := next(tx, "from zero", 0); n != 0 {
			t.Errorf("from 0: %d", n)
		}
		return nil
	})
}

func (s *suite) lock(t *testing.T) {
	db := s.open(t)
	id := insert(t, db, "counters", store.Row{"n": 0})["id"].(string)
	other := insert(t, db, "counters", store.Row{"n": 0})["id"].(string)
	var inside, most atomic.Int32
	var mu sync.Mutex
	var firstDone, secondLocked time.Time
	run := func(first bool) error {
		return db.Tx(bg, func(tx store.Tx) error {
			// Given in either order; locked in id order.
			ids := []string{id, other}
			if !first {
				ids = []string{other, id}
			}
			if err := tx.Lock(bg, "counters", ids); err != nil {
				return err
			}
			if !first {
				mu.Lock()
				secondLocked = time.Now()
				mu.Unlock()
			}
			if v := inside.Add(1); v > most.Load() {
				most.Store(v)
			}
			defer inside.Add(-1)
			r, err := tx.Get(bg, "counters", id)
			if err != nil {
				return err
			}
			if first {
				time.Sleep(300 * time.Millisecond)
			}
			n, ok := r["n"].(int64)
			if !ok {
				return fmt.Errorf("n is %T, want int64", r["n"])
			}
			if _, err := tx.Update(bg, "counters", id, store.Row{"n": n + 1}); err != nil {
				return err
			}
			if first {
				mu.Lock()
				firstDone = time.Now()
				mu.Unlock()
			}
			return nil
		})
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = run(true) }()
	time.Sleep(50 * time.Millisecond)
	go func() { defer wg.Done(); errs[1] = run(false) }()
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("transaction %d: %v", i, err)
		}
	}
	if most.Load() != 1 {
		t.Errorf("two transactions held the lock at once")
	}
	if secondLocked.Before(firstDone) {
		t.Errorf("the second took the lock before the first was done")
	}
	in(t, db, func(tx store.Tx) error {
		r, err := tx.Get(bg, "counters", id)
		if err != nil {
			return err
		}
		if r["n"] != int64(2) {
			t.Errorf("n is %v, want 2: an update was lost", r["n"])
		}
		if err := tx.Lock(bg, "counters", nil); err != nil {
			t.Errorf("Lock of none: %v", err)
		}
		if err := tx.Lock(bg, "counters", []string{"7d2b8c1a-0000-4000-8000-000000000000", id}); err != nil {
			t.Errorf("Lock of an id that is not there: %v", err)
		}
		return nil
	})
}

func (s *suite) now(t *testing.T) {
	db := s.open(t)
	before := time.Now().Add(-time.Minute)
	var first time.Time
	in(t, db, func(tx store.Tx) error {
		a := tx.Now()
		first = a
		if a.Location() != time.UTC {
			t.Errorf("Now is in %v, want UTC", a.Location())
		}
		if a.Before(before) || a.After(time.Now().Add(time.Minute)) {
			t.Errorf("Now %v is not now", a)
		}
		if a.Nanosecond()%1000 != 0 {
			t.Errorf("Now %v is finer than a microsecond", a)
		}
		r, err := tx.Insert(bg, "things", store.Row{})
		if err != nil {
			return err
		}
		time.Sleep(5 * time.Millisecond)
		if b := tx.Now(); !b.Equal(a) {
			t.Errorf("Now moved within a transaction: %v, then %v", a, b)
		}
		same(t, "created_at", r, map[string]any{"created_at": a, "updated_at": a, "status_since": a})
		u, err := tx.Update(bg, "things", r["id"].(string), store.Row{"title": "changed"})
		if err != nil {
			return err
		}
		same(t, "updated_at", u, map[string]any{"updated_at": a, "created_at": a})
		return nil
	})
	time.Sleep(5 * time.Millisecond)
	in(t, db, func(tx store.Tx) error {
		if !tx.Now().After(first) {
			t.Errorf("Now did not move between transactions: %v, then %v", first, tx.Now())
		}
		return nil
	})
}

func (s *suite) tryLock(t *testing.T) {
	db := s.open(t)
	in(t, db, func(tx store.Tx) error {
		ok, err := tx.TryLock(bg, 42)
		if err != nil {
			return err
		}
		if !ok {
			t.Errorf("TryLock with nobody holding it: false")
		}
		ok, err = tx.TryLock(bg, 42)
		if err != nil {
			return err
		}
		if !ok {
			t.Errorf("TryLock held by the same transaction: false")
		}
		return nil
	})
	in(t, db, func(tx store.Tx) error {
		ok, err := tx.TryLock(bg, 42)
		if !ok || err != nil {
			t.Errorf("TryLock once the last transaction ended: %v, %v", ok, err)
		}
		return nil
	})
}

// The app migrateChanges moves through, one version at a time.
func versioned(fields ...*spec.Field) *spec.App {
	return &spec.App{Name: "storetest", Collections: []*spec.Collection{
		{Name: "cats", Key: []string{"slug"}, Fields: []*spec.Field{{Name: "slug", Type: spec.TypeSlug}}},
		{Name: "m", Fields: fields},
	}}
}

func (s *suite) migrateChanges(t *testing.T) {
	db := s.newDB(t)
	t.Cleanup(db.Close)
	a := &spec.Field{Name: "a", Type: spec.TypeText}
	n := &spec.Field{Name: "n", Type: spec.TypeInt}
	e := &spec.Field{Name: "e", Type: spec.TypeEnum, Values: []string{"x", "y"}}
	r := &spec.Field{Name: "r", Type: spec.TypeText}
	u := &spec.Field{Name: "u", Type: spec.TypeText}
	migrate := func(app *spec.App) error { return db.Migrate(bg, app) }
	mustMigrate := func(what string, app *spec.App) {
		t.Helper()
		if err := migrate(app); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	refused := func(what string, app *spec.App, says ...string) {
		t.Helper()
		err := migrate(app)
		var me *store.MigrateError
		if !errors.As(err, &me) {
			t.Fatalf("%s: %v, want a MigrateError", what, err)
		}
		for _, s := range says {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("%s: %q does not say %q", what, err, s)
			}
		}
	}
	mustMigrate("v1", versioned(a, n, e, r, u))
	var first string
	in(t, db, func(tx store.Tx) error {
		row, err := tx.Insert(bg, "m", store.Row{"a": "dup", "n": 1, "e": "y", "r": "zzz", "u": "kept"})
		if err != nil {
			return err
		}
		first = row["id"].(string)
		_, err = tx.Insert(bg, "m", store.Row{"a": "dup", "n": 2, "e": "x"})
		return err
	})

	// A field added (rows take its default) and one gone (kept, unread),
	// and a collection added.
	b := &spec.Field{Name: "b", Type: spec.TypeInt, Default: &spec.Value{Literal: 5}}
	v2 := versioned(a, n, e, r, b)
	v2.Collections = append(v2.Collections, &spec.Collection{Name: "added", Fields: []*spec.Field{{Name: "x", Type: spec.TypeText}}})
	mustMigrate("a field added, one gone", v2)
	in(t, db, func(tx store.Tx) error {
		row, err := tx.Get(bg, "m", first)
		if err != nil {
			return err
		}
		same(t, "a row already there", row, map[string]any{"a": "dup", "b": int64(5)})
		if _, ok := row["u"]; ok {
			t.Errorf("a field gone from the app is read: %v", row)
		}
		if _, err := tx.Insert(bg, "m", store.Row{"a": "no u"}); err != nil {
			t.Errorf("an insert without the field gone: %v", err)
		}
		if _, err := tx.Insert(bg, "m", store.Row{"u": "x"}); err == nil {
			t.Errorf("an insert of the field gone: no error")
		}
		_, err = tx.Insert(bg, "added", store.Row{"x": "1"})
		return err
	})
	mustMigrate("again", v2)
	mustMigrate("the field back", versioned(a, n, e, r, b, u))
	in(t, db, func(tx store.Tx) error {
		row, err := tx.Get(bg, "m", first)
		if err != nil {
			return err
		}
		same(t, "a field back", row, map[string]any{"u": "kept"})
		return nil
	})

	// Changes the rows already there would break.
	nText := &spec.Field{Name: "n", Type: spec.TypeText}
	refused("a type changed", versioned(a, nText, e, r, b, u), "collections.m.fields.n", "a whole number", "text")
	eNarrow := &spec.Field{Name: "e", Type: spec.TypeEnum, Values: []string{"x"}}
	refused("an enum narrowed", versioned(a, n, eNarrow, r, b, u), "collections.m.fields.e", `"y"`)
	aUnique := &spec.Field{Name: "a", Type: spec.TypeText, Unique: true}
	refused("a value shared made unique", versioned(aUnique, n, e, r, b, u), "collections.m.fields.a", "unique")
	rRef := &spec.Field{Name: "r", Type: spec.TypeRef, To: "cats"}
	refused("a ref to rows not there", versioned(a, n, e, rRef, b, u), "collections.m.fields.r", "cats")
	err := migrate(versioned(a, nText, eNarrow, r, b, u))
	var me *store.MigrateError
	if !errors.As(err, &me) || len(me.Problems) != 2 {
		t.Errorf("two problems at once: %v", err)
	}
	// Refused, nothing changed: the app before still runs.
	in(t, db, func(tx store.Tx) error {
		_, err := tx.Insert(bg, "m", store.Row{"n": int64(3), "e": "y"})
		return err
	})

	// Made required: a text's nils become "", another's refuse it, and a
	// new one with no default is refused while rows have none.
	aReq := &spec.Field{Name: "a", Type: spec.TypeText, Required: true}
	in(t, db, func(tx store.Tx) error {
		_, err := tx.Insert(bg, "m", store.Row{"a": nil, "n": nil})
		return err
	})
	nReq := &spec.Field{Name: "n", Type: spec.TypeInt, Required: true}
	refused("an int made required where rows hold none", versioned(a, nReq, e, r, b, u), "collections.m.fields.n", "required")
	when := &spec.Field{Name: "when", Type: spec.TypeTimestamp, Required: true}
	refused("a required field added where rows have none", versioned(a, n, e, r, b, u, when), "collections.m.fields.when")
	mustMigrate("a text made required", versioned(aReq, n, e, r, b, u))
	in(t, db, func(tx store.Tx) error {
		n, err := tx.Count(bg, "m", &filter.Filter{Op: filter.IsNull, Field: "a"})
		if err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("a text made required: %d rows still nil", n)
		}
		return nil
	})
	mustMigrate("required no more", versioned(a, n, e, r, b, u))

	// Once the rows allow them, each is made.
	in(t, db, func(tx store.Tx) error {
		rows, err := tx.Find(bg, "m", store.Query{})
		if err != nil {
			return err
		}
		for i, row := range rows {
			if _, err := tx.Update(bg, "m", row["id"].(string), store.Row{"a": fmt.Sprintf("a%d", i), "e": "x", "r": nil}); err != nil {
				return err
			}
		}
		_, err = tx.Insert(bg, "cats", store.Row{"slug": "drinks"})
		return err
	})
	mustMigrate("narrowed, unique and a ref", versioned(aUnique, n, eNarrow, rRef, b, u))
	in(t, db, func(tx store.Tx) error {
		_, err := tx.Insert(bg, "m", store.Row{"e": "y"})
		if err == nil {
			t.Errorf("a value the narrowed enum no longer lists: no error")
		}
		_, err = tx.Insert(bg, "m", store.Row{"a": "a0"})
		uniqueErr(t, "the field made unique", err, "m", "a")
		_, err = tx.Insert(bg, "m", store.Row{"r": "nope"})
		refusedErr(t, "the field made a ref", err, "m", "r")
		_, err = tx.Insert(bg, "m", store.Row{"r": "drinks", "a": "new"})
		return err
	})
	// Loosened again: no longer unique, no longer a ref.
	mustMigrate("loosened", versioned(a, n, e, r, b, u))
	in(t, db, func(tx store.Tx) error {
		if _, err := tx.Insert(bg, "m", store.Row{"a": "a0", "r": "nope", "e": "y"}); err != nil {
			t.Errorf("after loosening: %v", err)
		}
		c, err := tx.GetBy(bg, "cats", "slug", "drinks")
		if err != nil {
			return err
		}
		if err := tx.Delete(bg, "cats", c["id"].(string)); err != nil {
			t.Errorf("a delete a ref no longer refuses: %v", err)
		}
		return nil
	})
}
