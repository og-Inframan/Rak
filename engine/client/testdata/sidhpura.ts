// The typed client of apni-dukaan's backend: rak-engine's HTTP API, as its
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
function downloadURL(path: string, params?: Record<string, unknown>): string {
  return settings.base + path + queryOf(params);
}

async function download(path: string, params?: Record<string, unknown>): Promise<Download> {
  const res = await send('GET', path, undefined, params);
  if (!res.ok) throw await refusal(res);
  const disposition = res.headers.get('Content-Disposition') ?? '';
  const m = /filename\*?=(?:UTF-8'')?"?([^";]+)"?/i.exec(disposition);
  const filename = m ? decodeURIComponent(m[1]) : path.split('/').pop() ?? 'download';
  return { blob: await res.blob(), filename };
}
/** A role, in the app's order; anyone is everyone, signed in or not. */
export type Role = 'owner' | 'shopkeeper' | 'customer' | 'anyone';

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

// ── categories ──

/** A row of categories, as the engine answers it. */
export interface Category {
  id: string;
  created_at: Timestamp;
  slug: string;
  name: string;
  short: string;
  name_hindi: string;
  short_hindi: string;
  position: number;
}

// ── shops ──

/** A row of shops, as the engine answers it. */
export interface Shop {
  id: string;
  created_at: Timestamp;
  slug: string;
  name: string;
  photo: string;
  description: string;
  address: string;
  area: string;
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  phone: string;
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  whatsapp: string;
  /** That UPI ID does not look right. It is like name@bank. */
  upi_id: string;
  /** Enter the opening and closing time as hours and minutes, like 07:00. */
  opens_at: string;
  /** Enter the opening and closing time as hours and minutes, like 07:00. */
  closes_at: string;
  is_open: boolean;
  pickup_available: boolean;
  delivery_available: boolean;
  /** computed: is_open && now.time >= opens_at && now.time < closes_at */
  open_now: boolean;
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<never, never>;
}

/** What a create of shops sends. */
export interface ShopCreate {
  slug?: string;
  name: string;
  photo?: string;
  description?: string;
  address: string;
  area: string;
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  phone?: string;
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  whatsapp?: string;
  /** That UPI ID does not look right. It is like name@bank. */
  upi_id?: string;
  /** Enter the opening and closing time as hours and minutes, like 07:00. */
  opens_at?: string;
  /** Enter the opening and closing time as hours and minutes, like 07:00. */
  closes_at?: string;
  is_open?: boolean;
  pickup_available?: boolean;
  delivery_available?: boolean;
}

/** What an update of shops may send (a role's grant may take fewer: the others keep their values). One that sends none of the fields the person may change is refused: "Nothing to change." */
export interface ShopUpdate {
  slug?: string;
  name?: string;
  photo?: string;
  description?: string;
  address?: string;
  area?: string;
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  phone?: string;
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  whatsapp?: string;
  /** That UPI ID does not look right. It is like name@bank. */
  upi_id?: string;
  /** Enter the opening and closing time as hours and minutes, like 07:00. */
  opens_at?: string;
  /** Enter the opening and closing time as hours and minutes, like 07:00. */
  closes_at?: string;
  is_open?: boolean;
  pickup_available?: boolean;
  delivery_available?: boolean;
}

// ── shopkeepers ──

/** A row of shopkeepers, as the engine answers it. */
export interface Shopkeeper {
  id: string;
  created_at: Timestamp;
  shop: string | null;
  name: string;
  phone: string;
  /** That Google email does not look right. */
  email: string;
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<never, never>;
}

/** What a create of shopkeepers sends. */
export interface ShopkeeperCreate {
  shop?: string | null;
  name: string;
  phone: string;
  /** That Google email does not look right. */
  email?: string;
}

// ── products ──

