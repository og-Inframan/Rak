package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
	"github.com/og-inframan/rak/engine/store/pg"
	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

// Sidhpura's orders through the engine on the memory store: the same
// totals, fees, stock, statuses and refusals (in the same sentences) as
// Apni Dukaan's Go code, as experiments/rak-engine/test_sidhpura.py checks
// them over HTTP.

// flTestDB is the store the flows tests run on: Postgres with
// ENGINE_TEST_PG=1 (a database of the test's own on a throwaway server,
// its time the server's), else the memory store on the test's clock.
func flTestDB(t *testing.T, clock func() time.Time) store.DB {
	t.Helper()
	if !pgtest.Enabled() {
		db := mem.New()
		db.Clock = clock
		return db
	}
	db, err := pg.Open(context.Background(), pgtest.URL(t), 4)
	if err != nil {
		t.Fatalf("postgres: %v", err)
	}
	t.Cleanup(db.Close)
	return db
}

type orderWorld struct {
	t     *testing.T
	ctx   context.Context
	e     *Engine
	db    store.DB
	mu    sync.Mutex
	clock time.Time

	owner, keeper, keeper2, cust, cust2, anon Me
	tanya, gupta                              string
	home                                      string // cust's village address
}

// flNotBuiltYet says err is a part of the engine not built yet.
func flNotBuiltYet(err error) bool {
	var r *Refusal
	return errors.Is(err, expr.ErrNotBuilt) || errors.Is(err, spec.ErrNotBuilt) ||
		(errors.As(err, &r) && r.Code == "not_built")
}

// now is the test's clock, a millisecond on at each read, so rows written
// one after another keep their order by created_at.
func (s *orderWorld) now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = s.clock.Add(time.Millisecond)
	return s.clock
}

func (s *orderWorld) advance(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = s.clock.Add(d)
}

func newOrderWorld(t *testing.T) *orderWorld {
	t.Helper()
	app := flowsApp(t)
	s := &orderWorld{t: t, ctx: context.Background(),
		clock: time.Date(2026, 11, 28, 6, 0, 0, 0, time.UTC)} // 11:30 in Sidhpura
	s.db = flTestDB(t, s.now)
	e, err := New(app, s.db, Options{Staff: []string{"owner@test.in"}, Clock: s.now})
	if flNotBuiltYet(err) {
		t.Skip("the engine's crud or expressions are not built yet: ", err)
	}
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if err := e.Boot(s.ctx); err != nil {
		if flNotBuiltYet(err) {
			t.Skip("boot is not built yet: ", err)
		}
		t.Fatalf("boot: %v", err)
	}
	s.e = e
	s.owner = s.me(User{ID: "u-owner", Name: "Owner", Email: "owner@test.in", Phone: "+919000000001"})
	s.anon = s.me(User{})

	tanya := s.rowBy("shops", "slug", "tanya-agency")
	s.tanya = flString(tanya["id"])
	s.ok(s.e.Update(s.ctx, s.owner, "shops", s.tanya, Record{"opens_at": "00:00", "closes_at": "23:59", "upi_id": "tanya@upi"}))
	g := s.ok(s.e.Create(s.ctx, s.owner, "shops", Record{"name": "Gupta Kirana", "address": "Station Road",
		"area": "Sidhpura — Station Road", "opens_at": "00:00", "closes_at": "23:59"}))
	s.gupta = flString(g["id"])
	s.ok(s.e.Create(s.ctx, s.owner, "shopkeepers", Record{"shop": s.tanya, "name": "Tanya Keeper", "phone": "98765 43210", "email": "keeper@test.in"}))
	s.ok(s.e.Create(s.ctx, s.owner, "shopkeepers", Record{"shop": s.gupta, "name": "Gupta Keeper", "phone": "9876500000", "email": "keeper2@test.in"}))

	s.keeper = s.me(User{ID: "u-keeper", Name: "Tanya Keeper", Email: "keeper@test.in", Phone: "+919876543210"})
	s.keeper2 = s.me(User{ID: "u-keeper2", Name: "Gupta Keeper", Email: "keeper2@test.in", Phone: "+919876500000"})
	s.cust = s.me(User{ID: "u-cust", Name: "Ramesh", Email: "cust@test.in", Phone: "+919811111111"})
	s.cust2 = s.me(User{ID: "u-cust2", Name: "Suresh", Email: "cust2@test.in", Phone: "+919822222222"})
	if !s.keeper.Has("shopkeeper") || !s.keeper.Has("customer") {
		t.Fatalf("Tanya's keeper is a shopkeeper and a customer: %v", s.keeper.Roles)
	}
	s.ok(s.e.Create(s.ctx, s.keeper2, "products", Record{"shop": s.gupta, "name": "Parle-G", "unit": "250 g", "price": 10, "stock_count": 50}))
	home := s.ok(s.e.Create(s.ctx, s.cust, "addresses", Record{"label": "Home", "house_street": "H 12, Gali 3",
		"area": "Nearby village (type name)", "village": "Bhoganpur", "landmark": "Near temple"}))
	s.home = flString(home["id"])
	return s
}

