package core

import (
	"fmt"
	"sync"
	"testing"
)

// The CRUD half of the week-1 checks (experiments/rak-engine/test_sidhpura.py),
// against Sidhpura's app.yaml on the in-memory store: the same refusals in
// the same sentences, the same scopes.

func TestSidhpuraRoles(t *testing.T) {
	h := sidhpura(t)
	owner := h.user("owner@test.in", "Owner", "9000000001")
	cust := h.user("cust@test.in", "Ramesh", "9811111111")
	if owner.Roles[0] != "owner" {
		t.Fatalf("owner's roles: %v", owner.Roles)
	}
	if fmt.Sprint(cust.Roles) != "[customer anyone]" || cust.Profile == "" {
		t.Fatalf("a customer is a customer with a profile: %+v", cust)
	}
	prof := h.get(cust, "customers", cust.Profile)
	if prof["name"] != "Ramesh" || prof["phone"] != "+919811111111" || prof["email"] != "cust@test.in" || prof["language"] != "hinglish" {
		t.Fatalf("the profile was made from the sign-in: %v", prof)
	}
	if _, ok := prof["user"]; ok {
		t.Fatalf("a profile's user is not answered: %v", prof)
	}
	again, err := h.e.Me(h.ctx, cust.User)
	if err != nil || again.Profile != cust.Profile {
		t.Fatalf("the same person has the same profile: %v %v", again, err)
	}
	if n := len(h.rows("customers")); n != 2 { // owner's and cust's
		t.Fatalf("one profile each: %d", n)
	}
}

func TestSidhpuraProfileMadeOnce(t *testing.T) {
	h := sidhpura(t)
	u := User{ID: "11111111-0000-4000-8000-000000000001", Email: "Same@Test.in", Name: "Same", Phone: "+91 98111 11111"}
	var wg sync.WaitGroup
	profiles := make([]string, 20)
	for i := range profiles {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m, err := h.e.Me(h.ctx, u)
			if err != nil {
				t.Error(err)
				return
			}
			profiles[i] = m.Profile
		}(i)
	}
	wg.Wait()
	for _, p := range profiles {
		if p != profiles[0] || p == "" {
			t.Fatalf("one profile for 20 requests at once: %v", profiles)
		}
	}
	if n := len(h.rows("customers")); n != 1 {
		t.Fatalf("one customers row: %d", n)
	}
	if r := h.rows("customers")[0]; r["email"] != "same@test.in" || r["phone"] != "+919811111111" {
		t.Fatalf("made from the sign-in, normalized: %v", r)
	}
}

