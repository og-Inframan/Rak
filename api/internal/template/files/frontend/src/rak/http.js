import { word } from '../i18n/language.jsx';

// The calls the kit's components make to the app's own backend (rakkit, in
// backend/internal/rakkit): relative paths under /api, the session cookie
// sent by the browser on its own. The kit's words are i18n/words.js's kit.*
// rows, in the language the person chose.

/** What to say where the app could not be reached. */
export function offline() {
  return word('kit.offline');
}

/**
 * POSTs body (JSON, or nothing) to path and reads the JSON answer.
 * Resolves { ok, status, data }, data being {} where the answer had none;
 * rejects only when the request never got an answer.
 */
export async function post(path, body, headers = {}) {
  const init = {
    method: 'POST',
    credentials: 'same-origin',
    headers: { Accept: 'application/json', ...headers },
  };
  if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  const res = await fetch(path, init);
  return { ok: res.ok, status: res.status, data: await readJSON(res) };
}

export async function readJSON(res) {
  try {
    const text = await res.text();
    return text ? JSON.parse(text) : {};
  } catch {
    return {};
  }
}

/**
 * The sentence to show for a refusal: the server's own ({"error": "…"}),
 * else one for its status.
 */
export function sentenceOf(data, status) {
  if (data && typeof data.error === 'string' && data.error.trim()) {
    return data.error;
  }
  if (status === 401) return word('kit.signInFirst');
  if (status === 403) return word('kit.notAllowed');
  if (status === 413) return word('kit.tooBig');
  if (status === 429) return word('kit.tooMany');
  return word('kit.failed');
}