func (s *orderWorld) me(u User) Me {
	s.t.Helper()
	m, err := s.e.Me(s.ctx, u)
	if err != nil {
		s.t.Fatalf("me %s: %v", u.Email, err)
	}
	return m
}

func (s *orderWorld) ok(r Record, err error) Record {
	s.t.Helper()
	if err != nil {
		s.t.Fatalf("%v", err)
	}
	return r
}

// rowBy is the stored row of coll whose field holds v.
func (s *orderWorld) rowBy(coll, field string, v any) store.Row {
	s.t.Helper()
	var row store.Row
	err := s.db.Tx(s.ctx, func(tx store.Tx) error {
		var err error
		row, err = tx.GetBy(s.ctx, coll, field, v)
		return err
	})
	if err != nil {
		s.t.Fatalf("%s where %s = %v: %v", coll, field, v, err)
	}
	return row
}

// rows are the stored rows of coll whose field holds v, oldest first.
func (s *orderWorld) rows(coll, field string, v any) []store.Row {
	s.t.Helper()
	var out []store.Row
	err := s.db.Tx(s.ctx, func(tx store.Tx) error {
		all, err := tx.Find(s.ctx, coll, store.Query{})
		for _, r := range all {
			if flString(r[field]) == flString(v) {
				out = append(out, r)
			}
		}
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *orderWorld) product(name string) string {
	return flString(s.rowBy("products", "name", name)["id"])
}

func (s *orderWorld) stock(name string) int64 {
	n, _ := flInt(s.rowBy("products", "name", name)["stock_count"])
	return n
}

func (s *orderWorld) order(code string) store.Row { return s.rowBy("orders", "order_code", code) }

func (s *orderWorld) events(code string) []string {
	var out []string
	for _, r := range s.rows("order_events", "order", s.order(code)["id"]) {
		out = append(out, flString(r["status"]))
	}
	return out
}

// place is a checkout of cust at Tanya's, with in laid over.
func (s *orderWorld) place(me Me, in Record) (Record, error) {
	body := Record{"shop": "tanya-agency", "customer_name": "Ramesh", "customer_phone": "9811111111"}
	for k, v := range in {
		body[k] = v
	}
	return s.e.Checkout(s.ctx, me, "orders", body)
}

func (s *orderWorld) placed(me Me, in Record) string {
	s.t.Helper()
	r, err := s.place(me, in)
	if err != nil {
		s.t.Fatalf("checkout: %v", err)
	}
	return flString(r["order_code"])
}

func cart(kv ...any) []any {
	var out []any
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, map[string]any{"product": kv[i], "qty": kv[i+1]})
	}
	return out
}

func (s *orderWorld) step(me Me, idOrKey, flow, t string, in Record) (Record, error) {
	return s.e.Transition(s.ctx, me, "orders", idOrKey, flow, t, in)
}

func (s *orderWorld) stepped(me Me, idOrKey, flow, t string, in Record) Record {
	s.t.Helper()
	r, err := s.step(me, idOrKey, flow, t, in)
	if err != nil {
		s.t.Fatalf("%s %s.%s: %v", idOrKey, flow, t, err)
	}
	return r
}

// flRefused checks err is a refusal of status, saying msg where msg is given.
func flRefused(t *testing.T, what string, err error, status int, msg string) {
	t.Helper()
	var r *Refusal
	if !errors.As(err, &r) {
		t.Errorf("%s: %v, want a %d refusal", what, err, status)
		return
	}
	if r.Status != status || (msg != "" && r.Message != msg) {
		t.Errorf("%s: %d %q, want %d %q", what, r.Status, r.Message, status, msg)
	}
}

