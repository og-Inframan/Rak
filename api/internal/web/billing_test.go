package web

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/billing"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// The billing routes run on storefake: the Postgres side of Billing is track
// A's, and refuses until it is written. Each test here passes on Postgres
// too once it is, given the store the rig makes.

const testWebhookSecret = "whsec_test"

func hmacHex(secret string, message []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(message)
	return hex.EncodeToString(mac.Sum(nil))
}

// fakePayments is a gateway that keeps the orders it was asked for. The
// checkout's signature is "paid:" + order + "|" + payment; a webhook's is the
// hex HMAC-SHA256 of its body under testWebhookSecret.
type fakePayments struct {
	mu     sync.Mutex
	n      int
	err    error
	orders []fakeOrder
}

type fakeOrder struct {
	id      string
	amount  int64
	receipt string
	notes   map[string]string
}

func (f *fakePayments) KeyID() string { return "rzp_test_fake" }

func (f *fakePayments) CreateOrder(_ context.Context, amount int64, receipt string, notes map[string]string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	f.n++
	id := fmt.Sprintf("order_FAKE%d", f.n)
	f.orders = append(f.orders, fakeOrder{id, amount, receipt, notes})
	return id, nil
}

func (f *fakePayments) VerifyPayment(orderID, paymentID, signature string) bool {
	return signature == "paid:"+orderID+"|"+paymentID
}

func (f *fakePayments) VerifyWebhook(body []byte, signature string) bool {
	return signature != "" && hmac.Equal([]byte(signature), []byte(hmacHex(testWebhookSecret, body)))
}

func (f *fakePayments) order(id string) fakeOrder {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.orders {
		if o.id == id {
			return o
		}
	}
	return fakeOrder{}
}

// clock is a time a test moves.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

type billingOptions struct {
	payments Payments // nil: payments not ready
	admins   []string
	wrap     func(store.Store) store.Store
	logs     io.Writer
}

