package conformance

import (
	"fmt"
	"testing"
)

// The checks of what the admin reads instead of guessing: each row's
// _can (what the person may do to it now), and the schema's staff, own
// collections, what an action sets, value types and a report list's
// source.

// canOf is a row's _can: its update, delete, transitions and actions.
func canOf(row J) (J, bool) {
	v, ok := row["_can"].(map[string]any)
	return J(v), ok
}

// words is a list of strings, as the answer holds it.
func words(v any) []string {
	xs, _ := v.([]any)
	out := []string{}
	for _, x := range xs {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

func sameWords(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// TestRowCan: each row says what the person may do to it now, as the
// engine would decide each.
func TestRowCan(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		s := boot(t, b)
		w := seedWorld(t, s)
		ck := func(name string, fn func(c *C)) {
			check(t, s, "can", name, func(c *C) { c.needWorld(w); fn(c) })
		}
		steps := func(c *C, p *person, order J) []string {
			c.T.Helper()
			r := c.get(p, pRow("orders", str(order, "id")))
			if r.status != 200 {
				c.Fatalf("GET the order: %s", r)
			}
			can, ok := canOf(r.obj())
			if !ok {
				c.Fatalf("the order carries no _can: %s", r)
			}
			return words(can["transitions"])
		}
		take := func(c *C, p *person, order J, flow, step string) {
			c.T.Helper()
			r := c.post(p, pFlow("orders", str(order, "id"), flow, step), J{})
			if r.status != 200 {
				c.Fatalf("%s.%s: %s", flow, step, r)
			}
		}

		ck("a packed delivery order offers its shop Dispatch, not Ready", func(c *C) {
			take(c, keeper, w.custOrder, "status", "confirm")
			take(c, keeper, w.custOrder, "status", "pack")
			got := steps(c, keeper, w.custOrder)
			c.want(sameWords(got, "status.dispatch", "status.cancel"), "Tanya's shopkeeper is offered %v", got)
		})
		ck("a packed pickup order offers its shop Ready, not Dispatch", func(c *C) {
			take(c, keeper, w.cust2Order, "status", "confirm")
			take(c, keeper, w.cust2Order, "status", "pack")
			got := steps(c, keeper, w.cust2Order)
			c.want(sameWords(got, "status.ready", "status.cancel"), "Tanya's shopkeeper is offered %v", got)
			// the one not offered is the one the engine refuses
			r := c.post(keeper, pFlow("orders", str(w.cust2Order, "id"), "status", "dispatch"), J{})
			c.want(r.status == 409, "dispatching a pickup order: %s", r)
			got = steps(c, owner, w.cust2Order)
			c.want(sameWords(got, "status.ready", "status.cancel"), "the owner is offered %v", got)
		})
		ck("a pending UPI order offers its customer cancel and the payment note, its shop the rest", func(c *C) {
			got := steps(c, cust, w.custUPI)
			c.want(sameWords(got, "status.cancel", "payment_status.claim"), "Ramesh is offered %v", got)
			r := c.get(cust, pRow("orders", str(w.custUPI, "id")))
			can, _ := canOf(r.obj())
			c.want(len(words(can["actions"])) == 0 && can["update"] == false && can["delete"] == false, "Ramesh's _can: %v", can)
			got = steps(c, keeper, w.custUPI)
			c.want(sameWords(got, "status.confirm", "status.cancel", "payment_status.mark_paid"), "Tanya's shopkeeper is offered %v", got)
		})
		ck("a list's rows carry their _can: the shopkeeper changes their own shop alone", func(c *C) {
			shops := c.list(keeper, "shops")
			c.want(len(shops) == 2, "the shops: %v", ids(shops))
			for _, sh := range shops {
				can, ok := canOf(sh)
				own := str(sh, "id") == w.tanyaID
				c.want(ok && can["update"] == own && can["delete"] == false, "%s: %v", str(sh, "name"), sh["_can"])
			}
			for _, o := range c.list(keeper, "orders") {
				can, ok := canOf(o)
				c.want(ok && sameWords(words(can["actions"]), "bill_sent"), "the order %s: %v", str(o, "order_code"), o["_can"])
			}
		})
		ck("a shopkeeper's inactive product is theirs to change, but takes no stock step", func(c *C) {
			// listed and changed by its shop, but not got (get is anyone's, of
			// active products): a step and an action find the row as Get does
			p := byName(c.list(keeper, "products", "is_active", "false"), "Tanya Kulfi")
			if p == nil {
				c.Fatalf("Tanya's shopkeeper does not list Tanya Kulfi")
			}
			can, ok := canOf(p)
			c.want(ok && can["update"] == true && can["delete"] == true && len(words(can["actions"])) == 0, "Tanya Kulfi: %v", p["_can"])
			r := c.post(keeper, pAction("products", w.tanyaHidden, "adjust_stock"), J{"delta": 1})
			c.want(r.status == 404, "adjust_stock on it: %s", r)
			r = c.patch(keeper, pRow("products", w.tanyaHidden), J{"stock_count": 7})
			c.want(r.status == 200, "a change of it: %s", r)
			for _, q := range c.list(keeper, "products") {
				can, _ := canOf(q)
				mine := str(q, "shop") == w.tanyaID
				active, _ := boolOf(q, "is_active")
				want := []string{}
				if mine && active {
					want = []string{"adjust_stock"}
				}
				c.want(can["update"] == mine && sameWords(words(can["actions"]), want...),
					"%s of %s: %v", str(q, "name"), str(q, "shop"), q["_can"])
			}
		})
		ck("anyone's rows carry no _can", func(c *C) {
			for _, coll := range []string{"products", "shops", "categories"} {
				for _, r := range c.list(anyone, coll) {
					if _, ok := r["_can"]; ok {
						c.Errorf("anyone's %s carry a _can: %v", coll, r)
						break
					}
				}
			}
		})
		ck("me says who keeps the app", func(c *C) {
			for _, p := range []struct {
				who   *person
				staff bool
			}{{owner, true}, {keeper, true}, {cust, false}, {anyone, false}} {
				me := c.get(p.who, "/api/me").obj()
				sch := c.get(p.who, "/api/_schema").obj()
				smeObj, _ := sch["me"].(map[string]any)
				c.want(me["staff"] == p.staff && J(smeObj)["staff"] == p.staff, "%s: /api/me staff %v, the schema's %v; want %v",
					p.who.label, me["staff"], J(smeObj)["staff"], p.staff)
			}
		})
		ck("the schema says what is the person's own, what an action sets, and the dashboard's types", func(c *C) {
			sch := c.get(cust, "/api/_schema").obj()
			for _, cd := range objs(sch["collections"]) {
				want := map[string]bool{"customers": true, "addresses": true, "wishlist": true}[str(cd, "name")]
				c.want(cd["own"] == want, "the customer's %s: own %v", str(cd, "name"), cd["own"])
			}
			sch = c.get(owner, "/api/_schema").obj()
			var sets []string
			for _, cd := range objs(sch["collections"]) {
				if str(cd, "name") == "products" {
					for _, a := range objs(cd["actions"]) {
						if str(a, "name") == "adjust_stock" {
							sets = words(a["sets"])
						}
					}
				}
			}
			c.want(sameWords(sets, "stock_count"), "adjust_stock sets %v", sets)
			rep := objs(sch["reports"])
			if len(rep) == 0 {
				c.Fatalf("the owner's schema has no report")
			}
			types := map[string]string{}
			for _, v := range objs(rep[0]["value_types"]) {
				types[str(v, "name")] = str(v, "type")
			}
			c.want(types["today_orders"] == "count" && types["today_sales"] == "money" && types["cod_to_collect"] == "money",
				"the dashboard's value types: %v", types)
			lists := map[string]J{}
			for _, l := range objs(rep[0]["list_docs"]) {
				lists[str(l, "name")] = l
			}
			c.want(str(lists["shops"], "from") == "shops" && str(lists["shops"], "key") == "shop_id" &&
				str(lists["low_stock"], "from") == "products" && str(lists["low_stock"], "key") == "id",
				"the dashboard's lists: %v", rep[0]["list_docs"])
			auth, _ := sch["auth"].(map[string]any)
			c.want(sameWords(words(J(auth)["sign_in"]), "phone_otp", "google"), "sign in: %v", sch["auth"])
		})
	})
}
