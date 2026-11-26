import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { json, mockFetch } from '../test/helpers.jsx';
import {
  acceptPush,
  declinePush,
  hasDeclined,
  installPushProvider,
  keyBytes,
  needsInstall,
  offerPush,
  pushReadiness,
  pushState,
  pushSupported,
  resetPushForTests,
  unsubscribePush,
} from './push.js';
import { readChoice, sayYes, shouldOffer } from './notify.js';

const KEY = 'BAGnzw4KqiYYVGIcE_yjK7rmzy4SxQR8gqjKH5_1y2nF0tvKObzgypiNvhzGucUDDvVdFQvP-hN3uenc8VLqOWs';

/** A browser with a service worker and a push manager, as a test drives them. */
function fakeBrowser({ permission = 'default', answer = 'granted', subscribed = null } = {}) {
  const state = { permission, subscription: subscribed, subscribedWith: null, registered: 0 };
  const makeSub = (key) => ({
    endpoint: 'https://fcm.googleapis.com/fcm/send/abc',
    options: { applicationServerKey: key.buffer },
    toJSON: () => ({ endpoint: 'https://fcm.googleapis.com/fcm/send/abc', keys: { p256dh: 'P', auth: 'A' } }),
    unsubscribe: vi.fn(async () => {
      state.subscription = null;
      return true;
    }),
  });
  const pushManager = {
    getSubscription: vi.fn(async () => state.subscription),
    subscribe: vi.fn(async ({ applicationServerKey }) => {
      state.subscribedWith = applicationServerKey;
      state.subscription = makeSub(applicationServerKey);
      return state.subscription;
    }),
  };
  const reg = { pushManager };
  vi.stubGlobal('Notification', {
    get permission() {
      return state.permission;
    },
    requestPermission: vi.fn(async () => {
      state.permission = answer;
      return answer;
    }),
  });
  vi.stubGlobal('PushManager', function PushManager() {});
  Object.defineProperty(navigator, 'serviceWorker', {
    configurable: true,
    value: {
      register: vi.fn(async () => {
        state.registered += 1;
        return reg;
      }),
      getRegistration: vi.fn(async () => (state.registered || state.subscription ? reg : undefined)),
      ready: Promise.resolve(reg),
    },
  });
  return { state, makeSub };
}

function withUserAgent(ua, touch = 0) {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(ua);
  Object.defineProperty(navigator, 'maxTouchPoints', { configurable: true, value: touch });
}

beforeEach(() => {
  resetPushForTests();
  localStorage.clear();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  delete navigator.serviceWorker;
});