// newBillingRig is the web API on storefake with the gateway given.
func newBillingRig(t *testing.T, o billingOptions) (*rig, *storefake.Store, *clock) {
	t.Helper()
	clk := &clock{t: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)}
	fake := storefake.New(clk.now)
	var st store.Store = fake
	if o.wrap != nil {
		st = o.wrap(fake)
	}
	au := auth.New(auth.Config{PublicURL: "https://rak.example", DevLogin: true}, st)
	cfg := Config{Payments: o.payments, AdminEmails: o.admins, Now: clk.now}
	if o.logs != nil {
		cfg.Logger = slog.New(slog.NewJSONHandler(o.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	h := New(cfg, st, &fakePlanner{}, au)
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	return &rig{t: t, store: st, srv: srv}, fake, clk
}

type checkoutAnswer struct {
	OrderID     string `json:"order_id"`
	KeyID       string `json:"key_id"`
	AmountPaise int64  `json:"amount_paise"`
	Currency    string `json:"currency"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Prefill     struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	} `json:"prefill"`
}

func (c *customer) checkout(product plans.ProductID) checkoutAnswer {
	c.rig.t.Helper()
	var out checkoutAnswer
	if status := c.do("POST", "/api/billing/checkout", map[string]string{"product": string(product)}, &out); status != 200 {
		c.rig.t.Fatalf("checkout of %s answered %d", product, status)
	}
	return out
}

// verifiedAccount is what RAK's GET /api/account says, as verify answers it.
type verifiedAccount struct {
	Plan      plans.Plan `json:"plan"`
	PlanUntil *time.Time `json:"plan_until"`
	Shape     string     `json:"shape"`
	Period    struct {
		StartsAt     time.Time `json:"starts_at"`
		EndsAt       time.Time `json:"ends_at"`
		Granted      float64   `json:"granted"`
		Spent        float64   `json:"spent"`
		Balance      float64   `json:"balance"`
		BalanceWords string    `json:"balance_words"`
	} `json:"period"`
	Recent []struct {
		At        time.Time `json:"at"`
		Credits   float64   `json:"credits"`
		Note      string    `json:"note"`
		ProjectID string    `json:"project_id"`
	} `json:"recent"`
	Apps struct {
		Count int `json:"count"`
		Max   int `json:"max"`
	} `json:"apps"`
	Projects int `json:"projects"`
	Payments []struct {
		Product     plans.ProductID     `json:"product"`
		AmountPaise int64               `json:"amount_paise"`
		Status      store.PaymentStatus `json:"status"`
		CreatedAt   time.Time           `json:"created_at"`
	} `json:"payments"`
	PaymentsReady bool `json:"payments_ready"`
	Admin         bool `json:"admin"`
}

func (c *customer) verify(orderID, paymentID, signature string) (int, verifiedAccount, string) {
	c.rig.t.Helper()
	resp := c.request("POST", "/api/billing/verify", map[string]string{
		"order_id": orderID, "payment_id": paymentID, "signature": signature}, true)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out struct {
		Account verifiedAccount `json:"account"`
		Code    string          `json:"code"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		c.rig.t.Fatalf("verify answered %d: %s", resp.StatusCode, raw)
	}
	return resp.StatusCode, out.Account, out.Code
}

// webhook posts body as Razorpay does: no session, no X-RAK, its signature
// in X-Razorpay-Signature.
func (r *rig) webhook(body, signature string) (int, map[string]string) {
	r.t.Helper()
	req, _ := http.NewRequest("POST", r.srv.URL+"/api/billing/webhook", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if signature != "" {
		req.Header.Set("X-Razorpay-Signature", signature)
	}
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]string
	if err := json.Unmarshal(raw, &out); err != nil {
		r.t.Fatalf("the webhook answered %d: %s", resp.StatusCode, raw)
	}
	return resp.StatusCode, out
}

// signed is a webhook's body and its signature.
func signed(body string) (string, string) { return body, hmacHex(testWebhookSecret, []byte(body)) }

// razorpayEvent is a webhook body as Razorpay sends one
// (razorpay.com/docs/webhooks/payments, .../orders).
func razorpayEvent(event, orderID, paymentID string, amount int64) string {
	status := map[string]string{"payment.captured": "captured", "order.paid": "captured", "payment.failed": "failed"}[event]
	payment := map[string]any{"entity": map[string]any{
		"id": paymentID, "entity": "payment", "amount": amount, "currency": "INR", "status": status,
		"order_id": orderID, "method": "upi", "captured": status == "captured",
	}}
	payload := map[string]any{"payment": payment}
	contains := []string{"payment"}
	if event == "order.paid" {
		payload["order"] = map[string]any{"entity": map[string]any{
			"id": orderID, "entity": "order", "amount": amount, "amount_paid": amount, "status": "paid"}}
		contains = append(contains, "order")
	}
	b, _ := json.Marshal(map[string]any{"entity": "event", "account_id": "acc_TEST", "event": event,
		"contains": contains, "payload": payload, "created_at": 1767200000})
	return string(b)
}

func TestEveryBillingRouteWaitsForPayments(t *testing.T) {
	r, _, _ := newBillingRig(t, billingOptions{})
	c := r.customer("waits@example.com")
	for _, route := range []struct {
		path string
		body any
	}{
		{"/api/billing/checkout", map[string]string{"product": "pro_month"}},
		{"/api/billing/verify", map[string]string{"order_id": "o", "payment_id": "p", "signature": "s"}},
	} {
		if status, code := c.refused("POST", route.path, route.body); status != 503 || code != "payments_not_ready" {
			t.Errorf("%s: %d %s", route.path, status, code)
		}
	}
	body, sig := signed(razorpayEvent("payment.captured", "order_1", "pay_1", 58882))
	if status, out := r.webhook(body, sig); status != 503 || out["code"] != "payments_not_ready" {
		t.Fatalf("the webhook: %d %v", status, out)
	}
}

func TestACheckoutMakesTheOrderWithItsGSTAndKeepsIt(t *testing.T) {
	pay := &fakePayments{}
	r, fake, _ := newBillingRig(t, billingOptions{payments: pay})
	c := r.customer("rosa@example.com")
	ctx := context.Background()
	receipts := map[string]bool{}
	for _, product := range plans.Products() {
		out := c.checkout(product.ID)
		want := plans.WithGST(product.PricePaise)
		if out.AmountPaise != want || out.Currency != "INR" || out.Name != "RAK" || out.Description != product.Name ||
			out.KeyID != "rzp_test_fake" || out.Prefill.Email != "rosa@example.com" || out.Prefill.Name != "Someone" {
			t.Fatalf("%s's checkout %+v", product.ID, out)
		}
		o := pay.order(out.OrderID)
		if o.id == "" || o.amount != want {
			t.Fatalf("%s's order at the gateway %+v", product.ID, o)
		}
		if len(o.receipt) == 0 || len(o.receipt) > billing.MaxReceipt || receipts[o.receipt] {
			t.Fatalf("%s's receipt %q", product.ID, o.receipt)
		}
		receipts[o.receipt] = true
		if o.notes["rak_user"] != c.user.ID || o.notes["rak_product"] != string(product.ID) {
			t.Fatalf("%s's notes %v", product.ID, o.notes)
		}
		p, err := fake.PaymentByOrder(ctx, out.OrderID)
		if err != nil {
			t.Fatal(err)
		}
		if p.UserID != c.user.ID || p.Product != product.ID || p.AmountPaise != want ||
			p.GSTPaise != plans.GSTOf(product.PricePaise) || p.Status != store.PaymentCreated {
			t.Fatalf("%s's payment kept %+v", product.ID, p)
		}
	}
	// ₹499 is ₹588.82 with its 18% GST.
	if out := c.checkout(plans.GoLiveMonth); out.AmountPaise != 58882 {
		t.Fatalf("Go Live's month %d paise", out.AmountPaise)
	}
	// Nothing is given by a checkout alone.
	if a, _ := fake.Account(ctx, c.user.ID, time.Now()); a.Plan != plans.Free {
		t.Fatalf("an order alone gave %s", a.Plan)
	}
}

func TestACheckoutIsRefusedWhatItCannotSell(t *testing.T) {
	pay := &fakePayments{}
	r, fake, _ := newBillingRig(t, billingOptions{payments: pay})
	c := r.customer("refused@example.com")
	if status, code := c.refused("POST", "/api/billing/checkout", map[string]string{"product": "gold"}); status != 400 || code != "no_such_product" {
		t.Fatalf("an unknown product: %d %s", status, code)
	}
	if status, code := c.refused("POST", "/api/billing/checkout", map[string]string{}); status != 400 || code != "no_such_product" {
		t.Fatalf("no product: %d %s", status, code)
	}
	resp := c.request("POST", "/api/billing/checkout", nil, true)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("no body: %d", resp.StatusCode)
	}
	// Signed out, and without X-RAK.
	anon := &customer{rig: r, client: r.srv.Client()}
	if status, code := anon.refused("POST", "/api/billing/checkout", map[string]string{"product": "pro_month"}); status != 401 || code != "unauthenticated" {
		t.Fatalf("signed out: %d %s", status, code)
	}
	resp = c.request("POST", "/api/billing/checkout", map[string]string{"product": "pro_month"}, false)
	var e apiError
	_ = json.NewDecoder(resp.Body).Decode(&e)
	resp.Body.Close()
	if resp.StatusCode != 403 || e.Code != "csrf" {
		t.Fatalf("without X-RAK: %d %+v", resp.StatusCode, e)
	}
	if len(pay.orders) != 0 {
		t.Fatalf("%d orders made", len(pay.orders))
	}

	// A gateway that makes no order keeps nothing.
	pay.err = errors.New("billing: Razorpay could not be reached")
	if status, code := c.refused("POST", "/api/billing/checkout", map[string]string{"product": "pro_month"}); status != 502 || code != "gateway_unavailable" {
		t.Fatalf("the gateway down: %d %s", status, code)
	}
	if ps, _ := fake.PaymentsOf(context.Background(), c.user.ID); len(ps) != 0 {
		t.Fatalf("payments kept %+v", ps)
	}
}

