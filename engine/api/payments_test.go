package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/payments"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store/mem"
)

// razorpayFake is Razorpay's API as Checkout and the engine use it: orders
// made, a payment the test makes as Checkout would, its capture and its
// refund. No call leaves the test.
type razorpayFake struct {
	mu       sync.Mutex
	orders   map[string]int64 // order -> amount
	payments map[string]map[string]any
	calls    []string
}

func (f *razorpayFake) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, secret, _ := r.BasicAuth(); id != "rzp_test_abcdef123456" || secret != "key-secret" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"BAD_REQUEST_ERROR","description":"Authentication failed"}}`)
		return
	}
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/v1/orders":
		id := fmt.Sprintf("order_%d", len(f.orders)+1)
		amount := int64(in["amount"].(float64))
		f.orders[id] = amount
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "amount": amount, "currency": in["currency"], "status": "created"})
	case strings.HasSuffix(r.URL.Path, "/capture"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/payments/"), "/capture")
		f.payments[id]["status"] = "captured"
		_ = json.NewEncoder(w).Encode(f.payments[id])
	case strings.HasSuffix(r.URL.Path, "/refund"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/payments/"), "/refund")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "rfnd_" + id, "payment_id": id, "amount": in["amount"], "status": "processed"})
	case strings.HasPrefix(r.URL.Path, "/v1/payments/"):
		p, ok := f.payments[strings.TrimPrefix(r.URL.Path, "/v1/payments/")]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"BAD_REQUEST_ERROR","description":"The id provided does not exist"}}`)
			return
		}
		_ = json.NewEncoder(w).Encode(p)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// pay is a payment of order the person made in Checkout, and its answer.
func (f *razorpayFake) pay(order string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := fmt.Sprintf("pay_%d", len(f.payments)+1)
	f.payments[id] = map[string]any{"id": id, "order_id": order, "amount": f.orders[order], "currency": "INR", "status": "authorized", "method": "card"}
	return map[string]string{"razorpay_order_id": order, "razorpay_payment_id": id,
		"razorpay_signature": payments.Sign([]byte(order+"|"+id), "key-secret")}
}

