package inframan

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// An app's key is kept as an infrastructure secret by its name, and
// forgotten by it; the service account refused the capability says so, and
// no error ever carries the value.
func TestSecretsAreKeptOnInframan(t *testing.T) {
	f, c := newFakeInstance(t)
	p := NewSDK(c).(*sdkPlatform)
	ctx := context.Background()
	const base = "/v1/capabilities/infrastructures/infra-1/secrets"

	f.answer("POST", base, 201, map[string]any{"id": "sec-1", "name": "bakery-razorpay-key-secret"})
	if err := p.SetSecret(ctx, "infra-1", "bakery-razorpay-key-secret", "s3cret-value"); err != nil {
		t.Fatal(err)
	}
	if b := f.body("POST", base); b["name"] != "bakery-razorpay-key-secret" || b["value"] != "s3cret-value" {
		t.Fatalf("sent: %v", b)
	}

	f.answer("GET", base, 200, map[string]any{"secrets": []map[string]any{
		{"id": "sec-1", "name": "bakery-razorpay-key-secret"}, {"id": "sec-2", "name": "other"}}})
	f.answer("DELETE", base+"/sec-1", 200, map[string]any{"deleted": true})
	if err := p.DeleteSecret(ctx, "infra-1", "bakery-razorpay-key-secret"); err != nil {
		t.Fatal(err)
	}
	if err := p.DeleteSecret(ctx, "infra-1", "none-of-these"); err != nil {
		t.Fatalf("a secret not there: %v", err)
	}
	for _, call := range f.calls() {
		if strings.Contains(call, "sec-2") {
			t.Fatalf("another secret was deleted: %v", f.calls())
		}
	}

	f.answer("POST", base, 403, map[string]any{"error": "A service account may not do this.", "code": "service_account_scope"})
	err := p.SetSecret(ctx, "infra-1", "bakery-razorpay-key-secret", "s3cret-value")
	if !errors.Is(err, ErrSecretsNotAllowed) || strings.Contains(err.Error(), "s3cret-value") {
		t.Fatalf("refused: %v", err)
	}
	f.answer("POST", base, 500, map[string]any{"error": "boom", "code": "internal"})
	if err := p.SetSecret(ctx, "infra-1", "x", "s3cret-value"); err == nil || errors.Is(err, ErrSecretsNotAllowed) || strings.Contains(err.Error(), "s3cret-value") {
		t.Fatalf("a failure: %v", err)
	}
}
