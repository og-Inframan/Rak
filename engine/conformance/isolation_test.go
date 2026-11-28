package conformance

import (
	"fmt"
	"strings"
	"testing"
)

// The checks the prototype never had: a shopkeeper never reads or writes
// another shop's rows, a customer never another customer's, by any route.
//
// A row a person may not see is a 404 where they hold a grant to get rows
// of its collection (README: "a row they may not get is ErrNotFound's
// refusal (404), never a 403"), and a 403 or a 404 where they hold none. A
// write they may not make is refused (403 or 404), and the row is as it
// was. A list never holds a row they may not see.

// TestShopkeeperIsolation: Gupta's shopkeeper against Tanya's rows.
func TestShopkeeperIsolation(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		s := boot(t, b)
		w := seedWorld(t, s)
		ck := func(name string, fn func(c *C)) {
			check(t, s, "isolation", "shopkeeper: "+name, func(c *C) { c.needWorld(w); fn(c) })
		}
		tanyaOrders := func() []J { return []J{w.custOrder, w.custUPI, w.cust2Order} }
		noTanya := func(c *C, what string, rows []J) {
			c.T.Helper()
			for _, o := range rows {
				for _, t := range tanyaOrders() {
					if str(o, "id") == str(t, "id") || (str(o, "order_code") != "" && str(o, "order_code") == str(t, "order_code")) {
						c.Errorf("%s holds Tanya's order %s", what, str(t, "order_code"))
					}
				}
				if str(o, "shop") == w.tanyaID || str(o, "shop") == "tanya-agency" {
					c.Errorf("%s holds a row of Tanya's: %v", what, o)
				}
			}
		}

		// ── reads ──
		ck("Tanya's order by its id is not found", func(c *C) {
			r := c.get(keeper2, pRow("orders", str(w.custOrder, "id")))
			c.want(r.status == 404, "%s", r)
			c.noLeak(r, w.custOrder)
		})
		ck("Tanya's order by its order code is not found", func(c *C) {
			for _, code := range []string{str(w.custOrder, "order_code"), strings.ToLower(str(w.custOrder, "order_code"))} {
				r := c.get(keeper2, pRow("orders", code))
				c.want(r.status == 404, "%s", r)
				c.noLeak(r, w.custOrder)
			}
		})
		ck("Tanya's orders are in no list of theirs", func(c *C) {
			own := c.list(keeper2, "orders")
			noTanya(c, "the list", own)
			c.want(len(own) == 1 && str(own[0], "id") == str(w.custGupta, "id"), "their list holds %d orders, want Gupta's one (Ramesh's): %v", len(own), ids(own))
			noTanya(c, "?shop=<Tanya's id>", c.list(keeper2, "orders", "shop", w.tanyaID))
			noTanya(c, "?shop=tanya-agency", c.list(keeper2, "orders", "shop", "tanya-agency"))
			noTanya(c, "?order_code=", c.list(keeper2, "orders", "order_code", str(w.custOrder, "order_code")))
			noTanya(c, "?customer=", c.list(keeper2, "orders", "customer", w.custProfile))
			for _, f := range []string{"new", "progress", "done", "cancelled"} {
				noTanya(c, "?filter="+f, c.list(keeper2, "orders", "filter", f))
			}
			noTanya(c, "?q=Ramesh", c.list(keeper2, "orders", "q", "Ramesh"))
		})
		ck("the lines and history of Tanya's order are not readable", func(c *C) {
			for _, id := range w.custItems {
				r := c.get(keeper2, pRow("order_items", id))
				c.want(r.status == 404 || r.status == 403, "order_items/%s: %s", id, r)
			}
			for _, id := range w.custEvents {
				r := c.get(keeper2, pRow("order_events", id))
				c.want(r.status == 404 || r.status == 403, "order_events/%s: %s", id, r)
			}
			for _, coll := range []string{"order_items", "order_events"} {
				rows := c.seen(keeper2, coll, "order", str(w.custOrder, "id"))
				c.want(len(rows) == 0, "%s?order=<Tanya's order> lists %v", coll, rows)
				for _, row := range c.seen(keeper2, coll) {
					for _, o := range tanyaOrders() {
						c.want(str(row, "order") != str(o, "id"), "%s lists a row of Tanya's order %s: %v", coll, str(o, "order_code"), row)
					}
				}
			}
		})
		ck("Tanya's inactive product is not readable", func(c *C) {
			r := c.get(keeper2, pRow("products", w.tanyaHidden))
			c.want(r.status == 404, "%s", r)
			for _, q := range [][]string{nil, {"shop", w.tanyaID}, {"is_active", "false"}, {"q", "Kulfi"}} {
				for _, p := range c.list(keeper2, "products", q...) {
					c.want(str(p, "id") != w.tanyaHidden, "the list %v holds Tanya Kulfi", q)
				}
			}
		})
		ck("Tanya's shopkeepers are not readable", func(c *C) {
			r := c.get(keeper2, pRow("shopkeepers", w.keeperRow))
			c.want(r.status == 404 || r.status == 403, "%s", r)
			c.want(!strings.Contains(string(r.body), "keeper@test.in"), "the answer names Tanya's shopkeeper: %s", r)
			for _, k := range c.list(keeper2, "shopkeepers") {
				c.want(str(k, "shop") != w.tanyaID, "the list of shopkeepers holds Tanya's: %v", k)
			}
		})
		ck("a customer of Tanya's is not readable: profile, address", func(c *C) {
			r := c.get(keeper2, pRow("customers", w.custProfile))
			c.want(r.status == 404, "customers: %s", r)
			r = c.get(keeper2, pRow("addresses", w.custAddr))
			c.want(r.status == 404, "addresses: %s", r)
		})
		ck("the dashboard asked for Tanya's shop counts only their own", func(c *C) {
			own := c.get(keeper2, "/api/reports/dashboard")
			asked := c.get(keeper2, "/api/reports/dashboard", "shop", w.tanyaID)
			c.want(own.status == 200 && asked.status == 200, "%s; %s", own, asked)
			for _, k := range []string{"today_orders", "today_sales", "cod_to_collect", "upi_received", "new_orders"} {
				c.want(fmt.Sprint(own.obj()[k]) == fmt.Sprint(asked.obj()[k]), "%s: %v on their own, %v asking for Tanya's", k, own.obj()[k], asked.obj()[k])
			}
			c.want(isNum(asked.obj(), "today_orders", 1), "today_orders %v: Gupta's one order today is Ramesh's (Tanya has 3)", asked.obj()["today_orders"])
			for _, p := range objs(asked.obj()["low_stock"]) {
				c.want(str(p, "shop") != "Tanya Agency", "low_stock holds Tanya's %v", p)
			}
			c.want(emptyList(asked.obj(), "shops"), "shops: %v", asked.obj()["shops"])
		})
		ck("the export asked for Tanya's shop holds only their own", func(c *C) {
			day := c.s.clock.today()
			r := c.get(keeper2, "/api/exports/orders", "from", day, "to", day, "shop", w.tanyaID)
			c.want(r.status == 200, "%s", r)
			body := string(r.body)
			for _, o := range tanyaOrders() {
				c.want(!strings.Contains(body, str(o, "order_code")), "the export holds Tanya's %s", str(o, "order_code"))
			}
			c.want(!strings.Contains(body, "Tanya Agency"), "the export names Tanya Agency")
			c.want(strings.Contains(body, str(w.custGupta, "order_code")), "the export lacks Gupta's own order %s:\n%s", str(w.custGupta, "order_code"), body)
		})

		ck("the schema and the catalog hold nothing of Tanya's but what is public", func(c *C) {
			for _, path := range []string{"/api/_schema", "/api/views/catalog"} {
				r := c.get(keeper2, path)
				c.want(r.status == 200, "%s", r)
				body := string(r.body)
				for _, secret := range []string{"keeper@test.in", "9876543210", "Tanya Kulfi", w.tanyaHidden, w.keeperRow,
					str(w.custOrder, "id"), str(w.custOrder, "order_code"), str(w.cust2Order, "order_code")} {
					c.want(secret == "" || !strings.Contains(body, secret), "%s holds %q", path, secret)
				}
			}
		})

		// ── writes ──
		ck("Tanya's shop cannot be changed or deleted", func(c *C) {
			before := c.get(owner, pRow("shops", w.tanyaID)).obj()
			r := c.patch(keeper2, pRow("shops", w.tanyaID), J{"upi_id": "evil@upi", "is_open": false, "name": "Evil", "phone": "9999999999"})
			c.want(r.status == 403 || r.status == 404, "PATCH: %s", r)
			r = c.del(keeper2, pRow("shops", w.tanyaID))
			c.want(r.status == 403 || r.status == 404, "DELETE: %s", r)
			c.unchanged(pRow("shops", w.tanyaID), before, "name", "upi_id", "is_open", "phone")
		})
		ck("Tanya's products cannot be changed, deleted or have their stock moved", func(c *C) {
			id := w.ids["Thums Up"]
			before := c.get(owner, pRow("products", id)).obj()
			r := c.patch(keeper2, pRow("products", id), J{"price": 1, "stock_count": 999, "is_active": false})
			c.want(r.status == 403 || r.status == 404, "PATCH: %s", r)
			r = c.post(keeper2, pAction("products", id, "adjust_stock"), J{"delta": 50})
			c.want(r.status == 403 || r.status == 404, "adjust_stock: %s", r)
			r = c.del(keeper2, pRow("products", id))
			c.want(r.status == 403 || r.status == 404, "DELETE: %s", r)
			c.unchanged(pRow("products", id), before, "price", "stock_count", "is_active", "shop")
			r = c.patch(keeper2, pRow("products", w.tanyaHidden), J{"is_active": true})
			c.want(r.status == 403 || r.status == 404, "PATCH of Tanya's inactive product: %s", r)
		})
		ck("no product is added to Tanya's shop", func(c *C) {
			r := c.post(keeper2, pColl("products"), J{"shop": w.tanyaID, "name": "Sneaky", "unit": "1", "price": 5})
			c.want(r.refused(), "%s", r)
			for _, p := range c.list(owner, "products", "shop", w.tanyaID) {
				c.want(str(p, "name") != "Sneaky", "Sneaky is at Tanya's: %v", p)
			}
		})
		ck("their own product cannot be moved into Tanya's shop", func(c *C) {
			id := w.ids["Parle-G"]
			r := c.patch(keeper2, pRow("products", id), J{"shop": w.tanyaID})
			got := c.get(owner, pRow("products", id)).obj()
			c.want(str(got, "shop") == w.guptaID, "Parle-G's shop is now %v (the PATCH answered %s)", got["shop"], r)
		})
		ck("Tanya's orders take no step, action or write of theirs", func(c *C) {
			ord, upi := str(w.custOrder, "id"), str(w.custUPI, "id")
			before := c.get(owner, pRow("orders", ord)).obj()
			beforeUPI := c.get(owner, pRow("orders", upi)).obj()
			for _, step := range []string{"confirm", "pack", "dispatch", "ready", "deliver"} {
				r := c.post(keeper2, pFlow("orders", ord, "status", step), nil)
				c.want(r.status == 404, "status/%s: %s", step, r)
			}
			r := c.post(keeper2, pFlow("orders", ord, "status", "cancel"), J{"reason": "evil"})
			c.want(r.status == 404, "status/cancel: %s", r)
			r = c.post(keeper2, pFlow("orders", str(w.custOrder, "order_code"), "status", "cancel"), J{"reason": "evil"})
			c.want(r.status == 404, "status/cancel by order code: %s", r)
			r = c.post(keeper2, pFlow("orders", upi, "payment_status", "mark_paid"), nil)
			c.want(r.status == 404, "payment_status/mark_paid: %s", r)
			r = c.post(keeper2, pAction("orders", ord, "bill_sent"), nil)
			c.want(r.status == 404, "bill_sent: %s", r)
			r = c.patch(keeper2, pRow("orders", ord), J{"status": "delivered", "grand_total": 0})
			c.want(r.status == 403 || r.status == 404, "PATCH: %s", r)
			r = c.del(keeper2, pRow("orders", ord))
			c.want(r.status == 403 || r.status == 404, "DELETE: %s", r)
			c.unchanged(pRow("orders", ord), before, "status", "payment_status", "grand_total", "whatsapp_bill_sent_at", "cancelled_by")
			c.unchanged(pRow("orders", upi), beforeUPI, "status", "payment_status")
		})
		ck("no line or history is written into Tanya's order", func(c *C) {
			ord := str(w.custOrder, "id")
			r := c.post(keeper2, pColl("order_items"), J{"order": ord, "product": w.ids["Thums Up"], "name": "Free", "unit": "1", "price": 0, "quantity": 1})
			c.want(r.refused(), "order_items: %s", r)
			r = c.post(keeper2, pColl("order_events"), J{"order": ord, "status": "delivered"})
			c.want(r.refused(), "order_events: %s", r)
			full := c.get(owner, pRow("orders", ord)).obj()
			c.want(len(expanded(full, "order_items")) == 1 && len(expanded(full, "order_events")) == 1,
				"Tanya's order has %d lines and %d events", len(expanded(full, "order_items")), len(expanded(full, "order_events")))
		})
		ck("they cannot make themselves Tanya's shopkeeper", func(c *C) {
			r := c.post(keeper2, pColl("shopkeepers"), J{"shop": w.tanyaID, "name": "Me Too", "phone": "9123456789", "email": "keeper2@test.in"})
			c.want(r.refused(), "%s", r)
			me := c.get(keeper2, "/api/me").obj()
			scope, _ := me["scope"].(map[string]any)
			c.want(str(scope, "shop") == w.guptaID, "their scope is now %v", scope)
		})
		// The Go code: "The handover code is the customer's alone: no admin
		// query reads it" (orders.go, ownOrder; adminorders.go never selects
		// delivery_otp). The shop's own shopkeeper and the owner do not see it.
		ck("the delivery code is the customer's alone, even to the order's own shop", func(c *C) {
			ord := str(w.custOrder, "id")
			for _, p := range []*person{keeper, owner} {
				r := c.get(p, pRow("orders", ord))
				c.want(r.status == 200, "%s reads the order: %s", p.label, r)
				_, has := r.obj()["delivery_otp"]
				c.want(!has, "%s reads delivery_otp %v", p.label, r.obj()["delivery_otp"])
				for _, o := range c.list(p, "orders") {
					if _, has := o["delivery_otp"]; has {
						c.Errorf("%s's list holds delivery_otp", p.label)
						break
					}
				}
			}
		})
	})
}