/** A row of products, as the engine answers it. */
export interface Product {
  id: string;
  created_at: Timestamp;
  shop: string | null;
  name: string;
  name_hindi: string;
  /** Choose one of the categories. */
  category: string | null;
  unit: string;
  /** Enter a price above ₹0. */
  price: number;
  mrp: number | null;
  /** Stock must be 0 or more. */
  stock_count: number;
  is_active: boolean;
  photo: string;
  featured: boolean;
  /** computed: category == 'beverages' ? 'bottle' : 'carton' */
  pack: 'bottle' | 'carton';
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<never, 'adjust_stock'>;
}

/** What a create of products sends. */
export interface ProductCreate {
  shop?: string | null;
  name: string;
  name_hindi?: string;
  /** Choose one of the categories. */
  category?: string | null;
  unit: string;
  /** Enter a price above ₹0. */
  price?: number;
  mrp?: number | null;
  /** Stock must be 0 or more. */
  stock_count?: number;
  is_active?: boolean;
  photo?: string;
  featured?: boolean;
}

/** What an update of products may send (a role's grant may take fewer: the others keep their values). One that sends none of the fields the person may change is refused: "Nothing to change." */
export interface ProductUpdate {
  shop?: string | null;
  name?: string;
  name_hindi?: string;
  /** Choose one of the categories. */
  category?: string | null;
  unit?: string;
  /** Enter a price above ₹0. */
  price?: number;
  mrp?: number | null;
  /** Stock must be 0 or more. */
  stock_count?: number;
  is_active?: boolean;
  photo?: string;
  featured?: boolean;
}

/** What the action adjust_stock of products takes. */
export interface ProductAdjustStockInput {
  delta?: number;
}

// ── delivery_areas ──

/** A row of delivery_areas, as the engine answers it. */
export interface DeliveryArea {
  id: string;
  created_at: Timestamp;
  name: string;
  /** Choose town or village. */
  kind: 'town' | 'village';
  position: number;
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<never, never>;
}

/** What a create of delivery_areas sends. */
export interface DeliveryAreaCreate {
  name: string;
  /** Choose town or village. */
  kind?: 'town' | 'village';
  position?: number;
}

// ── business ──

/** A row of business, as the engine answers it. */
export interface Business {
  id: string;
  created_at: Timestamp;
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  phone: string;
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  whatsapp: string;
  /** That email does not look right. */
  email: string;
  address: string;
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<never, never>;
}

/** What an update of business may send (a role's grant may take fewer: the others keep their values). One that sends none of the fields the person may change is refused: "Nothing to change." */
export interface BusinessUpdate {
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  phone?: string;
  /** Enter a 10-digit mobile number for the phone and WhatsApp. */
  whatsapp?: string;
  /** That email does not look right. */
  email?: string;
  address?: string;
}

// ── customers ──

/** A row of customers, as the engine answers it. */
export interface Customer {
  id: string;
  created_at: Timestamp;
  name: string;
  /** Enter a 10-digit Indian mobile number. */
  phone: string;
  email: string;
  /** Choose Hinglish or Hindi. */
  language: 'hinglish' | 'hindi';
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<never, never>;
}

/** What an update of customers may send (a role's grant may take fewer: the others keep their values). One that sends none of the fields the person may change is refused: "Nothing to change." */
export interface CustomerUpdate {
  name?: string;
  /** Enter a 10-digit Indian mobile number. */
  phone?: string;
  /** Choose Hinglish or Hindi. */
  language?: 'hinglish' | 'hindi';
}

// ── addresses ──

/** A row of addresses, as the engine answers it. */
export interface Address {
  id: string;
  created_at: Timestamp;
  customer: string | null;
  /** Choose Home, Work or Other as the label. */
  label: 'Home' | 'Work' | 'Other';
  custom_label: string;
  house_street: string;
  /** Choose an area from the list. */
  area: string;
  village: string;
  landmark: string;
  /** The pincode must be 6 digits. */
  pincode: string;
  is_default: boolean;
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<never, never>;
}

/** What a create of addresses sends. */
export interface AddressCreate {
  /** Choose Home, Work or Other as the label. */
  label?: 'Home' | 'Work' | 'Other';
  custom_label?: string;
  house_street: string;
  /** Choose an area from the list. */
  area: string;
  village?: string;
  landmark?: string;
  /** The pincode must be 6 digits. */
  pincode?: string;
  is_default?: boolean;
}

