package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/payments"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// fakeGateway is Razorpay as a test keeps it: its orders and payments, the
// signatures under its secrets, and what it was asked.
type fakeGateway struct {
	mu        sync.Mutex
	orders    map[string]payments.Order
	payments  map[string]payments.Payment
	refunds   []string // payment ids refunded
	captures  []string
	n         int
	refundErr error
}

const (
	fakeKeySecret = "key-secret"
	fakeHookKey   = "hook-secret"
)

func newFakeGateway() *fakeGateway {
	return &fakeGateway{orders: map[string]payments.Order{}, payments: map[string]payments.Payment{}}
}

func (g *fakeGateway) Provider() string { return "razorpay" }
func (g *fakeGateway) Mode() string     { return payments.ModeTest }
func (g *fakeGateway) KeyID() string    { return "rzp_test_abcdef123456" }

func (g *fakeGateway) CreateOrder(_ context.Context, in payments.OrderRequest) (payments.Order, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n++
	o := payments.Order{ID: fmt.Sprintf("order_%d", g.n), Amount: in.Amount, Currency: in.Currency, Receipt: in.Receipt, Status: "created"}
	g.orders[o.ID] = o
	return o, nil
}

func (g *fakeGateway) Payment(_ context.Context, id string) (payments.Payment, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, ok := g.payments[id]
	if !ok {
		return payments.Payment{}, &payments.APIError{Status: 400, Code: "BAD_REQUEST_ERROR", Description: "The id provided does not exist"}
	}
	return p, nil
}

func (g *fakeGateway) Capture(_ context.Context, id string, amount int64, currency string) (payments.Payment, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.payments[id]
	p.Status, p.Captured = payments.PaymentCaptured, true
	g.payments[id] = p
	g.captures = append(g.captures, id)
	return p, nil
}

func (g *fakeGateway) Refund(_ context.Context, paymentID string, amount int64, receipt string, _ map[string]string) (payments.Refund, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.refundErr != nil {
		return payments.Refund{}, g.refundErr
	}
	g.refunds = append(g.refunds, paymentID)
	return payments.Refund{ID: "rfnd_" + paymentID, PaymentID: paymentID, Amount: amount, Status: "processed"}, nil
}

func (g *fakeGateway) VerifyPayment(orderID, paymentID, signature string) bool {
	return payments.Signed([]byte(orderID+"|"+paymentID), fakeKeySecret, signature)
}

func (g *fakeGateway) VerifyWebhook(body []byte, signature string) bool {
	return payments.Signed(body, fakeHookKey, signature)
}

// paid is a payment of order of its whole amount, in status, as Checkout
// would hand it back.
func (g *fakeGateway) paid(order, status string) PaymentProof {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n++
	id := fmt.Sprintf("pay_%d", g.n)
	o := g.orders[order]
	g.payments[id] = payments.Payment{ID: id, OrderID: order, Amount: o.Amount, Currency: o.Currency, Status: status, Method: "upi"}
	return PaymentProof{OrderID: order, PaymentID: id, Signature: payments.Sign([]byte(order+"|"+id), fakeKeySecret)}
}

