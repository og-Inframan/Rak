package core

import (
	"sort"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// What flows, checkout and timers work out without running an expression.

func flowsApp(t *testing.T) *spec.App {
	t.Helper()
	app, err := spec.Load("../testdata/sidhpura.app.yaml")
	if err != nil {
		if err == spec.ErrNotBuilt {
			t.Skip("spec is not built yet")
		}
		t.Fatalf("load: %v", err)
	}
	return app
}

func transitionNamed(t *testing.T, app *spec.App, coll, flow, name string) *spec.Transition {
	t.Helper()
	c := app.Collection(coll)
	fl := c.Flow(flow)
	if fl == nil {
		t.Fatalf("no flow %s.%s", coll, flow)
	}
	tr := flTransition(fl, name)
	if tr == nil {
		t.Fatalf("no transition %s.%s.%s", coll, flow, name)
	}
	return tr
}

func TestTheTermsOfACancelAreInFileOrder(t *testing.T) {
	app := flowsApp(t)
	ts := stepTermsOf(transitionNamed(t, app, "orders", "status", "cancel"))
	if len(ts) != 3 {
		t.Fatalf("terms: %d, want 3", len(ts))
	}
	want := [][]string{{"customer"}, {"owner", "shopkeeper"}, {"system"}}
	for i, tm := range ts {
		if len(tm.Roles) != len(want[i]) || tm.Roles[0] != want[i][0] {
			t.Errorf("terms %d: roles %v, want %v", i, tm.Roles, want[i])
		}
	}
	if ts[2].After != "30m" || len(ts[2].From) != 1 || ts[2].From[0] != "pending" {
		t.Errorf("the system's terms: after %q from %v", ts[2].After, ts[2].From)
	}
	if len(ts[1].Input) != 1 || ts[1].Input[0].Name != "reason" {
		t.Errorf("the shop's terms take a reason: %+v", ts[1].Input)
	}

	keeper := Me{Roles: []string{"shopkeeper", "customer", "anyone"}}
	if got := stepRoles(ts, keeper); len(got) != 2 || got[0] != "customer" || got[1] != "shopkeeper" {
		t.Errorf("a shopkeeper who is also a customer: %v, want the file's order [customer shopkeeper]", got)
	}
	if got := stepRoles(ts, Me{Roles: []string{"anyone"}}); len(got) != 0 {
		t.Errorf("nobody signed in: %v", got)
	}
	if got := stepRoles(ts, System); len(got) != 0 {
		t.Errorf("the system is never a person's role: %v", got)
	}
	if tm := stepTermsFor(ts, "shopkeeper"); tm != ts[1] {
		t.Errorf("a shopkeeper's terms are the shop's")
	}
}

func TestATransitionByAListHasOneTerms(t *testing.T) {
	app := flowsApp(t)
	ts := stepTermsOf(transitionNamed(t, app, "orders", "payment_status", "claim"))
	if len(ts) != 1 || len(ts[0].Roles) != 1 || ts[0].Roles[0] != "customer" {
		t.Fatalf("claim's terms: %+v", ts)
	}
	in := ts[0].Input
	if len(in) != 1 || in[0].Name != "utr" || in[0].Pattern == "" || !in[0].Optional {
		t.Errorf("claim's utr takes upi_reference's pattern and is optional: %+v", in)
	}
}

func TestDurations(t *testing.T) {
	for s, want := range map[string]time.Duration{
		"30m": 30 * time.Minute, "2h": 2 * time.Hour, "1d": 24 * time.Hour,
		"1d12h": 36 * time.Hour, "90s": 90 * time.Second, "1h30m": 90 * time.Minute,
	} {
		got, err := flParseAfter(s)
		if err != nil || got != want {
			t.Errorf("parseAfter(%q) = %v, %v; want %v", s, got, err, want)
		}
	}
	for _, s := range []string{"", "soon", "0m", "-5m", "xd"} {
		if _, err := flParseAfter(s); err == nil {
			t.Errorf("parseAfter(%q) is not refused", s)
		}
	}
}

func TestTheUPITimerIsDueAfterThirtyMinutes(t *testing.T) {
	app := flowsApp(t)
	e := &Engine{App: app}
	ts, err := e.flowTimers()
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 1 || ts[0].c.Name != "orders" || ts[0].t.Name != "cancel" || ts[0].after != 30*time.Minute {
		t.Fatalf("timers: %+v", ts)
	}
	tm := ts[0]
	placed := time.Date(2026, 11, 28, 6, 0, 0, 0, time.UTC)
	row := store.Row{"status": "pending", "status_since": placed}
	for _, c := range []struct {
		at   time.Duration
		due  bool
		name string
	}{{29 * time.Minute, false, "29 minutes"}, {30 * time.Minute, false, "30 minutes"}, {31 * time.Minute, true, "31 minutes"}} {
		at := placed.Add(c.at)
		if got := tm.isDue(row, at); got != c.due {
			t.Errorf("%s: due %v, want %v", c.name, got, c.due)
		}
		held, err := mem.Holds(tm.due(at), row)
		if err != nil || held != c.due {
			t.Errorf("%s: the filter holds %v (%v), want %v", c.name, held, err, c.due)
		}
	}
	confirmed := store.Row{"status": "confirmed", "status_since": placed}
	if tm.isDue(confirmed, placed.Add(time.Hour)) {
		t.Errorf("a confirmed order is not the timer's")
	}
	if held, _ := mem.Holds(tm.due(placed.Add(time.Hour)), confirmed); held {
		t.Errorf("the filter keeps a confirmed order")
	}
	if e.timerLock() <= 0 || e.timerLock() != e.timerLock() {
		t.Errorf("the timer lock key: %d", e.timerLock())
	}
}

func TestWhatACheckoutMaySend(t *testing.T) {
	app := flowsApp(t)
	c := app.Collection("orders")
	got := checkoutSent(app, c, c.Checkout)
	var names []string
	for k := range got {
		names = append(names, k)
	}
	sort.Strings(names)
	want := []string{"address", "customer_name", "customer_phone", "fulfilment", "note", "payment_method", "shop"}
	if len(names) != len(want) {
		t.Fatalf("a checkout may send %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("a checkout may send %v, want %v", names, want)
		}
	}
}

func TestTheLinesCollection(t *testing.T) {
	app := flowsApp(t)
	e := &Engine{App: app}
	c := app.Collection("orders")
	lf, err := e.checkoutLinesOf(c, c.Checkout)
	if err != nil {
		t.Fatal(err)
	}
	if lf.into.Name != "order_items" || lf.parent != "order" || lf.ref != "product" || lf.qty != "quantity" || lf.stock != "stock_count" {
		t.Errorf("lines: %+v", lf)
	}
}

func TestACartIsReadAsSent(t *testing.T) {
	lf := &checkoutLines{ref: "product", qty: "quantity"}
	lines := spec.Lines{Invalid: ""}
	got, err := parseCart(Record{"items": []any{
		map[string]any{"product": "p1", "qty": float64(2)},
		map[string]any{"product": "p2", "quantity": int64(1)},
	}}, lf, lines)
	if err != nil || len(got) != 2 || got[0] != (cartItem{"p1", 2}) || got[1] != (cartItem{"p2", 1}) {
		t.Errorf("a cart: %+v %v", got, err)
	}
	if got, err := parseCart(Record{}, lf, lines); err != nil || len(got) != 0 {
		t.Errorf("no items is an empty cart: %+v %v", got, err)
	}
	for name, cart := range map[string]any{
		"no product":    []any{map[string]any{"qty": 1}},
		"no quantity":   []any{map[string]any{"product": "p1"}},
		"zero":          []any{map[string]any{"product": "p1", "qty": 0}},
		"a fraction":    []any{map[string]any{"product": "p1", "qty": 1.5}},
		"words":         []any{map[string]any{"product": "p1", "qty": "two"}},
		"not a list":    "p1",
		"not a line":    []any{"p1"},
		"blank product": []any{map[string]any{"product": "  ", "qty": 1}},
	} {
		_, err := parseCart(Record{"items": cart}, lf, lines)
		r, ok := err.(*Refusal)
		if !ok || r.Status != 400 || r.Message != flMsgBadLine || r.Field != "items" {
			t.Errorf("%s: %v, want the invalid line's 400", name, err)
		}
	}
	_, err = parseCart(Record{"items": "x"}, lf, spec.Lines{Invalid: "Fix your cart."})
	if r, ok := err.(*Refusal); !ok || r.Message != "Fix your cart." {
		t.Errorf("the app's own sentence: %v", err)
	}
}

func TestACopyOfAnEmptyRefIsEmpty(t *testing.T) {
	app := flowsApp(t)
	c := app.Collection("orders")
	src := c.Field("address_text").Snapshot
	if !flEmptyRefIn(c, store.Row{"address": nil}, src) {
		t.Errorf("a pickup order's address is empty: its copy is empty")
	}
	if flEmptyRefIn(c, store.Row{"address": "a1"}, src) {
		t.Errorf("a delivery order's address is not empty")
	}
	if flEmptyRefIn(c, store.Row{"address": nil, "shop": nil}, "note + 'x'") {
		t.Errorf("an expression that reads no empty ref")
	}
}

func TestEmptyValues(t *testing.T) {
	app := flowsApp(t)
	c := app.Collection("orders")
	row := flFill(store.Row{"note": "hi"}, c.Fields)
	for f, want := range map[string]any{
		"note": "hi", "upi_reference": "", "cancelled_by": "", "promise_min": int64(0),
		"whatsapp_bill_sent_at": nil, "address": nil,
	} {
		if row[f] != want {
			t.Errorf("%s: %#v, want %#v", f, row[f], want)
		}
	}
	if flMoney(80.004) != 80 || flMoney(0.1+0.2) != 0.3 {
		t.Errorf("money is rounded to paise")
	}
	if v := flStored(c.Field("whatsapp_bill_sent_at"), map[string]any{"at": time.Unix(0, 0)}); v != time.Unix(0, 0).UTC() {
		t.Errorf("`now` stored in a timestamp: %v", v)
	}
	if v := flStored(app.Collection("orders").Field("promise_min"), float64(10)); v != int64(10) {
		t.Errorf("an int stored: %#v", v)
	}
}

func TestATimerIsNotDueWhereItGoes(t *testing.T) {
	c := &spec.Collection{Name: "jobs", Flows: []*spec.Flow{{Name: "state"}}}
	fl := c.Flows[0]
	tr := &spec.Transition{Name: "stale", To: "stale", By: []string{"system"}, After: "1h"}
	fl.Transitions = []*spec.Transition{tr}
	tm := stepTermsOf(tr)[0]
	tmr := flowTimer{c: c, fl: fl, t: tr, tm: tm, after: time.Hour}
	at := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	old := at.Add(-2 * time.Hour)
	for state, due := range map[string]bool{"open": true, "stale": false, "": true} {
		row := store.Row{"state": state, "state_since": old}
		if got := tmr.isDue(row, at); got != due {
			t.Errorf("%q: due %v, want %v", state, got, due)
		}
		if held, err := mem.Holds(tmr.due(at), row); err != nil || held != due {
			t.Errorf("%q: the filter holds %v (%v), want %v", state, held, err, due)
		}
	}
}

func TestARulesRefusalIsAWrongRequestOrNotPossibleNow(t *testing.T) {
	app := flowsApp(t)
	c := app.Collection("orders")
	want := map[string]int{
		"items.size() > 0": 400,
		"fulfilment != 'delivery' || address != null": 400,
		"shop.open_now": 409,
		"fulfilment != 'pickup' || shop.pickup_available": 409,
		"payment_method != 'upi' || shop.upi_id != ''":    409,
		"now.time < '22:00'":                              409,
		"items.all(i, i.qty_left >= i.qty)":               409,
		"items.all(i, i.qty <= 10)":                       400,
		"lines.map(l, l.price * l.qty).sum() >= 50":       400,
		"((": 409,
	}
	for src, status := range want {
		if got := flRuleStatus(c, src); got != status {
			t.Errorf("%s: %d, want %d", src, got, status)
		}
	}
	for i, r := range c.Checkout.Require {
		want := []int{400, 409, 409, 409, 400, 409}[i]
		if got := flRuleStatus(c, r.Check); got != want {
			t.Errorf("Sidhpura's rule %d (%s): %d, want the Go code's %d", i+1, r.Message, got, want)
		}
	}
}