/** What an update of addresses may send (a role's grant may take fewer: the others keep their values). One that sends none of the fields the person may change is refused: "Nothing to change." */
export interface AddressUpdate {
  /** Choose Home, Work or Other as the label. */
  label?: 'Home' | 'Work' | 'Other';
  custom_label?: string;
  house_street?: string;
  /** Choose an area from the list. */
  area?: string;
  village?: string;
  landmark?: string;
  /** The pincode must be 6 digits. */
  pincode?: string;
  is_default?: boolean;
}

// ── wishlist ──

/** A row of wishlist, as the engine answers it. */
export interface Wishlist {
  id: string;
  created_at: Timestamp;
  customer: string | null;
  /** That product was not found. */
  product: string | null;
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<never, never>;
}

/** What a create of wishlist sends. */
export interface WishlistCreate {
  /** That product was not found. */
  product?: string | null;
}

// ── orders ──

/** The states of the flow status of orders. */
export type OrderStatus = 'pending' | 'confirmed' | 'packed' | 'out_for_delivery' | 'ready_for_pickup' | 'delivered' | 'cancelled';

/** The states of the flow payment_status of orders. */
export type OrderPaymentStatus = 'upi_pending' | 'cod_due' | 'upi_claimed' | 'paid' | 'refund_due' | 'refunded';

/** A row of orders, as the engine answers it. */
export interface Order {
  id: string;
  created_at: Timestamp;
  updated_at: Timestamp;
  order_code: string;
  customer: string | null;
  /** We could not find that shop. */
  shop: string | Shop | null;
  customer_name: string;
  customer_phone: string;
  /** Choose delivery or pickup. */
  fulfilment: 'delivery' | 'pickup';
  /** Choose one of your saved addresses. */
  address: string | null;
  address_text: string;
  /** The note is too long (200 letters at most). */
  note: string;
  /** Choose how you will pay. */
  payment_method: 'cod' | 'upi';
  /** The UTR is 6 to 30 letters and digits. Leave it empty if you do not have it. */
  upi_reference: string;
  cancelled_by: '' | 'customer' | 'shop' | 'system';
  cancel_reason: string;
  promise_min: number;
  promise_max: number;
  delivery_otp?: string;
  whatsapp_bill_sent_at: Timestamp | null;
  status: OrderStatus;
  status_since: Timestamp;
  payment_status: OrderPaymentStatus;
  payment_status_since: Timestamp;
  items_total: number;
  delivery_fee: number;
  grand_total: number;
  order_items?: OrderItem[];
  order_events?: OrderEvent[];
  /** What the person asking may do to this row now (none for anyone, nor where nothing may be done). */
  _can?: RowCan<'status.confirm' | 'status.pack' | 'status.dispatch' | 'status.ready' | 'status.deliver' | 'status.cancel' | 'payment_status.claim' | 'payment_status.mark_paid' | 'payment_status.refunded', 'bill_sent'>;
}

/** A line of the cart a checkout of orders sends: a product and how many (at most 99). */
export interface OrderLine {
  product: string;
  qty: number;
}

/** What a checkout of orders sends: the cart and the row's own fields. */
export interface OrderCheckout {
  items: OrderLine[];
  /** We could not find that shop. */
  shop?: string | null;
  customer_name: string;
  customer_phone: string;
  /** Choose delivery or pickup. */
  fulfilment?: 'delivery' | 'pickup';
  /** Choose one of your saved addresses. */
  address?: string | null;
  /** The note is too long (200 letters at most). */
  note?: string;
  /** Choose how you will pay. */
  payment_method?: 'cod' | 'upi';
}

/** What a checkout of orders answers. */
export type OrderPlaced = Pick<Order, 'id' | 'order_code'>;

/** What the step cancel of the flow status of orders takes. */
export interface OrderStatusCancelInput {
  reason?: string;
}

