package api

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// sidhpura is Sidhpura's app booted on store/mem behind the server, at
// 10:00 in Kasganj (the shops are open).
func sidhpura(t *testing.T) (*core.Engine, *fakeClock) {
	t.Helper()
	app, err := spec.Load("../testdata/sidhpura.app.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	clock := &fakeClock{t: time.Date(2026, 11, 28, 4, 30, 0, 0, time.UTC)}
	db := mem.New()
	db.Clock = clock.now
	e, err := core.New(app, db, core.Options{Staff: []string{"owner@test.in"}, Clock: clock.now, Log: quiet})
	skipNotBuilt(t, "core.New", err)
	if err != nil {
		t.Fatalf("core.New: %v", err)
	}
	err = e.Boot(context.Background())
	skipNotBuilt(t, "Boot", err)
	if err != nil {
		t.Fatalf("Boot: %v", err)
	}
	return e, clock
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { c.t = c.t.Add(time.Millisecond); return c.t }

// skipNotBuilt skips a test whose part of core is not built yet.
func skipNotBuilt(t *testing.T, what string, err error) {
	t.Helper()
	var r *core.Refusal
	if errors.As(err, &r) && r.Code == "not_built" {
		t.Skipf("%s is not built yet", what)
	}
}

// skipIfNotBuilt skips once a route answers 501.
func skipIfNotBuilt(t *testing.T, a answer) {
	t.Helper()
	if a.StatusCode == 501 {
		t.Skipf("%s %s is not built yet", a.Request.Method, a.Request.URL.Path)
	}
}

func TestSidhpuraOverTheEngine(t *testing.T) {
	e, _ := sidhpura(t)
	app, err := New(e, Options{TestAuth: true, TestTimers: true, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	owner := `{"email": "owner@test.in", "name": "Owner", "phone": "9000000001"}`
	keeper := `{"email": "keeper@test.in", "name": "Tanya Keeper", "phone": "9876543210"}`
	asha := `{"email": "asha@test.in", "name": "Asha", "phone": "9123456789"}`

	var thumsUp, tanya string
	if err := e.DB.Tx(context.Background(), func(tx store.Tx) error {
		row, err := tx.GetBy(context.Background(), "products", "name", "Thums Up")
		if err != nil {
			return err
		}
		thumsUp, _ = row["id"].(string)
		row, err = tx.GetBy(context.Background(), "shops", "slug", "tanya-agency")
		tanya, _ = row["id"].(string)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Lists filter through expr.Filter, built after the rest of expr.
	_, probe := e.Expr.Filter(e.App.Collection("products"), "is_active", expr.Map{})
	if errors.Is(probe, expr.ErrNotBuilt) {
		t.Log("expr.Filter is not built yet: the lists are not tried")
	} else {
		// Anyone reads the active products.
		a := do(t, app, "GET", "/api/c/products?limit=200", nil)
		want(t, a, 200)
		items := a.json(t)["items"].([]any)
		if len(items) != 12 {
			t.Fatalf("%d products, want Tanya Agency's 12", len(items))
		}
		for _, it := range items {
			p := it.(map[string]any)
			if p["name"] == "Thums Up" && (p["id"] != thumsUp || p["price"] != float64(40) || p["pack"] != "bottle") {
				t.Fatalf("Thums Up is %v", p)
			}
		}
		// The list reads its field by type: a whole number.
		a = do(t, app, "GET", "/api/c/products?stock_count=48", nil)
		want(t, a, 200)
		if n := len(a.json(t)["items"].([]any)); n != 1 {
			t.Fatalf("?stock_count=48 is %d products", n)
		}
	}

	// Who is who.
	me := do(t, app, "GET", "/api/me", nil, TestUserHeader, owner).json(t)
	if roles := me["roles"].([]any); len(roles) == 0 || roles[0] != "owner" || me["staff"] != true {
		t.Fatalf("the owner's roles %v", me)
	}
	me = do(t, app, "GET", "/api/me", nil, TestUserHeader, asha).json(t)
	if roles := me["roles"].([]any); roles[0] != "customer" || me["profile"] == "" || me["staff"] != false {
		t.Fatalf("a customer's me %v", me)
	}

	// The owner makes Tanya's shopkeeper; signed in, she is one.
	a := do(t, app, "POST", "/api/c/shopkeepers", map[string]any{"shop": tanya, "name": "Tanya Keeper", "phone": "9876543210", "email": "keeper@test.in"},
		TestUserHeader, owner)
	want(t, a, 201)
	me = do(t, app, "GET", "/api/me", nil, TestUserHeader, keeper).json(t)
	if roles := me["roles"].([]any); roles[0] != "shopkeeper" || me["scope"].(map[string]any)["shop"] == nil || me["staff"] != true {
		t.Fatalf("the shopkeeper's me %v", me)
	}
	// A customer may not, in the app.yaml's words.
	a = do(t, app, "POST", "/api/c/shopkeepers", map[string]any{"name": "x"}, TestUserHeader, asha)
	if a.StatusCode != 403 && a.StatusCode != 404 {
		t.Fatalf("a customer made a shopkeeper: %d %s", a.StatusCode, a.body)
	}
	if got := a.json(t); got["error"] == "" || got["code"] == "" {
		t.Fatalf("a refusal %v", got)
	}

	// A refusal names its field.
	a = do(t, app, "PATCH", "/api/c/products/"+thumsUp, map[string]any{"price": 0}, TestUserHeader, keeper)
	want(t, a, 400)
	if got := a.json(t); got["field"] != "price" || got["error"] != "Enter a price above ₹0." {
		t.Fatalf("a bad price: %v", got)
	}
	want(t, do(t, app, "POST", "/api/c/products/"+thumsUp+"/actions/adjust_stock", map[string]any{"delta": -8}, TestUserHeader, keeper), 200)
	if got := do(t, app, "GET", "/api/c/products/"+thumsUp, nil).json(t); got["stock_count"] != float64(40) {
		t.Fatalf("stock after the action: %v", got["stock_count"])
	}

	// Asha orders for pickup; the shop confirms it.
	a = do(t, app, "POST", "/api/c/orders/checkout", map[string]any{
		"shop": "tanya-agency", "customer_name": "Asha", "customer_phone": "9123456789",
		"fulfilment": "pickup", "payment_method": "cod",
		"items": []any{map[string]any{"product": thumsUp, "qty": 2}},
	}, TestUserHeader, asha)
	skipIfNotBuilt(t, a)
	want(t, a, 201)
	order := a.json(t)
	if order["order_code"] != "AD-1001" {
		t.Fatalf("the order %v", order)
	}
	a = do(t, app, "POST", "/api/c/orders/AD-1001/flows/status/confirm", nil, TestUserHeader, keeper)
	want(t, a, 200)
	if got := a.json(t); got["status"] != "confirmed" {
		t.Fatalf("confirmed: %v", got)
	}
	// Each row says what the person may do to it now: a confirmed pickup
	// order is packed or cancelled by its shop, and its customer may do
	// nothing more; anyone's rows say nothing.
	can, _ := json.Marshal(do(t, app, "GET", "/api/c/orders/AD-1001", nil, TestUserHeader, keeper).json(t)["_can"])
	if string(can) != `{"actions":["bill_sent"],"delete":false,"transitions":["status.pack","status.cancel"],"update":false}` {
		t.Fatalf("the shop's _can of a confirmed order: %s", can)
	}
	can, _ = json.Marshal(do(t, app, "GET", "/api/c/orders/AD-1001", nil, TestUserHeader, asha).json(t)["_can"])
	if string(can) != `{"actions":[],"delete":false,"transitions":[],"update":false}` {
		t.Fatalf("the customer's _can of their confirmed cash order: %s", can)
	}
	if _, ok := do(t, app, "GET", "/api/c/products/"+thumsUp, nil).json(t)["_can"]; ok {
		t.Fatal("anyone's product carries a _can")
	}
	// Her order is hers by its code; a stranger's is not there.
	want(t, do(t, app, "GET", "/api/c/orders/AD-1001", nil, TestUserHeader, asha), 200)
	want(t, do(t, app, "GET", "/api/c/orders/AD-1001", nil, TestUserHeader, `{"email": "ravi@test.in", "name": "Ravi"}`), 404)

	// The timers run as at a later time.
	a = do(t, app, "POST", "/api/_timers", map[string]any{"advance_minutes": 31})
	skipIfNotBuilt(t, a)
	want(t, a, 200)
}
