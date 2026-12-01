// RAK on WhatsApp (docs/plans/whatsapp.md): whether RAK has it, the signed-in
// account's number, Connect WhatsApp's one-time link, and the sign-in links
// the bot sends a person who made their account there.

import { request } from './client.js';

function linkedOf(body) {
  const l = body?.linked;
  if (!l || typeof l !== 'object') return null;
  return { number: String(l.number ?? ''), updates: Boolean(l.updates), linkedAt: l.linked_at ?? null };
}

/** The message a "build on WhatsApp" link types in for the person. */
export const START_TEXT = 'Hi RAK! I would like an app for my business.';

/** A wa.me chat link with text typed in, or '' where there is no chat. */
export function chatLink(chatURL, text = START_TEXT) {
  if (!chatURL) return '';
  return text ? `${chatURL}?text=${encodeURIComponent(text)}` : chatURL;
}

/** Whether RAK is on WhatsApp, for anyone: {available, number, chatURL}. */
export async function getWhatsAppConfig() {
  const body = await request('/api/whatsapp/config');
  return { available: Boolean(body?.available), number: body?.number ?? '', chatURL: body?.chat_url ?? '' };
}

/**
 * The signed-in account's WhatsApp: whether RAK has it and its number, the
 * account's own number (its middle hidden) where it connected one, and
 * whether the account was made on WhatsApp.
 */
export async function getWhatsApp() {
  const body = await request('/api/whatsapp');
  return {
    available: Boolean(body?.available),
    number: body?.number ?? '',
    linked: linkedOf(body),
    whatsappOnly: Boolean(body?.whatsapp_only),
  };
}

/**
 * Connect WhatsApp: a one-time code, and the wa.me link that opens a chat
 * with RAK with it typed in.
 * @returns {Promise<{code: string, url: string, number: string, expiresAt: string}>}
 */
export async function connectWhatsApp() {
  const body = await request('/api/whatsapp/link', { method: 'POST' });
  return { code: body?.code ?? '', url: body?.url ?? '', number: body?.number ?? '', expiresAt: body?.expires_at ?? '' };
}

/** Forgets the account's number. */
export async function disconnectWhatsApp() {
  await request('/api/whatsapp/link', { method: 'DELETE' });
}

/**
 * Spends a sign-in link's token: the browser is signed in as its account.
 * @returns {Promise<{next: string, user: object}>}
 */
export async function whatsappSignIn(token) {
  const body = await request('/api/whatsapp/signin', { method: 'POST', body: { token }, allow401: true });
  return { next: body?.next ?? '/projects', user: body?.user ?? null };
}
