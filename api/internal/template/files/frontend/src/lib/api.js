import { word } from '../i18n/language.jsx';

// The backend's API: every call is a relative path under /api, which the
// app's server answers once the app has one (until then the app is the
// frontend alone, and calls none).

// ApiError is an answer that is not 2xx: its message is the API's own
// sentence ({"error": "…"}), shown to the person as it is, or the words
// table's where the API gave none or could not be reached.
export class ApiError extends Error {
  constructor(message, status, body) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.body = body;
  }
}

const PIN_KEY = 'admin-pin';

// The admin page's PIN, kept for the browser tab alone (sessionStorage).
export function getAdminPIN() {
  try {
    return sessionStorage.getItem(PIN_KEY) || '';
  } catch {
    return '';
  }
}

export function setAdminPIN(pin) {
  try {
    sessionStorage.setItem(PIN_KEY, pin);
  } catch {
    // A browser that keeps nothing asks for the PIN again.
  }
}

export function clearAdminPIN() {
  try {
    sessionStorage.removeItem(PIN_KEY);
  } catch {
    // Nothing kept.
  }
}

// api calls the API at path (under /api: '/orders' is /api/orders). body is
// sent as JSON; admin sends the admin PIN as X-Admin-PIN (where the staff
// sign in instead, their session cookie goes with every call, and admin
// changes nothing). It resolves to the answer's JSON (null for none), and
// rejects with an ApiError, whose body is the answer's JSON.
export async function api(path, { method = 'GET', body, admin = false, signal, headers = {} } = {}) {
  if (!path.startsWith('/')) {
    throw new Error(`api: ${path} must start with /`);
  }
  const h = { Accept: 'application/json', ...headers };
  if (body !== undefined) {
    h['Content-Type'] = 'application/json';
  }
  if (admin) {
    h['X-Admin-PIN'] = getAdminPIN();
  }
  let res;
  try {
    res = await fetch(`/api${path}`, {
      method,
      headers: h,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: 'same-origin',
      signal,
    });
  } catch (err) {
    if (err?.name === 'AbortError') {
      throw err;
    }
    throw new ApiError(word('api.offline'), 0, null);
  }
  const text = await res.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }
  if (!res.ok) {
    const message =
      (data && typeof data.error === 'string' && data.error) || word('api.failed', { status: res.status });
    throw new ApiError(message, res.status, data);
  }
  return data;
}
