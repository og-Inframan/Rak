package web

import (
	"context"
	"net/http"

	"github.com/og-inframan/rak/api/internal/auth"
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

// billingRoutes is the checkout and the gateway's webhook: track E of
// docs/plans/plans-and-credits.md writes it.
func (s *Server) billingRoutes(m *http.ServeMux) {}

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
