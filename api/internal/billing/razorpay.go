// Package billing is RAK's payment gateway: Razorpay's Orders API, and the
// signatures its checkout and its webhooks carry
// (docs/plans/plans-and-credits.md, Payments). web.Payments takes it.
//
// What it does, as Razorpay's documentation says it (read 2026-11-25):
//   - an order is POST https://api.razorpay.com/v1/orders with basic auth of
//     the key id and secret, a JSON body {amount, currency, receipt, notes},
//     and its answer's id is the order (razorpay.com/docs/api/orders/create);
//   - the checkout's signature is the hex HMAC-SHA256 of
//     order_id + "|" + payment_id under the key secret
//     (razorpay.com/docs/developer-tools/integrations/standard-checkout);
//   - a webhook's signature, in X-Razorpay-Signature, is the hex HMAC-SHA256
//     of its raw body under the webhook secret
//     (razorpay.com/docs/webhooks/validate-test).
package billing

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
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultBaseURL is Razorpay's API.
const DefaultBaseURL = "https://api.razorpay.com"

// Razorpay's limits on an order (razorpay.com/docs/api/orders/create).
const (
	// MaxReceipt is the longest an order's receipt may be.
	MaxReceipt = 40
	// MaxNotes is the most notes an order may carry, and MaxNote the
	// longest each may be.
	MaxNotes = 15
	MaxNote  = 256
)

// Timeout is the longest a call to Razorpay may take.
const Timeout = 20 * time.Second

// Razorpay is the payment gateway.
type Razorpay struct {
	keyID         string
	keySecret     string
	webhookSecret string

	// BaseURL is Razorpay's API (DefaultBaseURL); a test points it at a
	// server of its own.
	BaseURL string
	// Client makes the calls; its Timeout bounds each.
	Client *http.Client
}

// NewRazorpay is the gateway of a Razorpay account: its key id (public, the
// browser's checkout is opened with it), its key secret, and the secret its
// webhooks are signed with.
func NewRazorpay(keyID, keySecret, webhookSecret string) *Razorpay {
	return &Razorpay{
		keyID: keyID, keySecret: keySecret, webhookSecret: webhookSecret,
		BaseURL: DefaultBaseURL, Client: &http.Client{Timeout: Timeout},
	}
}

// KeyID is the public key the browser's checkout is opened with.
func (r *Razorpay) KeyID() string { return r.keyID }

// CreateOrder makes an order of amountPaise in rupees at Razorpay, and is its
// ID. receipt is RAK's own reference (at most MaxReceipt characters, unique);
// notes are shown in Razorpay's dashboard (at most MaxNotes, each at most
// MaxNote characters). Its errors never carry the key secret.
func (r *Razorpay) CreateOrder(ctx context.Context, amountPaise int64, receipt string, notes map[string]string) (string, error) {
	if r.keyID == "" || r.keySecret == "" {
		return "", errors.New("billing: Razorpay's key id and key secret are not set")
	}
	if amountPaise <= 0 {
		return "", fmt.Errorf("billing: an order of %d paise", amountPaise)
	}
	if utf8.RuneCountInString(receipt) > MaxReceipt {
		return "", fmt.Errorf("billing: a receipt of %d characters; Razorpay takes %d at most", utf8.RuneCountInString(receipt), MaxReceipt)
	}
	if len(notes) > MaxNotes {
		return "", fmt.Errorf("billing: %d notes; Razorpay takes %d at most", len(notes), MaxNotes)
	}
	for k, v := range notes {
		if utf8.RuneCountInString(k) > MaxNote || utf8.RuneCountInString(v) > MaxNote {
			return "", fmt.Errorf("billing: the note %q is longer than Razorpay takes (%d characters)", truncate(k, 40), MaxNote)
		}
	}
	body, err := json.Marshal(orderRequest{Amount: amountPaise, Currency: "INR", Receipt: receipt, Notes: notes})
	if err != nil {
		return "", fmt.Errorf("billing: an order's body: %w", err)
	}
	base := strings.TrimRight(r.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/orders", bytes.NewReader(body))
	if err != nil {
		return "", r.scrub(fmt.Errorf("billing: an order's request: %w", err))
	}
	req.SetBasicAuth(r.keyID, r.keySecret)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	client := r.Client
	if client == nil {
		client = &http.Client{Timeout: Timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", r.scrub(fmt.Errorf("billing: Razorpay could not be reached: %w", err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", r.scrub(fmt.Errorf("billing: Razorpay's answer could not be read: %w", err))
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", r.scrub(refusal(resp.StatusCode, raw))
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("billing: Razorpay's answer to an order is not JSON (%d bytes)", len(raw))
	}
	if out.ID == "" {
		return "", errors.New("billing: Razorpay's answer to an order names no order")
	}
	return out.ID, nil
}

type orderRequest struct {
	Amount   int64             `json:"amount"`
	Currency string            `json:"currency"`
	Receipt  string            `json:"receipt,omitempty"`
	Notes    map[string]string `json:"notes,omitempty"`
}

// refusal is Razorpay's error answer in words: its status, its code and its
// description ({"error": {"code", "description"}}).
func refusal(status int, raw []byte) error {
	var e struct {
		Error struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && (e.Error.Code != "" || e.Error.Description != "") {
		return fmt.Errorf("billing: Razorpay refused the order (%d %s): %s", status, truncate(e.Error.Code, 60), truncate(e.Error.Description, 200))
	}
	return fmt.Errorf("billing: Razorpay refused the order (%d)", status)
}

// scrub is err with the key secret and the webhook secret taken out of its
// words, should anything on the way have repeated them.
func (r *Razorpay) scrub(err error) error {
	msg := err.Error()
	clean := msg
	for _, secret := range []string{r.keySecret, r.webhookSecret} {
		if secret != "" {
			clean = strings.ReplaceAll(clean, secret, "[secret]")
		}
	}
	if clean == msg {
		return err
	}
	return errors.New(clean)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// VerifyPayment says whether signature is the one Razorpay's checkout gives
// for a payment of the order: the hex HMAC-SHA256 of orderID + "|" +
// paymentID under the key secret, compared in constant time.
func (r *Razorpay) VerifyPayment(orderID, paymentID, signature string) bool {
	if orderID == "" || paymentID == "" {
		return false
	}
	return validMAC(r.keySecret, []byte(orderID+"|"+paymentID), signature)
}

// VerifyWebhook says whether signature (X-Razorpay-Signature) is Razorpay's
// for the webhook's raw body: the hex HMAC-SHA256 of body under the webhook
// secret, compared in constant time.
func (r *Razorpay) VerifyWebhook(body []byte, signature string) bool {
	return validMAC(r.webhookSecret, body, signature)
}

// validMAC says whether signature is the hex HMAC-SHA256 of message under
// secret. No secret signs nothing.
func validMAC(secret string, message []byte, signature string) bool {
	if secret == "" || signature == "" {
		return false
	}
	got, err := hex.DecodeString(strings.TrimSpace(signature))
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(message)
	return hmac.Equal(mac.Sum(nil), got)
}