func TestSidhpuraShops(t *testing.T) {
	h := sidhpura(t)
	owner := h.user("owner@test.in", "Owner", "9000000001")
	keeperMe := h.user("keeper@test.in", "Tanya Keeper", "9876543210")
	ctx := h.ctx

	tanya := h.rowBy("shops", "slug", "tanya-agency")
	if tanya["opens_at"] != "07:00" || tanya["is_open"] != true || tanya["delivery_available"] != true {
		t.Fatalf("Tanya's seed took its defaults: %v", tanya)
	}
	tid := tanya["id"].(string)
	got := h.update(owner, "shops", tid, Record{"opens_at": "00:00", "closes_at": "23:59", "upi_id": "tanya@upi"})
	if got["upi_id"] != "tanya@upi" || got["closes_at"] != "23:59" {
		t.Fatalf("owner sets Tanya's hours and UPI ID: %v", got)
	}
	if got["open_now"] != true {
		t.Fatalf("open_now is computed on read: %v", got)
	}

	gupta := h.create(owner, "shops", Record{"name": "Gupta Kirana", "address": "Station Road", "area": "Sidhpura — Station Road", "opens_at": "00:00", "closes_at": "23:59"})
	if gupta["slug"] != "gupta-kirana" {
		t.Fatalf("a shop's slug is made from its name: %v", gupta)
	}
	g2 := h.create(owner, "shops", Record{"name": "Gupta Kirana", "address": "x", "area": "y", "opens_at": "00:00", "closes_at": "23:59"})
	if g2["slug"] != "gupta-kirana-2" {
		t.Fatalf("a second shop of the name gets -2: %v", g2)
	}
	_, err := h.e.Create(ctx, owner, "shops", Record{"name": "Bad", "address": "x", "area": "y", "pickup_available": false, "delivery_available": false})
	refused(t, err, 400, "Keep at least one of pickup and delivery on.")
	_, err = h.e.Create(ctx, owner, "shops", Record{"address": "x", "area": "y"})
	refused(t, err, 400, "Enter the shop's name.")
	_, err = h.e.Create(ctx, owner, "shops", Record{"name": "P", "address": "x", "area": "y", "phone": "12345"})
	refused(t, err, 400, "Enter a 10-digit mobile number for the phone and WhatsApp.")
	_, err = h.e.Create(ctx, owner, "shops", Record{"name": "P", "address": "x", "area": "y", "opens_at": "25:00"})
	refused(t, err, 400, "Enter the opening and closing time as hours and minutes, like 07:00.")
	_, err = h.e.Create(ctx, keeperMe, "shops", Record{"name": "Mine", "address": "x", "area": "y"})
	refused(t, err, 403, "")
	_, err = h.e.Create(ctx, anyone(), "shops", Record{"name": "Mine", "address": "x", "area": "y"})
	refused(t, err, 403, "Sign in first.")

	// shopkeepers
	k := h.create(owner, "shopkeepers", Record{"shop": tid, "name": "Tanya Keeper", "phone": "98765 43210", "email": "Keeper@Test.in"})
	if k["phone"] != "+919876543210" || k["email"] != "keeper@test.in" {
		t.Fatalf("a shopkeeper's phone and email are normalized: %v", k)
	}
	h.create(owner, "shopkeepers", Record{"shop": gupta["id"], "name": "Gupta Keeper", "phone": "9876500000", "email": "keeper2@test.in"})
	_, err = h.e.Create(ctx, owner, "shopkeepers", Record{"shop": gupta["id"], "name": "Dup", "phone": "+91 98765 43210"})
	refused(t, err, 409, "That mobile number is already a shopkeeper.")
	_, err = h.e.Create(ctx, owner, "shopkeepers", Record{"shop": gupta["id"], "name": "No phone"})
	refused(t, err, 400, "Enter the shopkeeper's 10-digit mobile number.")

	keeper := h.user("keeper@test.in", "Tanya Keeper", "9876543210")
	keeper2 := h.user("keeper2@test.in", "Gupta Keeper", "9876500000")
	if fmt.Sprint(keeper.Roles) != "[shopkeeper customer anyone]" || keeper.Scope["shop"] != tid {
		t.Fatalf("keeper is Tanya's shopkeeper, and a customer: %+v", keeper)
	}

	got = h.update(keeper, "shops", tid, Record{"name": "Hacked", "upi_id": "tanya@okaxis", "opens_at": "00:00", "closes_at": "23:59"})
	if got["name"] != "Tanya Agency" || got["upi_id"] != "tanya@okaxis" {
		t.Fatalf("a shopkeeper changes their shop's UPI ID, and not its name: %v", got)
	}
	nine := Record{"photo": "https://x/p.jpg", "phone": "9000000002", "whatsapp": "9000000003", "upi_id": "tanya@ybl",
		"opens_at": "06:00", "closes_at": "23:00", "is_open": false, "pickup_available": false, "delivery_available": true}
	others := Record{"slug": "hacked", "name": "Hacked", "description": "x", "address": "x", "area": "x"}
	all := Record{}
	for k, v := range nine {
		all[k] = v
	}
	for k, v := range others {
		all[k] = v
	}
	before := h.rowBy("shops", "id", tid)
	got = h.update(keeper, "shops", tid, all)
	for k, v := range nine {
		want := v
		if k == "phone" || k == "whatsapp" {
			want = "+91" + v.(string)
		}
		if got[k] != want {
			t.Fatalf("a shopkeeper changes %s: %v", k, got)
		}
	}
	for k := range others {
		if got[k] != before[k] {
			t.Fatalf("a shopkeeper's %s keeps its value: %v", k, got)
		}
	}
	h.update(keeper, "shops", tid, Record{"is_open": true, "pickup_available": true, "opens_at": "00:00", "closes_at": "23:59"})
	_, err = h.e.Update(ctx, keeper2, "shops", tid, Record{"upi_id": "evil@upi"})
	refused(t, err, 403, "")
	_, err = h.e.Update(ctx, keeper, "shops", tid, Record{"pickup_available": false, "delivery_available": false})
	refused(t, err, 400, "Keep at least one of pickup and delivery on.")
	if err := h.e.Delete(ctx, owner, "shops", tid); err == nil {
		t.Fatal("nobody deletes a shop")
	}

	// products
	atta := h.create(keeper, "products", Record{"shop": tid, "name": "Aashirvaad Atta", "unit": "5 kg", "price": 250, "mrp": 270, "stock_count": 10})
	if atta["category"] != "groceries-staples" || atta["pack"] != "carton" || atta["is_active"] != true {
		t.Fatalf("a product's category comes from its name, its pack is computed: %v", atta)
	}
	_, err = h.e.Create(ctx, keeper, "products", Record{"shop": tid, "name": "Cheap", "unit": "1", "price": 50, "mrp": 40})
	refused(t, err, 400, "The MRP cannot be less than the price.")
	_, err = h.e.Create(ctx, keeper, "products", Record{"shop": tid, "name": "Free", "unit": "1", "price": 0})
	refused(t, err, 400, "Enter a price above ₹0.")
	_, err = h.e.Create(ctx, keeper, "products", Record{"shop": tid, "name": "Free", "unit": "1"})
	refused(t, err, 400, "Enter a price above ₹0.")
	_, err = h.e.Create(ctx, keeper, "products", Record{"shop": gupta["id"], "name": "Sneaky", "unit": "1", "price": 5})
	refused(t, err, 403, "")
	_, err = h.e.Create(ctx, keeper, "products", Record{"shop": tid, "name": "X", "unit": "1", "price": 5, "category": "toys"})
	refused(t, err, 400, "Choose one of the categories.")
	parle := h.create(keeper2, "products", Record{"shop": gupta["id"], "name": "Parle-G", "unit": "250 g", "price": 10, "stock_count": 50})
	if parle["category"] != "snacks-biscuits" || parle["mrp"] != nil {
		t.Fatalf("Parle-G is a snack, with no MRP: %v", parle)
	}
	rb := h.rowBy("products", "name", "Red Bull")
	if rb["shop"] != tid || rb["category"] != "beverages" {
		t.Fatalf("the seed's refs: shop by its slug, category by its key: %v", rb)
	}
	_, err = h.e.Update(ctx, keeper2, "products", rb["id"].(string), Record{"stock_count": 5})
	refused(t, err, 403, "")
	_, err = h.e.Update(ctx, keeper, "products", rb["id"].(string), Record{"shop": gupta["id"]})
	refused(t, err, 403, "")
	_, err = h.e.Update(ctx, keeper, "products", rb["id"].(string), Record{"stock_count": -1})
	refused(t, err, 400, "Stock must be 0 or more.")
	got = h.update(keeper, "products", rb["id"].(string), Record{"is_active": false})
	if got["is_active"] != false {
		t.Fatal(got)
	}
	if n := len(h.list(anyone(), "products", ListQuery{})); n != 13 {
		t.Fatalf("anyone lists the active products: %d", n)
	}
	if n := len(h.list(keeper, "products", ListQuery{})); n != 14 {
		t.Fatalf("Tanya's keeper lists the active ones and Tanya's inactive one: %d", n)
	}
	if n := len(h.list(owner, "products", ListQuery{})); n != 14 {
		t.Fatalf("the owner lists them all: %d", n)
	}
	_, err = h.e.Get(ctx, anyone(), "products", rb["id"].(string))
	refused(t, err, 404, "")
	if n := len(h.list(anyone(), "products", ListQuery{Eq: map[string]any{"shop": gupta["id"]}})); n != 1 {
		t.Fatalf("?shop=: %d", n)
	}
	if got := h.list(anyone(), "products", ListQuery{Search: "atta"}); joined(got, "name") != "Aashirvaad Atta" {
		t.Fatalf("?q=atta: %v", names(got, "name"))
	}
	if err := h.e.Delete(ctx, keeper2, "products", atta["id"].(string)); err == nil {
		t.Fatal("another shop's keeper deletes no product of Tanya's")
	}
	if err := h.e.Delete(ctx, keeper, "products", atta["id"].(string)); err != nil {
		t.Fatal(err)
	}
}