func TestVerifyGivesThePaidProductOnce(t *testing.T) {
	pay := &fakePayments{}
	r, fake, clk := newBillingRig(t, billingOptions{payments: pay, admins: []string{"ROSA@example.com"}})
	rosa, eve := r.customer("rosa@example.com"), r.customer("eve@example.com")
	ctx := context.Background()
	rosa.project("bakery")
	order := rosa.checkout(plans.GoLiveMonth).OrderID

	if status, _, code := rosa.verify(order, "pay_1", "forged"); status != 400 || code != "bad_signature" {
		t.Fatalf("a bad signature: %d %s", status, code)
	}
	if status, _, code := eve.verify(order, "pay_1", "paid:"+order+"|pay_1"); status != 404 || code != "not_found" {
		t.Fatalf("another customer's order: %d %s", status, code)
	}
	if status, _, code := rosa.verify("order_NOPE", "pay_1", "paid:order_NOPE|pay_1"); status != 404 || code != "not_found" {
		t.Fatalf("an unknown order: %d %s", status, code)
	}
	for _, body := range []map[string]string{
		{"payment_id": "pay_1", "signature": "s"}, {"order_id": order, "signature": "s"}, {"order_id": order, "payment_id": "pay_1"},
	} {
		if status, code := rosa.refused("POST", "/api/billing/verify", body); status != 400 || code != "invalid_request" {
			t.Fatalf("%v: %d %s", body, status, code)
		}
	}
	if p, _ := fake.PaymentByOrder(ctx, order); p.Status != store.PaymentCreated {
		t.Fatalf("refused verifies marked %s", p.Status)
	}

	status, acct, _ := rosa.verify(order, "pay_1", "paid:"+order+"|pay_1")
	if status != 200 {
		t.Fatalf("verify %d", status)
	}
	until := clk.now().Add(30 * 24 * time.Hour)
	if acct.Plan.ID != plans.GoLive || acct.PlanUntil == nil || !acct.PlanUntil.Equal(until) || acct.Shape != "lite/always_on" {
		t.Fatalf("the account %+v", acct)
	}
	if acct.Period.Granted != 30 || acct.Period.Spent != 0 || acct.Period.Balance != 30 || acct.Period.BalanceWords != "30.0" ||
		!acct.Period.StartsAt.Equal(clk.now()) {
		t.Fatalf("the period %+v", acct.Period)
	}
	if acct.Apps.Count != 1 || acct.Apps.Max != 1 || !acct.PaymentsReady || !acct.Admin || acct.Recent == nil {
		t.Fatalf("the account %+v", acct)
	}
	if len(acct.Payments) != 1 || acct.Payments[0].Status != store.PaymentPaid || acct.Payments[0].Product != plans.GoLiveMonth ||
		acct.Payments[0].AmountPaise != 58882 {
		t.Fatalf("the payments %+v", acct.Payments)
	}
	if p, _ := fake.PaymentByOrder(ctx, order); p.Status != store.PaymentPaid || p.PaymentID != "pay_1" {
		t.Fatalf("the payment %+v", p)
	}

	// The checkout's answer again, and the gateway's webhook after it, give
	// nothing again.
	clk.mu.Lock()
	clk.t = clk.t.Add(time.Hour)
	clk.mu.Unlock()
	if status, again, _ := rosa.verify(order, "pay_1", "paid:"+order+"|pay_1"); status != 200 || !again.PlanUntil.Equal(until) {
		t.Fatalf("verified twice: %d %+v", status, again.PlanUntil)
	}
	body, sig := signed(razorpayEvent("payment.captured", order, "pay_1", 58882))
	if status, out := r.webhook(body, sig); status != 200 || out["status"] != "ok" {
		t.Fatalf("the webhook after: %d %v", status, out)
	}
	if a, _ := fake.Account(ctx, rosa.user.ID, clk.now()); !a.PlanUntil.Equal(until) {
		t.Fatalf("given twice: until %v", a.PlanUntil)
	}
	// A customer who is no admin reads so.
	eveOrder := eve.checkout(plans.ProMonth).OrderID
	if status, a, _ := eve.verify(eveOrder, "pay_e", "paid:"+eveOrder+"|pay_e"); status != 200 || a.Admin || a.Plan.ID != plans.Pro {
		t.Fatalf("eve's verify: %d %+v", status, a)
	}
}

