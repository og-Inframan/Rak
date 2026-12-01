package conformance

import (
	"testing"
)

// refusalsApp is the app of a live Go app's refusals (testdata).
const refusalsApp = "../testdata/refusals.app.yaml"

// TestMovedAppRefusals: what a Go app moving onto the engine refuses, it
// refuses over HTTP in its own words and with its status: an action's
// checks and an empty request (400), a range too long (400, to), a step's
// input check (400) apart from its refusal (409, naming the row's state),
// and a slug no try could make (409, name).
func TestMovedAppRefusals(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		s := bootFile(t, b, refusalsApp)
		var shopID, productID, orderID, otp string
		ok := check(t, s, "moved", "the world: a shop, a product, a customer's order", func(c *C) {
			r := c.post(owner, pColl("shops"), J{"name": "Tanya Agency"})
			c.want(r.created() && str(r.obj(), "slug") == "tanya-agency", "the shop: %s", r)
			shopID = str(r.obj(), "id")
			r = c.post(owner, pColl("products"), J{"shop": shopID, "name": "Thums Up", "price": 40, "mrp": 45})
			c.want(r.created(), "the product: %s", r)
			productID = str(r.obj(), "id")
			r = c.post(cust, pColl("orders"), J{"shop": shopID, "item": "Thums Up"})
			c.want(r.created(), "the order: %s", r)
			orderID = str(r.obj(), "id")
			otp = str(r.obj(), "delivery_otp") // the customer's own code
			c.want(len(otp) == 4, "the customer reads their code: %s", r)
		})
		ck := func(name string, fn func(c *C)) {
			check(t, s, "moved", name, func(c *C) {
				c.need(ok, "the world")
				fn(c)
			})
		}

		ck("400 a quick change's own checks, the form keeping its sentences", func(c *C) {
			quick := pAction("products", productID, "quick_change")
			r := c.post(owner, quick, J{"price": 0})
			c.shape(r, 400, "")
			c.want(r.msg() == "Price 0 se zyada hona chahiye.", "%s", r)
			r = c.post(owner, quick, J{"price": -1})
			c.want(r.msg() == "Price 0 se zyada hona chahiye.", "%s", r)
			r = c.post(owner, quick, J{"price": 50})
			c.shape(r, 400, "")
			c.want(r.msg() == "Price MRP se zyada nahi ho sakta.", "%s", r)
			r = c.patch(owner, pRow("products", productID), J{"price": 50})
			c.want(r.status == 400 && r.msg() == "The MRP cannot be less than the price.", "the form's rule: %s", r)
			r = c.patch(owner, pRow("products", productID), J{"price": 0})
			c.want(r.status == 400 && r.msg() == "Enter a price above ₹0.", "the form's field: %s", r)
			r = c.post(owner, quick, J{"price": 44})
			c.want(r.ok() && r.obj()["price"] == 44.0, "a price within the MRP: %s", r)
		})
		ck("400 nothing to change", func(c *C) {
			for _, body := range []J{{}, {"price": nil, "stock_count": ""}, {"nope": 1}} {
				r := c.post(owner, pAction("products", productID, "quick_change"), body)
				c.shape(r, 400, "")
				c.want(r.msg() == "Nothing to change.", "the action: %s", r)
			}
			// An update sends nothing where it names no field it may change (a
			// null names one: it empties it).
			for _, body := range []J{{}, {"nope": 1, "id": "x"}} {
				r := c.patch(owner, pRow("products", productID), body)
				c.shape(r, 400, "")
				c.want(r.msg() == "Nothing to change.", "the update: %s", r)
			}
		})
		ck("400 a range too long to export", func(c *C) {
			r := c.get(owner, "/api/exports/orders", "from", "2025-01-01", "to", "2026-11-28")
			c.shape(r, 400, "to")
			c.want(r.msg() == "Choose a range of one year or less.", "%s", r)
			r = c.get(owner, "/api/exports/orders", "from", "2026-11-28", "to", "2026-11-01")
			c.shape(r, 400, "")
			c.want(r.msg() == "Choose a from and a to date, the first not after the second.", "%s", r)
		})
		ck("400 a wrong delivery code, 409 a cancel naming the state", func(c *C) {
			wrong := "0000"
			if otp == wrong {
				wrong = "1111"
			}
			deliver := pFlow("orders", orderID, "status", "deliver")
			r := c.post(owner, deliver, J{})
			c.shape(r, 400, "otp")
			c.want(r.msg() == "Enter the customer's 4-digit OTP.", "%s", r)
			r = c.post(owner, deliver, J{"otp": wrong})
			c.shape(r, 400, "")
			c.want(r.msg() == "Customer ka 4 ank ka OTP galat hai.", "%s", r)
			r = c.post(owner, deliver, J{"otp": otp})
			c.want(r.ok() && str(r.obj(), "status") == "delivered", "the right code: %s", r)
			r = c.post(owner, pFlow("orders", orderID, "status", "cancel"), J{"reason": "late"})
			c.shape(r, 409, "")
			c.want(r.msg() == "This order is already delivered and cannot be cancelled.", "%s", r)
			r = c.post(owner, deliver, J{"otp": otp})
			c.shape(r, 409, "")
			c.want(r.msg() == "This order cannot move to that status now.", "%s", r)
		})
		ck("409 a shop name no slug can be made of", func(c *C) {
			for _, want := range []string{"tanya-agency-2", "tanya-agency-3"} {
				r := c.post(owner, pColl("shops"), J{"name": "Tanya Agency"})
				c.want(r.created() && str(r.obj(), "slug") == want, "slug %s: %s", want, r)
			}
			r := c.post(owner, pColl("shops"), J{"name": "Tanya Agency"})
			c.shape(r, 409, "name")
			c.want(r.msg() == "Choose a different name for the shop.", "%s", r)
		})
	})
}
