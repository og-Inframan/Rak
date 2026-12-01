package conformance

import (
	"testing"
)

// seeded is a small world on a fresh server, for the checks the prototype
// never had: Tanya Agency open, with a UPI ID and its shopkeeper; Gupta
// Kirana with its; a product only its shop sees at each; Ramesh and Suresh,
// each with an address, and orders at both shops.
type seeded struct {
	ok bool

	tanyaID, guptaID string
	keeperRow        string            // Tanya's shopkeepers row
	ids              map[string]string // product name -> id (Tanya's seeded drinks, Parle-G)
	tanyaHidden      string            // Tanya's inactive product
	guptaHidden      string            // Gupta's inactive product

	custProfile, cust2Profile string
	custAddr, cust2Addr       string
	custWish                  string // Ramesh's wishlist row

	custOrder  J // Ramesh's COD delivery order at Tanya, pending
	custUPI    J // Ramesh's UPI pickup order at Tanya, upi_pending
	custGupta  J // Ramesh's order at Gupta
	cust2Order J // Suresh's order at Tanya

	custItems  []string // order_items ids of custOrder
	custEvents []string // order_events ids of custOrder
}

// seedWorld makes the world as a "setup" step (a check whose failure means
// the checks after it cannot be judged: they are skipped, needing it).
func seedWorld(t *testing.T, s *server) *seeded {
	w := &seeded{ids: map[string]string{}}
	check(t, s, "setup", "the world the checks need", func(c *C) {
		must := func(r *resp, ok bool, what string) *resp {
			c.T.Helper()
			if !ok {
				c.Fatalf("setup: %s: %s", what, r)
			}
			return r
		}
		tanya := c.one(owner, "shops", "slug", "tanya-agency")
		if tanya == nil {
			c.Fatalf("setup: the owner lists no shop slug=tanya-agency")
		}
		w.tanyaID = str(tanya, "id")
		r := c.patch(owner, pRow("shops", w.tanyaID), J{"opens_at": "00:00", "closes_at": "23:59", "upi_id": "tanya@upi"})
		must(r, r.status == 200, "Tanya's hours")
		r = c.post(owner, pColl("shops"), J{"name": "Gupta Kirana", "address": "Station Road", "area": "Sidhpura — Station Road",
			"opens_at": "00:00", "closes_at": "23:59", "upi_id": "gupta@upi"})
		w.guptaID = str(must(r, r.created(), "Gupta Kirana").obj(), "id")
		r = c.post(owner, pColl("shopkeepers"), J{"shop": w.tanyaID, "name": "Tanya Keeper", "phone": "9876543210", "email": "keeper@test.in"})
		w.keeperRow = str(must(r, r.created(), "Tanya's shopkeeper").obj(), "id")
		r = c.post(owner, pColl("shopkeepers"), J{"shop": w.guptaID, "name": "Gupta Keeper", "phone": "9876500000", "email": "keeper2@test.in"})
		must(r, r.created(), "Gupta's shopkeeper")

		r = c.post(keeper, pColl("products"), J{"shop": w.tanyaID, "name": "Tanya Kulfi", "unit": "1 cup", "price": 30, "stock_count": 5, "is_active": false})
		w.tanyaHidden = str(must(r, r.created(), "Tanya's inactive product").obj(), "id")
		r = c.post(keeper2, pColl("products"), J{"shop": w.guptaID, "name": "Parle-G", "unit": "250 g", "price": 10, "stock_count": 50})
		must(r, r.created(), "Parle-G")
		r = c.post(keeper2, pColl("products"), J{"shop": w.guptaID, "name": "Gupta Secret", "unit": "1", "price": 5, "stock_count": 5, "is_active": false})
		w.guptaHidden = str(must(r, r.created(), "Gupta's inactive product").obj(), "id")
		for _, p := range c.list(anyone, "products") {
			w.ids[str(p, "name")] = str(p, "id")
		}
		if w.ids["Thums Up"] == "" || w.ids["Parle-G"] == "" {
			c.Fatalf("setup: anyone's list of products lacks Thums Up or Parle-G: %v", w.ids)
		}

		w.custProfile = str(c.get(cust, "/api/me").obj(), "profile")
		w.cust2Profile = str(c.get(cust2, "/api/me").obj(), "profile")
		if w.custProfile == "" || w.cust2Profile == "" || w.custProfile == w.cust2Profile {
			c.Fatalf("setup: Ramesh's and Suresh's profiles: %q, %q", w.custProfile, w.cust2Profile)
		}
		r = c.post(cust, pColl("addresses"), J{"label": "Home", "house_street": "H 12, Gali 3", "area": "Sidhpura (town)", "landmark": "Near temple"})
		w.custAddr = str(must(r, r.created(), "Ramesh's address").obj(), "id")
		r = c.post(cust2, pColl("addresses"), J{"label": "Work", "house_street": "Shop 9, Station Road", "area": "Sidhpura — Station Road"})
		w.cust2Addr = str(must(r, r.created(), "Suresh's address").obj(), "id")
		r = c.post(cust, pColl("wishlist"), J{"product": w.ids["Sprite"]})
		must(r, r.created(), "Ramesh's wishlist row")
		if rows := c.list(cust, "wishlist"); len(rows) == 1 {
			w.custWish = str(rows[0], "id")
		}

		place := func(p *person, body J, what string) J {
			c.T.Helper()
			r := c.post(p, checkoutPath, body)
			must(r, r.status == 201, what)
			o := c.one(p, "orders", "order_code", str(r.obj(), "order_code"))
			if o == nil {
				c.Fatalf("setup: %s: its order_code %q is not listed", what, str(r.obj(), "order_code"))
			}
			return o
		}
		line := func(name string) []J { return []J{{"product": w.ids[name], "qty": 1}} }
		w.custOrder = place(cust, J{"shop": "tanya-agency", "customer_name": "Ramesh", "customer_phone": "9811111111", "fulfilment": "delivery",
			"address": w.custAddr, "payment_method": "cod", "items": line("Thums Up")}, "Ramesh's order at Tanya")
		w.custUPI = place(cust, J{"shop": "tanya-agency", "customer_name": "Ramesh", "customer_phone": "9811111111", "fulfilment": "pickup",
			"payment_method": "upi", "items": line("Sprite")}, "Ramesh's UPI order at Tanya")
		w.custGupta = place(cust, J{"shop": "gupta-kirana", "customer_name": "Ramesh", "customer_phone": "9811111111", "fulfilment": "pickup",
			"payment_method": "cod", "items": line("Parle-G")}, "Ramesh's order at Gupta")
		w.cust2Order = place(cust2, J{"shop": "tanya-agency", "customer_name": "Suresh", "customer_phone": "9822222222", "fulfilment": "pickup",
			"payment_method": "cod", "items": line("Limca")}, "Suresh's order at Tanya")
		full := c.get(cust, pRow("orders", str(w.custOrder, "id")))
		w.custItems = ids(expanded(full.obj(), "order_items"))
		w.custEvents = ids(expanded(full.obj(), "order_events"))
		w.ok = true
	})
	return w
}

// needWorld skips a check whose world was not made.
func (c *C) needWorld(w *seeded) {
	c.T.Helper()
	c.need(w.ok, "the world (setup/the world the checks need)")
}