func TestSidhpuraProfileAndAddresses(t *testing.T) {
	h := sidhpura(t)
	ctx := h.ctx
	cust := h.user("cust@test.in", "Ramesh", "9811111111")
	cust2 := h.user("cust2@test.in", "Suresh", "9822222222")

	_, err := h.e.Update(ctx, cust, "customers", cust.Profile, Record{"language": "english"})
	refused(t, err, 400, "Choose Hinglish or Hindi.")
	_, err = h.e.Update(ctx, cust, "customers", cust.Profile, Record{"name": "  "})
	refused(t, err, 400, "Please tell us your name.")
	got := h.update(cust, "customers", cust.Profile, Record{"language": "hindi", "email": "x@y.in", "phone": ""})
	if got["language"] != "hindi" || got["email"] != "cust@test.in" || got["phone"] != "" {
		t.Fatalf("a customer changes their language and phone, never their email: %v", got)
	}
	_, err = h.e.Get(ctx, cust2, "customers", cust.Profile)
	refused(t, err, 404, "")
	_, err = h.e.Update(ctx, cust2, "customers", cust.Profile, Record{"name": "x"})
	refused(t, err, 404, "")

	_, err = h.e.Create(ctx, cust, "addresses", Record{"label": "Home", "house_street": "H 12", "area": "Nearby village (type name)"})
	refused(t, err, 400, "Please type the name of your village.")
	_, err = h.e.Create(ctx, cust, "addresses", Record{"house_street": "H 12", "area": "Sidhpura (town)"})
	refused(t, err, 400, "Choose Home, Work or Other as the label.")
	_, err = h.e.Create(ctx, cust, "addresses", Record{"label": "Home", "area": "Sidhpura (town)"})
	refused(t, err, 400, "Please enter the house or street.")
	_, err = h.e.Create(ctx, cust, "addresses", Record{"label": "Home", "house_street": "H 12", "area": "Sidhpura (town)", "pincode": "1234"})
	refused(t, err, 400, "The pincode must be 6 digits.")
	home := h.create(cust, "addresses", Record{"label": "Home", "house_street": "H 12, Gali 3", "area": "Nearby village (type name)", "village": "Bhoganpur", "landmark": "Near temple"})
	if home["is_default"] != true || home["customer"] != cust.Profile || home["pincode"] != "207246" {
		t.Fatalf("the first address is the default, the customer's, with the default pincode: %v", home)
	}
	work := h.create(cust, "addresses", Record{"label": "Work", "custom_label": "Office", "house_street": "Shop 4", "area": "Sidhpura (town)", "customer": cust2.Profile})
	if work["is_default"] != false || work["customer"] != cust.Profile || work["custom_label"] != "" {
		t.Fatalf("the second is not the default; its owner is me whatever was sent; a custom label only for Other: %v", work)
	}
	_, err = h.e.Create(ctx, cust, "addresses", Record{"label": "Home", "house_street": "x", "area": "Delhi"})
	refused(t, err, 400, "Choose an area from the list.")
	_, err = h.e.Create(ctx, cust, "addresses", Record{"label": "Home", "house_street": "x"})
	refused(t, err, 400, "Choose an area from the list.")

	h.update(cust, "addresses", work["id"].(string), Record{"is_default": true})
	flags := func(me Me) map[string]any {
		out := map[string]any{}
		for _, a := range h.list(me, "addresses", ListQuery{}) {
			out[a["id"].(string)] = a["is_default"]
		}
		return out
	}
	if f := flags(cust); f[home["id"].(string)] != false || f[work["id"].(string)] != true {
		t.Fatalf("making one the default unsets the other: %v", f)
	}
	h.update(cust, "addresses", work["id"].(string), Record{"is_default": false})
	if f := flags(cust); f[work["id"].(string)] != true {
		t.Fatalf("the default stays the default until another is: %v", f)
	}
	if err := h.e.Delete(ctx, cust, "addresses", work["id"].(string)); err != nil {
		t.Fatal(err)
	}
	if f := flags(cust); len(f) != 1 || f[home["id"].(string)] != true {
		t.Fatalf("deleting the default makes the oldest the default: %v", f)
	}
	for i := 0; i < 9; i++ {
		h.create(cust, "addresses", Record{"label": "Other", "custom_label": fmt.Sprintf("#%d", i), "house_street": fmt.Sprintf("H %d", i), "area": "Sidhpura (town)"})
	}
	_, err = h.e.Create(ctx, cust, "addresses", Record{"label": "Other", "house_street": "H 99", "area": "Sidhpura (town)"})
	refused(t, err, 409, "You can save up to 10 addresses. Delete one first.")
	if n := len(h.list(cust2, "addresses", ListQuery{})); n != 0 {
		t.Fatalf("another customer sees none of them: %d", n)
	}
	_, err = h.e.Get(ctx, cust2, "addresses", home["id"].(string))
	refused(t, err, 404, "")
	if err := h.e.Delete(ctx, cust2, "addresses", home["id"].(string)); err == nil {
		t.Fatal("another customer deletes none")
	}
	other := h.list(cust, "addresses", ListQuery{Eq: map[string]any{"label": "Other"}})
	if len(other) != 9 || other[0]["custom_label"] != "#0" {
		t.Fatalf("?label=Other, oldest first: %v", names(other, "custom_label"))
	}

	// wishlist: a person's own, by key
	sprite := h.rowBy("products", "name", "Sprite")
	w := h.create(cust, "wishlist", Record{"product": sprite["id"]})
	again := h.create(cust, "wishlist", Record{"product": sprite["id"]})
	if w["id"] != again["id"] || len(h.list(cust, "wishlist", ListQuery{})) != 1 {
		t.Fatalf("a product saved twice is one row: %v %v", w, again)
	}
	_, err = h.e.Create(ctx, cust, "wishlist", Record{"product": "nope"})
	refused(t, err, 400, "That product was not found.")
	if err := h.e.Delete(ctx, cust2, "wishlist", sprite["id"].(string)); err == nil {
		t.Fatal("another customer's wishlist has no Sprite to delete")
	}
	if err := h.e.Delete(ctx, cust, "wishlist", sprite["id"].(string)); err != nil {
		t.Fatalf("a wishlist row is named by its product, as DELETE /api/wishlist/{product} did: %v", err)
	}
	if n := len(h.list(cust, "wishlist", ListQuery{})); n != 0 {
		t.Fatalf("deleted: %d", n)
	}
	h.create(cust, "wishlist", Record{"product": sprite["id"]})
	if n := len(h.list(cust2, "wishlist", ListQuery{})); n != 0 {
		t.Fatalf("another's wishlist is empty: %d", n)
	}
	_, err = h.e.List(ctx, anyone(), "wishlist", ListQuery{})
	refused(t, err, 403, "Sign in first.")
}

