package spec

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const sidhpuraPath = "../testdata/sidhpura.app.yaml"

func sidhpura(t *testing.T) *App {
	t.Helper()
	a, err := Load(sidhpuraPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return a
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got  %#v\n want %#v", what, got, want)
	}
}

func f64(x float64) *float64 { return &x }

func mustColl(t *testing.T, a *App, name string) *Collection {
	t.Helper()
	c := a.Collection(name)
	if c == nil {
		t.Fatalf("no collection %s", name)
	}
	return c
}

func mustField(t *testing.T, c *Collection, name string) *Field {
	t.Helper()
	f := c.Field(name)
	if f == nil {
		t.Fatalf("%s has no field %s", c.Name, name)
	}
	return f
}

func names[T any](xs []T, name func(T) string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = name(x)
	}
	return out
}

func transition(t *testing.T, f *Flow, name string) *Transition {
	t.Helper()
	for _, tr := range f.Transitions {
		if tr.Name == name {
			return tr
		}
	}
	t.Fatalf("flow %s has no transition %s", f.Name, name)
	return nil
}

func TestLoadSidhpuraApp(t *testing.T) {
	a := sidhpura(t)
	eq(t, "name", a.Name, "apni-dukaan")
	eq(t, "timezone", a.Timezone, "Asia/Kolkata")
	eq(t, "currency", a.Currency, "INR")
	eq(t, "sign in", a.Auth.SignIn, []string{"phone_otp", "google"})
	eq(t, "admin pin", a.Auth.AdminPIN, "ADMIN_PIN")
	eq(t, "uploads", a.Uploads.By, []string{"owner", "shopkeeper"})
	eq(t, "hooks", a.Hooks, map[string]*Hook{})

	eq(t, "roles", names(a.Roles, func(r *Role) string { return r.Name }), []string{"owner", "shopkeeper", "customer"})
	eq(t, "owner", *a.Role("owner"), Role{Name: "owner", From: "staff"})
	eq(t, "shopkeeper", *a.Role("shopkeeper"), Role{Name: "shopkeeper", From: "shopkeepers", Match: []string{"phone", "email"}, Scope: map[string]string{"shop": "shop"}})
	eq(t, "customer", *a.Role("customer"), Role{Name: "customer", From: "signed_in", Profile: "customers"})

	eq(t, "lookup order", a.LookupKeys["category_keywords"], []string{
		"beverages", "groceries-staples", "dairy-bakery", "snacks-biscuits", "personal-care", "household-essentials", "fruits-vegetables"})
	kw := a.Lookups["category_keywords"].(map[string]any)
	eq(t, "lookups", len(kw), 7)
	bev := kw["beverages"].([]any)
	eq(t, "first beverage", bev[0], "cold drink")
	eq(t, "beverages", len(bev), 23)
	eq(t, "household", kw["household-essentials"].([]any)[10], "all out")

	eq(t, "collections", names(a.Collections, func(c *Collection) string { return c.Name }), []string{
		"categories", "shops", "shopkeepers", "products", "delivery_areas", "business", "customers",
		"addresses", "wishlist", "orders", "order_items", "order_events"})
	eq(t, "views", names(a.Views, func(v *View) string { return v.Name }), []string{"catalog"})
	eq(t, "reports", names(a.Reports, func(r *Report) string { return r.Name }), []string{"dashboard"})
	eq(t, "exports", names(a.Exports, func(x *Export) string { return x.Name }), []string{"orders"})
}

