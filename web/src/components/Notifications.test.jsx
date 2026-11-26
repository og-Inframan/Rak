import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetPushForTests } from '../lib/push.js';
import { json, mockFetch } from '../test/helpers.jsx';
import NotificationsCard from './NotificationsCard.jsx';
import PushOffer from './PushOffer.jsx';

const KEY = 'BAGnzw4KqiYYVGIcE_yjK7rmzy4SxQR8gqjKH5_1y2nF0tvKObzgypiNvhzGucUDDvVdFQvP-hN3uenc8VLqOWs';

function pushReadyBrowser() {
  const state = { permission: 'default', subscription: null };
  const pushManager = {
    getSubscription: async () => state.subscription,
    subscribe: async () => {
      state.subscription = {
        endpoint: 'https://fcm.googleapis.com/fcm/send/abc',
        options: {},
        toJSON: () => ({ endpoint: 'https://fcm.googleapis.com/fcm/send/abc', keys: { p256dh: 'P', auth: 'A' } }),
        unsubscribe: async () => {
          state.subscription = null;
        },
      };
      return state.subscription;
    },
  };
  vi.stubGlobal('Notification', {
    get permission() {
      return state.permission;
    },
    requestPermission: async () => {
      state.permission = 'granted';
      return 'granted';
    },
  });
  vi.stubGlobal('PushManager', function PushManager() {});
  Object.defineProperty(navigator, 'serviceWorker', {
    configurable: true,
    value: { register: async () => ({ pushManager }), getRegistration: async () => ({ pushManager }), ready: Promise.resolve({ pushManager }) },
  });
  return state;
}

const notifications = (over = {}) =>
  json({
    push: { available: true, public_key: KEY, devices: 0 },
    email: { available: true, on: true, address: 'rosie@example.com' },
    ...over,
  });

beforeEach(() => {
  resetPushForTests();
  localStorage.clear();
});

afterEach(() => {
  vi.unstubAllGlobals();
  delete navigator.serviceWorker;
});

describe('the offer of pings as a build starts', () => {
  it('Ping me turns them on, and says so', async () => {
    pushReadyBrowser();
    const { calls } = mockFetch({
      'GET /api/push/key': json({ available: true, public_key: KEY }),
      'POST /api/push/subscriptions': json({}, { status: 201 }),
    });
    const user = userEvent.setup();
    render(<PushOffer />);
    await user.click(await screen.findByRole('button', { name: 'Ping me' }));
    expect(await screen.findByRole('status')).toHaveTextContent('We’ll ping you here');
    expect(calls.some((c) => c.method === 'POST' && c.url === '/api/push/subscriptions')).toBe(true);
  });

  it('No thanks is never asked again in this browser', async () => {
    pushReadyBrowser();
    mockFetch({ 'GET /api/push/key': json({ available: true, public_key: KEY }) });
    const user = userEvent.setup();
    const { unmount } = render(<PushOffer />);
    await user.click(await screen.findByRole('button', { name: 'No thanks' }));
    expect(screen.queryByText(/Get a ping/)).toBeNull();
    unmount();
    render(<PushOffer />);
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.queryByText(/Get a ping/)).toBeNull();
  });

  it('offers nothing where RAK sends no pings', async () => {
    pushReadyBrowser();
    mockFetch({ 'GET /api/push/key': json({ available: false }) });
    const { container } = render(<PushOffer />);
    await new Promise((r) => setTimeout(r, 20));
    expect(container).toBeEmptyDOMElement();
  });

  it('on an iPhone in Safari, says how to get them from the Home Screen', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) Mobile/15E148 Safari/604.1');
    mockFetch({ 'GET /api/push/key': json({ available: true, public_key: KEY }) });
    render(<PushOffer />);
    expect(await screen.findByText(/Add to Home Screen/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Ping me' })).toBeNull();
    vi.restoreAllMocks();
  });
});

describe('the account page’s notifications', () => {
  it('pings and emails, each a switch', async () => {
    pushReadyBrowser();
    const { calls } = mockFetch({
      'GET /api/push/key': json({ available: true, public_key: KEY }),
      'GET /api/notifications': () => notifications(),
      'PUT /api/notifications/email': json({}),
      'POST /api/push/subscriptions': json({}, { status: 201 }),
    });
    const user = userEvent.setup();
    render(<NotificationsCard />);
    const pings = await screen.findByRole('switch', { name: /Pings on this device/ });
    const emails = screen.getByRole('switch', { name: /Emails/ });
    expect(pings).not.toBeChecked();
    expect(emails).toBeChecked();
    expect(screen.getByText(/To rosie@example.com/)).toBeInTheDocument();

    await user.click(pings);
    await waitFor(() => expect(pings).toBeChecked());

    await user.click(emails);
    await waitFor(() => expect(calls.find((c) => c.method === 'PUT').body).toEqual({ on: false }));
  });

  it('shows nothing where RAK can send neither', async () => {
    mockFetch({
      'GET /api/push/key': json({ available: false }),
      'GET /api/notifications': () =>
        notifications({ push: { available: false, devices: 0 }, email: { available: false, on: false } }),
    });
    const { container } = render(<NotificationsCard />);
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });
});
