package api

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/core"
)

// Online payments over HTTP (core/payments.go): how the app takes payment
// online, a row's payment started and Checkout's answer taken, and
// Razorpay's webhook, which names no person and is checked by its
// signature alone.
//
//	GET  /api/_payments                     how the app takes payment online
//	POST /api/c/:coll/:id/pay               Razorpay's order for the row, and what Checkout is opened with
//	POST /api/c/:coll/:id/pay/verify        Checkout's answer: the row, paid
//	POST /api/payments/razorpay/webhook     Razorpay's events (X-Razorpay-Signature)

// payer is a backend that takes payment online: the engine. A backend that
// is not answers that the app takes none.
type payer interface {
	Payments() *core.PaymentsDoc
	Pay(ctx context.Context, me core.Me, coll, idOrKey string) (core.PaymentStart, error)
	VerifyPayment(ctx context.Context, me core.Me, coll, idOrKey string, proof core.PaymentProof) (core.Record, error)
	PaymentWebhook(ctx context.Context, body []byte, signature string) error
}

func (b engineBackend) Payments() *core.PaymentsDoc { return b.e.Payments() }
func (b engineBackend) Pay(ctx context.Context, me core.Me, coll, idOrKey string) (core.PaymentStart, error) {
	return b.e.Pay(ctx, me, coll, idOrKey)
}
func (b engineBackend) VerifyPayment(ctx context.Context, me core.Me, coll, idOrKey string, proof core.PaymentProof) (core.Record, error) {
	return b.e.VerifyPayment(ctx, me, coll, idOrKey, proof)
}
func (b engineBackend) PaymentWebhook(ctx context.Context, body []byte, signature string) error {
	return b.e.PaymentWebhook(ctx, body, signature)
}

// paymentsRoutes are the payments' routes, before /api/*'s 404.
func (s *server) paymentsRoutes(app *fiber.App) {
	app.Get("/api/_payments", s.with(s.payments))
	app.Post("/api/c/:coll/:id/pay", s.with(s.pay))
	app.Post("/api/c/:coll/:id/pay/verify", s.with(s.verifyPayment))
	app.Post("/api/payments/razorpay/webhook", s.paymentWebhook)
}

func payerOf(e backend) payer {
	p, _ := e.(payer)
	return p
}

func paymentsOff() error {
	return core.Refuse(fiber.StatusConflict, core.CodePaymentsOff, "Online payment is not set up for this app yet.")
}

// GET /api/_payments
func (s *server) payments(c fiber.Ctx, _ context.Context, e backend, _ core.Me) error {
	var doc *core.PaymentsDoc
	if p := payerOf(e); p != nil {
		doc = p.Payments()
	}
	if doc == nil {
		doc = &core.PaymentsDoc{Reason: "not_declared", Collections: []core.PayDoc{}}
	}
	return s.json(c, fiber.StatusOK, doc)
}

// POST /api/c/:coll/:id/pay
func (s *server) pay(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	p := payerOf(e)
	if p == nil {
		return paymentsOff()
	}
	start, err := p.Pay(ctx, me, param(c, "coll"), param(c, "id"))
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, start)
}

// POST /api/c/:coll/:id/pay/verify: {razorpay_order_id, razorpay_payment_id, razorpay_signature}
func (s *server) verifyPayment(c fiber.Ctx, ctx context.Context, e backend, me core.Me) error {
	p := payerOf(e)
	if p == nil {
		return paymentsOff()
	}
	in, err := readBody(c)
	if err != nil {
		return err
	}
	str := func(k string) string {
		v, _ := in[k].(string)
		return v
	}
	proof := core.PaymentProof{OrderID: str("razorpay_order_id"), PaymentID: str("razorpay_payment_id"), Signature: str("razorpay_signature")}
	if proof.OrderID == "" || proof.PaymentID == "" || proof.Signature == "" {
		return invalid("Send Checkout's answer: razorpay_order_id, razorpay_payment_id and razorpay_signature.")
	}
	rec, err := p.VerifyPayment(ctx, me, param(c, "coll"), param(c, "id"), proof)
	if err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, rec)
}

// POST /api/payments/razorpay/webhook: the body as it came, its signature
// the header's. Answered 200 once kept (or where it changes nothing), so
// Razorpay sends it again only where it was not.
func (s *server) paymentWebhook(c fiber.Ctx) error {
	e := s.engine()
	if e == nil {
		return starting()
	}
	p := payerOf(e)
	if p == nil {
		return paymentsOff()
	}
	ctx, cancel := context.WithTimeout(c.Context(), requestTimeout)
	defer cancel()
	if err := p.PaymentWebhook(ctx, c.Body(), c.Get("X-Razorpay-Signature")); err != nil {
		return err
	}
	return s.json(c, fiber.StatusOK, fiber.Map{"ok": true})
}
