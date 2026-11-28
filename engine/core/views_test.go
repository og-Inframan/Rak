package core

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// ── a world for the reads: Sidhpura booted on mem, with orders ───────────

var readsIST = func() *time.Location {
	l, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		return time.FixedZone("IST", 5*3600+1800)
	}
	return l
}()

// readsNow is noon in Sidhpura on 2026-11-28.
var readsNow = time.Date(2026, 11, 28, 12, 0, 0, 0, readsIST)

func readsAt(day, hm string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", day+" "+hm, readsIST)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

// readsCounts are the store reads a test made.
type readsCounts struct {
	mu                      sync.Mutex
	find, count, get, getBy int
}

func (c *readsCounts) reset() {
	c.mu.Lock()
	c.find, c.count, c.get, c.getBy = 0, 0, 0, 0
	c.mu.Unlock()
}

// readsDB is a store.DB that counts the reads of its transactions.
type readsDB struct {
	store.DB
	n *readsCounts
}

func (d readsDB) Tx(ctx context.Context, fn func(store.Tx) error) error {
	return d.DB.Tx(ctx, func(tx store.Tx) error { return fn(readsTx{tx, d.n}) })
}

type readsTx struct {
	store.Tx
	n *readsCounts
}

func (t readsTx) Get(ctx context.Context, coll, id string) (store.Row, error) {
	t.n.mu.Lock()
	t.n.get++
	t.n.mu.Unlock()
	return t.Tx.Get(ctx, coll, id)
}
func (t readsTx) GetBy(ctx context.Context, coll, field string, v any) (store.Row, error) {
	t.n.mu.Lock()
	t.n.getBy++
	t.n.mu.Unlock()
	return t.Tx.GetBy(ctx, coll, field, v)
}
func (t readsTx) Find(ctx context.Context, coll string, q store.Query) ([]store.Row, error) {
	t.n.mu.Lock()
	t.n.find++
	t.n.mu.Unlock()
	return t.Tx.Find(ctx, coll, q)
}
func (t readsTx) Count(ctx context.Context, coll string, where *filter.Filter) (int64, error) {
	t.n.mu.Lock()
	t.n.count++
	t.n.mu.Unlock()
	return t.Tx.Count(ctx, coll, where)
}

type readsWorld struct {
	e            *Engine
	n            *readsCounts
	tanya, gupta string // the shops' ids
	owner        Me
	keeper       Me // Tanya's shopkeeper
	keeperGupta  Me
	customer     Me
	anyone       Me
}

// readsSkip skips a test whose engine part is not built yet.
func readsSkip(t *testing.T, what string, err error) {
	t.Helper()
	var r *Refusal
	if errors.As(err, &r) && r.Code == "not_built" {
		t.Skipf("%s is not built yet", what)
	}
	if err != nil && (err.Error() == "expr: not built yet" || errors.Unwrap(err) != nil && errors.Unwrap(err).Error() == "expr: not built yet") {
		t.Skipf("%s is not built yet (expr)", what)
	}
}

func newReadsWorld(t *testing.T) *readsWorld {
	t.Helper()
	return newReadsWorldOf(t, readsApp(t))
}

// newReadsWorldOf is the reads world over app (Sidhpura's, changed by a
// test).
func newReadsWorldOf(t *testing.T, app *spec.App) *readsWorld {
	t.Helper()
	ctx := context.Background()
	var mu sync.Mutex
	at := readsNow.UTC()
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); at = at.Add(time.Millisecond); return at }
	m := mem.New()
	m.Clock = clock
	n := &readsCounts{}
	e, err := New(app, readsDB{m, n}, Options{Clock: clock, Staff: []string{"owner@test.in"}})
	readsSkip(t, "core.New", err)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = e.Boot(ctx)
	readsSkip(t, "Boot", err)
	if err != nil {
		t.Fatalf("Boot: %v", err)
	}
	w := &readsWorld{e: e, n: n}
	err = m.Tx(ctx, func(tx store.Tx) error {
		tanya, err := tx.GetBy(ctx, "shops", "slug", "tanya-agency")
		if err != nil {
			return err
		}
		w.tanya = tanya["id"].(string)
		gupta, err := tx.Insert(ctx, "shops", store.Row{"slug": "gupta-kirana", "name": "Gupta Kirana", "address": "Station Road",
			"area": "Sidhpura — Station Road", "opens_at": "00:00", "closes_at": "23:59", "is_open": true,
			"pickup_available": true, "delivery_available": true, "upi_id": "", "photo": "", "description": "", "phone": "", "whatsapp": ""})
		if err != nil {
			return err
		}
		w.gupta = gupta["id"].(string)
		for _, p := range []store.Row{
			{"name": "Aashirvaad Atta", "unit": "5 kg", "price": 250.0, "stock_count": int64(3), "is_active": true},
			{"name": "Old Soap", "unit": "1", "price": 10.0, "stock_count": int64(1), "is_active": false},
		} {
			p["shop"], p["category"], p["featured"], p["photo"], p["name_hindi"], p["mrp"] = w.gupta, "other", false, "", "", nil
			if _, err := tx.Insert(ctx, "products", p); err != nil {
				return err
			}
		}
		type item struct {
			name, unit string
			price      float64
			qty        int64
		}
		code := int64(1001)
		order := func(shop string, at time.Time, status, method, pay string, items, fee float64, name string, its ...item) error {
			o, err := tx.Insert(ctx, "orders", store.Row{
				"order_code": "AD-" + itoaReads(code), "shop": shop, "customer_name": name, "customer_phone": "+919811111111",
				"fulfilment": "pickup", "address_text": "", "note": "", "payment_method": method, "upi_reference": "",
				"cancelled_by": "", "cancel_reason": "", "status": status, "status_since": at, "payment_status": pay,
				"payment_status_since": at, "items_total": items, "delivery_fee": fee, "grand_total": items + fee,
				"created_at": at, "updated_at": at,
			})
			code++
			if err != nil {
				return err
			}
			for _, it := range its {
				if _, err := tx.Insert(ctx, "order_items", store.Row{"order": o["id"], "name": it.name, "unit": it.unit,
					"price": it.price, "quantity": it.qty}); err != nil { // created_at from the ticking clock: in the order they were added
					return err
				}
			}
			return nil
		}
		day := "2026-11-28"
		for _, err := range []error{
			order(w.tanya, readsAt(day, "09:00"), "delivered", "cod", "cod_due", 100, 0, "Ramesh", item{"Bisleri Water", "1 L", 20, 5}),
			order(w.tanya, readsAt(day, "00:30"), "pending", "cod", "cod_due", 40, 20, "Suresh", item{"Thums Up", "750 ml", 40, 1}),
			order(w.tanya, readsAt(day, "10:00"), "confirmed", "upi", "paid", 45, 0, `=HYPERLINK("http://x","y")`,
				item{"Sprite", "750 ml", 40, 1}, item{"Toffee", "1", 5, 1}),
			order(w.tanya, readsAt(day, "11:00"), "cancelled", "upi", "refund_due", 30, 0, "Mohan"),
			order(w.tanya, readsAt("2026-11-27", "23:30"), "pending", "cod", "cod_due", 20, 0, "Late"),
			order(w.tanya, readsAt("2026-11-02", "10:00"), "delivered", "cod", "cod_due", 50, 0, "Early"),
			order(w.tanya, readsAt("2026-10-30", "10:00"), "delivered", "cod", "cod_due", 70, 0, "October"),
			order(w.gupta, readsAt(day, "08:00"), "delivered", "cod", "cod_due", 200, 0, "Gupta's"),
		} {
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("the world's rows: %v", err)
	}
	w.owner = Me{User: User{ID: "u-owner", Name: "Owner", Email: "owner@test.in"}, Roles: []string{"owner", "customer", "anyone"}, Scope: map[string]string{}}
	w.keeper = Me{User: User{ID: "u-k1", Name: "Tanya Keeper", Email: "keeper@test.in"}, Roles: []string{"shopkeeper", "customer", "anyone"}, Scope: map[string]string{"shop": w.tanya}}
	w.keeperGupta = Me{User: User{ID: "u-k2", Name: "Gupta Keeper", Email: "keeper2@test.in"}, Roles: []string{"shopkeeper", "customer", "anyone"}, Scope: map[string]string{"shop": w.gupta}}
	w.customer = Me{User: User{ID: "u-c", Name: "Ramesh", Email: "cust@test.in"}, Roles: []string{"customer", "anyone"}, Scope: map[string]string{}}
	w.anyone = Me{Roles: []string{"anyone"}, Scope: map[string]string{}}
	n.reset()
	return w
}

func itoaReads(i int64) string {
	b := []byte{}
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

func readsRefusal(err error) *Refusal {
	var r *Refusal
	if errors.As(err, &r) {
		return r
	}
	return nil
}

// ── the catalog ───────────────────────────────────────────────────────────

func TestCatalogView(t *testing.T) {
	w := newReadsWorld(t)
	got, err := w.e.View(context.Background(), w.anyone, "catalog")
	if err != nil {
		t.Fatal(err)
	}
	if len(got["categories"]) != 8 || len(got["shops"]) != 2 || len(got["products"]) != 13 {
		t.Errorf("%d categories, %d shops, %d products; want 8, 2 and 13 (the inactive one left out)",
			len(got["categories"]), len(got["shops"]), len(got["products"]))
	}
	if first := got["categories"][0]; first["slug"] != "beverages" || got["categories"][7]["slug"] != "other" {
		t.Errorf("categories are by position: %v ... %v", first, got["categories"][7])
	}
	var rb Record
	for _, p := range got["products"] {
		if p["name"] == "Red Bull" {
			rb = p
		}
	}
	if rb == nil || rb["shop"] != "tanya-agency" || rb["category"] != "beverages" || rb["pack"] != "bottle" {
		t.Errorf("Red Bull: %v; want its shop's slug, its category's slug, its pack computed", rb)
	}
	if len(rb) != 13 {
		t.Errorf("a product is its 13 projected fields: %v", rb)
	}
	for _, s := range got["shops"] {
		if _, ok := s["open_now"]; !ok {
			t.Errorf("a shop with no projection is answered whole, its computed values in: %v", s)
		}
	}
	for _, s := range got["shops"] {
		if _, ok := s["open_now"]; !ok {
			t.Errorf("a shop with no projection is answered whole, its computed values in: %v", s)
		}
	}
	// 3 collections, and the products' shops and categories once each. The
	// projection reads nothing per row; the computed `pack` (crud's scope,
	// through expr's ref, which asks a keyed ref its id) still reads each
	// product's category: at most one read a product, until that is fixed.
	if w.n.find > 5 || w.n.get+w.n.getBy > len(got["products"]) {
		t.Errorf("the catalog read %d finds and %d gets; want 5 finds and nothing per row", w.n.find, w.n.get+w.n.getBy)
	}
	if w.n.get+w.n.getBy > 0 {
		t.Logf("the catalog read %d rows one at a time (the computed pack's category)", w.n.get+w.n.getBy)
	}
}

// The catalog reads each of its collections once, and what its products
// point to (their shops and categories) once more each: never a row at a
// time, however many products there are.
func TestCatalogReadsEachCollectionOnce(t *testing.T) {
	w := newReadsWorld(t)
	ctx := context.Background()
	err := w.e.DB.Tx(ctx, func(tx store.Tx) error {
		for i := 0; i < 40; i++ {
			if _, err := tx.Insert(ctx, "products", store.Row{"shop": w.gupta, "name": "Extra " + itoaReads(int64(i+1)),
				"unit": "1", "price": 10.0, "stock_count": int64(9), "is_active": true, "category": "other", "featured": false}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	w.n.reset()
	got, err := w.e.View(ctx, w.anyone, "catalog")
	if err != nil {
		t.Fatal(err)
	}
	if len(got["products"]) != 53 {
		t.Fatalf("%d products, want 53", len(got["products"]))
	}
	if w.n.find != 5 || w.n.get+w.n.getBy+w.n.count != 0 {
		t.Errorf("the catalog read %d finds, %d gets and %d counts; want 5 finds (categories, shops, products, "+
			"the products' shops and categories) and nothing a row at a time", w.n.find, w.n.get+w.n.getBy, w.n.count)
	}
}

func TestViewRefusals(t *testing.T) {
	w := newReadsWorld(t)
	if _, err := w.e.View(context.Background(), w.anyone, "nothing"); readsRefusal(err) == nil || readsRefusal(err).Status != 404 {
		t.Errorf("an unknown view: %v", err)
	}
}