func payHarness(t *testing.T, gw payments.Gateway) *harness {
	t.Helper()
	src, err := os.ReadFile("../testdata/payments.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	app, err := spec.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	// The memory store, or Postgres with ENGINE_TEST_PG=1, where the
	// engine's payments are a table of the app's schema.
	h := &harness{t: t, ctx: context.Background(), now: time.Date(2026, 11, 28, 6, 30, 0, 0, time.UTC)}
	db := flTestDB(t, h.clock)
	if m, ok := db.(*mem.DB); ok {
		h.db = m
	}
	e, err := New(app, db, Options{Staff: []string{"owner@shop.in"}, Clock: h.clock, Payments: gw})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Boot(h.ctx); err != nil {
		t.Fatal(err)
	}
	h.e = e
	return h
}

// order places an order of two of a ₹125.50 product, paid by method.
func (h *harness) order(me Me, method string) Record {
	h.t.Helper()
	owner := h.user("owner@shop.in", "Owner", "")
	var product Record
	if ps := h.list(owner, "products", ListQuery{}); len(ps) > 0 {
		product = ps[0]
	} else {
		product = h.create(owner, "products", Record{"name": "Ghee", "price": 125.5})
	}
	placed, err := h.e.Checkout(h.ctx, me, "orders", Record{"payment_method": method,
		"items": []any{map[string]any{"product": product["id"], "qty": int64(2)}}})
	if err != nil {
		h.t.Fatalf("Checkout: %v", err)
	}
	return h.get(me, "orders", fmt.Sprint(placed["id"]))
}

func (h *harness) kept(orderID string) store.Row {
	h.t.Helper()
	var row store.Row
	if err := h.e.DB.Tx(h.ctx, func(tx store.Tx) error {
		var err error
		row, err = tx.GetBy(h.ctx, PaymentsCollection, "order_id", orderID)
		return err
	}); err != nil {
		h.t.Fatalf("the payment of %s: %v", orderID, err)
	}
	return row
}

func webhook(event string, payload map[string]any) ([]byte, string) {
	body, _ := json.Marshal(map[string]any{"entity": "event", "event": event, "payload": payload})
	return body, payments.Sign(body, fakeHookKey)
}

func TestPaymentsAreOffWithoutKeysOrTheSwitch(t *testing.T) {
	h := payHarness(t, nil)
	if d := h.e.Payments(); d == nil || d.Enabled || d.Reason != "not_connected" || len(d.Collections) != 1 {
		t.Fatalf("no keys: %+v", d)
	}
	ana := h.user("ana@x.in", "Ana", "+919800000001")
	o := h.order(ana, "online")
	_, err := h.e.Pay(h.ctx, ana, "orders", fmt.Sprint(o["id"]))
	refused(t, err, 409, msgPaymentsOff)

	h.e.App.Payments = nil
	h.e.pay = newFakeGateway()
	if d := h.e.Payments(); d.Enabled || d.Reason != "not_declared" {
		t.Fatalf("no switch: %+v", d)
	}
	if s := h.e.Schema(ana); s.Payments == nil || s.Payments.Enabled {
		t.Fatalf("schema: %+v", s.Payments)
	}
	for _, c := range h.e.Schema(h.user("owner@shop.in", "Owner", "")).Collections {
		if c.Name == PaymentsCollection {
			t.Fatal("the engine's payments are in the schema")
		}
	}
}

func TestAnOrderIsPaidOnline(t *testing.T) {
	gw := newFakeGateway()
	h := payHarness(t, gw)
	if d := h.e.Payments(); !d.Enabled || d.Mode != "test" {
		t.Fatalf("payments: %+v", d)
	}
	ana := h.user("ana@x.in", "Ana", "+919800000001")
	o := h.order(ana, "online")
	id := fmt.Sprint(o["id"])
	if o["payment_status"] != "awaiting_payment" {
		t.Fatalf("order: %v", o)
	}

	start, err := h.e.Pay(h.ctx, ana, "orders", id)
	if err != nil {
		t.Fatal(err)
	}
	if start.Amount != 25100 || start.Currency != "INR" || start.KeyID != "rzp_test_abcdef123456" || start.Description != "Order OR-1001" ||
		start.Prefill.Contact != "+919800000001" || start.OrderID == "" {
		t.Fatalf("start: %+v", start)
	}
	again, err := h.e.Pay(h.ctx, ana, "orders", id)
	if err != nil || again.OrderID != start.OrderID {
		t.Fatalf("a second tab pays the same order: %v %+v", err, again)
	}

	// Someone else, and an order paid by cash, pay nothing.
	ben := h.user("ben@x.in", "Ben", "")
	_, err = h.e.Pay(h.ctx, ben, "orders", id)
	refused(t, err, 404, "")
	cash := h.order(ana, "cod")
	_, err = h.e.Pay(h.ctx, ana, "orders", fmt.Sprint(cash["id"]))
	refused(t, err, 409, "Order OR-1002 is cod_due: it is not paid online now.")

	// A forged answer is refused, and changes nothing.
	proof := gw.paid(start.OrderID, payments.PaymentAuthorized)
	bad := proof
	bad.Signature = strings.Repeat("0", 64)
	_, err = h.e.VerifyPayment(h.ctx, ana, "orders", id, bad)
	refused(t, err, 400, msgBadPayment)

	got, err := h.e.VerifyPayment(h.ctx, ana, "orders", id, proof)
	if err != nil {
		t.Fatal(err)
	}
	if got["payment_status"] != "paid" {
		t.Fatalf("verified: %v", got)
	}
	if k := h.kept(start.OrderID); k["status"] != PaymentPaid || k["payment_id"] != proof.PaymentID || k["amount_paise"] != int64(25100) {
		t.Fatalf("kept: %v", k)
	}
	if len(gw.captures) != 1 {
		t.Fatalf("an authorized payment is captured: %v", gw.captures)
	}
	// Told again (a second answer, the webhook after it), nothing moves.
	if _, err := h.e.VerifyPayment(h.ctx, ana, "orders", id, proof); err != nil {
		t.Fatal(err)
	}
	body, sig := webhook("payment.captured", map[string]any{"payment": map[string]any{"entity": map[string]any{
		"id": proof.PaymentID, "order_id": start.OrderID, "amount": 25100, "currency": "INR", "status": "captured"}}})
	if err := h.e.PaymentWebhook(h.ctx, body, sig); err != nil {
		t.Fatal(err)
	}
	if len(gw.captures) != 1 {
		t.Fatalf("captured twice: %v", gw.captures)
	}
	_, err = h.e.Pay(h.ctx, ana, "orders", id)
	refused(t, err, 409, "Order OR-1001 is paid: it is not paid online now.")
}

func TestTheWebhookPaysFailsAndRefunds(t *testing.T) {
	gw := newFakeGateway()
	h := payHarness(t, gw)
	ana := h.user("ana@x.in", "Ana", "")
	owner := h.user("owner@shop.in", "Owner", "")
	o := h.order(ana, "online")
	id := fmt.Sprint(o["id"])
	start, err := h.e.Pay(h.ctx, ana, "orders", id)
	if err != nil {
		t.Fatal(err)
	}

	body, sig := webhook("payment.captured", map[string]any{"payment": map[string]any{"entity": map[string]any{
		"id": "pay_x", "order_id": start.OrderID, "amount": 25100, "status": "captured"}}})
	err = h.e.PaymentWebhook(h.ctx, body, "f00d"+sig[4:])
	refused(t, err, 400, "")
	if err := h.e.PaymentWebhook(h.ctx, []byte(`{"event":"payment.captured","payload":{"payment":{"entity":{"order_id":"order_other"}}}}`),
		payments.Sign([]byte(`{"event":"payment.captured","payload":{"payment":{"entity":{"order_id":"order_other"}}}}`), fakeHookKey)); err != nil {
		t.Fatalf("an order the app did not make is nothing: %v", err)
	}

	failed, fsig := webhook("payment.failed", map[string]any{"payment": map[string]any{"entity": map[string]any{
		"id": "pay_f", "order_id": start.OrderID, "amount": 25100, "status": "failed", "error_description": "Payment declined by bank"}}})
	if err := h.e.PaymentWebhook(h.ctx, failed, fsig); err != nil {
		t.Fatal(err)
	}
	if r := h.get(ana, "orders", id); r["payment_status"] != "payment_failed" {
		t.Fatalf("failed: %v", r)
	}
	if k := h.kept(start.OrderID); k["status"] != PaymentFailed || k["error"] != "Payment declined by bank" {
		t.Fatalf("kept: %v", k)
	}
	// It is paid again, on the same order.
	again, err := h.e.Pay(h.ctx, ana, "orders", id)
	if err != nil || again.OrderID != start.OrderID {
		t.Fatalf("pay again: %v %+v", err, again)
	}
	for i := 0; i < 2; i++ {
		if err := h.e.PaymentWebhook(h.ctx, body, sig); err != nil {
			t.Fatal(err)
		}
	}
	if r := h.get(ana, "orders", id); r["payment_status"] != "paid" {
		t.Fatalf("paid: %v", r)
	}
	// A failure told after it is paid changes nothing.
	if err := h.e.PaymentWebhook(h.ctx, failed, fsig); err != nil {
		t.Fatal(err)
	}
	if r := h.get(ana, "orders", id); r["payment_status"] != "paid" {
		t.Fatalf("a late failure moved it: %v", r)
	}

	// The owner's refund step refunds it with Razorpay first.
	gw.refundErr = &payments.APIError{Status: 400, Code: "BAD_REQUEST_ERROR", Description: "Your account does not have enough balance"}
	_, err = h.e.Transition(h.ctx, owner, "orders", id, "payment_status", "refund", nil)
	refused(t, err, 502, "Razorpay did not take it: Your account does not have enough balance.")
	if r := h.get(owner, "orders", id); r["payment_status"] != "paid" || h.kept(start.OrderID)["status"] != PaymentPaid {
		t.Fatalf("a refund Razorpay refused moved it: %v", r)
	}
	gw.refundErr = nil
	r, err := h.e.Transition(h.ctx, owner, "orders", id, "payment_status", "refund", nil)
	if err != nil {
		t.Fatal(err)
	}
	if r["payment_status"] != "refunded" || len(gw.refunds) != 1 || gw.refunds[0] != "pay_x" {
		t.Fatalf("refunded: %v %v", r, gw.refunds)
	}
	if k := h.kept(start.OrderID); k["status"] != PaymentRefunded || k["refund_id"] != "rfnd_pay_x" {
		t.Fatalf("kept: %v", k)
	}
	// Razorpay's word of it after changes nothing.
	rb, rs := webhook("refund.processed", map[string]any{"refund": map[string]any{"entity": map[string]any{
		"id": "rfnd_pay_x", "payment_id": "pay_x", "amount": 25100, "status": "processed"}}})
	if err := h.e.PaymentWebhook(h.ctx, rb, rs); err != nil {
		t.Fatal(err)
	}

	// A customer cannot refund, and a cash order's refund asks nothing of Razorpay.
	cash := h.order(ana, "cod")
	cid := fmt.Sprint(cash["id"])
	if _, err := h.e.Transition(h.ctx, owner, "orders", cid, "payment_status", "cod_paid", nil); err != nil {
		t.Fatal(err)
	}
	_, err = h.e.Transition(h.ctx, ana, "orders", cid, "payment_status", "refund", nil)
	refused(t, err, 403, "")
	if _, err := h.e.Transition(h.ctx, owner, "orders", cid, "payment_status", "refund", nil); err != nil {
		t.Fatal(err)
	}
	if len(gw.refunds) != 1 {
		t.Fatalf("a cash order was refunded with Razorpay: %v", gw.refunds)
	}
}

func TestARefundFromRazorpaysDashboardMovesTheRow(t *testing.T) {
	gw := newFakeGateway()
	h := payHarness(t, gw)
	ana := h.user("ana@x.in", "Ana", "")
	o := h.order(ana, "online")
	id := fmt.Sprint(o["id"])
	start, err := h.e.Pay(h.ctx, ana, "orders", id)
	if err != nil {
		t.Fatal(err)
	}
	proof := gw.paid(start.OrderID, payments.PaymentCaptured)
	if _, err := h.e.VerifyPayment(h.ctx, ana, "orders", id, proof); err != nil {
		t.Fatal(err)
	}
	rb, rs := webhook("refund.processed", map[string]any{"refund": map[string]any{"entity": map[string]any{
		"id": "rfnd_1", "payment_id": proof.PaymentID, "amount": 25100, "status": "processed"}}})
	if err := h.e.PaymentWebhook(h.ctx, rb, rs); err != nil {
		t.Fatal(err)
	}
	if r := h.get(ana, "orders", id); r["payment_status"] != "refunded" {
		t.Fatalf("refunded elsewhere: %v", r)
	}
	if len(gw.captures) != 0 {
		t.Fatalf("a captured payment was captured: %v", gw.captures)
	}
}

func TestAPaymentOfAnotherAmountIsNotTaken(t *testing.T) {
	gw := newFakeGateway()
	h := payHarness(t, gw)
	ana := h.user("ana@x.in", "Ana", "")
	o := h.order(ana, "online")
	id := fmt.Sprint(o["id"])
	start, err := h.e.Pay(h.ctx, ana, "orders", id)
	if err != nil {
		t.Fatal(err)
	}
	proof := gw.paid(start.OrderID, payments.PaymentCaptured)
	gw.mu.Lock()
	p := gw.payments[proof.PaymentID]
	p.Amount = 100
	gw.payments[proof.PaymentID] = p
	gw.mu.Unlock()
	_, err = h.e.VerifyPayment(h.ctx, ana, "orders", id, proof)
	refused(t, err, 400, msgBadPayment)
	if r := h.get(ana, "orders", id); r["payment_status"] != "awaiting_payment" {
		t.Fatalf("moved: %v", r)
	}
	var rf *Refusal
	if !errors.As(err, &rf) {
		t.Fatal(err)
	}
}