func payingEngine(t *testing.T, base string) *core.Engine {
	t.Helper()
	app, err := spec.Load("../testdata/payments.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rz, err := payments.New(payments.Config{KeyID: "rzp_test_abcdef123456", KeySecret: "key-secret", WebhookSecret: "hook-secret", BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: time.Date(2026, 11, 28, 4, 30, 0, 0, time.UTC)}
	db := mem.New()
	db.Clock = clock.now
	e, err := core.New(app, db, core.Options{Staff: []string{"owner@shop.in"}, Clock: clock.now, Log: quiet, Payments: rz})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Boot(context.Background()); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestAnOrderIsPaidOverHTTP(t *testing.T) {
	fake := &razorpayFake{orders: map[string]int64{}, payments: map[string]map[string]any{}}
	rz := httptest.NewServer(http.HandlerFunc(fake.handler))
	defer rz.Close()
	e := payingEngine(t, rz.URL)
	app, err := New(e, Options{TestAuth: true, Payments: true, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	owner := `{"email": "owner@shop.in", "name": "Owner"}`
	ana := `{"email": "ana@x.in", "name": "Ana", "phone": "9800000001"}`

	if a := do(t, app, "GET", "/api/_payments", nil); a.StatusCode != 200 || a.json(t)["enabled"] != true || a.json(t)["mode"] != "test" {
		t.Fatalf("status: %d %s", a.StatusCode, a.body)
	}
	if csp := do(t, app, "GET", "/healthz", nil).Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self' https://checkout.razorpay.com") ||
		!strings.Contains(csp, "frame-src https://api.razorpay.com") {
		t.Fatalf("the pages cannot load Checkout: %s", csp)
	}
	product := do(t, app, "POST", "/api/c/products", map[string]any{"name": "Ghee", "price": 125.5}, "X-Test-User", owner).json(t)
	placed := do(t, app, "POST", "/api/c/orders/checkout", map[string]any{"payment_method": "online",
		"items": []any{map[string]any{"product": product["id"], "qty": 2}}}, "X-Test-User", ana)
	if placed.StatusCode != 201 {
		t.Fatalf("checkout: %d %s", placed.StatusCode, placed.body)
	}
	id := placed.json(t)["id"].(string)

	// The amount is the server's: what a person sends with it is not read.
	start := do(t, app, "POST", "/api/c/orders/"+id+"/pay", map[string]any{"amount": 1}, "X-Test-User", ana)
	if start.StatusCode != 200 {
		t.Fatalf("pay: %d %s", start.StatusCode, start.body)
	}
	s := start.json(t)
	if s["amount"] != float64(25100) || s["key_id"] != "rzp_test_abcdef123456" || s["order_id"] != "order_1" || s["description"] != "Order OR-1001" {
		t.Fatalf("pay: %s", start.body)
	}
	if strings.Contains(string(start.body), "key-secret") {
		t.Fatal("the key secret is answered")
	}

	proof := fake.pay("order_1")
	forged := map[string]string{"razorpay_order_id": "order_1", "razorpay_payment_id": proof["razorpay_payment_id"], "razorpay_signature": strings.Repeat("a", 64)}
	if a := do(t, app, "POST", "/api/c/orders/"+id+"/pay/verify", forged, "X-Test-User", ana); a.StatusCode != 400 {
		t.Fatalf("a forged answer: %d %s", a.StatusCode, a.body)
	}
	v := do(t, app, "POST", "/api/c/orders/"+id+"/pay/verify", proof, "X-Test-User", ana)
	if v.StatusCode != 200 || v.json(t)["payment_status"] != "paid" {
		t.Fatalf("verify: %d %s", v.StatusCode, v.body)
	}

	// Razorpay's webhook of it after changes nothing; a body it did not sign is refused.
	body := []byte(fmt.Sprintf(`{"entity":"event","event":"payment.captured","payload":{"payment":{"entity":{"id":%q,"order_id":"order_1","amount":25100,"status":"captured"}}}}`,
		proof["razorpay_payment_id"]))
	if a := do(t, app, "POST", "/api/payments/razorpay/webhook", body, "X-Razorpay-Signature", payments.Sign(body, "hook-secret")); a.StatusCode != 200 {
		t.Fatalf("webhook: %d %s", a.StatusCode, a.body)
	}
	if a := do(t, app, "POST", "/api/payments/razorpay/webhook", body, "X-Razorpay-Signature", payments.Sign(body, "key-secret")); a.StatusCode != 400 {
		t.Fatalf("a webhook not signed: %d %s", a.StatusCode, a.body)
	}

	// The owner refunds it, as a step.
	r := do(t, app, "POST", "/api/c/orders/"+id+"/flows/payment_status/refund", map[string]any{}, "X-Test-User", owner)
	if r.StatusCode != 200 || r.json(t)["payment_status"] != "refunded" {
		t.Fatalf("refund: %d %s", r.StatusCode, r.body)
	}
	fake.mu.Lock()
	calls := strings.Join(fake.calls, ", ")
	fake.mu.Unlock()
	want := "POST /v1/orders, GET /v1/payments/pay_1, POST /v1/payments/pay_1/capture, POST /v1/payments/pay_1/refund"
	if calls != want {
		t.Fatalf("Razorpay was asked %s, want %s", calls, want)
	}
}

func TestPaymentsAreOffWithoutThem(t *testing.T) {
	e, _ := sidhpura(t)
	app, err := New(e, Options{TestAuth: true, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	if a := do(t, app, "GET", "/api/_payments", nil); a.StatusCode != 200 || a.json(t)["enabled"] != false || a.json(t)["reason"] != "not_declared" {
		t.Fatalf("status: %d %s", a.StatusCode, a.body)
	}
	if a := do(t, app, "POST", "/api/payments/razorpay/webhook", `{"event":"payment.captured"}`); a.StatusCode != 404 {
		t.Fatalf("webhook: %d %s", a.StatusCode, a.body)
	}
	if csp := do(t, app, "GET", "/healthz", nil).Header.Get("Content-Security-Policy"); strings.Contains(csp, "razorpay") {
		t.Fatalf("an app that takes no payment loads Checkout: %s", csp)
	}
}
