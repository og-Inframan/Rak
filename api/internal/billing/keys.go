package billing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// A customer's own Razorpay keys, which RAK checks before it keeps them
// for their app (web/app_payments.go): a read of the account's orders, which
// moves no money and answers 401 to keys Razorpay does not know. It is
// handed the owner's keys alone, never RAK's own (Razorpay, config.Razorpay),
// which only sell RAK's plans and credits.

// ErrKeysRefused is Razorpay refusing a key id and secret.
var ErrKeysRefused = errors.New("billing: Razorpay refused the key id and secret")

// KeyChecker checks a key pair with Razorpay.
type KeyChecker struct {
	// BaseURL is Razorpay's API (DefaultBaseURL where ""); a test points
	// it at a server of its own.
	BaseURL string
	// Client makes the call (Timeout where nil).
	Client *http.Client
}

// CheckKeys is nil where Razorpay takes keyID and keySecret, ErrKeysRefused
// where it refuses them, and another error where it could not be asked. No
// error names the secret.
func (k KeyChecker) CheckKeys(ctx context.Context, keyID, keySecret string) error {
	base := strings.TrimRight(k.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	client := k.Client
	if client == nil {
		client = &http.Client{Timeout: Timeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/orders?count=1", nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(keyID, keySecret)
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("billing: Razorpay could not be reached to check the keys: %w", err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return ErrKeysRefused
	}
	return fmt.Errorf("billing: Razorpay answered %d to a check of the keys", res.StatusCode)
}
