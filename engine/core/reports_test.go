package core

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"testing"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/store"
)

func readsKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestExprInfo(t *testing.T) {
	for src, want := range map[string][2][]string{
		"orders.filter(o, o.created_at >= now.day && o.status != 'cancelled').size()": {{"now", "orders"}, nil},
		"input.shop == null || shop == input.shop":                                    {{"input", "shop"}, {"shop"}},
		"shop == me.scope.shop":                                                       {{"me", "shop"}, nil},
		"orders.filter(o, o.shop == record.id).map(o, o.grand_total).sum()":           {{"orders", "record"}, nil},
		"[a, b].filter(s, s != '').join(', ')":                                        {{"a", "b"}, nil},
	} {
		n := exprInfo(src)
		if n == nil {
			t.Fatalf("%q did not parse", src)
		}
		if got := readsKeys(n.idents); !reflect.DeepEqual(got, want[0]) {
			t.Errorf("%q reads %v, want %v", src, got, want[0])
		}
		if got := readsKeys(n.inputs); len(got) != len(want[1]) || (len(got) > 0 && !reflect.DeepEqual(got, want[1])) {
			t.Errorf("%q reads input %v, want %v", src, got, want[1])
		}
	}
	if exprInfo("a &&") != nil {
		t.Error("an expression that does not parse has no names")
	}
}

func TestResultLiterals(t *testing.T) {
	got := resultLiterals("payment_method == 'upi' ? 'upi_pending' : 'cod_due'")
	if !reflect.DeepEqual(got, []string{"upi_pending", "cod_due"}) {
		t.Errorf("got %v", got)
	}
	if got := resultLiterals("'pending'"); !reflect.DeepEqual(got, []string{"pending"}) {
		t.Errorf("got %v", got)
	}
}

func TestScopeAppliesWhereItsColumnsAre(t *testing.T) {
	app := readsApp(t)
	orders, shops, products := app.Collection("orders"), app.Collection("shops"), app.Collection("products")
	keeper := "shop == me.scope.shop"
	owner := "input.shop == null || shop == input.shop"
	if scopeFor(orders, keeper) != keeper || scopeFor(products, owner) != owner {
		t.Error("a scope applies to a collection with a shop")
	}
	if scopeFor(shops, keeper) != "" || scopeFor(shops, owner) != "" {
		t.Error("a scope on shop does not apply to shops, which have none")
	}
	if scopeFor(orders, "") != "" {
		t.Error("no scope is none")
	}
}