func flNum(v any) float64 { f, _ := flFloat(v); return f }

func TestADeliveryOrderIsPlaced(t *testing.T) {
	s := newOrderWorld(t)
	code := s.placed(s.cust, Record{"fulfilment": "delivery", "address": s.home, "payment_method": "cod",
		"items": cart(s.product("Thums Up"), 1, s.product("Thums Up"), 1)})
	if code != "AD-1001" {
		t.Fatalf("the first order is AD-1001: %q", code)
	}
	o := s.order(code)
	if flNum(o["items_total"]) != 80 || flNum(o["delivery_fee"]) != 20 || flNum(o["grand_total"]) != 100 {
		t.Errorf("₹80 of items: delivery ₹20, total ₹100: %v %v %v", o["items_total"], o["delivery_fee"], o["grand_total"])
	}
	if o["status"] != "pending" || o["payment_status"] != "cod_due" || flNum(o["promise_min"]) != 30 || flNum(o["promise_max"]) != 45 {
		t.Errorf("pending, COD due, a village's 30–45 minutes: %v %v %v %v", o["status"], o["payment_status"], o["promise_min"], o["promise_max"])
	}
	if o["address_text"] != "H 12, Gali 3, Near temple, Bhoganpur, 207246" {
		t.Errorf("the address copied: %q", o["address_text"])
	}
	if otp := flString(o["delivery_otp"]); len(otp) != 4 || strings.Trim(otp, "0123456789") != "" {
		t.Errorf("a 4-digit delivery code: %q", otp)
	}
	if o["customer"] != s.cust.Profile {
		t.Errorf("the order is the customer's: %v, want %v", o["customer"], s.cust.Profile)
	}
	if o["customer_phone"] != "+919811111111" {
		t.Errorf("the phone normalized: %v", o["customer_phone"])
	}
	if _, ok := o["status_since"].(time.Time); !ok {
		t.Errorf("status_since is when it was placed: %v", o["status_since"])
	}
	if s.stock("Thums Up") != 46 {
		t.Errorf("stock taken: Thums Up 48 → %d, want 46", s.stock("Thums Up"))
	}
	lines := s.rows("order_items", "order", o["id"])
	if len(lines) != 1 || lines[0]["name"] != "Thums Up" || flNum(lines[0]["quantity"]) != 2 || flNum(lines[0]["price"]) != 40 || lines[0]["unit"] != "750 ml" {
		t.Errorf("one line of two, its name, unit and price kept: %v", lines)
	}
	if ev := s.events(code); len(ev) != 1 || ev[0] != "pending" {
		t.Errorf("one first history row: %v, want [pending]", ev)
	}
	if n := len(s.rows("order_events", "status", "pending")); n != 1 {
		t.Errorf("a checked-out order has one first history row, not one from crud's create too: %d", n)
	}

	free := s.placed(s.cust, Record{"fulfilment": "delivery", "address": s.home, "payment_method": "cod",
		"items": cart(s.product("Bisleri Water"), 5)})
	if o := s.order(free); flNum(o["delivery_fee"]) != 0 || flNum(o["grand_total"]) != 100 || free != "AD-1002" {
		t.Errorf("₹100 of items delivers free: %v %v %v", free, o["delivery_fee"], o["grand_total"])
	}
}

func TestAPickupOrderIsPlaced(t *testing.T) {
	s := newOrderWorld(t)
	code := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "upi", "items": cart(s.product("Sprite"), 3)})
	o := s.order(code)
	if flNum(o["delivery_fee"]) != 0 || flNum(o["grand_total"]) != 120 || o["payment_status"] != "upi_pending" ||
		flNum(o["promise_min"]) != 10 || flNum(o["promise_max"]) != 15 {
		t.Errorf("UPI pickup: no fee, ₹120, UPI pending, 10–15 minutes: %v", o)
	}
	if o["address_text"] != "" || o["address"] != nil {
		t.Errorf("a pickup has no address, and its copy is empty: %q %v", o["address_text"], o["address"])
	}
	extra := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "cancelled_by": "system",
		"promise_min": 1, "order_code": "X-1", "status": "delivered", "items": cart(s.product("Sprite"), 1)})
	if o := s.order(extra); o["cancelled_by"] != "" || flNum(o["promise_min"]) != 10 || o["status"] != "pending" {
		t.Errorf("a checkout takes no field a flow or the engine sets: %v %v %v", o["cancelled_by"], o["promise_min"], o["status"])
	}
}

