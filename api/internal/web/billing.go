package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Payments is the payment gateway (docs/plans/plans-and-credits.md,
// Payments): internal/billing's Razorpay client is the real one.
type Payments interface {
	// KeyID is the public key the browser's checkout is opened with.
	KeyID() string
	// CreateOrder makes an order of amountPaise (GST included); receipt is
	// RAK's own reference, notes are shown in the gateway's dashboard.
	CreateOrder(ctx context.Context, amountPaise int64, receipt string, notes map[string]string) (orderID string, err error)
	// VerifyPayment checks the signature the browser's checkout returned.
	VerifyPayment(orderID, paymentID, signature string) bool
	// VerifyWebhook checks a webhook's signature over its raw body.
	VerifyWebhook(body []byte, signature string) bool
}

// billingRoutes is the checkout and the gateway's webhook (track E of
// docs/plans/plans-and-credits.md):
//
//   - POST /api/billing/checkout {"product"} makes the gateway's order for the
//     product with its GST, keeps it, and answers what the browser's checkout
//     is opened with;
//   - POST /api/billing/verify {"order_id","payment_id","signature"} checks
//     what the checkout returned and gives the product;
//   - POST /api/billing/webhook is the gateway's own word that an order was
//     paid or a payment failed, checked by its signature over the raw body.
//
// Without Config.Payments each answers 503 payments_not_ready.
func (s *Server) billingRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.Handle("POST /api/billing/checkout", user(http.HandlerFunc(s.handleBillingCheckout)))
	m.Handle("POST /api/billing/verify", user(http.HandlerFunc(s.handleBillingVerify)))
	m.HandleFunc("POST "+webhookPath, s.handleBillingWebhook)
}

// webhookPath is the gateway's webhook, which carries no X-RAK header: its
// signature is what it is checked by.
const webhookPath = "/api/billing/webhook"