// TestCustomerIsolation: Suresh against Ramesh's orders, addresses, profile
// and wishlist.
func TestCustomerIsolation(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		s := boot(t, b)
		w := seedWorld(t, s)
		ck := func(name string, fn func(c *C)) {
			check(t, s, "isolation", "customer: "+name, func(c *C) { c.needWorld(w); fn(c) })
		}
		ramesh := func() []J { return []J{w.custOrder, w.custUPI, w.custGupta} }
		noRamesh := func(c *C, what string, rows []J) {
			c.T.Helper()
			for _, o := range rows {
				for _, t := range ramesh() {
					if str(o, "id") == str(t, "id") {
						c.Errorf("%s holds Ramesh's order %s", what, str(t, "order_code"))
					}
				}
				for _, id := range []string{w.custAddr, w.custProfile, w.custWish} {
					if id != "" && str(o, "id") == id {
						c.Errorf("%s holds Ramesh's row %s", what, id)
					}
				}
				if str(o, "customer") == w.custProfile {
					c.Errorf("%s holds a row of Ramesh's: %v", what, o)
				}
			}
		}
		// What only Ramesh's own reads may hold.
		secrets := func() []string {
			s := []string{w.custProfile, w.custAddr, "Gali 3", "cust@test.in", "9811111111"}
			for _, o := range ramesh() {
				s = append(s, str(o, "id"), str(o, "order_code"))
			}
			return s
		}

		// ── orders ──
		ck("an order by its id is not found", func(c *C) {
			for _, o := range ramesh() {
				r := c.get(cust2, pRow("orders", str(o, "id")))
				c.want(r.status == 404, "%s", r)
				c.noLeak(r, o)
			}
		})
		ck("an order by its order code is not found", func(c *C) {
			for _, o := range ramesh() {
				for _, code := range []string{str(o, "order_code"), strings.ToLower(str(o, "order_code"))} {
					r := c.get(cust2, pRow("orders", code))
					c.want(r.status == 404, "%s", r)
					c.noLeak(r, o)
				}
			}
		})
		ck("an order is in no list of theirs", func(c *C) {
			noRamesh(c, "the list", c.list(cust2, "orders"))
			noRamesh(c, "?customer=", c.list(cust2, "orders", "customer", w.custProfile))
			noRamesh(c, "?order_code=", c.list(cust2, "orders", "order_code", str(w.custOrder, "order_code")))
			noRamesh(c, "?shop=", c.list(cust2, "orders", "shop", w.tanyaID))
			for _, f := range []string{"new", "progress", "done", "cancelled"} {
				noRamesh(c, "?filter="+f, c.list(cust2, "orders", "filter", f))
			}
			noRamesh(c, "?q=Ramesh", c.list(cust2, "orders", "q", "Ramesh"))
			mine := c.list(cust2, "orders")
			c.want(len(mine) == 1 && str(mine[0], "id") == str(w.cust2Order, "id"), "Suresh lists %d orders, want his one", len(mine))
		})
		ck("an order's lines and history are not readable, nor in their own order's expand", func(c *C) {
			for _, id := range w.custItems {
				r := c.get(cust2, pRow("order_items", id))
				c.want(r.status == 404 || r.status == 403, "order_items/%s: %s", id, r)
			}
			for _, id := range w.custEvents {
				r := c.get(cust2, pRow("order_events", id))
				c.want(r.status == 404 || r.status == 403, "order_events/%s: %s", id, r)
			}
			for _, coll := range []string{"order_items", "order_events"} {
				rows := c.seen(cust2, coll, "order", str(w.custOrder, "id"))
				c.want(len(rows) == 0, "%s?order=<Ramesh's order> lists %v", coll, rows)
				for _, row := range c.seen(cust2, coll) {
					c.want(str(row, "order") == str(w.cust2Order, "id"), "%s lists a row of another order: %v", coll, row)
				}
			}
			own := c.get(cust2, pRow("orders", str(w.cust2Order, "id")))
			c.want(own.status == 200, "Suresh's own order: %s", own)
			for _, name := range []string{"order_items", "order_events"} {
				for _, row := range expanded(own.obj(), name) {
					c.want(!contains(w.custItems, str(row, "id")) && !contains(w.custEvents, str(row, "id")), "Suresh's order expands Ramesh's %s row %v", name, row)
				}
			}
			c.noLeak(own, w.custOrder)
		})
		ck("an order takes no step or write of theirs", func(c *C) {
			ord, upi := str(w.custOrder, "id"), str(w.custUPI, "id")
			before := c.get(cust, pRow("orders", ord)).obj()
			beforeUPI := c.get(cust, pRow("orders", upi)).obj()
			for _, name := range []string{str(w.custOrder, "order_code"), ord} {
				r := c.post(cust2, pFlow("orders", name, "status", "cancel"), nil)
				c.want(r.status == 404, "cancel %s: %s", name, r)
			}
			r := c.post(cust2, pFlow("orders", str(w.custUPI, "order_code"), "payment_status", "claim"), J{"utr": "EVIL123456"})
			c.want(r.status == 404, "claim: %s", r)
			r = c.patch(cust2, pRow("orders", ord), J{"note": "evil", "status": "cancelled"})
			c.want(r.status == 403 || r.status == 404, "PATCH: %s", r)
			r = c.del(cust2, pRow("orders", ord))
			c.want(r.status == 403 || r.status == 404, "DELETE: %s", r)
			c.unchangedAs(cust, pRow("orders", ord), before, "status", "note", "cancelled_by")
			c.unchangedAs(cust, pRow("orders", upi), beforeUPI, "status", "payment_status", "upi_reference")
		})

		// ── addresses ──
		ck("an address is not readable, by id or in a list", func(c *C) {
			r := c.get(cust2, pRow("addresses", w.custAddr))
			c.want(r.status == 404, "%s", r)
			c.want(!strings.Contains(string(r.body), "Gali 3"), "the answer holds the address: %s", r)
			noRamesh(c, "the list", c.list(cust2, "addresses"))
			noRamesh(c, "?customer=", c.list(cust2, "addresses", "customer", w.custProfile))
			noRamesh(c, "?q=Gali", c.list(cust2, "addresses", "q", "Gali"))
		})
		ck("an address cannot be changed or deleted", func(c *C) {
			before := c.get(cust, pRow("addresses", w.custAddr)).obj()
			r := c.patch(cust2, pRow("addresses", w.custAddr), J{"house_street": "Hacked", "is_default": false})
			c.want(r.status == 404, "PATCH: %s", r)
			r = c.del(cust2, pRow("addresses", w.custAddr))
			c.want(r.status == 404, "DELETE: %s", r)
			c.unchangedAs(cust, pRow("addresses", w.custAddr), before, "house_street", "is_default")
		})
		ck("an address made naming Ramesh as its customer is Suresh's", func(c *C) {
			r := c.post(cust2, pColl("addresses"), J{"customer": w.custProfile, "label": "Home", "house_street": "Planted", "area": "Sidhpura (town)"})
			if r.created() {
				c.want(str(r.obj(), "customer") == w.cust2Profile, "the address is %v's", r.obj()["customer"])
			}
			for _, a := range c.list(cust, "addresses") {
				c.want(str(a, "house_street") != "Planted", "Ramesh has the planted address")
			}
		})

		// ── profile ──
		ck("a profile is not readable, by id or in a list", func(c *C) {
			r := c.get(cust2, pRow("customers", w.custProfile))
			c.want(r.status == 404, "%s", r)
			c.want(!strings.Contains(string(r.body), "9811111111"), "the answer holds Ramesh's phone: %s", r)
			noRamesh(c, "the list", c.list(cust2, "customers"))
			noRamesh(c, "?phone=", c.list(cust2, "customers", "phone", "+919811111111"))
			me := c.get(cust2, "/api/me").obj()
			c.want(str(me, "profile") == w.cust2Profile, "Suresh's me names profile %v", me["profile"])
		})
		ck("a profile cannot be changed or deleted", func(c *C) {
			before := c.get(cust, pRow("customers", w.custProfile)).obj()
			r := c.patch(cust2, pRow("customers", w.custProfile), J{"name": "Hacked", "phone": "9999999999"})
			c.want(r.status == 404, "PATCH: %s", r)
			r = c.del(cust2, pRow("customers", w.custProfile))
			c.want(r.status == 403 || r.status == 404, "DELETE: %s", r)
			c.unchangedAs(cust, pRow("customers", w.custProfile), before, "name", "phone")
		})

		// ── wishlist ──
		ck("a wishlist row is in no list of theirs, and cannot be deleted", func(c *C) {
			noRamesh(c, "the list", c.list(cust2, "wishlist"))
			noRamesh(c, "?customer=", c.list(cust2, "wishlist", "customer", w.custProfile))
			c.need(w.custWish != "", "Ramesh's wishlist row's id")
			r := c.del(cust2, pRow("wishlist", w.custWish))
			c.want(r.status == 404 || r.status == 403, "DELETE: %s", r)
			c.want(len(c.list(cust, "wishlist")) == 1, "Ramesh's wishlist lost its row")
		})

		// ── views, reports, exports, the schema ──
		ck("the catalog and the schema hold nothing of Ramesh's", func(c *C) {
			for _, path := range []string{"/api/views/catalog", "/api/_schema"} {
				r := c.get(cust2, path)
				c.want(r.status == 200, "%s", r)
				for _, s := range secrets() {
					c.want(s == "" || !strings.Contains(string(r.body), s), "%s holds %q", path, s)
				}
			}
		})
		ck("no dashboard or export", func(c *C) {
			day := c.s.clock.today()
			r := c.get(cust2, "/api/reports/dashboard")
			c.want(r.status == 403, "dashboard: %s", r)
			r = c.get(cust2, "/api/exports/orders", "from", day, "to", day)
			c.want(r.status == 403, "export: %s", r)
			for _, s := range secrets() {
				c.want(s == "" || !strings.Contains(string(r.body), s), "the export's refusal holds %q", s)
			}
		})

		// ── nobody signed in ──
		ck("nobody signed in reads none of it", func(c *C) {
			for _, coll := range []string{"orders", "addresses", "customers", "wishlist", "order_items", "order_events", "shopkeepers"} {
				noRamesh(c, "anyone's list of "+coll, c.list(anyone, coll))
			}
			for _, p := range []string{pRow("orders", str(w.custOrder, "id")), pRow("orders", str(w.custOrder, "order_code")),
				pRow("addresses", w.custAddr), pRow("customers", w.custProfile)} {
				r := c.get(anyone, p)
				c.want(r.refused() && r.status != 400, "%s", r)
				c.noLeak(r, w.custOrder)
			}
		})
	})
}

// noLeak fails where a refusal's body holds what only the row's readers may
// see.
func (c *C) noLeak(r *resp, row J) {
	c.T.Helper()
	if r.ok() {
		return
	}
	body := string(r.body)
	for _, k := range []string{"customer_phone", "address_text", "delivery_otp", "customer_name", "grand_total"} {
		if v := str(row, k); len(v) > 3 && strings.Contains(body, v) {
			c.Errorf("the refusal holds the row's %s %q: %s", k, v, r)
		}
	}
}

// unchanged fails where the row, read by the owner, is not as before in the
// fields named.
func (c *C) unchanged(path string, before J, fields ...string) {
	c.T.Helper()
	c.unchangedAs(owner, path, before, fields...)
}

func (c *C) unchangedAs(p *person, path string, before J, fields ...string) {
	c.T.Helper()
	r := c.get(p, path)
	if r.status != 200 {
		c.Errorf("reading %s back as %s: %s", path, p.label, r)
		return
	}
	now := r.obj()
	for _, f := range fields {
		if fmt.Sprint(now[f]) != fmt.Sprint(before[f]) {
			c.Errorf("%s's %s changed: %v → %v", path, f, before[f], now[f])
		}
	}
}