func TestACheckoutIsRefusedInTheGoCodesWords(t *testing.T) {
	s := newOrderWorld(t)
	_, err := s.place(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod",
		"items": cart(s.product("Red Bull"), 200, s.product("Amul Kool Kesar"), 1)})
	var r *Refusal
	if !errors.As(err, &r) || r.Status != 409 || r.Message != "Sorry, only 8 of Red Bull left; Amul Kool Kesar is out of stock. Please update your cart." {
		t.Errorf("short stock is named in the cart's order, the quantity capped at 99: %v", err)
	}
	_, err = s.place(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod",
		"items": cart(s.product("Amul Kool Kesar"), 1, s.product("Red Bull"), 9)})
	flRefused(t, "the other way round", err, 409, "Sorry, Amul Kool Kesar is out of stock; only 8 of Red Bull left. Please update your cart.")
	if s.stock("Red Bull") != 8 {
		t.Errorf("a refused checkout takes no stock: %d", s.stock("Red Bull"))
	}
	_, err = s.place(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Parle-G"), 1)})
	flRefused(t, "another shop's product", err, 409, "An item in your cart is no longer available. Please check your cart.")
	_, err = s.place(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart("no-such-product", 1)})
	flRefused(t, "a product that is not there", err, 409, "An item in your cart is no longer available. Please check your cart.")
	_, err = s.place(s.cust, Record{"shop": "gupta-kirana", "fulfilment": "pickup", "payment_method": "upi", "items": cart(s.product("Parle-G"), 1)})
	flRefused(t, "UPI where the shop has no UPI ID", err, 409, "This shop does not take UPI yet. Choose Cash on Delivery.")
	_, err = s.place(s.cust, Record{"fulfilment": "delivery", "payment_method": "cod", "items": cart(s.product("Sprite"), 1)})
	flRefused(t, "delivery with no address, a wrong request (400, as the Go code)", err, 400, "Choose a delivery address.")
	_, err = s.place(s.cust2, Record{"fulfilment": "delivery", "address": s.home, "payment_method": "cod", "items": cart(s.product("Sprite"), 1)})
	flRefused(t, "someone else's address, read from the database (409, as the Go code)", err, 409, "Choose one of your saved addresses.")
	_, err = s.place(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod"})
	flRefused(t, "an empty cart, a wrong request", err, 400, "Your cart is empty.")
	_, err = s.place(s.cust, Record{"shop": "no-such-shop", "fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Sprite"), 1)})
	flRefused(t, "a shop that is not there (409, as the Go code)", err, 409, "We could not find that shop.")
	_, err = s.place(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Sprite"), 0)})
	flRefused(t, "a line of none", err, 400, "Your cart has an item that is not valid.")
	_, err = s.place(s.anon, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Sprite"), 1)})
	flRefused(t, "nobody signed in", err, 403, "Sign in to place an order.")

	s.ok(s.e.Update(s.ctx, s.owner, "shops", s.gupta, Record{"is_open": false}))
	_, err = s.place(s.cust, Record{"shop": "gupta-kirana", "fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Parle-G"), 1)})
	flRefused(t, "a closed shop", err, 409, "Gupta Kirana is closed right now. Orders open again at 00:00.")
	s.ok(s.e.Update(s.ctx, s.owner, "shops", s.tanya, Record{"pickup_available": false}))
	_, err = s.place(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Sprite"), 1)})
	flRefused(t, "a shop with no pickup", err, 409, "This shop does not offer pickup.")
	if s.rows("orders", "shop", s.tanya) != nil {
		t.Errorf("no order was placed")
	}
}

