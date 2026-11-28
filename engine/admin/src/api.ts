// The engine's HTTP contract (engine/README.md), as the admin calls it. Every
// answer is JSON; a refusal is {"error": sentence, "code", "field"}, which
// reaches the caller as an ApiError.

import type { Page, Row, SchemaDoc, MeDoc } from './schema';

export const OFFLINE = "Couldn't reach the app. Check your connection and try again.";

export class ApiError extends Error {
  status: number;
  code: string;
  field?: string;
  body: Record<string, unknown>;
  constructor(status: number, message: string, code = '', field?: string, body: Record<string, unknown> = {}) {
    super(message);
    this.status = status;
    this.code = code;
    this.field = field || undefined;
    this.body = body;
  }
}

/** The sentence for a refusal with none of its own. */
export function sentenceFor(status: number): string {
  if (status === 401) return 'Sign in first.';
  if (status === 403) return "You can't do that here.";
  if (status === 404) return 'That is not here any more.';
  if (status === 409) return "That can't be done now.";
  if (status === 413) return 'That is too big.';
  if (status === 429) return 'Too many tries. Wait a little and try again.';
  if (status === 501) return 'This part of the app is not built yet.';
  if (status === 503) return 'The app is starting. Try again in a moment.';
  return 'Something went wrong. Try again in a minute.';
}

// The admin PIN (auth.admin_pin), where the person opened the admin with it:
// kept for the browser tab, sent in X-Admin-PIN with every call.
export const PIN_HEADER = 'X-Admin-PIN';
const PIN_KEY = 'rak-admin-pin';

export function getPIN(): string {
  try {
    return sessionStorage.getItem(PIN_KEY) || '';
  } catch {
    return '';
  }
}

export function setPIN(pin: string) {
  try {
    if (pin) sessionStorage.setItem(PIN_KEY, pin);
    else sessionStorage.removeItem(PIN_KEY);
  } catch {
    // A browser that keeps nothing asks again.
  }
}

function withPIN(headers: Record<string, string>): Record<string, string> {
  const pin = getPIN();
  return pin ? { ...headers, [PIN_HEADER]: pin } : headers;
}

type Listener = () => void;
const signedOutListeners = new Set<Listener>();
/** Called when an answer says the person is no longer signed in. */
export function onSignedOut(l: Listener): () => void {
  signedOutListeners.add(l);
  return () => signedOutListeners.delete(l);
}

async function readJSON(res: Response): Promise<unknown> {
  const text = await res.text();
  if (!text) return {};
  try {
    return JSON.parse(text);
  } catch {
    return {};
  }
}

export async function call<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  const init: RequestInit = {
    method,
    credentials: 'same-origin',
    headers: withPIN({ Accept: 'application/json' }),
  };
  if (body !== undefined) {
    (init.headers as Record<string, string>)['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  let res: Response;
  try {
    res = await fetch(path, init);
  } catch {
    throw new ApiError(0, OFFLINE, 'offline');
  }
  const data = (await readJSON(res)) as Record<string, unknown>;
  if (!res.ok) {
    // A PIN that no longer opens is forgotten, and the admin asks again.
    if (res.status === 401 && (data.code === 'wrong_pin' || data.code === 'no_pin') && getPIN()) setPIN('');
    const sentence = typeof data.error === 'string' && data.error.trim() ? data.error : sentenceFor(res.status);
    if (res.status === 401) signedOutListeners.forEach((l) => l());
    throw new ApiError(
      res.status,
      sentence,
      typeof data.code === 'string' ? data.code : '',
      typeof data.field === 'string' ? data.field : undefined,
      data,
    );
  }
  return data as T;
}

const enc = encodeURIComponent;

function query(params: Record<string, string | number | undefined | null>): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') q.set(k, String(v));
  }
  const s = q.toString();
  return s ? `?${s}` : '';
}