func TestTheWebhookIsCheckedByItsSignature(t *testing.T) {
	pay := &fakePayments{}
	r, fake, _ := newBillingRig(t, billingOptions{payments: pay})
	c := r.customer("hook@example.com")
	ctx := context.Background()
	order := c.checkout(plans.ProMonth).OrderID
	body := razorpayEvent("payment.captured", order, "pay_9", plans.WithGST(1760_00))
	good := hmacHex(testWebhookSecret, []byte(body))
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, []byte(body), "", "  ")

	for name, req := range map[string][2]string{
		"no signature":              {body, ""},
		"a forged signature":        {body, hmacHex("another secret", []byte(body))},
		"the same JSON reformatted": {pretty.String(), good},
		"another body":              {razorpayEvent("payment.captured", order, "pay_other", 1), good},
	} {
		if status, out := r.webhook(req[0], req[1]); status != 400 || out["code"] != "bad_signature" {
			t.Errorf("%s: %d %v", name, status, out)
		}
	}
	if p, _ := fake.PaymentByOrder(ctx, order); p.Status != store.PaymentCreated {
		t.Fatalf("an unsigned webhook marked %s", p.Status)
	}

	// Razorpay's: no session and no X-RAK, and withCSRF lets it through.
	if status, out := r.webhook(body, good); status != 200 || out["status"] != "ok" {
		t.Fatalf("the webhook: %d %v", status, out)
	}
	p, _ := fake.PaymentByOrder(ctx, order)
	if p.Status != store.PaymentPaid || p.PaymentID != "pay_9" {
		t.Fatalf("the payment %+v", p)
	}
	if a, _ := fake.Account(ctx, c.user.ID, time.Date(2026, 11, 26, 11, 0, 0, 0, time.UTC)); a.Plan != plans.Pro {
		t.Fatalf("the plan %s", a.Plan)
	}

	// A body larger than RAK reads.
	huge := `{"event":"payment.captured","pad":"` + strings.Repeat("x", maxWebhookBody) + `"}`
	if status, out := r.webhook(huge, hmacHex(testWebhookSecret, []byte(huge))); status != 413 {
		t.Fatalf("a huge body: %d %v", status, out)
	}
	// Signed, but not JSON.
	if status, out := r.webhook("not json", hmacHex(testWebhookSecret, []byte("not json"))); status != 400 || out["code"] != "invalid_request" {
		t.Fatalf("not JSON: %d %v", status, out)
	}
}

