package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// importApp is a shop whose records come in from an app it replaces:
// customers who sign in (a profile), their orders (a sequence, a flow with
// history), categories by slug, and bookings owned by the RAK Kit user.
const importApp = `
app: import-shop
timezone: Asia/Kolkata
currency: INR
roles:
  owner: { from: staff }
  customer: { from: signed_in, profile: customers }
collections:
  categories:
    key: slug
    fields:
      slug: { type: slug }
      name: { type: text, required: true }
    access: { list: anyone, get: anyone, create: owner }
  customers:
    profile_of: users
    fields:
      name: { type: text }
      phone: { type: phone, unique: true }
      email: { type: email }
      city: { type: text }
    access: { list: owner, get: { customer: { where: "id == me.profile" }, owner: all } }
  orders:
    key: order_code
    owner: { field: customer, is: me.profile }
    fields:
      order_code: { type: sequence, prefix: "AD-", start: 1001 }
      customer: { type: ref, to: customers, required: true }
      category: { type: ref, to: categories }
      amount: { type: money, min: 0 }
      placed_at: { type: timestamp }
    rules:
      - { check: "amount < 100000", message: "An order is under one lakh." }
    access: { list: [customer, owner], get: [customer, owner], create: customer }
    flows:
      status:
        initial: pending
        history: order_events
        transitions:
          deliver: { from: pending, to: delivered, by: owner }
  order_events:
    fields:
      order: { type: ref, to: orders, on_delete: cascade }
      status: { type: text }
      at: { type: timestamp, default: "=now" }
    access: { via: order }
  bookings:
    owner: { field: user, is: me.id }
    fields:
      user: { type: user }
      service: { type: text, required: "Choose the service." }
      at: { type: timestamp }
    access: { list: [customer, owner], create: customer }
`

// fakePeople is RAK Kit's users as a map, for imports.
type fakePeople struct {
	mu    sync.Mutex
	users map[string]string // email or phone -> id
	made  int
}

func (p *fakePeople) ImportUser(_ context.Context, name, email, phone string) (string, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.users == nil {
		p.users = map[string]string{}
	}
	for _, k := range []string{email, phone} {
		if id, ok := p.users[k]; ok && k != "" {
			return id, false, nil
		}
	}
	p.made++
	id := fmt.Sprintf("00000000-0000-4000-9000-%012d", p.made)
	for _, k := range []string{email, phone} {
		if k != "" {
			p.users[k] = id
		}
	}
	return id, true, nil
}

// signIn is the person of the imported phone, signed in as RAK Kit's
// user the import made for them.
func (h *harness) signIn(people *fakePeople, phone string) Me {
	h.t.Helper()
	me, err := h.e.Me(h.ctx, User{ID: people.users[phone], Phone: phone})
	if err != nil {
		h.t.Fatalf("Me(%s): %v", phone, err)
	}
	return me
}

func (h *harness) importRows(b ImportBatch, people People) ImportResult {
	h.t.Helper()
	res, err := h.e.ImportRows(h.ctx, b, people)
	if err != nil {
		h.t.Fatalf("ImportRows %s: %v", b.Collection, err)
	}
	return res
}

func customersBatch() ImportBatch {
	return ImportBatch{Import: "imp-1", Collection: "customers", Rows: []ImportRow{
		{N: 2, Source: "c-1", Values: Record{"name": "Asha Rao", "phone": "98765 43210", "email": "Asha@Example.in", "city": "Pune"}},
		{N: 3, Source: "c-2", Values: Record{"name": "Ravi Kumar", "phone": "+91 91234 56789"}},
		{N: 4, Source: "c-3", Values: Record{"name": "No Contact", "city": "Goa"}},
	}}
}