func TestLoadSidhpuraCatalog(t *testing.T) {
	a := sidhpura(t)

	cat := mustColl(t, a, "categories")
	eq(t, "categories key", cat.Key, []string{"slug"})
	eq(t, "categories order", cat.Order, []string{"position"})
	eq(t, "categories fields", names(cat.Fields, func(f *Field) string { return f.Name }), []string{"slug", "name", "short", "name_hindi", "short_hindi", "position"})
	eq(t, "categories name", *mustField(t, cat, "name"), Field{Name: "name", Type: TypeText, Max: f64(60)})
	eq(t, "categories list", cat.Access.List, Grants{"anyone": {}})
	eq(t, "categories get", cat.Access.Get, Grants{"anyone": {}})
	eq(t, "categories create", cat.Access.Create, Grants(nil))
	eq(t, "categories seed", len(cat.Seed), 8)
	eq(t, "first category", cat.Seed[0], map[string]any{
		"slug": "beverages", "name": "Beverages", "short": "Beverages", "name_hindi": "पेय पदार्थ", "short_hindi": "पेय", "position": int64(1)})
	eq(t, "last category", cat.Seed[7]["slug"], "other")
	eq(t, "seed ampersand", cat.Seed[1]["name"], "Groceries & Staples")

	shops := mustColl(t, a, "shops")
	eq(t, "shops slug", *mustField(t, shops, "slug"), Field{Name: "slug", Type: TypeSlug, From: "name", Unique: true})
	eq(t, "shops name", *mustField(t, shops, "name"), Field{Name: "name", Type: TypeText, Required: true, RequiredMessage: "Enter the shop's name.", Max: f64(80)})
	eq(t, "shops phone", *mustField(t, shops, "phone"), Field{Name: "phone", Type: TypePhone, Country: "IN", Message: "Enter a 10-digit mobile number for the phone and WhatsApp."})
	eq(t, "shops opens_at", *mustField(t, shops, "opens_at"), Field{Name: "opens_at", Type: TypeTimeOfDay, Default: &Value{Literal: "07:00"}, Message: "Enter the opening and closing time as hours and minutes, like 07:00."})
	eq(t, "shops is_open", mustField(t, shops, "is_open").Default, &Value{Literal: true})
	eq(t, "shops computed", shops.Computed, []*NamedExpr{{Name: "open_now", Expr: "is_open && now.time >= opens_at && now.time < closes_at"}})
	eq(t, "shops rules", shops.Rules, []*Rule{{Check: "pickup_available || delivery_available", Message: "Keep at least one of pickup and delivery on."}})
	eq(t, "shops update", shops.Access.Update, Grants{
		"owner": {},
		"shopkeeper": {Where: "id == me.scope.shop", Fields: []string{
			"photo", "phone", "whatsapp", "upi_id", "opens_at", "closes_at", "is_open", "pickup_available", "delivery_available"}},
	})
	eq(t, "shops create", shops.Access.Create, Grants{"owner": {}})
	eq(t, "shops delete is nobody", shops.Access.Delete, Grants{})
	eq(t, "shops seed", shops.Seed, []map[string]any{{
		"name": "Tanya Agency", "description": "Cold drinks, juice, paani aur energy drinks — hamesha thande.",
		"address": "Sidhpura — Main Bazaar, Kasganj 207246", "area": "Sidhpura — Main Bazaar"}})

	sk := mustColl(t, a, "shopkeepers")
	eq(t, "shopkeepers shop", *mustField(t, sk, "shop"), Field{Name: "shop", Type: TypeRef, To: "shops", OnDelete: "cascade"})
	eq(t, "shopkeepers phone", *mustField(t, sk, "phone"), Field{Name: "phone", Type: TypePhone, Country: "IN",
		Required: true, RequiredMessage: "Enter the shopkeeper's 10-digit mobile number.",
		Unique: true, UniqueMessage: "That mobile number is already a shopkeeper."})
	eq(t, "shopkeepers email", *mustField(t, sk, "email"), Field{Name: "email", Type: TypeEmail, Lower: true, Message: "That Google email does not look right."})
	eq(t, "shopkeepers access", sk.Access, Access{List: Grants{"owner": {}}, Get: Grants{"owner": {}}, Create: Grants{"owner": {}}, Delete: Grants{"owner": {}}})

	p := mustColl(t, a, "products")
	eq(t, "products category", *mustField(t, p, "category"), Field{Name: "category", Type: TypeRef, To: "categories",
		Message: "Choose one of the categories.", Default: &Value{Expr: "keyword_match(name, lookups.category_keywords, 'other')"}})
	eq(t, "products price", *mustField(t, p, "price"), Field{Name: "price", Type: TypeMoney, MinExclusive: f64(0), Max: f64(100000), Message: "Enter a price above ₹0."})
	eq(t, "products mrp", *mustField(t, p, "mrp"), Field{Name: "mrp", Type: TypeMoney, Optional: true})
	eq(t, "products stock", *mustField(t, p, "stock_count"), Field{Name: "stock_count", Type: TypeInt, Min: f64(0), Max: f64(100000), Default: &Value{Literal: int64(0)}, Message: "Stock must be 0 or more."})
	eq(t, "products computed", p.Computed, []*NamedExpr{{Name: "pack", Expr: "category == 'beverages' ? 'bottle' : 'carton'"}})
	eq(t, "products list", p.Access.List, Grants{"anyone": {Where: "is_active"}, "owner": {}, "shopkeeper": {Where: "shop == me.scope.shop"}})
	eq(t, "products get", p.Access.Get, Grants{"anyone": {Where: "is_active"}})
	eq(t, "products delete", p.Access.Delete, Grants{"owner": {}, "shopkeeper": {Where: "shop == me.scope.shop"}})
	eq(t, "products actions", len(p.Actions), 1)
	adj := p.Actions[0]
	eq(t, "adjust_stock", adj.Name, "adjust_stock")
	eq(t, "adjust_stock by", adj.By, []string{"owner", "shopkeeper"})
	eq(t, "adjust_stock input", adj.Input, []*Field{{Name: "delta", Type: TypeInt, Min: f64(-100000), Max: f64(100000)}})
	eq(t, "adjust_stock set", adj.Set, []*Assign{{Field: "stock_count", Value: Value{Expr: "math.greatest(0, stock_count + input.delta)"}}})
	eq(t, "products seed", len(p.Seed), 12)
	eq(t, "first product", p.Seed[0], map[string]any{"shop": "tanya-agency", "name": "Thums Up", "name_hindi": "थम्स अप",
		"category": "beverages", "unit": "750 ml", "price": int64(40), "mrp": int64(40), "stock_count": int64(48), "featured": true})
	eq(t, "pepsi", p.Seed[4]["unit"], "2.25 L")
	eq(t, "last product stock", p.Seed[11]["stock_count"], int64(0))

	da := mustColl(t, a, "delivery_areas")
	eq(t, "areas order", da.Order, []string{"position", "id"})
	eq(t, "areas kind", *mustField(t, da, "kind"), Field{Name: "kind", Type: TypeEnum, Values: []string{"town", "village"}, Message: "Choose town or village."})
	eq(t, "areas name unique", mustField(t, da, "name").Unique, true)
	eq(t, "areas seed", da.Seed[3], map[string]any{"name": "Nearby village (type name)", "kind": "village", "position": int64(4)})

	b := mustColl(t, a, "business")
	eq(t, "business singleton", b.Singleton, true)
	eq(t, "business seed", b.Seed, []map[string]any{{"phone": "+918171516616", "whatsapp": "+918171516616"}})
	eq(t, "business access", b.Access, Access{Get: Grants{"anyone": {}}, Update: Grants{"owner": {}}})
}