describe('pings in this browser', () => {
  it('reads the key the browser subscribes with', () => {
    const bytes = keyBytes(KEY);
    expect(bytes.length).toBe(65);
    expect(bytes[0]).toBe(4);
  });

  it('offers nothing where RAK sends no pings', async () => {
    fakeBrowser();
    mockFetch({ 'GET /api/push/key': json({ available: false }) });
    expect(await pushState()).toBe('unavailable');
    expect(await offerPush()).toBeNull();
  });

  it('offers nothing where the key cannot be read, nor where the browser cannot show pings', async () => {
    mockFetch({});
    expect(await offerPush()).toBeNull();
    resetPushForTests();
    mockFetch({ 'GET /api/push/key': json({ available: true, public_key: KEY }) });
    expect(pushSupported()).toBe(false);
    expect(await pushState()).toBe('unsupported');
    expect(await offerPush()).toBeNull();
  });

  it('asks once, turns them on with RAK’s key and hands RAK the subscription', async () => {
    const { state } = fakeBrowser();
    const { calls } = mockFetch({
      'GET /api/push/key': json({ available: true, public_key: KEY }),
      'POST /api/push/subscriptions': json({ subscription: { id: 's1' } }, { status: 201 }),
    });
    expect(await offerPush()).toEqual({ kind: 'ask' });
    expect(await acceptPush()).toBe('on');
    expect(Notification.requestPermission).toHaveBeenCalledTimes(1);
    expect(Array.from(state.subscribedWith)).toEqual(Array.from(keyBytes(KEY)));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(post.body).toEqual({ endpoint: 'https://fcm.googleapis.com/fcm/send/abc', keys: { p256dh: 'P', auth: 'A' } });
    expect(await pushState()).toBe('on');
    expect(await offerPush()).toBeNull();
  });

  it('a subscription made with an old key is made again with the new one', async () => {
    const { state, makeSub } = fakeBrowser({ permission: 'granted' });
    const old = makeSub(new Uint8Array(65));
    state.subscription = old;
    mockFetch({
      'GET /api/push/key': json({ available: true, public_key: KEY }),
      'POST /api/push/subscriptions': json({}, { status: 201 }),
    });
    await acceptPush();
    expect(old.unsubscribe).toHaveBeenCalled();
    expect(Array.from(state.subscribedWith)).toEqual(Array.from(keyBytes(KEY)));
  });

  it('a browser that says no is told, and blocked pings are never offered', async () => {
    fakeBrowser({ answer: 'denied' });
    mockFetch({ 'GET /api/push/key': json({ available: true, public_key: KEY }) });
    expect(await acceptPush()).toBe('denied');
    expect(await pushState()).toBe('denied');
    expect(await offerPush()).toBeNull();
  });

  it('No thanks is remembered in this browser', async () => {
    fakeBrowser();
    mockFetch({ 'GET /api/push/key': json({ available: true, public_key: KEY }) });
    declinePush();
    expect(hasDeclined()).toBe(true);
    expect(await offerPush()).toBeNull();
  });

  it('turns them off, and tells RAK which browser', async () => {
    const { state, makeSub } = fakeBrowser({ permission: 'granted' });
    state.subscription = makeSub(keyBytes(KEY));
    const { calls } = mockFetch({ 'DELETE /api/push/subscriptions': json({ deleted: true }) });
    await unsubscribePush();
    expect(state.subscription).toBeNull();
    expect(calls[0].body).toEqual({ endpoint: 'https://fcm.googleapis.com/fcm/send/abc' });
  });
});

describe('on an iPhone', () => {
  it('in Safari, pings need RAK on the Home Screen', async () => {
    withUserAgent('Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 Version/18.1 Mobile/15E148 Safari/604.1');
    mockFetch({ 'GET /api/push/key': json({ available: true, public_key: KEY }) });
    expect(needsInstall()).toBe(true);
    expect(await offerPush()).toEqual({ kind: 'install' });
  });

  it('an iPad that says it is a Mac is an iPad', () => {
    withUserAgent('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.1 Safari/605.1.15', 5);
    expect(needsInstall()).toBe(true);
  });

  it('from the Home Screen, they are asked for as anywhere', async () => {
    withUserAgent('Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148');
    Object.defineProperty(navigator, 'standalone', { configurable: true, value: true });
    fakeBrowser();
    mockFetch({ 'GET /api/push/key': json({ available: true, public_key: KEY }) });
    expect(await offerPush()).toEqual({ kind: 'ask' });
    delete navigator.standalone;
  });
});

describe('as the pings of R3’s "Want a ping?"', () => {
  const ANDROID = 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 Chrome/141.0 Mobile Safari/537.36';

  it('one answer for both: No thanks to either is no to pings', async () => {
    declinePush();
    expect(readChoice()).toBe('no');
    expect(hasDeclined()).toBe(true);
  });

  it('where only a push can ping (Chrome on Android), the question is asked, and a yes subscribes', async () => {
    withUserAgent(ANDROID);
    const { state } = fakeBrowser();
    vi.stubGlobal('Notification', Object.assign(function Notification() {}, {
      get permission() {
        return state.permission;
      },
      requestPermission: vi.fn(async () => {
        state.permission = 'granted';
        return 'granted';
      }),
    }));
    const { calls } = mockFetch({
      'GET /api/push/key': json({ available: true, public_key: KEY }),
      'POST /api/push/subscriptions': json({}, { status: 201 }),
    });
    const off = installPushProvider();
    expect(shouldOffer()).toBe(false);
    expect(await pushReadiness()).toBe(true);
    expect(shouldOffer()).toBe(true);
    expect(await sayYes({ projectId: 'p1' })).toBe('granted');
    expect(calls.some((c) => c.method === 'POST' && c.url === '/api/push/subscriptions')).toBe(true);
    expect(readChoice()).toBe('yes');
    off();
  });
});
