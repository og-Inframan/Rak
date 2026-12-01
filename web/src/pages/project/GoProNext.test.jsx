import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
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
import { showsGoProNext, stepsWaitingForCredits } from './GoProNext.jsx';
import { LOCKED_PAGE_HEIGHT, PREVIEW_POLL_MS, UNLOCK_PATH } from './cards/LockedDesigns.jsx';

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  delete window.Razorpay;
  resetRazorpayForTests();
});

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';
const DONE = build({ status: 'succeeded', stage: 'done', finished_at: '2026-11-25T08:40:00Z' });

function routes({ steps = STEPS, account = accountBody(), plans = plansBody(), body, preview, canMake = false, make } = {}) {
  return {
    ...(preview === undefined
      ? {}
      : { 'GET /api/projects/p1/pro-preview': typeof preview === 'function' ? preview : json({ preview, can_make: canMake }) }),
    ...(make === undefined ? {} : { 'POST /api/projects/p1/pro-preview': make }),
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

/** What the page shows now: Go Pro's own screen, or home. */
const stateOf = async () => {
  await waitFor(() => expect(document.querySelector('.project-main')).not.toBeNull());
  return document.querySelector('.project-main');
};

describe('What Pro adds, after a Free build', () => {
  it('says every step is built, what Pro makes better and its price, and names no step waiting for Pro', async () => {
    mockFetch(routes());
    renderApp('/projects/p1/go-pro');
    const state = await stateOf();
    const card = within(await within(state).findByRole('region', { name: 'What Pro adds' }));
    expect(
      card.getByText(
        "Rosie's Bakery is live. All three steps are built. Every plan builds every step of your plan, and every change, as far as its credits go. Pro gives you more credits, and more besides.",
      ),
    ).toBeInTheDocument();
    // No plan holds steps back: nothing waits for Pro.
    expect(card.queryByText(/Waiting for Pro|waits for Pro/)).not.toBeInTheDocument();
    expect(card.queryByRole('list', { name: 'Your plan’s next steps' })).not.toBeInTheDocument();

    // What is better, from the plans' numbers, and the prices as plans.js says them.
    expect(await card.findByRole('heading', { name: 'Better on Pro' })).toBeInTheDocument();
    const gains = within(card.getByRole('heading', { name: 'Better on Pro' }).parentElement).getAllByRole('listitem');
    expect(gains.map((g) => g.textContent)).toEqual([
      '100 credits a month, where Free gives 8: more of your app built, and more changes',
      'The best builders, for a fuller, more finished app',
      'Three designs to choose from',
      'Always on: your app opens at once, and never sleeps',
      'Real phone sign-in codes by SMS',
      'Up to three apps',
    ]);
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

  it('steps still to build when the credits ran out: the next builds once credits come', async () => {
    const first = build({ id: 'b1', step: 1, status: 'succeeded', stage: 'done', created_at: '2026-11-25T08:20:00Z' });
    const second = build({
      id: 'b2',
      kind: 'step',
      step: 2,
      status: 'failed',
      stage: 'repo',
      created_at: '2026-11-25T08:40:00Z',
      error: 'out_of_credits: The builder needs 2 credits to start, and 0.4 are left.',
    });
    mockFetch({
      ...routes({
        body: { project: project({ status: 'live', live_url: LIVE }), spec: spec({ status: 'accepted', steps: STEPS }), builds: [second, first] },
      }),
      'GET /api/projects/p1/builds/b2/events': json({ build: second, events: [] }),
    });
    const user = userEvent.setup();
    renderApp('/projects/p1/go-pro');
    const state = await stateOf();
    const card = within(await within(state).findByRole('region', { name: 'What Pro adds' }));
    expect(card.getByText('Waiting for credits')).toBeInTheDocument();
    expect(
      card.getByText("Rosie's Bakery has step 1 of 3 live. The rest is built as far as your credits go, and they’ve run out for now."),
    ).toBeInTheDocument();
    expect(
      card.getByText(
        /^Step 2, List your shop, builds once credits come: your next 8 credits on 20 December, or at once with a plan that has more\.$/,
      ),
    ).toBeInTheDocument();
    expect(await card.findByText('Pro is ₹1,760 + GST a month.')).toBeInTheDocument();
    // Home's live card says the same of the step, and the build's failure is the credits'.
    await user.click(within(screen.getByRole('navigation', { name: 'Your project' })).getByRole('link', { name: 'Home' }));
    const home = await screen.findByRole('region', { name: 'Home' });
    const steps = within(home).getAllByRole('listitem').filter((li) => li.classList.contains('live-step'));
    expect(steps.map((li) => li.querySelector('.live-step-state').textContent)).toEqual(['Live', 'Waits for credits', 'Later']);
    expect(within(home).getByText('Step 1 of 3 is live. Step 2 builds once credits come.')).toBeInTheDocument();
    expect(within(home).getByRole('heading', { name: 'The build needs more credits' })).toBeInTheDocument();
    expect(within(home).getByText(/What’s left is built once credits come: your next month’s, or a plan with more\./)).toBeInTheDocument();
  });

  it("an app of one step says it's live, and a plan that didn't load says so", async () => {
    let n = 0;
    const r = routes({ steps: [] });
    r['GET /api/plans'] = () => (++n === 1 ? json({ error: 'RAK is not reachable.', code: 'down' }, { status: 503 }) : json(plansBody()));
    mockFetch(r);
    const user = userEvent.setup();
    renderApp('/projects/p1/go-pro');
    const card = within(await within(await stateOf()).findByRole('region', { name: 'What Pro adds' }));
    expect(card.getByText(/^Rosie's Bakery is live\. Every plan builds every step of your plan/)).toBeInTheDocument();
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
    renderApp('/projects/p1/go-pro');
    const state = await stateOf();
    const card = within(await within(state).findByRole('region', { name: 'What Pro adds' }));
    expect(await card.findByRole('button', { name: 'Go Live' })).toBeInTheDocument();
    expect(card.queryByRole('link', { name: 'Write to us' })).not.toBeInTheDocument();
    await user.click(card.getByRole('button', { name: 'Go Pro' }));
    await waitFor(() => expect(opened).not.toBeNull());
    expect(calls.find((c) => c.url === '/api/billing/checkout').body).toEqual({ product: 'pro_month' });
    opened.handler({ razorpay_payment_id: 'pay_1', razorpay_signature: 's' });

    expect(await within(state).findByText('Thank you. You’re on Pro now.')).toBeInTheDocument();
    expect(within(state).queryByRole('region', { name: 'What Pro adds' })).not.toBeInTheDocument();
    // The header's credits follow the account as it is now.
    expect(screen.getByRole('link', { name: /6\.4 credits/ })).toBeInTheDocument();
  });

  it('shows nothing on a paid plan', async () => {
    for (const plan of [PRO, GO_LIVE]) {
      const { calls, fn } = mockFetch(routes({ account: accountBody({ plan }) }));
      const { unmount } = renderApp('/projects/p1');
      const state = await stateOf();
      expect(await within(state).findByRole('heading', { name: 'Your app is live' })).toBeInTheDocument();
      expect(within(state).queryByRole('region', { name: 'What Pro adds' })).not.toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'Go Pro' })).not.toBeInTheDocument();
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
    expect(within(state).queryByRole('region', { name: 'What Pro adds' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Go Pro' })).not.toBeInTheDocument();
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

  it('also once the next step waits for credits, but not after a build that failed otherwise', () => {
    const credits = build({ status: 'failed', error: 'out_of_credits: The builder needs 2 credits to start.' });
    expect(showsGoProNext({ plan: free, project: live, spec: accepted, build: credits })).toBe(true);
    expect(showsGoProNext({ plan: PRO, project: live, spec: accepted, build: credits })).toBe(false);
    expect(showsGoProNext({ plan: free, project: live, spec: accepted, build: build({ status: 'failed', error: 'It broke.' }) })).toBe(false);
  });

  it('names the steps that wait for credits, and none otherwise', () => {
    const steps = [
      { n: 1, title: 'Browse shops', state: 'live' },
      { n: 2, title: 'List your shop', state: 'waiting' },
      { n: 3, title: 'The admin page', state: 'later' },
    ];
    const credits = build({ status: 'failed', error: 'out_of_credits: The builder needs 2 credits to start.' });
    expect(stepsWaitingForCredits(steps, credits).map((s) => s.n)).toEqual([2, 3]);
    expect(stepsWaitingForCredits(steps, DONE)).toEqual([]);
    expect(stepsWaitingForCredits(null, credits)).toEqual([]);
  });
});

const SAFFRON = { name: 'Saffron Market', mood: 'Warm and bright.', colors: {}, fonts: {} };

function proDesign(index, name, idea) {
  return { index, name, idea, palette: SAFFRON, preview: 'pro', locked: true, has_html: true };
}

const READY = {
  status: 'ready',
  wanted: 2,
  palette: SAFFRON,
  designs: [proDesign(0, 'Gallery first', 'The cakes large, one after another.'), proDesign(1, 'Order first', 'The order form at the top.')],
};

async function settle() {
  for (let i = 0; i < 5; i++) {
    await act(async () => {
      await new Promise((resolve) => setImmediate(resolve));
    });
  }
}

async function goProCard() {
  return within(await within(await stateOf()).findByRole('region', { name: 'What Pro adds' }));
}

describe("Pro's designs of the app, in What Pro adds", () => {
  it('shows both designs whole and locked, each with the Pro badge and Unlock with Pro, and nothing to build with', async () => {
    mockFetch(routes({ preview: READY }));
    const user = userEvent.setup();
    renderApp('/projects/p1/go-pro');
    const card = await goProCard();
    const row = await card.findByRole('list', { name: 'Pro’s designs of your app, locked' });
    expect(card.getByRole('heading', { name: 'Designs Pro made of your app' })).toBeInTheDocument();
    expect(card.getByText(/drew your app’s home screen in Saffron Market, the colours you chose\. They’re locked/)).toBeInTheDocument();
    const designs = within(row).getAllByRole('listitem');
    expect(designs).toHaveLength(2);
    designs.forEach((item, i) => {
      const d = within(item);
      const name = READY.designs[i].name;
      expect(d.getByRole('heading', { name })).toBeInTheDocument();
      expect(d.getByText(READY.designs[i].idea)).toBeInTheDocument();
      expect(d.getByText('Pro')).toBeInTheDocument();
      // Drawn whole, not blurred or cut: the design's own page, in a frame
      // that takes no pointer and no focus.
      const wrapper = d.getByTestId('locked-frame');
      expect(wrapper).toHaveAttribute('inert');
      const frame = wrapper.querySelector('iframe');
      expect(frame).toHaveAttribute('src', `/api/projects/p1/pro-preview/designs/${i}`);
      expect(frame).toHaveAttribute('sandbox', '');
      expect(frame).toHaveAttribute('tabindex', '-1');
      expect(d.getByRole('link', { name: 'Unlock with Pro' })).toHaveAttribute('href', UNLOCK_PATH);
      expect(d.queryByRole('button', { name: /Build with this design/ })).not.toBeInTheDocument();
    });
    expect(UNLOCK_PATH).toBe('/account');

    // Larger: the whole page, in a box that scrolls; the page itself inert;
    // Unlock with Pro, and still nothing to build with.
    await user.click(within(designs[1]).getByRole('button', { name: 'View larger' }));
    const dialog = await screen.findByRole('dialog', { name: 'Order first' });
    const page = within(dialog).getByRole('region', { name: 'Order first, the whole page' });
    const inner = page.firstElementChild;
    expect(inner).toHaveAttribute('inert');
    expect(inner.querySelector('iframe')).toHaveAttribute('src', '/api/projects/p1/pro-preview/designs/1');
    expect(inner.querySelector('iframe')).toHaveStyle({ height: `${LOCKED_PAGE_HEIGHT}px` });
    expect(within(dialog).getByRole('link', { name: 'Unlock with Pro' })).toHaveAttribute('href', UNLOCK_PATH);
    expect(within(dialog).queryByRole('button', { name: /Build with this design/ })).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());

    // Unlock with Pro goes to where plans are bought.
    await user.click(within(designs[0]).getByRole('link', { name: 'Unlock with Pro' }));
    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent(UNLOCK_PATH));
  });

  it('shows a place for each design while they are made, and fills them as they come', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    let now = { status: 'making', wanted: 2, palette: SAFFRON, designs: [] };
    const { calls } = mockFetch(routes({ preview: () => json({ preview: now }) }));
    renderApp('/projects/p1/go-pro');
    await settle();
    await settle();
    const card = within(within(document.querySelector('.project-main')).getByRole('region', { name: 'What Pro adds' }));
    const row = card.getByRole('list', { name: 'Pro’s designs of your app, locked' });
    expect(within(row).getAllByRole('listitem', { name: /being made/ })).toHaveLength(2);
    expect(within(row).getAllByText('Pro designs are being made…')).toHaveLength(2);
    expect(card.getByText(/is drawing your app’s home screen in Saffron Market/)).toBeInTheDocument();
    expect(card.queryByRole('link', { name: 'Unlock with Pro' })).not.toBeInTheDocument();

    // Read again every PREVIEW_POLL_MS while it is made.
    expect(PREVIEW_POLL_MS).toBe(6000);
    const reads = () => calls.filter((c) => c.url === '/api/projects/p1/pro-preview').length;
    const before = reads();
    now = { ...now, designs: [READY.designs[0]] };
    await act(async () => {
      await vi.advanceTimersByTimeAsync(PREVIEW_POLL_MS);
    });
    await settle();
    expect(reads()).toBe(before + 1);
    expect(within(row).getByRole('heading', { name: 'Gallery first' })).toBeInTheDocument();
    expect(within(row).getAllByRole('listitem', { name: /being made/ })).toHaveLength(1);

    now = READY;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(PREVIEW_POLL_MS);
    });
    await settle();
    expect(within(row).getByRole('heading', { name: 'Order first' })).toBeInTheDocument();
    expect(within(row).queryByRole('listitem', { name: /being made/ })).not.toBeInTheDocument();
    // Made: it is read no more.
    const done = reads();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(PREVIEW_POLL_MS * 3);
    });
    await settle();
    expect(reads()).toBe(done);
  });

  it('a project with no preview shows the card as it was', async () => {
    for (const preview of [null, { status: 'failed', wanted: 2, palette: SAFFRON, designs: [] }]) {
      mockFetch(routes({ preview }));
      const { unmount } = renderApp('/projects/p1/go-pro');
      const card = await goProCard();
      expect(await card.findByText('Pro is ₹1,760 + GST a month.')).toBeInTheDocument();
      expect(card.queryByRole('list', { name: 'Pro’s designs of your app, locked' })).not.toBeInTheDocument();
      expect(card.queryByRole('link', { name: /Unlock with Pro/ })).not.toBeInTheDocument();
      expect(card.queryByText('Pro')).not.toBeInTheDocument();
      unmount();
    }
  });

  it('a preview that could not be read shows the card as it was', async () => {
    mockFetch(routes({ preview: () => json({ error: 'RAK is not reachable.', code: 'down' }, { status: 503 }) }));
    renderApp('/projects/p1/go-pro');
    const card = await goProCard();
    expect(await card.findByText('Pro is ₹1,760 + GST a month.')).toBeInTheDocument();
    expect(card.queryByRole('list', { name: 'Pro’s designs of your app, locked' })).not.toBeInTheDocument();
    expect(card.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('the preview API reads the preview, or null, and whether one can be made', async () => {
    const { getProPreview, makeProPreview, proPreviewDesignURL } = await import('../../api/rak.js');
    const { calls } = mockFetch({
      'GET /api/projects/p1/pro-preview': json({ preview: READY, can_make: false }),
      'GET /api/projects/p2/pro-preview': json({ preview: null, can_make: true }),
      'GET /api/projects/p3/pro-preview': json({ preview: null }),
      'POST /api/projects/p2/pro-preview': json({ preview: MAKING, can_make: false }),
    });
    expect(await getProPreview('p1')).toEqual({ preview: READY, canMake: false });
    expect(await getProPreview('p2')).toEqual({ preview: null, canMake: true });
    expect(await getProPreview('p3')).toEqual({ preview: null, canMake: false });
    expect(await makeProPreview('p2')).toEqual(MAKING);
    expect(calls.find((c) => c.method === 'POST').url).toBe('/api/projects/p2/pro-preview');
    expect(proPreviewDesignURL('p 1', 1)).toBe('/api/projects/p%201/pro-preview/designs/1');
  });
});

const MAKING = { status: 'making', wanted: 2, palette: SAFFRON, designs: [] };
const ASK = 'See what Pro would design for your app';

describe("Asking for Pro's designs, in What Pro adds", () => {
  it('offers the button only where the api says one can be made', async () => {
    for (const [preview, canMake, shown] of [
      [null, true, true],
      [null, false, false],
      [READY, false, false],
      [MAKING, false, false],
    ]) {
      mockFetch(routes({ preview, canMake }));
      const { unmount } = renderApp('/projects/p1/go-pro');
      const card = await goProCard();
      expect(await card.findByText('Pro is ₹1,760 + GST a month.')).toBeInTheDocument();
      if (shown) {
        expect(await card.findByRole('button', { name: ASK })).toBeInTheDocument();
        expect(card.getByRole('heading', { name: 'Designs Pro would make of your app' })).toBeInTheDocument();
      } else {
        expect(card.queryByRole('button', { name: ASK })).not.toBeInTheDocument();
        expect(card.queryByRole('heading', { name: 'Designs Pro would make of your app' })).not.toBeInTheDocument();
      }
      unmount();
    }
  });

  it('asks when tapped, then shows a place for each design while they are made, and fills them', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    let now = null;
    const { calls } = mockFetch(
      routes({
        preview: () => json({ preview: now, can_make: now === null }),
        make: () => {
          now = MAKING;
          return json({ preview: MAKING, can_make: false });
        },
      }),
    );
    renderApp('/projects/p1/go-pro');
    await settle();
    await settle();
    const card = within(within(document.querySelector('.project-main')).getByRole('region', { name: 'What Pro adds' }));
    const reads = () => calls.filter((c) => c.method === 'GET' && c.url === '/api/projects/p1/pro-preview').length;
    // Nothing is made, or read again, until it is asked for.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(PREVIEW_POLL_MS * 2);
    });
    await settle();
    expect(reads()).toBe(1);
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0);

    await act(async () => {
      card.getByRole('button', { name: ASK }).click();
    });
    await settle();
    const posts = calls.filter((c) => c.method === 'POST');
    expect(posts).toHaveLength(1);
    expect(posts[0].url).toBe('/api/projects/p1/pro-preview');
    expect(posts[0].headers.get('X-RAK')).toBe('1');
    expect(card.queryByRole('button', { name: ASK })).not.toBeInTheDocument();
    const row = card.getByRole('list', { name: 'Pro’s designs of your app, locked' });
    expect(within(row).getAllByRole('listitem', { name: /being made/ })).toHaveLength(2);
    expect(card.getByText(/is drawing your app’s home screen in Saffron Market/)).toBeInTheDocument();

    // Read again every PREVIEW_POLL_MS until it is made.
    now = READY;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(PREVIEW_POLL_MS);
    });
    await settle();
    expect(reads()).toBe(2);
    expect(within(row).getByRole('heading', { name: 'Gallery first' })).toBeInTheDocument();
    expect(within(row).getByRole('heading', { name: 'Order first' })).toBeInTheDocument();
    expect(within(row).queryByRole('listitem', { name: /being made/ })).not.toBeInTheDocument();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(PREVIEW_POLL_MS * 3);
    });
    await settle();
    expect(reads()).toBe(2);
  });

  it('says why it was refused, and offers it no more', async () => {
    mockFetch(
      routes({
        preview: null,
        canMake: true,
        make: () => json({ error: 'RAK isn’t making Pro designs for more apps right now.', code: 'pro_previews_full' }, { status: 409 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/go-pro');
    const card = await goProCard();
    await user.click(await card.findByRole('button', { name: ASK }));
    expect(await card.findByRole('alert')).toHaveTextContent('RAK isn’t making Pro designs for more apps right now.');
    expect(card.queryByRole('button', { name: ASK })).not.toBeInTheDocument();
    expect(card.queryByRole('list', { name: 'Pro’s designs of your app, locked' })).not.toBeInTheDocument();
  });
});