func TestACustomerCancelsOnlyWhilePending(t *testing.T) {
	s := newOrderWorld(t)
	code := s.placed(s.cust, Record{"fulfilment": "delivery", "address": s.home, "payment_method": "cod",
		"items": cart(s.product("Thums Up"), 2)})
	_, err := s.step(s.cust2, code, "status", "cancel", nil)
	flRefused(t, "another customer's cancel", err, 404, "")
	d := s.stepped(s.cust, strings.ToLower(code), "status", "cancel", nil)
	if d["status"] != "cancelled" || d["cancelled_by"] != "customer" || d["cancel_reason"] != "Cancelled by customer" {
		t.Errorf("the customer cancels a pending order: %v", d)
	}
	if s.stock("Thums Up") != 48 {
		t.Errorf("its stock is back: Thums Up %d, want 48", s.stock("Thums Up"))
	}
	if ev := s.events(code); strings.Join(ev, ",") != "pending,cancelled" {
		t.Errorf("history: %v", ev)
	}
	if o := s.order(code); o["payment_status"] != "cod_due" {
		t.Errorf("a COD order cancelled is owed nothing: %v", o["payment_status"])
	}
	_, err = s.step(s.cust, code, "status", "cancel", nil)
	flRefused(t, "a cancelled order cancelled again", err, 409, "This order can no longer be cancelled. Please call the shop.")

	cod := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Limca"), 1)})
	s.stepped(s.keeper, cod, "status", "confirm", nil)
	_, err = s.step(s.cust, cod, "status", "cancel", nil)
	flRefused(t, "a confirmed COD order", err, 409, "This order can no longer be cancelled. Please call the shop.")
	_, err = s.step(s.cust, cod, "status", "confirm", nil)
	flRefused(t, "a customer cannot confirm", err, 403, "")
}

func TestUPIClaimedConfirmedCancelledAndRefunded(t *testing.T) {
	s := newOrderWorld(t)
	code := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "upi", "items": cart(s.product("Sprite"), 3)})
	_, err := s.step(s.cust, code, "payment_status", "claim", Record{"utr": "ab"})
	flRefused(t, "a UTR too short", err, 400, "The UTR is 6 to 30 letters and digits. Leave it empty if you do not have it.")
	d := s.stepped(s.cust, code, "payment_status", "claim", Record{"utr": "abc 123456"})
	if d["payment_status"] != "upi_claimed" || d["upi_reference"] != "ABC123456" {
		t.Errorf("'Maine pay kar diya' with a UTR: %v %v", d["payment_status"], d["upi_reference"])
	}
	d = s.stepped(s.cust, code, "payment_status", "claim", nil)
	if d["payment_status"] != "upi_claimed" || d["upi_reference"] != "" {
		t.Errorf("…and again, with none: %v %v", d["payment_status"], d["upi_reference"])
	}
	id := flString(s.order(code)["id"])
	_, err = s.step(s.keeper2, id, "status", "confirm", nil)
	flRefused(t, "another shop's shopkeeper confirms", err, 404, "")
	if d := s.stepped(s.keeper, id, "status", "confirm", nil); d["status"] != "confirmed" {
		t.Errorf("the shopkeeper confirms: %v", d["status"])
	}
	d = s.stepped(s.cust, code, "status", "cancel", nil)
	if d["status"] != "cancelled" || d["payment_status"] != "refund_due" || d["cancelled_by"] != "customer" {
		t.Errorf("an unpaid UPI order, confirmed, may still be cancelled: a refund falls due: %v %v", d["status"], d["payment_status"])
	}
	if d := s.stepped(s.keeper, id, "payment_status", "refunded", nil); d["payment_status"] != "refunded" {
		t.Errorf("the shopkeeper marks it refunded: %v", d["payment_status"])
	}
	_, err = s.step(s.keeper, id, "payment_status", "refunded", nil)
	flRefused(t, "refunded once", err, 409, "No refund is due on this order.")
	_, err = s.step(s.cust, code, "payment_status", "claim", nil)
	flRefused(t, "no payment note on a cancelled order", err, 409, "This order cannot take a payment note now.")
}

