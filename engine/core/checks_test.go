package core

import (
	"errors"
	"testing"
)

// What a live Go app refuses that a field's or a collection's one sentence
// cannot say: a quick change's own checks, a request that changes nothing,
// a delivery code that is wrong, a refusal naming the row's state, a slug
// that cannot be made, an export's range that is too long.

const dukaanApp = `
app: dukaan
timezone: Asia/Kolkata
currency: INR
roles:
  owner: { from: staff }
  shopkeeper:
    from: shopkeepers
    match: [phone]
    scope: { shop: shop }
collections:
  shops:
    empty_message: "Change something about {name} first."
    fields:
      slug: { type: slug, from: name, unique: true, max_tries: 3, taken_message: "Choose a different name for {name}." }
      name: { type: text, required: "Enter the shop's name.", max: 80 }
      area: { type: text }
    access: { list: anyone, get: anyone, create: owner, update: owner }
  stalls:
    fields:
      slug: { type: slug, from: name, max_tries: 2 }
      name: { type: text, required: true }
    access: { list: anyone, create: owner, update: owner }
  shopkeepers:
    fields:
      shop: { type: ref, to: shops }
      name: { type: text }
      phone: { type: phone, unique: "{phone} is already {shop.name}'s shopkeeper." }
    access: { list: owner, create: owner }
  products:
    empty_message: true
    fields:
      shop: { type: ref, to: shops }
      name: { type: text, required: "Name the product for {shop.name}." }
      price: { type: money, min_exclusive: 0, message: "Enter a price above ₹0." }
      mrp: { type: money, optional: true }
      stock_count: { type: int, min: 0, default: 0 }
    rules:
      - check: "mrp == null || mrp >= price"
        message: "The MRP cannot be less than the price."
    access:
      list: anyone
      get: anyone
      create: owner
      update:
        owner: all
        shopkeeper: { where: "shop == me.scope.shop", fields: [stock_count] }
    actions:
      quick_change:
        by: [owner, shopkeeper]
        input:
          price: { type: money, optional: true }
          stock_count: { type: int, optional: true, min: 0, message: "Stock must be 0 or more." }
        empty_message: "Nothing to change."
        checks:
          - check: "input.price == null || input.price > 0"
            message: "Price 0 se zyada hona chahiye."
          - check: "input.price == null || mrp == null || input.price <= mrp"
            message: "Price MRP se zyada nahi ho sakta, {name} ka MRP {mrp} hai."
        set:
          price: "=input.price == null ? price : input.price"
          stock_count: "=input.stock_count == null ? stock_count : input.stock_count"
      restock:
        by: owner
        input: { by: { type: int, optional: true } }
        empty_message: true
        set: { stock_count: "=stock_count + input.by" }
      hide:
        by: owner
        input: { note: { type: text } }
        set: { stock_count: 0 }
  orders:
    fields:
      shop: { type: ref, to: shops }
      item: { type: text }
      fulfilment: { type: enum, values: [delivery, pickup], default: delivery }
      delivery_otp: { type: random_digits, length: 4 }
      cancel_reason: { type: text }
    flows:
      status:
        initial: pending
        refused: "{item} cannot move from {status} now."
        transitions:
          deliver:
            from: pending
            to: delivered
            by: owner
            input: { otp: { type: text, required: "Enter the customer's 4-digit OTP." } }
            checks:
              - check: "fulfilment != 'delivery' || input.otp == delivery_otp"
                message: "Customer ka 4 ank ka OTP galat hai."
          cancel:
            to: cancelled
            by:
              owner:
                from: pending
                refused: "This order is already {status} and cannot be cancelled."
                input: { reason: { type: text, required: "Why cancel the {item}?" } }
                checks:
                  - check: "input.reason.size() >= 3"
                    message: "Write a longer reason for {item} than '{input.reason}'."
                set: { cancel_reason: "=input.reason" }
          reopen: { from: cancelled, to: pending, by: owner }
    access: { list: owner, get: owner, create: owner }
exports:
  orders:
    from: orders
    by: owner
    range: { field: created_at, max_days: 31, message: "Choose the days from and to ({from} to {to}).", too_long: "Choose {max_days} days or fewer, not {from} to {to}." }
    columns: { Item: item, Status: status }
  orders_plain:
    from: orders
    by: owner
    range: { field: created_at, max_days: 366 }
    columns: { Item: item }
`

func dukaan(t *testing.T) (*harness, Me) {
	t.Helper()
	h := newHarness(t, dukaanApp, "owner@dukaan.in")
	return h, h.user("owner@dukaan.in", "Owner", "")
}

