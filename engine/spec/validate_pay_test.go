package spec

import (
	"os"
	"strings"
	"testing"
)

func payApp(t *testing.T, edit func(string) string) []Problem {
	t.Helper()
	raw, err := os.ReadFile("../testdata/payments.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return Check([]byte(edit(string(raw))), celParse(t))
}

func TestAPaidCollectionIsChecked(t *testing.T) {
	if ps := payApp(t, func(s string) string { return s }); len(ps) != 0 {
		t.Fatalf("the payments example: %v", ps)
	}
	cases := []struct {
		name, from, to, want string
	}{
		{"an unknown provider", "provider: razorpay", "provider: stripe", "is not a payment provider the engine knows"},
		{"no provider", "provider: razorpay", "provider: \"\"", "Name the provider"},
		{"no amount", "      amount: grand_total\n", "", "Give the amount a row is paid"},
		{"no flow", "      flow: payment_status\n", "", "Name the flow a payment moves"},
		{"a flow that is not there", "      flow: payment_status\n", "      flow: paymnet_status\n", "Did you mean payment_status?"},
		{"a paid state with no system step", "          online_paid: { from: [awaiting_payment, payment_failed], to: paid, by: system }\n", "", "give payment_status a step to it by: system"},
		{"a state that is not one", "      failed: payment_failed\n", "      failed: declined\n", "is no state of payment_status"},
		{"a refund that is no step", "      refund: refund\n", "      refund: refnd\n", "Did you mean refund?"},
		{"a refund that is the system's", "      refund: refund\n", "      refund: refunded_elsewhere\n", "is the system's step; a refund is taken by a person"},
		{"anyone pays", "    pay:\n      by: customer\n", "    pay:\n      by: anyone\n", "anyone cannot pay"},
		{"a key pay does not take", "      description: \"Order {order_code}\"\n", "      descripton: \"Order {order_code}\"\n", "Did you mean description?"},
		{"another currency", "currency: INR", "currency: USD", "Online payments are taken in rupees"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ps := payApp(t, func(s string) string {
				if !strings.Contains(s, c.from) {
					t.Fatalf("the example has no %q", c.from)
				}
				return strings.Replace(s, c.from, c.to, 1)
			})
			var all []string
			for _, p := range ps {
				all = append(all, p.String())
			}
			if !strings.Contains(strings.Join(all, "\n"), c.want) {
				t.Fatalf("want a problem saying %q, got %v", c.want, all)
			}
		})
	}
	// The switch alone, or a collection's pay alone, is an app.
	if ps := payApp(t, func(s string) string { return strings.Replace(s, "payments:\n  provider: razorpay\n", "", 1) }); len(ps) != 0 {
		t.Fatalf("pay without payments: %v", ps)
	}
	if ps := Check([]byte("app: a\npayments: { provider: razorpay }\ncollections:\n  notes:\n    fields: { text: text }\n"), celParse(t)); len(ps) != 0 {
		t.Fatalf("payments with nothing paid: %v", ps)
	}
}
