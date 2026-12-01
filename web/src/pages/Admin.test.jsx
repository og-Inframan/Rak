import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { accountBody, json, mockFetch, renderApp } from '../test/helpers.jsx';
import { ROSIE, SAM, accountsPage, adminRoutes, atPhoneWidth } from '../test/adminFixtures.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

/** A person's page, as GET /api/admin/accounts/{id} answers it. */
function person(account = ROSIE, overrides = {}) {
  return {
    account,
    period: { starts_at: '2026-11-20T00:00:00Z', ends_at: '2026-12-20T00:00:00Z', granted: account.granted, spent: -3.8, work: 1.2, given: 5, balance: account.balance, balance_words: '6.3' },
    ledger: [
      { id: 2, at: '2026-11-26T10:00:00Z', credits: -5, ref: 'admin', note: 'Sorry about the outage', reason: 'Tuesday’s outage', admin_email: 'boss@rak.example' },
      { id: 1, at: '2026-11-25T10:00:00Z', credits: 1.2, ref: 'build_run', note: 'Building step 1', project_id: 'p1', project_name: "Rosie's Bakery" },
    ],
    ledger_more: false,
    payments: [{ id: 'pay1', product: 'go_live_month', product_name: 'Go Live, one month', amount_paise: 58882, gst_paise: 8982, status: 'paid', order_id: 'order_9', created_at: '2026-11-22T10:00:00Z', paid_at: '2026-11-22T10:01:00Z' }],
    projects: [{ id: 'p1', name: "Rosie's Bakery", slug: 'rosies-bakery', status: 'live', state: 'live', live_url: 'https://web-rosies.prod.inframan.live', created_at: '2026-11-21T10:00:00Z' }],
    audit: [{ id: 7, at: '2026-11-26T10:00:00Z', admin_email: 'boss@rak.example', action: 'credits.give', user_id: account.user.id, reason: 'Tuesday’s outage', details: { credits: 5, note: 'Sorry about the outage' } }],
    ...overrides,
  };
}

function routes(extra = {}) {
  return adminRoutes({
    'GET /api/admin/accounts': json(accountsPage()),
    'GET /api/admin/accounts/u1': json(person()),
    'GET /api/admin/accounts/u2': json(person(SAM, { ledger: [], payments: [], projects: [], audit: [] })),
    ...extra,
  });
}

const row = (email) => screen.getByText(email).closest('li');

