package client

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/engine/spec"
)

func TestAPaidCollectionsClientPaysOnline(t *testing.T) {
	app, err := spec.Load("../testdata/payments.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Generate(app)
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	for _, want := range []string{
		"export interface PaymentStart",
		"const CHECKOUT_JS = 'https://checkout.razorpay.com/v1/checkout.js';",
		"start: (id: string): Promise<PaymentStart> => call<PaymentStart>('POST', `/api/c/orders/${enc(id)}/pay`, {}),",
		"verify: (id: string, proof: PaymentProof): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/pay/verify`, proof),",
		"online: (id: string, options?: PayOptions): Promise<Order> => payOnline<Order>(`/api/c/orders/${enc(id)}`, options),",
		"paymentsStatus: (): Promise<PaymentsStatus> => call<PaymentsStatus>('GET', '/api/_payments'),",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("the client lacks %s", want)
		}
	}
	if strings.Count(src, "pay: {") != 1 {
		t.Error("a collection not paid for has pay routes")
	}

	// An app that takes no payment has none of it.
	plain, err := Generate(sidhpura(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, not := range []string{"razorpay", "paymentsStatus", "PaymentStart"} {
		if strings.Contains(string(plain), not) {
			t.Errorf("Sidhpura's client has %s", not)
		}
	}
}
