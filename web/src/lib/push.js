// Pings on a phone or a computer (Web Push, docs/plans/live-build/R4.md): RAK
// tells a customer their app is ready even with the browser closed. The
// service worker (/sw.js) shows each ping; this file says whether pings can
// be had here, turns them on and off, and remembers a "No thanks" so it is
// never asked again in this browser.
//
// It plugs into R3's "Want a ping when it's ready?" (lib/notify.js) as its
// ping provider (installPushProvider): the one question, asked as a build
// starts, turns on pings that reach this device even with RAK closed, and
// one answer, yes or no, is kept for both (notify.js's rak.pings).
// offerPush() says what to offer; acceptPush() and declinePush() take the
// answer.

import { request } from '../api/client.js';
import { readChoice, sayNo, setPingProvider, writeChoice } from './notify.js';

const SW_URL = '/sw.js';
const ICON = '/icons/icon-192.png';

/** This browser can show pings at all. */
export function pushSupported() {
  return (
    typeof window !== 'undefined' &&
    typeof navigator !== 'undefined' &&
    'serviceWorker' in navigator &&
    'PushManager' in window &&
    'Notification' in window
  );
}

/** An iPhone or iPad (an iPad says it is a Mac, but has touch). */
export function isIOS() {
  if (typeof navigator === 'undefined') return false;
  const ua = navigator.userAgent || '';
  return /iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && Number(navigator.maxTouchPoints) > 1);
}

/** RAK opened from the Home Screen, as an app. */
export function isStandalone() {
  if (typeof window === 'undefined') return false;
  if (window.navigator?.standalone === true) return true;
  return Boolean(window.matchMedia?.('(display-mode: standalone)').matches);
}

/**
 * On an iPhone, pings come only to RAK added to the Home Screen and opened
 * from there: Safari in a tab has no PushManager.
 */
export function needsInstall() {
  return isIOS() && !isStandalone();
}

/** The customer said no thanks to pings in this browser: never asked again. */
export function hasDeclined() {
  return readChoice() === 'no';
}

/** "No thanks": remembered in this browser, so it is never asked again. */
export function declinePush() {
  sayNo();
}

let keyPromise = null;
// What the ping provider answers at once: pings can be had here (the key
// read, the browser able), and this browser is subscribed.
let ready = false;
let subscribed = false;

/** RAK's push key, or null where RAK sends no pings. Read once a page. */
export function serverKey() {
  if (!keyPromise) {
    keyPromise = request('/api/push/key')
      .then((body) => (body?.available && typeof body.public_key === 'string' ? body.public_key : null))
      .catch((err) => {
        keyPromise = null;
        throw err;
      });
  }
  return keyPromise;
}

/** For tests: the key is read again. */
export function resetPushForTests() {
  keyPromise = null;
  ready = false;
  subscribed = false;
}

/** A base64url key as the bytes PushManager.subscribe takes. */
export function keyBytes(base64url) {
  const padded = (base64url + '==='.slice((base64url.length + 3) % 4)).replace(/-/g, '+').replace(/_/g, '/');
  const raw = atob(padded);
  const out = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i += 1) out[i] = raw.charCodeAt(i);
  return out;
}

function sameKey(a, b) {
  if (!a || !b) return false;
  const x = new Uint8Array(a);
  if (x.length !== b.length) return false;
  for (let i = 0; i < x.length; i += 1) if (x[i] !== b[i]) return false;
  return true;
}

/** The service worker, registered (once; the browser keeps it). */
export async function registerServiceWorker() {
  if (!pushSupported()) return null;
  return navigator.serviceWorker.register(SW_URL, { scope: '/' });
}

async function currentSubscription() {
  if (!pushSupported()) return null;
  const reg = await navigator.serviceWorker.getRegistration(SW_URL);
  if (!reg) return null;
  return reg.pushManager.getSubscription();
}