export interface ListParams {
  filter?: string;
  q?: string;
  /** "-created_at,name": ?sort= (?order= is a field's value, order_items?order=<id>) */
  sort?: string;
  limit?: number;
  after?: string;
  eq?: Record<string, string>;
}

export const api = {
  schema: () => call<SchemaDoc>('GET', '/api/_schema'),
  me: () => call<MeDoc>('GET', '/api/me'),
  list: (coll: string, p: ListParams = {}) => {
    const { eq, ...rest } = p;
    return call<Page>('GET', `/api/c/${enc(coll)}${query({ ...rest, ...(eq || {}) })}`);
  },
  get: (coll: string, id: string) => call<Row>('GET', `/api/c/${enc(coll)}/${enc(id)}`),
  create: (coll: string, body: Record<string, unknown>) => call<Row>('POST', `/api/c/${enc(coll)}`, body),
  update: (coll: string, id: string, body: Record<string, unknown>) =>
    call<Row>('PATCH', `/api/c/${enc(coll)}/${enc(id)}`, body),
  remove: (coll: string, id: string) => call<unknown>('DELETE', `/api/c/${enc(coll)}/${enc(id)}`),
  transition: (coll: string, id: string, flow: string, t: string, body: Record<string, unknown>) =>
    call<Row>('POST', `/api/c/${enc(coll)}/${enc(id)}/flows/${enc(flow)}/${enc(t)}`, body),
  action: (coll: string, id: string, action: string, body: Record<string, unknown>) =>
    call<Row>('POST', `/api/c/${enc(coll)}/${enc(id)}/actions/${enc(action)}`, body),
  report: (name: string, input: Record<string, string> = {}) =>
    call<Record<string, unknown>>('GET', `/api/reports/${enc(name)}${query(input)}`),
  signOut: () => call<unknown>('POST', '/api/auth/logout'),
};

/** The export's URL for a range and its other input. */
export function exportURL(name: string, input: Record<string, string>): string {
  return `/api/exports/${enc(name)}${query(input)}`;
}

/** Downloads an export: the file, or an ApiError where the engine refused. */
export async function download(name: string, input: Record<string, string>, fallbackName: string): Promise<string> {
  let res: Response;
  try {
    res = await fetch(exportURL(name, input), { credentials: 'same-origin', headers: withPIN({}) });
  } catch {
    throw new ApiError(0, OFFLINE, 'offline');
  }
  if (!res.ok) {
    const data = (await readJSON(res)) as Record<string, unknown>;
    throw new ApiError(
      res.status,
      typeof data.error === 'string' && data.error ? data.error : sentenceFor(res.status),
      typeof data.code === 'string' ? data.code : '',
      typeof data.field === 'string' ? data.field : undefined,
      data,
    );
  }
  const cd = res.headers.get('Content-Disposition') || '';
  const m = /filename\*?=(?:UTF-8'')?"?([^";]+)"?/i.exec(cd);
  const file = m ? decodeURIComponent(m[1]) : fallbackName;
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = file;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
  return file;
}

// RAK Kit's sign-in and uploads (/api/auth/*, /api/uploads/*): the shapes the
// template's rakkit frontend calls.

export interface KitAnswer {
  ok: boolean;
  status: number;
  data: Record<string, unknown>;
}

export async function kitPost(path: string, body?: unknown): Promise<KitAnswer> {
  const init: RequestInit = {
    method: 'POST',
    credentials: 'same-origin',
    headers: withPIN({ Accept: 'application/json' }),
  };
  if (body !== undefined) {
    (init.headers as Record<string, string>)['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  let res: Response;
  try {
    res = await fetch(path, init);
  } catch {
    throw new ApiError(0, OFFLINE, 'offline');
  }
  return { ok: res.ok, status: res.status, data: (await readJSON(res)) as Record<string, unknown> };
}

export function sentenceOf(data: Record<string, unknown>, status: number): string {
  return typeof data.error === 'string' && data.error.trim() ? data.error : sentenceFor(status);
}