/** What the step claim of the flow payment_status of orders takes. */
export interface OrderPaymentStatusClaimInput {
  /** The UTR is 6 to 30 letters and digits. Leave it empty if you do not have it. */
  utr?: string;
}

// ── order_items ──

/** A row of order_items, as the engine answers it. */
export interface OrderItem {
  id: string;
  created_at: Timestamp;
  order: string | null;
  product: string | null;
  name: string;
  unit: string;
  price: number;
  quantity: number;
}

// ── order_events ──

/** A row of order_events, as the engine answers it. */
export interface OrderEvent {
  id: string;
  created_at: Timestamp;
  order: string | null;
  status: string;
  at: Timestamp | null;
}

// ── views, reports, exports ──

/** The view catalog: its collections' rows, each as the person may read them. */
export interface CatalogView {
  categories: Category[];
  shops: Shop[];
  products: Array<{
    id: string;
    shop: string;
    name: string;
    name_hindi: string;
    category: string | null;
    unit: string;
    price: number;
    mrp: number | null;
    stock_count: number;
    is_active: boolean;
    photo: string;
    pack: 'bottle' | 'carton';
    featured: boolean;
  }>;
}

/** What the report dashboard is asked with (its query). */
export interface DashboardReportInput {
  shop?: string;
  [name: string]: string | undefined;
}

/** The report dashboard. */
export interface DashboardReport {
  /** orders.filter(o, o.created_at >= now.day && o.status != 'cancelled').size() */
  today_orders: number;
  /** orders.filter(o, o.created_at >= now.day && o.status == 'delivered').map(o, o.grand_total).sum() */
  today_sales: number;
  /** orders.filter(o, o.created_at >= now.day && o.payment_method == 'cod' && !(o.status in ['delivered', 'cancelled'])).map(o, o.grand_total).sum() */
  cod_to_collect: number;
  /** orders.filter(o, o.created_at >= now.day && o.payment_status == 'paid').map(o, o.grand_total).sum() */
  upi_received: number;
  /** orders.filter(o, o.status == 'pending').size() */
  new_orders: number;
  low_stock: Array<{
    id: string;
    name: string;
    unit: string;
    shop: string;
    stock_count: number;
  }>;
  shops?: Array<{
    shop_id: string;
    name: string;
    today_orders: number;
    today_sales: number;
    month_orders: number;
    month_sales: number;
  }>;
}

/** What the export orders is asked with: from and to are days (YYYY-MM-DD) in the app's zone. */
export interface OrdersExportInput {
  from: string;
  to: string;
  shop?: string;
  [name: string]: string | undefined;
}

// ── the routes ──

/** The routes of categories. */
const categoriesRoutes = {
  /** GET /api/c/categories */
  list: (query?: ListQuery<string, 'id' | 'slug' | 'name' | 'short' | 'name_hindi' | 'short_hindi' | 'position'>): Promise<Page<Category>> =>
    call<Page<Category>>('GET', '/api/c/categories', undefined, listParams(query)),
  /** GET /api/c/categories/:id (an id, or its slug) */
  get: (id: string): Promise<Category> => call<Category>('GET', `/api/c/categories/${enc(id)}`),
};

/** The routes of shops. */
const shopsRoutes = {
  /** GET /api/c/shops */
  list: (query?: ListQuery<string, 'id' | 'slug' | 'name' | 'photo' | 'description' | 'address' | 'area' | 'phone' | 'whatsapp' | 'upi_id' | 'opens_at' | 'closes_at' | 'is_open' | 'pickup_available' | 'delivery_available'>): Promise<Page<Shop>> =>
    call<Page<Shop>>('GET', '/api/c/shops', undefined, listParams(query)),
  /** GET /api/c/shops/:id (an id) */
  get: (id: string): Promise<Shop> => call<Shop>('GET', `/api/c/shops/${enc(id)}`),
  /** POST /api/c/shops */
  create: (input: ShopCreate): Promise<Shop> => call<Shop>('POST', '/api/c/shops', input),
  /** PATCH /api/c/shops/:id */
  update: (id: string, input: ShopUpdate): Promise<Shop> => call<Shop>('PATCH', `/api/c/shops/${enc(id)}`, input),
};

