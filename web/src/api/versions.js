// A project's versions and going back to one (api/internal/web/versions.go):
// every step and change of its app that went live, newest first, which is
// live now and which a going back undid; and the customer's Go back to this
// version. The routes are the signed-in owner's project only.

import { request } from './client.js';

const p = (id) => encodeURIComponent(id);

/**
 * @typedef {{
 *   id: string, title: string, kind: 'step' | 'change' | 'move' | 'restore', live_at: string,
 *   live: boolean, undone: boolean, undone_at?: string, restores?: string,
 *   can_go_back: boolean, why_not?: string,
 * }} Version
 * @typedef {{
 *   id: string, status: 'running' | 'done' | 'failed', version_id: string, to: string,
 *   build_id: string, error?: string, created_at: string, finished_at?: string,
 * }} Restore
 */

/** @returns {Promise<{versions: Version[], restore: Restore | null, busy: boolean}>} */
export async function getVersions(projectId, { signal } = {}) {
  const body = await request(`/api/projects/${p(projectId)}/versions`, { signal });
  return { versions: body?.versions ?? [], restore: body?.restore ?? null, busy: Boolean(body?.busy) };
}

/** Go back to this version: RAK queues it, and runs it in a few minutes. @returns {Promise<Restore>} */
export async function goBackTo(projectId, versionId) {
  const body = await request(`/api/projects/${p(projectId)}/versions/${p(versionId)}/restore`, { method: 'POST' });
  return body?.restore ?? null;
}
