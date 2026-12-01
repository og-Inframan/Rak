// Bring your data (the api's internal/dataimport): a customer's records brought
// into their live app from files they upload. `base` is the imports' address:
// the customer's own (importsBase), or the admin console's for a customer's
// project (adminImportsBase).
import { request, send } from './client.js';

export const importsBase = (projectId) => `/api/projects/${encodeURIComponent(projectId)}/imports`;
export const adminImportsBase = (projectId) => `/api/admin/projects/${encodeURIComponent(projectId)}/imports`;

/** Whether records can be brought in now, and the newest import: {can_import, why, import}. */
export function getImports(base, { signal } = {}) {
  return request(base, { signal });
}

/** Uploads files (File objects): the draft import, with RAK's proposed plan and its preview. */
export function uploadImport(base, files) {
  const form = new FormData();
  for (const f of files) form.append('file', f, f.name);
  return request(base, { method: 'POST', body: form });
}

export function getImport(base, id, { signal } = {}) {
  return request(`${base}/${encodeURIComponent(id)}`, { signal });
}

/** Keeps where each file's columns go (plan.files), and answers the preview. */
export function saveImportPlan(base, id, files) {
  return request(`${base}/${encodeURIComponent(id)}/plan`, { method: 'PUT', body: { files } });
}

/** Confirms the import: its rows are sent to the app in the background. */
export function startImport(base, id, files) {
  return request(`${base}/${encodeURIComponent(id)}/start`, { method: 'POST', body: { files } });
}

/** Takes a finished import back. */
export function undoImport(base, id) {
  return request(`${base}/${encodeURIComponent(id)}/undo`, { method: 'POST' });
}

/** The rows not brought, as a CSV the customer can mend and upload again. */
export const importErrorsURL = (base, id) => `${base}/${encodeURIComponent(id)}/errors.csv`;

/** Downloads a URL's answer (the errors CSV) as a file. */
export async function downloadImportErrors(base, id) {
  const res = await send(importErrorsURL(base, id), { accept: 'text/csv' });
  return res.blob();
}
