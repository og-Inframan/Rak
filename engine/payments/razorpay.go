// Package payments is the engine's payment gateway: Razorpay, on the app
// owner's own account, its keys in the server's environment
// (RAZORPAY_KEY_ID, RAZORPAY_KEY_SECRET, RAZORPAY_WEBHOOK_SECRET), which
// RAK puts there as the owner connects Razorpay. core asks it for an order
// of a row's amount, reads back a payment, captures, refunds, and checks
// the signatures Checkout and the webhooks carry. Nothing here knows the
// app: core decides what is paid and what it moves.
//
// Razorpay's API, as its docs say it: basic auth with the key id and the
// key secret; amounts in paise; an order (POST /v1/orders) is paid through
// Checkout, which hands back the order, the payment and a signature, the
// HMAC-SHA256 of "<order_id>|<payment_id>" under the key secret; a webhook
// carries X-Razorpay-Signature, the HMAC-SHA256 of its raw body under the
// webhook secret. A test key starts rzp_test_, a live one rzp_live_.
package payments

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
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// DefaultBaseURL is Razorpay's API.
const DefaultBaseURL = "https://api.razorpay.com"

// The environment variables the keys are in.
const (
	EnvKeyID         = "RAZORPAY_KEY_ID"
	EnvKeySecret     = "RAZORPAY_KEY_SECRET"
	EnvWebhookSecret = "RAZORPAY_WEBHOOK_SECRET"
	// EnvBaseURL is another address of the API: tests' only.
	EnvBaseURL = "RAZORPAY_API_URL"
)

// The modes a key is of.
const (
	ModeTest = "test"
	ModeLive = "live"
)

// keyIDRE is a key id: rzp_test_ or rzp_live_ and its letters and digits.
var keyIDRE = regexp.MustCompile(`^rzp_(test|live)_[A-Za-z0-9]{6,40}$`)

// ModeOf is the mode of a key id, "" where it is not one.
func ModeOf(keyID string) string {
	m := keyIDRE.FindStringSubmatch(strings.TrimSpace(keyID))
	if m == nil {
		return ""
	}
	return m[1]
}

// Gateway is what core asks of a payment provider. *Razorpay is it.
type Gateway interface {
	// Provider is the provider's name (razorpay); Mode is test or live;
	// KeyID is the key Checkout is opened with (never the secret).
	Provider() string
	Mode() string
	KeyID() string
	CreateOrder(ctx context.Context, in OrderRequest) (Order, error)
	Payment(ctx context.Context, id string) (Payment, error)
	Capture(ctx context.Context, id string, amount int64, currency string) (Payment, error)
	Refund(ctx context.Context, paymentID string, amount int64, receipt string, notes map[string]string) (Refund, error)
	// VerifyPayment says Checkout's signature is Razorpay's, for that order
	// and payment.
	VerifyPayment(orderID, paymentID, signature string) bool
	// VerifyWebhook says a webhook's body is Razorpay's, by its
	// X-Razorpay-Signature; false where no webhook secret is set.
	VerifyWebhook(body []byte, signature string) bool
}

// OrderRequest is an order to make: Amount in paise.
type OrderRequest struct {
	Amount   int64
	Currency string
	// Receipt is the app's own reference, 40 characters at most.
	Receipt string
	Notes   map[string]string
}

// Order is an order as Razorpay keeps it.
type Order struct {
	ID         string `json:"id"`
	Amount     int64  `json:"amount"`
	AmountPaid int64  `json:"amount_paid"`
	Currency   string `json:"currency"`
	Receipt    string `json:"receipt"`
	Status     string `json:"status"` // created, attempted, paid
}

// Payment is a payment as Razorpay keeps it.
type Payment struct {
	ID               string `json:"id"`
	OrderID          string `json:"order_id"`
	Amount           int64  `json:"amount"`
	AmountRefunded   int64  `json:"amount_refunded"`
	Currency         string `json:"currency"`
	Status           string `json:"status"` // created, authorized, captured, refunded, failed
	Method           string `json:"method"`
	Captured         bool   `json:"captured"`
	ErrorCode        string `json:"error_code"`
	ErrorDescription string `json:"error_description"`
}