func TestLoadSidhpuraCustomers(t *testing.T) {
	a := sidhpura(t)

	cu := mustColl(t, a, "customers")
	eq(t, "customers profile", cu.ProfileOf, "users")
	eq(t, "customers email", *mustField(t, cu, "email"), Field{Name: "email", Type: TypeEmail, Readonly: true})
	eq(t, "customers language", *mustField(t, cu, "language"), Field{Name: "language", Type: TypeEnum, Values: []string{"hinglish", "hindi"},
		Default: &Value{Literal: "hinglish"}, Message: "Choose Hinglish or Hindi."})
	eq(t, "customers access", cu.Access, Access{
		Get:    Grants{"customer": {Where: "id == me.profile"}},
		Update: Grants{"customer": {Where: "id == me.profile", Fields: []string{"name", "phone", "language"}}},
	})

	ad := mustColl(t, a, "addresses")
	eq(t, "addresses owner", ad.Owner, &Owner{Field: "customer", Is: "me.profile"})
	eq(t, "addresses custom_label", *mustField(t, ad, "custom_label"), Field{Name: "custom_label", Type: TypeText, Max: f64(30), KeepWhen: "label == 'Other'"})
	eq(t, "addresses area", *mustField(t, ad, "area"), Field{Name: "area", Type: TypeRef, To: "delivery_areas", By: "name", Required: true, Message: "Choose an area from the list."})
	eq(t, "addresses pincode", *mustField(t, ad, "pincode"), Field{Name: "pincode", Type: TypeText, Pattern: `^\d{6}$`, Default: &Value{Literal: "207246"}, Message: "The pincode must be 6 digits."})
	eq(t, "addresses is_default", *mustField(t, ad, "is_default"), Field{Name: "is_default", Type: TypeBool, OnePerOwner: true})
	eq(t, "addresses limits", ad.Limits, &Limits{PerOwner: &PerOwner{Max: 10, Message: "You can save up to 10 addresses. Delete one first."}})
	eq(t, "addresses rules", ad.Rules[0].Check, "area.kind != 'village' || village != ''")
	every := Grants{"customer": {}}
	eq(t, "addresses access", ad.Access, Access{List: every, Get: every, Create: every, Update: every, Delete: every})

	w := mustColl(t, a, "wishlist")
	eq(t, "wishlist key", w.Key, []string{"customer", "product"})
	eq(t, "wishlist owner", w.Owner, &Owner{Field: "customer", Is: "me.profile"})
	eq(t, "wishlist product", mustField(t, w, "product").Message, "That product was not found.")
}

