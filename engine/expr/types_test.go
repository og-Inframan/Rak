package expr

import (
	"path/filepath"
	"testing"

	"github.com/og-inframan/rak/engine/spec"
)

func TestTypeOf(t *testing.T) {
	app, err := spec.Load(filepath.Join("..", "testdata", "sidhpura.app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, app)
	all := []string{"me", "now", "input", "lookups"}
	for _, c := range app.Collections {
		all = append(all, c.Name)
	}
	row := []string{"me", "now", "input", "lookups"}
	for _, c := range []struct {
		coll, src string
		names     []string
		typ, to   string
	}{
		// the dashboard's values
		{"", "orders.filter(o, o.created_at >= now.day && o.status != 'cancelled').size()", all, TypeCount, ""},
		{"", "orders.filter(o, o.created_at >= now.day && o.status == 'delivered').map(o, o.grand_total).sum()", all, TypeMoney, ""},
		{"", "orders.filter(o, o.status == 'pending').size()", all, TypeCount, ""},
		// a list's projections
		{"products", "id", all, TypeRef, "products"},
		{"products", "shop.name", all, TypeText, ""},
		{"products", "stock_count", all, TypeInt, ""},
		{"shops", "orders.filter(o, o.shop == record.id && o.created_at >= now.month).map(o, o.grand_total).sum()", all, TypeMoney, ""},
		// a view's
		{"products", "shop.slug", row, TypeText, ""},
		{"products", "category", row, TypeRef, "categories"},
		{"products", "price", row, TypeMoney, ""},
		{"products", "pack", row, TypeText, ""},
		{"products", "is_active", row, TypeBool, ""},
		{"products", "photo", row, TypeText, ""},
		// computed, arithmetic, choices, functions
		{"shops", "open_now", row, TypeBool, ""},
		{"products", "price * stock_count", row, TypeMoney, ""},
		{"products", "stock_count + 1", row, TypeInt, ""},
		{"products", "math.greatest(0, stock_count - 1)", row, TypeInt, ""},
		{"orders", "fulfilment == 'pickup' || items_total >= 100 ? 0 : 20", row, TypeInt, ""},
		{"orders", "status == 'cancelled' ? null : grand_total", row, TypeMoney, ""},
		{"orders", "order_items.map(i, string(i.quantity) + ' x ' + i.name).join('; ')", row, TypeText, ""},
		{"orders", "order_items.map(i, i.price * i.quantity).sum()", row, TypeMoney, ""},
		{"orders", "date(created_at)", row, TypeText, ""},
		{"orders", "created_at", row, TypeTimestamp, ""},
		{"orders", "status_since", row, TypeTimestamp, ""},
		{"orders", "address.area.name", row, TypeText, ""},
		{"orders", "now.hour", row, TypeInt, ""},
		{"orders", "order_items.size() > 0", row, TypeBool, ""},
		{"orders", "lookups.category_keywords", row, "", ""},
		{"orders", "1.5", row, "", ""},
	} {
		var coll *spec.Collection
		if c.coll != "" {
			coll = app.Collection(c.coll)
		}
		typ, to := e.TypeOf(coll, c.src, c.names...)
		if typ != c.typ || to != c.to {
			t.Errorf("TypeOf(%s, %q) = %q %q, want %q %q", c.coll, c.src, typ, to, c.typ, c.to)
		}
	}
}