// Refund is a refund as Razorpay keeps it.
type Refund struct {
	ID        string `json:"id"`
	PaymentID string `json:"payment_id"`
	Amount    int64  `json:"amount"`
	Currency  string `json:"currency"`
	Status    string `json:"status"` // pending, processed, failed
}

// The statuses a payment is in.
const (
	PaymentAuthorized = "authorized"
	PaymentCaptured   = "captured"
	PaymentRefunded   = "refunded"
	PaymentFailed     = "failed"
)

// APIError is Razorpay's refusal: its status and its own words.
type APIError struct {
	Status      int
	Code        string
	Description string
	Field       string
}

func (e *APIError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("razorpay: %d %s: %s", e.Status, e.Code, e.Description)
	}
	return fmt.Sprintf("razorpay: %d %s", e.Status, e.Code)
}

// Sentence is what to show a person of Razorpay's refusal.
func (e *APIError) Sentence() string {
	if e.Status == http.StatusUnauthorized {
		return "Razorpay refused the app's keys."
	}
	if d := strings.TrimSpace(e.Description); d != "" {
		return strings.TrimRight(d, ".") + "."
	}
	return "Razorpay did not take it."
}

// Razorpay is Razorpay's API under one account's keys.
type Razorpay struct {
	keyID, keySecret, webhookSecret string
	base                            string
	client                          *http.Client
}

// Config is how New reaches Razorpay.
type Config struct {
	KeyID, KeySecret, WebhookSecret string
	// BaseURL is the API's address (DefaultBaseURL where "").
	BaseURL string
	// Client makes the calls (a 20 s time-out where nil).
	Client *http.Client
}

// ErrNoKeys is a Razorpay given no key id or key secret.
var ErrNoKeys = errors.New("payments: no Razorpay key id and key secret")