func TestTheWebhooksEvents(t *testing.T) {
	pay := &fakePayments{}
	r, fake, clk := newBillingRig(t, billingOptions{payments: pay})
	c := r.customer("events@example.com")
	ctx := context.Background()
	amount := plans.WithGST(4999_00)
	statusOf := func(order string) store.PaymentStatus {
		p, err := fake.PaymentByOrder(ctx, order)
		if err != nil {
			t.Fatal(err)
		}
		return p.Status
	}

	// order.paid marks its payment paid.
	year := c.checkout(plans.GoLiveYear).OrderID
	if status, out := r.webhook(signed(razorpayEvent("order.paid", year, "pay_y", amount))); status != 200 || out["status"] != "ok" {
		t.Fatalf("order.paid: %d %v", status, out)
	}
	if p, _ := fake.PaymentByOrder(ctx, year); p.Status != store.PaymentPaid || p.PaymentID != "pay_y" {
		t.Fatalf("order.paid's payment %+v", p)
	}
	a, _ := fake.Account(ctx, c.user.ID, clk.now())
	if a.Plan != plans.GoLive || !a.PlanUntil.Equal(clk.now().Add(12*30*24*time.Hour)) {
		t.Fatalf("a year of Go Live: %+v", a)
	}
	// Sent again, it gives nothing again.
	if status, _ := r.webhook(signed(razorpayEvent("order.paid", year, "pay_y", amount))); status != 200 {
		t.Fatalf("order.paid again: %d", status)
	}
	if again, _ := fake.Account(ctx, c.user.ID, clk.now()); !again.PlanUntil.Equal(*a.PlanUntil) {
		t.Fatalf("given twice: %v", again.PlanUntil)
	}

	// payment.failed marks it failed; a later payment of the order is still
	// its payment.
	month := c.checkout(plans.ProMonth).OrderID
	if status, out := r.webhook(signed(razorpayEvent("payment.failed", month, "pay_f", plans.WithGST(1760_00)))); status != 200 || out["status"] != "ok" {
		t.Fatalf("payment.failed: %d %v", status, out)
	}
	if s := statusOf(month); s != store.PaymentFailed {
		t.Fatalf("after payment.failed: %s", s)
	}
	if status, _ := r.webhook(signed(razorpayEvent("payment.captured", month, "pay_g", plans.WithGST(1760_00)))); status != 200 {
		t.Fatalf("payment.captured after a failure: %d", status)
	}
	if s := statusOf(month); s != store.PaymentPaid {
		t.Fatalf("after its capture: %s", s)
	}
	// A failure of a paid order changes nothing.
	if status, _ := r.webhook(signed(razorpayEvent("payment.failed", month, "pay_h", 1))); status != 200 {
		t.Fatalf("a late failure: %d", status)
	}
	if s := statusOf(month); s != store.PaymentPaid {
		t.Fatalf("after a late failure: %s", s)
	}

	// An event RAK does not read, and an order it does not know: 200, so
	// Razorpay does not send them again, and nothing changes.
	done := c.checkout(plans.DoneForYou).OrderID
	for _, ev := range []string{"payment.authorized", "refund.created", "order.notification.delivered"} {
		if status, out := r.webhook(signed(razorpayEvent(ev, done, "pay_d", plans.WithGST(4999_00)))); status != 200 || out["status"] != "ignored" {
			t.Errorf("%s: %d %v", ev, status, out)
		}
	}
	for _, ev := range []string{"payment.captured", "order.paid", "payment.failed"} {
		if status, out := r.webhook(signed(razorpayEvent(ev, "order_ELSEWHERE", "pay_x", 100))); status != 200 || out["status"] != "unknown_order" {
			t.Errorf("%s of an unknown order: %d %v", ev, status, out)
		}
	}
	// A payment of no order (a payment link's) is passed over.
	if status, out := r.webhook(signed(`{"event":"payment.captured","payload":{"payment":{"entity":{"id":"pay_link"}}}}`)); status != 200 || out["status"] != "ignored" {
		t.Errorf("a payment of no order: %d %v", status, out)
	}
	// A payment of less than its order gives nothing.
	if status, out := r.webhook(signed(razorpayEvent("payment.captured", done, "pay_d", 100))); status != 200 || out["status"] != "short" {
		t.Errorf("a short payment: %d %v", status, out)
	}
	if s := statusOf(done); s != store.PaymentCreated {
		t.Fatalf("an ignored or short payment marked %s", s)
	}
}