func TestImportMakesProfilesThePeopleSignInTo(t *testing.T) {
	h := newHarness(t, importApp, "owner@test.in")
	people := &fakePeople{}
	res := h.importRows(customersBatch(), people)
	if res.Made != 2 || res.Changed != 0 || res.UsersMade != 2 {
		t.Fatalf("made %d changed %d users %d, want 2, 0, 2", res.Made, res.Changed, res.UsersMade)
	}
	if len(res.Errors) != 1 || res.Errors[0].N != 4 || !strings.Contains(res.Errors[0].Error, "email or a mobile number") {
		t.Fatalf("errors %+v, want row 4's: it names no one to sign in", res.Errors)
	}
	rows := h.rows("customers")
	if len(rows) != 2 {
		t.Fatalf("customers %v", rows)
	}
	if rows[0]["phone"] != "+919876543210" || rows[0]["email"] != "asha@example.in" || rows[0]["user"] == "" {
		t.Fatalf("Asha's row %v: the phone, the email and the user as stored", rows[0])
	}
	// Asha signs in with her phone: her profile is the imported row.
	me, err := h.e.Me(h.ctx, User{ID: people.users["+919876543210"], Phone: "+919876543210", Name: "Asha"})
	if err != nil {
		t.Fatal(err)
	}
	if me.Profile != rows[0]["id"] {
		t.Fatalf("signed in, Asha's profile is %q, want the imported %v", me.Profile, rows[0]["id"])
	}
	if n := len(h.rows("customers")); n != 2 {
		t.Fatalf("signing in made a second profile: %d customers", n)
	}
}

func TestImportOrdersKeepTheirCodesStatesAndTimesAndFireNothing(t *testing.T) {
	h := newHarness(t, importApp, "owner@test.in")
	people := &fakePeople{}
	h.importRows(ImportBatch{Import: "imp-1", Collection: "categories", Rows: []ImportRow{
		{N: 2, Source: "cat-9", Values: Record{"slug": "sweets", "name": "Sweets"}},
	}}, people)
	h.importRows(customersBatch(), people)
	res := h.importRows(ImportBatch{Import: "imp-1", Collection: "orders",
		Refs: map[string]string{"customer": RefBySource, "category": RefBySource},
		Rows: []ImportRow{
			{N: 2, Source: "o-1", Values: Record{"order_code": "AD-1042", "customer": "c-1", "category": "cat-9", "amount": 450.5,
				"status": "delivered", "created_at": "2025-03-04T10:00:00+05:30", "placed_at": "2025-03-04T10:00:00+05:30"}},
			{N: 3, Source: "o-2", Values: Record{"order_code": "AD-1043", "customer": "c-2", "amount": "abc"}},
			{N: 4, Source: "o-3", Values: Record{"order_code": "AD-1044", "customer": "c-404", "amount": 10}},
			{N: 5, Source: "o-4", Values: Record{"order_code": "AD-1045", "customer": "c-2", "amount": 200000}},
			{N: 6, Source: "o-5", Values: Record{"order_code": "AD-1046", "customer": "c-2", "amount": 99, "status": "lost"}},
			{N: 7, Source: "o-6", Values: Record{"order_code": "AD-1047", "customer": "c-2", "colour": "red"}},
		}}, people)
	if res.Made != 1 {
		t.Fatalf("made %d, want 1; errors %+v", res.Made, res.Errors)
	}
	want := map[int]string{3: "amount", 4: "customer", 5: "", 6: "status", 7: "colour"}
	if len(res.Errors) != len(want) {
		t.Fatalf("errors %+v", res.Errors)
	}
	for _, e := range res.Errors {
		f, ok := want[e.N]
		if !ok || e.Field != f || e.Error == "" {
			t.Errorf("row %d's error %+v, want one about %q", e.N, e, f)
		}
	}
	orders := h.rows("orders")
	o := orders[0]
	if o["order_code"] != "AD-1042" || o["status"] != "delivered" || o["amount"] != 450.5 || o["category"] != "sweets" {
		t.Fatalf("order %v", o)
	}
	if at := o["created_at"].(time.Time); !at.Equal(time.Date(2025, 3, 4, 4, 30, 0, 0, time.UTC)) {
		t.Fatalf("created_at %v, want the old app's", at)
	}
	if ev := h.rows("order_events"); len(ev) != 0 {
		t.Fatalf("an import writes no flow history: %v", ev)
	}
	// The next order made takes the number after the imported ones.
	me := h.signIn(people, "+919876543210")
	made := h.create(me, "orders", Record{"amount": 10})
	if made["order_code"] != "AD-1043" {
		t.Fatalf("the next order is %v, want AD-1043", made["order_code"])
	}
}

