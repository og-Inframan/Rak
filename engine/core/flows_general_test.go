package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// What Sidhpura's file does not reach: products named by their key, the
// same product kept on two lines, the engine's own sentences, totals that
// read totals, a history row that says who.

const basketsApp = `
app: baskets
timezone: UTC
currency: INR
roles:
  staff: { from: staff }
  buyer: { from: signed_in, profile: buyers }
collections:
  buyers:
    profile_of: users
    fields:
      name: { type: text }
    access: { get: { buyer: { where: "id == me.profile" } } }
  goods:
    key: code
    fields:
      code: { type: slug }
      name: { type: text }
      price: { type: money }
      left: { type: int, min: 0 }
    access: { list: anyone, get: anyone, update: staff }
    seed:
      - { code: pen, name: Pen, price: 10, left: 5 }
      - { code: ink, name: Ink, price: 2.5, left: 1 }
  baskets:
    fields:
      buyer: { type: ref, to: buyers }
      ref: { type: sequence, prefix: "B-", start: 7 }
      note: { type: text }
    checkout:
      by: buyer
      lines: { into: basket_lines, product: goods, merge_same: false, snapshot: [name, price] }
      stock: { field: goods.left }
      totals:
        total: "lines.map(l, l.price * l.qty).sum()"
        twice: "total * 2"
      answer: [ref, twice]
    flows:
      state:
        initial: open
        history: basket_log
        transitions:
          close: { from: open, to: closed, by: buyer }
          drop: { from: open, to: dropped, by: [staff, buyer] }
        on_enter:
          dropped: [release_stock]
      payment:
        initial: "=total > 50 ? 'due' : 'small'"
        history: pay_log
        transitions:
          pay: { from: [due, small], to: paid, by: buyer }
    access:
      get: { staff: all, buyer: { where: "buyer == me.profile" } }
  basket_lines:
    fields:
      basket: { type: ref, to: baskets, on_delete: cascade }
      good: { type: ref, to: goods }
      quantity: { type: int }
      name: { type: text }
      price: { type: money }
    access: { via: basket }
  pay_log:
    fields:
      basket: { type: ref, to: baskets, on_delete: cascade }
      status: { type: text }
      at: { type: timestamp }
    access: { via: basket }
  basket_log:
    fields:
      basket: { type: ref, to: baskets, on_delete: cascade }
      status: { type: text }
      at: { type: timestamp }
      by: { type: text }
      by_name: { type: text }
    access: { via: basket }
`

func TestTheGeneralCheckout(t *testing.T) {
	app, err := spec.Parse([]byte(basketsApp))
	if flNotBuiltYet(err) {
		t.Skip("spec is not built yet")
	}
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ctx := context.Background()
	db := mem.New()
	clock := time.Date(2026, 11, 28, 6, 0, 0, 0, time.UTC)
	tick := func() time.Time { clock = clock.Add(time.Millisecond); return clock }
	db.Clock = tick
	e, err := New(app, db, Options{Staff: []string{"staff@test.in"}, Clock: tick})
	if flNotBuiltYet(err) {
		t.Skip("crud or expr is not built yet")
	}
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if err := e.Boot(ctx); err != nil {
		t.Fatalf("boot: %v", err)
	}
	buyer, err := e.Me(ctx, User{ID: "u1", Name: "Asha", Email: "asha@test.in"})
	if err != nil {
		t.Fatal(err)
	}
	both, err := e.Me(ctx, User{ID: "u2", Name: "Staff", Email: "staff@test.in"})
	if err != nil || !both.Has("staff") || !both.Has("buyer") {
		t.Fatalf("staff who also buys: %v %v", both.Roles, err)
	}
	get := func(coll, field string, v any) store.Row {
		var r store.Row
		if err := db.Tx(ctx, func(tx store.Tx) error { var err error; r, err = tx.GetBy(ctx, coll, field, v); return err }); err != nil {
			t.Fatalf("%s %s=%v: %v", coll, field, v, err)
		}
		return r
	}
	all := func(coll string) []store.Row {
		var rs []store.Row
		_ = db.Tx(ctx, func(tx store.Tx) error { var err error; rs, err = tx.Find(ctx, coll, store.Query{}); return err })
		return rs
	}
	left := func(code string) int64 { n, _ := flInt(get("goods", "code", code)["left"]); return n }

	_, err = e.Checkout(ctx, buyer, "baskets", Record{"items": cart("pen", 4, "pen", 2)})
	flRefused(t, "two lines of one product, more than it has", err, 409, "Sorry, only 5 of Pen left. Please update your cart.")
	_, err = e.Checkout(ctx, buyer, "baskets", Record{"items": cart("ink", 2)})
	_, err2 := e.Checkout(ctx, buyer, "baskets", Record{"items": cart("pen", 1, "ink", 2)})
	flRefused(t, "the engine's own sentence", err, 409, "Sorry, only 1 of Ink left. Please update your cart.")
	flRefused(t, "the engine's own sentence, again", err2, 409, "Sorry, only 1 of Ink left. Please update your cart.")
	_, err = e.Checkout(ctx, buyer, "baskets", Record{"items": cart("nib", 1)})
	flRefused(t, "a product that is not there", err, 409, "An item in your cart is no longer available.")

	out, err := e.Checkout(ctx, buyer, "baskets", Record{"note": "hi", "items": cart("pen", 3, "ink", 1, "pen", 2)})
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if out["ref"] != "B-7" || flNum(out["twice"]) != 105 || out["id"] == nil {
		t.Errorf("the answer: %v, want B-7 and twice 105 (5 pens at ₹10, an ink at ₹2.50)", out)
	}
	b := get("baskets", "ref", "B-7")
	if flNum(b["total"]) != 52.5 || b["state"] != "open" || b["note"] != "hi" || b["buyer"] != buyer.Profile {
		t.Errorf("the basket: %v", b)
	}
	if b["payment"] != "due" || len(all("basket_log")) != 1 || len(all("pay_log")) != 1 || all("pay_log")[0]["status"] != "due" {
		t.Errorf("a checked-out row enters each flow once: state %v, payment %v, %d and %d first history rows",
			b["state"], b["payment"], len(all("basket_log")), len(all("pay_log")))
	}
	var pens []int64
	for _, l := range all("basket_lines") {
		if l["good"] == "pen" {
			q, _ := flInt(l["quantity"])
			pens = append(pens, q)
		}
	}
	if len(pens) != 2 || pens[0]+pens[1] != 5 {
		t.Errorf("the same product kept on two lines, each a ref by its key: %v", pens)
	}
	if left("pen") != 0 || left("ink") != 0 {
		t.Errorf("stock taken: pen %d, ink %d", left("pen"), left("ink"))
	}

	d, err := e.Transition(ctx, both, "baskets", flString(b["id"]), "state", "drop", nil)
	if err != nil || d["state"] != "dropped" {
		t.Fatalf("drop: %v %v", d, err)
	}
	if left("pen") != 5 || left("ink") != 1 {
		t.Errorf("stock given back: pen %d, ink %d", left("pen"), left("ink"))
	}
	var log []string
	for _, h := range all("basket_log") {
		log = append(log, flString(h["status"])+" by "+flString(h["by"])+" ("+flString(h["by_name"])+")")
	}
	if strings.Join(log, "; ") != "open by buyer (Asha); dropped by staff (Staff)" {
		t.Errorf("history says who: %v", log)
	}
	_, err = e.Transition(ctx, buyer, "baskets", flString(b["id"]), "state", "close", nil)
	flRefused(t, "a dropped basket", err, 409, "That is not possible now.")
}