// paidFails is a store whose MarkPaymentPaid fails, as a database that is
// down does.
type paidFails struct{ store.Store }

func (paidFails) MarkPaymentPaid(context.Context, string, string, time.Time) (store.Payment, store.Account, bool, error) {
	return store.Payment{}, store.Account{}, false, errors.New("the database is down")
}

func TestAWebhookRAKCouldNotKeepIsSentAgain(t *testing.T) {
	pay := &fakePayments{}
	r, fake, _ := newBillingRig(t, billingOptions{payments: pay, wrap: func(st store.Store) store.Store { return paidFails{st} }})
	c := r.customer("down@example.com")
	order := c.checkout(plans.ProMonth).OrderID
	// 500 is what Razorpay retries.
	if status, out := r.webhook(signed(razorpayEvent("payment.captured", order, "pay_1", plans.WithGST(1760_00)))); status != 500 || out["code"] != "internal" {
		t.Fatalf("the store down: %d %v", status, out)
	}
	if status, _, code := c.verify(order, "pay_1", "paid:"+order+"|pay_1"); status != 500 || code != "internal" {
		t.Fatalf("verify with the store down: %d %s", status, code)
	}
	if p, _ := fake.PaymentByOrder(context.Background(), order); p.Status != store.PaymentCreated {
		t.Fatalf("marked %s", p.Status)
	}
}

// TestRazorpaysClientThroughTheRoutes is the real client against a stand-in
// for Razorpay's Orders API, with signatures made as Razorpay makes them.
func TestRazorpaysClientThroughTheRoutes(t *testing.T) {
	const keyID, keySecret = "rzp_test_e2e", "e2e-key-secret"
	var mu sync.Mutex
	var bodies []map[string]any
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		if r.URL.Path != "/v1/orders" || user != keyID || pass != keySecret {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"BAD_REQUEST_ERROR","description":"Authentication failed"}}`)
			return
		}
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		bodies = append(bodies, b)
		id := fmt.Sprintf("order_E2E%d", len(bodies))
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"id":%q,"entity":"order","amount":%v,"currency":"INR","status":"created"}`, id, b["amount"])
	}))
	defer gw.Close()
	rp := billing.NewRazorpay(keyID, keySecret, testWebhookSecret)
	rp.BaseURL = gw.URL

	r, fake, _ := newBillingRig(t, billingOptions{payments: rp})
	c := r.customer("e2e@example.com")
	ctx := context.Background()

	out := c.checkout(plans.ProMonth)
	if out.KeyID != keyID || out.AmountPaise != 207680 || out.OrderID != "order_E2E1" {
		t.Fatalf("checkout %+v", out)
	}
	if bodies[0]["currency"] != "INR" || bodies[0]["amount"] != float64(207680) {
		t.Fatalf("the order sent %v", bodies[0])
	}
	sig := hmacHex(keySecret, []byte(out.OrderID+"|pay_E2E"))
	if status, _, code := c.verify(out.OrderID, "pay_E2E", hmacHex(testWebhookSecret, []byte(out.OrderID+"|pay_E2E"))); status != 400 || code != "bad_signature" {
		t.Fatalf("signed with the webhook secret: %d %s", status, code)
	}
	status, acct, _ := c.verify(out.OrderID, "pay_E2E", sig)
	if status != 200 || acct.Plan.ID != plans.Pro || acct.Shape != "haiku/always_on" || acct.Period.Granted != 100 || acct.Apps.Max != 3 {
		t.Fatalf("verify %d %+v", status, acct)
	}

	second := c.checkout(plans.DoneForYou)
	body := razorpayEvent("order.paid", second.OrderID, "pay_E2E2", second.AmountPaise)
	if status, out := r.webhook(body, hmacHex(keySecret, []byte(body))); status != 400 {
		t.Fatalf("a webhook signed with the key secret: %d %v", status, out)
	}
	if status, out := r.webhook(body, hmacHex(testWebhookSecret, []byte(body))); status != 200 || out["status"] != "ok" {
		t.Fatalf("the webhook: %d %v", status, out)
	}
	if p, _ := fake.PaymentByOrder(ctx, second.OrderID); p.Status != store.PaymentPaid {
		t.Fatalf("Done for you %s", p.Status)
	}
}