func TestLoadSidhpuraOrders(t *testing.T) {
	a := sidhpura(t)
	o := mustColl(t, a, "orders")
	eq(t, "orders fields", names(o.Fields, func(f *Field) string { return f.Name }), []string{
		"order_code", "customer", "shop", "customer_name", "customer_phone", "fulfilment", "address", "address_text",
		"note", "payment_method", "upi_reference", "cancelled_by", "cancel_reason", "promise_min", "promise_max",
		"delivery_otp", "whatsapp_bill_sent_at"})
	eq(t, "order_code", *mustField(t, o, "order_code"), Field{Name: "order_code", Type: TypeSequence, Prefix: "AD-", Start: 1001})
	eq(t, "shop by slug", *mustField(t, o, "shop"), Field{Name: "shop", Type: TypeRef, To: "shops", By: "slug", Message: "We could not find that shop."})
	eq(t, "address", *mustField(t, o, "address"), Field{Name: "address", Type: TypeRef, To: "addresses", Owned: true, Optional: true, Message: "Choose one of your saved addresses."})
	eq(t, "address_text", mustField(t, o, "address_text").Snapshot,
		"[address.house_street, address.landmark, address.village != '' ? address.village : address.area.name, address.pincode].filter(s, s != '').join(', ')")
	eq(t, "upi_reference", *mustField(t, o, "upi_reference"), Field{Name: "upi_reference", Type: TypeText, Pattern: "^[A-Z0-9]{6,30}$",
		Normalize: []string{"upper", "no_spaces"}, Message: "The UTR is 6 to 30 letters and digits. Leave it empty if you do not have it."})
	eq(t, "cancelled_by", *mustField(t, o, "cancelled_by"), Field{Name: "cancelled_by", Type: TypeEnum, Values: []string{"", "customer", "shop", "system"}, Default: &Value{Literal: ""}})
	eq(t, "delivery_otp", *mustField(t, o, "delivery_otp"), Field{Name: "delivery_otp", Type: TypeRandomDigits, Length: 4})
	eq(t, "whatsapp bill", *mustField(t, o, "whatsapp_bill_sent_at"), Field{Name: "whatsapp_bill_sent_at", Type: TypeTimestamp, Optional: true})
	eq(t, "timestamps", o.Timestamps, true)

	co := o.Checkout
	if co == nil {
		t.Fatal("orders has no checkout")
	}
	eq(t, "checkout by", co.By, []string{"customer"})
	eq(t, "checkout lines", co.Lines, Lines{Into: "order_items", Product: "products", MergeSame: true, MaxQty: 99,
		Snapshot: []string{"name", "unit", "price"}, SameShop: "shop",
		Unavailable: "An item in your cart is no longer available. Please check your cart."})
	eq(t, "checkout stock", co.Stock, &Stock{Field: "products.stock_count", Short: "Sorry, {list}. Please update your cart.",
		ShortItem: "{qty_left == 0 ? name + ' is out of stock' : 'only ' + string(qty_left) + ' of ' + name + ' left'}"})
	eq(t, "require", len(co.Require), 6)
	eq(t, "first require", co.Require[0], &Rule{Check: "items.size() > 0", Message: "Your cart is empty."})
	eq(t, "second require", co.Require[1], &Rule{Check: "shop.open_now", Message: "{shop.name} is closed right now. Orders open again at {shop.opens_at}."})
	eq(t, "last require", co.Require[5].Message, "This shop does not take UPI yet. Choose Cash on Delivery.")
	eq(t, "totals", co.Totals, []*NamedExpr{
		{Name: "items_total", Expr: "lines.map(l, l.price * l.qty).sum()"},
		{Name: "delivery_fee", Expr: "fulfilment == 'pickup' || items_total >= 100 ? 0 : 20"},
		{Name: "grand_total", Expr: "items_total + delivery_fee"},
	})
	eq(t, "checkout set", co.Set, []*Assign{
		{Field: "promise_min", Value: Value{Expr: "fulfilment == 'pickup' ? 10 : (address.area.kind == 'village' ? 30 : 15)"}},
		{Field: "promise_max", Value: Value{Expr: "fulfilment == 'pickup' ? 15 : (address.area.kind == 'village' ? 45 : 20)"}},
	})
	eq(t, "answer", co.Answer, []string{"order_code"})

	eq(t, "flows", names(o.Flows, func(f *Flow) string { return f.Name }), []string{"status", "payment_status"})
	st := o.Flow("status")
	eq(t, "status initial", st.Initial, Value{Literal: "pending"})
	eq(t, "status history", st.History, "order_events")
	eq(t, "status refused", st.Refused, "This order cannot move to that status now.")
	eq(t, "status transitions", names(st.Transitions, func(tr *Transition) string { return tr.Name }), []string{"confirm", "pack", "dispatch", "ready", "deliver", "cancel"})
	eq(t, "status states", st.States, []string{"pending", "confirmed", "packed", "out_for_delivery", "ready_for_pickup", "delivered", "cancelled"})
	eq(t, "confirm", *transition(t, st, "confirm"), Transition{Name: "confirm", To: "confirmed", By: []string{"owner", "shopkeeper"}, From: []string{"pending"}})
	eq(t, "dispatch when", transition(t, st, "dispatch").When, "fulfilment == 'delivery'")
	eq(t, "deliver from", transition(t, st, "deliver").From, []string{"out_for_delivery", "ready_for_pickup"})

	cancel := transition(t, st, "cancel")
	eq(t, "cancel to", cancel.To, "cancelled")
	eq(t, "cancel by", cancel.By, []string(nil))
	eq(t, "cancel terms", len(cancel.Terms), 3)
	eq(t, "customer terms", *cancel.Terms[0], Terms{
		Roles:   []string{"customer"},
		From:    []string{"pending", "confirmed"},
		When:    "status == 'pending' || (payment_method == 'upi' && payment_status in ['upi_pending', 'upi_claimed'])",
		Refused: "This order can no longer be cancelled. Please call the shop.",
		Set:     []*Assign{{Field: "cancelled_by", Value: Value{Literal: "customer"}}, {Field: "cancel_reason", Value: Value{Literal: "Cancelled by customer"}}},
	})
	eq(t, "shop terms", *cancel.Terms[1], Terms{
		Roles: []string{"owner", "shopkeeper"},
		From:  []string{"pending", "confirmed", "packed", "out_for_delivery", "ready_for_pickup"},
		Input: []*Field{{Name: "reason", Type: TypeText, Required: true, RequiredMessage: "Write a reason for cancelling.", Cut: 200}},
		Set:   []*Assign{{Field: "cancelled_by", Value: Value{Literal: "shop"}}, {Field: "cancel_reason", Value: Value{Expr: "input.reason"}}},
	})
	eq(t, "system terms", *cancel.Terms[2], Terms{
		Roles: []string{"system"},
		From:  []string{"pending"},
		After: "30m",
		When:  "payment_method == 'upi' && payment_status == 'upi_pending'",
		Set:   []*Assign{{Field: "cancelled_by", Value: Value{Literal: "system"}}, {Field: "cancel_reason", Value: Value{Literal: "UPI payment not received in 30 minutes"}}},
	})
	eq(t, "on_enter", st.OnEnter, map[string][]*Effect{"cancelled": {
		{ReleaseStock: true},
		{Transition: &EffectTransition{Flow: "payment_status", To: "refund_due", When: "payment_status in ['paid', 'upi_claimed']"}},
	}})

	ps := o.Flow("payment_status")
	eq(t, "payment initial", ps.Initial, Value{Expr: "payment_method == 'upi' ? 'upi_pending' : 'cod_due'"})
	eq(t, "payment transitions", names(ps.Transitions, func(tr *Transition) string { return tr.Name }), []string{"claim", "mark_paid", "refund_due", "refunded"})
	eq(t, "payment states", ps.States, []string{"upi_pending", "cod_due", "upi_claimed", "paid", "refund_due", "refunded"})
	claim := transition(t, ps, "claim")
	eq(t, "claim", *claim, Transition{Name: "claim", To: "upi_claimed", By: []string{"customer"}, From: []string{"upi_pending", "upi_claimed"},
		When: "status != 'cancelled'", Refused: "This order cannot take a payment note now.",
		Input: []*Field{{Name: "utr", Type: TypeText, Like: "upi_reference", Optional: true, Pattern: "^[A-Z0-9]{6,30}$", Normalize: []string{"upper", "no_spaces"},
			Message: "The UTR is 6 to 30 letters and digits. Leave it empty if you do not have it."}},
		Set: []*Assign{{Field: "upi_reference", Value: Value{Expr: "input.utr"}}},
	})
	// The input took a copy: changing it leaves the field as it was.
	claim.Input[0].Normalize[0] = "x"
	eq(t, "field untouched", mustField(t, o, "upi_reference").Normalize[0], "upper")
	eq(t, "refund_due", *transition(t, ps, "refund_due"), Transition{Name: "refund_due", To: "refund_due", By: []string{"system"}, From: []string{"paid", "upi_claimed"}})

	eq(t, "actions", o.Actions, []*Action{{Name: "bill_sent", By: []string{"owner", "shopkeeper"},
		Set: []*Assign{{Field: "whatsapp_bill_sent_at", Value: Value{Expr: "now"}}}}})
	eq(t, "orders list", o.Access.List, Grants{
		"customer":   {Where: "customer == me.profile", Order: []string{"-id"}, Limit: 200},
		"owner":      {Order: []string{"-id"}, Limit: 200},
		"shopkeeper": {Where: "shop == me.scope.shop", Order: []string{"-id"}, Limit: 200},
	})
	eq(t, "orders get", o.Access.Get, Grants{
		"customer":   {Where: "customer == me.profile", By: "order_code"},
		"owner":      {},
		"shopkeeper": {Where: "shop == me.scope.shop"},
	})
	eq(t, "orders expand", o.Access.Expand, []string{"shop", "order_items", "order_events"})
	eq(t, "orders filters", o.Filters, []*NamedExpr{
		{Name: "new", Expr: "status == 'pending'"},
		{Name: "progress", Expr: "status in ['confirmed', 'packed', 'out_for_delivery', 'ready_for_pickup']"},
		{Name: "done", Expr: "status == 'delivered'"},
		{Name: "cancelled", Expr: "status == 'cancelled'"},
	})

	oi := mustColl(t, a, "order_items")
	eq(t, "order_items access", oi.Access, Access{Via: "order"})
	eq(t, "order_items product", *mustField(t, oi, "product"), Field{Name: "product", Type: TypeRef, To: "products", OnDelete: "set_null"})
	eq(t, "order_items quantity", *mustField(t, oi, "quantity"), Field{Name: "quantity", Type: TypeInt, Min: f64(1)})
	oe := mustColl(t, a, "order_events")
	eq(t, "order_events at", mustField(t, oe, "at").Default, &Value{Expr: "now"})
}

