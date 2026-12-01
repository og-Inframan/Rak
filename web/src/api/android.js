// A live app's Android app (docs/plans/android-app.md, The api): what the
// card shows, the package name and Play's signing key saved, a new version,
// and the APK or AAB built on the server, its file kept a day to download. The routes are the
// signed-in owner's project only.
//
// A project of several apps (docs/plans/several-apps.md) has an Android app
// of each: every call takes `app`, the app's name ('' or none for the main
// app), sent as ?app=<name>.

import { ApiError, send } from './client.js';

const p = (id) => encodeURIComponent(id);

/** The query naming one of the project's apps; none for its main app. */
export function appQuery(app) {
  return app ? `?app=${encodeURIComponent(app)}` : '';
}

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
 * One of the project's apps the card can show the Android app of: `name` ''
 * is the main app. `url` is where it is live; '' before a release gives it
 * an address, and it has no Android app until then.
 * @returns {{name: string, title: string, url: string}}
 */
export function appChoiceOf(a) {
  const str = (v) => (typeof v === 'string' ? v : '');
  return { name: str(a?.name), title: str(a?.title), url: str(a?.url) };
}

/**
 * The api's answer as the card reads it. `app` is the app whose Android app
 * it is ('' the main app), `apps` the project's apps to pick from (the main
 * app first), and `otherBuild` the project's build under way of another of
 * its apps, while one is: the project builds one at a time.
 * @returns {{app: string, apps: Array<ReturnType<typeof appChoiceOf>>, available: boolean, reason: string, packageId: string, appName: string, launcherName: string, versionCode: number, versionName: string, host: string, locked: boolean, uploadSha256: string, playSha256: string, assetLinks: {state: string, url: string}, builds: Array<ReturnType<typeof androidBuildOf>>, otherBuild: ReturnType<typeof androidBuildOf> | null, iconChanged: boolean}}
 */
export function androidOf(body) {
  const a = body?.android && typeof body.android === 'object' ? body.android : {};
  const links = a.asset_links && typeof a.asset_links === 'object' ? a.asset_links : {};
  const str = (v) => (typeof v === 'string' ? v : '');
  return {
    app: str(a.app),
    apps: Array.isArray(a.apps) ? a.apps.filter((x) => x && typeof x === 'object').map(appChoiceOf) : [],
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
    builds: Array.isArray(a.builds) ? a.builds.map(androidBuildOf) : [],
    otherBuild: a.other_build && typeof a.other_build === 'object' ? androidBuildOf(a.other_build) : null,
    // The app's icon is another than its newest build was made with: a new
    // version and a download for phones to show it.
    iconChanged: a.icon_changed === true,
  };
}

/**
 * The Android app of the project's app (`app`, '' its main app), or why it
 * has none (`reason`: plan, not_live or not_set_up).
 */
export async function getAndroid(projectId, { app = '', signal } = {}) {
  const res = await call(`/api/projects/${p(projectId)}/android${appQuery(app)}`, { signal });
  return androidOf(await readJSON(res));
}

/**
 * Saves what is given of the package name, the names and Play's app signing
 * key of the Android app of the project's app (`app`, '' its main app);
 * answers the Android app as it is then. A package name once locked is
 * refused (409 package_locked).
 * @param {{packageId?: string, appName?: string, launcherName?: string, playSha256?: string}} fields
 */
export async function updateAndroid(projectId, fields = {}, { app = '' } = {}) {
  const body = {};
  if (fields.packageId !== undefined) body.package_id = fields.packageId;
  if (fields.appName !== undefined) body.app_name = fields.appName;
  if (fields.launcherName !== undefined) body.launcher_name = fields.launcherName;
  if (fields.playSha256 !== undefined) body.play_sha256 = fields.playSha256;
  const res = await call(`/api/projects/${p(projectId)}/android${appQuery(app)}`, { method: 'PUT', body });
  return androidOf(await readJSON(res));
}

/** Raises the version of the app's Android app: its code one up, its name's last part one up. */
export async function newAndroidVersion(projectId, { app = '' } = {}) {
  const res = await call(`/api/projects/${p(projectId)}/android/version${appQuery(app)}`, { method: 'POST' });
  return androidOf(await readJSON(res));
}

const KINDS = new Set(['apk', 'aab']);
const BUILD_STATES = new Set(['building', 'ready', 'failed']);

/**
 * A build as the card reads it: one under way, a ready one's file (its
 * `downloadUrl`, while RAK keeps it), or why one failed. `app` is the
 * project's app it is of ('' its main app).
 * @returns {{id: string, app: string, kind: string, status: string, versionCode: number, versionName: string, filename: string, size: number, error: string, createdAt: string, finishedAt: string, expiresAt: string, downloadUrl: string}}
 */
export function androidBuildOf(b) {
  const str = (v) => (typeof v === 'string' ? v : '');
  const url = str(b?.download_url);
  return {
    id: str(b?.id),
    app: str(b?.app),
    kind: KINDS.has(b?.kind) ? b.kind : 'apk',
    status: BUILD_STATES.has(b?.status) ? b.status : 'failed',
    versionCode: Number(b?.version_code) || 0,
    versionName: str(b?.version_name),
    filename: str(b?.filename),
    size: Number(b?.size) || 0,
    error: str(b?.error),
    createdAt: str(b?.created_at),
    finishedAt: str(b?.finished_at),
    expiresAt: str(b?.expires_at),
    // Only RAK's own routes are followed: the owner's, and the admin console's.
    downloadUrl: url.startsWith('/api/projects/') || url.startsWith('/api/admin/projects/') ? url : '',
  };
}

/**
 * Starts a build of the Android app of the project's app (`app`, '' its
 * main app): an APK to try on a phone, or the AAB the Play Console takes.
 * RAK builds it on its own, so the page may go: the card shows it under way,
 * then its file, on every read. Where one is under way already in the
 * project, that one is answered (`started` false; its `app` may be
 * another's). A refusal is an ApiError: 402 plan, 409 not_live, 503
 * not_set_up.
 * @param {'apk' | 'aab'} kind
 * @returns {Promise<{app: ReturnType<typeof androidOf>, build: ReturnType<typeof androidBuildOf>, started: boolean}>}
 */
export async function startAndroidBuild(projectId, kind, { app = '' } = {}) {
  const res = await call(`/api/projects/${p(projectId)}/android/builds${appQuery(app)}`, { method: 'POST', body: { kind } });
  const body = await readJSON(res);
  return { app: androidOf(body), build: androidBuildOf(body?.build), started: body?.started === true };
}
