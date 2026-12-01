package spec

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"cel.dev/cel-go/cel"
)

// celParse is a compile for tests: the expression parses as CEL.
func celParse(t *testing.T) func(where, src string) error {
	env, err := cel.NewEnv()
	if err != nil {
		t.Fatal(err)
	}
	return func(where, src string) error {
		if _, iss := env.Parse(src); iss.Err() != nil {
			return iss.Err()
		}
		return nil
	}
}

func TestValidateSidhpura(t *testing.T) {
	a := sidhpura(t)
	for _, compile := range []func(string, string) error{nil, celParse(t)} {
		if ps := Validate(a, compile); len(ps) != 0 {
			for _, p := range ps {
				t.Error(p)
			}
		}
	}
}

func TestValidateHandsEveryExpression(t *testing.T) {
	a := sidhpura(t)
	parse := celParse(t)
	got := map[string][]string{}
	n := 0
	Validate(a, func(where, src string) error {
		n++
		got[where] = append(got[where], src)
		if err := parse(where, src); err != nil {
			t.Errorf("%s: %q does not parse as CEL: %v", where, src, err)
		}
		return nil
	})
	if n < 100 {
		t.Errorf("only %d expressions were handed to compile", n)
	}
	want := map[string][]string{
		"collections.products.fields.category.default":                                              {"keyword_match(name, lookups.category_keywords, 'other')"},
		"collections.products.access.list.anyone.where":                                             {"is_active"},
		"collections.products.actions.adjust_stock.set.stock_count":                                 {"math.greatest(0, stock_count + input.delta)"},
		"collections.shops.computed.open_now":                                                       {"is_open && now.time >= opens_at && now.time < closes_at"},
		"collections.shops.rules[0].check":                                                          {"pickup_available || delivery_available"},
		"collections.addresses.fields.custom_label.keep_when":                                       {"label == 'Other'"},
		"collections.orders.fields.address_text.snapshot":                                           {"[address.house_street, address.landmark, address.village != '' ? address.village : address.area.name, address.pincode].filter(s, s != '').join(', ')"},
		"collections.orders.checkout.totals.items_total":                                            {"lines.map(l, l.price * l.qty).sum()"},
		"collections.orders.checkout.totals.grand_total":                                            {"items_total + delivery_fee"},
		"collections.orders.checkout.require[0].check":                                              {"items.size() > 0"},
		"collections.orders.checkout.require[1].message":                                            {"shop.name", "shop.opens_at"},
		"collections.orders.checkout.set.promise_min":                                               {"fulfilment == 'pickup' ? 10 : (address.area.kind == 'village' ? 30 : 15)"},
		"collections.orders.checkout.stock.short":                                                   {"list"},
		"collections.orders.checkout.stock.short_item":                                              {"qty_left == 0 ? name + ' is out of stock' : 'only ' + string(qty_left) + ' of ' + name + ' left'"},
		"collections.orders.flows.status.transitions.dispatch.when":                                 {"fulfilment == 'delivery'"},
		"collections.orders.flows.status.transitions.cancel.by.customer.when":                       {"status == 'pending' || (payment_method == 'upi' && payment_status in ['upi_pending', 'upi_claimed'])"},
		"collections.orders.flows.status.transitions.cancel.by.system.when":                         {"payment_method == 'upi' && payment_status == 'upi_pending'"},
		"collections.orders.flows.status.transitions.cancel.by.owner, shopkeeper.set.cancel_reason": {"input.reason"},
		"collections.orders.flows.status.on_enter.cancelled[1].transition.when":                     {"payment_status in ['paid', 'upi_claimed']"},
		"collections.orders.flows.payment_status.initial":                                           {"payment_method == 'upi' ? 'upi_pending' : 'cod_due'"},
		"collections.orders.flows.payment_status.transitions.claim.set.upi_reference":               {"input.utr"},
		"collections.orders.actions.bill_sent.set.whatsapp_bill_sent_at":                            {"now"},
		"collections.orders.access.get.customer.where":                                              {"customer == me.profile"},
		"collections.orders.filters.progress":                                                       {"status in ['confirmed', 'packed', 'out_for_delivery', 'ready_for_pickup']"},
		"collections.order_events.fields.at.default":                                                {"now"},
		"views.catalog.include.products.where":                                                      {"is_active"},
		"views.catalog.include.products.fields.shop":                                                {"shop.slug"},
		"reports.dashboard.scope.owner":                                                             {"input.shop == null || shop == input.shop"},
		"reports.dashboard.values.new_orders":                                                       {"orders.filter(o, o.status == 'pending').size()"},
		"reports.dashboard.lists.low_stock.where":                                                   {"is_active && stock_count <= 5"},
		"reports.dashboard.lists.shops.fields.shop_id":                                              {"id"},
		"exports.orders.file":                                                                       {"from", "to"},
		"exports.orders.columns.Items":                                                              {"order_items.map(i, string(i.quantity) + ' x ' + i.name + ' (' + i.unit + ')').join('; ')"},
		"exports.orders.columns.Date":                                                               {"date(created_at)"},
	}
	for where, exprs := range want {
		eq(t, where, got[where], exprs)
	}
	// A message with no {piece} hands nothing over.
	if _, ok := got["collections.shops.fields.name.required"]; ok {
		t.Error("a message with no piece was handed to compile")
	}
	// The terms' own when is compiled where it is, and nowhere else.
	if _, ok := got["collections.orders.flows.status.transitions.cancel.when"]; ok {
		t.Error("cancel has no when of its own, but one was compiled there")
	}
}

func TestValidateInheritedTermsOnce(t *testing.T) {
	a, err := Parse([]byte(`
app: x
roles:
  clerk: { from: staff }
collections:
  t:
    fields: { n: int }
    flows:
      state:
        initial: open
        transitions:
          close:
            to: closed
            from: open
            when: "n > 0"
            set: { n: "=n + 1" }
            by:
              clerk: {}
              anyone: { when: "n > 5" }
`))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	ps := Validate(a, func(where, src string) error { got[where] = append(got[where], src); return nil })
	if len(ps) != 0 {
		t.Fatalf("problems: %v", ps)
	}
	base := "collections.t.flows.state.transitions.close"
	eq(t, "inherited when", got[base+".when"], []string{"n > 0"})
	eq(t, "inherited set", got[base+".set.n"], []string{"n + 1"})
	eq(t, "own when", got[base+".by.anyone.when"], []string{"n > 5"})
	eq(t, "not again", got[base+".by.clerk.when"], []string(nil))
	eq(t, "set not again", got[base+".by.anyone.set.n"], []string(nil))
}

