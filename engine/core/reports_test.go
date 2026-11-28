package core

import (
	"reflect"
	"sort"
	"testing"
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
