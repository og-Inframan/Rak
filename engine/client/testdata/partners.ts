// The typed client of partners's backend: rak-engine's HTTP API, as its
// app.yaml says it. Made by `rak-engine client`; do not edit it: change
// the app.yaml and make it again.
//
//   import { api, EngineError } from './engine';
//   const products = await api.products.list();
//
// Calls are relative paths under /api, the session cookie sent by the
// browser (RAK Kit's sign-in). A refusal throws an EngineError: show its
// message, the app's own sentence; its field is the field it is about.

/** A time as the engine sends one: RFC 3339, in UTC. */
export type Timestamp = string;

/** What a field may be compared with in a list's query. */
export type Value = string | number | boolean | null;

/** A refusal: status 400 a value is wrong, 403 not allowed, 404 not there or not theirs, 409 not possible now, 503 starting. */
export class EngineError extends Error {
  readonly status: number;
  readonly code: string;
  readonly field?: string;
  constructor(status: number, code: string, message: string, field?: string) {
    super(message);
    this.name = 'EngineError';
    this.status = status;
    this.code = code;
    this.field = field;
  }
}

/** A page of a list: next, where there is one, asks for the page after. */
export interface Page<T> {
  items: T[];
  next?: string;
}

/** A list's query: a named filter, a search, a sort ("-created_at"), a page. */
export interface ListQuery<F extends string = string, W extends string = string> {
  filter?: F;
  q?: string;
  sort?: string | string[];
  limit?: number;
  after?: string;
  /** field == value, each. */
  where?: Partial<Record<W, Value>>;
}

/** What the person asking may do to a row now, as the engine decided each: a row's _can (none for anyone, nor where nothing may be done). */
export interface RowCan<T extends string = string, A extends string = string> {
  update: boolean;
  delete: boolean;
  /** "<flow>.<step>": the steps they would be let take now, given nothing (one that asks for input still asks). */
  transitions: T[];
  actions: A[];
}

/** A value of an answer and its type: money, int, count, text, timestamp, bool, or a ref to the collection To. */
export interface ValueDoc {
  name: string;
  type?: 'money' | 'int' | 'count' | 'text' | 'timestamp' | 'bool' | 'ref';
  to?: string;
}

/** A download: its body and the name the engine gave it. */
export interface Download {
  blob: Blob;
  filename: string;
}

/** The client's settings: another origin for the API, and headers every call sends (a test's X-Test-User, the admin's X-Admin-PIN). */
export interface Options {
  base?: string;
  headers?: Record<string, string>;
  fetch?: typeof fetch;
}

const OFFLINE = "Couldn't reach the app. Check your connection and try again.";

const settings: { base: string; headers: Record<string, string>; fetch?: typeof fetch } = { base: '', headers: {} };

/** Sets the client's settings (each call after it uses them). */
export function configure(options: Options): void {
  if (options.base !== undefined) settings.base = options.base.replace(/\/+$/, '');
  if (options.headers !== undefined) settings.headers = { ...options.headers };
  if (options.fetch !== undefined) settings.fetch = options.fetch;
}

function enc(segment: string): string {
  return encodeURIComponent(segment);
}

function queryOf(params: Record<string, unknown> | undefined): string {
  if (!params) return '';
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined) continue;
    q.set(k, v === null ? '' : String(v));
  }
  const s = q.toString();
  return s ? '?' + s : '';
}

/** The sentence of a refusal: the engine's own, else one for its status. */
function sentenceOf(data: { error?: unknown }, status: number): string {
  if (typeof data.error === 'string' && data.error.trim()) return data.error;
  if (status === 401) return 'Sign in first.';
  if (status === 403) return "You can't do that here.";
  if (status === 404) return 'That is not there.';
  if (status === 413) return 'That is too big.';
  if (status === 429) return 'Too many tries. Wait a little and try again.';
  if (status === 503) return 'The app is starting. Try again in a moment.';
  return 'Something went wrong. Try again in a minute.';
}

