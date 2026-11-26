import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { resetRazorpayForTests } from '../../api/razorpay.js';
import { RAK_EMAIL } from '../../lib/plans.js';
import {
  GO_LIVE,
  PRO,
  STEPS,
  USER,
  accountBody,
  build,
  json,
  mockFetch,
  plansBody,
  project,
  renderApp,
  spec,
} from '../../test/helpers.jsx';
import { laterSteps, showsGoProNext } from './GoProNext.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
  delete window.Razorpay;
  resetRazorpayForTests();
});

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';
const DONE = build({ status: 'succeeded', stage: 'done', finished_at: '2026-11-25T08:40:00Z' });

function routes({ steps = STEPS, account = accountBody(), plans = plansBody(), body } = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/account': json(account),
    'GET /api/plans': json(plans),
    'GET /api/projects/p1': json(
      body ?? {
        project: project({ status: 'live', live_url: LIVE }),
        spec: spec({ status: 'accepted', steps }),
        builds: [DONE],
      },
    ),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    'GET /api/projects/p1/test-numbers': json({ numbers: [], max: 10, phone_codes: false }),
  };
}

const stateOf = () => screen.findByRole('complementary', { name: 'Your app' });

describe('What Go Pro builds next, after a Free build', () => {
  it("lists the plan's later steps, each locked, what Pro makes better and its price", async () => {
    mockFetch(routes());
    renderApp('/projects/p1');
    const state = await stateOf();
    const card = within(await within(state).findByRole('region', { name: 'What Go Pro builds next' }));
    expect(card.getByText(/Rosie's Bakery’s first version is live\. The rest of your plan is ready, and Pro builds every step of it:/)).toBeInTheDocument();

    // The steps after the first, each in a line, waiting for Pro; not the step that is live.
    const steps = card.getByRole('list', { name: 'Your plan’s next steps' });
    const lines = within(steps).getAllByRole('listitem');
    expect(lines.map((l) => l.textContent)).toEqual([
      '2List your shop, step 2: waits for Pro',
      '3The admin page, step 3: waits for Pro',
    ]);
    expect(within(steps).queryByText('Browse shops')).not.toBeInTheDocument();

    // What is better, from the plans' numbers, and the prices as plans.js says them.
    expect(await card.findByRole('heading', { name: 'Better on Pro' })).toBeInTheDocument();
    for (const line of [
      'The best builders, for a fuller, more finished app',
      'Three designs to choose from',
      'Every step of your plan built, up to six, each live as it’s made',
      'Always on: your app opens at once, and never sleeps',
      'Real phone sign-in codes by SMS',
    ]) {
      expect(card.getByText(line)).toBeInTheDocument();
    }
    expect(card.getByText('Pro is ₹1,760 + GST a month.')).toBeInTheDocument();
    expect(card.getByText('Only want it always on, with real phone sign-in? Go Live is ₹499 + GST a month.')).toBeInTheDocument();

    // Paying online isn't open yet: write to RAK in its place.
    expect(card.queryByRole('button', { name: 'Go Pro' })).not.toBeInTheDocument();
    expect(card.getByRole('link', { name: 'Write to us' })).toHaveAttribute(
      'href',
      `mailto:${RAK_EMAIL}?subject=${encodeURIComponent("Go Pro for Rosie's Bakery")}`,
    );
    expect(card.getByRole('link', { name: 'Compare the plans' })).toHaveAttribute('href', '/pricing');
  });

  it('a plan of one step: what Pro would add, in general', async () => {
    mockFetch(routes({ steps: [STEPS[0]] }));
    renderApp('/projects/p1');
    const card = within(await within(await stateOf()).findByRole('region', { name: 'What Go Pro builds next' }));
    expect(
      await card.findByText(
        'Your app is live, made in one step. Pro plans what your business needs next, in up to six steps, and builds every one, each live as soon as it’s made.',
      ),
    ).toBeInTheDocument();
    expect(card.queryByRole('list', { name: 'Your plan’s next steps' })).not.toBeInTheDocument();
    expect(await card.findByText('Pro is ₹1,760 + GST a month.')).toBeInTheDocument();
  });

  it("an older plan with no steps says the same, and a plan that didn't load says so", async () => {
    let n = 0;
    const r = routes({ steps: [] });
    r['GET /api/plans'] = () => (++n === 1 ? json({ error: 'RAK is not reachable.', code: 'down' }, { status: 503 }) : json(plansBody()));
    mockFetch(r);
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const card = within(await within(await stateOf()).findByRole('region', { name: 'What Go Pro builds next' }));
    expect(card.getByText(/Your app is live, made in one step\. Pro plans what your business needs next/)).toBeInTheDocument();
    // Said quietly: an offer that didn't load is no alarm.
    expect(await card.findByText(/What Pro gives and costs didn’t load\./)).toBeInTheDocument();
    expect(card.queryByRole('alert')).not.toBeInTheDocument();
    await user.click(card.getByRole('button', { name: 'Try again' }));
    expect(await card.findByText('Pro is ₹1,760 + GST a month.')).toBeInTheDocument();
  });

  it('Go Pro opens the checkout, and once paid the card thanks them in its place', async () => {
    const paid = accountBody({ plan: PRO, plan_until: '2026-12-25T00:00:00Z', payments_ready: true });
    let opened = null;
    window.Razorpay = vi.fn(function Razorpay(options) {
      this.on = () => {};
      this.open = () => {
        opened = options;
      };
    });
    const r = routes({ account: accountBody({ payments_ready: true }), plans: plansBody({ payments_ready: true }) });
    r['POST /api/billing/checkout'] = json({ order_id: 'order_1', key_id: 'rzp_k', amount_paise: 207680, currency: 'INR', name: 'RAK', description: 'Pro, one month', prefill: {} });
    r['POST /api/billing/verify'] = json({ account: paid });
    const { calls } = mockFetch(r);
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const state = await stateOf();
    const card = within(await within(state).findByRole('region', { name: 'What Go Pro builds next' }));
    expect(await card.findByRole('button', { name: 'Go Live' })).toBeInTheDocument();
    expect(card.queryByRole('link', { name: 'Write to us' })).not.toBeInTheDocument();
    await user.click(card.getByRole('button', { name: 'Go Pro' }));
    await waitFor(() => expect(opened).not.toBeNull());
    expect(calls.find((c) => c.url === '/api/billing/checkout').body).toEqual({ product: 'pro_month' });
    opened.handler({ razorpay_payment_id: 'pay_1', razorpay_signature: 's' });

    expect(await within(state).findByText('Thank you. You’re on Pro now. Tell the planner when you’d like the next step built.')).toBeInTheDocument();
    expect(within(state).queryByRole('region', { name: 'What Go Pro builds next' })).not.toBeInTheDocument();
    // The header's credits follow the account as it is now.
    expect(screen.getByRole('link', { name: /6\.4 credits/ })).toBeInTheDocument();
  });

  it('shows nothing on a paid plan', async () => {
    for (const plan of [PRO, GO_LIVE]) {
      const { calls, fn } = mockFetch(routes({ account: accountBody({ plan }) }));
      const { unmount } = renderApp('/projects/p1');
      const state = await stateOf();
      expect(await within(state).findByRole('heading', { name: 'Your app is live' })).toBeInTheDocument();
      expect(within(state).queryByRole('region', { name: 'What Go Pro builds next' })).not.toBeInTheDocument();
      expect(calls.some((c) => c.url === '/api/plans')).toBe(false);
      unmount();
      fn.mockClear();
    }
  });

  it('shows nothing while a build runs, or after one that failed', async () => {
    const running = build({ status: 'running', stage: 'run' });
    mockFetch({
      ...routes({
        body: {
          project: project({ status: 'building' }),
          spec: spec({ status: 'accepted', steps: STEPS }),
          build: running,
          builds: [running],
        },
      }),
      'GET /api/projects/p1/builds/b1/events': json({ build: running, events: [] }),
    });
    const { unmount } = renderApp('/projects/p1');
    const state = await stateOf();
    expect(await within(state).findByRole('heading', { name: /Step 1 of 3/ })).toBeInTheDocument();
    expect(within(state).queryByRole('region', { name: 'What Go Pro builds next' })).not.toBeInTheDocument();
    unmount();
  });
});

describe('when the next steps show', () => {
  const free = accountBody().plan;
  const live = project({ status: 'live', live_url: LIVE });
  const accepted = spec({ status: 'accepted', steps: STEPS });

  it('on Free, once the build is done and the app live', () => {
    expect(showsGoProNext({ plan: free, project: live, spec: accepted, build: DONE })).toBe(true);
    expect(showsGoProNext({ plan: PRO, project: live, spec: accepted, build: DONE })).toBe(false);
    expect(showsGoProNext({ plan: GO_LIVE, project: live, spec: accepted, build: DONE })).toBe(false);
    expect(showsGoProNext({ plan: null, project: live, spec: accepted, build: DONE })).toBe(false);
    expect(showsGoProNext({ plan: free, project: project(), spec: accepted, build: DONE })).toBe(false);
    expect(showsGoProNext({ plan: free, project: live, spec: spec(), build: DONE })).toBe(false);
    expect(showsGoProNext({ plan: free, project: live, spec: accepted, build: build({ status: 'running' }) })).toBe(false);
    expect(showsGoProNext({ plan: free, project: live, spec: accepted, build: build({ status: 'failed' }) })).toBe(false);
    expect(showsGoProNext({ plan: free, project: { ...live, status: 'failed' }, spec: accepted, build: DONE })).toBe(false);
    // A change waiting for the customer comes first; one being built or done does not hide it.
    expect(showsGoProNext({ plan: free, project: live, spec: accepted, build: DONE, change: { status: 'proposed' } })).toBe(false);
    expect(showsGoProNext({ plan: free, project: live, spec: accepted, build: DONE, change: { status: 'done' } })).toBe(true);
  });

  it("names the plan's steps after the first", () => {
    expect(laterSteps(accepted)).toEqual([
      { n: 2, title: 'List your shop' },
      { n: 3, title: 'The admin page' },
    ]);
    expect(laterSteps(spec({ steps: [STEPS[0]] }))).toEqual([]);
    expect(laterSteps(spec())).toEqual([]);
  });
});