// withCSRF is auth.CSRF for every route but the gateway's webhook.
func (s *Server) withCSRF(h http.Handler) http.Handler {
	guarded := auth.CSRF(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == webhookPath {
			h.ServeHTTP(w, r)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

// webhookSignatureHeader is where Razorpay puts a webhook's signature.
const webhookSignatureHeader = "X-Razorpay-Signature"

// maxWebhookBody is the most of a webhook's body that is read: Razorpay's are
// a few kilobytes.
const maxWebhookBody = 1 << 20

// payments is the gateway, or, with none, 503 payments_not_ready answered.
func (s *Server) payments(w http.ResponseWriter) (Payments, bool) {
	if s.cfg.Payments == nil {
		writeError(w, http.StatusServiceUnavailable, "payments_not_ready",
			"RAK cannot take payments yet. Write to us and we will upgrade you.")
		return nil, false
	}
	return s.cfg.Payments, true
}

func (s *Server) handleBillingCheckout(w http.ResponseWriter, r *http.Request) {
	pay, ok := s.payments(w)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	var body struct {
		Product plans.ProductID `json:"product"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	product, ok := plans.ProductOf(body.Product)
	if !ok {
		writeError(w, http.StatusBadRequest, "no_such_product", "RAK sells no such product.")
		return
	}
	amount, gst := plans.WithGST(product.PricePaise), plans.GSTOf(product.PricePaise)
	receipt, err := billingReceipt()
	if err != nil {
		s.failed(w, "a receipt could not be made", err)
		return
	}
	orderID, err := pay.CreateOrder(r.Context(), amount, receipt,
		map[string]string{"rak_user": u.ID, "rak_product": string(product.ID)})
	if err != nil {
		s.log.Error("the payment gateway made no order", "user", u.ID, "product", product.ID, "error", err.Error())
		writeError(w, http.StatusBadGateway, "gateway_unavailable",
			"The payment gateway did not answer. Try again in a moment.")
		return
	}
	if _, err := s.store.CreatePayment(r.Context(), store.Payment{
		UserID: u.ID, Product: product.ID, AmountPaise: amount, GSTPaise: gst, OrderID: orderID,
	}); err != nil {
		s.failed(w, "an order could not be kept", err)
		return
	}
	s.log.Info("an order was made", "user", u.ID, "product", product.ID, "order", orderID, "amount_paise", amount)
	writeJSON(w, http.StatusOK, map[string]any{
		"order_id": orderID, "key_id": pay.KeyID(), "amount_paise": amount, "currency": "INR",
		"name": "RAK", "description": product.Name,
		"prefill": map[string]string{"email": u.Email, "name": u.Name},
	})
}

// billingReceipt is RAK's own reference for an order: "rak_" and 24 random
// hex digits, within the 40 characters Razorpay takes.
func billingReceipt() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "rak_" + hex.EncodeToString(b[:]), nil
}

func (s *Server) handleBillingVerify(w http.ResponseWriter, r *http.Request) {
	pay, ok := s.payments(w)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	var body struct {
		OrderID   string `json:"order_id"`
		PaymentID string `json:"payment_id"`
		Signature string `json:"signature"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.OrderID == "" || body.PaymentID == "" || body.Signature == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the order_id, payment_id and signature the checkout returned.")
		return
	}
	// The order is the customer's own, or there is no such order: a
	// customer learns nothing of another's.
	p, err := s.store.PaymentByOrder(r.Context(), body.OrderID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && p.UserID != u.ID) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such order.")
		return
	}
	if err != nil {
		s.failed(w, "an order could not be read", err)
		return
	}
	if !pay.VerifyPayment(body.OrderID, body.PaymentID, body.Signature) {
		s.log.Warn("a payment's signature did not verify", "user", u.ID, "order", body.OrderID)
		writeError(w, http.StatusBadRequest, "bad_signature", "The payment could not be confirmed. If you were charged, write to us.")
		return
	}
	paid, _, made, err := s.store.MarkPaymentPaid(r.Context(), body.OrderID, body.PaymentID, s.cfg.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such order.")
		return
	}
	if err != nil {
		s.failed(w, "a payment could not be marked paid", err)
		return
	}
	if made {
		s.log.Info("a payment was confirmed by the checkout", "user", u.ID, "order", paid.OrderID, "product", paid.Product)
	}
	acct, err := s.billingAccountJSON(r.Context(), u)
	if err != nil {
		s.failed(w, "an account could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": acct})
}

// billingWebhook is what RAK reads of a Razorpay webhook: the event, and the
// payment it is about (razorpay.com/docs/webhooks/payments, .../orders).
type billingWebhook struct {
	Event   string `json:"event"`
	Payload struct {
		Payment struct {
			Entity struct {
				ID      string `json:"id"`
				OrderID string `json:"order_id"`
				Amount  int64  `json:"amount"`
			} `json:"entity"`
		} `json:"payment"`
		Order struct {
			Entity struct {
				ID string `json:"id"`
			} `json:"entity"`
		} `json:"order"`
	} `json:"payload"`
}

// handleBillingWebhook is Razorpay's webhook. Its signature over the raw body
// is checked before anything of it is read. payment.captured and order.paid
// mark the order's payment paid, payment.failed marks it failed; any other
// event, and an order RAK does not know, is answered 200 and passed over, so
// the gateway does not send it again. A failure of RAK's own is 500, which
// the gateway retries; marking paid twice gives nothing twice.
func (s *Server) handleBillingWebhook(w http.ResponseWriter, r *http.Request) {
	pay, ok := s.payments(w)
	if !ok {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The webhook's body could not be read.")
		return
	}
	if len(raw) > maxWebhookBody {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The webhook's body is larger than RAK reads.")
		return
	}
	if !pay.VerifyWebhook(raw, r.Header.Get(webhookSignatureHeader)) {
		s.log.Warn("a webhook's signature did not verify", "bytes", len(raw))
		writeError(w, http.StatusBadRequest, "bad_signature", "The webhook's signature does not verify.")
		return
	}
	var ev billingWebhook
	if err := json.Unmarshal(raw, &ev); err != nil {
		s.log.Warn("a signed webhook is not JSON", "bytes", len(raw))
		writeError(w, http.StatusBadRequest, "invalid_request", "The webhook's body is not JSON.")
		return
	}
	entity := ev.Payload.Payment.Entity
	orderID := entity.OrderID
	if orderID == "" {
		orderID = ev.Payload.Order.Entity.ID
	}
	ctx := r.Context()
	switch ev.Event {
	case "payment.captured", "order.paid":
		if orderID == "" || entity.ID == "" {
			s.log.Info("a webhook names no order's payment; passed over", "event", ev.Event)
			writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
			return
		}
		p, err := s.store.PaymentByOrder(ctx, orderID)
		if errors.Is(err, store.ErrNotFound) {
			s.log.Warn("a webhook names an order RAK does not know", "event", ev.Event, "order", orderID)
			writeJSON(w, http.StatusOK, map[string]string{"status": "unknown_order"})
			return
		}
		if err != nil {
			s.failed(w, "a webhook's order could not be read", err)
			return
		}
		// A payment of less than the order (a partial payment, which RAK's
		// orders do not allow) gives nothing.
		if entity.Amount > 0 && entity.Amount < p.AmountPaise {
			s.log.Error("a webhook's payment is less than its order; nothing given",
				"event", ev.Event, "order", orderID, "paid_paise", entity.Amount, "order_paise", p.AmountPaise)
			writeJSON(w, http.StatusOK, map[string]string{"status": "short"})
			return
		}
		paid, _, made, err := s.store.MarkPaymentPaid(ctx, orderID, entity.ID, s.cfg.Now())
		if errors.Is(err, store.ErrNotFound) {
			s.log.Warn("a webhook names an order RAK does not know", "event", ev.Event, "order", orderID)
			writeJSON(w, http.StatusOK, map[string]string{"status": "unknown_order"})
			return
		}
		if err != nil {
			s.failed(w, "a webhook's payment could not be marked paid", err)
			return
		}
		if made {
			s.log.Info("a payment was confirmed by the gateway", "event", ev.Event, "user", paid.UserID, "order", orderID, "product", paid.Product)
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	case "payment.failed":
		if orderID == "" {
			s.log.Info("a webhook names no order; passed over", "event", ev.Event)
			writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
			return
		}
		err := s.store.MarkPaymentFailed(ctx, orderID)
		if errors.Is(err, store.ErrNotFound) {
			s.log.Warn("a webhook names an order RAK does not know", "event", ev.Event, "order", orderID)
			writeJSON(w, http.StatusOK, map[string]string{"status": "unknown_order"})
			return
		}
		if err != nil {
			s.failed(w, "a webhook's payment could not be marked failed", err)
			return
		}
		s.log.Info("a payment failed", "order", orderID)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	default:
		s.log.Info("a webhook's event is not one RAK reads; passed over", "event", ev.Event)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
	}
}

// billingAccountJSON is the body of GET /api/account for the customer, as
// docs/plans/plans-and-credits.md writes it, which POST /api/billing/verify
// answers with.
//
// Track A writes GET /api/account in parallel (account.go); this and its
// should become one function at integration.
func (s *Server) billingAccountJSON(ctx context.Context, u store.User) (map[string]any, error) {
	a, err := s.accountOf(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	entries, err := s.store.CreditEntries(ctx, u.ID, 20)
	if err != nil {
		return nil, err
	}
	projects, err := s.store.ProjectsOf(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	payments, err := s.store.PaymentsOf(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	recent := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		recent = append(recent, map[string]any{
			"at": e.CreatedAt, "credits": plans.CreditsFloat(e.Milli), "note": e.Note, "project_id": e.ProjectID,
		})
	}
	paid := make([]map[string]any, 0, len(payments))
	for _, p := range payments {
		paid = append(paid, map[string]any{
			"product": p.Product, "amount_paise": p.AmountPaise, "status": p.Status, "created_at": p.CreatedAt,
		})
	}
	max := a.Plan.MaxProjects
	if s.cfg.MaxProjects < max {
		max = s.cfg.MaxProjects
	}
	balance := a.Period.BalanceMilli()
	return map[string]any{
		"plan":       a.Plan,
		"plan_until": a.Account.PlanUntil,
		"shape":      s.shape(a.Plan).String(),
		"period": map[string]any{
			"starts_at": a.Period.StartsAt, "ends_at": a.Period.EndsAt,
			"granted": plans.CreditsFloat(a.Period.GrantedMilli), "spent": plans.CreditsFloat(a.Period.SpentMilli),
			"balance": plans.CreditsFloat(balance), "balance_words": plans.Credits(balance),
		},
		"recent":         recent,
		"projects":       map[string]int{"count": len(projects), "max": max},
		"payments":       paid,
		"payments_ready": s.cfg.Payments != nil,
		"admin":          s.isAdmin(u.Email),
	}, nil
}