func TestValidateCompileErrors(t *testing.T) {
	a := sidhpura(t)
	bad := errors.New("undeclared reference to 'fulfilment'.")
	ps := Validate(a, func(where, src string) error {
		if where == "collections.orders.flows.status.transitions.dispatch.when" || (where == "collections.orders.checkout.require[1].message" && src == "shop.opens_at") {
			return bad
		}
		return nil
	})
	eq(t, "problems", ps, []Problem{
		{Path: "collections.orders.flows.status.transitions.dispatch.when", Message: "The expression 'fulfilment == 'delivery'' does not compile: undeclared reference to 'fulfilment'."},
		{Path: "collections.orders.checkout.require[1].message", Message: "The {shop.opens_at} in this message does not compile: undeclared reference to 'fulfilment'."},
	})
}

// TestValidateRefuses is a table of broken files, each Sidhpura's app.yaml
// changed in one place, with the problem Validate names there.
func TestValidateRefuses(t *testing.T) {
	src, err := os.ReadFile(sidhpuraPath)
	if err != nil {
		t.Fatal(err)
	}
	orig := string(src)
	cases := []struct {
		name   string
		change [][2]string // old, new: each old found once in the file
		path   string
		says   string
	}{
		{"ref to a missing collection", [][2]string{{"to: categories, message", "to: categorys, message"}},
			"collections.products.fields.category.to", "'categorys' is no collection. Did you mean categories?"},
		{"access role not declared", [][2]string{{"      update:\n        owner: all\n        shopkeeper: { where: \"shop == me.scope.shop\" }\n      delete:", "      update:\n        owner: all\n        shopkeepr: { where: \"shop == me.scope.shop\" }\n      delete:"}},
			"collections.products.access.update.shopkeepr", "'shopkeepr' is no role. Did you mean shopkeeper?"},
		{"by role not declared", [][2]string{{"to: confirmed, by: [owner, shopkeeper]", "to: confirmed, by: [owner, clerk]"}},
			"collections.orders.flows.status.transitions.confirm.by", "'clerk' is no role"},
		{"terms role not declared", [][2]string{{"              owner, shopkeeper:\n", "              owner, cashier:\n"}},
			"collections.orders.flows.status.transitions.cancel.by.owner, cashier", "'cashier' is no role"},
		{"from not among the states", [][2]string{{"dispatch: { from: packed,", "dispatch: { from: packd,"}},
			"collections.orders.flows.status.transitions.dispatch.from", "'packd' is not a state of status: no transition goes there"},
		// A field of a flow's name, enum or not, is a second column of the
		// flow's state, which the store's tables refuse (Ghar ka Tiffin's
		// kitchens and riders: the boot never migrated).
		{"an enum field of the flow's name", [][2]string{{"      whatsapp_bill_sent_at:", "      status: { type: enum, values: [pending, confirmed, cancelled] }\n      whatsapp_bill_sent_at:"}},
			"collections.orders.flows.status", "orders has a field status, and a flow keeps its state in a column of its own name, which the engine adds: leave the field out."},
		{"a text field of the flow's name", [][2]string{{"      whatsapp_bill_sent_at:", "      status: { type: text }\n      whatsapp_bill_sent_at:"}},
			"collections.orders.flows.status", "orders has a field status, and a flow keeps its state in a column of its own name"},
		{"enum default not a value", [][2]string{{"default: hinglish", "default: hinglsh"}},
			"collections.customers.fields.language.default", "'hinglsh' is not one of the values of language: 'hinglish' and 'hindi'."},
		{"a bool for an enum", [][2]string{{"values: [\"\", customer, shop, system], default: \"\"", "values: [\"\", customer, shop, system], default: true"}},
			"collections.orders.fields.cancelled_by.default", "This is true, not a word; for the word 'true', write it in quotes."},
		{"key not a field", [][2]string{{"key: [customer, product]", "key: [customer, prodct]"}},
			"collections.wishlist.key", "wishlist has no field 'prodct'. Did you mean product?"},
		{"owner not a ref", [][2]string{{"owner: { field: customer, is: me.profile }   #", "owner: { field: label, is: me.profile }   #"}},
			"collections.addresses.owner.field", "The owner's field label is an enum; it is a ref"},
		{"owner not of a profile", [][2]string{{"owner: { field: customer, is: me.profile }   #", "owner: { field: area, is: me.profile }   #"}},
			"collections.addresses.owner.field", "points to delivery_areas, which is no profile"},
		{"owner is", [][2]string{{"owner: { field: customer, is: me.profile }   #", "owner: { field: customer, is: me.id }   #"}},
			"collections.addresses.owner.is", "owner.is is me.profile"},
		{"lines without quantity", [][2]string{{"quantity: { type: int, min: 1 }", "qty: { type: int, min: 1 }"}},
			"collections.orders.checkout.lines.into", "order_items holds lines, so it has a quantity field (type: int, min: 1)."},
		{"lines without a ref to the order", [][2]string{{"order: { type: ref, to: orders, on_delete: cascade }\n      product: { type: ref, to: products, on_delete: set_null }", "order: { type: ref, to: shops, on_delete: cascade }\n      product: { type: ref, to: products, on_delete: set_null }"}},
			"collections.orders.checkout.lines.into", "order_items holds the lines of orders, so it has a ref to orders"},
		{"lines without a ref to the product", [][2]string{{"product: { type: ref, to: products, on_delete: set_null }", "product: { type: ref, to: categories, on_delete: set_null }"}},
			"collections.orders.checkout.lines.into", "so it has a ref to products"},
		{"lines snapshot", [][2]string{{"snapshot: [name, unit, price]", "snapshot: [name, unit, price, mrp]"}},
			"collections.orders.checkout.lines.snapshot", "A line copies mrp, so order_items has a field mrp."},
		{"same shop", [][2]string{{"same_shop: shop", "same_shop: unit"}},
			"collections.orders.checkout.lines.same_shop", "orders has no field 'unit'"},
		{"stock not an int", [][2]string{{"field: products.stock_count", "field: products.name"}},
			"collections.orders.checkout.stock.field", "products.name is a count of stock, so it is an int, not text."},
		{"stock of another collection", [][2]string{{"field: products.stock_count", "field: shops.stock_count"}},
			"collections.orders.checkout.stock.field", "Stock is taken from the products (products), not shops."},
		{"answer unknown", [][2]string{{"answer: [order_code]", "answer: [order_number]"}},
			"collections.orders.checkout.answer", "orders has no 'order_number'."},
		{"total clashes with a field", [][2]string{{"        items_total:", "        note: \"0\"\n        items_total:"}},
			"collections.orders.checkout.totals.note", "note is already a field of orders"},
		{"duplicate collections", [][2]string{{"  # One row: the owner's contact details", "  delivery_areas:\n    fields:\n      name: { type: text }\n\n  # One row: the owner's contact details"}},
			"collections.delivery_areas", "There are two collections called delivery_areas"},
		{"duplicate transitions", [][2]string{{"          pack:     { from: confirmed,", "          pack:     { from: pending, to: packed, by: owner }\n          pack:     { from: confirmed,"}},
			"collections.orders.flows.status.transitions.pack", "There are two transitions called pack"},
		{"duplicate fields", [][2]string{{"      name_hindi: { type: text, max: 80 }\n      category:", "      name_hindi: { type: text, max: 80 }\n      unit: { type: text }\n      category:"}},
			"collections.products.fields.unit", "There are two fields called unit"},
		{"computed clashes with a field", [][2]string{{"    computed:\n      pack:", "    computed:\n      name: \"'x'\"\n      pack:"}},
			"collections.products.computed.name", "name is already a field of products"},
		{"role terms twice", [][2]string{{"              owner, shopkeeper:\n", "              owner, customer:\n"}},
			"collections.orders.flows.status.transitions.cancel.by.owner, customer", "The role customer has terms twice"},
		{"report naming an unknown collection", [][2]string{{"today_orders: \"orders.filter(o, o.created_at", "today_orders: \"orderz.filter(o, o.created_at"}},
			"reports.dashboard.values.today_orders", "'orderz' is no collection. Did you mean orders?"},
		{"report list from an unknown collection", [][2]string{{"        from: products\n", "        from: productz\n"}},
			"reports.dashboard.lists.low_stock.from", "'productz' is no collection. Did you mean products?"},
		{"report list field naming an unknown collection", [][2]string{{"month_sales: \"orders.filter(", "month_sales: \"sales.filter("}},
			"reports.dashboard.lists.shops.fields.month_sales", "'sales' is no collection"},
		{"report scope naming a collection", [][2]string{{"?shop=\n    by: [owner, shopkeeper]\n    scope: { shopkeeper:", "?shop=\n    by: [owner, shopkeeper]\n    scope: { orders:"}},
			"reports.dashboard.scope.orders", "orders is a collection, not a role"},
		{"report list only for an undeclared role", [][2]string{{"only: owner", "only: cashier"}},
			"reports.dashboard.lists.shops.only", "'cashier' is no role"},
		{"after does not parse", [][2]string{{"after: 30m", "after: 30 minutes"}},
			"collections.orders.flows.status.transitions.cancel.by.system.after", "not a duration such as 30m, 2h or 1d"},
		{"a timer not by system", [][2]string{{"                refused: \"This order can no longer be cancelled. Please call the shop.\"\n", "                refused: \"This order can no longer be cancelled. Please call the shop.\"\n                after: 5m\n"}},
			"collections.orders.flows.status.transitions.cancel.by.customer.after", "by system alone"},
		{"seed row with an unknown field", [][2]string{{"- { name: Sidhpura (town), kind: town", "- { nmae: Sidhpura (town), kind: town"}},
			"collections.delivery_areas.seed[0]", "This seed row gives 'nmae', which is no field of delivery_areas. Did you mean name?"},
		{"seed value not a value", [][2]string{{"kind: town, position: 2", "kind: city, position: 2"}},
			"collections.delivery_areas.seed[1].kind", "'city' is not one of the values of kind"},
		{"seed table value not a number", [][2]string{{"Thums Up, थम्स अप, beverages, 750 ml, 40, 40, 48, true]", "Thums Up, थम्स अप, beverages, 750 ml, 40, 40, many, true]"}},
			"collections.products.seed[0].stock_count", "many is not a whole number, and stock_count is an int."},
		{"effect without a system transition", [][2]string{{"to: refund_due, by: system }", "to: refund_due, by: owner }"}},
			"collections.orders.flows.status.on_enter.cancelled[1].transition.to", "payment_status has no transition to 'refund_due' that system may take"},
		{"effect flow unknown", [][2]string{{"transition: { flow: payment_status,", "transition: { flow: payments,"}},
			"collections.orders.flows.status.on_enter.cancelled[1].transition.flow", "orders has no flow 'payments'; its flows are status and payment_status."},
		{"on_enter state unknown", [][2]string{{"        on_enter:\n          cancelled:", "        on_enter:\n          canceled:"}},
			"collections.orders.flows.status.on_enter.canceled", "'canceled' is not a state of status"},
		{"release_stock without stock", [][2]string{{"        field: products.stock_count      # checked and locked (in product order), taken when placed,\n", ""}, {"      stock:\n", "      stock: ~\n"}, {"        short: \"Sorry, {list}. Please update your cart.\"    # given back when cancelled\n", ""}, {"        short_item: \"{qty_left == 0 ? name + ' is out of stock' : 'only ' + string(qty_left) + ' of ' + name + ' left'}\"\n", ""}},
			"collections.orders.checkout.stock.field", "stock.field is <products>.<field>"},
		{"history without at", [][2]string{{"at: { type: timestamp, default: \"=now\" }", "when: { type: timestamp, default: \"=now\" }"}},
			"collections.orders.flows.status.history", "order_events keeps the steps of status, so it has an at field"},
		{"history unknown", [][2]string{{"history: order_events", "history: order_log"}},
			"collections.orders.flows.status.history", "'order_log' is no collection"},
		{"transition with no to", [][2]string{{"to: out_for_delivery, by:", "by:"}},
			"collections.orders.flows.status.transitions.dispatch.to", "Name the state it goes to."},
		{"flow with no initial", [][2]string{{"        initial: pending\n", ""}},
			"collections.orders.flows.status.initial", "Say the state a row starts in"},
		{"transition with no by", [][2]string{{"to: packed, by: [owner, shopkeeper] }", "to: packed }"}},
			"collections.orders.flows.status.transitions.pack.by", "Say who may take the step"},
		{"set the flow's own state", [][2]string{{"set: { cancelled_by: customer, cancel_reason: \"Cancelled by customer\" }", "set: { cancelled_by: customer, status: cancelled }"}},
			"collections.orders.flows.status.transitions.cancel.by.customer.set.status", "leave it out of set"},
		{"unknown type", [][2]string{{"description: { type: text, max: 300 }", "description: { type: txt, max: 300 }"}},
			"collections.shops.fields.description.type", "'txt' is not a type. Did you mean text?"},
		{"a type of another format", [][2]string{{"description: { type: text, max: 300 }", "description: { type: string, max: 300 }"}},
			"collections.shops.fields.description.type", "'string' is not a type. Did you mean text?"},
		{"a plural", [][2]string{{"to: categories, message", "to: category, message"}},
			"collections.products.fields.category.to", "'category' is no collection. Did you mean categories?"},
		{"states in flow order", [][2]string{{"dispatch: { from: packed,", "dispatch: { from: packd,"}},
			"collections.orders.flows.status.transitions.dispatch.from", "Its states are 'pending', 'confirmed', 'packed', 'out_for_delivery', 'ready_for_pickup', 'delivered' and 'cancelled'."},
		{"no type", [][2]string{{"description: { type: text, max: 300 }", "description: { max: 300 }"}},
			"collections.shops.fields.description.type", "Give the field its type"},
		{"ref by an unknown field", [][2]string{{"to: delivery_areas, by: name,", "to: delivery_areas, by: nam,"}},
			"collections.addresses.fields.area.by", "delivery_areas has no 'nam'. Did you mean name?"},
		{"ref to users", [][2]string{{"customer: { type: ref, to: customers }", "customer: { type: ref, to: users }"}},
			"collections.orders.fields.customer.to", "users is RAK Kit's sign-ins"},
		{"owned without an owner", [][2]string{{"shop: { type: ref, to: shops, by: slug, message", "shop: { type: ref, to: shops, owned: true, by: slug, message"}},
			"collections.orders.fields.shop.owned", "but shops has no owner"},
		{"set_null on a required ref", [][2]string{{"product: { type: ref, to: products, on_delete: set_null }", "product: { type: ref, to: products, on_delete: set_null, required: true }"}},
			"collections.order_items.fields.product.on_delete", "the field is required"},
		{"on_delete unknown", [][2]string{{"shop: { type: ref, to: shops, on_delete: cascade }\n      name: { type: text, required: \"Enter the shopkeeper's", "shop: { type: ref, to: shops, on_delete: delete }\n      name: { type: text, required: \"Enter the shopkeeper's"}},
			"collections.shopkeepers.fields.shop.on_delete", "'delete' is not what happens on delete"},
		{"country on text", [][2]string{{"address: { type: text, required: \"Enter the shop's address.\", max: 200 }", "address: { type: text, required: \"Enter the shop's address.\", max: 200, country: IN }"}},
			"collections.shops.fields.address.country", "country is for a phone; a text field takes none."},
		{"country unknown", [][2]string{{"whatsapp: { type: phone, country: IN, message: \"Enter a 10-digit mobile number for the phone and WhatsApp.\" }\n      upi_id", "whatsapp: { type: phone, country: US, message: \"Enter a 10-digit mobile number for the phone and WhatsApp.\" }\n      upi_id"}},
			"collections.shops.fields.whatsapp.country", "it knows IN"},
		{"pattern not a regexp", [][2]string{{`pattern: '^\d{6}$'`, `pattern: '^(\d{6}$'`}},
			"collections.addresses.fields.pincode.pattern", "is not a regular expression"},
		{"min on text", [][2]string{{"note: { type: text, max: 200,", "note: { type: text, min: 1, max: 200,"}},
			"collections.orders.fields.note.min", "min is for a number (int or money); a text field takes none."},
		{"values on text", [][2]string{{"note: { type: text, max: 200,", "note: { type: text, values: [a], max: 200,"}},
			"collections.orders.fields.note.values", "values is for an enum"},
		{"enum without values", [][2]string{{"kind: { type: enum, values: [town, village], message", "kind: { type: enum, message"}},
			"collections.delivery_areas.fields.kind.values", "An enum lists its values"},
		{"required and optional", [][2]string{{"mrp: { type: money, optional: true }", "mrp: { type: money, optional: true, required: true }"}},
			"collections.products.fields.mrp", "both required and optional"},
		{"int default a fraction", [][2]string{{"position: { type: int, default: 0 }", "position: { type: int, default: 1.5 }"}},
			"collections.delivery_areas.fields.position.default", "1.5 is not a whole number"},
		{"time of day default", [][2]string{{"default: \"07:00\"", "default: \"7am\""}},
			"collections.shops.fields.opens_at.default", "is not a time of day"},
		{"slug from an unknown field", [][2]string{{"slug: { type: slug, from: name, unique: true }", "slug: { type: slug, from: title, unique: true }"}},
			"collections.shops.fields.slug.from", "shops has no field 'title'"},
		{"snapshot without a checkout", [][2]string{{"      featured: { type: bool, default: false }", "      featured: { type: bool, default: false }\n      snap: { type: text, snapshot: name }"}},
			"collections.products.fields.snap.snapshot", "products has no checkout"},
		{"one_per_owner without an owner", [][2]string{{"      featured: { type: bool, default: false }", "      featured: { type: bool, default: false, one_per_owner: true }"}},
			"collections.products.fields.featured.one_per_owner", "products has no owner"},
		{"random digits too long", [][2]string{{"type: random_digits, length: 4", "type: random_digits, length: 40"}},
			"collections.orders.fields.delivery_otp.length", "1 to 18 digits"},
		{"a field named as the engine's", [][2]string{{"      landmark: { type: text, max: 120 }", "      landmark: { type: text, max: 120 }\n      created_at: { type: timestamp }"}},
			"collections.addresses.fields.created_at", "the engine's own"},
		{"a field name not a name", [][2]string{{"      landmark: { type: text, max: 120 }", "      landmark: { type: text, max: 120 }\n      Land Mark: { type: text }"}},
			"collections.addresses.fields.Land Mark", "not a name a field may have"},
		{"per_owner without an owner", [][2]string{{"    order: [position, id]", "    order: [position, id]\n    limits:\n      per_owner: { max: 3, message: \"Too many.\" }"}},
			"collections.delivery_areas.limits.per_owner", "delivery_areas has no owner"},
		{"singleton with two rows", [][2]string{{"seed: { phone: \"+918171516616\", whatsapp: \"+918171516616\" }", "seed: [{ phone: \"+918171516616\" }, { phone: \"+918171516617\" }]"}},
			"collections.business.seed", "business is a singleton, one row only, but its seed has 2 rows."},
		{"action that sets nothing", [][2]string{{"        by: [owner, shopkeeper]\n        set: { whatsapp_bill_sent_at: \"=now\" }", "        by: [owner, shopkeeper]"}},
			"collections.orders.actions.bill_sent.set", "The action sets nothing"},
		{"action sets a flow", [][2]string{{"set: { whatsapp_bill_sent_at: \"=now\" }", "set: { status: delivered }"}},
			"collections.orders.actions.bill_sent.set.status", "a transition moves it, never a set"},
		{"action sets an unknown field", [][2]string{{"set: { whatsapp_bill_sent_at: \"=now\" }", "set: { whatsapp_bill_sent: \"=now\" }"}},
			"collections.orders.actions.bill_sent.set.whatsapp_bill_sent", "Did you mean whatsapp_bill_sent_at?"},
		{"action sets a sequence", [][2]string{{"set: { whatsapp_bill_sent_at: \"=now\" }", "set: { order_code: \"=now\" }"}},
			"collections.orders.actions.bill_sent.set.order_code", "made by the engine; nothing sets it"},
		{"action by nobody", [][2]string{{"        by: [owner, shopkeeper]\n        input: { delta:", "        input: { delta:"}},
			"collections.products.actions.adjust_stock.by", "Say who may take the action"},
		{"input takes an unknown field", [][2]string{{"utr: { field: upi_reference, optional: true }", "utr: { field: upi_ref, optional: true }"}},
			"collections.orders.flows.payment_status.transitions.claim.input.utr.field", "orders has no field 'upi_ref'. Did you mean upi_reference?"},
		{"fields on a get", [][2]string{{"get: { customer: { where: \"id == me.profile\" } }", "get: { customer: { where: \"id == me.profile\", fields: [name] } }"}},
			"collections.customers.access.get.customer.fields", "fields limits what an update may change; get takes none."},
		{"update fields unknown", [][2]string{{"fields: [name, phone, language]", "fields: [name, phone, lang]"}},
			"collections.customers.access.update.customer.fields", "customers has no field 'lang'"},
		{"list order unknown", [][2]string{{"customer: { where: \"customer == me.profile\", order: -id, limit: 200 }", "customer: { where: \"customer == me.profile\", order: -date, limit: 200 }"}},
			"collections.orders.access.list.customer.order", "orders has no 'date'"},
		{"list limit too high", [][2]string{{"owner: { order: -id, limit: 200 }", "owner: { order: -id, limit: 500 }"}},
			"collections.orders.access.list.owner.limit", "1 to 200"},
		{"get by unknown", [][2]string{{"by: order_code }", "by: code }"}},
			"collections.orders.access.get.customer.by", "orders has no 'code'"},
		{"expand unknown", [][2]string{{"expand: [shop, order_items, order_events]", "expand: [shop, order_items, order_log]"}},
			"collections.orders.access.expand", "'order_log' is neither a ref of orders nor a collection that refers to it."},
		{"via and its own access", [][2]string{{"access: { via: order }                       # read with its order; written only by checkout", "access: { via: order, list: anyone }"}},
			"collections.order_items.access.list", "Rows read via order take its access"},
		{"via a field not a ref", [][2]string{{"access: { via: order }                       # read with its order; written only by checkout", "access: { via: name }"}},
			"collections.order_items.access.via", "via names a ref to the row these are read with; name is a text."},
		{"nobody among roles", [][2]string{{"delete: nobody", "delete: [owner, nobody]"}},
			"collections.shops.access.delete.nobody", "nobody is said alone"},
		{"collection order unknown", [][2]string{{"    order: position\n", "    order: rank\n"}},
			"collections.categories.order", "categories has no 'rank'"},
		{"filter with no condition", [][2]string{{"      cancelled: \"status == 'cancelled'\"\n", "      cancelled: \"status == 'cancelled'\"\n      empty: \"\"\n"}},
			"collections.orders.filters.empty", "Give the condition the filter keeps rows by."},
		{"rule with no message", [][2]string{{"        message: \"The MRP cannot be less than the price.\"\n", ""}},
			"collections.products.rules[0].message", "Give the sentence a person reads when the check fails."},
		{"a message never closed", [][2]string{{"\"{shop.name} is closed right now.", "\"{shop.name is closed right now."}},
			"collections.orders.checkout.require[1].message", "is never closed with }"},
		{"role from an unknown collection", [][2]string{{"from: shopkeepers ", "from: shopkeeper "}},
			"roles.shopkeeper.from", "Did you mean shopkeepers?"},
		{"role matched by a text", [][2]string{{"match: [phone, email]", "match: [phone, name]"}},
			"roles.shopkeeper.match", "shopkeepers.name is a text; a person is matched by a phone or an email field."},
		{"role scope an unknown field", [][2]string{{"scope: { shop: shop }", "scope: { shop: store }"}},
			"roles.shopkeeper.scope.shop", "shopkeepers has no field 'store'"},
		{"role declared as anyone", [][2]string{{"  owner:\n    from: staff", "  anyone:\n    from: staff\n  owner:\n    from: staff"}},
			"roles.anyone", "anyone is always there"},
		{"role profile not a profile", [][2]string{{"profile: customers ", "profile: addresses "}},
			"roles.customer.profile", "addresses is a role's profile, so it says profile_of: users."},
		{"a profile no role makes", [][2]string{{"    profile: customers                 # their customers row, made at first sign-in\n", ""}},
			"collections.customers.profile_of", "customers is a profile, but no role makes it"},
		{"a projection without a name", [][2]string{{"fields: [id, shop.slug as shop, name,", "fields: [id, shop.slug as shop, price * 2, name,"}},
			"views.catalog.include.products.fields[2]", "'price * 2' needs a name in the answer: write price * 2 as <name>."},
		{"view of an unknown collection", [][2]string{{"      shops: { order: id }", "      shop: { order: id }"}},
			"views.catalog.include.shop", "'shop' is no collection. Did you mean shops?"},
		{"export range not a timestamp", [][2]string{{"range: { field: created_at", "range: { field: note"}},
			"exports.orders.range.field", "A range is of days, so its field is a timestamp; note is a text."},
		{"export format", [][2]string{{"format: csv", "format: xlsx"}},
			"exports.orders.format", "it exports csv"},
		{"export from unknown", [][2]string{{"  orders:                                        # GET /api/admin/orders/export", "  orders:\n    from: order\n    # GET"}, {"    from: orders\n    by: [owner, shopkeeper]\n", "    by: [owner, shopkeeper]\n"}},
			"exports.orders.from", "'order' is no collection. Did you mean orders?"},
		{"uploads by an unknown role", [][2]string{{"by: [owner, shopkeeper]                        # RAK Kit", "by: [owner, admin]  # RAK Kit"}},
			"uploads.by", "'admin' is no role"},
		{"hooks", [][2]string{{"hooks: {}", "hooks: { place_order: hooks/place_order.ts }"}},
			"hooks.place_order", "Hooks are not built yet"},
		{"time zone", [][2]string{{"timezone: Asia/Kolkata", "timezone: Asia/Kolkatta"}},
			"timezone", "'Asia/Kolkatta' is not a time zone"},
		{"currency", [][2]string{{"currency: INR", "currency: rupees"}},
			"currency", "three-letter code"},
		{"sign in", [][2]string{{"sign_in: [phone_otp, google]", "sign_in: [phone_otp, facebook]"}},
			"auth.sign_in", "'facebook' is not a way to sign in"},
		{"admin pin", [][2]string{{"admin_pin: ADMIN_PIN", "admin_pin: \"1234\""}},
			"auth.admin_pin", "names the environment variable"},
		{"app name", [][2]string{{"app: apni-dukaan", "app: Apni Dukaan"}},
			"app", "is not an app name"},
		{"a timestamp's default that is no time", [][2]string{{`at: { type: timestamp, default: "=now" }`, `at: { type: timestamp, default: now }`}},
			"collections.order_events.fields.at.default", `'now' is not a time: for the moment the row is made write "=now"`},
		{"a timestamp set to no time", [][2]string{{`set: { whatsapp_bill_sent_at: "=now" }`, `set: { whatsapp_bill_sent_at: today }`}},
			"collections.orders.actions.bill_sent.set.whatsapp_bill_sent_at", `'today' is not a time`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := orig
			for _, ch := range c.change {
				if n := strings.Count(text, ch[0]); n != 1 {
					t.Fatalf("%q is in the file %d times, not once", ch[0], n)
				}
				text = strings.Replace(text, ch[0], ch[1], 1)
			}
			a, err := Parse([]byte(text))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			ps := Validate(a, celParse(t))
			for _, p := range ps {
				if p.Path == c.path && strings.Contains(p.Message, c.says) {
					return
				}
			}
			var got []string
			for _, p := range ps {
				got = append(got, p.String())
			}
			t.Errorf("no problem at %q saying %q; got:\n%s", c.path, c.says, strings.Join(got, "\n"))
		})
	}
}

