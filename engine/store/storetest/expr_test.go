package storetest_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
	"github.com/og-inframan/rak/engine/store/pg"
	"github.com/og-inframan/rak/engine/store/pg/pgtest"
	"github.com/og-inframan/rak/engine/store/storetest"
)

func TestMain(m *testing.M) { pgtest.Main(m) }

// The rows a store finds by expr.Filter(condition) are the rows on which
// expr itself holds the condition true: NULLs, empty strings and not
// included. Run on mem, and on pg with ENGINE_TEST_PG=1.
func TestExprFiltersReadAsExprEvaluates(t *testing.T) {
	t.Run("mem", func(t *testing.T) { exprFilters(t, mem.New()) })
	t.Run("pg", func(t *testing.T) {
		url := pgtest.URL(t)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		db, err := pg.Open(ctx, url, 4)
		if err != nil {
			t.Fatal(err)
		}
		exprFilters(t, db)
	})
}

func exprFilters(t *testing.T, db store.DB) {
	ctx := context.Background()
	defer db.Close()
	app := storetest.App()
	if err := db.Migrate(ctx, app); err != nil {
		t.Fatal(err)
	}
	env, err := expr.New(app)
	if err != nil {
		t.Fatal(err)
	}
	coll := app.Collection("things")
	t0 := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	rows := []store.Row{
		{"code": "r1", "title": "apple", "count": 1, "maybe": 10, "price": 10.5, "on": true, "at": t0, "kind": "a", "status": "delivered"},
		{"code": "r2", "title": "Banana", "count": 2, "maybe": nil, "price": 20, "on": false, "at": t0.Add(time.Hour), "kind": "b", "status": "cancelled"},
		{"code": "r3", "title": "cherry", "count": 3, "maybe": 30, "price": 0, "on": true, "at": nil, "kind": "", "status": "pending"},
		{"code": "r4", "title": "", "count": 2, "maybe": nil, "price": 5.25, "on": false, "at": t0.Add(2 * time.Hour), "kind": "a", "status": ""},
		{"code": "r5", "title": nil, "count": 0, "maybe": nil, "price": 0, "on": nil, "at": nil, "kind": nil, "status": nil},
	}
	var stored []store.Row
	if err := db.Tx(ctx, func(tx store.Tx) error {
		for i, r := range rows {
			r["created_at"] = t0.Add(time.Duration(i) * time.Second)
			got, err := tx.Insert(ctx, "things", r)
			if err != nil {
				return err
			}
			stored = append(stored, got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	consts := expr.Map{"input": map[string]any{"t": t0.Add(time.Hour), "none": nil}, "now": env.Now(t0)}
	for _, src := range []string{
		"title == 'apple'", "title != 'apple'", "title == ''", "title != ''", "title == null", "title != null",
		"title < 'b'", "!(title < 'b')", "title >= 'apple'", "!(title == 'apple')",
		"kind in ['a']", "!(kind in ['a'])", "kind in ['a', '']", "!(kind in ['a', ''])", "kind != 'a'",
		"status in ['delivered', 'cancelled']", "!(status in ['delivered', 'cancelled'])", "status != 'cancelled'",
		"!(status != 'cancelled')", "status == 'pending' || status == ''",
		"count == 2", "count != 2", "!(count == 2)", "count <= 2.5",
		"maybe > 15", "!(maybe > 15)", "maybe == null", "maybe != 10", "!(maybe != 10)", "maybe in [10, 30]",
		"price >= 10", "!(price >= 10)", "price == 0", "price != 0",
		"on", "!on", "on == false", "on != true",
		"at >= input.t", "!(at < input.t)", "at == null", "at != input.t",
		"title == 'apple' || maybe > 15", "!(on && count > 1)", "!(title == 'apple' || maybe > 15)",
		"input.none == null || title == 'x'", "on ? count > 1 : price > 1",
	} {
		f, err := env.Filter(coll, src, consts)
		if errors.Is(err, expr.ErrNotSQL) {
			t.Logf("%s: not a row filter", src)
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		var found []string
		if err := db.Tx(ctx, func(tx store.Tx) error {
			rs, err := tx.Find(ctx, "things", store.Query{Where: f})
			for _, r := range rs {
				found = append(found, r["code"].(string))
			}
			return err
		}); err != nil {
			t.Errorf("%s: Find: %v", src, err)
			continue
		}
		// The rows expr can evaluate the condition on: expr's Eval refuses
		// an order comparison (<, >) of an empty value, where its Filter
		// (and the store) holds the comparison false and its negation true.
		var held, undecided []string
		decided := map[string]bool{}
		for _, r := range stored {
			ok, err := env.Bool(src, expr.Layered{expr.Map(r), consts})
			code := r["code"].(string)
			if err != nil {
				undecided = append(undecided, code)
				continue
			}
			decided[code] = true
			if ok {
				held = append(held, code)
			}
		}
		if len(undecided) > 0 {
			t.Logf("%s: expr does not evaluate it on %v", src, undecided)
		}
		kept := found[:0]
		for _, c := range found {
			if decided[c] {
				kept = append(kept, c)
			}
		}
		found = kept
		sort.Strings(found)
		if a, b := strings.Join(found, " "), strings.Join(held, " "); a != b {
			t.Errorf("%s: the store finds [%s], expr holds it on [%s] (filter %s)", src, a, b, describe(f))
		}
	}
}

func describe(f *filter.Filter) string {
	if f == nil {
		return "nil"
	}
	switch f.Op {
	case filter.And, filter.Or, filter.Not:
		parts := make([]string, len(f.Args))
		for i, a := range f.Args {
			parts[i] = describe(a)
		}
		return f.Op + "(" + strings.Join(parts, ", ") + ")"
	case filter.In:
		return fmt.Sprintf("%s in %v", f.Field, f.Values)
	case filter.IsNull:
		return f.Field + " isnull"
	case filter.True, filter.False:
		return f.Op
	}
	return fmt.Sprintf("%s %s %#v", f.Field, f.Op, f.Value)
}