func TestLoadSidhpuraReads(t *testing.T) {
	a := sidhpura(t)

	v := a.Views[0]
	eq(t, "catalog by", v.By, []string{"anyone"})
	eq(t, "includes", names(v.Include, func(i *Include) string { return i.Collection }), []string{"categories", "shops", "products"})
	eq(t, "categories include", *v.Include[0], Include{Collection: "categories", Order: []string{"position"}})
	pr := v.Include[2]
	eq(t, "products where", pr.Where, "is_active")
	eq(t, "products fields", names(pr.Fields, func(p *Projection) string { return p.Name }), []string{
		"id", "shop", "name", "name_hindi", "category", "unit", "price", "mrp", "stock_count", "is_active", "photo", "pack", "featured"})
	eq(t, "shop projection", *pr.Fields[1], Projection{Name: "shop", Expr: "shop.slug"})
	eq(t, "id projection", *pr.Fields[0], Projection{Name: "id", Expr: "id"})

	r := a.Reports[0]
	eq(t, "dashboard by", r.By, []string{"owner", "shopkeeper"})
	eq(t, "dashboard scope", r.Scope, map[string]string{"shopkeeper": "shop == me.scope.shop", "owner": "input.shop == null || shop == input.shop"})
	eq(t, "dashboard values", names(r.Values, func(n *NamedExpr) string { return n.Name }), []string{"today_orders", "today_sales", "cod_to_collect", "upi_received", "new_orders"})
	eq(t, "new orders", r.Values[4].Expr, "orders.filter(o, o.status == 'pending').size()")
	eq(t, "lists", names(r.Lists, func(l *ReportList) string { return l.Name }), []string{"low_stock", "shops"})
	ls := r.Lists[0]
	eq(t, "low_stock", *ls, ReportList{Name: "low_stock", From: "products", Where: "is_active && stock_count <= 5", Order: []string{"stock_count", "name"}, Limit: 50,
		Fields: []*Projection{{Name: "id", Expr: "id"}, {Name: "name", Expr: "name"}, {Name: "unit", Expr: "unit"}, {Name: "shop", Expr: "shop.name"}, {Name: "stock_count", Expr: "stock_count"}}})
	sh := r.Lists[1]
	eq(t, "shops only", sh.Only, "owner")
	eq(t, "shops order", sh.Order, []string{"name"})
	eq(t, "shops fields", names(sh.Fields, func(p *Projection) string { return p.Name }), []string{"shop_id", "name", "today_orders", "today_sales", "month_orders", "month_sales"})
	eq(t, "shop_id", *sh.Fields[0], Projection{Name: "shop_id", Expr: "id"})

	x := a.Exports[0]
	eq(t, "export from", x.From, "orders")
	eq(t, "export by", x.By, []string{"owner", "shopkeeper"})
	eq(t, "export range", x.Range, Range{Field: "created_at", MaxDays: 366, Message: "Choose a from and a to date, the first not after the second."})
	eq(t, "export format", x.Format, "csv")
	eq(t, "export file", x.File, "orders-{from}-to-{to}.csv")
	eq(t, "export columns", names(x.Columns, func(p *Projection) string { return p.Name }), []string{
		"Order ID", "Date", "Time", "Shop", "Customer", "Phone", "Type", "Address", "Items", "Items total",
		"Delivery fee", "Total", "Payment method", "Payment status", "UTR", "Status", "Cancelled by", "Cancel reason"})
	eq(t, "items column", x.Columns[8].Expr, "order_items.map(i, string(i.quantity) + ' x ' + i.name + ' (' + i.unit + ')').join('; ')")
	eq(t, "date column", *x.Columns[1], Projection{Name: "Date", Expr: "date(created_at)"})
}