func TestValidateBuiltInGo(t *testing.T) {
	eq(t, "nil", Validate(nil, nil), []Problem{{Message: "There is no app."}})
	ps := Validate(&App{}, nil)
	eq(t, "empty", ps, []Problem{{Path: "app", Message: "Give the app its name: app: <name>, in lower-case letters, digits and hyphens."}})
	// Nil pointers and empty parts do not panic.
	Validate(&App{Name: "x", Collections: []*Collection{nil, {Name: "t", Fields: []*Field{nil, {Name: "a", Type: TypeRef}},
		Flows:    []*Flow{nil, {Name: "f", Transitions: []*Transition{nil, {Name: "go", Terms: []*Terms{nil, {}}}}, OnEnter: map[string][]*Effect{"x": {nil, {}}}}},
		Checkout: &Checkout{Stock: &Stock{}}, Seed: []map[string]any{nil}}},
		Roles: []*Role{nil, {Name: "r"}}, Views: []*View{nil, {Include: []*Include{nil}}},
		Reports: []*Report{nil, {Lists: []*ReportList{nil}}}, Exports: []*Export{nil, {Columns: []*Projection{nil}}}}, func(string, string) error { return nil })
}

func TestRowFilter(t *testing.T) {
	cases := map[string]string{
		"collections.products.access.list.anyone.where":   "products",
		"collections.orders.access.get.customer.where":    "orders",
		"collections.orders.access.update.customer.where": "orders",
		"collections.orders.access.delete.owner.where":    "orders",
		"collections.orders.filters.new":                  "orders",
		"collections.orders.access.create.owner.where":    "",
		"collections.orders.computed.x":                   "",
		"views.catalog.include.products.where":            "",
	}
	for where, want := range cases {
		got, ok := RowFilter(where)
		if got != want || ok != (want != "") {
			t.Errorf("RowFilter(%q) = %q, %v; want %q", where, got, ok, want)
		}
	}
}