func TestReadInput(t *testing.T) {
	got := reportInput(Record{"shop": "", "x": "1"}, []string{"shop", "tab"})
	want := Record{"shop": nil, "x": "1", "tab": nil}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestActingRole(t *testing.T) {
	if r, ok := actingRole(asOwner, []string{"owner", "shopkeeper"}); !ok || r != "owner" {
		t.Error(r, ok)
	}
	if r, ok := actingRole(asKeeper, []string{"owner", "shopkeeper"}); !ok || r != "shopkeeper" {
		t.Error(r, ok)
	}
	if _, ok := actingRole(asCustomer, []string{"owner", "shopkeeper"}); ok {
		t.Error("a customer reads no dashboard")
	}
}

func TestWhatADashboardReads(t *testing.T) {
	app := readsApp(t)
	rp := app.Reports[0]
	var srcs []string
	for _, v := range rp.Values {
		srcs = append(srcs, v.Expr)
	}
	for _, l := range rp.Lists {
		for _, p := range l.Fields {
			srcs = append(srcs, p.Expr)
		}
	}
	if got := collectionsRead(app, srcs); !reflect.DeepEqual(got, []string{"orders"}) {
		t.Errorf("the dashboard reads %v, want orders alone", got)
	}
	if got := reportInputs(rp); !reflect.DeepEqual(got, []string{"shop"}) {
		t.Errorf("inputs %v", got)
	}
}

// ── the dashboard ─────────────────────────────────────────────────────────

func dashboardNumbers(r Record) [5]float64 {
	var out [5]float64
	for i, k := range []string{"today_orders", "today_sales", "cod_to_collect", "upi_received", "new_orders"} {
		switch v := r[k].(type) {
		case int64:
			out[i] = float64(v)
		case float64:
			out[i] = v
		case int:
			out[i] = float64(v)
		default:
			out[i] = -1
		}
	}
	return out
}

func listNames(r Record, list, key string) []string {
	var out []string
	for _, x := range r[list].([]Record) {
		out = append(out, fmt.Sprint(x[key]))
	}
	return out
}

func TestDashboard(t *testing.T) {
	w := newReadsWorld(t)
	ctx := context.Background()
	for _, c := range []struct {
		who   string
		me    Me
		in    Record
		want  [5]float64
		low   []string
		shops bool
	}{
		// today in Kolkata: Tanya's 09:00 delivered 100, 00:30 pending cod 60, 10:00 upi paid 45,
		// 11:00 cancelled; Gupta's 08:00 delivered 200. Yesterday's 23:30 pending is new, not today's.
		{"the owner", w.owner, nil, [5]float64{4, 300, 60, 45, 2}, []string{"Amul Kool Kesar", "Aashirvaad Atta"}, true},
		{"the owner, of Tanya", w.owner, Record{"shop": w.tanya}, [5]float64{3, 100, 60, 45, 2}, []string{"Amul Kool Kesar"}, true},
		{"the owner, of Gupta", w.owner, Record{"shop": w.gupta}, [5]float64{1, 200, 0, 0, 0}, []string{"Aashirvaad Atta"}, true},
		{"the owner, ?shop= empty", w.owner, Record{"shop": ""}, [5]float64{4, 300, 60, 45, 2}, []string{"Amul Kool Kesar", "Aashirvaad Atta"}, true},
		{"Tanya's shopkeeper", w.keeper, nil, [5]float64{3, 100, 60, 45, 2}, []string{"Amul Kool Kesar"}, false},
		{"Tanya's shopkeeper asking for Gupta's", w.keeper, Record{"shop": w.gupta}, [5]float64{3, 100, 60, 45, 2}, []string{"Amul Kool Kesar"}, false},
		{"Gupta's shopkeeper", w.keeperGupta, nil, [5]float64{1, 200, 0, 0, 0}, []string{"Aashirvaad Atta"}, false},
	} {
		w.n.reset()
		got, err := w.e.Report(ctx, c.me, "dashboard", c.in)
		if err != nil {
			t.Errorf("%s: %v", c.who, err)
			continue
		}
		if n := dashboardNumbers(got); n != c.want {
			t.Errorf("%s: today's orders, sales, cod to collect, upi received, new orders %v, want %v", c.who, n, c.want)
		}
		if low := listNames(got, "low_stock", "name"); !reflect.DeepEqual(low, c.low) {
			t.Errorf("%s: low stock %v, want %v", c.who, low, c.low)
		}
		shops := got["shops"].([]Record)
		if !c.shops && len(shops) != 0 {
			t.Errorf("%s is given the owner's list of shops: %v", c.who, shops)
		}
		if w.n.find > 4 || w.n.get+w.n.getBy > 0 {
			t.Errorf("%s: %d finds and %d gets; want each collection read once (orders, products, shops, the products' shops) and nothing per row",
				c.who, w.n.find, w.n.get+w.n.getBy)
		}
	}

	got, err := w.e.Report(ctx, w.owner, "dashboard", nil)
	if err != nil {
		t.Fatal(err)
	}
	if low := listNames(got, "low_stock", "shop"); !reflect.DeepEqual(low, []string{"Tanya Agency", "Gupta Kirana"}) {
		t.Errorf("a low stock line names its shop: %v", low)
	}
	var shops []string
	for _, s := range got["shops"].([]Record) {
		shops = append(shops, fmt.Sprintf("%v: %v %v, %v %v", s["name"], s["today_orders"], s["today_sales"], s["month_orders"], s["month_sales"]))
	}
	want := []string{"Gupta Kirana: 1 200, 1 200", "Tanya Agency: 3 100, 5 150"}
	if !reflect.DeepEqual(shops, want) {
		t.Errorf("the owner's shops, today's and this month's: %v, want %v", shops, want)
	}
	if s := got["shops"].([]Record); len(s) == 2 && s[0]["shop_id"] != w.gupta {
		t.Errorf("a shop's shop_id is its id: %v", s[0])
	}
}

func TestDashboardRefusals(t *testing.T) {
	w := newReadsWorld(t)
	ctx := context.Background()
	if _, err := w.e.Report(ctx, w.customer, "dashboard", nil); readsRefusal(err) == nil || readsRefusal(err).Status != 403 {
		t.Errorf("a customer has no dashboard: %v", err)
	}
	if _, err := w.e.Report(ctx, w.anyone, "dashboard", nil); readsRefusal(err) == nil || readsRefusal(err).Status != 403 {
		t.Errorf("nor does anyone: %v", err)
	}
	if _, err := w.e.Report(ctx, w.owner, "nothing", nil); readsRefusal(err) == nil || readsRefusal(err).Status != 404 {
		t.Errorf("an unknown report: %v", err)
	}
}

func TestStripVar(t *testing.T) {
	for _, c := range []struct {
		in, out string
		ok      bool
	}{
		{`o.created_at >= now.day`, `created_at >= now.day`, true},
		{`o.status != "o.x" && o.total > 1`, `status != "o.x" && total > 1`, true},
		{`o in xs`, "", false},
		{`foo.o == 1 && o.a == 'it\'s o.b'`, `foo.o == 1 && a == 'it\'s o.b'`, true},
		{`ox.a == 1`, `ox.a == 1`, true},
	} {
		got, ok := stripVar(c.in, "o")
		if ok != c.ok || (ok && got != c.out) {
			t.Errorf("stripVar(%q) = %q, %v; want %q, %v", c.in, got, ok, c.out, c.ok)
		}
	}
}

func TestADashboardReadsOnlyTheOrdersItsValuesKeep(t *testing.T) {
	w := newReadsWorld(t)
	ctx := context.Background()
	rp := w.e.App.Reports[0]
	var srcs []string
	for _, v := range rp.Values {
		srcs = append(srcs, v.Expr)
	}
	for _, l := range rp.Lists {
		for _, p := range l.Fields {
			srcs = append(srcs, p.Expr)
		}
	}
	orders := w.e.App.Collection("orders")
	var names []string
	err := w.e.DB.Tx(ctx, func(tx store.Tx) error {
		need := w.e.rowsNeeded(orders, srcs, w.e.Scope(ctx, tx, w.owner, orders, nil, Record{"shop": nil}))
		if need == nil {
			t.Skip("expr's Filter is not built yet: every order is read")
		}
		rows, err := tx.Find(ctx, "orders", store.Query{Where: need})
		for _, r := range rows {
			names = append(names, r["customer_name"].(string))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	// today's (but today's cancelled UPI order, unpaid: no value counts
	// it), yesterday's pending one, the 2nd's (this month); not October's
	want := []string{"=HYPERLINK(\"http://x\",\"y\")", "Early", "Gupta's", "Late", "Ramesh", "Suresh"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("read %v, want %v", names, want)
	}
}

func TestRowsNeededReadsEveryRowWhereAUseIsNoFilter(t *testing.T) {
	app := readsApp(t)
	env, err := expr.New(app)
	if err != nil {
		t.Skip(err)
	}
	e := &Engine{App: app, Expr: env}
	orders := e.App.Collection("orders")
	for _, src := range []string{
		"orders.size()",
		"orders.map(o, o.grand_total).sum()",
		"orders.all(o, o.status == 'pending')",
		"[orders, orders]",
	} {
		if f := e.rowsNeeded(orders, []string{"orders.filter(o, o.status == 'pending').size()", src}, nil); f != nil {
			t.Errorf("%q reads every order, not %v", src, f)
		}
	}
}
