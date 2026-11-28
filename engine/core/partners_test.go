package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

// A partner portal moved from a Go app (testdata/partners.app.yaml): a
// role matched by the RAK Kit user who applied, with a condition on that
// row; the row's id in me.scope; an approval that makes a shop in the same
// step, or links the one there is; a first-come claim; and each person's
// own rows, whatever their status.

func partners(t *testing.T) *harness {
	t.Helper()
	src, err := os.ReadFile("../testdata/partners.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return newHarness(t, string(src), "owner@test.in")
}

// again is me read afresh, as the next request reads them.
func (h *harness) again(me Me) Me {
	h.t.Helper()
	m, err := h.e.Me(h.ctx, me.User)
	if err != nil {
		h.t.Fatal(err)
	}
	return m
}

func (h *harness) step(me Me, coll, id, flow, step string, in Record) (Record, error) {
	return h.e.Transition(h.ctx, me, coll, id, flow, step, in)
}

func (h *harness) act(me Me, coll, id, action string, in Record) (Record, error) {
	return h.e.Action(h.ctx, me, coll, id, action, in)
}

func TestARoleIsMatchedByTheUserWhoAppliedAndItsWhere(t *testing.T) {
	h := partners(t)
	owner := h.user("owner@test.in", "Owner", "")
	asha := h.user("asha@gmail.com", "Asha", "") // Google: no phone
	if strings.Join(asha.Roles, ",") != "member,anyone" {
		t.Fatalf("before she applies: %v", asha.Roles)
	}
	acct := h.create(asha, "partner_accounts", Record{"role": "delivery", "name": "Asha", "phone": "98111 11111 (eve)"})
	if acct["user"] != asha.User.ID || acct["status"] != "pending" {
		t.Fatalf("her request: %v", acct)
	}
	// A request that names another person is still hers: the engine fills
	// the user, a request never does.
	if _, err := h.e.Create(h.ctx, asha, "partner_accounts", Record{"role": "delivery", "name": "Asha", "phone": "1", "user": "someone-else"}); err == nil {
		t.Fatal("a second request is refused")
	} else {
		refused(t, err, 409, "You have already applied. We will call you soon.")
	}
	if got := h.again(asha); got.Has("delivery") {
		t.Fatalf("a pending request is no partner: %v", got.Roles)
	}
	if _, err := h.step(owner, "partner_accounts", fmt.Sprint(acct["id"]), "status", "approve", nil); err != nil {
		t.Fatal(err)
	}
	asha = h.again(asha)
	if !asha.Has("delivery") || asha.Has("shopkeeper") || asha.Scope["partner"] != acct["id"] {
		t.Fatalf("approved: %v %v", asha.Roles, asha.Scope)
	}
	// Someone else with her phone is not her.
	other := h.user("other@test.in", "Other", "+919811111111")
	if other.Has("delivery") {
		t.Fatalf("matched by a phone the row never held: %v", other.Roles)
	}
}

func TestARolesWhereReadByRowsWhenTheStoreCannot(t *testing.T) {
	src := `
app: w
roles:
  member: { from: members, match: [user], where: "team.active && status == 'on'", scope: { member: id, team: team } }
  person: { from: signed_in }
collections:
  teams:
    fields: { name: text, active: { type: bool, default: true } }
    access: { create: person }
  members:
    owner: { field: user, is: me.id }
    fields:
      user: { type: user }
      team: { type: ref, to: teams }
      status: { type: enum, values: [on, off], default: "on" }
    access: { list: person, create: person, update: person }
`
	h := newHarness(t, src)
	p := h.user("p@test.in", "P", "")
	off := h.create(p, "teams", Record{"name": "Off", "active": false})
	on := h.create(p, "teams", Record{"name": "On"})
	h.create(p, "members", Record{"team": off["id"]})
	if h.again(p).Has("member") {
		t.Fatal("a member of an inactive team")
	}
	second := h.create(p, "members", Record{"team": on["id"]})
	got := h.again(p)
	if !got.Has("member") || got.Scope["member"] != second["id"] || got.Scope["team"] != on["id"] {
		t.Fatalf("the row the where holds for: %v %v", got.Roles, got.Scope)
	}
	h.update(p, "members", fmt.Sprint(second["id"]), Record{"status": "off"})
	if h.again(p).Has("member") {
		t.Fatal("a member whose row is off")
	}
}

func TestAnApprovalMakesAShopOrLinksOne(t *testing.T) {
	h := partners(t)
	owner := h.user("owner@test.in", "Owner", "")
	tanya := h.create(owner, "shops", Record{"name": "Tanya Agency"})

	mehta := h.user("mehta@gmail.com", "Mehta", "")
	req := h.create(mehta, "partner_accounts", Record{"role": "shopkeeper", "name": "Mehta", "phone": "98", "shop_name": "Mehta Store"})
	// A shopkeeper names a shop, or chooses one.
	gupta := h.user("gupta@gmail.com", "Gupta", "")
	if _, err := h.e.Create(h.ctx, gupta, "partner_accounts", Record{"role": "shopkeeper", "name": "Gupta", "phone": "98"}); err == nil {
		t.Fatal("a shopkeeper with no shop")
	} else {
		refused(t, err, 400, "Name your shop, or choose the shop you keep.")
	}
	greq := h.create(gupta, "partner_accounts", Record{"role": "shopkeeper", "name": "Gupta", "phone": "98", "shop_name": "Gupta Kirana"})

	before := len(h.rows("shops"))
	got, err := h.step(owner, "partner_accounts", fmt.Sprint(req["id"]), "status", "approve", nil)
	if err != nil {
		t.Fatal(err)
	}
	shops := h.rows("shops")
	if len(shops) != before+1 {
		t.Fatalf("the approval makes one shop: %d → %d", before, len(shops))
	}
	shop := h.rowBy("shops", "name", "Mehta Store")
	if shop["slug"] != "mehta-store" || shop["is_open"] != false || shop["opens_at"] != "07:00" || shop["closes_at"] != "22:00" {
		t.Fatalf("the shop made: %v", shop)
	}
	if got["shop"] != shop["id"] || got["status"] != "approved" || got["decided_at"] == nil {
		t.Fatalf("the request linked to it: %v", got)
	}
	mehta = h.again(mehta)
	if !mehta.Has("shopkeeper") || mehta.Scope["shop"] != shop["id"] || mehta.Scope["partner"] != req["id"] {
		t.Fatalf("Mehta keeps it: %v %v", mehta.Roles, mehta.Scope)
	}
	// They open their shop; not another's.
	h.update(mehta, "shops", fmt.Sprint(shop["id"]), Record{"is_open": true})
	if _, err := h.e.Update(h.ctx, mehta, "shops", fmt.Sprint(tanya["id"]), Record{"is_open": false}); err == nil {
		t.Fatal("Mehta changed Tanya's shop")
	}

	// The second time it is refused in the flow's words, nothing made.
	if _, err := h.step(owner, "partner_accounts", fmt.Sprint(req["id"]), "status", "approve", nil); err == nil {
		t.Fatal("approved twice")
	} else {
		refused(t, err, 409, "This request is already approved.")
	}
	// The owner links a shop that is there: no shop made.
	if greq, err = h.step(owner, "partner_accounts", fmt.Sprint(greq["id"]), "status", "approve", Record{"shop": tanya["id"]}); err != nil {
		t.Fatal(err)
	}
	if len(h.rows("shops")) != before+1 || greq["shop"] != tanya["id"] {
		t.Fatalf("linked, none made: %d shops, %v", len(h.rows("shops")), greq["shop"])
	}
	// A delivery partner's approval makes no shop.
	ravi := h.user("", "Ravi", "+919822222222")
	r := h.create(ravi, "partner_accounts", Record{"role": "delivery", "name": "Ravi", "phone": "9822222222"})
	if r, err = h.step(owner, "partner_accounts", fmt.Sprint(r["id"]), "status", "approve", nil); err != nil || r["shop"] != nil {
		t.Fatalf("a delivery partner: %v %v", r, err)
	}
	if len(h.rows("shops")) != before+1 {
		t.Fatal("a shop made for a delivery partner")
	}
}

func TestARowAStepCannotMakeRefusesTheStep(t *testing.T) {
	src := `
app: c
roles:
  owner: { from: staff }
collections:
  shops:
    fields:
      slug: { type: slug, from: name, unique: true, max_tries: 1, taken_message: "{name} is a shop already." }
      name: { type: text, required: "Enter the shop's name." }
    rules:
      - check: "name != 'Closed'"
        message: "That name is not allowed."
    access: { list: owner, create: owner }
  requests:
    fields:
      shop_name: text
      shop: { type: ref, to: shops, optional: true }
      note: text
    flows:
      status:
        initial: pending
        transitions:
          approve:
            from: pending
            to: approved
            by: owner
            create:
              s: { into: shops, set: { name: "=shop_name" } }
            set: { shop: "=created.s", note: "=created.s.slug" }
    access: { list: owner, get: owner, create: owner }
`
	h := newHarness(t, src, "owner@test.in")
	owner := h.user("owner@test.in", "Owner", "")
	for _, c := range []struct {
		name, msg string
		status    int
	}{
		{"", "Enter the shop's name.", 400},
		{"Closed", "That name is not allowed.", 400},
		{"Tanya", "", 0},
		{"Tanya", "Tanya is a shop already.", 409},
	} {
		req := h.create(owner, "requests", Record{"shop_name": c.name})
		got, err := h.step(owner, "requests", fmt.Sprint(req["id"]), "status", "approve", nil)
		if c.status == 0 {
			if err != nil || got["status"] != "approved" || got["note"] != "tanya" || got["shop"] == nil {
				t.Fatalf("made: %v %v", got, err)
			}
			continue
		}
		refused(t, err, c.status, c.msg)
		if row := h.get(owner, "requests", fmt.Sprint(req["id"])); row["status"] != "pending" {
			t.Fatalf("a refused step moved the row: %v", row)
		}
	}
	if n := len(h.rows("shops")); n != 1 {
		t.Fatalf("nothing of a refused step is kept: %d shops", n)
	}
}

func TestAFirstComeClaimAndItsOwnersMoves(t *testing.T) {
	h := partners(t)
	owner := h.user("owner@test.in", "Owner", "")
	shop := h.create(owner, "shops", Record{"name": "Tanya Agency"})
	partner := func(email string) Me {
		p := h.user(email, email, "")
		r := h.create(p, "partner_accounts", Record{"role": "delivery", "name": email, "phone": "9"})
		if _, err := h.step(owner, "partner_accounts", fmt.Sprint(r["id"]), "status", "approve", nil); err != nil {
			t.Fatal(err)
		}
		return h.again(p)
	}
	b, c := partner("b@test.in"), partner("c@test.in")
	order := func(fulfilment, pay string, total float64) string {
		o := h.create(owner, "orders", Record{"shop": shop["id"], "customer_name": "Ramesh", "fulfilment": fulfilment, "payment_method": pay, "grand_total": total})
		if _, err := h.step(owner, "orders", fmt.Sprint(o["id"]), "status", "pack", nil); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(o["id"])
	}
	o1, o2, o3 := order("delivery", "cod", 120), order("delivery", "upi", 80), order("pickup", "cod", 50)
	if got := joined(h.list(b, "orders", ListQuery{}), "id"); got != o2+","+o1 {
		t.Fatalf("B sees what waits for a partner: %s", got)
	}
	if can := h.get(b, "orders", o1)[CanKey].(RowCan); strings.Join(can.Actions, ",") != "take" {
		t.Fatalf("B may take it: %+v", can)
	}
	got, err := h.act(b, "orders", o1, "take", nil)
	if err != nil || got["delivery_partner"] != b.Scope["partner"] || got["taken_at"] == nil {
		t.Fatalf("B takes it: %v %v", got, err)
	}
	_, err = h.act(c, "orders", o1, "take", nil)
	refused(t, err, 409, "Another partner has taken this order.")
	if can := h.get(c, "orders", o1)[CanKey].(RowCan); len(can.Actions) != 0 {
		t.Fatalf("C is not offered B's order: %+v", can)
	}
	_, err = h.act(c, "orders", o3, "take", nil)
	refused(t, err, 404, "") // a pickup is no partner's to see
	_, err = h.step(c, "orders", o1, "status", "out", nil)
	refused(t, err, 409, "This order is not yours: take it first.")
	if _, err := h.step(b, "orders", o1, "status", "out", nil); err != nil {
		t.Fatal(err)
	}
	if got, err = h.step(b, "orders", o1, "status", "delivered", nil); err != nil || got["delivered_at"] == nil {
		t.Fatalf("B delivers it: %v %v", got, err)
	}
	if got := joined(h.list(c, "orders", ListQuery{}), "id"); got != o2 {
		t.Fatalf("C sees what still waits: %s", got)
	}
	if got := joined(h.list(b, "orders", ListQuery{Filter: "mine"}), "id"); got != o1 {
		t.Fatalf("B's own: %s", got)
	}
	if got := joined(h.list(owner, "orders", ListQuery{Eq: map[string]any{"delivery_partner": b.Scope["partner"]}}), "id"); got != o1 {
		t.Fatalf("the owner's tab of B: %s", got)
	}
	// Someone whose request is pending takes nothing.
	d := h.user("d@test.in", "D", "")
	h.create(d, "partner_accounts", Record{"role": "delivery", "name": "D", "phone": "9"})
	_, err = h.act(h.again(d), "orders", o2, "take", nil)
	refused(t, err, 403, "")

	rep, err := h.e.Report(h.ctx, b, "deliveries", nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep["taken_today"] != int64(1) || rep["delivered_today"] != int64(1) || fmt.Sprint(rep["cod_cash_today"]) != "120" {
		t.Fatalf("B's day: %v", rep)
	}
	if rep, _ = h.e.Report(h.ctx, c, "deliveries", nil); rep["taken_today"] != int64(0) || fmt.Sprint(rep["cod_cash_today"]) != "0" {
		t.Fatalf("C's day: %v", rep)
	}
	all, err := h.e.Report(h.ctx, owner, "deliveries", nil)
	if err != nil {
		t.Fatal(err)
	}
	ps := all["partners"].([]Record)
	if len(ps) != 2 || fmt.Sprint(ps[0]["delivered_today"]) != "1" || fmt.Sprint(ps[0]["cod_cash_today"]) != "120" {
		t.Fatalf("the owner's partners: %v", ps)
	}
	if one, _ := h.e.Report(h.ctx, owner, "deliveries", Record{"partner": c.Scope["partner"]}); one["taken_today"] != int64(0) {
		t.Fatalf("the owner's tab of C: %v", one)
	}
	view, err := h.e.View(h.ctx, b, "delivery_board")
	if err != nil {
		t.Fatal(err)
	}
	if got := joined(view["orders"], "id"); got != o2+","+o1 {
		t.Fatalf("B's board: %s", got)
	}
}

func TestEachPersonReadsTheirOwnRequestAndWhoTheyAre(t *testing.T) {
	h := partners(t)
	owner := h.user("owner@test.in", "Owner", "")
	state := func(me Me) string {
		t.Helper()
		r, err := h.e.Report(h.ctx, me, "partner_me", nil)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(r["state"])
	}
	nina := h.user("nina@test.in", "Nina", "")
	if state(nina) != "new" || state(owner) != "owner" {
		t.Fatalf("new %s, owner %s", state(nina), state(owner))
	}
	req := h.create(nina, "partner_accounts", Record{"role": "delivery", "name": "Nina", "phone": "9"})
	other := h.user("om@test.in", "Om", "")
	h.create(other, "partner_accounts", Record{"role": "delivery", "name": "Om", "phone": "9"})
	if got := joined(h.list(nina, "partner_accounts", ListQuery{}), "name"); got != "Nina" {
		t.Fatalf("Nina reads her own alone: %s", got)
	}
	if got := len(h.list(owner, "partner_accounts", ListQuery{})); got != 2 {
		t.Fatalf("the owner reads every request: %d", got)
	}
	if _, err := h.e.Get(h.ctx, nina, "partner_accounts", fmt.Sprint(h.rowBy("partner_accounts", "name", "Om")["id"])); err == nil {
		t.Fatal("Nina read Om's request")
	}
	if state(nina) != "pending" {
		t.Fatalf("pending: %s", state(nina))
	}
	if _, err := h.step(owner, "partner_accounts", fmt.Sprint(req["id"]), "status", "reject", Record{"reason": "No bike yet"}); err != nil {
		t.Fatal(err)
	}
	r, _ := h.e.Report(h.ctx, nina, "partner_me", nil)
	acct := r["account"].([]Record)
	if r["state"] != "rejected" || len(acct) != 1 || acct[0]["reject_reason"] != "No bike yet" {
		t.Fatalf("rejected: %v", r)
	}
	// Their own: not the owner's staff.
	if StaffOf(h.e.App, nina) {
		t.Fatal("an applicant keeps the app")
	}
	doc := h.e.Schema(nina)
	for _, c := range doc.Collections {
		if c.Name != "partner_accounts" {
			continue
		}
		if !c.Own {
			t.Fatal("partner_accounts is not Nina's own")
		}
		for _, f := range c.Fields {
			if f.Name == "user" && (f.Type != "user" || !f.Readonly) {
				t.Fatalf("the user field: %+v", f)
			}
		}
	}
}

func TestRowsOwnedByTheUserWithNoProfile(t *testing.T) {
	src := `
app: o
timezone: Asia/Kolkata
roles:
  owner: { from: staff }
  person: { from: signed_in }
collections:
  products:
    fields: { name: text, price: money, stock: { type: int, default: 10 } }
    access: { list: anyone, get: anyone }
    seed: [{ name: Tea, price: 10 }]
  notes:
    owner: { field: author, is: me.id }
    fields:
      author: { type: user }
      text: { type: text, required: true }
      pinned: { type: bool, one_per_owner: true }
    limits: { per_owner: { max: 2, message: "Two notes at most." } }
    access: { list: [person, owner], get: [person, owner], create: person, update: person, delete: person }
  orders:
    owner: { field: buyer, is: me.id }
    fields:
      buyer: { type: user }
      code: { type: sequence, prefix: "O-" }
    checkout:
      by: person
      lines: { into: order_lines, product: products, snapshot: [name, price] }
      totals: { total: "lines.map(l, l.price * l.qty).sum()" }
      answer: [code]
    access: { list: person, get: person }
  order_lines:
    fields:
      order: { type: ref, to: orders, on_delete: cascade }
      product: { type: ref, to: products }
      name: text
      price: money
      quantity: { type: int, min: 1 }
    access: { via: order }
`
	h := newHarness(t, src, "owner@test.in")
	owner := h.user("owner@test.in", "Owner", "")
	a, b := h.user("a@test.in", "A", ""), h.user("b@test.in", "B", "")
	first := h.create(a, "notes", Record{"text": "one"})
	h.create(b, "notes", Record{"text": "theirs"})
	if first["author"] != a.User.ID || first["pinned"] != true {
		t.Fatalf("A's first note: %v", first)
	}
	second := h.create(a, "notes", Record{"text": "two", "pinned": true})
	if _, err := h.e.Create(h.ctx, a, "notes", Record{"text": "three"}); err == nil {
		t.Fatal("a third note")
	} else {
		refused(t, err, 409, "Two notes at most.")
	}
	if got := joined(h.list(a, "notes", ListQuery{}), "text"); got != "one,two" {
		t.Fatalf("A's own: %s", got)
	}
	if h.get(a, "notes", fmt.Sprint(first["id"]))["pinned"] != false || second["pinned"] != true {
		t.Fatal("one of A's notes pinned")
	}
	if len(h.list(owner, "notes", ListQuery{})) != 3 {
		t.Fatal("the owner reads every note")
	}
	if _, err := h.e.Update(h.ctx, b, "notes", fmt.Sprint(first["id"]), Record{"text": "x"}); err == nil {
		t.Fatal("B changed A's note")
	}
	tea := h.rowBy("products", "name", "Tea")["id"]
	placed, err := h.e.Checkout(h.ctx, a, "orders", Record{"items": []any{map[string]any{"product": tea, "qty": 2}}})
	if err != nil {
		t.Fatal(err)
	}
	o := h.get(a, "orders", fmt.Sprint(placed["id"]))
	if o["buyer"] != a.User.ID || fmt.Sprint(o["total"]) != "20" {
		t.Fatalf("A's order: %v", o)
	}
	if len(h.list(b, "orders", ListQuery{})) != 0 {
		t.Fatal("B reads A's order")
	}
	if StaffOf(h.e.App, a) {
		t.Fatal("a person whose writes are their own keeps the app")
	}
}

// TestALimitOfUserOwnedRowsHoldsUnderARace: a person's rows owned by their
// RAK Kit user have no profile row to lock, so their limit is held by a
// lock of the person's own: of many creates at once, the limit's number
// are made. Postgres only (mem runs one transaction at a time).
func TestALimitOfUserOwnedRowsHoldsUnderARace(t *testing.T) {
	if !pgtest.Enabled() {
		t.Skip("Postgres only: ENGINE_TEST_PG=1")
	}
	app, err := spec.Parse([]byte(`
app: race
roles:
  person: { from: signed_in }
collections:
  notes:
    owner: { field: author, is: me.id }
    fields:
      author: { type: user }
      text: text
    limits: { per_owner: { max: 2, message: "Two notes at most." } }
    access: { list: person, create: person }
`))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e, err := New(app, flTestDB(t, time.Now), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Boot(ctx); err != nil {
		t.Fatal(err)
	}
	me, err := e.Me(ctx, User{ID: "00000000-0000-4000-8000-000000000001", Email: "a@test.in"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	made, limited := 0, 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := e.Create(ctx, me, "notes", Record{"text": fmt.Sprint(i)})
			mu.Lock()
			defer mu.Unlock()
			var r *Refusal
			switch {
			case err == nil:
				made++
			case errors.As(err, &r) && r.Status == 409 && r.Message == "Two notes at most.":
				limited++
			default:
				t.Errorf("a create: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if made != 2 || limited != 6 {
		t.Fatalf("made %d, limited %d", made, limited)
	}
}