func TestParseDuration(t *testing.T) {
	good := map[string]time.Duration{"30m": 30 * time.Minute, "2h": 2 * time.Hour, "1h30m": 90 * time.Minute, "1d": 24 * time.Hour, "2d12h": 60 * time.Hour, " 45s ": 45 * time.Second, "1.5d": 36 * time.Hour}
	for s, want := range good {
		got, err := ParseDuration(s)
		if err != nil || got != want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v", s, got, err, want)
		}
	}
	for _, s := range []string{"", "30", "30 minutes", "0m", "-5m", "d", "1w", "xd"} {
		if _, err := ParseDuration(s); err == nil {
			t.Errorf("ParseDuration(%q) did not fail", s)
		}
	}
}

func TestSplitTemplate(t *testing.T) {
	parts, err := SplitTemplate("{shop.name} is closed. Open at {shop.opens_at}.")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "pieces", parts, []TemplatePart{{Expr: "shop.name"}, {Text: " is closed. Open at "}, {Expr: "shop.opens_at"}, {Text: "."}})
	parts, _ = SplitTemplate("{a == '}' ? {'k': 1}['k'] : 2} left")
	eq(t, "nested", parts, []TemplatePart{{Expr: "a == '}' ? {'k': 1}['k'] : 2"}, {Text: " left"}})
	parts, _ = SplitTemplate("no pieces } here")
	eq(t, "text", parts, []TemplatePart{{Text: "no pieces } here"}})
	parts, _ = SplitTemplate("{{literal}} and {x}")
	eq(t, "escaped", parts, []TemplatePart{{Text: "{literal} and "}, {Expr: "x"}})
	for _, bad := range []string{"{open", "an {} piece", "{'unclosed}"} {
		if _, err := SplitTemplate(bad); err == nil {
			t.Errorf("SplitTemplate(%q) did not fail", bad)
		}
	}
}