// TestParseShapes is the shapes the file allows beyond Sidhpura's.
func TestParseShapes(t *testing.T) {
	a, err := Parse([]byte(`
app: shapes
roles:
  owner: { from: staff }
  clerk: { from: staff }
lookups:
  zones: { north: { b: 1, a: 2 }, south: [x, y] }
collections:
  base: &base
    fields:
      title: text
      count: { type: int }
  things:
    <<: *base
    order: -id
    access:
      list: [owner, clerk]
      get: "owner, clerk"
      update: { "owner, clerk": { fields: title } }
      create: { owner: all, clerk: }
    seed: { columns: [title, count], rows: [[a, 1], [b, 2.5]] }
    flows:
      state:
        initial: open
        transitions:
          close: { from: open, to: closed, by: clerk, when: "count > 0" }
          reopen:
            to: open
            from: closed
            when: "true"
            by:
              owner: {}
              clerk: { when: "count > 1" }
        on_enter:
          closed: { transition: { flow: other, to: x } }
`))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "lookup keys", a.LookupKeys, map[string][]string{"zones": {"north", "south"}, "zones.north": {"b", "a"}})
	eq(t, "lookup", a.Lookups["zones"], map[string]any{"north": map[string]any{"b": int64(1), "a": int64(2)}, "south": []any{"x", "y"}})
	th := a.Collection("things")
	eq(t, "merged fields", names(th.Fields, func(f *Field) string { return f.Name }), []string{"title", "count"})
	eq(t, "shorthand", *th.Fields[0], Field{Name: "title", Type: TypeText})
	eq(t, "order word", th.Order, []string{"-id"})
	eq(t, "list", th.Access.List, Grants{"owner": {}, "clerk": {}})
	eq(t, "get", th.Access.Get, Grants{"owner": {}, "clerk": {}})
	eq(t, "update", th.Access.Update, Grants{"owner": {Fields: []string{"title"}}, "clerk": {Fields: []string{"title"}}})
	if th.Access.Update["owner"] == th.Access.Update["clerk"] {
		t.Error("two roles of one key share one *Grant")
	}
	eq(t, "create", th.Access.Create, Grants{"owner": {}, "clerk": {}})
	eq(t, "seed table", th.Seed, []map[string]any{{"title": "a", "count": int64(1)}, {"title": "b", "count": 2.5}})
	fl := th.Flows[0]
	eq(t, "close by word", fl.Transitions[0].By, []string{"clerk"})
	eq(t, "close from word", fl.Transitions[0].From, []string{"open"})
	re := fl.Transitions[1]
	eq(t, "inherited terms", *re.Terms[0], Terms{Roles: []string{"owner"}, From: []string{"closed"}, When: "true"})
	eq(t, "own when", *re.Terms[1], Terms{Roles: []string{"clerk"}, From: []string{"closed"}, When: "count > 1"})
	eq(t, "states", fl.States, []string{"open", "closed"})
	eq(t, "effect", fl.OnEnter["closed"], []*Effect{{Transition: &EffectTransition{Flow: "other", To: "x"}}})
}

func TestParseValues(t *testing.T) {
	a, err := Parse([]byte(`
app: v
collections:
  t:
    fields:
      a: { type: text, default: "=now.time" }
      b: { type: text, default: "plain" }
      c: { type: int, default: 3 }
      d: { type: money, default: 2.5 }
      e: { type: bool, default: false }
      f: { type: text, default: "" }
      g: { type: text, required: true }
      h: { type: text, unique: "Taken." }
      i: { type: text, default: null }
    actions:
      x:
        by: anyone
        set: { a: "=  input.a  ", b: nothing, c: 7, d: null }
`))
	if err != nil {
		t.Fatal(err)
	}
	c := a.Collections[0]
	eq(t, "expr default", c.Field("a").Default, &Value{Expr: "now.time"})
	eq(t, "word default", c.Field("b").Default, &Value{Literal: "plain"})
	eq(t, "int default", c.Field("c").Default, &Value{Literal: int64(3)})
	eq(t, "float default", c.Field("d").Default, &Value{Literal: 2.5})
	eq(t, "bool default", c.Field("e").Default, &Value{Literal: false})
	eq(t, "empty default", c.Field("f").Default, &Value{Literal: ""})
	eq(t, "required", [2]any{c.Field("g").Required, c.Field("g").RequiredMessage}, [2]any{true, ""})
	eq(t, "unique message", [2]any{c.Field("h").Unique, c.Field("h").UniqueMessage}, [2]any{true, "Taken."})
	eq(t, "null default", c.Field("i").Default, (*Value)(nil))
	eq(t, "set", c.Actions[0].Set, []*Assign{
		{Field: "a", Value: Value{Expr: "input.a"}}, {Field: "b", Value: Value{Literal: "nothing"}},
		{Field: "c", Value: Value{Literal: int64(7)}}, {Field: "d", Value: Value{}}})
}