/** The routes of shopkeepers. */
const shopkeepersRoutes = {
  /** GET /api/c/shopkeepers */
  list: (query?: ListQuery<string, 'id' | 'shop' | 'name' | 'phone' | 'email'>): Promise<Page<Shopkeeper>> =>
    call<Page<Shopkeeper>>('GET', '/api/c/shopkeepers', undefined, listParams(query)),
  /** GET /api/c/shopkeepers/:id (an id) */
  get: (id: string): Promise<Shopkeeper> => call<Shopkeeper>('GET', `/api/c/shopkeepers/${enc(id)}`),
  /** POST /api/c/shopkeepers */
  create: (input: ShopkeeperCreate): Promise<Shopkeeper> => call<Shopkeeper>('POST', '/api/c/shopkeepers', input),
  /** DELETE /api/c/shopkeepers/:id */
  delete: (id: string): Promise<void> => call<void>('DELETE', `/api/c/shopkeepers/${enc(id)}`),
};

/** The routes of products. */
const productsRoutes = {
  /** GET /api/c/products */
  list: (query?: ListQuery<string, 'id' | 'shop' | 'name' | 'name_hindi' | 'category' | 'unit' | 'price' | 'mrp' | 'stock_count' | 'is_active' | 'photo' | 'featured'>): Promise<Page<Product>> =>
    call<Page<Product>>('GET', '/api/c/products', undefined, listParams(query)),
  /** GET /api/c/products/:id (an id) */
  get: (id: string): Promise<Product> => call<Product>('GET', `/api/c/products/${enc(id)}`),
  /** POST /api/c/products */
  create: (input: ProductCreate): Promise<Product> => call<Product>('POST', '/api/c/products', input),
  /** PATCH /api/c/products/:id */
  update: (id: string, input: ProductUpdate): Promise<Product> => call<Product>('PATCH', `/api/c/products/${enc(id)}`, input),
  /** DELETE /api/c/products/:id */
  delete: (id: string): Promise<void> => call<void>('DELETE', `/api/c/products/${enc(id)}`),
  actions: {
    /** POST /api/c/products/:id/actions/adjust_stock (owner, shopkeeper) */
    adjust_stock: (id: string, input?: ProductAdjustStockInput): Promise<Product> => call<Product>('POST', `/api/c/products/${enc(id)}/actions/adjust_stock`, input ?? {}),
  },
};

/** The routes of delivery_areas. */
const deliveryAreasRoutes = {
  /** GET /api/c/delivery_areas */
  list: (query?: ListQuery<string, 'id' | 'name' | 'kind' | 'position'>): Promise<Page<DeliveryArea>> =>
    call<Page<DeliveryArea>>('GET', '/api/c/delivery_areas', undefined, listParams(query)),
  /** GET /api/c/delivery_areas/:id (an id) */
  get: (id: string): Promise<DeliveryArea> => call<DeliveryArea>('GET', `/api/c/delivery_areas/${enc(id)}`),
  /** POST /api/c/delivery_areas */
  create: (input: DeliveryAreaCreate): Promise<DeliveryArea> => call<DeliveryArea>('POST', '/api/c/delivery_areas', input),
  /** DELETE /api/c/delivery_areas/:id */
  delete: (id: string): Promise<void> => call<void>('DELETE', `/api/c/delivery_areas/${enc(id)}`),
};

/** The routes of business. */
const businessRoutes = {
  /** GET /api/c/business/:id (an id) */
  get: (id: string): Promise<Business> => call<Business>('GET', `/api/c/business/${enc(id)}`),
  /** PATCH /api/c/business/:id */
  update: (id: string, input: BusinessUpdate): Promise<Business> => call<Business>('PATCH', `/api/c/business/${enc(id)}`, input),
};

