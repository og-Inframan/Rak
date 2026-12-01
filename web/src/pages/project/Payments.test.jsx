import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, accountBody, atPhoneWidth, json, mockFetch, project, renderApp } from '../../test/helpers.jsx';
import { keyIdNote } from './Payments.jsx';
import { keyMode, newWebhookSecret } from '../../api/appPayments.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

const LIVE = 'https://web-rosies-bakery.example.live';
const SECTION = '/projects/p1/payments';

const card = (over = {}) => ({
  available: true,
  connected: false,
  webhook_url: `${LIVE}/api/payments/razorpay/webhook`,
  webhook_events: ['payment.captured', 'payment.failed', 'order.paid', 'refund.processed', 'refund.failed'],
  ...over,
});

function routes(payments, extra = {}, projectOver = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/account': json(accountBody()),
    'GET /api/projects/p1': json({ project: project({ status: 'live', live_url: LIVE, ...projectOver }), builds: [] }),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    'GET /api/projects/p1/payments': typeof payments === 'function' ? payments : json({ payments }),
    ...extra,
  };
}

const at = () => screen.getByTestId('location').textContent;
const panel = async () => within(await screen.findByRole('region', { name: 'Online payments' }));

describe('online payments', () => {
  it('says what a key id is as it is typed', () => {
    expect(keyMode('rzp_test_AbCdEf123456')).toBe('test');
    expect(keyMode(' rzp_live_AbCdEf123456 ')).toBe('live');
    expect(keyMode('rzp_prod_123')).toBeNull();
    expect(keyIdNote('')).toBeNull();
    expect(keyIdNote('rzp_test_AbCdEf123456').mode).toBe('test');
    expect(keyIdNote('key_123').mode).toBeNull();
    expect(newWebhookSecret()).toMatch(/^[A-Za-z0-9]{24}$/);
  });

  it('is a section of a live app’s page: a tile at home on a phone, opening its own screen', async () => {
    atPhoneWidth(390);
    const { calls } = mockFetch(routes(card()));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const home = within(await screen.findByRole('region', { name: 'Your app' }));
    // Nothing of it is read until it is opened.
    expect(calls.some((c) => c.url.endsWith('/payments'))).toBe(false);
    await user.click(home.getByRole('link', { name: 'Online payments' }));
    expect(at()).toBe(SECTION);
    expect(await screen.findByRole('heading', { level: 1, name: 'Online payments' })).toHaveFocus();
    expect((await panel()).getByRole('form', { name: 'Connect Razorpay' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(at()).toBe('/projects/p1');
  });

  it('is in the side bar on a desktop', async () => {
    mockFetch(routes(card()));
    renderApp(SECTION);
    expect(await screen.findByRole('heading', { level: 2, name: 'Online payments' })).toBeInTheDocument();
    const nav = within(screen.getByRole('navigation', { name: 'Your project' }));
    expect(nav.getByRole('link', { name: 'Online payments' })).toHaveAttribute('aria-current', 'page');
    expect(await panel()).toBeTruthy();
  });

  it('is not there before the app is live', async () => {
    mockFetch(routes(card(), {}, { status: 'building', live_url: '' }));
    renderApp(SECTION);
    expect(await screen.findByRole('heading', { name: 'Here once your app is live' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Online payments' })).toBeNull();
  });

  it('shows a Free app what Go Live adds', async () => {
    mockFetch(routes(card({ available: false, reason: 'plan', plan: 'go_live', plan_name: 'Go Live' })));
    renderApp(SECTION);
    const p = await panel();
    expect(p.getByText(/Go Live lets customers pay in your app/)).toBeInTheDocument();
    expect(p.getByRole('link', { name: /See the plans/ })).toHaveAttribute('href', '/pricing');
    expect(p.queryByRole('form', { name: 'Connect Razorpay' })).toBeNull();
  });

  it('connects the keys, sends them once and shows the webhook to add', async () => {
    const { calls } = mockFetch(
      routes(card(), {
        'PUT /api/projects/p1/payments': () =>
          json({ payments: card({ connected: true, mode: 'test', provider: 'razorpay', connected_at: '2026-11-30T08:00:00Z' }) }),
      }),
    );
    renderApp(SECTION);
    const p = await panel();
    const user = userEvent.setup();
    await user.type(p.getByLabelText('Key id'), 'rzp_test_AbCdEf123456');
    expect(p.getByText('Test mode')).toBeInTheDocument();
    await user.type(p.getByLabelText('Key secret'), 'the-key-secret');
    await user.click(p.getByRole('button', { name: 'Make one' }));
    const secret = p.getByLabelText('Webhook secret').value;
    expect(secret).toMatch(/^[A-Za-z0-9]{24}$/);
    await user.click(p.getByRole('button', { name: 'Connect Razorpay' }));

    await waitFor(() => expect(p.getByRole('status')).toHaveTextContent('Razorpay is connected'));
    const put = calls.find((c) => c.method === 'PUT');
    expect(put.body).toEqual({ key_id: 'rzp_test_AbCdEf123456', key_secret: 'the-key-secret', webhook_secret: secret });
    expect(put.headers.get('X-RAK')).toBe('1');
    expect(p.getByText(`${LIVE}/api/payments/razorpay/webhook`)).toBeInTheDocument();
    expect(p.getByText(secret)).toBeInTheDocument();
    expect(within(p.getByRole('list', { name: 'Webhook events' })).getByText('payment.captured')).toBeInTheDocument();
    expect(p.queryByLabelText('Key secret')).toBeNull();
  });

  it('says why Razorpay did not take the keys', async () => {
    mockFetch(
      routes(card(), {
        'PUT /api/projects/p1/payments': json(
          { error: 'Razorpay did not take that key id and secret: copy both again from its dashboard.', code: 'keys_refused' },
          { status: 400 },
        ),
      }),
    );
    renderApp(SECTION);
    const p = await panel();
    const user = userEvent.setup();
    await user.type(p.getByLabelText('Key id'), 'rzp_live_AbCdEf123456');
    await user.type(p.getByLabelText('Key secret'), 'wrong');
    await user.type(p.getByLabelText('Webhook secret'), 'hook-secret');
    await user.click(p.getByRole('button', { name: 'Connect Razorpay' }));
    expect(await p.findByText(/Razorpay did not take that key id and secret/)).toBeInTheDocument();
  });

  it('disconnects once it is asked twice', async () => {
    const { calls } = mockFetch(
      routes(card({ connected: true, mode: 'live', connected_at: '2026-11-30T08:00:00Z' }), {
        'DELETE /api/projects/p1/payments': json({ payments: card() }),
      }),
    );
    renderApp(SECTION);
    const p = await panel();
    expect(p.getByText('Live mode')).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(p.getByRole('button', { name: 'Disconnect' }));
    const confirm = within(p.getByRole('group', { name: 'Disconnect Razorpay?' }));
    await user.click(confirm.getByRole('button', { name: 'Disconnect' }));
    expect(await p.findByRole('button', { name: 'Connect Razorpay' })).toBeInTheDocument();
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(1);
  });

  it('says an app with no server yet connects later', async () => {
    mockFetch(routes(card({ available: false, reason: 'no_server' })));
    renderApp(SECTION);
    expect((await panel()).getByText(/once your app saves orders/)).toBeInTheDocument();
  });

  it('names, by its name, the app customers pay in where the project has others', async () => {
    mockFetch(
      routes(card(), {}, { apps: [{ name: 'partner', title: 'Delivery partner', url: `${LIVE}/partner` }] }),
    );
    renderApp(SECTION);
    const note = (await panel()).getByText(/Your other apps don’t take online payments yet/);
    expect(note).toHaveTextContent("Customers pay in Rosie's Bakery.");
    expect(note).not.toHaveTextContent(/main/);
  });

  it('says where online payments are not set up, and shows nothing where the api has none', async () => {
    mockFetch(routes(card({ available: false, reason: 'not_set_up' })));
    const view = renderApp(SECTION);
    expect((await panel()).getByText('Online payments aren’t set up on this RAK yet.')).toBeInTheDocument();
    view.unmount();

    mockFetch(routes(() => json({ error: 'There is no such API route.', code: 'not_found' }, { status: 404 })));
    renderApp(SECTION);
    expect(await screen.findByRole('heading', { name: 'No online payments here yet' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Online payments' })).toBeNull();
  });

  it('says it did not load, and tries again', async () => {
    let tries = 0;
    mockFetch(
      routes(() => {
        tries += 1;
        return tries === 1 ? json({ error: 'Something went wrong.', code: 'internal' }, { status: 500 }) : json({ payments: card() });
      }),
    );
    renderApp(SECTION);
    const p = await panel();
    expect(await p.findByText("Your online payments didn't load.")).toBeInTheDocument();
    await userEvent.setup().click(p.getByRole('button', { name: /Try again/ }));
    expect(await p.findByRole('form', { name: 'Connect Razorpay' })).toBeInTheDocument();
  });
});
