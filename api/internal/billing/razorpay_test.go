package billing_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/billing"
	"github.com/og-inframan/rak/api/internal/web"
)

var _ web.Payments = (*billing.Razorpay)(nil)

const (
	keyID         = "rzp_test_abc123"
	keySecret     = "KEYSECRET-do-not-leak"
	webhookSecret = "WEBHOOKSECRET-do-not-leak"
)

func sign(secret, message string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

// gateway is a stand-in for Razorpay's Orders API, which keeps what it was
// sent and answers what answer says.
type gateway struct {
	mu     sync.Mutex
	got    []*http.Request
	bodies []string
	answer func(w http.ResponseWriter, r *http.Request)
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	g.got = append(g.got, r)
	g.bodies = append(g.bodies, string(b))
	answer := g.answer
	g.mu.Unlock()
	if answer != nil {
		answer(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"id":"order_NbX9","entity":"order","amount":58882,"currency":"INR","status":"created"}`)
}

func newGateway(t *testing.T) (*gateway, *billing.Razorpay) {
	t.Helper()
	g := &gateway{}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	rp := billing.NewRazorpay(keyID, keySecret, webhookSecret)
	rp.BaseURL = srv.URL
	return g, rp
}

func TestAnOrderIsMadeAsRazorpaysAPISays(t *testing.T) {
	g, rp := newGateway(t)
	id, err := rp.CreateOrder(context.Background(), 58882, "rak_0123456789abcdef", map[string]string{"user": "u1", "product": "go_live_month"})
	if err != nil || id != "order_NbX9" {
		t.Fatalf("order %q %v", id, err)
	}
	if len(g.got) != 1 {
		t.Fatalf("%d requests", len(g.got))
	}
	r := g.got[0]
	if r.Method != http.MethodPost || r.URL.Path != "/v1/orders" {
		t.Fatalf("%s %s", r.Method, r.URL.Path)
	}
	user, pass, ok := r.BasicAuth()
	if !ok || user != keyID || pass != keySecret {
		t.Fatalf("basic auth %q %q %v", user, pass, ok)
	}
	if ct := r.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type %q", ct)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(g.bodies[0]), &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"amount": float64(58882), "currency": "INR", "receipt": "rak_0123456789abcdef",
		"notes": map[string]any{"user": "u1", "product": "go_live_month"}}
	if len(body) != len(want) {
		t.Fatalf("body %v", body)
	}
	for k, v := range want {
		if got, _ := json.Marshal(body[k]); string(got) != mustJSON(v) {
			t.Fatalf("body's %s %s, want %s", k, got, mustJSON(v))
		}
	}
	if rp.KeyID() != keyID {
		t.Fatalf("key id %q", rp.KeyID())
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAnOrderWithoutNotesSendsNone(t *testing.T) {
	g, rp := newGateway(t)
	if _, err := rp.CreateOrder(context.Background(), 100, "", nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(g.bodies[0], "notes") || strings.Contains(g.bodies[0], "receipt") {
		t.Fatalf("body %s", g.bodies[0])
	}
}

func TestARefusedOrderSaysWhyAndNeverTheSecret(t *testing.T) {
	g, rp := newGateway(t)
	g.answer = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		// A gateway that repeats the secret it was sent: the error must not.
		_, _ = io.WriteString(w, `{"error":{"code":"BAD_REQUEST_ERROR","description":"Authentication failed for `+keySecret+` and `+webhookSecret+`"}}`)
	}
	_, err := rp.CreateOrder(context.Background(), 100, "r", nil)
	if err == nil {
		t.Fatal("a refused order made one")
	}
	msg := err.Error()
	if !strings.Contains(msg, "401") || !strings.Contains(msg, "BAD_REQUEST_ERROR") || !strings.Contains(msg, "Authentication failed") {
		t.Fatalf("error %q", msg)
	}
	if strings.Contains(msg, keySecret) || strings.Contains(msg, webhookSecret) {
		t.Fatalf("the error carries a secret: %q", msg)
	}

	g.answer = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "<html>bad gateway</html>")
	}
	if _, err := rp.CreateOrder(context.Background(), 100, "r", nil); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("a 502 %v", err)
	}

	for _, answer := range []string{`not json`, `{"entity":"order"}`} {
		answer := answer
		g.answer = func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, answer) }
		if _, err := rp.CreateOrder(context.Background(), 100, "r", nil); err == nil {
			t.Fatalf("an answer %q made an order", answer)
		}
	}
}

func TestAnOrderRazorpayWouldRefuseIsNotSent(t *testing.T) {
	g, rp := newGateway(t)
	ctx := context.Background()
	tooMany := map[string]string{}
	for i := 0; i < billing.MaxNotes+1; i++ {
		tooMany[string(rune('a'+i))] = "x"
	}
	for name, call := range map[string]func() error{
		"no amount":         func() error { _, err := rp.CreateOrder(ctx, 0, "r", nil); return err },
		"a negative amount": func() error { _, err := rp.CreateOrder(ctx, -5, "r", nil); return err },
		"a long receipt":    func() error { _, err := rp.CreateOrder(ctx, 100, strings.Repeat("r", 41), nil); return err },
		"too many notes":    func() error { _, err := rp.CreateOrder(ctx, 100, "r", tooMany); return err },
		"a long note": func() error {
			_, err := rp.CreateOrder(ctx, 100, "r", map[string]string{"k": strings.Repeat("v", 257)})
			return err
		},
		"no key": func() error {
			_, err := billing.NewRazorpay("", keySecret, webhookSecret).CreateOrder(ctx, 100, "r", nil)
			return err
		},
		"no secret": func() error {
			_, err := billing.NewRazorpay(keyID, "", webhookSecret).CreateOrder(ctx, 100, "r", nil)
			return err
		},
	} {
		if err := call(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if len(g.got) != 0 {
		t.Fatalf("%d orders sent", len(g.got))
	}
	if _, err := rp.CreateOrder(ctx, 100, strings.Repeat("r", 40), nil); err != nil {
		t.Fatalf("a receipt of 40: %v", err)
	}
}

func TestAnOrderIsBoundedInTime(t *testing.T) {
	g, rp := newGateway(t)
	if rp.Client == nil || rp.Client.Timeout <= 0 {
		t.Fatal("the client has no timeout")
	}
	release := make(chan struct{})
	g.answer = func(w http.ResponseWriter, r *http.Request) { <-release }
	defer close(release)
	rp.Client.Timeout = 50 * time.Millisecond
	start := time.Now()
	_, err := rp.CreateOrder(context.Background(), 100, "r", nil)
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("a gateway that does not answer: %v after %s", err, time.Since(start))
	}
	if strings.Contains(err.Error(), keySecret) {
		t.Fatalf("the error carries the secret: %q", err)
	}
}

func TestAnOrderStopsWithItsContext(t *testing.T) {
	g, rp := newGateway(t)
	release := make(chan struct{})
	g.answer = func(w http.ResponseWriter, r *http.Request) { <-release }
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := rp.CreateOrder(ctx, 100, "r", nil); err == nil {
		t.Fatal("an order past its context")
	}
}

func TestThePaymentSignatureIsRazorpays(t *testing.T) {
	rp := billing.NewRazorpay(keyID, keySecret, webhookSecret)
	good := sign(keySecret, "order_A|pay_B")
	if !rp.VerifyPayment("order_A", "pay_B", good) {
		t.Fatal("the checkout's signature refused")
	}
	if !rp.VerifyPayment("order_A", "pay_B", strings.ToUpper(good)) {
		t.Fatal("the signature in capitals refused")
	}
	for name, c := range map[string][3]string{
		"another order":      {"order_X", "pay_B", good},
		"another payment":    {"order_A", "pay_X", good},
		"the ids swapped":    {"pay_B", "order_A", sign(keySecret, "order_A|pay_B")},
		"no separator":       {"order_A", "pay_B", sign(keySecret, "order_Apay_B")},
		"the webhook secret": {"order_A", "pay_B", sign(webhookSecret, "order_A|pay_B")},
		"no signature":       {"order_A", "pay_B", ""},
		"not hex":            {"order_A", "pay_B", "zz" + good[2:]},
		"short":              {"order_A", "pay_B", good[:62]},
		"no order":           {"", "pay_B", sign(keySecret, "|pay_B")},
		"no payment":         {"order_A", "", sign(keySecret, "order_A|")},
	} {
		if rp.VerifyPayment(c[0], c[1], c[2]) {
			t.Errorf("%s: passed", name)
		}
	}
	if billing.NewRazorpay(keyID, "", webhookSecret).VerifyPayment("order_A", "pay_B", sign("", "order_A|pay_B")) {
		t.Fatal("no key secret verified a signature")
	}
}

// The arithmetic, pinned to values worked out apart from this code, with
// Python's hmac.new(secret, message, hashlib.sha256).hexdigest().
func TestTheSignaturesAreHexHMACSHA256(t *testing.T) {
	rp := billing.NewRazorpay(keyID, "secret", "whsecret")
	if !rp.VerifyPayment("order_1", "pay_1", "52115a0d3400de9e86aade1f1b6eba9e8974604f4e267a9e9a16633a4c8dd2cb") {
		t.Fatal("the payment's vector refused")
	}
	if !rp.VerifyWebhook([]byte(`{"event":"order.paid"}`), "0183a034feb7a6a2d79fff9e056fde403cccdd0542815d16e06c0fb2e09d98d6") {
		t.Fatal("the webhook's vector refused")
	}
}

func TestTheWebhookSignatureIsOverTheRawBody(t *testing.T) {
	rp := billing.NewRazorpay(keyID, keySecret, webhookSecret)
	body := []byte(`{"entity":"event","event":"payment.captured","payload":{"payment":{"entity":{"id":"pay_1","order_id":"order_1"}}}}`)
	good := sign(webhookSecret, string(body))
	if !rp.VerifyWebhook(body, good) {
		t.Fatal("the webhook's signature refused")
	}
	reformatted := []byte(strings.ReplaceAll(string(body), ":", ": "))
	for name, c := range map[string]struct {
		body []byte
		sig  string
	}{
		"the same JSON reformatted": {reformatted, good},
		"another body":              {[]byte(`{}`), good},
		"the key secret":            {body, sign(keySecret, string(body))},
		"no signature":              {body, ""},
		"not hex":                   {body, "not-a-signature"},
	} {
		if rp.VerifyWebhook(c.body, c.sig) {
			t.Errorf("%s: passed", name)
		}
	}
	if billing.NewRazorpay(keyID, keySecret, "").VerifyWebhook(body, sign("", string(body))) {
		t.Fatal("no webhook secret verified a signature")
	}
}