/** The routes of customers. */
const customersRoutes = {
  /** GET /api/c/customers/:id (an id) */
  get: (id: string): Promise<Customer> => call<Customer>('GET', `/api/c/customers/${enc(id)}`),
  /** PATCH /api/c/customers/:id */
  update: (id: string, input: CustomerUpdate): Promise<Customer> => call<Customer>('PATCH', `/api/c/customers/${enc(id)}`, input),
};

/** The routes of addresses. */
const addressesRoutes = {
  /** GET /api/c/addresses */
  list: (query?: ListQuery<string, 'id' | 'customer' | 'label' | 'custom_label' | 'house_street' | 'area' | 'village' | 'landmark' | 'pincode' | 'is_default'>): Promise<Page<Address>> =>
    call<Page<Address>>('GET', '/api/c/addresses', undefined, listParams(query)),
  /** GET /api/c/addresses/:id (an id) */
  get: (id: string): Promise<Address> => call<Address>('GET', `/api/c/addresses/${enc(id)}`),
  /** POST /api/c/addresses */
  create: (input: AddressCreate): Promise<Address> => call<Address>('POST', '/api/c/addresses', input),
  /** PATCH /api/c/addresses/:id */
  update: (id: string, input: AddressUpdate): Promise<Address> => call<Address>('PATCH', `/api/c/addresses/${enc(id)}`, input),
  /** DELETE /api/c/addresses/:id */
  delete: (id: string): Promise<void> => call<void>('DELETE', `/api/c/addresses/${enc(id)}`),
};

/** The routes of wishlist. */
const wishlistRoutes = {
  /** GET /api/c/wishlist */
  list: (query?: ListQuery<string, 'id' | 'customer' | 'product'>): Promise<Page<Wishlist>> =>
    call<Page<Wishlist>>('GET', '/api/c/wishlist', undefined, listParams(query)),
  /** POST /api/c/wishlist */
  create: (input: WishlistCreate): Promise<Wishlist> => call<Wishlist>('POST', '/api/c/wishlist', input),
  /** DELETE /api/c/wishlist/:id */
  delete: (id: string): Promise<void> => call<void>('DELETE', `/api/c/wishlist/${enc(id)}`),
};