describe('the accounts list', () => {
  it('lists every account with its plan, credits, when it came and was last seen, and finds one', async () => {
    const { calls } = mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/admin/accounts');
    expect(await screen.findByRole('heading', { level: 1, name: 'Accounts' })).toBeInTheDocument();
    const list = within(await screen.findByRole('list', { name: 'Accounts' }));
    expect(list.getAllByRole('listitem')).toHaveLength(2);
    const rosie = within(row('rosie@example.com'));
    expect(rosie.getByRole('link', { name: 'Rosie Baker' })).toHaveAttribute('href', '/admin/accounts/u1');
    expect(rosie.getByText('Free')).toBeInTheDocument();
    expect(rosie.getByText('6.3 of 8')).toBeInTheDocument();
    expect(rosie.getByText('2 h ago')).toBeInTheDocument();
    expect(rosie.getByText('Google')).toBeInTheDocument();
    // A plan's limit counts apps across the projects, and the projects apart.
    expect(rosie.getByText('1 of 1')).toBeInTheDocument();
    const sam = within(screen.getByRole('link', { name: 'sam@example.com' }).closest('li'));
    expect(sam.getByText('Pro')).toBeInTheDocument();
    expect(sam.getByText('until 24 December')).toBeInTheDocument();
    expect(sam.getByText('-0.4 of 100')).toBeInTheDocument();
    expect(sam.getByText('Never')).toBeInTheDocument();
    expect(sam.getByText('3 of 3')).toHaveClass('is-out');
    expect(sam.getByText('Projects').nextElementSibling).toHaveTextContent('2');

    // A search, a plan, an order: each asked of the api, in the address.
    await user.type(screen.getByLabelText('Find an account'), 'SAM{Enter}');
    await waitFor(() => expect(calls.some((c) => c.url.includes('q=SAM'))).toBe(true));
    expect(screen.getByTestId('location')).toHaveTextContent('/admin/accounts?q=SAM');
    await user.selectOptions(screen.getByLabelText('Plan'), 'pro');
    await waitFor(() => expect(calls.some((c) => c.url.includes('plan=pro') && c.url.includes('q=SAM'))).toBe(true));
    await user.selectOptions(screen.getByLabelText('Order'), 'spent');
    await waitFor(() => expect(calls.some((c) => c.url.includes('sort=spent') && c.url.includes('period=30d'))).toBe(true));
  });

  it('opens a filtered list from the address, and pages through it', async () => {
    const { calls } = mockFetch(
      routes({
        'GET /api/admin/accounts': (call) =>
          json(call.url.includes('page=2') ? accountsPage([SAM], { page: 2, limit: 1, total: 2, has_more: false }) : accountsPage([ROSIE], { limit: 1, total: 2, has_more: true })),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/accounts?since=today');
    await screen.findByText('rosie@example.com');
    expect(calls.find((c) => c.url.startsWith('/api/admin/accounts?')).url).toContain('since=today');
    expect(screen.getByText('1–1 of 2')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Older' }));
    expect(await screen.findByText('sam@example.com')).toBeInTheDocument();
    expect(screen.getByText('2–2 of 2')).toBeInTheDocument();
  });

  it('says when nothing matches, with a way back, and an error with Try again', async () => {
    let fail = true;
    mockFetch(
      routes({
        'GET /api/admin/accounts': (call) => {
          if (call.url.includes('q=nobody')) return json(accountsPage([]));
          if (fail) {
            fail = false;
            return json({ error: 'Something went wrong at RAK. Try again in a moment.', code: 'internal' }, { status: 500 });
          }
          return json(accountsPage());
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/accounts');
    expect(await screen.findByRole('alert')).toHaveTextContent('The accounts didn’t load.');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('rosie@example.com')).toBeInTheDocument();
    await user.type(screen.getByLabelText('Find an account'), 'nobody{Enter}');
    expect(await screen.findByRole('heading', { name: 'No account matches' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Clear the filters' })).toHaveAttribute('href', '/admin/accounts');
  });

  it('is usable at a phone’s width', async () => {
    atPhoneWidth(360);
    mockFetch(routes());
    renderApp('/admin/accounts');
    expect(await screen.findByRole('list', { name: 'Accounts' })).toBeInTheDocument();
    const nav = within(screen.getByRole('navigation', { name: 'Admin' }));
    for (const name of ['Overview', 'Accounts', 'Projects', 'Builds', 'Payments', 'Gallery', 'Audit']) {
      expect(nav.getByRole('link', { name })).toBeInTheDocument();
    }
    expect(nav.getByRole('link', { name: 'Accounts' })).toHaveClass('active');
  });
});

describe("a person's page", () => {
  it('shows their plan, credits and every entry, payments, projects and what admins did', async () => {
    mockFetch(routes());
    renderApp('/admin/accounts/u1');
    expect(await screen.findByRole('heading', { level: 1, name: 'Rosie Baker' })).toBeInTheDocument();
    const entries = within(screen.getByRole('list', { name: 'Credit entries' }));
    expect(entries.getByText('Sorry about the outage')).toBeInTheDocument();
    expect(entries.getByText('Why: Tuesday’s outage (boss@rak.example)')).toBeInTheDocument();
    // A gift is not negative spending: the month says work and gifts apart.
    expect(screen.getByText(/1\.2 spent on work · 5\.0 given by admins$/)).toBeInTheDocument();
    expect(entries.getByText('5.0 credits given')).toBeInTheDocument();
    expect(entries.getByRole('link', { name: "Rosie's Bakery" })).toHaveAttribute('href', '/admin/projects/p1');
    expect(screen.getByText('Go Live, one month')).toBeInTheDocument();
    expect(screen.getByText('₹588.82')).toBeInTheDocument();
    const actions = within(screen.getByRole('list', { name: 'Admin actions' }));
    expect(actions.getByText('Changed credits')).toBeInTheDocument();
    expect(actions.getByText('Gave 5 credits: “Sorry about the outage”')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'All of it in the audit log' })).toHaveAttribute('href', '/admin/audit?user=u1');
    expect(screen.getByText('None kept')).toBeInTheDocument();
  });

  it("says their apps against their plan's room, across their projects, and each project's apps", async () => {
    const sam = { ...SAM, user: { ...SAM.user, id: 'u1' } };
    const projects = [
      { id: 'p1', name: 'Shop', slug: 'shop', status: 'live', state: 'live', live_url: '', created_at: '2026-11-21T10:00:00Z',
        apps: [{ name: 'partner', title: 'Partner app', for: 'Sellers.' }] },
      { id: 'p2', name: 'Salon', slug: 'salon', status: 'planning', state: 'planning', live_url: '', created_at: '2026-11-22T10:00:00Z', apps: [] },
    ];
    mockFetch(routes({ 'GET /api/admin/accounts/u1': json(person(sam, { projects })) }));
    renderApp('/admin/accounts/u1');
    expect(await screen.findByRole('heading', { level: 1, name: 'sam@example.com' })).toBeInTheDocument();
    const apps = screen.getByText('Apps', { selector: 'dt' }).nextElementSibling;
    expect(apps).toHaveTextContent('3 of 3 across 2 projects');
    expect(apps).toHaveClass('is-out');
    const list = within(screen.getByLabelText('Projects'));
    expect(list.getByText('2 apps')).toBeInTheDocument();
    expect(list.getByText('1 app')).toBeInTheDocument();
  });

  it('reads an answer from before apps were counted by its projects', async () => {
    const { apps, ...before } = ROSIE;
    void apps;
    mockFetch(routes({ 'GET /api/admin/accounts': json(accountsPage([before])) }));
    renderApp('/admin/accounts');
    const rosie = within(await screen.findByText('rosie@example.com').then((e) => e.closest('li')));
    expect(rosie.getByText('Apps').nextElementSibling).toHaveTextContent('1');
  });

  it('gives a plan for some days, with why, and shows the account as it is now', async () => {
    let given = false;
    const { calls } = mockFetch(
      routes({
        'POST /api/admin/accounts/u1/plan': () => {
          given = true;
          return json({ account: { ...ROSIE, plan: 'go_live', plan_until: '2027-01-24T00:00:00Z' } });
        },
        'GET /api/admin/accounts/u1': () => json(person(given ? { ...ROSIE, plan: 'go_live', plan_until: '2027-01-24T00:00:00Z' } : ROSIE)),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/accounts/u1');
    await screen.findByRole('heading', { level: 1, name: 'Rosie Baker' });
    await user.click(screen.getByRole('button', { name: 'Give rosie@example.com a plan' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Give a plan' }));
    await user.selectOptions(dialog.getByLabelText('Plan'), 'go_live');
    const days = dialog.getByLabelText('For how many days');
    await user.clear(days);
    await user.type(days, '60');
    await user.type(dialog.getByLabelText('Why (only admins see this)'), 'A friend of RAK');
    await user.click(dialog.getByRole('button', { name: 'Give the plan' }));

    expect(calls.find((c) => c.method === 'POST').body).toEqual({ plan: 'go_live', days: 60, reason: 'A friend of RAK' });
    expect(await screen.findByRole('status')).toHaveTextContent('rosie@example.com is on Go Live for 60 days.');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(await screen.findByText('until 24 January 2027')).toBeInTheDocument();
  });

  it('gives Free with no days', async () => {
    const { calls } = mockFetch(routes({ 'POST /api/admin/accounts/u2/plan': json({ account: { ...SAM, plan: 'free', plan_until: null } }) }));
    const user = userEvent.setup();
    renderApp('/admin/accounts/u2');
    await screen.findByRole('heading', { level: 1, name: 'sam@example.com' });
    await user.click(screen.getByRole('button', { name: 'Give sam@example.com a plan' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Give a plan' }));
    await user.selectOptions(dialog.getByLabelText('Plan'), 'free');
    expect(dialog.getByLabelText('For how many days')).toBeDisabled();
    await user.click(dialog.getByRole('button', { name: 'Give the plan' }));
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ plan: 'free', days: 0 });
  });

  it('gives or takes credits, with what the customer reads and why', async () => {
    const { calls } = mockFetch(routes({ 'POST /api/admin/accounts/u1/credits': json({ account: { ...ROSIE, balance: 1.37 } }) }));
    const user = userEvent.setup();
    renderApp('/admin/accounts/u1');
    await screen.findByRole('heading', { level: 1, name: 'Rosie Baker' });
    await user.click(screen.getByRole('button', { name: "Give or take rosie@example.com's credits" }));
    const dialog = within(screen.getByRole('dialog', { name: 'Give or take credits' }));
    await user.type(dialog.getByLabelText('Credits'), '-5');
    await user.type(dialog.getByLabelText('What the customer reads'), 'Taken back: a test');
    await user.type(dialog.getByLabelText('Why (only admins see this)'), 'Given twice by mistake');
    await user.click(dialog.getByRole('button', { name: 'Take credits' }));
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ credits: -5, note: 'Taken back: a test', reason: 'Given twice by mistake' });
    expect(await screen.findByRole('status')).toHaveTextContent('Took 5 credits from rosie@example.com.');
  });

  it("a refusal is said in the dialog, in the api's words", async () => {
    mockFetch(
      routes({ 'POST /api/admin/accounts/u1/credits': json({ error: 'Credits are a number from -10000 to 10000.', code: 'invalid_credits' }, { status: 400 }) }),
    );
    const user = userEvent.setup();
    renderApp('/admin/accounts/u1');
    await screen.findByRole('heading', { level: 1, name: 'Rosie Baker' });
    await user.click(screen.getByRole('button', { name: "Give or take rosie@example.com's credits" }));
    const dialog = within(screen.getByRole('dialog', { name: 'Give or take credits' }));
    await user.type(dialog.getByLabelText('Credits'), '5');
    await user.click(dialog.getByRole('button', { name: 'Give credits' }));
    expect(await dialog.findByRole('alert')).toHaveTextContent('Credits are a number from -10000 to 10000.');
  });

  it('says an account that is not there, with Try again', async () => {
    mockFetch(routes({ 'GET /api/admin/accounts/nope': json({ error: 'There is no such account.', code: 'not_found' }, { status: 404 }) }));
    renderApp('/admin/accounts/nope');
    expect(await screen.findByRole('alert')).toHaveTextContent('There is no such account.');
    // Back to the accounts: the page's own way, beside the nav's.
    for (const link of screen.getAllByRole('link', { name: 'Accounts' })) expect(link).toHaveAttribute('href', '/admin/accounts');
  });

  it('is usable at a phone’s width', async () => {
    atPhoneWidth(360);
    mockFetch(routes());
    renderApp('/admin/accounts/u1');
    expect(await screen.findByRole('heading', { level: 1, name: 'Rosie Baker' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Give rosie@example.com a plan' })).toBeInTheDocument();
    expect(screen.getByRole('list', { name: 'Credit entries' })).toBeInTheDocument();
  });
});

describe('the console', () => {
  it('is nothing for anyone else', async () => {
    mockFetch(routes({ 'GET /api/account': json(accountBody()), 'GET /api/admin/overview': json({ error: 'There is no such API route.', code: 'not_found' }, { status: 404 }) }));
    renderApp('/admin');
    expect(await screen.findByRole('heading', { name: 'Nothing here' })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('navigation', { name: 'Admin' })).not.toBeInTheDocument());
  });

  it("is nothing where the api says so, whatever the account said", async () => {
    mockFetch(routes({ 'GET /api/admin/accounts': json({ error: 'There is no such API route.', code: 'not_found' }, { status: 404 }) }));
    renderApp('/admin/accounts');
    expect(await screen.findByRole('heading', { name: 'Nothing here' })).toBeInTheDocument();
  });
});