// refusedAt is refused, and the refusal is about field.
func refusedAt(t *testing.T, err error, status int, msg, field string) {
	t.Helper()
	refused(t, err, status, msg)
	var r *Refusal
	errors.As(err, &r)
	if r.Field != field {
		t.Fatalf("%q is about %q, want %q", r.Message, r.Field, field)
	}
}

func TestAnActionChecksItsInputInItsOwnWords(t *testing.T) {
	h, owner := dukaan(t)
	shop := h.create(owner, "shops", Record{"name": "Tanya Agency"})
	p := h.create(owner, "products", Record{"shop": shop["id"], "name": "Thums Up", "price": 40, "mrp": 45})
	id := p["id"].(string)
	act := func(in Record) (Record, error) { return h.e.Action(h.ctx, owner, "products", id, "quick_change", in) }

	// The quick change's own sentences, not the product form's.
	_, err := act(Record{"price": 0})
	refused(t, err, 400, "Price 0 se zyada hona chahiye.")
	_, err = act(Record{"price": -5})
	refused(t, err, 400, "Price 0 se zyada hona chahiye.")
	_, err = act(Record{"price": 50})
	refused(t, err, 400, "Price MRP se zyada nahi ho sakta, Thums Up ka MRP 45 hai.")
	// The form keeps its own: the collection's rule, and the field's.
	_, err = h.e.Update(h.ctx, owner, "products", id, Record{"price": 50})
	refused(t, err, 400, "The MRP cannot be less than the price.")
	_, err = h.e.Update(h.ctx, owner, "products", id, Record{"price": 0})
	refused(t, err, 400, "Enter a price above ₹0.")
	// An input's own check is before the action's checks.
	_, err = act(Record{"stock_count": -1})
	refusedAt(t, err, 400, "Stock must be 0 or more.", "stock_count")

	// Nothing sent: the action's sentence. Nulls and blanks are nothing.
	for _, in := range []Record{nil, {}, {"price": nil}, {"price": "", "stock_count": nil}, {"other": 5}} {
		_, err = act(in)
		refused(t, err, 400, "Nothing to change.")
	}
	if got := h.rowBy("products", "id", id); got["price"] != 40.0 || got["stock_count"] != int64(0) {
		t.Fatalf("a refused change changed the row: %v", got)
	}

	rec, err := act(Record{"price": 42})
	if err != nil || rec["price"] != 42.0 || rec["stock_count"] != int64(0) {
		t.Fatalf("a price within the MRP: %v %v", rec, err)
	}
	rec, err = act(Record{"stock_count": 7})
	if err != nil || rec["price"] != 42.0 || rec["stock_count"] != int64(7) {
		t.Fatalf("a stock alone: %v %v", rec, err)
	}

	// empty_message: true is the engine's sentence; an action without it
	// takes a request that sends nothing.
	_, err = h.e.Action(h.ctx, owner, "products", id, "restock", Record{})
	refused(t, err, 400, "Nothing to change.")
	if rec, err = h.e.Action(h.ctx, owner, "products", id, "hide", Record{}); err != nil || rec["stock_count"] != int64(0) {
		t.Fatalf("an action whose input may be left out: %v %v", rec, err)
	}

	// A person who may not take it is refused first.
	_, err = h.e.Action(h.ctx, anyone(), "products", id, "quick_change", Record{})
	refused(t, err, 403, "")
}

