package billing

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A customer's keys are checked with a read of their orders: taken,
// refused, or Razorpay not answering; no error names the secret.
func TestACustomersKeysAreChecked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		switch {
		case r.Method != http.MethodGet || r.URL.Path != "/v1/orders" || r.URL.Query().Get("count") != "1":
			w.WriteHeader(http.StatusTeapot)
		case id == "rzp_test_abcdef123456" && secret == "right":
			_, _ = w.Write([]byte(`{"entity":"collection","count":0,"items":[]}`))
		case secret == "busy":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	k := KeyChecker{BaseURL: srv.URL}
	ctx := context.Background()
	if err := k.CheckKeys(ctx, "rzp_test_abcdef123456", "right"); err != nil {
		t.Fatal(err)
	}
	if err := k.CheckKeys(ctx, "rzp_test_abcdef123456", "wrong-secret"); !errors.Is(err, ErrKeysRefused) {
		t.Fatalf("refused: %v", err)
	}
	err := k.CheckKeys(ctx, "rzp_test_abcdef123456", "busy")
	if err == nil || errors.Is(err, ErrKeysRefused) || strings.Contains(err.Error(), "busy") {
		t.Fatalf("not answered: %v", err)
	}
}
