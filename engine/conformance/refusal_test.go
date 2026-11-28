package conformance

import (
	"net/http"
	"sort"
	"strings"
	"testing"
)

// codeOf is the README's code for each refusal's status.
var codeOf = map[int]string{400: "invalid", 403: "forbidden", 404: "not_found", 409: "conflict", 503: "starting", 501: "not_built"}

// shape fails where r is not a refusal as the README writes one: status s,
// a JSON object {"error": "<the sentence>", "code": "<s's code>", "field":
// "<name>"} with nothing else in it, field present where field != "" (and
// "" where it may be absent).
func (c *C) shape(r *resp, status int, field string) {
	c.T.Helper()
	c.want(r.status == status, "status: want %d: %s", status, r)
	ct := r.header.Get("Content-Type")
	c.want(strings.HasPrefix(ct, "application/json"), "Content-Type %q: %s", ct, r)
	m, ok := r.json.(map[string]any)
	if !c.want(ok, "the body is not a JSON object: %s", r) {
		return
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
		if k != "error" && k != "code" && k != "field" {
			c.Errorf("a key the contract has no place for: %q: %s", k, r)
		}
	}
	sort.Strings(keys)
	e, isStr := m["error"].(string)
	c.want(isStr && strings.TrimSpace(e) != "", "error: want the sentence, got %v: %s", m["error"], r)
	c.want(m["code"] == codeOf[r.status], "code: want %q for %d, got %v: %s", codeOf[r.status], r.status, m["code"], r)
	if f, has := m["field"]; has {
		fs, isStr := f.(string)
		c.want(isStr && fs != "", "field: want a field's name, got %v: %s", f, r)
	}
	if field != "" {
		c.want(m["field"] == field, "field: want %q, got %v (keys %v): %s", field, m["field"], keys, r)
	}
}

// TestRefusalShape: every kind of refusal is the README's JSON.
func TestRefusalShape(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		s := boot(t, b)
		w := seedWorld(t, s)
		ck := func(name string, fn func(c *C)) {
			check(t, s, "refusal", name, func(c *C) { c.needWorld(w); fn(c) })
		}
		ck("400 a wrong value names its field", func(c *C) {
			r := c.post(owner, pColl("products"), J{"shop": w.tanyaID, "name": "Free", "unit": "1", "price": 0})
			c.shape(r, 400, "price")
			c.want(r.msg() == "Enter a price above ₹0.", "%s", r)
		})
		ck("400 a missing value names its field", func(c *C) {
			r := c.post(owner, pColl("products"), J{"shop": w.tanyaID, "unit": "1", "price": 5})
			c.shape(r, 400, "name")
			c.want(r.msg() == "Enter the product's name.", "%s", r)
		})
		ck("400 a rule across fields", func(c *C) {
			r := c.post(owner, pColl("products"), J{"shop": w.tanyaID, "name": "Cheap", "unit": "1", "price": 50, "mrp": 40})
			c.shape(r, 400, "")
			c.want(r.msg() == "The MRP cannot be less than the price.", "%s", r)
		})
		ck("400 an address with no area (the Go code: validate.go, clean)", func(c *C) {
			r := c.post(cust, pColl("addresses"), J{"label": "Home", "house_street": "H 1"})
			c.shape(r, 400, "area")
			c.want(r.msg() == "Choose an area from the list.", "%s", r)
		})
		ck("400 a transition's input names its field", func(c *C) {
			r := c.post(keeper, pFlow("orders", str(w.custOrder, "id"), "status", "cancel"), J{"reason": " "})
			c.shape(r, 400, "reason")
			c.want(r.msg() == "Write a reason for cancelling.", "%s", r)
		})
		ck("403 a role the route is not for", func(c *C) {
			c.shape(c.get(cust, "/api/reports/dashboard"), 403, "")
		})
		ck("403 a create the role may not make", func(c *C) {
			c.shape(c.post(cust, pColl("shops"), J{"name": "Mine", "address": "x", "area": "y"}), 403, "")
		})
		ck("404 a row that is not there", func(c *C) {
			c.shape(c.get(owner, pRow("products", "00000000-0000-4000-8000-000000000000")), 404, "")
		})
		ck("404 a row that is not theirs", func(c *C) {
			c.shape(c.get(cust2, pRow("orders", str(w.custOrder, "order_code"))), 404, "")
		})
		ck("409 a unique value taken", func(c *C) {
			r := c.post(owner, pColl("shopkeepers"), J{"shop": w.guptaID, "name": "Dup", "phone": "9876543210"})
			c.shape(r, 409, "")
			c.want(r.msg() == "That mobile number is already a shopkeeper.", "%s", r)
			if f, has := r.obj()["field"]; has {
				c.want(f == "phone", "field: %v", f)
			}
		})
		ck("409 a step not possible now", func(c *C) {
			r := c.post(keeper, pFlow("orders", str(w.custOrder, "id"), "payment_status", "refunded"), nil)
			c.shape(r, 409, "")
			c.want(r.msg() == "No refund is due on this order.", "%s", r)
		})
		ck("409 a checkout refused", func(c *C) {
			r := c.post(cust, checkoutPath, J{"shop": "tanya-agency", "customer_name": "Ramesh", "customer_phone": "9811111111",
				"fulfilment": "pickup", "payment_method": "cod", "items": []J{{"product": w.ids["Parle-G"], "qty": 1}}})
			c.shape(r, 409, "")
			c.want(r.msg() == "An item in your cart is no longer available. Please check your cart.", "%s", r)
		})
		ck("a 4xx says nothing of the database", func(c *C) {
			for _, r := range []*resp{
				c.post(owner, pColl("shopkeepers"), J{"shop": w.guptaID, "name": "Dup", "phone": "9876543210"}),
				c.post(owner, pColl("products"), J{"shop": "00000000-0000-4000-8000-000000000000", "name": "Ghost", "unit": "1", "price": 5}),
				c.post(owner, pColl("delivery_areas"), J{"name": "Sidhpura (town)", "kind": "town"}),
			} {
				low := strings.ToLower(string(r.body))
				for _, word := range []string{"sql", "pq:", "pgx", "duplicate key", "constraint", "violates", "relation ", "store:", "mem:"} {
					c.want(!strings.Contains(low, word), "the refusal speaks of the database (%q): %s", word, r)
				}
				c.want(r.status < 500, "a person's mistake is not a 5xx: %s", r)
			}
		})
	})
}