// syncBuffer is a log the server writes to from its handlers' goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// TestNoSecretSignatureOrBodyIsLogged runs every way through the routes, the
// refused ones too, and reads what RAK logged.
func TestNoSecretSignatureOrBodyIsLogged(t *testing.T) {
	const keySecret = "KEY-SECRET-never-logged"
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pass, _ := r.BasicAuth(); pass != keySecret {
			w.WriteHeader(http.StatusUnauthorized)
			// A gateway that repeats what it was sent.
			_, _ = io.WriteString(w, `{"error":{"code":"BAD_REQUEST_ERROR","description":"bad key `+pass+`"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"order_LOG1"}`)
	}))
	defer gw.Close()
	logs := &syncBuffer{}
	rp := billing.NewRazorpay("rzp_test_log", keySecret, testWebhookSecret)
	rp.BaseURL = gw.URL
	r, _, _ := newBillingRig(t, billingOptions{payments: rp, logs: logs})
	c := r.customer("logs@example.com")

	order := c.checkout(plans.ProMonth).OrderID
	good := hmacHex(keySecret, []byte(order+"|pay_LOG"))
	forged := hmacHex("forged", []byte(order+"|pay_LOG"))
	c.verify(order, "pay_LOG", forged)
	c.verify(order, "pay_LOG", good)
	body := razorpayEvent("payment.captured", order, "pay_LOG", plans.WithGST(1760_00))
	bodySig := hmacHex(testWebhookSecret, []byte(body))
	r.webhook(body, bodySig)
	r.webhook(body, forged)
	r.webhook(razorpayEvent("payment.failed", "order_UNKNOWN", "pay_U", 1), hmacHex(testWebhookSecret, []byte(razorpayEvent("payment.failed", "order_UNKNOWN", "pay_U", 1))))
	r.webhook(signed(razorpayEvent("refund.created", order, "pay_LOG", 1)))
	// A gateway that refuses the key, and says it back.
	bad := billing.NewRazorpay("rzp_test_log", "WRONG-SECRET-never-logged", testWebhookSecret)
	bad.BaseURL = gw.URL
	r2, _, _ := newBillingRig(t, billingOptions{payments: bad, logs: logs})
	if status, code := r2.customer("logs2@example.com").refused("POST", "/api/billing/checkout", map[string]string{"product": "pro_month"}); status != 502 || code != "gateway_unavailable" {
		t.Fatalf("a refused key: %d %s", status, code)
	}

	got := logs.String()
	if !strings.Contains(got, "a payment was confirmed") || !strings.Contains(got, "refused the order") {
		t.Fatalf("the logs say nothing of what happened:\n%s", got)
	}
	for _, never := range []string{keySecret, "WRONG-SECRET-never-logged", testWebhookSecret, good, forged, bodySig, `"payload"`, "acc_TEST"} {
		if strings.Contains(got, never) {
			t.Errorf("the logs carry %q:\n%s", never, got)
		}
	}
}
