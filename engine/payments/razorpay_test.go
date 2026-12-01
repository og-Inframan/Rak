package payments

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeAPI is Razorpay's API as far as the client calls it: each request
// kept, answered by its path.
type fakeAPI struct {
	t    *testing.T
	reqs []string
	body map[string]map[string]any
}

func (f *fakeAPI) server() *httptest.Server {
	f.body = map[string]map[string]any{}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, secret, ok := r.BasicAuth()
		if !ok || id != "rzp_test_abcdef123456" || secret != "s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"BAD_REQUEST_ERROR","description":"Authentication failed"}}`)
			return
		}
		f.reqs = append(f.reqs, r.Method+" "+r.URL.Path)
		var in map[string]any
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			if err := json.Unmarshal(raw, &in); err != nil {
				f.t.Errorf("%s: not JSON: %v", r.URL.Path, err)
			}
			f.body[r.URL.Path] = in
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/orders":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "order_N1", "entity": "order", "amount": in["amount"],
				"currency": in["currency"], "receipt": in["receipt"], "status": "created"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/payments/pay_A":
			_, _ = io.WriteString(w, `{"id":"pay_A","order_id":"order_N1","amount":25100,"currency":"INR","status":"authorized","method":"upi"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/payments/pay_A/capture":
			_, _ = io.WriteString(w, `{"id":"pay_A","order_id":"order_N1","amount":25100,"currency":"INR","status":"captured","captured":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/payments/pay_A/refund":
			_, _ = io.WriteString(w, `{"id":"rfnd_1","entity":"refund","payment_id":"pay_A","amount":25100,"status":"processed"}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"BAD_REQUEST_ERROR","description":"The id provided does not exist","field":"id"}}`)
		}
	}))
}