func TestAPaidOrderCancelledTurnsToRefundDue(t *testing.T) {
	s := newOrderWorld(t)
	code := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "upi", "items": cart(s.product("Frooti"), 2)})
	d := s.stepped(s.keeper, code, "payment_status", "mark_paid", nil)
	if d["payment_status"] != "paid" {
		t.Fatalf("marked paid: %v", d["payment_status"])
	}
	d = s.stepped(s.keeper, code, "status", "cancel", Record{"reason": "Frooti khatam"})
	if d["status"] != "cancelled" || d["payment_status"] != "refund_due" || d["cancelled_by"] != "shop" {
		t.Errorf("a paid order cancelled is a refund due: %v %v %v", d["status"], d["payment_status"], d["cancelled_by"])
	}
	cod := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Frooti"), 1)})
	_, err := s.step(s.keeper, cod, "payment_status", "mark_paid", nil)
	flRefused(t, "a COD order has no UPI payment to mark", err, 409, "This order has no UPI payment to mark.")
}

func TestAShopkeeperWhoIsAlsoACustomerCancelsAsTheShop(t *testing.T) {
	s := newOrderWorld(t)
	code := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Frooti"), 2)})
	_, err := s.step(s.keeper, code, "status", "cancel", Record{"reason": "  "})
	flRefused(t, "the shop must say why it cancels", err, 400, "Write a reason for cancelling.")
	d := s.stepped(s.keeper, code, "status", "cancel", Record{"reason": "Frooti khatam"})
	if d["cancelled_by"] != "shop" || d["cancel_reason"] != "Frooti khatam" {
		t.Errorf("the shop cancels with a reason: %v %v", d["cancelled_by"], d["cancel_reason"])
	}
	if s.stock("Frooti") != 30 {
		t.Errorf("its stock is back: %d", s.stock("Frooti"))
	}

	// Tanya's keeper orders at Tanya's as a customer: their own order, seen
	// first as the customer, is cancelled on the customer's terms.
	own := s.placed(s.keeper, Record{"customer_name": "Tanya Keeper", "customer_phone": "9876543210",
		"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Limca"), 1)})
	d = s.stepped(s.keeper, own, "status", "cancel", nil)
	if d["cancelled_by"] != "customer" {
		t.Errorf("their own order, as its customer: %v", d["cancelled_by"])
	}
}

func TestTheSellersSteps(t *testing.T) {
	s := newOrderWorld(t)
	code := s.placed(s.cust, Record{"fulfilment": "delivery", "address": s.home, "payment_method": "cod",
		"items": cart(s.product("Bisleri Water"), 5)})
	id := flString(s.order(code)["id"])
	s.stepped(s.keeper, id, "status", "confirm", nil)
	s.stepped(s.keeper, id, "status", "pack", nil)
	_, err := s.step(s.keeper, id, "status", "ready", nil)
	flRefused(t, "a delivery order is not Ready for Pickup", err, 409, "This order cannot move to that status now.")
	_, err = s.step(s.cust, code, "status", "cancel", nil)
	flRefused(t, "a packed order, by the customer", err, 409, "This order can no longer be cancelled. Please call the shop.")
	s.stepped(s.owner, id, "status", "dispatch", nil)
	s.stepped(s.keeper, id, "status", "deliver", nil)
	if ev := s.events(code); strings.Join(ev, ",") != "pending,confirmed,packed,out_for_delivery,delivered" {
		t.Errorf("history: %v", ev)
	}
	_, err = s.step(s.keeper, id, "status", "cancel", Record{"reason": "late"})
	flRefused(t, "a delivered order, by the shop", err, 409, "This order cannot move to that status now.")
	_, err = s.step(s.keeper, id, "status", "nope", nil)
	flRefused(t, "a step the flow does not have", err, 404, "There is no nope.")
	_, err = s.step(s.keeper, id, "payment_status", "refund_due", nil)
	flRefused(t, "the system's own step", err, 403, "")

	d, err := s.e.Action(s.ctx, s.keeper, "orders", id, "bill_sent", nil)
	if err != nil {
		t.Fatalf("bill sent: %v", err)
	}
	if _, ok := s.order(code)["whatsapp_bill_sent_at"].(time.Time); !ok || d["whatsapp_bill_sent_at"] == nil {
		t.Errorf("bill sent on WhatsApp is recorded: %v", d["whatsapp_bill_sent_at"])
	}
	_, err = s.e.Action(s.ctx, s.cust, "orders", code, "bill_sent", nil)
	flRefused(t, "a customer sends no bill", err, 403, "")
	_, err = s.e.Action(s.ctx, s.keeper2, "orders", id, "bill_sent", nil)
	flRefused(t, "another shop's keeper", err, 404, "")
}

