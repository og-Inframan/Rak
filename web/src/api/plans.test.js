import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from './client.js';
import {
  addTestNumber,
  getAccount,
  getAdminAccounts,
  getPlans,
  giveAdminCredits,
  giveAdminPlan,
  listTestNumbers,
  removeTestNumber,
  sendMessage,
  startCheckout,
  verifyPayment,
} from './rak.js';
import { buy, CHECKOUT_URL, loadRazorpay, resetRazorpayForTests } from './razorpay.js';
import { accountBody, event, json, mockFetch, plansBody, sse } from '../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
  delete window.Razorpay;
  resetRazorpayForTests();
});

describe('the plans and credits api', () => {
  it('reads the plans, publicly, and the account', async () => {
    const { calls } = mockFetch({
      'GET /api/plans': json(plansBody({ payments_ready: true })),
      'GET /api/account': json(accountBody()),
    });
    const plans = await getPlans();
    expect(plans.plans.map((p) => p.id)).toEqual(['free', 'go_live', 'pro']);
    expect(plans.products).toHaveLength(4);
    expect(plans).toMatchObject({ gst_percent: 18, payments_ready: true });
    expect((await getAccount()).period.balance_words).toBe('6.4');
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual(['GET /api/plans', 'GET /api/account']);
  });

  it('makes an order and hands back what the checkout returned', async () => {
    const { calls } = mockFetch({
      'POST /api/billing/checkout': json({ order_id: 'order_1', key_id: 'rzp_live_x', amount_paise: 58882, currency: 'INR' }),
      'POST /api/billing/verify': json({ account: accountBody({ plan: { id: 'go_live', name: 'Go Live' } }) }),
    });
    expect((await startCheckout('go_live_month')).order_id).toBe('order_1');
    const account = await verifyPayment({ orderID: 'order_1', paymentID: 'pay_1', signature: 'sig' });
    expect(account.plan.id).toBe('go_live');
    expect(calls[0].body).toEqual({ product: 'go_live_month' });
    expect(calls[1].body).toEqual({ order_id: 'order_1', payment_id: 'pay_1', signature: 'sig' });
    expect(calls.every((c) => c.headers.get('X-RAK') === '1')).toBe(true);
  });

  it("keeps a refusal's whole answer beside its sentence", async () => {
    mockFetch({
      'POST /api/projects/p1/messages': json(
        { error: 'You have used this month’s credits.', code: 'out_of_credits', balance: -0.2, plan: 'free' },
        { status: 402 },
      ),
    });
    const err = await sendMessage('p1', 'Hi', {}).catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 402, code: 'out_of_credits', message: 'You have used this month’s credits.' });
    expect(err.data).toMatchObject({ plan: 'free', balance: -0.2 });
  });

  it('lists, adds and removes test numbers, a code sent only where one was typed', async () => {
    const { calls } = mockFetch({
      'GET /api/projects/p1/test-numbers': json({ numbers: [{ phone: '9876543210', created_at: 'x' }], max: 10, phone_codes: false }),
      'POST /api/projects/p1/test-numbers': (call) =>
        json({ phone: '9876543210', code: call.body.code ?? '482913', created_at: 'x' }, { status: 201 }),
      'DELETE /api/projects/p1/test-numbers/9876543210': json(undefined, { status: 204 }),
    });
    expect(await listTestNumbers('p1')).toEqual({ numbers: [{ phone: '9876543210', created_at: 'x' }], max: 10, phone_codes: false });
    expect((await addTestNumber('p1', '98765 43210', '271828')).code).toBe('271828');
    expect((await addTestNumber('p1', '98765 43210')).code).toBe('482913');
    await removeTestNumber('p1', '9876543210');
    expect(calls[1].body).toEqual({ phone: '98765 43210', code: '271828' });
    expect(calls[2].body).toEqual({ phone: '98765 43210' });
    expect(calls[3].method).toBe('DELETE');
    expect(calls[3].headers.get('X-RAK')).toBe('1');
  });

  it("an admin's calls", async () => {
    const row = { user: { id: 'u 2', email: 'sam@example.com', name: 'Sam' }, plan: 'pro', plan_until: null, balance: 1, granted: 100, projects: 2 };
    const { calls } = mockFetch({
      'GET /api/admin/accounts': json({ accounts: [row] }),
      'POST /api/admin/accounts/u%202/plan': json({ account: row }),
      'POST /api/admin/accounts/u%202/credits': json({ account: row }),
    });
    expect(await getAdminAccounts()).toEqual([row]);
    expect((await giveAdminPlan('u 2', 'pro', 30)).account).toEqual(row);
    await giveAdminCredits('u 2', -5, 'Taken back');
    expect(calls[1].body).toEqual({ plan: 'pro', days: 30 });
    expect(calls[2].body).toEqual({ credits: -5, note: 'Taken back' });
  });
});