func TestAnUpdateThatChangesNothingIsRefused(t *testing.T) {
	h, owner := dukaan(t)
	shop := h.create(owner, "shops", Record{"name": "Tanya Agency"})
	p := h.create(owner, "products", Record{"shop": shop["id"], "name": "Thums Up", "price": 40})
	id := p["id"].(string)

	// The engine's sentence, and the collection's (its {pieces} the row's).
	for _, in := range []Record{nil, {}, {"nope": 1}, {"id": "x"}} {
		_, err := h.e.Update(h.ctx, owner, "products", id, in)
		refused(t, err, 400, "Nothing to change.")
	}
	_, err := h.e.Update(h.ctx, owner, "shops", shop["id"].(string), Record{})
	refused(t, err, 400, "Change something about Tanya Agency first.")

	// What the role may not change is nothing it sent.
	if _, err := h.e.Create(h.ctx, owner, "shopkeepers", Record{"shop": shop["id"], "name": "Tanya", "phone": "9876543210"}); err != nil {
		t.Fatal(err)
	}
	keeper := h.user("keeper@dukaan.in", "Tanya", "+919876543210")
	_, err = h.e.Update(h.ctx, keeper, "products", id, Record{"price": 1, "name": "Coke"})
	refused(t, err, 400, "Nothing to change.")
	if rec, err := h.e.Update(h.ctx, keeper, "products", id, Record{"price": 1, "stock_count": 3}); err != nil || rec["stock_count"] != int64(3) || rec["price"] != 40.0 {
		t.Fatalf("the field it may change, the other kept: %v %v", rec, err)
	}

	// A null is a change: the field is emptied, where its bounds allow
	// that (a price emptied is 0, which min_exclusive: 0 refuses).
	h.update(owner, "products", id, Record{"mrp": 45})
	if rec := h.update(owner, "products", id, Record{"mrp": nil}); rec["mrp"] != nil {
		t.Fatalf("mrp: null empties it: %v", rec)
	}
	_, err = h.e.Update(h.ctx, owner, "products", id, Record{"price": nil})
	refusedAt(t, err, 400, "Enter a price above ₹0.", "price")
	if got := h.rowBy("products", "id", id); got["price"] != 40.0 {
		t.Fatalf("a refused null changed the price: %v", got)
	}

	// A collection that does not say empty_message takes an update that
	// sends nothing, and answers the row as it is.
	stall := h.create(owner, "stalls", Record{"name": "Corner"})
	if rec, err := h.e.Update(h.ctx, owner, "stalls", stall["id"].(string), Record{}); err != nil || rec["name"] != "Corner" {
		t.Fatalf("an empty update where empty_message is not said: %v %v", rec, err)
	}

	// Who may not update it is told that, not that nothing changes.
	_, err = h.e.Update(h.ctx, anyone(), "products", id, Record{})
	refused(t, err, 403, "")
}

func TestAStepChecksItsInputApartFromItsRefusal(t *testing.T) {
	h, owner := dukaan(t)
	shop := h.create(owner, "shops", Record{"name": "Tanya Agency"})
	o := h.create(owner, "orders", Record{"shop": shop["id"], "item": "Thums Up"})
	id := o["id"].(string)
	otp := h.rowBy("orders", "id", id)["delivery_otp"].(string)
	wrong := "0000"
	if otp == wrong {
		wrong = "1111"
	}
	step := func(name string, in Record) (Record, error) {
		return h.e.Transition(h.ctx, owner, "orders", id, "status", name, in)
	}

	_, err := step("deliver", Record{})
	refusedAt(t, err, 400, "Enter the customer's 4-digit OTP.", "otp")
	_, err = step("deliver", Record{"otp": wrong})
	refused(t, err, 400, "Customer ka 4 ank ka OTP galat hai.")
	if got := h.rowBy("orders", "id", id); got["status"] != "pending" {
		t.Fatalf("a wrong code moved the order: %v", got["status"])
	}

	// The input's checks, with {pieces} of the input and the row.
	_, err = step("cancel", Record{})
	refusedAt(t, err, 400, "Why cancel the Thums Up?", "reason")
	_, err = step("cancel", Record{"reason": "no"})
	refused(t, err, 400, "Write a longer reason for Thums Up than 'no'.")

	rec, err := step("deliver", Record{"otp": otp})
	if err != nil || rec["status"] != "delivered" {
		t.Fatalf("the right code: %v %v", rec, err)
	}

	// Not possible now: 409, the refusal naming the row's state.
	_, err = step("cancel", Record{"reason": "too late"})
	refused(t, err, 409, "This order is already delivered and cannot be cancelled.")
	_, err = step("deliver", Record{"otp": otp})
	refused(t, err, 409, "Thums Up cannot move from delivered now.")
	_, err = step("reopen", nil)
	refused(t, err, 409, "Thums Up cannot move from delivered now.")
}

func TestASlugStopsTryingAndSaysSo(t *testing.T) {
	h, owner := dukaan(t)
	for _, want := range []string{"tanya-agency", "tanya-agency-2", "tanya-agency-3"} {
		if s := h.create(owner, "shops", Record{"name": "Tanya Agency"}); s["slug"] != want {
			t.Fatalf("slug %v, want %s", s["slug"], want)
		}
	}
	_, err := h.e.Create(h.ctx, owner, "shops", Record{"name": "Tanya Agency"})
	refusedAt(t, err, 409, "Choose a different name for Tanya Agency.", "name")
	if n := len(h.rows("shops")); n != 3 {
		t.Fatalf("%d shops", n)
	}
	// Unset, the engine's sentence.
	h.create(owner, "stalls", Record{"name": "Chai"})
	h.create(owner, "stalls", Record{"name": "Chai"})
	_, err = h.e.Create(h.ctx, owner, "stalls", Record{"name": "Chai"})
	refusedAt(t, err, 409, "Choose a different name.", "name")
}