// TestUnknownIs404: an unknown collection, row, flow, transition, action,
// view, report, export or route is a 404 refusal, never the frontend's page
// (the Go code: "Every other /api path is the API's own 404").
func TestUnknownIs404(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		s := boot(t, b)
		var product string
		check(t, s, "setup", "a product to name", func(c *C) {
			if ps := c.list(anyone, "products"); len(ps) > 0 {
				product = str(ps[0], "id")
			}
		})
		if product == "" {
			product = "00000000-0000-4000-8000-000000000001"
		}
		ghost := "00000000-0000-4000-8000-000000000000"
		routes := []struct{ method, path string }{
			{"GET", "/api/c/nope"},
			{"POST", "/api/c/nope"},
			{"GET", "/api/c/nope/" + ghost},
			{"PATCH", "/api/c/nope/" + ghost},
			{"DELETE", "/api/c/nope/" + ghost},
			{"POST", "/api/c/nope/checkout"},
			{"POST", "/api/c/products/checkout"},
			{"GET", pRow("products", ghost)},
			{"PATCH", pRow("products", ghost)},
			{"DELETE", pRow("products", ghost)},
			{"POST", pAction("products", product, "nope")},
			{"POST", pFlow("products", product, "status", "confirm")},
			{"POST", pFlow("orders", ghost, "status", "confirm")},
			{"POST", pFlow("orders", ghost, "nope", "go")},
			{"GET", "/api/views/nope"},
			{"GET", "/api/reports/nope"},
			{"GET", "/api/exports/nope"},
			{"GET", "/api/nope"},
			{"POST", "/api/nope"},
			{"GET", "/api/c"},
			{"GET", "/api/"},
		}
		for _, rt := range routes {
			rt := rt
			check(t, s, "unknown", rt.method+" "+rt.path, func(c *C) {
				var body any
				if rt.method == "POST" || rt.method == "PATCH" {
					body = J{}
				}
				r := c.do(owner, rt.method, rt.path, body)
				if r.status == http.StatusMethodNotAllowed {
					c.Errorf("405 where the route is unknown: want 404: %s", r)
					return
				}
				c.shape(r, 404, "")
			})
		}
	})
}