describe('the chat’s credits', () => {
  it('hands up what is left once the turn is charged, before or after done', async () => {
    const stream = sse([
      event('text', { delta: 'Hi.' }),
      event('done', { message: { id: 2, role: 'assistant', text: 'Hi.' } }),
      event('credits', { balance: 6.37, balance_words: '6.3' }),
    ]);
    mockFetch({ 'POST /api/projects/p1/messages': () => stream.response });
    const on = { onText: vi.fn(), onDone: vi.fn(), onCredits: vi.fn() };
    expect(await sendMessage('p1', 'Hi', on)).toEqual({ outcome: 'done' });
    expect(on.onCredits).toHaveBeenCalledWith({ balance: 6.37, balance_words: '6.3' });

    const before = sse([event('credits', { balance: -0.04 }), event('done', { message: null })]);
    mockFetch({ 'POST /api/projects/p1/messages': () => before.response });
    const later = { onCredits: vi.fn(), onDone: vi.fn() };
    await sendMessage('p1', 'Hi', later);
    // With no words, the number as the customer reads it: rounded down.
    expect(later.onCredits).toHaveBeenCalledWith({ balance: -0.04, balance_words: '-0.1' });
  });
});

describe("Razorpay's checkout", () => {
  let opened;
  beforeEach(() => {
    opened = null;
    window.Razorpay = vi.fn(function Razorpay(options) {
      this.handlers = {};
      this.on = (name, fn) => {
        this.handlers[name] = fn;
      };
      this.open = () => {
        opened = { options, checkout: this };
      };
    });
  });

  const routes = (verify = json({ account: accountBody({ plan: { id: 'pro', name: 'Pro' } }) })) => ({
    'POST /api/billing/checkout': json({
      order_id: 'order_9',
      key_id: 'rzp_live_x',
      amount_paise: 207680,
      currency: 'INR',
      name: 'RAK',
      description: 'Pro, one month',
      prefill: { email: 'rosie@example.com', name: 'Rosie' },
    }),
    'POST /api/billing/verify': verify,
  });

  it('opens on the order RAK made, and is checked by RAK once paid', async () => {
    const { calls } = mockFetch(routes());
    const paid = buy('pro_month');
    await vi.waitFor(() => expect(opened).not.toBeNull());
    expect(opened.options).toMatchObject({
      key: 'rzp_live_x',
      amount: 207680,
      currency: 'INR',
      name: 'RAK',
      order_id: 'order_9',
      prefill: { email: 'rosie@example.com', name: 'Rosie' },
    });
    opened.options.handler({ razorpay_payment_id: 'pay_9', razorpay_order_id: 'order_9', razorpay_signature: 'sig9' });
    const answer = await paid;
    expect(answer.status).toBe('paid');
    expect(answer.account.plan.id).toBe('pro');
    expect(calls.map((c) => c.url)).toEqual(['/api/billing/checkout', '/api/billing/verify']);
    expect(calls[1].body).toEqual({ order_id: 'order_9', payment_id: 'pay_9', signature: 'sig9' });
  });

  it('closed without paying is nothing; closed after a failed payment says why', async () => {
    mockFetch(routes());
    const closed = buy('pro_month');
    await vi.waitFor(() => expect(opened).not.toBeNull());
    opened.options.modal.ondismiss();
    expect(await closed).toEqual({ status: 'closed' });

    opened = null;
    const failed = buy('pro_month');
    await vi.waitFor(() => expect(opened).not.toBeNull());
    opened.checkout.handlers['payment.failed']({ error: { description: 'Your bank declined it.' } });
    opened.options.modal.ondismiss();
    await expect(failed).rejects.toMatchObject({ code: 'payment_failed', message: "The payment didn't go through: Your bank declined it." });
  });

  it("a payment RAK can't confirm is said", async () => {
    mockFetch(routes(json({ error: 'That payment could not be checked.', code: 'bad_signature' }, { status: 400 })));
    const paid = buy('pro_month');
    await vi.waitFor(() => expect(opened).not.toBeNull());
    opened.options.handler({ razorpay_payment_id: 'pay_9', razorpay_signature: 'forged' });
    await expect(paid).rejects.toMatchObject({ code: 'bad_signature', message: 'That payment could not be checked.' });
  });

  it('loads checkout.js once, from Razorpay', async () => {
    delete window.Razorpay;
    const loading = loadRazorpay();
    const script = document.head.querySelector(`script[src="${CHECKOUT_URL}"]`);
    expect(script).not.toBeNull();
    expect(loadRazorpay()).toBe(loading);
    window.Razorpay = function Razorpay() {};
    script.onload();
    expect(await loading).toBe(window.Razorpay);
    script.remove();
  });
});
