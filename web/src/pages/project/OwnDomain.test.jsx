import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { GO_LIVE, USER, accountBody, atPhoneWidth, json, mockFetch, project, renderApp } from '../../test/helpers.jsx';
import { DNS_POLL_MS, POLL_MS, appTitle, pollEvery } from './OwnDomain.jsx';

const LIVE = project({ status: 'live', live_url: 'https://web-rosies-bakery.example.live' });
const MAIN = { name: '', title: "Rosie's Bakery", url: 'https://web-rosies-bakery.example.live' };
const PARTNER = { name: 'partner', title: 'Partner app', url: 'https://partner-rosies-bakery.example.live' };

/** One of the project's domains, as the api writes it. */
function domain(overrides = {}) {
  return {
    id: 'd1',
    app: '',
    domain: 'rosiesbakery.in',
    state: 'dns',
    url: 'https://rosiesbakery.in',
    created_at: '2026-11-30T08:00:00Z',
    ...overrides,
  };
}

/** GET /api/projects/{id}/domains's answer, as the api writes it. */
function card(overrides = {}) {
  return {
    domains: {
      available: true,
      reason: '',
      max_per_app: 3,
      record: { type: 'A', values: ['34.100.1.2'] },
      apps: [MAIN],
      domains: [],
      ...overrides,
    },
  };
}

function routes(extra = {}, account = accountBody({ plan: GO_LIVE })) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/account': json(account),
    'GET /api/projects/p1': json({ project: LIVE, builds: [] }),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    'GET /api/projects/p1/android': json({ android: { available: false, reason: 'not_set_up', apps: [] } }),
    'GET /api/projects/p1/domains': json(card()),
    ...extra,
  };
}