async function send(method: string, path: string, body?: unknown, params?: Record<string, unknown>): Promise<Response> {
  const headers: Record<string, string> = { Accept: 'application/json', ...settings.headers };
  const init: RequestInit = { method, credentials: 'same-origin', headers };
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  const doFetch = settings.fetch ?? fetch;
  try {
    return await doFetch(settings.base + path + queryOf(params), init);
  } catch {
    throw new EngineError(0, 'offline', OFFLINE);
  }
}

async function refusal(res: Response): Promise<EngineError> {
  let data: { error?: unknown; code?: unknown; field?: unknown } = {};
  try {
    const text = await res.text();
    data = text ? JSON.parse(text) : {};
  } catch {
    data = {};
  }
  const code = typeof data.code === 'string' ? data.code : 'error';
  const field = typeof data.field === 'string' ? data.field : undefined;
  return new EngineError(res.status, code, sentenceOf(data, res.status), field);
}

async function call<T>(method: string, path: string, body?: unknown, params?: Record<string, unknown>): Promise<T> {
  const res = await send(method, path, body, params);
  if (!res.ok) throw await refusal(res);
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

/** The app's shape as the person asking may use it: what the admin draws. */
export interface SchemaDoc {
  app: string;
  timezone: string;
  currency: string;
  /** staff: the person keeps the app (a staff role: from staff, or one that manages data not its own). */
  me: { signed_in: boolean; name: string; roles: string[]; scope: Record<string, string>; profile?: string; staff: boolean };
  collections: Array<{
    name: string;
    label: string;
    key?: string[];
    singleton?: boolean;
    fields: Array<Record<string, unknown> & { name: string; label: string; type: string }>;
    computed?: string[];
    /** The computed values, each with its type. */
    computed_types?: ValueDoc[];
    can: { list: boolean; get: boolean; create: boolean; update: boolean; delete: boolean; fields?: string[] };
    filters?: string[];
    /** sets: the row's fields the action sets. */
    actions?: Array<Record<string, unknown> & { name: string; label: string; sets?: string[] }>;
    flows?: Array<Record<string, unknown>>;
    checkout?: boolean;
    expand?: string[];
    order?: string[];
    /** The rows are the person's own: owned by them, or their profile. */
    own: boolean;
  }>;
  views: Array<{ name: string; include?: Array<{ collection: string; fields: string[]; types?: ValueDoc[] }> }>;
  reports: Array<{
    name: string;
    values: string[];
    lists: string[];
    value_types?: ValueDoc[];
    /** Each list: the collection its items are rows of, and the item field that names that row. */
    list_docs?: Array<{ name: string; from: string; key?: string; fields: ValueDoc[] }>;
  }>;
  exports: Array<{ name: string; format: string; range: boolean; columns: string[] }>;
  uploads: boolean;
  brand?: Record<string, string>;
  /** How a person signs in, and whether an admin PIN is set (never the PIN). */
  auth: { sign_in: Array<'phone_otp' | 'google'>; pin: boolean };
}

function listParams(query: ListQuery | undefined): Record<string, unknown> | undefined {
  if (!query) return undefined;
  const { where, sort, ...rest } = query;
  const params: Record<string, unknown> = { ...rest };
  if (sort !== undefined) params.sort = Array.isArray(sort) ? sort.join(',') : sort;
  if (where) for (const [k, v] of Object.entries(where)) params[k] = v;
  return params;
}
/** A role, in the app's order; anyone is everyone, signed in or not. */
export type Role = 'owner' | 'shopkeeper' | 'delivery' | 'member' | 'anyone';

/** The person asking, as the app sees them. */
export interface Me {
  signed_in: boolean;
  user: { id: string; name: string; email: string; phone: string } | null;
  name: string;
  roles: Role[];
  scope: Record<string, string>;
  profile?: string;
  /** The admin PIN opened the request. */
  pin?: boolean;
  /** The person keeps the app: one of their roles is a staff role. */
  staff: boolean;
}

// ── customers ──

/** A row of customers, as the engine answers it. */
export interface Customer {
  id: string;
  created_at: Timestamp;
  name: string;
}

// ── shops ──

/** A row of shops, as the engine answers it. */
export interface Shop {
  id: string;
  created_at: Timestamp;
  slug: string;
  name: string;
  is_open: boolean;
  opens_at: string;
  closes_at: string;
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<never, never>;
}

/** What a create of shops sends. */
export interface ShopCreate {
  slug?: string;
  name: string;
  is_open?: boolean;
  opens_at?: string;
  closes_at?: string;
}

/** What an update of shops may send (a role's grant may take fewer: the others keep their values). */
export interface ShopUpdate {
  slug?: string;
  name?: string;
  is_open?: boolean;
  opens_at?: string;
  closes_at?: string;
}

// ── partner_accounts ──

/** The states of the flow status of partner_accounts. */
export type PartnerAccountStatus = 'pending' | 'approved' | 'rejected';

/** A row of partner_accounts, as the engine answers it. */
export interface PartnerAccount {
  id: string;
  created_at: Timestamp;
  updated_at: Timestamp;
  user: string;
  role: 'shopkeeper' | 'delivery';
  name: string;
  phone: string;
  /** That shop was not found. */
  shop: string | null;
  shop_name: string;
  online: boolean;
  reject_reason: string;
  decided_at: Timestamp | null;
  status: PartnerAccountStatus;
  status_since: Timestamp;
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<'status.approve' | 'status.reject', 'set_online'>;
}

/** What a create of partner_accounts sends. */
export interface PartnerAccountCreate {
  role: 'shopkeeper' | 'delivery';
  name: string;
  phone: string;
  /** That shop was not found. */
  shop?: string | null;
  shop_name?: string;
  online?: boolean;
  reject_reason?: string;
  decided_at?: Timestamp | null;
}

/** What an update of partner_accounts may send (a role's grant may take fewer: the others keep their values). */
export interface PartnerAccountUpdate {
  role?: 'shopkeeper' | 'delivery';
  name?: string;
  phone?: string;
  /** That shop was not found. */
  shop?: string | null;
  shop_name?: string;
  online?: boolean;
  reject_reason?: string;
  decided_at?: Timestamp | null;
}

/** What the step approve of the flow status of partner_accounts takes. */
export interface PartnerAccountStatusApproveInput {
  /** That shop was not found. */
  shop?: string | null;
}

/** What the step reject of the flow status of partner_accounts takes. */
export interface PartnerAccountStatusRejectInput {
  reason: string;
}

/** What the action set_online of partner_accounts takes. */
export interface PartnerAccountSetOnlineInput {
  online: boolean;
}

// ── orders ──

/** The states of the flow status of orders. */
export type OrderStatus = 'pending' | 'packed' | 'out_for_delivery' | 'delivered';

/** A row of orders, as the engine answers it. */
export interface Order {
  id: string;
  created_at: Timestamp;
  updated_at: Timestamp;
  order_code: string;
  shop: string;
  customer_name: string;
  fulfilment: 'delivery' | 'pickup';
  payment_method: 'cod' | 'upi';
  grand_total: number;
  delivery_partner: string | null;
  taken_at: Timestamp | null;
  delivered_at: Timestamp | null;
  status: OrderStatus;
  status_since: Timestamp;
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<'status.pack' | 'status.out' | 'status.delivered', 'take'>;
}

/** What a create of orders sends. */
export interface OrderCreate {
  shop: string;
  customer_name: string;
  fulfilment: 'delivery' | 'pickup';
  payment_method: 'cod' | 'upi';
  grand_total?: number;
  delivery_partner?: string | null;
  taken_at?: Timestamp | null;
  delivered_at?: Timestamp | null;
}

// ── views, reports, exports ──

/** The view delivery_board: its collections' rows, each as the person may read them. */
export interface DeliveryBoardView {
  orders: Array<{
    id: string;
    order_code: string;
    status: OrderStatus;
    shop: string;
    grand_total: number;
    payment_method: 'cod' | 'upi';
    delivery_partner: string | null;
  }>;
}

/** What the report deliveries is asked with (its query). */
export interface DeliveriesReportInput {
  partner?: string;
  [name: string]: string | undefined;
}

/** The report deliveries. */
export interface DeliveriesReport {
  /** orders.filter(o, o.taken_at >= now.day).size() */
  taken_today: number;
  /** orders.filter(o, o.status == 'delivered' && o.delivered_at >= now.day).size() */
  delivered_today: number;
  /** orders.filter(o, o.status == 'delivered' && o.payment_method == 'cod' && o.delivered_at >= now.day).map(o, o.grand_total).sum() */
  cod_cash_today: number;
  today: Array<{
    id: string;
    order_code: string;
    status: OrderStatus;
    shop: string;
    grand_total: number;
    payment_method: 'cod' | 'upi';
    partner: string;
  }>;
  partners?: Array<{
    id: string;
    name: string;
    online: boolean;
    delivered_today: number;
    cod_cash_today: number;
  }>;
}

/** What the report partner_me is asked with (its query). */
export interface PartnerMeReportInput {
  [name: string]: string | undefined;
}

/** The report partner_me. */
export interface PartnerMeReport {
  /** 'owner' in me.roles ? 'owner' : 'shopkeeper' in me.roles ? 'shopkeeper' : 'delivery' in me.roles ? 'delivery' : partner_accounts.size() == 0 ? 'new' : partner_accounts[0].status */
  state: 'owner' | 'shopkeeper' | 'delivery' | 'new' | PartnerAccountStatus;
  account: Array<{
    id: string;
    role: 'shopkeeper' | 'delivery';
    name: string;
    phone: string;
    status: PartnerAccountStatus;
    reject_reason: string;
    shop: string;
    online: boolean;
  }>;
}

// ── the routes ──

/** The routes of customers. */
const customersRoutes = {
};

/** The routes of shops. */
const shopsRoutes = {
  /** GET /api/c/shops */
  list: (query?: ListQuery<string, 'id' | 'slug' | 'name' | 'is_open' | 'opens_at' | 'closes_at'>): Promise<Page<Shop>> =>
    call<Page<Shop>>('GET', '/api/c/shops', undefined, listParams(query)),
  /** GET /api/c/shops/:id (an id) */
  get: (id: string): Promise<Shop> => call<Shop>('GET', `/api/c/shops/${enc(id)}`),
  /** POST /api/c/shops */
  create: (input: ShopCreate): Promise<Shop> => call<Shop>('POST', '/api/c/shops', input),
  /** PATCH /api/c/shops/:id */
  update: (id: string, input: ShopUpdate): Promise<Shop> => call<Shop>('PATCH', `/api/c/shops/${enc(id)}`, input),
};

/** The routes of partner_accounts. */
const partnerAccountsRoutes = {
  /** GET /api/c/partner_accounts */
  list: (query?: ListQuery<'pending' | 'approved', 'id' | 'user' | 'role' | 'name' | 'phone' | 'shop' | 'shop_name' | 'online' | 'reject_reason' | 'decided_at' | 'status'>): Promise<Page<PartnerAccount>> =>
    call<Page<PartnerAccount>>('GET', '/api/c/partner_accounts', undefined, listParams(query)),
  /** GET /api/c/partner_accounts/:id (an id) */
  get: (id: string): Promise<PartnerAccount> => call<PartnerAccount>('GET', `/api/c/partner_accounts/${enc(id)}`),
  /** POST /api/c/partner_accounts */
  create: (input: PartnerAccountCreate): Promise<PartnerAccount> => call<PartnerAccount>('POST', '/api/c/partner_accounts', input),
  /** PATCH /api/c/partner_accounts/:id */
  update: (id: string, input: PartnerAccountUpdate): Promise<PartnerAccount> => call<PartnerAccount>('PATCH', `/api/c/partner_accounts/${enc(id)}`, input),
  /** The flows' steps a person may take (the server decides each). */
  flows: {
    status: {
      /** pending → approved (owner) */
      approve: (id: string, input?: PartnerAccountStatusApproveInput): Promise<PartnerAccount> => call<PartnerAccount>('POST', `/api/c/partner_accounts/${enc(id)}/flows/status/approve`, input ?? {}),
      /** pending → rejected (owner) */
      reject: (id: string, input: PartnerAccountStatusRejectInput): Promise<PartnerAccount> => call<PartnerAccount>('POST', `/api/c/partner_accounts/${enc(id)}/flows/status/reject`, input ?? {}),
    },
  },
  actions: {
    /** POST /api/c/partner_accounts/:id/actions/set_online (delivery) */
    set_online: (id: string, input: PartnerAccountSetOnlineInput): Promise<PartnerAccount> => call<PartnerAccount>('POST', `/api/c/partner_accounts/${enc(id)}/actions/set_online`, input ?? {}),
  },
};

/** The routes of orders. */
const ordersRoutes = {
  /** GET /api/c/orders */
  list: (query?: ListQuery<'open' | 'mine' | 'today', 'id' | 'order_code' | 'shop' | 'customer_name' | 'fulfilment' | 'payment_method' | 'grand_total' | 'delivery_partner' | 'taken_at' | 'delivered_at' | 'status'>): Promise<Page<Order>> =>
    call<Page<Order>>('GET', '/api/c/orders', undefined, listParams(query)),
  /** GET /api/c/orders/:id (an id) */
  get: (id: string): Promise<Order> => call<Order>('GET', `/api/c/orders/${enc(id)}`),
  /** POST /api/c/orders */
  create: (input: OrderCreate): Promise<Order> => call<Order>('POST', '/api/c/orders', input),
  /** The flows' steps a person may take (the server decides each). */
  flows: {
    status: {
      /** pending → packed (owner, shopkeeper) */
      pack: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/status/pack`, {}),
      /** packed → out_for_delivery (owner, shopkeeper, delivery) */
      out: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/status/out`, {}),
      /** out_for_delivery → delivered (owner, shopkeeper, delivery) */
      delivered: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/status/delivered`, {}),
    },
  },
  actions: {
    /** POST /api/c/orders/:id/actions/take (delivery) */
    take: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/actions/take`, {}),
  },
};