// TestParseRefuses is a table of files of the wrong shape, each with the
// problem Parse names.
func TestParseRefuses(t *testing.T) {
	cases := []struct {
		name, yaml string
		path, says string
	}{
		{"not yaml", "app: [", "", "not YAML"},
		{"empty", "", "", "empty"},
		{"a list", "- a\n- b\n", "", "is a map"},
		{"top key", "app: x\ncolections: {}\n", "colections", "Did you mean collections?"},
		{"field key", "app: x\ncollections:\n  t:\n    fields:\n      s: { type: slug, form: name }\n", "collections.t.fields.s.form", "Did you mean from?"},
		{"field key line", "app: x\ncollections:\n  t:\n    fields:\n      s: { type: slug, form: name }\n", "collections.t.fields.s.form", "Line 5:"},
		{"collection key", "app: x\ncollections:\n  t:\n    feilds: {}\n", "collections.t.feilds", "Did you mean fields?"},
		{"field in a collection field", "app: x\ncollections:\n  t:\n    fields:\n      s: { field: x }\n", "collections.t.fields.s.field", "not a key a field takes"},
		{"max a word", "app: x\ncollections:\n  t:\n    fields:\n      s: { type: text, max: sixty }\n", "collections.t.fields.s.max", "a number"},
		{"limit a fraction", "app: x\ncollections:\n  t:\n    access: { list: { owner: { limit: 1.5 } } }\n", "collections.t.access.list.owner.limit", "a whole number"},
		{"required a number", "app: x\ncollections:\n  t:\n    fields:\n      s: { type: text, required: 5 }\n", "collections.t.fields.s.required", "true, false, or the sentence"},
		{"unique empty", "app: x\ncollections:\n  t:\n    fields:\n      s: { type: text, unique: \"\" }\n", "collections.t.fields.s.unique", "it is empty"},
		{"bool a word", "app: x\ncollections:\n  t:\n    timestamps: sure\n", "collections.t.timestamps", "true or false"},
		{"grant a where", "app: x\ncollections:\n  t:\n    access: { get: { anyone: is_active } }\n", "collections.t.access.get.anyone", "write where: is_active"},
		{"grant key", "app: x\ncollections:\n  t:\n    access: { get: { anyone: { were: x } } }\n", "collections.t.access.get.anyone.were", "Did you mean where?"},
		{"grant twice", "app: x\ncollections:\n  t:\n    access: { update: { owner: all, \"owner, clerk\": all } }\n", "collections.t.access.update.owner, clerk", "owner is given twice"},
		{"key twice", "app: x\ncollections:\n  t:\n    fields:\n      s: { type: text, type: int }\n", "collections.t.fields.s.type", "given twice"},
		{"access op", "app: x\ncollections:\n  t:\n    access: { read: anyone }\n", "collections.t.access.read", "It takes list, get, create, update, delete, via and expand."},
		{"seed cells", "app: x\ncollections:\n  t:\n    seed: { columns: [a, b], rows: [[1, 2], [3]] }\n", "collections.t.seed.rows[1]", "1 values for 2 columns"},
		{"seed row", "app: x\ncollections:\n  t:\n    seed: [ 5 ]\n", "collections.t.seed[0]", "a map of fields"},
		{"effect word", "app: x\ncollections:\n  t:\n    flows:\n      f:\n        on_enter: { a: [release_stok] }\n", "collections.t.flows.f.on_enter.a[0]", "Did you mean release_stock?"},
		{"effect empty", "app: x\ncollections:\n  t:\n    flows:\n      f:\n        on_enter: { a: [{}] }\n", "collections.t.flows.f.on_enter.a[0]", "does neither"},
		{"terms key", "app: x\ncollections:\n  t:\n    flows:\n      f:\n        transitions:\n          go: { to: b, by: { owner: { to: c } } }\n", "collections.t.flows.f.transitions.go.by.owner.to", "It takes from, when, refused, input, checks, create, set and after."},
		{"value a list", "app: x\ncollections:\n  t:\n    fields:\n      s: { type: text, default: [a] }\n", "collections.t.fields.s.default", "not a list"},
		{"empty expression", "app: x\ncollections:\n  t:\n    fields:\n      s: { type: text, default: \"=\" }\n", "collections.t.fields.s.default", "no expression after it"},
		{"fields a list", "app: x\ncollections:\n  t:\n    fields: [a, b]\n", "collections.t.fields", "a map of names"},
		{"roles a word", "app: x\nroles: owner\n", "roles", "a map of names"},
		{"by a map in an action", "app: x\ncollections:\n  t:\n    actions:\n      a: { by: { owner: {} } }\n", "collections.t.actions.a.by", "a word or a list"},
		{"lookup twice", "app: x\nlookups:\n  a: 1\n  a: 2\n", "lookups.a", "given twice"},
		{"scope twice", "app: x\nreports:\n  r: { scope: { owner: a, \"clerk, owner\": b } }\n", "reports.r.scope.clerk, owner", "owner is given twice"},
		{"on_enter twice", "app: x\ncollections:\n  t:\n    flows:\n      f:\n        on_enter: { a: release_stock, a: release_stock }\n", "collections.t.flows.f.on_enter.a", "given twice"},
		{"checks a map", "app: x\ncollections:\n  t:\n    actions:\n      a: { checks: { check: x } }\n", "collections.t.actions.a.checks", "a list of checks"},
		{"check key", "app: x\ncollections:\n  t:\n    actions:\n      a: { checks: [{ chek: x, message: m }] }\n", "collections.t.actions.a.checks[0].chek", "Did you mean check?"},
		{"empty_message a number", "app: x\ncollections:\n  t:\n    actions:\n      a: { empty_message: 5 }\n", "collections.t.actions.a.empty_message", "true, false, or the sentence"},
		{"range key", "app: x\nexports:\n  e: { range: { field: created_at, too_lng: x } }\n", "exports.e.range.too_lng", "Did you mean too_long?"},
		{"max_tries a word", "app: x\ncollections:\n  t:\n    fields:\n      s: { type: slug, from: n, max_tries: many }\n", "collections.t.fields.s.max_tries", "a whole number"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.yaml))
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("got %v, want a *ParseError", err)
			}
			for _, p := range pe.Problems {
				if p.Path == c.path && strings.Contains(p.Message, c.says) {
					return
				}
			}
			t.Errorf("no problem at %q saying %q; got:\n%s", c.path, c.says, pe.Error())
		})
	}
}

