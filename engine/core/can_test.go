package core

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/store"
)

// ── a row's _can ──────────────────────────────────────────────────────────

// canOf is a record's _can, and whether it has one.
func canOf(t *testing.T, r Record) (RowCan, bool) {
	t.Helper()
	v, ok := r[CanKey]
	if !ok {
		return RowCan{}, false
	}
	can, isCan := v.(RowCan)
	if !isCan {
		t.Fatalf("_can is a %T, not a RowCan: %v", v, v)
	}
	return can, true
}

// canWorld is the reads world with four orders more, one in each state a
// step reads (packed for delivery and for pickup, a UPI order the customer
// says is paid, a COD order of the customer's own), all Tanya's.
type canWorld struct {
	*readsWorld
	packedDelivery, packedPickup, claimed, own string // order codes
}

func newCanWorld(t *testing.T) *canWorld {
	t.Helper()
	w := &canWorld{readsWorld: newReadsWorld(t)}
	ctx := context.Background()
	err := w.e.DB.Tx(ctx, func(tx store.Tx) error {
		p, err := tx.Insert(ctx, "customers", store.Row{"user": w.customer.User.ID, "name": "Ramesh", "phone": "", "email": "", "language": "hinglish"})
		if err != nil {
			return err
		}
		w.customer.Profile = p["id"].(string)
		// the owner and the shopkeepers are customers too, with profiles of their own
		for _, m := range []*Me{&w.owner, &w.keeper, &w.keeperGupta} {
			p, err := tx.Insert(ctx, "customers", store.Row{"user": m.User.ID, "name": m.User.Name, "phone": "", "email": "", "language": "hinglish"})
			if err != nil {
				return err
			}
			m.Profile = p["id"].(string)
		}
		at := readsAt("2026-11-28", "11:30")
		mk := func(code, status, fulfilment, method, pay string, customer any) error {
			_, err := tx.Insert(ctx, "orders", store.Row{
				"order_code": code, "shop": w.tanya, "customer": customer, "customer_name": "Ramesh", "customer_phone": "+919811111111",
				"fulfilment": fulfilment, "address_text": "", "note": "", "payment_method": method, "upi_reference": "",
				"cancelled_by": "", "cancel_reason": "", "status": status, "status_since": at, "payment_status": pay,
				"payment_status_since": at, "items_total": 100.0, "delivery_fee": 0.0, "grand_total": 100.0,
				"created_at": at, "updated_at": at,
			})
			return err
		}
		w.packedDelivery, w.packedPickup, w.claimed, w.own = "AD-2001", "AD-2002", "AD-2003", "AD-2004"
		for _, err := range []error{
			mk(w.packedDelivery, "packed", "delivery", "cod", "cod_due", nil),
			mk(w.packedPickup, "packed", "pickup", "upi", "paid", nil),
			mk(w.claimed, "pending", "pickup", "upi", "upi_claimed", w.customer.Profile),
			mk(w.own, "confirmed", "pickup", "cod", "cod_due", w.customer.Profile),
		} {
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	w.n.reset()
	return w
}

func byCode(t *testing.T, recs []Record, code string) Record {
	t.Helper()
	for _, r := range recs {
		if r["order_code"] == code {
			return r
		}
	}
	t.Fatalf("no order %s in %v", code, names(recs, "order_code"))
	return nil
}

// A packed order offers the one next step its fulfilment allows: the
// transition's when, read as Transition reads it.
func TestRowCanOffersOnlyTheStepsThatApply(t *testing.T) {
	w := newCanWorld(t)
	ctx := context.Background()
	page, err := w.e.List(ctx, w.keeper, "orders", ListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		code  string
		steps []string
	}{
		{w.packedDelivery, []string{"status.dispatch", "status.cancel"}},
		{w.packedPickup, []string{"status.ready", "status.cancel"}},
		{w.claimed, []string{"status.confirm", "status.cancel", "payment_status.mark_paid"}},
		{"AD-1002", []string{"status.confirm", "status.cancel"}}, // pending, cash
		{"AD-1001", []string{}},                                  // delivered, cash: nothing more
		{"AD-1004", []string{"payment_status.refunded"}},         // cancelled, a refund due
	} {
		can, ok := canOf(t, byCode(t, page.Items, c.code))
		if !ok {
			t.Fatalf("%s carries no _can", c.code)
		}
		if !reflect.DeepEqual(can.Transitions, c.steps) {
			t.Errorf("%s offers %v, want %v", c.code, can.Transitions, c.steps)
		}
		if !reflect.DeepEqual(can.Actions, []string{"bill_sent"}) || can.Update || can.Delete {
			t.Errorf("%s: %+v; orders are changed by their steps and bill_sent alone", c.code, can)
		}
	}

	// Each offered step is one Transition takes; the other, it refuses.
	if _, err := w.e.Transition(ctx, w.keeper, "orders", w.packedPickup, "status", "dispatch", nil); readsRefusal(err) == nil || readsRefusal(err).Status != 409 {
		t.Errorf("dispatching a pickup order: %v", err)
	}
	rec, err := w.e.Transition(ctx, w.keeper, "orders", w.packedPickup, "status", "ready", nil)
	if err != nil {
		t.Fatal(err)
	}
	if can, _ := canOf(t, rec); !reflect.DeepEqual(can.Transitions, []string{"status.deliver", "status.cancel"}) {
		t.Errorf("a step's answer carries the row's _can after it: %v", can.Transitions)
	}
}

// A person with two roles is offered the steps of the role they act
// through: the owner, who is a customer too, cancels as the shop, and a
// customer's own order offers the customer's steps.
func TestRowCanIsThroughTheRoleThatSeesTheRow(t *testing.T) {
	w := newCanWorld(t)
	ctx := context.Background()
	owner, err := w.e.Get(ctx, w.owner, "orders", w.claimed)
	if err != nil {
		t.Fatal(err)
	}
	if can, _ := canOf(t, owner); !reflect.DeepEqual(can.Transitions, []string{"status.confirm", "status.cancel", "payment_status.mark_paid"}) {
		t.Errorf("the owner: %v (never the customer's claim)", can.Transitions)
	}
	cust, err := w.e.List(ctx, w.customer, "orders", ListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cust.Items) != 2 {
		t.Fatalf("the customer lists %v", names(cust.Items, "order_code"))
	}
	for _, c := range []struct {
		code  string
		steps []string
	}{
		// pending, UPI they say they paid: they may cancel, and claim again (a UTR)
		{w.claimed, []string{"status.cancel", "payment_status.claim"}},
		// confirmed, cash: their cancel's when holds no more
		{w.own, []string{}},
	} {
		can, ok := canOf(t, byCode(t, cust.Items, c.code))
		if !ok || !reflect.DeepEqual(can.Transitions, c.steps) || len(can.Actions) != 0 {
			t.Errorf("the customer's %s: %+v (%v), want steps %v", c.code, can, ok, c.steps)
		}
	}
}

// update and delete are the grants that hold for the row: a shopkeeper
// changes their own shop and no other.
func TestRowCanWritesAreTheGrantsThatHold(t *testing.T) {
	w := newCanWorld(t)
	ctx := context.Background()
	shops, err := w.e.List(ctx, w.keeper, "shops", ListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(shops.Items) != 2 {
		t.Fatalf("shops: %v", names(shops.Items, "slug"))
	}
	for _, s := range shops.Items {
		can, ok := canOf(t, s)
		own := s["id"] == w.tanya
		if !ok || can.Update != own || can.Delete {
			t.Errorf("the keeper's %s: %+v (%v); update only their own", s["slug"], can, ok)
		}
	}
	prods, err := w.e.List(ctx, w.keeperGupta, "products", ListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range prods.Items {
		can, ok := canOf(t, p)
		own := p["shop"] == w.gupta
		want := RowCan{Update: own, Delete: own, Transitions: []string{}, Actions: []string{}}
		if own && p["is_active"] == true {
			want.Actions = []string{"adjust_stock"}
		}
		if !ok || !reflect.DeepEqual(can, want) {
			t.Errorf("Gupta's keeper, %s of %s: %+v, want %+v", p["name"], p["shop"], can, want)
		}
		// What _can offers, the engine does; what it leaves out, it refuses.
		if own {
			_, err := w.e.Action(ctx, w.keeperGupta, "products", p["id"].(string), "adjust_stock", Record{"delta": int64(1)})
			if took := err == nil; took != (len(can.Actions) > 0) {
				t.Errorf("%s: adjust_stock offered %v, taken %v (%v)", p["name"], len(can.Actions) > 0, took, err)
			}
			if _, err := w.e.Update(ctx, w.keeperGupta, "products", p["id"].(string), Record{"stock_count": int64(2)}); err != nil {
				t.Errorf("%s: update offered, refused: %v", p["name"], err)
			}
		}
	}
}

// Nobody in particular is answered no _can, nor a row of a collection
// with nothing for the person to do.
func TestRowCanLeftOutWhereThereIsNothing(t *testing.T) {
	w := newCanWorld(t)
	ctx := context.Background()
	for _, c := range []struct {
		who  string
		me   Me
		coll string
	}{
		{"anyone", w.anyone, "shops"},
		{"anyone", w.anyone, "products"},
		{"a customer", w.customer, "products"},
		{"a customer", w.customer, "categories"},
		{"the owner", w.owner, "categories"},
	} {
		page, err := w.e.List(ctx, c.me, c.coll, ListQuery{})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Items {
			if _, ok := r[CanKey]; ok {
				t.Errorf("%s's %s carries a _can: %v", c.who, c.coll, r[CanKey])
				break
			}
		}
	}
	// an order's lines and history (read with it, written by the engine)
	// carry none; its expanded shop is the owner's to change
	o, err := w.e.Get(ctx, w.owner, "orders", "AD-1003")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range o["order_items"].([]Record) {
		if _, ok := x[CanKey]; ok {
			t.Errorf("an order item carries a _can: %v", x)
		}
	}
	if can, ok := canOf(t, o["shop"].(Record)); !ok || !can.Update || can.Delete {
		t.Errorf("the owner's expanded shop: %+v (%v)", can, ok)
	}
}

// A list answers the same reads with _can as without: its conditions read
// the rows' own columns.
func TestRowCanReadsNothingARowAtATime(t *testing.T) {
	w := newCanWorld(t)
	ctx := context.Background()
	for _, c := range []struct {
		who   string
		me    Me
		coll  string
		finds int
	}{
		// the orders, then what they expand: the shop, the items, the history
		{"the owner", w.owner, "orders", 4},
		{"Tanya's keeper", w.keeper, "orders", 4},
		{"Tanya's keeper", w.keeper, "products", 1},
		{"Tanya's keeper", w.keeper, "shops", 1},
	} {
		w.n.reset()
		page, err := w.e.List(ctx, c.me, c.coll, ListQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := page.Items[0][CanKey]; !ok {
			t.Fatalf("%s's %s carry no _can", c.who, c.coll)
		}
		if w.n.find != c.finds || w.n.get+w.n.getBy+w.n.count != 0 {
			t.Errorf("%s's %s (%d rows): %d finds, %d gets, %d counts; want %d finds and nothing a row at a time",
				c.who, c.coll, len(page.Items), w.n.find, w.n.get+w.n.getBy, w.n.count, c.finds)
		}
	}
}

// A step's when that reads a field of a ref (the shop open now) has the
// rows it reads read ahead: one read for the whole list, not one an order.
func TestRowCanReadsARefsRowsAheadOnce(t *testing.T) {
	app := readsApp(t)
	for _, t := range app.Collection("orders").Flow("status").Transitions {
		if t.Name == "dispatch" {
			t.When = "shop.is_open && fulfilment == 'delivery'"
		}
	}
	w := &canWorld{readsWorld: newReadsWorldOf(t, app)}
	ctx := context.Background()
	err := w.e.DB.Tx(ctx, func(tx store.Tx) error {
		for i := 0; i < 30; i++ {
			shop := w.tanya
			if i%2 == 1 {
				shop = w.gupta
			}
			at := readsAt("2026-11-28", "11:30").Add(time.Duration(i) * time.Second)
			if _, err := tx.Insert(ctx, "orders", store.Row{
				"order_code": "AD-3" + itoaReads(int64(100+i)), "shop": shop, "customer_name": "R", "customer_phone": "+919811111111",
				"fulfilment": "delivery", "payment_method": "cod", "status": "packed", "status_since": at, "payment_status": "cod_due",
				"payment_status_since": at, "items_total": 10.0, "delivery_fee": 0.0, "grand_total": 10.0, "created_at": at, "updated_at": at,
			}); err != nil {
				return err
			}
		}
		_, err := tx.Update(ctx, "shops", w.gupta, store.Row{"is_open": false})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	w.n.reset()
	page, err := w.e.List(ctx, w.owner, "orders", ListQuery{Filter: "progress", Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	open := map[string]int{}
	for _, r := range page.Items {
		can, _ := canOf(t, r)
		for _, s := range can.Transitions {
			if s == "status.dispatch" {
				open[r["shop"].(Record)["slug"].(string)]++
			}
		}
	}
	if open["tanya-agency"] != 15 || open["gupta-kirana"] != 0 {
		t.Errorf("dispatch is offered on %v; want Tanya's 15 (open), none of Gupta's (closed)", open)
	}
	// the orders, the shops for the steps, then what they expand
	if w.n.find != 5 || w.n.get+w.n.getBy+w.n.count != 0 {
		t.Errorf("%d orders read %d finds, %d gets, %d counts; want 5 finds and nothing a row at a time",
			len(page.Items), w.n.find, w.n.get+w.n.getBy, w.n.count)
	}
}

// The steps a row may offer are the file's, those of a role the person has.
func TestRowCanKeysAreTheFilesOrder(t *testing.T) {
	w := newCanWorld(t)
	p := w.e.canPlanOf(w.owner, w.e.App.Collection("orders"))
	var keys []string
	for _, s := range p.steps {
		keys = append(keys, s.key)
	}
	// the owner is a customer too: their claim is in the plan, and a row
	// offers it only where they see the order as its customer
	want := []string{"status.confirm", "status.pack", "status.dispatch", "status.ready", "status.deliver", "status.cancel",
		"payment_status.claim", "payment_status.mark_paid", "payment_status.refunded"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("the owner's steps on orders: %v, want %v (no system's)", keys, want)
	}
	if p.update || p.delete {
		t.Errorf("orders have no update or delete grant: %+v", p)
	}
}

// Every step and action a row's _can offers, the engine takes; every one it
// leaves out, the engine refuses: one rule, Transition's and Action's own.
func TestRowCanAgreesWithTheEngine(t *testing.T) {
	ctx := context.Background()
	w := newCanWorld(t)
	people := []struct {
		who string
		me  func(*canWorld) Me
	}{
		{"the owner", func(w *canWorld) Me { return w.owner }},
		{"Tanya's keeper", func(w *canWorld) Me { return w.keeper }},
		{"Gupta's keeper", func(w *canWorld) Me { return w.keeperGupta }},
		{"the customer", func(w *canWorld) Me { return w.customer }},
	}
	type try struct{ kind, flow, name string }
	var tries []try
	for _, fl := range w.e.App.Collection("orders").Flows {
		for _, tr := range fl.Transitions {
			tries = append(tries, try{"step", fl.Name, tr.Name})
		}
	}
	tries = append(tries, try{"action", "", "bill_sent"})
	checked := 0
	fresh := newCanWorld(t)
	for _, p := range people {
		page, err := w.e.List(ctx, p.me(w), "orders", ListQuery{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Items {
			can, _ := canOf(t, row)
			code := row["order_code"].(string)
			for _, x := range tries {
				offered := false
				for _, s := range append(can.Transitions, can.Actions...) {
					if s == x.flow+"."+x.name || (x.kind == "action" && s == x.name) {
						offered = true
					}
				}
				// a try refused changes nothing; one taken does, and the next
				// try is in a fresh world
				var err error
				if x.kind == "step" {
					_, err = fresh.e.Transition(ctx, p.me(fresh), "orders", code, x.flow, x.name, Record{"reason": "out of stock"})
				} else {
					_, err = fresh.e.Action(ctx, p.me(fresh), "orders", code, x.name, nil)
				}
				if taken := err == nil; taken != offered {
					t.Errorf("%s, %s (%s/%s): %s offered %v, taken %v (%v)", p.who, code, row["status"], row["payment_status"],
						x.flow+"."+x.name, offered, taken, err)
				}
				if err == nil {
					fresh = newCanWorld(t)
				}
				checked++
			}
		}
	}
	if checked < 100 {
		t.Fatalf("only %d tries", checked)
	}
}