// orders: placed here as the engine would (checkout is the flows agent's).
func placeOrder(h *harness, cust Me, extra Record) Record {
	h.t.Helper()
	in := Record{"shop": "tanya-agency", "customer": cust.Profile, "customer_name": "Ramesh", "customer_phone": "9811111111",
		"fulfilment": "pickup", "payment_method": "cod"}
	for k, v := range extra {
		in[k] = v
	}
	return h.create(System, "orders", in)
}

func TestSidhpuraOrders(t *testing.T) {
	h := sidhpura(t)
	ctx := h.ctx
	owner := h.user("owner@test.in", "Owner", "9000000001")
	cust := h.user("cust@test.in", "Ramesh", "9811111111")
	cust2 := h.user("cust2@test.in", "Suresh", "9822222222")
	tanya := h.rowBy("shops", "slug", "tanya-agency")
	h.create(owner, "shopkeepers", Record{"shop": tanya["id"], "name": "Tanya Keeper", "phone": "9876543210", "email": "keeper@test.in"})
	keeper := h.user("keeper@test.in", "Tanya Keeper", "9876543210")
	gupta := h.create(owner, "shops", Record{"name": "Gupta Kirana", "address": "x", "area": "y"})
	h.create(owner, "shopkeepers", Record{"shop": gupta["id"], "name": "Gupta Keeper", "phone": "9876500000"})
	keeper2 := h.user("k2@test.in", "Gupta Keeper", "9876500000")

	o1 := placeOrder(h, cust, nil)
	o2 := placeOrder(h, cust, Record{"payment_method": "upi"})
	placeOrder(h, cust2, Record{"shop": "gupta-kirana"})
	if o1["order_code"] != "AD-1001" || o2["order_code"] != "AD-1002" {
		t.Fatalf("order codes run from AD-1001: %v %v", o1["order_code"], o2["order_code"])
	}
	if o1["status"] != "pending" || o1["payment_status"] != "cod_due" || o2["payment_status"] != "upi_pending" {
		t.Fatalf("each flow starts in its first state: %v %v", o1, o2)
	}
	if o1["cancelled_by"] != "" || o1["promise_min"] != int64(0) {
		t.Fatalf("defaults and empty values: %v", o1)
	}
	if h.rowBy("orders", "id", o1["id"])["shop"] != tanya["id"] {
		t.Fatalf("an order's shop is named by its slug and held by its id: %v", h.rowBy("orders", "id", o1["id"]))
	}

	// who sees what
	if got := h.list(cust, "orders", ListQuery{}); joined(got, "order_code") != "AD-1002,AD-1001" {
		t.Fatalf("a customer sees their own orders, newest first: %v", names(got, "order_code"))
	}
	if n := len(h.list(cust2, "orders", ListQuery{})); n != 1 {
		t.Fatalf("and only theirs: %d", n)
	}
	if n := len(h.list(keeper, "orders", ListQuery{})); n != 2 {
		t.Fatalf("Tanya's keeper sees Tanya's orders: %d", n)
	}
	if n := len(h.list(keeper2, "orders", ListQuery{})); n != 1 {
		t.Fatalf("Gupta's keeper sees Gupta's: %d", n)
	}
	if n := len(h.list(owner, "orders", ListQuery{})); n != 3 {
		t.Fatalf("the owner sees all: %d", n)
	}
	if got := h.list(owner, "orders", ListQuery{Filter: "new"}); len(got) != 3 {
		t.Fatalf("?filter=new: %d", len(got))
	}
	if got := h.list(owner, "orders", ListQuery{Filter: "done"}); len(got) != 0 {
		t.Fatalf("?filter=done: %d", len(got))
	}
	_, err := h.e.List(ctx, owner, "orders", ListQuery{Filter: "nope"})
	refused(t, err, 400, "")

	// by order code, any case
	got := h.get(cust, "orders", "ad-1001")
	if got["id"] != o1["id"] {
		t.Fatalf("a customer names an order by its code: %v", got)
	}
	if len(got["delivery_otp"].(string)) != 4 {
		t.Fatalf("the customer sees the delivery code: %v", got["delivery_otp"])
	}
	if shop, ok := got["shop"].(Record); !ok || shop["slug"] != "tanya-agency" || shop["open_now"] == nil {
		t.Fatalf("an order expands its shop: %v", got["shop"])
	}
	if ev, ok := got["order_events"].([]Record); !ok || len(ev) != 1 || ev[0]["status"] != "pending" {
		t.Fatalf("an order expands its history: %v", got["order_events"])
	}
	if items, ok := got["order_items"].([]Record); !ok || len(items) != 0 {
		t.Fatalf("an order expands its items: %v", got["order_items"])
	}
	_, err = h.e.Get(ctx, cust2, "orders", "AD-1001")
	refused(t, err, 404, "")
	kg := h.get(keeper, "orders", o1["id"].(string))
	if _, ok := kg["delivery_otp"]; ok {
		t.Fatalf("the delivery code is the customer's alone: %v", kg["delivery_otp"])
	}
	_, err = h.e.Get(ctx, keeper2, "orders", o1["id"].(string))
	refused(t, err, 404, "")

	// order_items and order_events are read with their order and written by the engine alone
	_, err = h.e.Create(ctx, owner, "order_events", Record{"order": o1["id"], "status": "x"})
	refused(t, err, 403, "")
	if n := len(h.list(cust, "order_events", ListQuery{})); n != 2 {
		t.Fatalf("a customer reads the events of their orders: %d", n)
	}
	if n := len(h.list(cust2, "order_events", ListQuery{Eq: map[string]any{"order": o1["id"]}})); n != 0 {
		t.Fatalf("and nobody else's: %d", n)
	}
	ev := h.rowBy("order_events", "order", o1["id"])
	if _, err := h.e.Get(ctx, cust2, "order_events", ev["id"].(string)); err == nil {
		t.Fatal("another customer gets no event of the order")
	}
	if g := h.get(keeper, "order_events", ev["id"].(string)); g["status"] != "pending" {
		t.Fatalf("the shop's keeper does: %v", g)
	}
	// no update grant on orders
	_, err = h.e.Update(ctx, cust, "orders", o1["id"].(string), Record{"note": "x"})
	refused(t, err, 403, "")
	_, err = h.e.Update(ctx, cust2, "orders", o1["id"].(string), Record{"note": "x"})
	refused(t, err, 404, "")
}