func TestImportSentTwiceWritesEachRowOnce(t *testing.T) {
	h := newHarness(t, importApp, "owner@test.in")
	people := &fakePeople{}
	h.importRows(customersBatch(), people)
	res := h.importRows(customersBatch(), people)
	if res.Made != 0 || res.Changed != 2 || res.UsersMade != 0 {
		t.Fatalf("again: made %d changed %d users %d, want 0, 2, 0", res.Made, res.Changed, res.UsersMade)
	}
	if n := len(h.rows("customers")); n != 2 {
		t.Fatalf("%d customers, want 2", n)
	}
}

func TestImportUpsertsByAKeyAndUndoPutsItBack(t *testing.T) {
	h := newHarness(t, importApp, "owner@test.in")
	owner := h.user("owner@test.in", "Owner", "")
	h.create(owner, "categories", Record{"slug": "sweets", "name": "Sweets"})
	people := &fakePeople{}
	// The categories are upserted by their key, slug; a new one is made.
	res := h.importRows(ImportBatch{Import: "imp-2", Collection: "categories", Rows: []ImportRow{
		{N: 2, Values: Record{"slug": "sweets", "name": "Mithai"}},
		{N: 3, Values: Record{"slug": "snacks", "name": "Snacks"}},
	}}, people)
	if res.Made != 1 || res.Changed != 1 {
		t.Fatalf("made %d changed %d, want 1 and 1", res.Made, res.Changed)
	}
	// Customers by phone, another field than their key.
	h.importRows(ImportBatch{Import: "imp-2", Collection: "customers", Key: "phone", Rows: []ImportRow{
		{N: 2, Values: Record{"name": "Asha", "phone": "9876543210"}},
	}}, people)
	res = h.importRows(ImportBatch{Import: "imp-2", Collection: "customers", Key: "phone", Rows: []ImportRow{
		{N: 2, Values: Record{"name": "Asha Rao", "phone": "9876543210"}},
	}}, people)
	if res.Changed != 1 || len(h.rows("customers")) != 2 || h.rows("customers")[1]["name"] != "Asha Rao" {
		t.Fatalf("by phone: %+v %v", res, h.rows("customers"))
	}
	// Orders name their customer by phone.
	res = h.importRows(ImportBatch{Import: "imp-2", Collection: "orders", Refs: map[string]string{"customer": "phone"},
		Rows: []ImportRow{{N: 2, Values: Record{"customer": "98765-43210", "amount": 5}}}}, people)
	if res.Made != 1 {
		t.Fatalf("order by the customer's phone: %+v", res)
	}

	undo, err := h.e.UndoImport(h.ctx, "imp-2")
	if err != nil {
		t.Fatal(err)
	}
	if undo.Deleted != 3 || undo.Restored != 1 {
		t.Fatalf("undo %+v, want 3 deleted (snacks, Asha, her order) and 1 restored (sweets)", undo)
	}
	cats := h.rows("categories")
	if len(cats) != 1 || cats[0]["name"] != "Sweets" {
		t.Fatalf("categories after the undo %v", cats)
	}
	if len(h.rows("customers")) != 1 || len(h.rows("orders")) != 0 {
		t.Fatalf("what the import made is still there: %v", h.rows("customers"))
	}
	// Nothing is kept of it now: undoing again does nothing.
	if undo, err = h.e.UndoImport(h.ctx, "imp-2"); err != nil || undo != (UndoResult{}) {
		t.Fatalf("again: %+v %v", undo, err)
	}
}