/** Every route of the app, by what it is about. */
export const api = {
  /** GET /api/me: who is asking, their roles and scope. */
  me: (): Promise<Me> => call<Me>('GET', '/api/me'),
  /** GET /api/_schema: the app as the person asking may use it. */
  schema: (): Promise<SchemaDoc> => call<SchemaDoc>('GET', '/api/_schema'),
  /** Every collection, by its name. */
  c: {
    customers: customersRoutes,
    shops: shopsRoutes,
    partner_accounts: partnerAccountsRoutes,
    orders: ordersRoutes,
  },
  customers: customersRoutes,
  shops: shopsRoutes,
  partner_accounts: partnerAccountsRoutes,
  orders: ordersRoutes,
  views: {
    /** GET /api/views/delivery_board */
    delivery_board: (): Promise<DeliveryBoardView> => call<DeliveryBoardView>('GET', '/api/views/delivery_board'),
  },
  reports: {
    /** GET /api/reports/deliveries */
    deliveries: (input?: DeliveriesReportInput): Promise<DeliveriesReport> => call<DeliveriesReport>('GET', '/api/reports/deliveries', undefined, input),
    /** GET /api/reports/partner_me */
    partner_me: (input?: PartnerMeReportInput): Promise<PartnerMeReport> => call<PartnerMeReport>('GET', '/api/reports/partner_me', undefined, input),
  },
  exports: {
  },
  configure,
};

export default api;
