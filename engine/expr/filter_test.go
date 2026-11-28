package expr

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
)

func fld(name, typ string, opts ...func(*spec.Field)) *spec.Field {
	f := &spec.Field{Name: name, Type: typ}
	for _, o := range opts {
		o(f)
	}
	return f
}

func to(c string) func(*spec.Field)        { return func(f *spec.Field) { f.To = c } }
func required(f *spec.Field)               { f.Required = true }
func values(v ...string) func(*spec.Field) { return func(f *spec.Field) { f.Values = v } }

func eq(f string, v any) *filter.Filter    { return &filter.Filter{Op: filter.Eq, Field: f, Value: v} }
func ne(f string, v any) *filter.Filter    { return &filter.Filter{Op: filter.Ne, Field: f, Value: v} }
func op(o, f string, v any) *filter.Filter { return &filter.Filter{Op: o, Field: f, Value: v} }
func inF(f string, v ...any) *filter.Filter {
	return &filter.Filter{Op: filter.In, Field: f, Values: v}
}
func null(f string) *filter.Filter           { return &filter.Filter{Op: filter.IsNull, Field: f} }
func and(a ...*filter.Filter) *filter.Filter { return &filter.Filter{Op: filter.And, Args: a} }
func or(a ...*filter.Filter) *filter.Filter  { return &filter.Filter{Op: filter.Or, Args: a} }
func not(a *filter.Filter) *filter.Filter {
	return &filter.Filter{Op: filter.Not, Args: []*filter.Filter{a}}
}

