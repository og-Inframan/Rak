package expr

import (
	"strings"
	"testing"
)

// Every expression of sidhpura.app.yaml compiles in its context, and Check
// (what spec.Validate calls) reads the context from the path.
func TestEverySidhpuraExpressionCompiles(t *testing.T) {
	app := sidhpura(t)
	e := newEnv(t, app)
	if len(sidhpuraExprs) < 60 {
		t.Fatalf("read %d expressions from the file, want them all", len(sidhpuraExprs))
	}
	for _, x := range sidhpuraExprs {
		names := append([]string(nil), x.ctx.names...)
		if err := e.CheckFor(app.Collection(x.ctx.coll), x.src, x.msg, names...); err != nil {
			t.Errorf("%s: %v", x.where, err)
		}
		pieces := []string{x.src}
		if x.msg { // Validate hands Check each {piece} on its own
			pieces, _ = TemplatePieces(x.src)
		}
		for _, p := range pieces {
			if err := e.Check(x.where, p); err != nil {
				t.Errorf("Check(%s): %v", x.where, err)
			}
		}
	}
	t.Logf("%d expressions", len(sidhpuraExprs))
}

func TestCompileForRefusesWhatIsNotThere(t *testing.T) {
	app := sidhpura(t)
	e := newEnv(t, app)
	orders, products, shops := app.Collection("orders"), app.Collection("products"), app.Collection("shops")
	for _, c := range []struct {
		coll  string
		src   string
		names []string
		want  string
	}{
		{"products", "stock_cont < 5", nil, "stock_cont"},
		{"products", "shop.open_nw", []string{"now"}, "shops has no field open_nw"},
		{"orders", "address.area.knd == 'village'", nil, "delivery_areas has no field knd"},
		{"shops", "orders.filter(o, o.statuss == 'pending').size()", []string{"orders"}, "orders has no field statuss"},
		{"shops", "orders.filter(o, o.status == 'x').map(o, o.grand_totl).sum()", []string{"orders"}, "orders has no field grand_totl"},
		{"shops", "record.nme", nil, "shops has no field nme"},
		{"shops", "now.tme", []string{"now"}, "now has no field tme"},
		{"products", "me.scope.shop == shop", nil, "me"}, // me is not given
		{"products", "nosuch(name)", nil, "nosuch"},
		{"orders", "order_items.name", nil, "list"},
	} {
		_, err := e.CompileFor(app.Collection(c.coll), c.src, c.names...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("CompileFor(%s, %q) = %v, want an error naming %q", c.coll, c.src, err, c.want)
		}
	}
	for _, c := range []struct {
		src   string
		names []string
	}{
		{"shop.open_now && address.area.kind == 'village'", []string{"now"}},
		{"order_items.map(i, i.name).join(', ')", nil},
		{"order_events.filter(x, x.status == 'cancelled').size() > 0", nil},
		{"customer.name + ' ' + shop.name", nil},
		{"status_since < now && payment_status_since < now", []string{"now"}},
		{"record.order_code == order_code", nil},
		{"input.anything.goes && me.whatever", []string{"input", "me"}},
		{"lookups.category_keywords", nil},
	} {
		if _, err := e.CompileFor(orders, c.src, c.names...); err != nil {
			t.Errorf("CompileFor(orders, %q): %v", c.src, err)
		}
	}
	// A compiled-for program runs as Compile's does.
	p, err := e.CompileFor(products, "category == 'beverages' ? 'bottle' : 'carton'")
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.Eval(p, Map{"category": &row{key: "beverages", id: "c1"}})
	if err != nil || v != "bottle" {
		t.Errorf("pack = %v, %v", v, err)
	}
	if _, err := e.CompileFor(shops, "is_open && now.time >= opens_at", "now"); err != nil {
		t.Errorf("open_now: %v", err)
	}
}

func TestCheckPaths(t *testing.T) {
	app := sidhpura(t)
	e := newEnv(t, app)
	for where, src := range map[string]string{
		"collections.products.computed.pack":                                               "category == 'beverages' ? 'bottle' : 'carton'",
		"collections.orders.checkout.require[1].message":                                   "shop.opens_at",
		"collections.orders.checkout.stock.short_item":                                     "qty_left == 0 ? name : string(qty)",
		"reports.dashboard.values.new_orders":                                              "orders.filter(o, o.status == 'pending').size()",
		"exports.orders.file":                                                              "to",
		"collections.orders.flows.status.transitions.cancel.by.customer.when":              "status == 'pending'",
		"exports.orders.range.too_long":                                                    "string(max_days) + from + to + string(input.shop)",
		"exports.orders.range.message":                                                     "from",
		"collections.products.actions.adjust_stock.checks[0].check":                        "input.delta + stock_count >= 0 && me.signed_in",
		"collections.orders.flows.status.transitions.cancel.by.customer.checks[0].message": "status",
		"collections.shops.fields.slug.taken_message":                                      "name",
	} {
		if err := e.Check(where, src); err != nil {
			t.Errorf("Check(%s): %v", where, err)
		}
	}
	for _, c := range []struct{ where, src string }{
		{"collections.products.rules[0].check", "stok_count > 0"},
		{"collections.orders.checkout.require[1].message", "{shop.nme} is closed."},
		{"collections.orders.checkout.require[1].message", "shop.nme"}, // a piece, as Validate passes it
		{"exports.orders.file", "fromm"},
		{"exports.orders.range.too_long", "order_code"}, // a range's sentence is of the days, not a row
		{"collections.products.actions.adjust_stock.checks[0].check", "stok_count > 0"},
		{"reports.dashboard.values.new_orders", "order.size()"},
		{"collections.shops.computed.open_now", "me.roles.size() > 0"}, // a computed value has no me
	} {
		where, src := c.where, c.src
		if err := e.Check(where, src); err == nil {
			t.Errorf("Check(%s, %q) is not an error", where, src)
		}
	}
}