func TestUndoIsRefusedWhereRowsMadeSinceNameWhatItBrought(t *testing.T) {
	h := newHarness(t, importApp, "owner@test.in")
	people := &fakePeople{}
	h.importRows(customersBatch(), people)
	// Asha signs in and orders.
	me := h.signIn(people, "+919876543210")
	h.create(me, "orders", Record{"amount": 120})
	_, err := h.e.UndoImport(h.ctx, "imp-1")
	var r *Refusal
	if !errors.As(err, &r) || r.Status != 409 || !strings.Contains(r.Message, "1 order made since") {
		t.Fatalf("undo: %v, want a 409 naming the order", err)
	}
	if len(h.rows("customers")) != 2 {
		t.Fatal("a refused undo deleted something")
	}
}

func TestImportBookingsOwnedByTheirPerson(t *testing.T) {
	h := newHarness(t, importApp, "owner@test.in")
	people := &fakePeople{}
	res := h.importRows(ImportBatch{Import: "imp-3", Collection: "bookings", Rows: []ImportRow{
		{N: 2, Values: Record{"user": map[string]any{"email": "neha@example.in", "name": "Neha"}, "service": "Haircut", "at": "2026-12-01T10:00:00+05:30"}},
		{N: 3, Values: Record{"user": "9123456780", "service": "Facial"}},
		{N: 4, Values: Record{"user": "not-a-phone", "service": "Facial"}},
		{N: 5, Values: Record{"service": ""}},
	}}, people)
	if res.Made != 2 || res.UsersMade != 2 || len(res.Errors) != 2 {
		t.Fatalf("%+v", res)
	}
	if res.Errors[0].N != 4 || res.Errors[0].Field != "user" || res.Errors[1].N != 5 || res.Errors[1].Field != "service" {
		t.Fatalf("errors %+v", res.Errors)
	}
	rows := h.rows("bookings")
	if rows[0]["user"] != people.users["neha@example.in"] || rows[1]["user"] != people.users["+919123456780"] {
		t.Fatalf("bookings %v", rows)
	}
	// Neha signs in: the booking is hers.
	me, err := h.e.Me(h.ctx, User{ID: people.users["neha@example.in"], Email: "neha@example.in"})
	if err != nil {
		t.Fatal(err)
	}
	if got := h.list(me, "bookings", ListQuery{}); len(got) != 1 || got[0]["service"] != "Haircut" {
		t.Fatalf("Neha's bookings %v", got)
	}
}

func TestImportRefusesABatchItCannotRead(t *testing.T) {
	h := newHarness(t, importApp)
	for _, b := range []ImportBatch{
		{Collection: "customers"},
		{Import: "x", Collection: "nothing"},
		{Import: "x", Collection: "customers", Key: "colour"},
		{Import: "x", Collection: "orders", Refs: map[string]string{"amount": RefBySource}},
		{Import: "x", Collection: "orders", Refs: map[string]string{"customer": "colour"}},
	} {
		if _, err := h.e.ImportRows(h.ctx, b, &fakePeople{}); err == nil {
			t.Errorf("%+v was taken", b)
		}
	}
}

func TestImportSchemaSaysWhatAnImportMayGive(t *testing.T) {
	h := newHarness(t, importApp)
	doc := h.e.ImportSchema()
	var orders *ImportCollection
	for i := range doc.Collections {
		if doc.Collections[i].Name == "orders" {
			orders = &doc.Collections[i]
		}
	}
	if orders == nil || len(orders.Flows) != 1 || orders.Flows[0].Name != "status" {
		t.Fatalf("orders %+v", orders)
	}
	got := map[string]ImportField{}
	for _, f := range orders.Fields {
		got[f.Name] = f
	}
	if !got["order_code"].Engine || got["order_code"].Prefix != "AD-" || !got["customer"].Owner || got["customer"].To != "customers" || !got["customer"].Required {
		t.Fatalf("fields %+v", got)
	}
}