func TestFilterWheres(t *testing.T) {
	app := sidhpura(t)
	e := newEnv(t, app)
	shopRef := &row{id: "s1", fields: map[string]any{}}
	profile := &row{id: "cu1", fields: map[string]any{}}
	day := kolkata(t, "2026-11-28 00:00")
	me := map[string]any{"roles": []any{"shopkeeper"}, "scope": map[string]any{"shop": shopRef}, "profile": profile}
	consts := Map{"me": me, "now": kolkata(t, "2026-11-28 18:00"), "input": map[string]any{}}
	withShop := Map{"me": me, "input": map[string]any{"shop": "s2"}}

	for _, c := range []struct {
		coll, src string
		consts    Scope
		want      *filter.Filter
	}{
		// access wheres
		{"products", "is_active", consts, eq("is_active", true)},
		{"products", "shop == me.scope.shop", consts, eq("shop", "s1")},
		{"products", "me.scope.shop == shop", consts, eq("shop", "s1")},
		{"shops", "id == me.scope.shop", consts, eq("id", "s1")},
		{"customers", "id == me.profile", consts, eq("id", "cu1")},
		{"orders", "customer == me.profile", consts, eq("customer", "cu1")},
		{"orders", "shop == me.scope.shop", consts, eq("shop", "s1")},
		// the orders' tabs
		{"orders", "status == 'pending'", consts, eq("status", "pending")},
		{"orders", "status in ['confirmed', 'packed', 'out_for_delivery', 'ready_for_pickup']", consts,
			inF("status", "confirmed", "packed", "out_for_delivery", "ready_for_pickup")},
		{"orders", "status == 'delivered'", consts, eq("status", "delivered")},
		{"orders", "status == 'cancelled'", consts, eq("status", "cancelled")},
		// the dashboard's and the export's scopes
		{"orders", "input.shop == null || shop == input.shop", consts, filter.All()},
		{"orders", "input.shop == null || shop == input.shop", withShop, eq("shop", "s2")},
		{"products", "input.shop == null || shop == input.shop", withShop, eq("shop", "s2")},
		// the low-stock list
		{"products", "is_active && stock_count <= 5", consts, and(eq("is_active", true), op(filter.Le, "stock_count", int64(5)))},
		// more shapes
		{"products", "5 >= stock_count", consts, op(filter.Le, "stock_count", int64(5))},
		{"products", "price > 99.5", consts, op(filter.Gt, "price", 99.5)},
		{"orders", "created_at >= now.day", consts, op(filter.Ge, "created_at", day.UTC())},
		{"orders", "!(status in ['delivered', 'cancelled'])", consts, not(inF("status", "delivered", "cancelled"))},
		{"orders", "status != 'cancelled'", consts, ne("status", "cancelled")},
		{"orders", "cancelled_by != 'customer'", consts, or(null("cancelled_by"), ne("cancelled_by", "customer"))},
		{"orders", "cancelled_by == ''", consts, or(null("cancelled_by"), eq("cancelled_by", ""))},
		{"orders", "cancelled_by == null", consts, or(null("cancelled_by"), eq("cancelled_by", ""))},
		{"orders", "cancelled_by != ''", consts, ne("cancelled_by", "")},
		{"orders", "whatsapp_bill_sent_at == null", consts, null("whatsapp_bill_sent_at")},
		{"orders", "whatsapp_bill_sent_at != null", consts, not(null("whatsapp_bill_sent_at"))},
		{"products", "mrp == null", consts, null("mrp")},
		{"orders", "payment_status in ['paid', 'upi_claimed'] && fulfilment == 'pickup'", consts,
			and(inF("payment_status", "paid", "upi_claimed"), eq("fulfilment", "pickup"))},
		{"orders", "status == 'pending' || (payment_method == 'upi' && payment_status in ['upi_pending'])", consts,
			or(eq("status", "pending"), and(eq("payment_method", "upi"), inF("payment_status", "upi_pending")))},
		{"products", "!is_active", consts, not(eq("is_active", true))},
		{"products", "true", consts, filter.All()},
		{"products", "false || is_active", consts, eq("is_active", true)},
		{"products", "false && is_active", consts, filter.None()},
		{"products", "'shopkeeper' in me.roles ? shop == me.scope.shop : true", consts, eq("shop", "s1")},
		{"products", "'owner' in me.roles ? true : shop == me.scope.shop", consts, eq("shop", "s1")},
		{"products", "shop in [me.scope.shop, 'x']", consts, inF("shop", "s1", "x")},
		{"products", "category == 'beverages'", consts, eq("category", "beverages")},
		{"orders", "grand_total >= 100", consts, op(filter.Ge, "grand_total", int64(100))},
		{"orders", "status_since < now", consts, op(filter.Lt, "status_since", kolkata(t, "2026-11-28 18:00").UTC())},
	} {
		coll := app.Collection(c.coll)
		got, err := e.Filter(coll, c.src, c.consts)
		if err != nil {
			t.Errorf("Filter(%s, %q): %v", c.coll, c.src, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Filter(%s, %q) =\n  %s\nwant\n  %s", c.coll, c.src, show(got), show(c.want))
		}
	}
}

func TestFilterNotSQL(t *testing.T) {
	app := sidhpura(t)
	e := newEnv(t, app)
	consts := Map{"me": map[string]any{}, "now": time.Now(), "input": map[string]any{}}
	for _, c := range []struct{ coll, src string }{
		{"shops", "open_now"},                                    // computed
		{"products", "pack == 'bottle'"},                         // computed
		{"addresses", "area.kind != 'village' || village != ''"}, // a ref read through
		{"products", "mrp == null || mrp >= price"},              // two columns
		{"orders", "shop.open_now"},
		{"orders", "order_items.size() > 0"}, // rows that refer to it
		{"products", "name.startsWith('T')"}, // a function of a column
		{"products", "stock_count + 1 > 5"},
	} {
		_, err := e.Filter(app.Collection(c.coll), c.src, consts)
		if !errors.Is(err, ErrNotSQL) {
			t.Errorf("Filter(%s, %q) = %v, want ErrNotSQL", c.coll, c.src, err)
		}
	}
	// A name that is neither a column nor a constant is an error, not ErrNotSQL.
	if _, err := e.Filter(app.Collection("products"), "stock_cont <= 5", consts); err == nil || errors.Is(err, ErrNotSQL) {
		t.Errorf("an unknown name: %v", err)
	}
	if _, err := e.Filter(app.Collection("products"), "is_active &&", consts); err == nil {
		t.Errorf("a syntax error is not an error")
	}
}

func show(f *filter.Filter) string {
	if f == nil {
		return "nil"
	}
	switch f.Op {
	case filter.And, filter.Or, filter.Not:
		s := f.Op + "("
		for i, a := range f.Args {
			if i > 0 {
				s += ", "
			}
			s += show(a)
		}
		return s + ")"
	case filter.In:
		return f.Field + " in " + fmtAny(f.Values)
	case filter.IsNull:
		return f.Field + " is null"
	case filter.True, filter.False:
		return f.Op
	}
	return f.Field + " " + f.Op + " " + fmtAny(f.Value)
}

func fmtAny(v any) string { return fmt.Sprintf("%T:%v", v, v) }