func TestSidhpuraBusinessAndAreas(t *testing.T) {
	h := sidhpura(t)
	ctx := h.ctx
	owner := h.user("owner@test.in", "Owner", "9000000001")
	cust := h.user("cust@test.in", "Ramesh", "9811111111")

	b := h.get(anyone(), "business", "contact")
	if b["phone"] != "+918171516616" {
		t.Fatalf("the business row: %v", b)
	}
	if got := h.list(anyone(), "business", ListQuery{}); len(got) != 1 {
		t.Fatalf("a singleton lists its one row: %v", got)
	}
	got := h.update(owner, "business", b["id"].(string), Record{"email": "Shop@Example.com"})
	if got["email"] != "shop@example.com" {
		t.Fatal(got)
	}
	_, err := h.e.Update(ctx, owner, "business", "x", Record{"email": "nope"})
	refused(t, err, 400, "That email does not look right.")
	_, err = h.e.Update(ctx, cust, "business", "x", Record{"email": "a@b.in"})
	refused(t, err, 403, "")

	areas := h.list(anyone(), "delivery_areas", ListQuery{})
	if joined(areas, "position") != "1,2,3,4" {
		t.Fatalf("areas in their order: %v", names(areas, "position"))
	}
	_, err = h.e.Create(ctx, owner, "delivery_areas", Record{"name": "Sidhpura (town)", "kind": "town"})
	refused(t, err, 409, "That name is taken.")
	_, err = h.e.Create(ctx, owner, "delivery_areas", Record{"name": "Kasganj", "kind": "city"})
	refused(t, err, 400, "Choose town or village.")
	h.create(cust, "addresses", Record{"label": "Home", "house_street": "H 1", "area": "Sidhpura (town)"})
	town := h.rowBy("delivery_areas", "name", "Sidhpura (town)")
	err = h.e.Delete(ctx, owner, "delivery_areas", town["id"].(string))
	refused(t, err, 409, "")
	far := h.create(owner, "delivery_areas", Record{"name": "Kasganj", "kind": "town", "position": 5})
	if err := h.e.Delete(ctx, owner, "delivery_areas", far["id"].(string)); err != nil {
		t.Fatal(err)
	}

	cats := h.list(anyone(), "categories", ListQuery{})
	if len(cats) != 8 || cats[0]["slug"] != "beverages" || cats[7]["slug"] != "other" {
		t.Fatalf("categories by position: %v", names(cats, "slug"))
	}
	if c := h.get(anyone(), "categories", "dairy-bakery"); c["name"] != "Dairy & Bakery" {
		t.Fatalf("a category by its key: %v", c)
	}
}

func TestSidhpuraBootsOnce(t *testing.T) {
	h := sidhpura(t)
	if err := h.e.Boot(h.ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(h.rows("products")); n != 12 {
		t.Fatalf("seeds go into empty collections only: %d", n)
	}
	if n := len(h.rows("categories")); n != 8 {
		t.Fatalf("categories: %d", n)
	}
}
