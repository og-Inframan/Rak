package client

import (
	"fmt"
	"strings"

	"github.com/og-inframan/rak/engine/spec"
)

// Online payments in the client (core/payments.go): written only where a
// collection is paid for online (pay:), so an app that takes no payment
// has a client with none of it.

// pays says a collection of the app is paid for online.
func (g *gen) pays() bool {
	for _, c := range g.app.Collections {
		if c.Pay != nil {
			return true
		}
	}
	return false
}

// payTS is the client's payments: the status, a row's payment and
// Razorpay's Checkout, which it loads and opens itself.
const payTS = `/** How the app takes payment online: GET /api/_payments. Pay online only where enabled. */
export interface PaymentsStatus {
  enabled: boolean;
  provider?: 'razorpay';
  /** test: Razorpay's test keys, no money moves; live: real payments. */
  mode?: 'test' | 'live';
  /** Why it is not enabled: not_declared or not_connected (the owner has not connected Razorpay yet), nothing_paid. */
  reason?: string;
  /** The collections paid for online: who pays, and the flow the money moves. */
  collections: Array<{ collection: string; by: string[]; flow: string; paid: string; failed?: string; refund?: string }>;
}

/** What Razorpay's Checkout is opened with: a row's pay answer. amount is in paise, worked out by the server. */
export interface PaymentStart {
  provider: 'razorpay';
  mode: 'test' | 'live';
  key_id: string;
  order_id: string;
  amount: number;
  currency: string;
  name: string;
  description: string;
  prefill: { name?: string; email?: string; contact?: string };
}

/** Checkout's answer, which the server checks before it takes the row as paid. */
export interface PaymentProof {
  razorpay_order_id: string;
  razorpay_payment_id: string;
  razorpay_signature: string;
}

/** How Checkout looks and who it says pays: the app's name, a line of what for, its colour (a theme's --accent), its logo. */
export interface PayOptions {
  name?: string;
  description?: string;
  color?: string;
  image?: string;
  prefill?: { name?: string; email?: string; contact?: string };
}

interface RazorpayCheckout {
  open(): void;
  on(event: string, handler: (response: { error?: { description?: string } }) => void): void;
}

type RazorpayConstructor = new (options: Record<string, unknown>) => RazorpayCheckout;

const CHECKOUT_JS = 'https://checkout.razorpay.com/v1/checkout.js';
let checkoutLoading: Promise<RazorpayConstructor> | undefined;

/** Razorpay's Checkout, loaded once. */
function loadCheckout(): Promise<RazorpayConstructor> {
  const w = window as unknown as { Razorpay?: RazorpayConstructor };
  if (w.Razorpay) return Promise.resolve(w.Razorpay);
  if (!checkoutLoading) {
    checkoutLoading = new Promise<RazorpayConstructor>((resolve, reject) => {
      const script = document.createElement('script');
      script.src = CHECKOUT_JS;
      script.async = true;
      script.onload = () => (w.Razorpay ? resolve(w.Razorpay) : reject(new EngineError(0, 'offline', PAY_OFFLINE)));
      script.onerror = () => {
        checkoutLoading = undefined;
        reject(new EngineError(0, 'offline', PAY_OFFLINE));
      };
      document.head.appendChild(script);
    });
  }
  return checkoutLoading;
}

const PAY_OFFLINE = "Couldn't open the payment page. Check your connection and try again.";

/** Opens Checkout for a payment started, and answers its proof. A person who closes it is an EngineError of code payment_cancelled, its message saying why where a try failed. */
export async function openCheckout(start: PaymentStart, options?: PayOptions): Promise<PaymentProof> {
  const Razorpay = await loadCheckout();
  return new Promise<PaymentProof>((resolve, reject) => {
    let failure = '';
    const checkout = new Razorpay({
      key: start.key_id,
      order_id: start.order_id,
      amount: start.amount,
      currency: start.currency,
      name: options?.name ?? start.name,
      description: options?.description ?? start.description,
      image: options?.image,
      prefill: { ...start.prefill, ...options?.prefill },
      theme: options?.color ? { color: options.color } : undefined,
      handler: (proof: PaymentProof) => resolve(proof),
      modal: { ondismiss: () => reject(new EngineError(0, 'payment_cancelled', failure || 'The payment was not finished.')) },
    });
    checkout.on('payment.failed', (response) => {
      const why = response?.error?.description;
      failure = why ? 'The payment failed: ' + why : 'The payment failed.';
    });
    checkout.open();
  });
}

/** Pays the row at path online: the server's order, Checkout, and the server's check of its answer; the row as paid. */
async function payOnline<T>(path: string, options?: PayOptions): Promise<T> {
  const start = await call<PaymentStart>('POST', path + '/pay', {});
  const proof = await openCheckout(start, options);
  return call<T>('POST', path + '/pay/verify', proof);
}`

// payRoutes is a collection's pay object, where it is paid for online.
func (g *gen) payRoutes(c *spec.Collection, row, base string) {
	if c.Pay == nil {
		return
	}
	by := c.Pay.By
	if len(by) == 0 && c.Checkout != nil {
		by = c.Checkout.By
	}
	path := fmt.Sprintf("`%s/${enc(id)}", base)
	g.p("  /** Online payment through Razorpay, by %s, where the row may be paid now (its pay's when); its %s moves to %s. */\n",
		strings.Join(by, ", "), c.Pay.Flow, c.Pay.Paid)
	g.line("  pay: {")
	g.p("    /** POST %s/:id/pay: Razorpay's order for the row's amount, which the server works out. */\n", base)
	g.p("    start: (id: string): Promise<PaymentStart> => call<PaymentStart>('POST', %s/pay`, {}),\n", path)
	g.p("    /** POST %s/:id/pay/verify: Checkout's answer, checked by the server; the row, paid. */\n", base)
	g.p("    verify: (id: string, proof: PaymentProof): Promise<%s> => call<%s>('POST', %s/pay/verify`, proof),\n", row, row, path)
	g.line("    /** Opens Razorpay's Checkout for the row and answers the row once the server has the payment; a person who closes it is an EngineError of code payment_cancelled. */")
	g.p("    online: (id: string, options?: PayOptions): Promise<%s> => payOnline<%s>(%s`, options),\n", row, row, path)
	g.line("  },")
}

// paymentsRoute is the api object's payments status, where a collection is
// paid for online.
func (g *gen) paymentsRoute() {
	if !g.pays() {
		return
	}
	g.line("  /** GET /api/_payments: whether a person may pay online now (the owner has connected Razorpay). */")
	// Camel-cased, so no collection's name (snake_case) is ever one of them.
	g.line("  paymentsStatus: (): Promise<PaymentsStatus> => call<PaymentsStatus>('GET', '/api/_payments'),")
	g.line("  /** Opens Razorpay's Checkout for a payment started (a row's pay.start). */")
	g.line("  openCheckout,")
}