/**
 * Where pings stand in this browser: 'unavailable' (RAK sends none),
 * 'unsupported', 'install' (an iPhone, not from the Home Screen), 'denied'
 * (blocked in the browser's settings), 'on', or 'off'.
 */
export async function pushState() {
  let key = null;
  try {
    key = await serverKey();
  } catch {
    return 'unavailable';
  }
  if (!key) return 'unavailable';
  if (needsInstall()) return 'install';
  if (!pushSupported()) return 'unsupported';
  if (Notification.permission === 'denied') return 'denied';
  if (Notification.permission !== 'granted') return 'off';
  try {
    const sub = await currentSubscription();
    return sub ? 'on' : 'off';
  } catch {
    return 'off';
  }
}

/**
 * Turns pings on: asks the browser (call it from a tap), subscribes with
 * RAK's key and hands RAK the subscription. Resolves 'on', or 'denied' where
 * the person or the browser said no; throws what went wrong otherwise.
 */
export async function acceptPush() {
  // Asked first, while the tap still counts: Safari asks only from one.
  const permission = await Notification.requestPermission();
  if (permission !== 'granted') return 'denied';
  const key = await serverKey();
  if (!key) throw new Error('RAK can’t send pings yet.');
  const reg = await registerServiceWorker();
  await navigator.serviceWorker.ready;
  const bytes = keyBytes(key);
  let sub = await reg.pushManager.getSubscription();
  // A subscription made with RAK's old key is made again with the new one.
  if (sub && !sameKey(sub.options?.applicationServerKey, bytes)) {
    await sub.unsubscribe();
    sub = null;
  }
  if (!sub) sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes });
  await request('/api/push/subscriptions', { method: 'POST', body: sub.toJSON() });
  writeChoice('yes');
  subscribed = true;
  return 'on';
}

/** Turns pings off in this browser, and tells RAK. */
export async function unsubscribePush() {
  const sub = await currentSubscription();
  if (!sub) return;
  const { endpoint } = sub;
  await sub.unsubscribe();
  subscribed = false;
  await request('/api/push/subscriptions', { method: 'DELETE', body: { endpoint } });
}

/**
 * What to offer now, as a build starts: null for nothing (RAK sends no pings,
 * this browser can't, they're on already, blocked, or the person said no
 * thanks before), {kind: 'ask'}, or {kind: 'install'} on an iPhone not
 * opened from the Home Screen.
 */
export async function offerPush() {
  if (hasDeclined()) return null;
  const state = await pushState();
  if (state === 'off') return { kind: 'ask' };
  if (state === 'install') return { kind: 'install' };
  return null;
}

/**
 * Whether pings that reach this device with RAK closed can be had here: RAK
 * sends them, and this browser can take them (an iPhone from the Home Screen
 * alone). Also kept for the ping provider, which answers at once.
 */
export async function pushReadiness() {
  let key = null;
  try {
    key = await serverKey();
  } catch {
    key = null;
  }
  ready = Boolean(key) && pushSupported() && !needsInstall();
  if (ready) {
    try {
      subscribed = Boolean(await currentSubscription());
    } catch {
      subscribed = false;
    }
  }
  return ready;
}

/**
 * Makes Web Push R3's ping provider (lib/notify.js): the "Want a ping?"
 * question is offered where this device can take pushes, a yes subscribes
 * it, and a moment's notification is left to RAK's push where this browser
 * is subscribed (the server pushes what the customer is not looking at), or
 * shown by the service worker (Chrome on Android shows none from a page).
 * Returns the function that takes it out again.
 */
export function installPushProvider() {
  return setPingProvider({
    supported: () => ready,
    accepted: async ({ permission }) => {
      if (permission !== 'granted' || !ready) return;
      await acceptPush();
    },
    show: async ({ title, ...options }) => {
      if (!ready) return false;
      if (subscribed) return true;
      const reg = await navigator.serviceWorker.getRegistration(SW_URL);
      if (!reg) return false;
      await reg.showNotification(title, { icon: ICON, ...options });
      return true;
    },
  });
}