func TestStockMovedByAStep(t *testing.T) {
	s := newOrderWorld(t)
	rb := s.product("Red Bull")
	d, err := s.e.Action(s.ctx, s.keeper, "products", rb, "adjust_stock", Record{"delta": -100})
	if err != nil || flNum(d["stock_count"]) != 0 {
		t.Errorf("stock moved by a step never goes below 0: %v %v", d["stock_count"], err)
	}
	if d, err := s.e.Action(s.ctx, s.keeper, "products", rb, "adjust_stock", Record{"delta": 8}); err != nil || flNum(d["stock_count"]) != 8 {
		t.Errorf("and up: %v %v", d["stock_count"], err)
	}
	_, err = s.e.Action(s.ctx, s.keeper2, "products", rb, "adjust_stock", Record{"delta": 5})
	flRefused(t, "another shop's shopkeeper cannot move its stock", err, 404, "")
	_, err = s.e.Action(s.ctx, s.keeper, "products", rb, "adjust_stock", Record{"delta": 200000})
	flRefused(t, "a step too large", err, 400, "")
	_, err = s.e.Action(s.ctx, s.keeper, "products", rb, "nope", nil)
	flRefused(t, "an action the collection does not have", err, 404, "There is no nope.")
	if s.stock("Red Bull") != 8 {
		t.Errorf("Red Bull: %d", s.stock("Red Bull"))
	}
}

func TestTheUPIExpiryAfterThirtyMinutes(t *testing.T) {
	s := newOrderWorld(t)
	upi := s.placed(s.cust, Record{"fulfilment": "delivery", "address": s.home, "payment_method": "upi", "items": cart(s.product("Maaza Mango"), 1)})
	claimed := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "upi", "items": cart(s.product("Sprite"), 1)})
	s.stepped(s.cust, claimed, "payment_status", "claim", nil)
	s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Frooti"), 2)})
	if s.stock("Maaza Mango") != 29 {
		t.Errorf("Maaza 30 → 29 while the UPI order is unpaid: %d", s.stock("Maaza Mango"))
	}
	placed := s.now()
	n, err := s.e.RunTimers(s.ctx, placed.Add(29*time.Minute))
	if err != nil || n != 0 {
		t.Errorf("after 29 minutes nothing expires: %d %v", n, err)
	}
	s.advance(31 * time.Minute)
	n, err = s.e.RunTimers(s.ctx, placed.Add(31*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("after 31 minutes the unpaid UPI order is cancelled, and only it: %d %v", n, err)
	}
	o := s.order(upi)
	if o["status"] != "cancelled" || o["cancelled_by"] != "system" || o["cancel_reason"] != "UPI payment not received in 30 minutes" {
		t.Errorf("…by the system, saying why: %v %v %v", o["status"], o["cancelled_by"], o["cancel_reason"])
	}
	if o["payment_status"] != "upi_pending" {
		t.Errorf("…owing no refund: %v", o["payment_status"])
	}
	if s.stock("Maaza Mango") != 30 {
		t.Errorf("…and Maaza is back to 30: %d", s.stock("Maaza Mango"))
	}
	if ev := s.events(upi); strings.Join(ev, ",") != "pending,cancelled" {
		t.Errorf("history: %v", ev)
	}
	if o := s.order(claimed); o["status"] != "pending" {
		t.Errorf("a claimed UPI order waits for the shop: %v", o["status"])
	}
	if n, err := s.e.RunTimers(s.ctx, placed.Add(time.Hour)); err != nil || n != 0 {
		t.Errorf("a timer takes its step once: %d %v", n, err)
	}
}