func TestAFieldsSentencesReadTheRow(t *testing.T) {
	h, owner := dukaan(t)
	shop := h.create(owner, "shops", Record{"name": "Tanya Agency"})
	// required, about the row as sent
	_, err := h.e.Create(h.ctx, owner, "products", Record{"shop": shop["id"], "price": 5})
	refusedAt(t, err, 400, "Name the product for Tanya Agency.", "name")
	// unique, about the row as made
	h.create(owner, "shopkeepers", Record{"shop": shop["id"], "phone": "9876543210"})
	_, err = h.e.Create(h.ctx, owner, "shopkeepers", Record{"shop": shop["id"], "phone": "98765 43210"})
	refusedAt(t, err, 409, "+919876543210 is already Tanya Agency's shopkeeper.", "phone")
	// A sentence with no {piece} is as written.
	_, err = h.e.Create(h.ctx, owner, "shops", Record{})
	refusedAt(t, err, 400, "Enter the shop's name.", "name")
}

func TestAnExportsRangeSaysWhatIsWrong(t *testing.T) {
	h, owner := dukaan(t)
	_, err := h.e.Export(h.ctx, owner, "orders", Record{"from": "2026-11-01", "to": "2026-12-15"})
	refused(t, err, 400, "Choose 31 days or fewer, not 2026-11-01 to 2026-12-15.")
	_, err = h.e.Export(h.ctx, owner, "orders", Record{"from": "2026-11-02"})
	refused(t, err, 400, "Choose the days from and to (2026-11-02 to ).")
	if _, err := h.e.Export(h.ctx, owner, "orders", Record{"from": "2026-11-01", "to": "2026-11-30"}); err != nil {
		t.Fatal(err)
	}
	// Unset, the engine's.
	_, err = h.e.Export(h.ctx, owner, "orders_plain", Record{"from": "2025-01-01", "to": "2026-11-30"})
	refused(t, err, 400, "Choose a range of one year or less.")
}

func TestAStepsChecksAreItsTermsOwn(t *testing.T) {
	h := newHarness(t, `
app: x
roles:
  owner: { from: staff }
collections:
  jobs:
    fields: { code: text, note: text }
    flows:
      state:
        initial: open
        transitions:
          close:
            to: closed
            from: open
            input: { code: { type: text } }
            checks:
              - { check: "input.code == 'ok'", message: "Wrong code." }
            by:
              owner: {}
              anyone: { checks: [] }
    access: { list: anyone, get: [owner, anyone], create: owner }
`, "owner@x.in")
	owner := h.user("owner@x.in", "Owner", "")
	a := h.create(owner, "jobs", Record{"note": "a"})
	_, err := h.e.Transition(h.ctx, owner, "jobs", a["id"].(string), "state", "close", Record{"code": "no"})
	refused(t, err, 400, "Wrong code.")
	b := h.create(owner, "jobs", Record{"note": "b"})
	rec, err := h.e.Transition(h.ctx, anyone(), "jobs", b["id"].(string), "state", "close", Record{"code": "no"})
	if err != nil || rec["state"] != "closed" {
		t.Fatalf("terms with checks: [] take none of the transition's: %v %v", rec, err)
	}
}

func TestACheckoutsSentencesReadTheOrder(t *testing.T) {
	h := newHarness(t, `
app: x
roles:
  buyer: { from: signed_in, profile: buyers }
collections:
  buyers:
    profile_of: users
    fields: { name: text }
  goods:
    fields: { name: text, price: money, on: { type: bool, default: true } }
    access: { list: { anyone: { where: on } }, get: { anyone: { where: on } } }
    seed: [{ name: Pen, price: 10 }, { name: Gone, price: 5, on: false }]
  baskets:
    fields:
      buyer: { type: ref, to: buyers }
      label: { type: text }
    checkout:
      by: buyer
      lines:
        into: basket_lines
        product: goods
        snapshot: [name]
        unavailable: "{label}: an item is gone."
        invalid: "{input.label}: that cart is not right."
  basket_lines:
    fields:
      basket: { type: ref, to: baskets, on_delete: cascade }
      good: { type: ref, to: goods }
      quantity: { type: int }
      name: { type: text }
    access: { via: basket }
`)
	buyer := h.user("b@x.in", "B", "")
	var gone string
	for _, r := range h.rows("goods") {
		if r["name"] == "Gone" {
			gone = r["id"].(string)
		}
	}
	_, err := h.e.Checkout(h.ctx, buyer, "baskets", Record{"label": "Mine", "items": []any{map[string]any{"product": gone, "qty": 1}}})
	refused(t, err, 409, "Mine: an item is gone.")
	_, err = h.e.Checkout(h.ctx, buyer, "baskets", Record{"label": "Mine", "items": "pens"})
	refused(t, err, 400, "Mine: that cart is not right.")
}
