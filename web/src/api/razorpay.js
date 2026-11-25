// Razorpay's checkout, as RAK opens it (docs/plans/plans-and-credits.md,
// Payments): RAK makes the order (POST /api/billing/checkout), Razorpay's
// checkout.js takes the payment in its own window, and what it returns is
// handed back to RAK to check (POST /api/billing/verify). Card details never
// touch RAK's page: they are typed into Razorpay's frame.
//
// The page's Content-Security-Policy allows checkout.js and Razorpay's frame
// (web/nginx.conf.template).

import { ApiError } from './client.js';
import { startCheckout, verifyPayment } from './rak.js';

export const CHECKOUT_URL = 'https://checkout.razorpay.com/v1/checkout.js';

const LOAD_FAILED = "The payment window couldn't be opened. Check your connection and try again.";

let loading = null;

/** Loads checkout.js once, and resolves with its Razorpay constructor. */
export function loadRazorpay() {
  if (typeof window !== 'undefined' && typeof window.Razorpay === 'function') return Promise.resolve(window.Razorpay);
  if (loading) return loading;
  loading = new Promise((resolve, reject) => {
    const script = document.createElement('script');
    script.src = CHECKOUT_URL;
    script.async = true;
    script.onload = () => {
      if (typeof window.Razorpay === 'function') resolve(window.Razorpay);
      else {
        loading = null;
        reject(new ApiError(LOAD_FAILED, { code: 'checkout_unavailable' }));
      }
    };
    script.onerror = () => {
      loading = null;
      script.remove();
      reject(new ApiError(LOAD_FAILED, { code: 'checkout_unavailable' }));
    };
    document.head.appendChild(script);
  });
  return loading;
}

/** RAK's look, in Razorpay's window: its amber. */
const THEME = { color: '#ffb547' };

/**
 * Buys a product: the order is made, Razorpay's window opens, and once it is
 * paid RAK checks it. Resolves with {status: 'paid', account}, or
 * {status: 'closed'} when the customer closed the window without paying;
 * rejects with an ApiError when an order can't be made, RAK can't confirm a
 * payment, or the window was closed after a payment that failed (Razorpay's
 * window offers to try again itself, so a failure ends nothing on its own).
 *
 * @param {string} product a product's id (go_live_month, pro_month…)
 */
export async function buy(product) {
  const order = await startCheckout(product);
  const Razorpay = await loadRazorpay();
  return new Promise((resolve, reject) => {
    let failed = null;
    let paid = false;
    const checkout = new Razorpay({
      key: order.key_id,
      amount: order.amount_paise,
      currency: order.currency || 'INR',
      name: order.name || 'RAK',
      description: order.description || '',
      order_id: order.order_id,
      prefill: order.prefill || {},
      theme: THEME,
      handler: async (answer) => {
        paid = true;
        try {
          const account = await verifyPayment({
            orderID: order.order_id,
            paymentID: answer?.razorpay_payment_id,
            signature: answer?.razorpay_signature,
          });
          resolve({ status: 'paid', account });
        } catch (err) {
          reject(err);
        }
      },
      modal: {
        ondismiss: () => {
          if (paid) return;
          if (failed) reject(failed);
          else resolve({ status: 'closed' });
        },
      },
    });
    checkout.on?.('payment.failed', (answer) => {
      const why = answer?.error?.description;
      failed = new ApiError(why ? `The payment didn't go through: ${why}` : "The payment didn't go through.", {
        code: 'payment_failed',
      });
    });
    checkout.open();
  });
}

/** For tests: forget a checkout.js loaded before. */
export function resetRazorpayForTests() {
  loading = null;
}
