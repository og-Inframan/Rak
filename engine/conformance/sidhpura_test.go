package conformance

import (
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestSidhpura is the prototype's 87 checks (testdata/test_sidhpura_v0.py),
// in its order and with its expectations, against the engine's HTTP API.
// Each is named "<area>/<number>. <the prototype's name for it>".
//
// Translations from the prototype, where its routes and the engine's differ
// (each also noted where it is made):
//   - PocketBase's records API (/api/collections/<c>/records[/<id>]) is
//     /api/c/<c>[/<id>]; /api/engine/<c>/<id>/flows|actions/… is
//     /api/c/<c>/<id>/flows|actions/…; /api/engine/me, views, reports,
//     exports and _timers lose their /engine.
//   - A PocketBase filter (slug='tanya-agency') is ?slug=tanya-agency.
//   - People sign in with X-Test-User, their phone as RAK Kit gives it
//     (+91…); the owner is ADMIN_STAFF's owner@test.in. The prototype's
//     superuser, who ran the timers, is the owner.
//   - A refusal's sentence is its "error" (PocketBase's "message").
//   - A create succeeds with 200 or 201 (PocketBase answered 200, the Go
//     code 201; the README names none).
//   - An order's lines and history are read from the order's own answer,
//     where its access expands them (order_items and order_events are
//     `via: order`), not by listing order_items and order_events.
//   - Checks 47 and 48: the Go code answers a delivery with no address 400
//     (orderrules.go, clean) and someone else's address 409 (orders.go,
//     create: a shortError); the prototype expected 409 and 400. The Go
//     code is the truth for statuses, so these two expect its statuses.
func TestSidhpura(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		s := boot(t, b)
		sidhpura(t, s)
	})
}

// world is what the checks leave for the ones after them.
type world struct {
	tanyaID, guptaID string
	keeper2Made      bool
	ids              map[string]string // product name -> id
	profile          string            // Ramesh's customers row
	home, work       string            // Ramesh's addresses
	code1            string            // AD-1001
	o1               J
	cancel1          J // the answer to cancelling AD-1001
	o2, o3           J
	code4, code5     string
	dash             J // the owner's dashboard
	csvLines         []string
}

var checkoutPath = pColl("orders") + "/checkout"

