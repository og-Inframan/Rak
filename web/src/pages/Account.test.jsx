import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { resetRazorpayForTests } from '../api/razorpay.js';
import { RAK_EMAIL } from '../lib/plans.js';
import { GO_LIVE, USER, accountBody, json, mockFetch, plansBody, project, renderApp } from '../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
  delete window.Razorpay;
  resetRazorpayForTests();
});

const RECENT = [
  { at: new Date(Date.now() - 5 * 60e3).toISOString(), credits: 0.36, note: 'Planning chat', project_id: 'p1' },
  { at: new Date(Date.now() - 50 * 60e3).toISOString(), credits: 1.2, note: 'Building step 1', project_id: 'p1' },
  { at: new Date(Date.now() - 2 * 3600e3).toISOString(), credits: -5, note: 'Credits from RAK', project_id: '' },
];

function routes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/plans': json(plansBody()),
    'GET /api/account': json(accountBody({ recent: RECENT, apps: { count: 1, max: 1 } })),
    'GET /api/projects': json({ projects: [project()] }),
    ...extra,
  };
}

describe('the account page', () => {
  it('says the plan, when its credits come again, what is left and what it went on', async () => {
    mockFetch(routes());
    renderApp('/account');
    expect(await screen.findByRole('heading', { level: 1, name: 'Your plan and credits' })).toBeInTheDocument();
    const plan = within(await screen.findByRole('region', { name: 'Free' }));
    expect(plan.getByText('Free has no end date. It gives new credits each month.')).toBeInTheDocument();
    expect(await plan.findByText('Your next 8 credits come on 20 December. What is left now doesn’t carry over.')).toBeInTheDocument();
    expect(plan.getByText('Apps: 1 of 1, across your projects.')).toBeInTheDocument();

    // Granted against spent.
    const credits = within(screen.getByRole('region', { name: /credits left/ }));
    const meter = credits.getByRole('meter', { name: 'Credits left this month' });
    expect(meter).toHaveAttribute('aria-valuenow', '6.4');
    expect(meter).toHaveAttribute('aria-valuemax', '8');
    expect(meter).toHaveAttribute('aria-valuetext', '6.4 of 8 credits left');
    expect(credits.getByText('Used 1.6 of the 8 this month gave you.')).toBeInTheDocument();

    // The newest charges, in words, by their project's name.
    const recent = within(screen.getByRole('region', { name: 'What your credits went on' }));
    const rows = recent.getAllByRole('listitem');
    expect(rows).toHaveLength(3);
    expect(rows[0]).toHaveTextContent('Planning chat');
    expect(rows[0]).toHaveTextContent('0.4 credits');
    expect(await within(rows[1]).findByText(/Rosie's Bakery/)).toBeInTheDocument();
    expect(rows[1]).toHaveTextContent('1.2 credits');
    expect(rows[2]).toHaveTextContent('5.0 credits given');
  });

  it('a paid plan says when it ends, and what the next month gives after it', async () => {
    mockFetch(
      routes({
        'GET /api/account': json(accountBody({ plan: GO_LIVE, plan_until: '2026-12-10T00:00:00Z' })),
      }),
    );
    renderApp('/account');
    const plan = within(await screen.findByRole('region', { name: 'Go Live' }));
    expect(plan.getByText('Your Go Live plan lasts until 10 December. After that you are on Free, unless you buy more.')).toBeInTheDocument();
    // It ends before the next month starts: the next credits are Free's.
    expect(await plan.findByText('Your next 8 credits come on 20 December. What is left now doesn’t carry over.')).toBeInTheDocument();
  });

  it('with payments not open yet, says to write to RAK in place of buying', async () => {
    mockFetch(routes());
    renderApp('/account');
    const upgrade = within(await screen.findByRole('region', { name: 'Upgrade' }));
    expect(await upgrade.findByText('Go Live for a month')).toBeInTheDocument();
    expect(upgrade.getByText('Go Live for a year')).toBeInTheDocument();
    expect(upgrade.getByText('Pro for a month')).toBeInTheDocument();
    expect(upgrade.getByText('Done for you')).toBeInTheDocument();
    expect(upgrade.queryByRole('button', { name: /^Buy/ })).not.toBeInTheDocument();
    expect(upgrade.getByRole('link', { name: 'Write to us' })).toHaveAttribute('href', `mailto:${RAK_EMAIL}?subject=A%20RAK%20plan`);
  });

  it("buys a plan in Razorpay's window, and shows the plan and credits it gave", async () => {
    const pro = { ...GO_LIVE, id: 'pro', name: 'Pro', monthly_credits: 100 };
    const paidAccount = accountBody({
      plan: pro,
      plan_until: '2026-12-25T00:00:00Z',
      payments_ready: true,
      period: { starts_at: '2026-11-25T00:00:00Z', ends_at: '2026-12-25T00:00:00Z', granted: 100, spent: 0, balance: 100, balance_words: '100.0' },
    });
    let opened = null;
    window.Razorpay = vi.fn(function Razorpay(options) {
      this.on = () => {};
      this.open = () => {
        opened = options;
      };
    });
    const { calls } = mockFetch(
      routes({
        'GET /api/plans': json(plansBody({ payments_ready: true })),
        'GET /api/account': json(accountBody({ payments_ready: true })),
        'POST /api/billing/checkout': json({ order_id: 'order_1', key_id: 'rzp_live_k', amount_paise: 207680, currency: 'INR', name: 'RAK', description: 'Pro, one month', prefill: { email: USER.email } }),
        'POST /api/billing/verify': json({ account: paidAccount }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/account');
    expect(await screen.findByRole('link', { name: /6\.4 credits/ })).toBeInTheDocument();
    const upgrade = within(await screen.findByRole('region', { name: 'Upgrade' }));
    await user.click(await upgrade.findByRole('button', { name: 'Buy Pro for a month' }));

    await waitFor(() => expect(opened).not.toBeNull());
    expect(calls.find((c) => c.url === '/api/billing/checkout').body).toEqual({ product: 'pro_month' });
    expect(opened).toMatchObject({ key: 'rzp_live_k', order_id: 'order_1', amount: 207680, currency: 'INR' });
    opened.handler({ razorpay_payment_id: 'pay_1', razorpay_order_id: 'order_1', razorpay_signature: 's' });

    expect(await screen.findByRole('status')).toHaveTextContent('Thank you. You are on Pro until 25 December.');
    expect(calls.find((c) => c.url === '/api/billing/verify').body).toEqual({ order_id: 'order_1', payment_id: 'pay_1', signature: 's' });
    // The plan and the header change at once.
    expect(screen.getByRole('region', { name: 'Pro' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /100\.0 credits/ })).toBeInTheDocument();
  });

  it('a checkout RAK cannot start is said in place', async () => {
    mockFetch(
      routes({
        'GET /api/account': json(accountBody({ payments_ready: true })),
        'POST /api/billing/checkout': json({ error: 'Payments are not reachable right now. Try again soon.', code: 'gateway_unavailable' }, { status: 502 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/account');
    const upgrade = within(await screen.findByRole('region', { name: 'Upgrade' }));
    await user.click(await upgrade.findByRole('button', { name: 'Buy Go Live for a month' }));
    expect(await upgrade.findByRole('alert')).toHaveTextContent('Payments are not reachable right now. Try again soon.');
  });

  it('an account that does not load says so, with Try again', async () => {
    let n = 0;
    mockFetch(
      routes({
        'GET /api/account': () => (n++ < 2 ? json({ error: 'RAK is restarting.', code: 'unavailable' }, { status: 503 }) : json(accountBody())),
      }),
    );
    const user = userEvent.setup();
    renderApp('/account');
    expect(await screen.findByRole('alert')).toHaveTextContent('RAK is restarting.');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('region', { name: 'Free' })).toBeInTheDocument();
  });

  it("an admin's account links to every account, from the page and the menu", async () => {
    mockFetch(routes({ 'GET /api/account': json(accountBody({ admin: true })) }));
    const user = userEvent.setup();
    renderApp('/account');
    expect(await screen.findByRole('link', { name: 'See every account' })).toHaveAttribute('href', '/admin');
    await user.click(screen.getByRole('button', { name: /^Account:/ }));
    const menu = within(screen.getByRole('menu'));
    expect(menu.getByRole('menuitem', { name: 'Admin' })).toHaveAttribute('href', '/admin');
    expect(menu.getByRole('menuitem', { name: 'Your plan and credits' })).toHaveAttribute('href', '/account');
  });
});
