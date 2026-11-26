// A customer's notifications (docs/plans/live-build/R4.md): what RAK can
// send (pings, emails) and whether their emails are on.

import { request } from './client.js';

/**
 * @returns {Promise<{push: {available: boolean, public_key?: string, devices: number},
 *   email: {available: boolean, on: boolean, address?: string}}>}
 */
export async function getNotifications() {
  const body = await request('/api/notifications');
  return {
    push: { available: Boolean(body?.push?.available), devices: Number(body?.push?.devices) || 0 },
    email: { available: Boolean(body?.email?.available), on: Boolean(body?.email?.on), address: body?.email?.address ?? '' },
  };
}

/** Turns the emails on or off; resolves with the notifications as they are now. */
export async function setEmailNotices(on) {
  await request('/api/notifications/email', { method: 'PUT', body: { on } });
  return getNotifications();
}

/**
 * Says the project's page is in front of the customer, or not any more: a
 * moment they see here is not pinged or emailed. Kept alive as the page goes.
 */
export async function sayPresence(projectId, visible) {
  await request(`/api/projects/${encodeURIComponent(projectId)}/presence`, { method: 'POST', body: { visible }, keepalive: true });
}
