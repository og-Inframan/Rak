// RAK's api, as the web app calls it: same origin, the session cookie sent with
// every request, and X-RAK: 1 on every mutation (the backend's CSRF check, C4).
// An error answer is {error, code}; it becomes an ApiError whose message is the
// backend's own sentence. A 401 hands control to the sign-in page, except where
// the caller asked to see it (reading who is signed in).

export class ApiError extends Error {
  /**
   * @param {string} message
   * `data` is the whole answer, for the fields a refusal carries beside its
   * sentence (a 402's `plan`, a 403's `upgrade`).
   * @param {{ status?: number, code?: string, retryAfter?: number | null, data?: object | null }} [info]
   */
  constructor(message, { status = 0, code = '', retryAfter = null, data = null } = {}) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.retryAfter = retryAfter;
    this.data = data;
  }
}

let unauthorizedHandler = null;

/** Who handles a 401: the auth provider, which sends the person to sign in. */
export function setUnauthorizedHandler(fn) {
  unauthorizedHandler = fn;
  return () => {
    if (unauthorizedHandler === fn) unauthorizedHandler = null;
  };
}

const SAFE_METHODS = new Set(['GET', 'HEAD']);

function fallbackMessage(status) {
  if (status === 401) return 'Please sign in again.';
  if (status === 403) return "You can't do that.";
  if (status === 404) return "That isn't here any more.";
  if (status === 409) return 'Something else is happening right now. Try again in a moment.';
  if (status === 413) return 'That is too long.';
  if (status === 429) return "You've sent a lot in a short time. Wait a little and try again.";
  if (status >= 500) return 'RAK ran into a problem. Try again in a moment.';
  return 'Something went wrong. Try again.';
}

function retryAfterOf(res) {
  const header = res.headers.get('Retry-After');
  if (!header) return null;
  const seconds = Number(header);
  if (Number.isFinite(seconds)) return seconds;
  const date = Date.parse(header);
  return Number.isNaN(date) ? null : Math.max(0, Math.round((date - Date.now()) / 1000));
}

/** Reads an error answer as an ApiError, whatever its body is. */
export async function errorFrom(res) {
  let body = null;
  try {
    const text = await res.text();
    body = text ? JSON.parse(text) : null;
  } catch {
    body = null;
  }
  const message = (body && typeof body.error === 'string' && body.error) || fallbackMessage(res.status);
  const code = (body && typeof body.code === 'string' && body.code) || (res.status === 401 ? 'unauthenticated' : '');
  const data = body && typeof body === 'object' && !Array.isArray(body) ? body : null;
  return new ApiError(message, { status: res.status, code, retryAfter: retryAfterOf(res), data });
}

export const NETWORK_MESSAGE = "Couldn't reach RAK. Check your connection and try again.";

export function isAbort(err) {
  return err?.name === 'AbortError';
}

/**
 * Sends a request and returns the raw Response once it is a success. Any
 * answer that is not 2xx is thrown as an ApiError.
 *
 * @param {string} path
 * @param {{ method?: string, body?: unknown, signal?: AbortSignal, accept?: string, allow401?: boolean, keepalive?: boolean }} [opts]
 */
export async function send(path, { method = 'GET', body, signal, accept = 'application/json', allow401 = false, keepalive } = {}) {
  const headers = { Accept: accept };
  const upper = method.toUpperCase();
  if (!SAFE_METHODS.has(upper)) headers['X-RAK'] = '1';
  let payload;
  if (typeof FormData !== 'undefined' && body instanceof FormData) {
    // A form (an upload): the browser writes its Content-Type, boundary and all.
    payload = body;
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    payload = JSON.stringify(body);
  }
  let res;
  try {
    const init = { method: upper, headers, body: payload, credentials: 'same-origin', signal };
    if (keepalive) init.keepalive = true;
    res = await fetch(path, init);
  } catch (err) {
    if (isAbort(err)) throw err;
    throw new ApiError(NETWORK_MESSAGE, { code: 'network' });
  }
  if (res.ok) return res;
  const error = await errorFrom(res);
  if (res.status === 401 && !allow401 && unauthorizedHandler) unauthorizedHandler(error);
  throw error;
}

/** Sends a request and reads its JSON answer (null for a 204). */
export async function request(path, opts) {
  const res = await send(path, opts);
  if (res.status === 204) return null;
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
