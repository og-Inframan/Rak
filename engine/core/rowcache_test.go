package core

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// countingDB counts the rows each collection is read for, one a Get or
// GetBy, one a Find or Count.
type countingDB struct {
	*mem.DB
	mu    sync.Mutex
	reads map[string]int
}

func newCountingDB() *countingDB { return &countingDB{DB: mem.New(), reads: map[string]int{}} }

func (d *countingDB) Tx(ctx context.Context, fn func(store.Tx) error) error {
	return d.DB.Tx(ctx, func(tx store.Tx) error { return fn(&countingTx{Tx: tx, d: d}) })
}

func (d *countingDB) read(coll string) {
	d.mu.Lock()
	d.reads[coll]++
	d.mu.Unlock()
}

func (d *countingDB) reset() {
	d.mu.Lock()
	d.reads = map[string]int{}
	d.mu.Unlock()
}

func (d *countingDB) count(coll string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reads[coll]
}

type countingTx struct {
	store.Tx
	d *countingDB
}

func (t *countingTx) Get(ctx context.Context, coll, id string) (store.Row, error) {
	t.d.read(coll)
	return t.Tx.Get(ctx, coll, id)
}

func (t *countingTx) GetBy(ctx context.Context, coll, field string, v any) (store.Row, error) {
	t.d.read(coll)
	return t.Tx.GetBy(ctx, coll, field, v)
}

func (t *countingTx) Find(ctx context.Context, coll string, q store.Query) ([]store.Row, error) {
	t.d.read(coll)
	return t.Tx.Find(ctx, coll, q)
}

func (t *countingTx) Count(ctx context.Context, coll string, f *filter.Filter) (int64, error) {
	t.d.read(coll)
	return t.Tx.Count(ctx, coll, f)
}

// catalogRows writes Sidhpura's categories, a shop and products straight
// into the store: thirteen products of three categories.
func catalogRows(t *testing.T, ctx context.Context, db store.DB, app *spec.App) (distinct int) {
	t.Helper()
	if err := db.Migrate(ctx, app); err != nil {
		t.Fatal(err)
	}
	cats := map[string]bool{}
	err := db.Tx(ctx, func(tx store.Tx) error {
		for i, slug := range []string{"beverages", "groceries-staples", "dairy-bakery", "snacks-biscuits", "other"} {
			if _, err := tx.Insert(ctx, "categories", store.Row{"slug": slug, "name": slug, "position": int64(i)}); err != nil {
				return err
			}
		}
		shop, err := tx.Insert(ctx, "shops", store.Row{"slug": "tanya-agency", "name": "Tanya Agency", "is_open": true,
			"opens_at": "00:00", "closes_at": "23:59"})
		if err != nil {
			return err
		}
		for i := 0; i < 13; i++ {
			cat := "beverages"
			switch i % 5 {
			case 3:
				cat = "dairy-bakery"
			case 4:
				cat = "snacks-biscuits"
			}
			cats[cat] = true
			if _, err := tx.Insert(ctx, "products", store.Row{"shop": shop["id"], "name": "p", "category": cat,
				"unit": "1", "price": 10.0, "is_active": true}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return len(cats)
}

// A transaction reads each row refs point to once, however many refs
// point to it.
func TestRefsReadEachRowOnceATransaction(t *testing.T) {
	app := loadSidhpura(t)
	ctx := context.Background()
	db := newCountingDB()
	distinct := catalogRows(t, ctx, db, app)
	e := &Engine{App: app, DB: cachedDB{db}, Clock: func() time.Time { return time.Now().UTC() }}
	db.reset()

	err := e.DB.Tx(ctx, func(tx store.Tx) error {
		rows, err := tx.Find(ctx, "products", store.Query{})
		if err != nil {
			return err
		}
		for _, r := range rows {
			s := e.Scope(ctx, tx, System, app.Collection("products"), r, nil)
			v, _ := s.Lookup("category")
			cat := v.(expr.Ref)
			if cat.ID() == "" {
				t.Fatalf("a keyed ref's id is read from its row: %v", r)
			}
			if name, ok := cat.Field("name"); !ok || name != r["category"] {
				t.Fatalf("category.name: %v %v", name, ok)
			}
			v, _ = s.Lookup("shop")
			shop := v.(expr.Ref)
			if shop.ID() != r["shop"] {
				t.Fatal("a ref to a collection keyed by id is its id, read from nowhere")
			}
			if slug, _ := shop.Field("slug"); slug != "tanya-agency" {
				t.Fatalf("shop.slug: %v", slug)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := db.count("categories"); n > distinct {
		t.Fatalf("13 products read %d category rows; at most one per distinct category (%d)", n, distinct)
	}
	if n := db.count("shops"); n != 1 {
		t.Fatalf("13 products read their one shop %d times", n)
	}

	// A write forgets: a ref read after it reads the row as it is now.
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		rows, err := tx.Find(ctx, "products", store.Query{Limit: 1})
		if err != nil {
			return err
		}
		s := e.Scope(ctx, tx, System, app.Collection("products"), rows[0], nil)
		v, _ := s.Lookup("shop")
		if name, _ := v.(expr.Ref).Field("name"); name != "Tanya Agency" {
			t.Fatalf("shop.name: %v", name)
		}
		if _, err := tx.Update(ctx, "shops", rows[0]["shop"].(string), store.Row{"name": "Tanya Stores"}); err != nil {
			return err
		}
		s = e.Scope(ctx, tx, System, app.Collection("products"), rows[0], nil)
		v, _ = s.Lookup("shop")
		if name, _ := v.(expr.Ref).Field("name"); name != "Tanya Stores" {
			t.Fatalf("a ref read after a write reads the row as written: %v", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The same through Answer: each product's computed pack compares its
// category, and its expand-free answer reads each category once.
func TestAnswersReadEachCategoryOnce(t *testing.T) {
	app := loadSidhpura(t)
	ctx := context.Background()
	db := newCountingDB()
	distinct := catalogRows(t, ctx, db, app)
	e, err := New(app, db, Options{})
	if errors.Is(err, expr.ErrNotBuilt) {
		t.Skip("expr is not built yet")
	}
	if err != nil {
		t.Fatal(err)
	}
	db.reset()
	var recs []Record
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		rows, err := tx.Find(ctx, "products", store.Query{})
		if err != nil {
			return err
		}
		recs, err = e.answerRows(ctx, tx, anyone(), app.Collection("products"), rows, true)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if _, err := e.Expr.Value("shop.slug", e.Scope(ctx, tx, anyone(), app.Collection("products"), r, nil)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		want := "carton"
		if r["category"] == "beverages" {
			want = "bottle"
		}
		if r["pack"] != want {
			t.Fatalf("pack: %v", r)
		}
	}
	if n := db.count("categories"); n > distinct {
		t.Fatalf("13 products' answers read %d category rows; at most %d", n, distinct)
	}
	if n := db.count("shops"); n > 1 {
		t.Fatalf("13 products read their shop %d times", n)
	}
}

func loadSidhpura(t *testing.T) *spec.App {
	t.Helper()
	app, err := spec.Load("../testdata/sidhpura.app.yaml")
	if errors.Is(err, spec.ErrNotBuilt) {
		t.Skip("spec is not built yet")
	}
	if err != nil {
		t.Fatal(err)
	}
	return app
}