/** The routes of orders. */
const ordersRoutes = {
  /** GET /api/c/orders */
  list: (query?: ListQuery<'new' | 'progress' | 'done' | 'cancelled', 'id' | 'order_code' | 'customer' | 'shop' | 'customer_name' | 'customer_phone' | 'fulfilment' | 'address' | 'address_text' | 'note' | 'payment_method' | 'upi_reference' | 'cancelled_by' | 'cancel_reason' | 'promise_min' | 'promise_max' | 'delivery_otp' | 'whatsapp_bill_sent_at' | 'status' | 'payment_status'>): Promise<Page<Order>> =>
    call<Page<Order>>('GET', '/api/c/orders', undefined, listParams(query)),
  /** GET /api/c/orders/:id (an id, or its order_code) */
  get: (id: string): Promise<Order> => call<Order>('GET', `/api/c/orders/${enc(id)}`),
  /** POST /api/c/orders/checkout: the cart placed as a row (201). */
  checkout: (input: OrderCheckout): Promise<OrderPlaced> => call<OrderPlaced>('POST', '/api/c/orders/checkout', input),
  /** The flows' steps a person may take (the server decides each). */
  flows: {
    status: {
      /** pending → confirmed (owner, shopkeeper) */
      confirm: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/status/confirm`, {}),
      /** confirmed → packed (owner, shopkeeper) */
      pack: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/status/pack`, {}),
      /** packed → out_for_delivery (owner, shopkeeper) */
      dispatch: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/status/dispatch`, {}),
      /** packed → ready_for_pickup (owner, shopkeeper) */
      ready: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/status/ready`, {}),
      /** out_for_delivery, ready_for_pickup → delivered (owner, shopkeeper) */
      deliver: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/status/deliver`, {}),
      /** pending, confirmed, packed, out_for_delivery, ready_for_pickup → cancelled (customer, owner, shopkeeper) */
      cancel: (id: string, input?: OrderStatusCancelInput): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/status/cancel`, input ?? {}),
    },
    payment_status: {
      /** upi_pending, upi_claimed → upi_claimed (customer) */
      claim: (id: string, input?: OrderPaymentStatusClaimInput): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/payment_status/claim`, input ?? {}),
      /** upi_pending, upi_claimed → paid (owner, shopkeeper) */
      mark_paid: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/payment_status/mark_paid`, {}),
      /** refund_due → refunded (owner, shopkeeper) */
      refunded: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/flows/payment_status/refunded`, {}),
    },
  },
  actions: {
    /** POST /api/c/orders/:id/actions/bill_sent (owner, shopkeeper) */
    bill_sent: (id: string): Promise<Order> => call<Order>('POST', `/api/c/orders/${enc(id)}/actions/bill_sent`, {}),
  },
};

/** The routes of order_items. */
const orderItemsRoutes = {
  /** GET /api/c/order_items */
  list: (query?: ListQuery<string, 'id' | 'order' | 'product' | 'name' | 'unit' | 'price' | 'quantity'>): Promise<Page<OrderItem>> =>
    call<Page<OrderItem>>('GET', '/api/c/order_items', undefined, listParams(query)),
  /** GET /api/c/order_items/:id (an id) */
  get: (id: string): Promise<OrderItem> => call<OrderItem>('GET', `/api/c/order_items/${enc(id)}`),
};

/** The routes of order_events. */
const orderEventsRoutes = {
  /** GET /api/c/order_events */
  list: (query?: ListQuery<string, 'id' | 'order' | 'status' | 'at'>): Promise<Page<OrderEvent>> =>
    call<Page<OrderEvent>>('GET', '/api/c/order_events', undefined, listParams(query)),
  /** GET /api/c/order_events/:id (an id) */
  get: (id: string): Promise<OrderEvent> => call<OrderEvent>('GET', `/api/c/order_events/${enc(id)}`),
};

/** Every route of the app, by what it is about. */
export const api = {
  /** GET /api/me: who is asking, their roles and scope. */
  me: (): Promise<Me> => call<Me>('GET', '/api/me'),
  /** GET /api/_schema: the app as the person asking may use it. */
  schema: (): Promise<SchemaDoc> => call<SchemaDoc>('GET', '/api/_schema'),
  /** Every collection, by its name. */
  c: {
    categories: categoriesRoutes,
    shops: shopsRoutes,
    shopkeepers: shopkeepersRoutes,
    products: productsRoutes,
    delivery_areas: deliveryAreasRoutes,
    business: businessRoutes,
    customers: customersRoutes,
    addresses: addressesRoutes,
    wishlist: wishlistRoutes,
    orders: ordersRoutes,
    order_items: orderItemsRoutes,
    order_events: orderEventsRoutes,
  },
  categories: categoriesRoutes,
  shops: shopsRoutes,
  shopkeepers: shopkeepersRoutes,
  products: productsRoutes,
  delivery_areas: deliveryAreasRoutes,
  business: businessRoutes,
  customers: customersRoutes,
  addresses: addressesRoutes,
  wishlist: wishlistRoutes,
  orders: ordersRoutes,
  order_items: orderItemsRoutes,
  order_events: orderEventsRoutes,
  views: {
    /** GET /api/views/catalog */
    catalog: (): Promise<CatalogView> => call<CatalogView>('GET', '/api/views/catalog'),
  },
  reports: {
    /** GET /api/reports/dashboard */
    dashboard: (input?: DashboardReportInput): Promise<DashboardReport> => call<DashboardReport>('GET', '/api/reports/dashboard', undefined, input),
  },
  exports: {
    /** GET /api/exports/orders: a CSV download. */
    orders: {
      /** The download's address, for a link. */
      url: (input: OrdersExportInput): string => downloadURL('/api/exports/orders', input),
      download: (input: OrdersExportInput): Promise<Download> => download('/api/exports/orders', input),
    },
  },
  configure,
};

export default api;
