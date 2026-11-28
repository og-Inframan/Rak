package storetest

import (
	"errors"
	"strconv"
	"testing"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Sidhpura is testdata/sidhpura.app.yaml's collections as the store sees
// them, written by hand: every field, key, ref, flow and total, without
// the rules, access and expressions a store never reads.
func Sidhpura() *spec.App {
	lit := func(v any) *spec.Value { return &spec.Value{Literal: v} }
	ex := func(e string) *spec.Value { return &spec.Value{Expr: e} }
	f := func(name, typ string) *spec.Field { return &spec.Field{Name: name, Type: typ} }
	ref := func(name, to, onDelete string) *spec.Field {
		return &spec.Field{Name: name, Type: spec.TypeRef, To: to, OnDelete: onDelete}
	}
	enum := func(name string, values ...string) *spec.Field {
		return &spec.Field{Name: name, Type: spec.TypeEnum, Values: values}
	}
	with := func(fl *spec.Field, fn func(*spec.Field)) *spec.Field { fn(fl); return fl }
	req := func(fl *spec.Field) *spec.Field { fl.Required = true; return fl }
	return &spec.App{Name: "apni-dukaan", Timezone: "Asia/Kolkata", Currency: "INR", Collections: []*spec.Collection{
		{Name: "categories", Key: []string{"slug"}, Order: []string{"position"}, Fields: []*spec.Field{
			f("slug", spec.TypeSlug), f("name", spec.TypeText), f("short", spec.TypeText),
			f("name_hindi", spec.TypeText), f("short_hindi", spec.TypeText), f("position", spec.TypeInt),
		}},
		{Name: "shops", Fields: []*spec.Field{
			with(f("slug", spec.TypeSlug), func(x *spec.Field) { x.From = "name"; x.Unique = true }),
			req(f("name", spec.TypeText)), f("photo", spec.TypePhoto), f("description", spec.TypeText),
			req(f("address", spec.TypeText)), req(f("area", spec.TypeText)), f("phone", spec.TypePhone),
			f("whatsapp", spec.TypePhone), f("upi_id", spec.TypeUPIID),
			with(f("opens_at", spec.TypeTimeOfDay), func(x *spec.Field) { x.Default = lit("07:00") }),
			with(f("closes_at", spec.TypeTimeOfDay), func(x *spec.Field) { x.Default = lit("22:00") }),
			with(f("is_open", spec.TypeBool), func(x *spec.Field) { x.Default = lit(true) }),
			with(f("pickup_available", spec.TypeBool), func(x *spec.Field) { x.Default = lit(true) }),
			with(f("delivery_available", spec.TypeBool), func(x *spec.Field) { x.Default = lit(true) }),
		}},
		{Name: "shopkeepers", Fields: []*spec.Field{
			ref("shop", "shops", "cascade"), req(f("name", spec.TypeText)),
			with(f("phone", spec.TypePhone), func(x *spec.Field) { x.Unique = true; x.Required = true }),
			with(f("email", spec.TypeEmail), func(x *spec.Field) { x.Lower = true }),
		}},
		{Name: "products", Fields: []*spec.Field{
			with(ref("shop", "shops", "cascade"), func(x *spec.Field) { x.By = "slug" }), req(f("name", spec.TypeText)), f("name_hindi", spec.TypeText),
			with(ref("category", "categories", ""), func(x *spec.Field) {
				x.Default = ex("keyword_match(name, lookups.category_keywords, 'other')")
			}),
			req(f("unit", spec.TypeText)), f("price", spec.TypeMoney),
			with(f("mrp", spec.TypeMoney), func(x *spec.Field) { x.Optional = true }),
			with(f("stock_count", spec.TypeInt), func(x *spec.Field) { x.Default = lit(0) }),
			with(f("is_active", spec.TypeBool), func(x *spec.Field) { x.Default = lit(true) }),
			f("photo", spec.TypePhoto),
			with(f("featured", spec.TypeBool), func(x *spec.Field) { x.Default = lit(false) }),
		}},
		{Name: "delivery_areas", Order: []string{"position", "id"}, Fields: []*spec.Field{
			with(f("name", spec.TypeText), func(x *spec.Field) { x.Unique = true; x.Required = true }),
			enum("kind", "town", "village"),
			with(f("position", spec.TypeInt), func(x *spec.Field) { x.Default = lit(0) }),
		}},
		{Name: "business", Singleton: true, Fields: []*spec.Field{
			f("phone", spec.TypePhone), f("whatsapp", spec.TypePhone), f("email", spec.TypeEmail), f("address", spec.TypeText),
		}},
		{Name: "customers", ProfileOf: "users", Fields: []*spec.Field{
			req(f("name", spec.TypeText)), f("phone", spec.TypePhone),
			with(f("email", spec.TypeEmail), func(x *spec.Field) { x.Readonly = true }),
			with(enum("language", "hinglish", "hindi"), func(x *spec.Field) { x.Default = lit("hinglish") }),
		}},
		{Name: "addresses", Owner: &spec.Owner{Field: "customer", Is: "me.profile"}, Fields: []*spec.Field{
			ref("customer", "customers", "cascade"), enum("label", "Home", "Work", "Other"),
			f("custom_label", spec.TypeText), req(f("house_street", spec.TypeText)),
			with(ref("area", "delivery_areas", ""), func(x *spec.Field) { x.By = "name"; x.Required = true }),
			f("village", spec.TypeText), f("landmark", spec.TypeText),
			with(f("pincode", spec.TypeText), func(x *spec.Field) { x.Default = lit("207246") }),
			with(f("is_default", spec.TypeBool), func(x *spec.Field) { x.OnePerOwner = true }),
		}},
		{Name: "wishlist", Owner: &spec.Owner{Field: "customer", Is: "me.profile"}, Key: []string{"customer", "product"},
			Fields: []*spec.Field{ref("customer", "customers", "cascade"), ref("product", "products", "cascade")}},
		{Name: "orders", Timestamps: true, Fields: []*spec.Field{
			with(f("order_code", spec.TypeSequence), func(x *spec.Field) { x.Prefix = "AD-"; x.Start = 1001 }),
			ref("customer", "customers", ""),
			with(ref("shop", "shops", ""), func(x *spec.Field) { x.By = "slug" }),
			req(f("customer_name", spec.TypeText)), req(f("customer_phone", spec.TypePhone)),
			enum("fulfilment", "delivery", "pickup"),
			with(ref("address", "addresses", ""), func(x *spec.Field) { x.Owned = true; x.Optional = true }),
			f("address_text", spec.TypeText), f("note", spec.TypeText),
			enum("payment_method", "cod", "upi"), f("upi_reference", spec.TypeText),
			with(enum("cancelled_by", "", "customer", "shop", "system"), func(x *spec.Field) { x.Default = lit("") }),
			f("cancel_reason", spec.TypeText), f("promise_min", spec.TypeInt), f("promise_max", spec.TypeInt),
			with(f("delivery_otp", spec.TypeRandomDigits), func(x *spec.Field) { x.Length = 4 }),
			with(f("whatsapp_bill_sent_at", spec.TypeTimestamp), func(x *spec.Field) { x.Optional = true }),
		},
			Checkout: &spec.Checkout{Totals: []*spec.NamedExpr{
				{Name: "items_total", Expr: "lines.map(l, l.price * l.qty).sum()"},
				{Name: "delivery_fee", Expr: "fulfilment == 'pickup' || items_total >= 100 ? 0 : 20"},
				{Name: "grand_total", Expr: "items_total + delivery_fee"},
			}},
			Flows: []*spec.Flow{
				{Name: "status", Initial: spec.Value{Literal: "pending"}, History: "order_events"},
				{Name: "payment_status", Initial: spec.Value{Expr: "payment_method == 'upi' ? 'upi_pending' : 'cod_due'"}},
			},
		},
		{Name: "order_items", Fields: []*spec.Field{
			ref("order", "orders", "cascade"), ref("product", "products", "set_null"),
			f("name", spec.TypeText), f("unit", spec.TypeText), f("price", spec.TypeMoney),
			f("quantity", spec.TypeInt),
		}},
		{Name: "order_events", Fields: []*spec.Field{
			ref("order", "orders", "cascade"), f("status", spec.TypeText),
			with(f("at", spec.TypeTimestamp), func(x *spec.Field) { x.Default = ex("now") }),
		}},
	}}
}

// sidhpura places an order as Sidhpura's checkout does, then deletes what
// the app deletes.
func (s *suite) sidhpura(t *testing.T) {
	db := s.newDB(t)
	t.Cleanup(db.Close)
	for i := 0; i < 2; i++ {
		if err := db.Migrate(bg, Sidhpura()); err != nil {
			t.Fatalf("Migrate %d: %v", i, err)
		}
	}
	var shop, customer, address, orderID string
	var products []string
	in(t, db, func(tx store.Tx) error {
		for i, slug := range []string{"beverages", "other"} {
			if _, err := tx.Insert(bg, "categories", store.Row{"slug": slug, "name": slug, "position": i + 1}); err != nil {
				return err
			}
		}
		r, err := tx.Insert(bg, "shops", store.Row{"slug": "tanya-agency", "name": "Tanya Agency", "upi_id": "tanya@upi"})
		if err != nil {
			return err
		}
		same(t, "a shop", r, map[string]any{"opens_at": "07:00", "closes_at": "22:00", "is_open": true, "photo": ""})
		shop = r["id"].(string)
		if _, err := tx.Insert(bg, "shopkeepers", store.Row{"shop": shop, "name": "Tanya", "phone": "+918171516616"}); err != nil {
			return err
		}
		for _, p := range []store.Row{
			{"name": "Thums Up", "price": 40, "mrp": 40, "stock_count": 48},
			{"name": "Pepsi", "price": 95, "mrp": 100, "stock_count": 12},
			{"name": "Red Bull", "price": 120, "stock_count": 8},
		} {
			p["shop"], p["category"], p["unit"] = shop, "beverages", "750 ml"
			r, err := tx.Insert(bg, "products", p)
			if err != nil {
				return err
			}
			products = append(products, r["id"].(string))
		}
		area, err := tx.Insert(bg, "delivery_areas", store.Row{"name": "Sidhpura (town)", "kind": "town", "position": 1})
		if err != nil {
			return err
		}
		if _, err := tx.Insert(bg, "business", store.Row{"phone": "+918171516616"}); err != nil {
			return err
		}
		c, err := tx.Insert(bg, "customers", store.Row{"user": "u-1", "name": "Asha", "phone": "+919999999999"})
		if err != nil {
			return err
		}
		same(t, "a customer", c, map[string]any{"language": "hinglish", "user": "u-1"})
		customer = c["id"].(string)
		a, err := tx.Insert(bg, "addresses", store.Row{"customer": customer, "label": "Home", "house_street": "12 Main Bazaar",
			"area": area["id"], "is_default": true})
		if err != nil {
			return err
		}
		same(t, "an address", a, map[string]any{"pincode": "207246"})
		address = a["id"].(string)
		_, err = tx.Insert(bg, "wishlist", store.Row{"customer": customer, "product": products[0]})
		return err
	})
	// The checkout: the stock locked in product order, the order, its lines,
	// its first event.
	in(t, db, func(tx store.Tx) error {
		if err := tx.Lock(bg, "products", []string{products[2], products[0]}); err != nil {
			return err
		}
		n, err := tx.NextSequence(bg, "orders.order_code", 1001)
		if err != nil {
			return err
		}
		lines := []struct {
			product string
			qty     int64
		}{{products[0], 2}, {products[2], 1}}
		total := 0.0
		var items []store.Row
		for _, l := range lines {
			p, err := tx.Get(bg, "products", l.product)
			if err != nil {
				return err
			}
			if _, err := tx.Update(bg, "products", l.product, store.Row{"stock_count": p["stock_count"].(int64) - l.qty}); err != nil {
				return err
			}
			total += p["price"].(float64) * float64(l.qty)
			items = append(items, store.Row{"product": l.product, "name": p["name"], "unit": p["unit"], "price": p["price"], "quantity": l.qty})
		}
		o, err := tx.Insert(bg, "orders", store.Row{
			"order_code": "AD-" + strconv.FormatInt(n, 10), "customer": customer, "shop": shop, "customer_name": "Asha",
			"customer_phone": "+919999999999", "fulfilment": "delivery", "address": address,
			"address_text": "12 Main Bazaar, Sidhpura (town), 207246", "payment_method": "upi",
			"status": "pending", "payment_status": "upi_pending", "items_total": total, "delivery_fee": 0,
			"grand_total": total, "promise_min": 15, "promise_max": 20, "delivery_otp": "4821",
		})
		if err != nil {
			return err
		}
		same(t, "an order", o, map[string]any{"order_code": "AD-1001", "grand_total": 200.0, "cancelled_by": "",
			"whatsapp_bill_sent_at": nil, "status_since": o["created_at"], "payment_status_since": o["created_at"]})
		orderID = o["id"].(string)
		for _, it := range items {
			it["order"] = orderID
			if _, err := tx.Insert(bg, "order_items", it); err != nil {
				return err
			}
		}
		_, err = tx.Insert(bg, "order_events", store.Row{"order": orderID, "status": "pending", "at": tx.Now()})
		return err
	})
	in(t, db, func(tx store.Tx) error {
		o, err := tx.GetBy(bg, "orders", "order_code", "AD-1001")
		if err != nil {
			return err
		}
		if o["id"] != orderID {
			t.Errorf("GetBy order_code: %v", o["id"])
		}
		n, err := tx.Count(bg, "order_items", filter.EqOf("order", orderID))
		if err != nil {
			return err
		}
		if n != 2 {
			t.Errorf("%d order items", n)
		}
		p, err := tx.Get(bg, "products", products[0])
		if err != nil {
			return err
		}
		if p["stock_count"] != int64(46) {
			t.Errorf("stock %v", p["stock_count"])
		}
		low, err := tx.Find(bg, "products", store.Query{
			Where: filter.AndOf(filter.EqOf("is_active", true), &filter.Filter{Op: filter.Le, Field: "stock_count", Value: int64(10)}),
			Order: []store.Order{{Field: "stock_count"}, {Field: "name"}}})
		if err != nil {
			return err
		}
		if len(low) != 1 || low[0]["name"] != "Red Bull" {
			t.Errorf("low stock: %v", codesOf(low, "name"))
		}
		// An order names its shop: the shop cannot go.
		err = tx.Delete(bg, "shops", shop)
		var re *store.RefusedError
		if !errors.As(err, &re) || re.Collection != "orders" || re.Field != "shop" {
			t.Errorf("deleting a shop with orders: %v", err)
		}
		// A product gone empties the lines' refs.
		if err := tx.Delete(bg, "products", products[2]); err != nil {
			return err
		}
		items, err := tx.Find(bg, "order_items", store.Query{Where: filter.EqOf("name", "Red Bull")})
		if err != nil {
			return err
		}
		if len(items) != 1 || items[0]["product"] != nil {
			t.Errorf("a line of a product gone: %v", items)
		}
		// An order gone takes its lines and events.
		if err := tx.Delete(bg, "orders", orderID); err != nil {
			return err
		}
		for _, coll := range []string{"order_items", "order_events"} {
			if n, _ := tx.Count(bg, coll, nil); n != 0 {
				t.Errorf("%d %s left", n, coll)
			}
		}
		// Now the shop goes, with its products, its shopkeepers and the
		// wishlist rows of its products.
		if err := tx.Delete(bg, "shops", shop); err != nil {
			return err
		}
		for _, coll := range []string{"products", "shopkeepers", "wishlist"} {
			if n, _ := tx.Count(bg, coll, nil); n != 0 {
				t.Errorf("%d %s left", n, coll)
			}
		}
		return nil
	})
}

func codesOf(rows []store.Row, field string) []any {
	var out []any
	for _, r := range rows {
		out = append(out, r[field])
	}
	return out
}