// timedApp is orders with a timer and effects: an unpaid order is cancelled
// by the system after 30 minutes, and entering a state moves the payment.
const timedApp = `
app: import-timers
timezone: Asia/Kolkata
currency: INR
roles:
  owner: { from: staff }
collections:
  orders:
    fields:
      amount: { type: money, min: 0 }
      cancel_reason: { type: text }
    access: { list: owner, get: owner, create: owner }
    flows:
      status:
        initial: pending
        history: order_events
        transitions:
          deliver: { from: pending, to: delivered, by: owner }
          expire:
            to: cancelled
            by:
              system:
                from: pending
                after: 30m
                set: { cancel_reason: "Not paid in 30 minutes" }
        on_enter:
          delivered:
            - transition: { flow: payment, to: settled }
          cancelled:
            - transition: { flow: payment, to: refund_due }
      payment:
        initial: due
        transitions:
          settle: { from: due, to: settled, by: system }
          refund: { from: [due, settled], to: refund_due, by: system }
  order_events:
    fields:
      order: { type: ref, to: orders, on_delete: cascade }
      status: { type: text }
      at: { type: timestamp, default: "=now" }
    access: { via: order }
`

// TestImportFiresNoEffectsAndTimersCountFromIt: an imported row's state is
// written as it was, with no on_enter effect, no history row and no step;
// and a timer counts from the import, not from the row's created_at, so an
// order still pending in the old app is not cancelled the minute it lands.
func TestImportFiresNoEffectsAndTimersCountFromIt(t *testing.T) {
	h := newHarness(t, timedApp, "owner@test.in")
	landed := h.now
	res := h.importRows(ImportBatch{Import: "imp-t", Collection: "orders", Rows: []ImportRow{
		{N: 2, Source: "o-1", Values: Record{"amount": 450, "status": "delivered", "created_at": "2025-03-04T10:00:00+05:30"}},
		{N: 3, Source: "o-2", Values: Record{"amount": 99, "created_at": "2025-01-01T09:00:00+05:30"}},
	}}, &fakePeople{})
	if res.Made != 2 || len(res.Errors) != 0 {
		t.Fatalf("made %d, errors %+v", res.Made, res.Errors)
	}
	delivered := h.rowBy("orders", "amount", 450.0)
	if delivered["status"] != "delivered" || delivered["payment"] != "due" {
		t.Fatalf("delivered order %v: its on_enter moved the payment", delivered)
	}
	if ev := h.rows("order_events"); len(ev) != 0 {
		t.Fatalf("an import writes no flow history: %v", ev)
	}
	pending := h.rowBy("orders", "amount", 99.0)
	if since, ok := pending["status_since"].(time.Time); !ok || since.Before(landed) {
		t.Fatalf("status_since %v, want the import's moment (after %v), not the old created_at", pending["status_since"], landed)
	}
	if n, err := h.e.RunTimers(h.ctx, landed.Add(time.Minute)); err != nil || n != 0 {
		t.Fatalf("a minute after the import, a timer took %d steps (%v): it counts from the import", n, err)
	}
	if o := h.rowBy("orders", "amount", 99.0); o["status"] != "pending" || o["payment"] != "due" {
		t.Fatalf("the pending order a minute on: %v", o)
	}
	// Thirty minutes after it came, the app's own rule takes it, as it
	// would any order made then.
	if n, err := h.e.RunTimers(h.ctx, landed.Add(31*time.Minute)); err != nil || n != 1 {
		t.Fatalf("31 minutes on: %d steps (%v), want the pending order's", n, err)
	}
}
