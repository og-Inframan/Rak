// A live app's Android app (docs/plans/android-app.md, The api): what the
// card shows, the package name and Play's signing key saved, a new version,
// and the APK or AAB built and handed back as a file. The routes are the
// signed-in owner's project only.

import { ApiError, send } from './client.js';

const p = (id) => encodeURIComponent(id);

/**
 * A refusal written {error: {code, message}} (the Android routes may answer
 * so) read as the client reads {error, code}: its sentence and its code.
 */
function plainError(err) {
  if (!(err instanceof ApiError)) return err;
  const inner = err.data?.error;
  if (!inner || typeof inner !== 'object') return err;
  const message = typeof inner.message === 'string' && inner.message ? inner.message : err.message;
  const code = typeof inner.code === 'string' && inner.code ? inner.code : err.code;
  return new ApiError(message, { status: err.status, code, retryAfter: err.retryAfter, data: err.data });
}

async function call(path, opts) {
  let res;
  try {
    res = await send(path, opts);
  } catch (err) {
    throw plainError(err);
  }
  return res;
}

async function readJSON(res) {
  const text = await res.text();
  if (!text) return null;
  try {
    return JSON.parse(text);
  } catch {
    throw new ApiError('RAK answered in a way this page does not understand. Reload and try again.', {
      status: res.status,
      code: 'bad_answer',
    });
  }
}

const STATES = new Set(['none', 'committed', 'live']);

/**
 * The api's answer as the card reads it.
 * @returns {{available: boolean, reason: string, packageId: string, appName: string, launcherName: string, versionCode: number, versionName: string, host: string, locked: boolean, uploadSha256: string, playSha256: string, assetLinks: {state: string, url: string}}}
 */
export function androidOf(body) {
  const a = body?.android && typeof body.android === 'object' ? body.android : {};
  const links = a.asset_links && typeof a.asset_links === 'object' ? a.asset_links : {};
  const str = (v) => (typeof v === 'string' ? v : '');
  return {
    available: a.available === true,
    reason: str(a.reason),
    packageId: str(a.package_id),
    appName: str(a.app_name),
    launcherName: str(a.launcher_name),
    versionCode: Number(a.version_code) || 0,
    versionName: str(a.version_name),
    host: str(a.host),
    locked: a.locked === true,
    uploadSha256: str(a.upload_sha256),
    playSha256: str(a.play_sha256),
    assetLinks: { state: STATES.has(links.state) ? links.state : 'none', url: str(links.url) },
  };
}

/** The project's Android app, or why it has none (`reason`: plan, not_live or not_set_up). */
export async function getAndroid(projectId, { signal } = {}) {
  const res = await call(`/api/projects/${p(projectId)}/android`, { signal });
  return androidOf(await readJSON(res));
}

/**
 * Saves what is given of the package name, the names and Play's app signing
 * key; answers the Android app as it is then. A package name once locked is
 * refused (409 package_locked).
 * @param {{packageId?: string, appName?: string, launcherName?: string, playSha256?: string}} fields
 */
export async function updateAndroid(projectId, fields = {}) {
  const body = {};
  if (fields.packageId !== undefined) body.package_id = fields.packageId;
  if (fields.appName !== undefined) body.app_name = fields.appName;
  if (fields.launcherName !== undefined) body.launcher_name = fields.launcherName;
  if (fields.playSha256 !== undefined) body.play_sha256 = fields.playSha256;
  const res = await call(`/api/projects/${p(projectId)}/android`, { method: 'PUT', body });
  return androidOf(await readJSON(res));
}

/** Raises the version: its code one up, its name's last part one up. */
export async function newAndroidVersion(projectId) {
  const res = await call(`/api/projects/${p(projectId)}/android/version`, { method: 'POST' });
  return androidOf(await readJSON(res));
}

/**
 * The file's name from a Content-Disposition header, or '' where it names
 * none. RFC 6266's filename* (UTF-8) comes before filename; a path is never
 * kept, only its last part.
 */
export function filenameOf(disposition) {
  if (!disposition) return '';
  let name = '';
  const star = /filename\*\s*=\s*([^']*)'[^']*'([^;]+)/i.exec(disposition);
  if (star) {
    try {
      name = decodeURIComponent(star[2].trim().replace(/^"(.*)"$/, '$1'));
    } catch {
      name = '';
    }
  }
  if (!name) {
    const quoted = /filename\s*=\s*"((?:\\.|[^"\\])*)"/i.exec(disposition);
    const bare = /filename\s*=\s*([^;"\s]+)/i.exec(disposition);
    if (quoted) name = quoted[1].replace(/\\(.)/g, '$1');
    else if (bare) name = bare[1];
  }
  name = name.split(/[\\/]/).pop() || '';
  // Nothing a file system would refuse, nor a name that is only dots.
  name = name.replace(/[\u0000-\u001f<>:"|?*]/g, '').trim();
  return /^\.*$/.test(name) ? '' : name;
}

const ACCEPT = 'application/vnd.android.package-archive, application/octet-stream, application/json';

/**
 * Builds the Android app and hands back the file: an APK to try on a phone
 * or the AAB the Play Console takes. It takes about a minute. The first one
 * makes the upload key; every one fixes the package name. A refusal is an
 * ApiError: 402 plan, 409 not_live, 503 not_set_up, 502 build_failed.
 * @param {'apk' | 'aab'} kind
 * @param {{signal?: AbortSignal, fallbackName?: string}} [opts]
 * @returns {Promise<{blob: Blob, filename: string, uploadSha256: string}>}
 */
export async function buildAndroid(projectId, kind, { signal, fallbackName = '' } = {}) {
  const res = await call(`/api/projects/${p(projectId)}/android/build`, {
    method: 'POST',
    body: { kind },
    accept: ACCEPT,
    signal,
  });
  const blob = await res.blob();
  const filename = filenameOf(res.headers.get('Content-Disposition')) || fallbackName || `android-app.${kind}`;
  return { blob, filename, uploadSha256: res.headers.get('X-Upload-SHA256') || '' };
}