func TestCheckFile(t *testing.T) {
	if ps := CheckFile(sidhpuraPath, celParse(t)); len(ps) != 0 {
		t.Errorf("Sidhpura: %v", ps)
	}
	dir := t.TempDir()
	write := func(name, body string) string {
		p := dir + "/" + name
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ps := CheckFile(write("shape.yaml", "app: x\ncollections:\n  t:\n    feilds: {}\n"), nil)
	if len(ps) != 1 || ps[0].Path != "collections.t.feilds" {
		t.Errorf("shape: %v", ps)
	}
	ps = CheckFile(write("refs.yaml", "app: x\ncollections:\n  t:\n    fields: { a: { type: ref, to: nowhere } }\n"), nil)
	if len(ps) != 1 || ps[0].Path != "collections.t.fields.a.to" {
		t.Errorf("refs: %v", ps)
	}
	ps = CheckFile(dir+"/missing.yaml", nil)
	if len(ps) != 1 || !strings.Contains(ps[0].Message, "cannot be read") {
		t.Errorf("missing: %v", ps)
	}
}

func TestValidateAnInitialOfNoKnownState(t *testing.T) {
	a, err := Parse([]byte(`
app: x
roles:
  clerk: { from: staff }
collections:
  t:
    fields: { kind: { type: enum, values: [a, b] } }
    flows:
      state:
        initial: "=kind"
        transitions:
          go: { from: a, to: c, by: clerk }
`))
	if err != nil {
		t.Fatal(err)
	}
	if ps := Validate(a, nil); len(ps) != 0 {
		t.Errorf("a flow that starts by an expression naming no state: %v", ps)
	}
}

// TestValidateChecksAndSentences: what an action's and a step's checks,
// empty_message, a slug's tries and an export's too_long refuse.
func TestValidateChecksAndSentences(t *testing.T) {
	base := `
app: x
roles:
  owner: { from: staff }
collections:
  t:
    fields:
      name: text
      code: text
      slug: { type: slug, from: name }
    access: { list: anyone, get: anyone, create: owner, update: owner }
    actions:
      quick:
        by: owner
        input: { n: { type: int, optional: true } }
        checks: [{ check: "input.n > 0", message: "Above 0." }]
        empty_message: "Nothing to change."
        set: { name: x }
    flows:
      f:
        initial: a
        transitions:
          go: { to: b, from: a, by: owner, checks: [{ check: "input.c == '1'", message: "Wrong." }] }
exports:
  e:
    from: t
    by: owner
    range: { field: created_at, too_long: "At most {max_days} days." }
    columns: { Name: name }
`
	if ps := Validate(mustParse(t, base), celParse(t)); len(ps) != 0 {
		t.Fatalf("the base app: %v", ps)
	}
	cases := []struct {
		name   string
		change [][2]string
		path   string
		says   string
	}{
		{"a check with no message", [][2]string{{`message: "Above 0." }`, `message: "" }`}},
			"collections.t.actions.quick.checks[0].message", "Give the sentence a person reads when the check fails."},
		{"a check with no condition", [][2]string{{`check: "input.n > 0", `, ``}},
			"collections.t.actions.quick.checks[0].check", "Give the condition to check."},
		{"a check that does not parse", [][2]string{{`check: "input.n > 0"`, `check: "input.n >"`}},
			"collections.t.actions.quick.checks[0].check", "does not compile"},
		{"a step's check with a broken piece", [][2]string{{`message: "Wrong." }`, `message: "Wrong {c." }`}},
			"collections.t.flows.f.transitions.go.checks[0].message", "is never closed"},
		{"empty_message on an action with no input", [][2]string{{"        input: { n: { type: int, optional: true } }\n", ""}, {"input.n > 0", "true"}},
			"collections.t.actions.quick.empty_message", "the action takes no input"},
		{"empty_message on a collection no one updates", [][2]string{{"    fields:\n      name: text", "    empty_message: \"Nothing.\"\n    fields:\n      name: text"}, {", update: owner }", " }"}},
			"collections.t.empty_message", "no one updates t"},
		{"checks on a system step", [][2]string{{"by: owner, checks:", "by: [owner, system], checks:"}},
			"collections.t.flows.f.transitions.go.checks", "The system takes this step sending nothing"},
		{"checks a timer takes", [][2]string{{`go: { to: b, from: a, by: owner, checks: [{ check: "input.c == '1'", message: "Wrong." }] }`,
			"go:\n            to: b\n            from: a\n            checks: [{ check: \"input.c == '1'\", message: \"Wrong.\" }]\n            by:\n              owner: {}\n              system: { after: 30m }"}},
			"collections.t.flows.f.transitions.go.by.system.checks", "give the system's terms no checks"},
		{"max_tries on a text", [][2]string{{"      code: text", "      code: { type: text, max_tries: 5 }"}},
			"collections.t.fields.code.max_tries", "max_tries is for a slug made from another field"},
		{"taken_message on a slug made from nothing", [][2]string{{"      code: text", "      code: { type: slug, taken_message: \"Taken.\" }"}},
			"collections.t.fields.code.taken_message", "taken_message is for a slug made from another field"},
		{"max_tries too many", [][2]string{{"slug: { type: slug, from: name }", "slug: { type: slug, from: name, max_tries: 5000 }"}},
			"collections.t.fields.slug.max_tries", "1 to 1000"},
		{"a broken taken_message", [][2]string{{"slug: { type: slug, from: name }", "slug: { type: slug, from: name, taken_message: \"{name\" }"}},
			"collections.t.fields.slug.taken_message", "is never closed"},
		{"a broken too_long", [][2]string{{`too_long: "At most {max_days} days."`, `too_long: "At most {max_days days."`}},
			"exports.e.range.too_long", "is never closed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := base
			for _, ch := range c.change {
				if n := strings.Count(text, ch[0]); n != 1 {
					t.Fatalf("%q is in the app %d times, not once", ch[0], n)
				}
				text = strings.Replace(text, ch[0], ch[1], 1)
			}
			ps := Validate(mustParse(t, text), celParse(t))
			for _, p := range ps {
				if p.Path == c.path && strings.Contains(p.Message, c.says) {
					return
				}
			}
			var got []string
			for _, p := range ps {
				got = append(got, p.String())
			}
			t.Errorf("no problem at %q saying %q; got:\n%s", c.path, c.says, strings.Join(got, "\n"))
		})
	}
}