func TestALineIsCappedAndKeepsItsPrice(t *testing.T) {
	s := newOrderWorld(t)
	bisleri := s.product("Bisleri Water")
	s.ok(s.e.Update(s.ctx, s.keeper, "products", bisleri, Record{"stock_count": 150}))
	code := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(bisleri, 200)})
	if s.stock("Bisleri Water") != 51 {
		t.Errorf("a line is capped at 99: stock %d, want 51", s.stock("Bisleri Water"))
	}
	o := s.order(code)
	if num := flNum(o["items_total"]); num != 99*20 {
		t.Errorf("99 × ₹20: %v", o["items_total"])
	}
	s.ok(s.e.Update(s.ctx, s.keeper, "products", bisleri, Record{"price": 18}))
	lines := s.rows("order_items", "order", o["id"])
	if len(lines) != 1 || flNum(lines[0]["price"]) != 20 || flNum(lines[0]["quantity"]) != 99 {
		t.Errorf("the line keeps the price it was placed at: %v", lines)
	}
	s.stepped(s.keeper, code, "status", "cancel", Record{"reason": "No water"})
	if s.stock("Bisleri Water") != 150 {
		t.Errorf("what was taken is given back: %d", s.stock("Bisleri Water"))
	}
}

func TestAHiddenProductIsUnavailable(t *testing.T) {
	s := newOrderWorld(t)
	sprite := s.product("Sprite")
	s.ok(s.e.Update(s.ctx, s.keeper, "products", sprite, Record{"is_active": false}))
	_, err := s.place(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": cart(s.product("Limca"), 1, sprite, 1)})
	flRefused(t, "a product the shop has hidden", err, 409, "An item in your cart is no longer available. Please check your cart.")
	if s.stock("Limca") != 24 || s.stock("Sprite") != 36 {
		t.Errorf("nothing is taken: Limca %d, Sprite %d", s.stock("Limca"), s.stock("Sprite"))
	}
	_, err = s.e.Checkout(s.ctx, s.cust, "products", Record{})
	flRefused(t, "a collection with no checkout", err, 404, "")
	_, err = s.step(s.cust, "AD-1001", "nope", "cancel", nil)
	flRefused(t, "a flow the collection does not have", err, 404, "There is no nope.")
}

// heldDB is a store whose timers' advisory lock another replica holds.
type heldDB struct{ store.DB }

func (d heldDB) Tx(ctx context.Context, fn func(store.Tx) error) error {
	return d.DB.Tx(ctx, func(tx store.Tx) error { return fn(heldTx{tx}) })
}

type heldTx struct{ store.Tx }

func (heldTx) TryLock(context.Context, int64) (bool, error) { return false, nil }

func TestTimersRunOnceAcrossReplicas(t *testing.T) {
	s := newOrderWorld(t)
	upi := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "upi", "items": cart(s.product("Maaza Mango"), 1)})
	other := *s.e
	other.DB = heldDB{s.db}
	n, err := other.RunTimers(s.ctx, s.now().Add(time.Hour))
	if err != nil || n != 0 {
		t.Errorf("a replica whose lock another holds takes nothing: %d %v", n, err)
	}
	if o := s.order(upi); o["status"] != "pending" {
		t.Errorf("the order waits for the replica that holds the lock: %v", o["status"])
	}
	if n, err := s.e.RunTimers(s.ctx, s.now().Add(time.Hour)); err != nil || n != 1 {
		t.Errorf("the replica that holds it takes it: %d %v", n, err)
	}
}

func TestAnOrdersItemsComeBackInTheCartsOrder(t *testing.T) {
	s := newOrderWorld(t)
	names := []string{"Thums Up", "Coca-Cola", "Sprite", "Limca", "Frooti", "Maaza Mango"}
	var items []any
	for _, n := range names {
		id := s.product(n)
		items = append(items, cart(id, 1)...)
	}
	items = append(items, cart(s.product("Coca-Cola"), 2)...) // merged into its first place
	code := s.placed(s.cust, Record{"fulfilment": "pickup", "payment_method": "cod", "items": items})
	got, err := s.e.Get(s.ctx, s.cust, "orders", code)
	if err != nil {
		t.Fatal(err)
	}
	lines, _ := got["order_items"].([]Record)
	if lines == nil {
		if xs, ok := got["order_items"].([]any); ok {
			for _, x := range xs {
				if r, ok := x.(Record); ok {
					lines = append(lines, r)
				}
			}
		}
	}
	if len(lines) != len(names) {
		t.Fatalf("%d lines, want %d: %v", len(lines), len(names), got["order_items"])
	}
	for i, l := range lines {
		if l["name"] != names[i] {
			t.Errorf("line %d is %v, want %s: an order's items come back in the cart's order", i, l["name"], names[i])
		}
	}
}