const theCard = async () => within(await screen.findByRole('region', { name: 'Your own domain' }));

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('your own domain', () => {
  it('adds a domain and shows the record to set, with copy buttons', async () => {
    const { calls } = mockFetch(
      routes({
        'POST /api/projects/p1/domains': json({ ...card({ domains: [domain()] }), domain: domain() }, { status: 201 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/domain');
    const c = await theCard();
    await user.type(await c.findByLabelText('Add a domain'), ' RosiesBakery.in ');
    await user.click(c.getByRole('button', { name: 'Add' }));
    const add = calls.find((x) => x.method === 'POST' && x.url.endsWith('/domains'));
    expect(add.body).toEqual({ app: '', domain: 'RosiesBakery.in' });
    expect(add.headers.get('X-RAK')).toBe('1');

    const list = within(await c.findByRole('list', { name: 'Your domains' }));
    expect(list.getByText('Waiting for DNS')).toBeInTheDocument();
    const record = within(list.getByLabelText('DNS record 1 for rosiesbakery.in'));
    expect(record.getByText('A')).toBeInTheDocument();
    expect(record.getByText('34.100.1.2')).toBeInTheDocument();
    expect(record.getByText('rosiesbakery.in')).toBeInTheDocument();
    await user.click(record.getByRole('button', { name: 'Copy the value: 34.100.1.2' }));
    // userEvent's own clipboard, which it puts on the page.
    expect(await navigator.clipboard.readText()).toBe('34.100.1.2');
    expect(await record.findByRole('button', { name: 'Copy the value: 34.100.1.2' })).toHaveTextContent('Copied');
    expect(list.getByRole('button', { name: 'Check now' })).toBeInTheDocument();
  });

  it('says what is wrong with a domain before it is sent, and the api’s refusal under the field', async () => {
    const { calls } = mockFetch(
      routes({
        'POST /api/projects/p1/domains': json(
          { error: 'rosiesbakery.in is another app’s on RAK. If it is yours, write to RAK and say so.', code: 'domain_taken' },
          { status: 409 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/domain');
    const c = await theCard();
    const field = await c.findByLabelText('Add a domain');
    await user.type(field, 'rosies bakery');
    await user.click(c.getByRole('button', { name: 'Add' }));
    expect(c.getByText('Type the domain alone, like shop.example.com.')).toBeInTheDocument();
    expect(calls.some((x) => x.method === 'POST')).toBe(false);
    await user.clear(field);
    await user.type(field, 'rosiesbakery.in');
    await user.click(c.getByRole('button', { name: 'Add' }));
    expect(await c.findByText(/another app’s on RAK/)).toBeInTheDocument();
    expect(field).toHaveAttribute('aria-invalid', 'true');
  });

  it('follows a domain while it is on its way, and stops once it is live', async () => {
    let answer = card({ domains: [domain({ state: 'issuing' })] });
    const { calls } = mockFetch(routes({ 'GET /api/projects/p1/domains': () => json(answer) }));
    renderApp('/projects/p1/domain');
    const c = await theCard();
    expect(await c.findByText('Issuing certificate')).toBeInTheDocument();
    const reads = () => calls.filter((x) => x.method === 'GET' && x.url.endsWith('/domains')).length;
    const before = reads();
    answer = card({ domains: [domain({ state: 'connecting' })] });
    await waitFor(() => expect(c.getByText('Adding to your app')).toBeInTheDocument(), { timeout: POLL_MS + 2000 });
    answer = card({ domains: [domain({ state: 'live', live_at: '2026-11-30T08:20:00Z' })] });
    await waitFor(() => expect(c.getByText('Live')).toBeInTheDocument(), { timeout: POLL_MS + 2000 });
    expect(c.getByRole('link', { name: /rosiesbakery\.in/ })).toHaveAttribute('href', 'https://rosiesbakery.in/');
    const after = reads();
    expect(after).toBeGreaterThan(before);
    await new Promise((r) => setTimeout(r, POLL_MS + 500));
    expect(reads()).toBe(after);
  }, 20000);

  it('tries a failed certificate again, saying why it failed', async () => {
    const failed = domain({ state: 'failed', error: 'Its certificate could not be issued (the challenge timed out).' });
    const { calls } = mockFetch(
      routes({
        'GET /api/projects/p1/domains': json(card({ domains: [failed] })),
        'POST /api/projects/p1/domains/d1/retry': json(card({ domains: [domain({ state: 'issuing' })] })),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/domain');
    const c = await theCard();
    expect(await c.findByRole('alert')).toHaveTextContent('the challenge timed out');
    await user.click(c.getByRole('button', { name: 'Try again' }));
    expect(await c.findByText('Issuing certificate')).toBeInTheDocument();
    expect(calls.some((x) => x.method === 'POST' && x.url.endsWith('/d1/retry'))).toBe(true);
  });

  it('removes a domain once its owner says so', async () => {
    const { calls } = mockFetch(
      routes({
        'GET /api/projects/p1/domains': json(card({ domains: [domain({ state: 'live' })] })),
        'DELETE /api/projects/p1/domains/d1': json(card({ domains: [] })),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/domain');
    const c = await theCard();
    await user.click(await c.findByRole('button', { name: 'Remove' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Remove rosiesbakery.in?' }));
    await user.click(dialog.getByRole('button', { name: 'Keep it' }));
    expect(calls.some((x) => x.method === 'DELETE')).toBe(false);
    await user.click(c.getByRole('button', { name: 'Remove' }));
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(c.queryByRole('list', { name: 'Your domains' })).not.toBeInTheDocument());
    expect(calls.some((x) => x.method === 'DELETE' && x.url.endsWith('/domains/d1'))).toBe(true);
  });

  it('is locked on Free, naming the plan that has it', async () => {
    mockFetch(
      routes({
        'GET /api/projects/p1/domains': json(card({ available: false, reason: 'plan', plan: 'go_live', plan_name: 'Go Live', record: null })),
      }),
    );
    renderApp('/projects/p1/domain');
    const c = await theCard();
    expect(await c.findByText(/Go Live lets you serve your app at your own domain/)).toBeInTheDocument();
    expect(c.getByRole('link', { name: 'See the plans' })).toHaveAttribute('href', '/pricing');
    expect(c.queryByLabelText('Add a domain')).not.toBeInTheDocument();
  });

  it('puts a domain on any of the project’s apps', async () => {
    const { calls } = mockFetch(
      routes({
        'GET /api/projects/p1/domains': json(card({ apps: [MAIN, PARTNER], domains: [domain({ state: 'live' })] })),
        'POST /api/projects/p1/domains': json(
          { ...card({ apps: [MAIN, PARTNER], domains: [domain({ state: 'live' }), domain({ id: 'd2', app: 'partner', domain: 'partners.rosiesbakery.in' })] }) },
          { status: 201 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/domain');
    const c = await theCard();
    await user.click(within(await c.findByRole('group', { name: 'Which app' })).getByRole('button', { name: 'Partner app' }));
    await user.type(c.getByLabelText('A domain for Partner app'), 'partners.rosiesbakery.in');
    await user.click(c.getByRole('button', { name: 'Add' }));
    expect(calls.find((x) => x.method === 'POST').body).toEqual({ app: 'partner', domain: 'partners.rosiesbakery.in' });
    expect(await c.findByText('For Partner app')).toBeInTheDocument();
  });

  it('is not there before the app is live, and says quietly when it did not load', async () => {
    mockFetch(routes({ 'GET /api/projects/p1/domains': json({ error: 'Something went wrong at RAK.', code: 'internal' }, { status: 500 }) }));
    renderApp('/projects/p1/domain');
    const c = await theCard();
    expect(await c.findByText(/Your domains didn’t load/)).toBeInTheDocument();
    expect(c.queryByRole('alert')).not.toBeInTheDocument();
    expect(c.getByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });
});

describe('the card’s words', () => {
  it('polls quickly on the way, slowly while it waits for DNS, and not at all once settled', () => {
    expect(pollEvery([{ state: 'issuing' }, { state: 'dns' }])).toBe(POLL_MS);
    expect(pollEvery([{ state: 'dns' }])).toBe(DNS_POLL_MS);
    expect(pollEvery([{ state: 'live' }, { state: 'failed' }])).toBe(0);
    expect(pollEvery(undefined)).toBe(0);
  });

  it('names the main app by the project and another by its title', () => {
    expect(appTitle([MAIN, PARTNER], '')).toBe("Rosie's Bakery");
    expect(appTitle([MAIN, PARTNER], 'partner')).toBe('Partner app');
    expect(appTitle([MAIN], 'ghost')).toBe('ghost');
  });

  it('is not shown at all before the app is live, nor is its tile', async () => {
    const { calls } = mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'chatting' }), builds: [] }) }));
    renderApp('/projects/p1/domain');
    expect(await screen.findByRole('heading', { name: 'Here once your app is live' })).toBeInTheDocument();
    await act(async () => {});
    expect(screen.queryByRole('region', { name: 'Your own domain' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Your own domain' })).not.toBeInTheDocument();
    expect(calls.some((c) => c.url.includes('/domains'))).toBe(false);
  });
});

describe('your own domain’s place in the project', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('is a tile of a live app’s home on a phone, which opens it as a screen of its own', async () => {
    atPhoneWidth(390);
    mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const yourApp = within(await screen.findByRole('region', { name: 'Your app' }));
    await user.click(yourApp.getByRole('link', { name: 'Your own domain' }));
    expect(screen.getByTestId('location').textContent).toBe('/projects/p1/domain');
    expect(await screen.findByRole('heading', { level: 1, name: 'Your own domain' })).toHaveFocus();
    expect(await theCard()).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(screen.getByTestId('location').textContent).toBe('/projects/p1');
  });

  it('is in the side bar on a desktop, marked while it is open', async () => {
    mockFetch(routes());
    renderApp('/projects/p1/domain');
    await theCard();
    const nav = within(screen.getByRole('navigation', { name: 'Your project' }));
    expect(nav.getByRole('link', { name: 'Your own domain' })).toHaveAttribute('aria-current', 'page');
    expect(nav.getByRole('link', { name: 'Your own domain' })).toHaveAttribute('href', '/projects/p1/domain');
  });

  it('says so where own domains are not set up here and the app has none', async () => {
    mockFetch(routes({ 'GET /api/projects/p1/domains': json(card({ available: false, reason: 'not_set_up', record: null })) }));
    renderApp('/projects/p1/domain');
    expect(await screen.findByRole('heading', { name: 'Own domains aren’t set up here yet' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Your own domain' })).not.toBeInTheDocument();
  });

  it('says it comes once the app is live where the api says it is not', async () => {
    mockFetch(routes({ 'GET /api/projects/p1/domains': json(card({ available: false, reason: 'not_live', record: null })) }));
    renderApp('/projects/p1/domain');
    expect(await screen.findByRole('heading', { name: 'Here once your app is live' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Your own domain' })).not.toBeInTheDocument();
  });
});