func mustParse(t *testing.T, text string) *App {
	t.Helper()
	a, err := Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return a
}

func TestValidatePartners(t *testing.T) {
	base := `
app: x
roles:
  owner: { from: staff }
  rider:
    from: accounts
    match: [user]
    where: "status == 'approved'"
    scope: { account: id, shop: shop }
  member: { from: signed_in }
collections:
  shops:
    fields:
      slug: { type: slug, from: name }
      name: { type: text, required: true }
      kind: { type: enum, values: [kirana, chemist], default: kirana }
    access: { list: anyone, create: owner }
  accounts:
    owner: { field: user, is: me.id }
    fields:
      user: { type: user, unique: true }
      name: text
      shop: { type: ref, to: shops, optional: true }
    flows:
      status:
        initial: pending
        transitions:
          approve:
            from: pending
            to: approved
            by: owner
            create:
              s: { into: shops, when: "shop == null", set: { name: "=name" } }
            set: { shop: "=created.s != null ? created.s : shop" }
    actions:
      ping:
        by: rider
        when: "status == 'approved'"
        refused: "Not yet."
        set: { name: "=name" }
    access: { list: [member, owner], create: member }
`
	if ps := Validate(mustParse(t, base), celParse(t)); len(ps) != 0 {
		t.Fatalf("the base app: %v", ps)
	}
	cases := []struct {
		name   string
		change [][2]string
		path   string
		says   string
	}{
		{"a role matched by a text", [][2]string{{"match: [user]", "match: [name]"}},
			"roles.rider.match", "accounts.name is a text; a person is matched by a phone or an email field. A user field (type: user)"},
		{"a where on a signed_in role", [][2]string{{"member: { from: signed_in }", "member: { from: signed_in, where: \"x\" }"}},
			"roles.member.where", "where is for a role from a collection"},
		{"a scope of the id of a keyed collection", [][2]string{{"  accounts:\n    owner:", "  accounts:\n    key: name\n    owner:"}},
			"roles.rider.scope.account", "A ref to accounts holds its key name, not its id: scope to the key (scope: { account: name })"},
		{"a user field with a default", [][2]string{{"user: { type: user, unique: true }", "user: { type: user, default: abc }"}},
			"collections.accounts.fields.user.default", "A user field is the person who made the row, filled by the engine; it takes no default."},
		{"a user field set", [][2]string{{`set: { name: "=name" }` + "\n    access", `set: { user: "=me.id" }` + "\n    access"}},
			"collections.accounts.actions.ping.set.user", "user is the person who made the row, filled by the engine; nothing sets it"},
		{"a user input", [][2]string{{"        refused: \"Not yet.\"\n", "        refused: \"Not yet.\"\n        input: { who: { type: user } }\n"}},
			"collections.accounts.actions.ping.input.who.type", "an input takes none"},
		{"owner is me.id of a ref", [][2]string{{"owner: { field: user, is: me.id }", "owner: { field: shop, is: me.id }"}},
			"collections.accounts.owner.is", "me.id is for a user field (type: user)"},
		{"owner is me.profile of a user field", [][2]string{{"owner: { field: user, is: me.id }", "owner: { field: user, is: me.profile }"}},
			"collections.accounts.owner.is", "user is a user field (the RAK Kit user who made the row), so write is: me.id."},
		{"refused with no when", [][2]string{{"        when: \"status == 'approved'\"\n", ""}},
			"collections.accounts.actions.ping.refused", "refused is the sentence when the action's when does not hold, but it has no when"},
		{"a create into no collection", [][2]string{{"into: shops,", "into: shop,"}},
			"collections.accounts.flows.status.transitions.approve.create.s.into", "'shop' is no collection"},
		{"a create into nothing", [][2]string{{"into: shops, ", ""}},
			"collections.accounts.flows.status.transitions.approve.create.s.into", "Name the collection the row is made in: into: <collection>."},
		{"a create that misses a required field", [][2]string{{`set: { name: "=name" } }`, `set: { kind: chemist } }`}},
			"collections.accounts.flows.status.transitions.approve.create.s.set", "shops.name is required, and this create gives it no value"},
		{"a create of an unknown field", [][2]string{{`set: { name: "=name" } }`, `set: { name: "=name", nme: x } }`}},
			"collections.accounts.flows.status.transitions.approve.create.s.set.nme", "shops has no field 'nme'"},
		{"a create of an enum's bad value", [][2]string{{`set: { name: "=name" } }`, `set: { name: "=name", kind: grocer } }`}},
			"collections.accounts.flows.status.transitions.approve.create.s.set.kind", "'grocer' is not one of the values of kind"},
		{"a created row the step does not make", [][2]string{{`"=created.s != null ? created.s : shop"`, `"=created.t != null ? created.t : shop"`}},
			"collections.accounts.flows.status.transitions.approve.set.shop", "created.t is no row this step makes before this set. Did you mean s? It makes s."},
		{"a created row of a step that makes none", [][2]string{{`set: { name: "=name" }` + "\n    access", `set: { name: "=created.s" }` + "\n    access"}},
			"collections.accounts.actions.ping.set.name", "created.s is a row this step makes, but it makes none before this set"},
		{"a create into a profile", [][2]string{{"  shops:\n    fields:", "  people:\n    profile_of: users\n    fields: { name: text }\n  shops:\n    fields:"},
			{"member: { from: signed_in }", "member: { from: signed_in, profile: people }"}, {"into: shops,", "into: people,"}},
			"collections.accounts.flows.status.transitions.approve.create.s.into", "people is a profile, made at a person's first sign-in; a step makes none."},
		{"an action that only makes a row", [][2]string{{`set: { name: "=name" }` + "\n    access", `create: { s: { into: shops, set: { name: "=name" } } }` + "\n    access"}},
			"", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := base
			for _, ch := range c.change {
				if n := strings.Count(text, ch[0]); n != 1 {
					t.Fatalf("%q is in the app %d times, not once", ch[0], n)
				}
				text = strings.Replace(text, ch[0], ch[1], 1)
			}
			ps := Validate(mustParse(t, text), celParse(t))
			if c.path == "" {
				if len(ps) != 0 {
					t.Fatalf("a good app: %v", ps)
				}
				return
			}
			for _, p := range ps {
				if p.Path == c.path && strings.Contains(p.Message, c.says) {
					return
				}
			}
			var got []string
			for _, p := range ps {
				got = append(got, p.String())
			}
			t.Errorf("no problem at %q saying %q; got:\n%s", c.path, c.says, strings.Join(got, "\n"))
		})
	}
}