func newTest(t *testing.T, base string) *Razorpay {
	t.Helper()
	r, err := New(Config{KeyID: "rzp_test_abcdef123456", KeySecret: "s3cret", WebhookSecret: "whsec", BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTheClientCallsRazorpaysAPI(t *testing.T) {
	f := &fakeAPI{t: t}
	srv := f.server()
	defer srv.Close()
	r := newTest(t, srv.URL)
	ctx := context.Background()

	o, err := r.CreateOrder(ctx, OrderRequest{Amount: 25100, Currency: "INR", Receipt: strings.Repeat("r", 50), Notes: map[string]string{"row": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if o.ID != "order_N1" || o.Amount != 25100 {
		t.Fatalf("order: %+v", o)
	}
	sent := f.body["/v1/orders"]
	if sent["amount"] != float64(25100) || sent["currency"] != "INR" || len(sent["receipt"].(string)) != 40 {
		t.Fatalf("the order sent: %v", sent)
	}
	p, err := r.Payment(ctx, "pay_A")
	if err != nil || p.Status != PaymentAuthorized || p.OrderID != "order_N1" {
		t.Fatalf("payment: %+v %v", p, err)
	}
	if p, err = r.Capture(ctx, "pay_A", 25100, "INR"); err != nil || p.Status != PaymentCaptured {
		t.Fatalf("capture: %+v %v", p, err)
	}
	f2, err := r.Refund(ctx, "pay_A", 25100, "row-1", nil)
	if err != nil || f2.ID != "rfnd_1" {
		t.Fatalf("refund: %+v %v", f2, err)
	}
	if got := f.body["/v1/payments/pay_A/refund"]; got["amount"] != float64(25100) || got["speed"] != "normal" {
		t.Fatalf("the refund sent: %v", got)
	}

	_, err = r.Payment(ctx, "pay_none")
	var api *APIError
	if !errors.As(err, &api) || api.Status != 400 || api.Sentence() != "The id provided does not exist." {
		t.Fatalf("a refusal: %v", err)
	}
	wrong, _ := New(Config{KeyID: "rzp_test_abcdef123456", KeySecret: "nope", BaseURL: srv.URL})
	_, err = wrong.Payment(ctx, "pay_A")
	if !errors.As(err, &api) || api.Status != 401 || api.Sentence() != "Razorpay refused the app's keys." {
		t.Fatalf("wrong keys: %v", err)
	}
	if strings.Contains(err.Error(), "nope") {
		t.Fatal("an error names the secret")
	}
}

func TestSignaturesAreRazorpays(t *testing.T) {
	r := newTest(t, "")
	// Razorpay's own: HMAC-SHA256 of "order_id|payment_id" under the key secret.
	sig := Sign([]byte("order_N1|pay_A"), "s3cret")
	if !r.VerifyPayment("order_N1", "pay_A", sig) || !r.VerifyPayment("order_N1", "pay_A", strings.ToUpper(sig)) {
		t.Fatal("a right signature is refused")
	}
	if r.VerifyPayment("order_N1", "pay_B", sig) || r.VerifyPayment("", "", Sign([]byte("|"), "s3cret")) || r.VerifyPayment("order_N1", "pay_A", "") {
		t.Fatal("a wrong signature is taken")
	}
	body := []byte(`{"event":"payment.captured"}`)
	if !r.VerifyWebhook(body, Sign(body, "whsec")) || r.VerifyWebhook(body, Sign(body, "s3cret")) {
		t.Fatal("a webhook's signature")
	}
	noHook, _ := New(Config{KeyID: "rzp_live_abcdef123456", KeySecret: "s3cret"})
	if noHook.VerifyWebhook(body, Sign(body, "")) || noHook.Mode() != ModeLive {
		t.Fatal("no webhook secret takes a webhook")
	}
	// A known vector: HMAC-SHA256("key", "The quick brown fox jumps over the lazy dog").
	if got := Sign([]byte("The quick brown fox jumps over the lazy dog"), "key"); got != "f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8" {
		t.Fatalf("Sign: %s", got)
	}
}

func TestKeysFromTheEnvironment(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if r, err := FromEnv(env(nil)); r != nil || err != nil {
		t.Fatalf("no keys: %v %v", r, err)
	}
	if _, err := FromEnv(env(map[string]string{EnvKeyID: "rzp_test_abcdef123456"})); !errors.Is(err, ErrNoKeys) {
		t.Fatalf("a key id alone: %v", err)
	}
	if _, err := FromEnv(env(map[string]string{EnvKeyID: "key_123", EnvKeySecret: "x"})); err == nil {
		t.Fatal("a key id that is not one")
	}
	r, err := FromEnv(env(map[string]string{EnvKeyID: " rzp_test_abcdef123456 ", EnvKeySecret: "x", EnvWebhookSecret: "w"}))
	if err != nil || r.Mode() != ModeTest || !r.HasWebhookSecret() || r.KeyID() != "rzp_test_abcdef123456" {
		t.Fatalf("keys: %v %v", r, err)
	}
	for in, want := range map[string]string{"rzp_test_abcdef": ModeTest, "rzp_live_ABC123def456": ModeLive, "rzp_prod_abcdef": "", "rzp_test_ab": "", "rzp_test_abc-def": ""} {
		if got := ModeOf(in); got != want {
			t.Errorf("ModeOf(%q) = %q, want %q", in, got, want)
		}
	}
	for rupees, want := range map[float64]int64{251: 25100, 199.99: 19999, 0.1: 10, 10.005: 1001} {
		if got := Paise(rupees); got != want {
			t.Errorf("Paise(%v) = %d, want %d", rupees, got, want)
		}
	}
}

func TestEventsAreRead(t *testing.T) {
	ev, err := ParseEvent([]byte(`{"entity":"event","event":"refund.processed","payload":{"refund":{"entity":{"id":"rfnd_1","payment_id":"pay_A","amount":100}},"payment":{"entity":{"id":"pay_A","order_id":"order_N1"}}}}`))
	if err != nil || ev.Event != "refund.processed" || ev.Refund == nil || ev.Refund.PaymentID != "pay_A" || ev.Payment.OrderID != "order_N1" || ev.Order != nil {
		t.Fatalf("event: %+v %v", ev, err)
	}
	if _, err := ParseEvent([]byte(`{"payload":{}}`)); err == nil {
		t.Fatal("an event with no name")
	}
	if _, err := ParseEvent([]byte(`nope`)); err == nil {
		t.Fatal("a body that is not JSON")
	}
}