func TestParseCollectsEveryProblem(t *testing.T) {
	_, err := Parse([]byte("app: x\nnmae: y\ncollections:\n  t:\n    fields:\n      a: { tpye: text }\n      b: { type: text, mx: 3 }\n"))
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("got %v", err)
	}
	eq(t, "paths", names(pe.Problems, func(p Problem) string { return p.Path }), []string{"nmae", "collections.t.fields.a.tpye", "collections.t.fields.b.mx"})
	if !strings.Contains(pe.Error(), "Did you mean type?") || !strings.Contains(pe.Error(), "Did you mean max?") {
		t.Errorf("no suggestions in %s", pe.Error())
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load("no/such/app.yaml"); err == nil {
		t.Fatal("Load of a missing file did not fail")
	}
}

func TestInitialStates(t *testing.T) {
	cases := map[string][]string{
		"payment_method == 'upi' ? 'upi_pending' : 'cod_due'": {"upi_pending", "cod_due"},
		`kind in ['a', "b"] ? "first" : 'second'`:             {"first", "second"},
		"'draft'": {"draft"},
		"total > 100 ? 'review' : (urgent ? 'rush' : 'open')": {"review", "rush", "open"},
		"status != 'x' ? 'y' : 'z'":                           {"y", "z"},
	}
	for src, want := range cases {
		eq(t, src, initialStates(Value{Expr: src}), want)
	}
	eq(t, "literal", initialStates(Value{Literal: "new"}), []string{"new"})
	eq(t, "none", initialStates(Value{}), []string(nil))
}

func ExampleParse() {
	a, err := Parse([]byte(`
app: tiny
roles:
  owner: { from: staff }
collections:
  notes:
    fields:
      body: { type: text, required: "Write something." }
    access: { list: anyone, create: owner }
`))
	fmt.Println(err, a.Collections[0].Fields[0].RequiredMessage, len(a.Collections[0].Access.List))
	// Output: <nil> Write something. 1
}

func TestParseChecksAndSentences(t *testing.T) {
	a, err := Parse([]byte(`
app: x
collections:
  t:
    empty_message: "Nothing to change in {name}."
    fields:
      name: text
      slug: { type: slug, from: name, max_tries: 50, taken_message: "Choose a different name." }
    actions:
      quick:
        by: owner
        input: { price: { type: money, optional: true } }
        empty_message: "Nothing to change."
        checks:
          - { check: "input.price > 0", message: "Above 0." }
        set: { name: x }
      flagged:
        by: owner
        input: { n: int }
        empty_message: true
        set: { name: x }
    flows:
      f:
        initial: a
        transitions:
          go:
            to: b
            from: a
            checks: [{ check: "input.code == '1'", message: "Wrong code." }]
            by:
              owner: {}
              clerk: { checks: [] }
              keeper: { checks: [{ check: "true", message: "Never." }] }
exports:
  e:
    from: t
    range: { field: created_at, max_days: 92, message: "Choose the days.", too_long: "At most {max_days} days." }
`))
	if err != nil {
		t.Fatal(err)
	}
	c := a.Collection("t")
	eq(t, "empty_message", c.EmptyMessage, "Nothing to change in {name}.")
	f := c.Field("slug")
	eq(t, "max_tries", f.MaxTries, 50)
	eq(t, "taken_message", f.TakenMessage, "Choose a different name.")
	q, fl := c.Actions[0], c.Actions[1]
	eq(t, "action checks", q.Checks, []*Rule{{Check: "input.price > 0", Message: "Above 0."}})
	eq(t, "action empty", [2]any{q.Empty, q.EmptyMessage}, [2]any{true, "Nothing to change."})
	eq(t, "action empty: true", [2]any{fl.Empty, fl.EmptyMessage}, [2]any{true, ""})
	tr := c.Flows[0].Transitions[0]
	eq(t, "transition checks", tr.Checks, []*Rule{{Check: "input.code == '1'", Message: "Wrong code."}})
	eq(t, "owner takes the transition's", tr.Terms[0].Checks, tr.Checks)
	eq(t, "checks: [] is none", tr.Terms[1].Checks, []*Rule{})
	eq(t, "own checks", tr.Terms[2].Checks, []*Rule{{Check: "true", Message: "Never."}})
	eq(t, "too_long", a.Exports[0].Range.TooLong, "At most {max_days} days.")
}
