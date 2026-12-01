// A live app's online payments through its owner's own Razorpay account
// (rak/api/internal/web/app_payments.go): the card's state, the keys connected
// (checked with Razorpay, kept by Inframan, never by RAK) and disconnected.
// The routes are the signed-in owner's project only. RAK's own checkout, for
// its plans and credits into RAK's account, is razorpay.js, apart.

import { request } from './client.js';

const path = (id) => `/api/projects/${encodeURIComponent(id)}/payments`;

/** The card: {available, reason, plan, plan_name, connected, mode, connected_at, webhook_url, webhook_events}. */
export async function getPayments(projectId) {
  const out = await request(path(projectId));
  return out?.payments ?? null;
}

/** Connects the keys; answers the card. The keys are sent once, and never read back. */
export async function connectPayments(projectId, { keyId, keySecret, webhookSecret }) {
  const out = await request(path(projectId), {
    method: 'PUT',
    body: { key_id: keyId, key_secret: keySecret, webhook_secret: webhookSecret },
  });
  return out?.payments ?? null;
}

/** Disconnects Razorpay; answers the card. */
export async function disconnectPayments(projectId) {
  const out = await request(path(projectId), { method: 'DELETE' });
  return out?.payments ?? null;
}

/** A key id's mode, as Razorpay names its keys: test, live, or null for none. */
export function keyMode(keyId) {
  const m = /^rzp_(test|live)_[A-Za-z0-9]{6,40}$/.exec((keyId ?? '').trim());
  return m ? m[1] : null;
}

/** A webhook secret to give both Razorpay and RAK: 24 random letters and digits. */
export function newWebhookSecret() {
  const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
  const bytes = new Uint8Array(24);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => alphabet[b % alphabet.length]).join('');
}