// New is Razorpay under cfg's keys. A key id that is not one is an error.
func New(cfg Config) (*Razorpay, error) {
	id, secret := strings.TrimSpace(cfg.KeyID), strings.TrimSpace(cfg.KeySecret)
	if id == "" || secret == "" {
		return nil, ErrNoKeys
	}
	if ModeOf(id) == "" {
		return nil, fmt.Errorf("payments: %s is not a Razorpay key id (rzp_test_… or rzp_live_…)", EnvKeyID)
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	return &Razorpay{keyID: id, keySecret: secret, webhookSecret: strings.TrimSpace(cfg.WebhookSecret), base: base, client: client}, nil
}

// FromEnv is Razorpay under the keys in getenv's environment: nil and no
// error where none is set (the app takes no payment online), an error where
// they are set wrong.
func FromEnv(getenv func(string) string) (*Razorpay, error) {
	if strings.TrimSpace(getenv(EnvKeyID)) == "" && strings.TrimSpace(getenv(EnvKeySecret)) == "" {
		return nil, nil
	}
	return New(Config{
		KeyID:         getenv(EnvKeyID),
		KeySecret:     getenv(EnvKeySecret),
		WebhookSecret: getenv(EnvWebhookSecret),
		BaseURL:       getenv(EnvBaseURL),
	})
}

func (r *Razorpay) Provider() string { return "razorpay" }
func (r *Razorpay) Mode() string     { return ModeOf(r.keyID) }
func (r *Razorpay) KeyID() string    { return r.keyID }

// HasWebhookSecret says the webhooks can be checked.
func (r *Razorpay) HasWebhookSecret() bool { return r.webhookSecret != "" }

// CreateOrder makes an order of in's amount.
func (r *Razorpay) CreateOrder(ctx context.Context, in OrderRequest) (Order, error) {
	if in.Amount <= 0 {
		return Order{}, errors.New("payments: an order's amount is above zero")
	}
	body := map[string]any{"amount": in.Amount, "currency": in.Currency, "receipt": cut(in.Receipt, 40)}
	if len(in.Notes) > 0 {
		body["notes"] = in.Notes
	}
	var o Order
	err := r.call(ctx, http.MethodPost, "/v1/orders", body, &o)
	return o, err
}

// Payment reads a payment.
func (r *Razorpay) Payment(ctx context.Context, id string) (Payment, error) {
	var p Payment
	err := r.call(ctx, http.MethodGet, "/v1/payments/"+url.PathEscape(id), nil, &p)
	return p, err
}

// Capture captures an authorized payment of amount.
func (r *Razorpay) Capture(ctx context.Context, id string, amount int64, currency string) (Payment, error) {
	var p Payment
	err := r.call(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(id)+"/capture",
		map[string]any{"amount": amount, "currency": currency}, &p)
	return p, err
}

// Refund refunds amount of a captured payment.
func (r *Razorpay) Refund(ctx context.Context, paymentID string, amount int64, receipt string, notes map[string]string) (Refund, error) {
	body := map[string]any{"amount": amount, "speed": "normal"}
	if receipt != "" {
		body["receipt"] = cut(receipt, 40)
	}
	if len(notes) > 0 {
		body["notes"] = notes
	}
	var f Refund
	err := r.call(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(paymentID)+"/refund", body, &f)
	return f, err
}

// VerifyPayment checks Checkout's signature.
func (r *Razorpay) VerifyPayment(orderID, paymentID, signature string) bool {
	if orderID == "" || paymentID == "" {
		return false
	}
	return Signed([]byte(orderID+"|"+paymentID), r.keySecret, signature)
}

// VerifyWebhook checks a webhook's signature.
func (r *Razorpay) VerifyWebhook(body []byte, signature string) bool {
	if r.webhookSecret == "" {
		return false
	}
	return Signed(body, r.webhookSecret, signature)
}

// Sign is the hex HMAC-SHA256 of msg under secret, as Razorpay signs.
func Sign(msg []byte, secret string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(msg)
	return hex.EncodeToString(m.Sum(nil))
}

// Signed says signature is msg's under secret, compared in constant time.
func Signed(msg []byte, secret, signature string) bool {
	if secret == "" || signature == "" {
		return false
	}
	want := Sign(msg, secret)
	got := strings.ToLower(strings.TrimSpace(signature))
	return hmac.Equal([]byte(want), []byte(got))
}

// call is one request to the API, its answer decoded into out.
func (r *Razorpay) call(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, rd)
	if err != nil {
		return err
	}
	req.SetBasicAuth(r.keyID, r.keySecret)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := r.client.Do(req)
	if err != nil {
		// The error names the address, never the keys.
		return fmt.Errorf("payments: Razorpay could not be reached: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("payments: Razorpay's answer could not be read: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Error struct {
				Code        string `json:"code"`
				Description string `json:"description"`
				Field       string `json:"field"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return &APIError{Status: res.StatusCode, Code: e.Error.Code, Description: e.Error.Description, Field: e.Error.Field}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("payments: Razorpay's answer is not what was asked for: %w", err)
		}
	}
	return nil
}

// Event is a webhook's event: its name and the entities it carries.
type Event struct {
	Event   string
	Payment *Payment
	Order   *Order
	Refund  *Refund
}

// ParseEvent reads a webhook's body.
func ParseEvent(body []byte) (Event, error) {
	var raw struct {
		Event   string `json:"event"`
		Payload struct {
			Payment *struct {
				Entity Payment `json:"entity"`
			} `json:"payment"`
			Order *struct {
				Entity Order `json:"entity"`
			} `json:"order"`
			Refund *struct {
				Entity Refund `json:"entity"`
			} `json:"refund"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Event{}, fmt.Errorf("payments: a webhook's body is not Razorpay's JSON: %w", err)
	}
	if raw.Event == "" {
		return Event{}, errors.New("payments: a webhook's body names no event")
	}
	ev := Event{Event: raw.Event}
	if p := raw.Payload.Payment; p != nil {
		ev.Payment = &p.Entity
	}
	if o := raw.Payload.Order; o != nil {
		ev.Order = &o.Entity
	}
	if f := raw.Payload.Refund; f != nil {
		ev.Refund = &f.Entity
	}
	return ev, nil
}

// Paise is an amount of rupees in paise, rounded.
func Paise(rupees float64) int64 {
	if rupees >= 0 {
		return int64(rupees*100 + 0.5)
	}
	return -int64(-rupees*100 + 0.5)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