func sidhpura(t *testing.T, s *server) {
	w := &world{ids: map[string]string{}}
	ck := func(area, name string, fn func(c *C)) { check(t, s, area, name, fn) }

	// ── roles ──
	ck("access", "01. owner is owner", func(c *C) {
		r := c.get(owner, "/api/me")
		c.want(r.status == 200 && contains(strings_(r.obj()["roles"]), "owner"), "the owner's roles: %s", r)
	})
	ck("access", "02. a customer is a customer, with a profile made at first sign-in", func(c *C) {
		r := c.get(cust, "/api/me")
		w.profile = str(r.obj(), "profile")
		c.want(r.status == 200 && w.profile != "", "Ramesh's me has no profile: %s", r)
	})

	// ── catalog (GET /api/catalog; the engine's /api/views/catalog) ──
	ck("views", "03. catalog: 8 categories, 1 shop, 12 products", func(c *C) {
		r := c.get(anyone, "/api/views/catalog")
		o := r.obj()
		got := [3]int{len(objs(o["categories"])), len(objs(o["shops"])), len(objs(o["products"]))}
		c.want(r.status == 200 && got == [3]int{8, 1, 12}, "got %v categories, shops, products: %s", got, r)
	})
	ck("views", "04. catalog: a product's shop is its slug, its category its slug, its pack computed", func(c *C) {
		r := c.get(anyone, "/api/views/catalog")
		rb := byName(objs(r.obj()["products"]), "Red Bull")
		c.want(rb != nil, "no Red Bull in the catalog: %s", r)
		got := [3]string{str(rb, "shop"), str(rb, "category"), str(rb, "pack")}
		c.want(got == [3]string{"tanya-agency", "beverages", "bottle"}, "Red Bull's shop, category, pack: %v (%v)", got, rb)
	})

	// ── shops ──
	ck("access", "05. owner sets Tanya's hours and UPI ID", func(c *C) {
		tanya := c.one(owner, "shops", "slug", "tanya-agency")
		if tanya == nil {
			c.Fatalf("the owner's list of shops has no slug=tanya-agency")
		}
		w.tanyaID = str(tanya, "id")
		r := c.patch(owner, pRow("shops", w.tanyaID), J{"opens_at": "00:00", "closes_at": "23:59", "upi_id": "tanya@upi"})
		c.want(r.status == 200, "%s", r)
	})
	ck("access", "06. owner adds a shop; its slug is made from its name", func(c *C) {
		r := c.post(owner, pColl("shops"), J{"name": "Gupta Kirana", "address": "Station Road", "area": "Sidhpura — Station Road",
			"opens_at": "00:00", "closes_at": "23:59"})
		if r.created() {
			w.guptaID = str(r.obj(), "id")
		}
		c.want(r.created() && str(r.obj(), "slug") == "gupta-kirana", "%s", r)
	})
	ck("access", "07. a second shop of the name gets slug -2", func(c *C) {
		r := c.post(owner, pColl("shops"), J{"name": "Gupta Kirana", "address": "x", "area": "y", "opens_at": "00:00", "closes_at": "23:59"})
		c.want(str(r.obj(), "slug") == "gupta-kirana-2", "%s", r)
	})
	ck("access", "08. a shop with neither pickup nor delivery is refused with the Go code's sentence", func(c *C) {
		r := c.post(owner, pColl("shops"), J{"name": "Bad", "address": "x", "area": "y", "pickup_available": false, "delivery_available": false})
		c.want(r.status == 400 && r.msg() == "Keep at least one of pickup and delivery on.", "%s", r)
	})
	ck("access", "09. only the owner adds shops", func(c *C) {
		// The prototype: code != 200. The engine: any refusal (4xx).
		r := c.post(keeper, pColl("shops"), J{"name": "Mine", "address": "x", "area": "y"})
		c.want(r.refused(), "a customer (keeper is not a shopkeeper yet) added a shop: %s", r)
	})
	ck("access", "10. owner adds Tanya's shopkeeper", func(c *C) {
		c.need(w.tanyaID != "", "Tanya's shop (check 05)")
		r := c.post(owner, pColl("shopkeepers"), J{"shop": w.tanyaID, "name": "Tanya Keeper", "phone": "98765 43210", "email": "keeper@test.in"})
		c.want(r.created(), "%s", r)
	})
	ck("access", "11. a mobile number already a shopkeeper's is refused", func(c *C) {
		c.need(w.guptaID != "", "Gupta Kirana (check 06)")
		// The prototype's setup: Gupta's shopkeeper.
		r := c.post(owner, pColl("shopkeepers"), J{"shop": w.guptaID, "name": "Gupta Keeper", "phone": "9876500000", "email": "keeper2@test.in"})
		w.keeper2Made = r.created()
		if !w.keeper2Made {
			c.Logf("setup: adding Gupta's shopkeeper: %s", r)
		}
		r = c.post(owner, pColl("shopkeepers"), J{"shop": w.guptaID, "name": "Dup", "phone": "+91 98765 43210"})
		c.want(r.status == 409 && r.msg() == "That mobile number is already a shopkeeper.", "%s", r)
	})
	ck("access", "12. keeper's scope is Tanya", func(c *C) {
		c.need(w.tanyaID != "", "Tanya's shop (check 05)")
		r := c.get(keeper, "/api/me")
		scope, _ := r.obj()["scope"].(map[string]any)
		c.want(r.status == 200 && str(scope, "shop") == w.tanyaID, "want scope.shop %s: %s", w.tanyaID, r)
	})
	ck("access", "13. a shopkeeper changes their shop's UPI ID, and not its name", func(c *C) {
		c.need(w.tanyaID != "", "Tanya's shop (check 05)")
		r := c.patch(keeper, pRow("shops", w.tanyaID), J{"name": "Hacked", "upi_id": "tanya@okaxis", "opens_at": "00:00", "closes_at": "23:59"})
		o := r.obj()
		c.want(r.status == 200 && str(o, "name") == "Tanya Agency" && str(o, "upi_id") == "tanya@okaxis", "%s", r)
	})
	ck("access", "14. a shopkeeper cannot change another shop", func(c *C) {
		c.need(w.tanyaID != "", "Tanya's shop (check 05)")
		r := c.patch(keeper2, pRow("shops", w.tanyaID), J{"upi_id": "evil@upi"})
		c.want(r.refused(), "Gupta's shopkeeper changed Tanya's UPI ID: %s", r)
	})

	// ── products ──
	ck("access", "15. a shopkeeper adds a product; its category comes from its name", func(c *C) {
		c.need(w.tanyaID != "", "Tanya's shop (check 05)")
		r := c.post(keeper, pColl("products"), J{"shop": w.tanyaID, "name": "Aashirvaad Atta", "unit": "5 kg", "price": 250, "mrp": 270, "stock_count": 10})
		c.want(r.created(), "%s", r)
	})
	ck("views", "16. …as groceries-staples, packed as a carton", func(c *C) {
		r := c.get(anyone, "/api/views/catalog")
		a := byName(objs(r.obj()["products"]), "Aashirvaad Atta")
		c.want(a != nil, "no Aashirvaad Atta in the catalog: %s", r)
		got := [2]string{str(a, "category"), str(a, "pack")}
		c.want(got == [2]string{"groceries-staples", "carton"}, "category, pack: %v (%v)", got, a)
	})
	ck("access", "17. an MRP under the price is refused", func(c *C) {
		c.need(w.tanyaID != "", "Tanya's shop (check 05)")
		r := c.post(keeper, pColl("products"), J{"shop": w.tanyaID, "name": "Cheap", "unit": "1", "price": 50, "mrp": 40})
		c.want(r.status == 400 && r.msg() == "The MRP cannot be less than the price.", "%s", r)
	})
	ck("access", "18. a price of 0 is refused", func(c *C) {
		c.need(w.tanyaID != "", "Tanya's shop (check 05)")
		r := c.post(keeper, pColl("products"), J{"shop": w.tanyaID, "name": "Free", "unit": "1", "price": 0})
		c.want(r.status == 400 && r.msg() == "Enter a price above ₹0.", "%s", r)
	})
	ck("access", "19. a shopkeeper cannot add to another shop", func(c *C) {
		c.need(w.guptaID != "", "Gupta Kirana (check 06)")
		r := c.post(keeper, pColl("products"), J{"shop": w.guptaID, "name": "Sneaky", "unit": "1", "price": 5})
		c.want(r.refused(), "Tanya's shopkeeper added to Gupta's shop: %s", r)
	})
	ck("access", "20. Gupta's shopkeeper adds Parle-G, a snack", func(c *C) {
		c.need(w.guptaID != "", "Gupta Kirana (check 06)")
		c.need(w.keeper2Made, "Gupta's shopkeeper (check 11's setup)")
		r := c.post(keeper2, pColl("products"), J{"shop": w.guptaID, "name": "Parle-G", "unit": "250 g", "price": 10, "stock_count": 50})
		c.want(r.created(), "%s", r)
	})

	ck("actions", "21. stock moved by a step never goes below 0", func(c *C) {
		for _, p := range c.list(anyone, "products") {
			w.ids[str(p, "name")] = str(p, "id")
		}
		c.need(w.ids["Red Bull"] != "", "Red Bull among the products anyone lists")
		r := c.post(keeper, pAction("products", w.ids["Red Bull"], "adjust_stock"), J{"delta": -100})
		c.want(r.status == 200 && isNum(r.obj(), "stock_count", 0), "%s", r)
	})
	ck("actions", "22. another shop's shopkeeper cannot move its stock", func(c *C) {
		c.need(w.ids["Red Bull"] != "", "Red Bull (check 21)")
		if r := c.post(keeper, pAction("products", w.ids["Red Bull"], "adjust_stock"), J{"delta": 8}); r.status != 200 {
			c.Logf("setup: Red Bull back to 8: %s", r)
		}
		r := c.post(keeper2, pAction("products", w.ids["Red Bull"], "adjust_stock"), J{"delta": 5})
		c.want(r.refused(), "Gupta's shopkeeper moved Tanya's stock: %s", r)
	})

	// ── profile and addresses ──
	ck("access", "23. the profile was made from the sign-in", func(c *C) {
		me := c.get(cust, "/api/me")
		w.profile = str(me.obj(), "profile")
		c.need(w.profile != "", "Ramesh's profile (check 02)")
		r := c.get(cust, pRow("customers", w.profile))
		got := [2]string{str(r.obj(), "name"), str(r.obj(), "phone")}
		c.want(r.status == 200 && got == [2]string{"Ramesh", "+919811111111"}, "%s", r)
	})
	ck("access", "24. a language other than Hinglish or Hindi is refused", func(c *C) {
		c.need(w.profile != "", "Ramesh's profile (check 02)")
		r := c.patch(cust, pRow("customers", w.profile), J{"language": "english"})
		c.want(r.status == 400 && r.msg() == "Choose Hinglish or Hindi.", "%s", r)
	})
	ck("access", "25. another customer's profile is not readable", func(c *C) {
		c.need(w.profile != "", "Ramesh's profile (check 02)")
		r := c.get(cust2, pRow("customers", w.profile))
		c.want(r.status == 404, "%s", r)
	})
	ck("access", "26. a village address with no village name is refused", func(c *C) {
		r := c.post(cust, pColl("addresses"), J{"label": "Home", "house_street": "H 12", "area": "Nearby village (type name)"})
		c.want(r.status == 400 && r.msg() == "Please type the name of your village.", "%s", r)
	})
	ck("access", "27. the first address is the default", func(c *C) {
		r := c.post(cust, pColl("addresses"), J{"label": "Home", "house_street": "H 12, Gali 3", "area": "Nearby village (type name)",
			"village": "Bhoganpur", "landmark": "Near temple"})
		if r.created() {
			w.home = str(r.obj(), "id")
		}
		d, _ := boolOf(r.obj(), "is_default")
		c.want(r.created() && d, "%s", r)
	})
	ck("access", "28. the second is not", func(c *C) {
		r := c.post(cust, pColl("addresses"), J{"label": "Work", "house_street": "Shop 4", "area": "Sidhpura (town)"})
		if r.created() {
			w.work = str(r.obj(), "id")
		}
		d, isBool := boolOf(r.obj(), "is_default")
		c.want(r.created() && isBool && !d, "%s", r)
	})
	ck("access", "29. an area not in the owner's list is refused", func(c *C) {
		r := c.post(cust, pColl("addresses"), J{"label": "Home", "house_street": "x", "area": "Delhi"})
		c.want(r.status == 400 && r.msg() == "Choose an area from the list.", "%s", r)
	})
	ck("access", "30. making one the default unsets the other", func(c *C) {
		c.need(w.home != "" && w.work != "", "Ramesh's two addresses (checks 27, 28)")
		if r := c.patch(cust, pRow("addresses", w.work), J{"is_default": true}); r.status != 200 {
			c.Logf("setup: making Work the default: %s", r)
		}
		got := defaults(c.list(cust, "addresses"))
		want := map[string]bool{w.home: false, w.work: true}
		c.want(reflect.DeepEqual(got, want), "is_default by address: got %v, want %v", got, want)
	})
	ck("access", "31. deleting the default makes the oldest the default", func(c *C) {
		c.need(w.home != "" && w.work != "", "Ramesh's two addresses (checks 27, 28)")
		if r := c.del(cust, pRow("addresses", w.work)); !r.ok() {
			c.Logf("setup: deleting Work: %s", r)
		}
		got := defaults(c.list(cust, "addresses"))
		want := map[string]bool{w.home: true}
		c.want(reflect.DeepEqual(got, want), "is_default by address: got %v, want %v", got, want)
	})
	ck("access", "32. an 11th address is refused", func(c *C) {
		for i := 0; i < 9; i++ {
			if r := c.post(cust, pColl("addresses"), J{"label": "Other", "custom_label": fmt.Sprintf("#%d", i), "house_street": fmt.Sprintf("H %d", i), "area": "Sidhpura (town)"}); !r.created() {
				c.Logf("setup: address %d: %s", i+2, r)
			}
		}
		r := c.post(cust, pColl("addresses"), J{"label": "Other", "house_street": "H 99", "area": "Sidhpura (town)"})
		c.want(r.status == 409 && r.msg() == "You can save up to 10 addresses. Delete one first.", "%s", r)
	})
	ck("access", "33. another customer sees none of them", func(c *C) {
		got := c.list(cust2, "addresses")
		c.want(len(got) == 0, "Suresh lists %d addresses: %v", len(got), got)
	})
	ck("access", "34. wishlist: add a product", func(c *C) {
		c.need(w.ids["Sprite"] != "", "Sprite (check 21)")
		r := c.post(cust, pColl("wishlist"), J{"product": w.ids["Sprite"]})
		n := len(c.list(cust, "wishlist"))
		c.want(r.created() && n == 1, "%s; Ramesh's wishlist has %d rows", r, n)
	})

	// ── checkout ──
	base := J{"shop": "tanya-agency", "customer_name": "Ramesh", "customer_phone": "9811111111"}
	cart := func(kv ...any) J {
		b := J{}
		for k, v := range base {
			b[k] = v
		}
		for i := 0; i+1 < len(kv); i += 2 {
			b[kv[i].(string)] = kv[i+1]
		}
		return b
	}
	item := func(name string, qty int) J { return J{"product": w.ids[name], "qty": qty} }

	ck("checkout", "35. checkout: order AD-1001 placed", func(c *C) {
		c.need(w.home != "" && w.ids["Thums Up"] != "", "Ramesh's home address and Thums Up (checks 21, 27)")
		r := c.post(cust, checkoutPath, cart("fulfilment", "delivery", "address", w.home, "payment_method", "cod",
			"items", []J{item("Thums Up", 1), item("Thums Up", 1)}))
		if r.status == 201 {
			w.code1 = str(r.obj(), "order_code")
		}
		c.want(r.status == 201 && w.code1 == "AD-1001", "%s", r)
	})
	ck("checkout", "36. ₹80 of items: delivery ₹20, total ₹100", func(c *C) {
		c.need(w.code1 != "", "AD-1001 (check 35)")
		w.o1 = c.one(cust, "orders", "order_code", w.code1)
		if w.o1 == nil {
			c.Fatalf("Ramesh's orders have no order_code=%s", w.code1)
		}
		c.want(isNum(w.o1, "items_total", 80) && isNum(w.o1, "delivery_fee", 20) && isNum(w.o1, "grand_total", 100),
			"items_total, delivery_fee, grand_total: %v, %v, %v", w.o1["items_total"], w.o1["delivery_fee"], w.o1["grand_total"])
	})
	ck("checkout", "37. pending, COD due, a village's promise of 30–45 minutes", func(c *C) {
		c.need(w.o1 != nil, "AD-1001 (check 36)")
		o := w.o1
		c.want(str(o, "status") == "pending" && str(o, "payment_status") == "cod_due" && isNum(o, "promise_min", 30) && isNum(o, "promise_max", 45),
			"status, payment_status, promise: %v, %v, %v–%v", o["status"], o["payment_status"], o["promise_min"], o["promise_max"])
	})
	ck("checkout", "38. the address copied onto the order", func(c *C) {
		c.need(w.o1 != nil, "AD-1001 (check 36)")
		got := str(w.o1, "address_text")
		c.want(got == "H 12, Gali 3, Near temple, Bhoganpur, 207246", "address_text %q", got)
	})
	ck("checkout", "39. a 4-digit delivery code", func(c *C) {
		c.need(w.o1 != nil, "AD-1001 (check 36)")
		otp := str(w.o1, "delivery_otp")
		c.want(len(otp) == 4 && strings.Trim(otp, "0123456789") == "", "delivery_otp %q", otp)
	})
	ck("checkout", "40. stock taken: Thums Up 48 → 46", func(c *C) {
		c.want(c.stock("Thums Up") == 46, "Thums Up's stock is %v", c.stock("Thums Up"))
	})
	ck("checkout", "41. the two lines of one product merged into one, its price kept", func(c *C) {
		// The prototype listed order_items by order; they are `via: order`,
		// read in the order's own answer (access.expand).
		c.need(w.o1 != nil, "AD-1001 (check 36)")
		r := c.get(cust, pRow("orders", str(w.o1, "id")))
		var got []string
		for _, i := range expanded(r.obj(), "order_items") {
			got = append(got, fmt.Sprintf("%s×%v@%v", str(i, "name"), i["quantity"], i["price"]))
		}
		c.want(r.status == 200 && reflect.DeepEqual(got, []string{"Thums Up×2@40"}), "lines %v: %s", got, r)
	})
	ck("checkout", "42. history: pending", func(c *C) {
		c.need(w.o1 != nil, "AD-1001 (check 36)")
		r := c.get(cust, pRow("orders", str(w.o1, "id")))
		got := statuses(expanded(r.obj(), "order_events"))
		c.want(r.status == 200 && reflect.DeepEqual(got, []string{"pending"}), "history %v: %s", got, r)
	})
	ck("checkout", "43. short stock is named, the quantity capped at 99", func(c *C) {
		c.need(w.ids["Red Bull"] != "" && w.ids["Amul Kool Kesar"] != "", "Red Bull and Amul (check 21)")
		r := c.post(cust, checkoutPath, cart("fulfilment", "pickup", "payment_method", "cod",
			"items", []J{item("Red Bull", 200), item("Amul Kool Kesar", 1)}))
		ok := r.msg() == "Sorry, only 8 of Red Bull left; Amul Kool Kesar is out of stock. Please update your cart." ||
			r.msg() == "Sorry, Amul Kool Kesar is out of stock; only 8 of Red Bull left. Please update your cart."
		c.want(r.status == 409 && ok, "%s", r)
	})
	ck("checkout", "44. another shop's product is refused", func(c *C) {
		c.need(w.ids["Parle-G"] != "", "Parle-G (check 20)")
		r := c.post(cust, checkoutPath, cart("fulfilment", "pickup", "payment_method", "cod", "items", []J{item("Parle-G", 1)}))
		c.want(r.status == 409 && r.msg() == "An item in your cart is no longer available. Please check your cart.", "%s", r)
	})
	ck("checkout", "45. UPI where the shop has no UPI ID is refused", func(c *C) {
		c.need(w.ids["Parle-G"] != "", "Parle-G (check 20)")
		r := c.post(cust, checkoutPath, cart("shop", "gupta-kirana", "fulfilment", "pickup", "payment_method", "upi", "items", []J{item("Parle-G", 1)}))
		c.want(r.status == 409 && r.msg() == "This shop does not take UPI yet. Choose Cash on Delivery.", "%s", r)
	})
	ck("checkout", "46. a closed shop is refused", func(c *C) {
		c.need(w.guptaID != "" && w.ids["Parle-G"] != "", "Gupta Kirana and Parle-G (checks 06, 20)")
		if r := c.patch(owner, pRow("shops", w.guptaID), J{"is_open": false}); r.status != 200 {
			c.Logf("setup: closing Gupta Kirana: %s", r)
		}
		r := c.post(cust, checkoutPath, cart("shop", "gupta-kirana", "fulfilment", "pickup", "payment_method", "cod", "items", []J{item("Parle-G", 1)}))
		c.want(r.status == 409 && r.msg() == "Gupta Kirana is closed right now. Orders open again at 00:00.", "%s", r)
	})
	ck("checkout", "47. delivery with no address is refused", func(c *C) {
		// Status: the Go code's 400 (orderrules.go, clean: "Choose a
		// delivery address." is a wrong request); the prototype said 409.
		c.need(w.ids["Sprite"] != "", "Sprite (check 21)")
		r := c.post(cust, checkoutPath, cart("fulfilment", "delivery", "payment_method", "cod", "items", []J{item("Sprite", 1)}))
		c.want(r.msg() == "Choose a delivery address.", "the sentence: %s", r)
		c.want(r.status == 400, "the status: want the Go code's 400 (the prototype expected 409): %s", r)
	})
	ck("checkout", "48. someone else's address is refused", func(c *C) {
		// Status: the Go code's 409 (orders.go, create: a shortError); the
		// prototype said 400.
		c.need(w.home != "" && w.ids["Sprite"] != "", "Ramesh's home and Sprite (checks 21, 27)")
		r := c.post(cust2, checkoutPath, cart("fulfilment", "delivery", "address", w.home, "payment_method", "cod", "items", []J{item("Sprite", 1)}))
		c.want(r.msg() == "Choose one of your saved addresses.", "the sentence: %s", r)
		c.want(r.status == 409, "the status: want the Go code's 409 (the prototype expected 400): %s", r)
	})
	ck("checkout", "49. checkout takes no field a flow or the engine sets", func(c *C) {
		c.need(w.ids["Sprite"] != "", "Sprite (check 21)")
		r := c.post(cust, checkoutPath, cart("fulfilment", "pickup", "payment_method", "cod", "cancelled_by", "system", "promise_min", 1,
			"items", []J{item("Sprite", 1)}))
		if r.status != 201 {
			c.Fatalf("the order was not placed (the Go code places it, ignoring those fields): %s", r)
		}
		o := c.one(cust, "orders", "order_code", str(r.obj(), "order_code"))
		c.want(o != nil && str(o, "cancelled_by") == "" && isNum(o, "promise_min", 10), "cancelled_by, promise_min: %v", o)
	})

	// ── the customer's cancel ──
	ck("flows", "50. another customer cannot see the order", func(c *C) {
		got := c.list(cust2, "orders", "order_code", "AD-1001")
		c.want(len(got) == 0, "Suresh lists AD-1001: %v", got)
	})
	ck("flows", "51. …nor cancel it", func(c *C) {
		r := c.post(cust2, pFlow("orders", "AD-1001", "status", "cancel"), nil)
		c.want(r.status == 404, "%s", r)
	})
	ck("flows", "52. the customer cancels a pending order", func(c *C) {
		// Named by its order code in lower case, as the Go code allows (strings.ToUpper).
		r := c.post(cust, pFlow("orders", "ad-1001", "status", "cancel"), nil)
		o := r.obj()
		if r.status == 200 {
			w.cancel1 = o
		}
		c.want(r.status == 200 && str(o, "status") == "cancelled" && str(o, "cancelled_by") == "customer" && str(o, "cancel_reason") == "Cancelled by customer", "%s", r)
	})
	ck("flows", "53. its stock is back: Thums Up 48", func(c *C) {
		c.want(c.stock("Thums Up") == 48, "Thums Up's stock is %v", c.stock("Thums Up"))
	})
	ck("flows", "54. history: pending, cancelled", func(c *C) {
		c.need(w.cancel1 != nil, "the cancel's answer (check 52)")
		got := statuses(expanded(w.cancel1, "order_events"))
		c.want(reflect.DeepEqual(got, []string{"pending", "cancelled"}), "history %v", got)
	})

	// ── UPI: claim, confirm, cancel after paying, refund ──
	ck("checkout", "55. UPI pickup: no fee, ₹120, UPI pending, 10–15 minutes", func(c *C) {
		c.need(w.ids["Sprite"] != "", "Sprite (check 21)")
		r := c.post(cust, checkoutPath, cart("fulfilment", "pickup", "payment_method", "upi", "items", []J{item("Sprite", 3)}))
		if r.status != 201 {
			c.Fatalf("%s", r)
		}
		w.o2 = c.one(cust, "orders", "order_code", str(r.obj(), "order_code"))
		o := w.o2
		c.want(o != nil && isNum(o, "delivery_fee", 0) && isNum(o, "grand_total", 120) && str(o, "payment_status") == "upi_pending" && isNum(o, "promise_min", 10),
			"delivery_fee, grand_total, payment_status, promise_min: %v", o)
	})
	ck("flows", "56. a UTR too short is refused", func(c *C) {
		c.need(w.o2 != nil, "the UPI order (check 55)")
		r := c.post(cust, pFlow("orders", str(w.o2, "order_code"), "payment_status", "claim"), J{"utr": "ab"})
		c.want(r.status == 400 && r.msg() == "The UTR is 6 to 30 letters and digits. Leave it empty if you do not have it.", "%s", r)
	})
	ck("flows", "57. 'Maine pay kar diya' with a UTR", func(c *C) {
		c.need(w.o2 != nil, "the UPI order (check 55)")
		r := c.post(cust, pFlow("orders", str(w.o2, "order_code"), "payment_status", "claim"), J{"utr": "abc 123456"})
		o := r.obj()
		c.want(r.status == 200 && str(o, "payment_status") == "upi_claimed" && str(o, "upi_reference") == "ABC123456", "%s", r)
	})
	ck("flows", "58. another shop's shopkeeper cannot confirm it", func(c *C) {
		c.need(w.o2 != nil, "the UPI order (check 55)")
		r := c.post(keeper2, pFlow("orders", str(w.o2, "id"), "status", "confirm"), nil)
		c.want(r.status == 404, "%s", r)
	})
	ck("flows", "59. the shopkeeper confirms", func(c *C) {
		c.need(w.o2 != nil, "the UPI order (check 55)")
		r := c.post(keeper, pFlow("orders", str(w.o2, "id"), "status", "confirm"), nil)
		c.want(r.status == 200 && str(r.obj(), "status") == "confirmed", "%s", r)
	})
	ck("flows", "60. an unpaid UPI order, confirmed, may still be cancelled: a refund falls due", func(c *C) {
		c.need(w.o2 != nil, "the UPI order (check 55)")
		r := c.post(cust, pFlow("orders", str(w.o2, "order_code"), "status", "cancel"), nil)
		o := r.obj()
		c.want(r.status == 200 && str(o, "status") == "cancelled" && str(o, "payment_status") == "refund_due", "%s", r)
	})
	ck("flows", "61. the shopkeeper marks it refunded", func(c *C) {
		c.need(w.o2 != nil, "the UPI order (check 55)")
		r := c.post(keeper, pFlow("orders", str(w.o2, "id"), "payment_status", "refunded"), nil)
		c.want(r.status == 200 && str(r.obj(), "payment_status") == "refunded", "%s", r)
	})
	ck("flows", "62. …once", func(c *C) {
		c.need(w.o2 != nil, "the UPI order (check 55)")
		r := c.post(keeper, pFlow("orders", str(w.o2, "id"), "payment_status", "refunded"), nil)
		c.want(r.status == 409 && r.msg() == "No refund is due on this order.", "%s", r)
	})

	// ── the seller's steps ──
	ck("checkout", "63. ₹100 of items delivers free", func(c *C) {
		c.need(w.home != "" && w.ids["Bisleri Water"] != "", "Ramesh's home and Bisleri (checks 21, 27)")
		r := c.post(cust, checkoutPath, cart("fulfilment", "delivery", "address", w.home, "payment_method", "cod", "items", []J{item("Bisleri Water", 5)}))
		if r.status != 201 {
			c.Fatalf("%s", r)
		}
		w.o3 = c.one(cust, "orders", "order_code", str(r.obj(), "order_code"))
		c.want(w.o3 != nil && isNum(w.o3, "delivery_fee", 0) && isNum(w.o3, "grand_total", 100), "delivery_fee, grand_total: %v", w.o3)
	})
	ck("flows", "64. a delivery order is not Ready for Pickup", func(c *C) {
		c.need(w.o3 != nil, "the Bisleri order (check 63)")
		for _, step := range []string{"confirm", "pack"} {
			if r := c.post(keeper, pFlow("orders", str(w.o3, "id"), "status", step), nil); r.status != 200 {
				c.Logf("setup: %s: %s", step, r)
			}
		}
		r := c.post(keeper, pFlow("orders", str(w.o3, "id"), "status", "ready"), nil)
		c.want(r.status == 409 && r.msg() == "This order cannot move to that status now.", "%s", r)
	})
	ck("flows", "65. a packed order cannot be cancelled by the customer", func(c *C) {
		c.need(w.o3 != nil, "the Bisleri order (check 63)")
		r := c.post(cust, pFlow("orders", str(w.o3, "order_code"), "status", "cancel"), nil)
		c.want(r.status == 409 && r.msg() == "This order can no longer be cancelled. Please call the shop.", "%s", r)
	})
	ck("flows", "66. dispatched and delivered", func(c *C) {
		c.need(w.o3 != nil, "the Bisleri order (check 63)")
		if r := c.post(keeper, pFlow("orders", str(w.o3, "id"), "status", "dispatch"), nil); r.status != 200 {
			c.Logf("setup: dispatch: %s", r)
		}
		r := c.post(keeper, pFlow("orders", str(w.o3, "id"), "status", "deliver"), nil)
		got := statuses(expanded(r.obj(), "order_events"))
		c.want(r.status == 200 && reflect.DeepEqual(got, []string{"pending", "confirmed", "packed", "out_for_delivery", "delivered"}), "history %v: %s", got, r)
	})
	ck("flows", "67. a delivered order cannot be cancelled by the shop", func(c *C) {
		c.need(w.o3 != nil, "the Bisleri order (check 63)")
		r := c.post(keeper, pFlow("orders", str(w.o3, "id"), "status", "cancel"), J{"reason": "late"})
		c.want(r.status == 409, "%s", r)
	})
	ck("actions", "68. bill sent on WhatsApp is recorded", func(c *C) {
		c.need(w.o3 != nil, "the Bisleri order (check 63)")
		r := c.post(keeper, pAction("orders", str(w.o3, "id"), "bill_sent"), nil)
		c.want(r.status == 200 && str(r.obj(), "whatsapp_bill_sent_at") != "", "%s", r)
	})

	// ── the shop's cancel, and the 30-minute UPI expiry ──
	ck("checkout", "69. Maaza 30 → 29 while the UPI order is unpaid", func(c *C) {
		c.need(w.home != "" && w.ids["Maaza Mango"] != "", "Ramesh's home and Maaza (checks 21, 27)")
		r := c.post(cust, checkoutPath, cart("fulfilment", "delivery", "address", w.home, "payment_method", "upi", "items", []J{item("Maaza Mango", 1)}))
		w.code4 = str(r.obj(), "order_code")
		if r.status != 201 {
			c.Errorf("the UPI order: %s", r)
		}
		r = c.post(cust, checkoutPath, cart("fulfilment", "pickup", "payment_method", "cod", "items", []J{item("Frooti", 2)}))
		w.code5 = str(r.obj(), "order_code")
		if r.status != 201 {
			c.Logf("setup: the Frooti order: %s", r)
		}
		if r = c.post(cust, checkoutPath, cart("fulfilment", "pickup", "payment_method", "cod", "items", []J{item("Limca", 1)})); r.status != 201 {
			c.Logf("setup: the Limca order: %s", r)
		}
		c.want(c.stock("Maaza Mango") == 29, "Maaza's stock is %v", c.stock("Maaza Mango"))
	})
	ck("timers", "70. after 29 minutes nothing expires", func(c *C) {
		r := c.post(owner, "/api/_timers", J{"advance_minutes": 29})
		n, ok := timersDone(r.obj())
		c.want(r.status == 200 && ok && n == 0, "%s", r)
	})
	ck("timers", "71. after 31 minutes the unpaid UPI order is cancelled, and only it", func(c *C) {
		r := c.post(owner, "/api/_timers", J{"advance_minutes": 31})
		n, ok := timersDone(r.obj())
		c.want(r.status == 200 && ok && n == 1, "%s", r)
	})
	ck("timers", "72. …by the system, saying why", func(c *C) {
		c.need(w.code4 != "", "the UPI order (check 69)")
		o := c.one(cust, "orders", "order_code", w.code4)
		c.want(o != nil && str(o, "status") == "cancelled" && str(o, "cancelled_by") == "system" && str(o, "cancel_reason") == "UPI payment not received in 30 minutes",
			"status, cancelled_by, cancel_reason: %v", o)
	})
	ck("timers", "73. …and Maaza is back to 30", func(c *C) {
		c.want(c.stock("Maaza Mango") == 30, "Maaza's stock is %v", c.stock("Maaza Mango"))
	})
	ck("flows", "74. the shop must say why it cancels", func(c *C) {
		c.need(w.code5 != "", "the Frooti order (check 69)")
		r := c.post(keeper, pFlow("orders", w.code5, "status", "cancel"), J{"reason": "  "})
		c.want(r.status == 400 && r.msg() == "Write a reason for cancelling.", "%s", r)
	})
	ck("flows", "75. the shop cancels with a reason", func(c *C) {
		c.need(w.code5 != "", "the Frooti order (check 69)")
		r := c.post(keeper, pFlow("orders", w.code5, "status", "cancel"), J{"reason": "Frooti khatam"})
		o := r.obj()
		c.want(r.status == 200 && str(o, "cancelled_by") == "shop" && str(o, "cancel_reason") == "Frooti khatam", "%s", r)
	})

	// ── the seller's lists, dashboard and export ──
	ck("access", "76. Tanya's shopkeeper sees Tanya's orders", func(c *C) {
		n := len(c.list(keeper, "orders"))
		c.want(n == 7, "Tanya's shopkeeper lists %d orders, want 7", n)
	})
	ck("access", "77. Gupta's shopkeeper sees none of them", func(c *C) {
		got := c.list(keeper2, "orders")
		c.want(len(got) == 0, "Gupta's shopkeeper lists %d orders", len(got))
	})
	ck("access", "78. a customer sees only their own orders", func(c *C) {
		got := c.list(cust2, "orders")
		c.want(len(got) == 0, "Suresh lists %d orders", len(got))
	})
	ck("reports", "79. the owner's dashboard: today's orders, sales, cash to collect, UPI received, new orders", func(c *C) {
		r := c.get(owner, "/api/reports/dashboard")
		w.dash = r.obj()
		want := map[string]float64{"today_orders": 3, "today_sales": 100, "cod_to_collect": 80, "upi_received": 0, "new_orders": 2}
		got := map[string]any{}
		ok := r.status == 200
		for k, v := range want {
			got[k] = w.dash[k]
			ok = ok && isNum(w.dash, k, v)
		}
		c.want(ok, "got %v, want %v: %s", got, want, r)
	})
	ck("reports", "80. low stock: Amul (0)", func(c *C) {
		c.need(w.dash != nil, "the owner's dashboard (check 79)")
		var got []string
		for _, x := range objs(w.dash["low_stock"]) {
			got = append(got, fmt.Sprintf("%s (%v)", str(x, "name"), x["stock_count"]))
		}
		c.want(reflect.DeepEqual(got, []string{"Amul Kool Kesar (0)"}), "low_stock %v", got)
	})
	ck("reports", "81. each shop's totals, for the owner", func(c *C) {
		c.need(w.dash != nil, "the owner's dashboard (check 79)")
		shops := map[string]string{}
		for _, x := range objs(w.dash["shops"]) {
			shops[str(x, "name")] = fmt.Sprintf("%v, %v", x["today_orders"], x["today_sales"])
		}
		c.want(shops["Tanya Agency"] == "3, 100" && shops["Gupta Kirana"] == "0, 0", "today's orders, sales by shop: %v", shops)
	})
	ck("reports", "82. Gupta's shopkeeper's dashboard counts only Gupta, and lists no shops", func(c *C) {
		r := c.get(keeper2, "/api/reports/dashboard")
		o := r.obj()
		c.want(r.status == 200 && isNum(o, "today_orders", 0) && emptyList(o, "low_stock") && emptyList(o, "shops"),
			"today_orders, low_stock, shops (the Go code answers [] for a list a role is not given): %s", r)
	})
	ck("reports", "83. Tanya's shopkeeper's dashboard", func(c *C) {
		r := c.get(keeper, "/api/reports/dashboard")
		o := r.obj()
		c.want(r.status == 200 && isNum(o, "today_orders", 3) && emptyList(o, "shops"), "%s", r)
	})
	ck("exports", "84. the CSV export: a header and 7 orders", func(c *C) {
		day := c.s.clock.today()
		r := c.get(owner, "/api/exports/orders", "from", day, "to", day)
		if r.status != 200 {
			c.Fatalf("%s", r)
		}
		text := strings.TrimSpace(strings.TrimPrefix(string(r.body), "\ufeff"))
		w.csvLines = strings.Split(text, "\r\n")
		c.want(len(w.csvLines) == 8, "%d lines, want 8 (a header and 7 orders):\n%s", len(w.csvLines), text)
	})
	ck("exports", "85. …its items written as the Go code writes them", func(c *C) {
		c.need(w.csvLines != nil, "the export (check 84)")
		found := false
		for _, l := range w.csvLines {
			found = found || strings.Contains(l, "5 x Bisleri Water (1 L)")
		}
		c.want(found, "no line has \"5 x Bisleri Water (1 L)\": %q", head(w.csvLines, 3))
	})
	ck("exports", "86. a range backwards is refused", func(c *C) {
		r := c.get(owner, "/api/exports/orders", "from", c.s.clock.today(), "to", "2020-01-01")
		c.want(r.status == 400 && r.msg() == "Choose a from and a to date, the first not after the second.", "%s", r)
	})
	ck("reports", "87. a customer has no dashboard", func(c *C) {
		r := c.get(cust, "/api/reports/dashboard")
		c.want(r.status == http.StatusForbidden, "%s", r)
	})
}

// stock is a product's stock_count as anyone lists it, -1 where it is not
// listed.
func (c *C) stock(name string) float64 {
	c.T.Helper()
	p := byName(c.list(anyone, "products"), name)
	if p == nil {
		c.Logf("%s is not among the products anyone lists", name)
		return -1
	}
	n, ok := num(p, "stock_count")
	if !ok {
		return -1
	}
	return n
}

// timersDone is how many steps the timers took. The prototype answered
// {"done": n}; the README says only that RunTimers "answers how many".
func timersDone(o J) (float64, bool) {
	for _, k := range []string{"done", "count", "ran", "taken"} {
		if n, ok := num(o, k); ok {
			return n, true
		}
	}
	return 0, false
}

// defaults is each address's is_default.
func defaults(rows []J) map[string]bool {
	out := map[string]bool{}
	for _, r := range rows {
		b, _ := boolOf(r, "is_default")
		out[str(r, "id")] = b
	}
	return out
}

// emptyList says m[k] is a JSON array with nothing in it.
func emptyList(m J, k string) bool {
	l, ok := m[k].([]any)
	return ok && len(l) == 0
}

func strings_(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func head(l []string, n int) []string {
	if len(l) > n {
		return l[:n]
	}
	return l
}
