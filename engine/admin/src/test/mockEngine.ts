// A stand-in for rak-engine's HTTP contract over Sidhpura's rows, for the
// tests and for running the admin without an engine (scripts/mock-server.ts).
// It does what the admin needs to see: access by role, named filters, search,
// order, cursor paging, expand, each row's _can, refusals at their field,
// flows, actions, the dashboard and the CSV. It is not the engine.

import type { RowCan } from '../schema.ts';
import { KEEPERS_SHOP, PEOPLE, schemaFor, type Who } from './fixtures.ts';

type Row = Record<string, unknown> & { id: string };
type DB = Record<string, Row[]>;

export interface Answer {
  status: number;
  body: unknown;
  headers?: Record<string, string>;
}

const MIN = 60_000;
const TANYA = KEEPERS_SHOP; // 'shop-tanya'
const GUPTA = 'shop-gupta';

function seed(now: number): DB {
  const at = (minsAgo: number) => new Date(now - minsAgo * MIN).toISOString();
  const cats = [
    ['beverages', 'Beverages', 1],
    ['groceries-staples', 'Groceries & Staples', 2],
    ['dairy-bakery', 'Dairy & Bakery', 3],
    ['snacks-biscuits', 'Snacks & Biscuits', 4],
    ['personal-care', 'Personal Care', 5],
    ['household-essentials', 'Household Essentials', 6],
    ['fruits-vegetables', 'Fruits & Vegetables', 7],
    ['other', 'Other', 8],
  ] as const;
  const drinks: [string, string, string, number, number, number, boolean][] = [
    ['Thums Up', 'थम्स अप', '750 ml', 40, 40, 48, true],
    ['Coca-Cola', 'कोका-कोला', '750 ml', 40, 40, 36, false],
    ['Sprite', 'स्प्राइट', '750 ml', 40, 40, 36, true],
    ['Limca', 'लिम्का', '750 ml', 40, 40, 4, false],
    ['Pepsi', 'पेप्सी', '2.25 L', 95, 100, 12, false],
    ['Maaza Mango', 'माज़ा मैंगो', '600 ml', 40, 42, 30, true],
    ['Frooti', 'फ्रूटी', '600 ml', 38, 40, 30, false],
    ['Real Mixed Fruit Juice', 'रियल मिक्स्ड फ्रूट जूस', '1 L', 115, 125, 3, true],
    ['Bisleri Water', 'बिसलेरी पानी', '1 L', 20, 20, 60, true],
    ['Sting Energy', 'स्टिंग एनर्जी', '250 ml', 20, 20, 40, true],
    ['Red Bull', 'रेड बुल', '250 ml', 120, 125, 8, false],
    ['Amul Kool Kesar', 'अमूल कूल केसर', '180 ml', 25, 25, 0, true],
  ];
  const grocery: [string, string, string, number, number][] = [
    ['Aashirvaad Atta', 'groceries-staples', '5 kg', 265, 14],
    ['Tata Salt', 'groceries-staples', '1 kg', 28, 40],
    ['Amul Taaza Milk', 'dairy-bakery', '500 ml', 27, 2],
    ['Parle-G', 'snacks-biscuits', '250 g', 25, 50],
  ];
  let pid = 0;
  const products: Row[] = [
    ...drinks.map(([name, hindi, unit, price, mrp, stock, featured]) => ({
      id: String(++pid),
      shop: TANYA,
      name,
      name_hindi: hindi,
      category: 'beverages',
      unit,
      price,
      mrp,
      stock_count: stock,
      is_active: pid !== 11,
      updated_at: at(60 * 24),
      photo: '',
      featured,
      pack: 'bottle',
      created_at: at(60 * 24 * 30 - pid),
    })),
    ...grocery.map(([name, category, unit, price, stock]) => ({
      id: String(++pid),
      shop: GUPTA,
      name,
      name_hindi: '',
      category,
      unit,
      price,
      mrp: price,
      stock_count: stock,
      is_active: true,
      photo: '',
      featured: false,
      pack: 'carton',
      created_at: at(60 * 24 * 20 - pid),
    })),
  ];

  const shopRow = (id: string, slug: string, name: string, area: string, phone: string, upi: string, desc: string) => ({
    id,
    slug,
    name,
    photo: '',
    description: desc,
    address: `${area}, Kasganj 207246`,
    area,
    phone,
    whatsapp: phone,
    upi_id: upi,
    opens_at: '07:00',
    closes_at: '22:00',
    is_open: true,
    pickup_available: true,
    delivery_available: true,
    open_now: true,
    created_at: at(60 * 24 * 40),
  });

  const orders: Row[] = [];
  const items: Row[] = [];
  const events: Row[] = [];
  const mk = (
    n: number,
    minsAgo: number,
    who: [string, string, string],
    shop: string,
    fulfilment: string,
    pay: string,
    status: string,
    payStatus: string,
    lines: [string, number][],
    extra: Record<string, unknown> = {},
  ) => {
    const id = String(n);
    const prods = lines.map(([p, q]) => ({ p: products.find((x) => x.id === p)!, q }));
    const itemsTotal = prods.reduce((s, { p, q }) => s + (p.price as number) * q, 0);
    const fee = fulfilment === 'pickup' || itemsTotal >= 100 ? 0 : 20;
    orders.push({
      id,
      order_code: `AD-${1000 + n}`,
      customer: who[2],
      shop,
      customer_name: who[0],
      customer_phone: who[1],
      fulfilment,
      address: fulfilment === 'delivery' ? 'a1' : null,
      address_text: fulfilment === 'delivery' ? 'House 12, Gali No. 3, near Hanuman Mandir, Sidhpura — Main Bazaar, 207246' : '',
      note: '',
      payment_method: pay,
      upi_reference: '',
      cancelled_by: '',
      cancel_reason: '',
      promise_min: fulfilment === 'pickup' ? 10 : 15,
      promise_max: fulfilment === 'pickup' ? 15 : 20,
      delivery_otp: String(1000 + ((n * 7919) % 9000)),
      whatsapp_bill_sent_at: null,
      status,
      status_since: at(Math.max(0, minsAgo - 3)),
      payment_status: payStatus,
      payment_status_since: at(minsAgo),
      items_total: itemsTotal,
      delivery_fee: fee,
      grand_total: itemsTotal + fee,
      created_at: at(minsAgo),
      updated_at: at(Math.max(0, minsAgo - 3)),
      ...extra,
    });
    prods.forEach(({ p, q }) =>
      items.push({ id: String(items.length + 1), order: id, product: p.id, name: p.name, unit: p.unit, price: p.price, quantity: q }),
    );
    const path = ['pending', 'confirmed', 'packed', fulfilment === 'pickup' ? 'ready_for_pickup' : 'out_for_delivery', 'delivered'];
    const upto = status === 'cancelled' ? 1 : path.indexOf(status) + 1;
    path.slice(0, upto).forEach((s, i) => events.push({ id: String(events.length + 1), order: id, status: s, at: at(minsAgo - i * 4) }));
    if (status === 'cancelled') events.push({ id: String(events.length + 1), order: id, status: 'cancelled', at: at(minsAgo - 6) });
  };
  const asha: [string, string, string] = [PEOPLE.customer.name, PEOPLE.customer.phone, PEOPLE.customer.profile];
  const ravi: [string, string, string] = ['Ravi Kumar', '+919898012345', 'c-ravi'];
  const meena: [string, string, string] = ['Meena Devi', '+917599012345', 'c-meena'];
  mk(1, 60 * 26, ravi, TANYA, 'delivery', 'cod', 'delivered', 'cod_due', [['1', 2], ['9', 1]]);
  mk(2, 60 * 5, meena, TANYA, 'pickup', 'upi', 'delivered', 'paid', [['6', 3]]);
  mk(3, 95, asha, GUPTA, 'delivery', 'cod', 'cancelled', 'cod_due', [['13', 1]], { cancelled_by: 'shop', cancel_reason: 'Atta is out of stock today.' });
  mk(4, 48, ravi, TANYA, 'delivery', 'upi', 'packed', 'paid', [['5', 1], ['8', 1]]);
  mk(5, 31, meena, TANYA, 'pickup', 'cod', 'confirmed', 'cod_due', [['3', 2], ['10', 2]]);
  mk(6, 12, asha, TANYA, 'delivery', 'upi', 'pending', 'upi_claimed', [['1', 2], ['6', 1], ['9', 2]], { upi_reference: 'AXIS4382910' });
  mk(7, 4, ravi, TANYA, 'delivery', 'cod', 'pending', 'cod_due', [['2', 1], ['10', 3]], { note: 'Please ring the bell twice.' });
  mk(8, 1, meena, GUPTA, 'pickup', 'cod', 'pending', 'cod_due', [['14', 2], ['16', 1]]);

  return {
    categories: cats.map(([slug, name, position], i) => ({ id: `cat-${i + 1}`, slug, name, short: name.split(' ')[0], name_hindi: '', short_hindi: '', position })),
    shops: [
      shopRow(TANYA, 'tanya-agency', 'Tanya Agency', 'Sidhpura — Main Bazaar', '+918171516616', 'tanya@okaxis', 'Cold drinks, juice, paani aur energy drinks — hamesha thande.'),
      shopRow(GUPTA, 'gupta-kirana', 'Gupta Kirana Store', 'Sidhpura — Station Road', '+919412345678', '', 'Atta, dal, chawal aur roz ka saaman.'),
    ],
    shopkeepers: [
      { id: 'k1', shop: TANYA, name: PEOPLE.shopkeeper.name, phone: PEOPLE.shopkeeper.phone, email: '' },
      { id: 'k2', shop: GUPTA, name: 'Mahesh Gupta', phone: '+919412345678', email: 'mahesh.gupta@gmail.com' },
    ],
    products,
    delivery_areas: [
      { id: 'da1', name: 'Sidhpura (town)', kind: 'town', position: 1 },
      { id: 'da2', name: 'Sidhpura — Main Bazaar', kind: 'town', position: 2 },
      { id: 'da3', name: 'Sidhpura — Station Road', kind: 'town', position: 3 },
      { id: 'da4', name: 'Nearby village (type name)', kind: 'village', position: 4 },
    ],
    business: [{ id: 'biz', phone: '+918171516616', whatsapp: '+918171516616', email: '', address: '' }],
    customers: [
      { id: PEOPLE.customer.profile, name: PEOPLE.customer.name, phone: PEOPLE.customer.phone, email: PEOPLE.customer.email, language: 'hinglish' },
      { id: PEOPLE.owner.profile, name: PEOPLE.owner.name, phone: PEOPLE.owner.phone, email: PEOPLE.owner.email, language: 'hinglish' },
      { id: PEOPLE.shopkeeper.profile, name: PEOPLE.shopkeeper.name, phone: PEOPLE.shopkeeper.phone, email: '', language: 'hindi' },
      { id: 'c-ravi', name: 'Ravi Kumar', phone: '+919898012345', email: '', language: 'hinglish' },
      { id: 'c-meena', name: 'Meena Devi', phone: '+917599012345', email: '', language: 'hindi' },
    ],
    addresses: [
      { id: 'a1', customer: PEOPLE.customer.profile, label: 'Home', custom_label: '', house_street: 'House 12, Gali No. 3', area: 'da2', village: '', landmark: 'near Hanuman Mandir', pincode: '207246', is_default: true },
    ],
    wishlist: [{ id: 'w1', customer: PEOPLE.customer.profile, product: '6' }],
    orders,
    order_items: items,
    order_events: events,
  };
}

const ORDER_FILTERS: Record<string, (o: Row) => boolean> = {
  new: (o) => o.status === 'pending',
  progress: (o) => ['confirmed', 'packed', 'out_for_delivery', 'ready_for_pickup'].includes(String(o.status)),
  done: (o) => o.status === 'delivered',
  cancelled: (o) => o.status === 'cancelled',
};

const PHONE_RE = /^(\+91|91|0)?[6-9]\d{9}$/;
const MESSAGES: Record<string, Record<string, string>> = {
  shops: {
    name: "Enter the shop's name.",
    address: "Enter the shop's address.",
    area: "Enter the shop's area.",
    phone: 'Enter a 10-digit mobile number for the phone and WhatsApp.',
    whatsapp: 'Enter a 10-digit mobile number for the phone and WhatsApp.',
    upi_id: 'That UPI ID does not look right. It is like name@bank.',
  },
  products: {
    name: "Enter the product's name.",
    unit: 'Enter the unit, like 750 ml or 1 kg.',
    price: 'Enter a price above ₹0.',
    stock_count: 'Stock must be 0 or more.',
  },
  shopkeepers: { name: "Enter the shopkeeper's name.", phone: "Enter the shopkeeper's 10-digit mobile number." },
  delivery_areas: { name: "Enter the area's name.", kind: 'Choose town or village.' },
  business: { phone: 'Enter a 10-digit mobile number for the phone and WhatsApp.', whatsapp: 'Enter a 10-digit mobile number for the phone and WhatsApp.' },
  customers: { name: 'Please tell us your name.' },
  addresses: { house_street: 'Please enter the house or street.' },
};
const REQUIRED: Record<string, string[]> = {
  shops: ['name', 'address', 'area'],
  products: ['name', 'unit', 'price'],
  shopkeepers: ['name', 'phone'],
  delivery_areas: ['name', 'kind'],
  customers: ['name'],
  addresses: ['house_street'],
};

function refuse(status: number, code: string, error: string, field?: string): Answer {
  return { status, body: field ? { error, code, field } : { error, code } };
}

export class MockEngine {
  db: DB;
  who: Who | null;
  now: () => number;
  calls: { method: string; path: string; body?: unknown }[] = [];
  private uploads = new Map<string, { type: string; data: Uint8Array }>();

  constructor(who: Who | null = 'owner', now = () => Date.now()) {
    this.now = now;
    this.db = seed(now());
    this.who = who;
  }

  /** GET /api/me, as the api answers it. */
  me() {
    if (!this.who) return { signed_in: false, user: null, name: '', roles: ['anyone'], scope: {} };
    const m = schemaFor(this.who).me;
    const p = PEOPLE[this.who];
    return { ...m, user: { id: `u-${this.who}`, name: p.name, email: p.email, phone: p.phone } };
  }

  /** The brand the schema carries (none until the engine reads the app's DESIGN). */
  brand: Record<string, string> | undefined;

  /** The admin PIN this engine opens to (auth.admin_pin); '' for none. */
  pin = '4321';

  /** The ways to sign in the app turns on (auth.sign_in). */
  signIn = ['phone_otp', 'google'];

  /** Changes the schema the engine answers (a test's own). */
  schemaPatch?: (s: ReturnType<typeof schemaFor>) => void;

  /**
   * What the person may do to row now: its _can, by Sidhpura's app.yaml (the
   * engine works it out from the grants, the steps' terms and their `when`).
   * None for someone not signed in, nor where nothing may be done.
   */
  can(coll: string, row: Row): RowCan | undefined {
    const who = this.who;
    if (!who) return undefined;
    const owner = who === 'owner';
    const keeper = who === 'shopkeeper';
    const profile = PEOPLE[who].profile;
    const none = (): RowCan => ({ update: false, delete: false, transitions: [], actions: [] });
    const is = (v: unknown, ...xs: string[]) => xs.includes(String(v));
    switch (coll) {
      case 'shops':
        return owner ? { ...none(), update: true } : keeper ? { ...none(), update: row.id === TANYA } : undefined;
      case 'products': {
        if (!owner && !keeper) return undefined;
        const mine = owner || row.shop === TANYA;
        // An action finds its row as a get does, and only an active product is got.
        return { update: mine, delete: mine, transitions: [], actions: mine && row.is_active ? ['adjust_stock'] : [] };
      }
      case 'shopkeepers':
      case 'delivery_areas':
        return owner ? { ...none(), delete: true } : undefined;
      case 'business':
        return owner ? { ...none(), update: true } : undefined;
      case 'customers':
        return { ...none(), update: row.id === profile };
      case 'addresses':
        return { ...none(), update: true, delete: true };
      case 'wishlist':
        return { ...none(), delete: true };
      case 'orders': {
        const out = none();
        const step = (key: string, ok: boolean) => ok && out.transitions.push(key);
        const shop = owner || (keeper && row.shop === TANYA);
        const st = row.status;
        const pay = row.payment_status;
        if (shop) {
          step('status.confirm', is(st, 'pending'));
          step('status.pack', is(st, 'confirmed'));
          step('status.dispatch', is(st, 'packed') && row.fulfilment === 'delivery');
          step('status.ready', is(st, 'packed') && row.fulfilment === 'pickup');
          step('status.deliver', is(st, 'out_for_delivery', 'ready_for_pickup'));
          step('status.cancel', is(st, 'pending', 'confirmed', 'packed', 'out_for_delivery', 'ready_for_pickup'));
          step('payment_status.mark_paid', is(pay, 'upi_pending', 'upi_claimed') && row.payment_method === 'upi' && st !== 'cancelled');
          step('payment_status.refunded', is(pay, 'refund_due'));
          out.actions.push('bill_sent');
        } else if (row.customer === profile) {
          step('status.cancel', is(st, 'pending', 'confirmed') && (st === 'pending' || (row.payment_method === 'upi' && is(pay, 'upi_pending', 'upi_claimed'))));
          step('payment_status.claim', is(pay, 'upi_pending', 'upi_claimed') && st !== 'cancelled');
        }
        return out;
      }
    }
    return undefined;
  }

  private visible(coll: string, rows: Row[]): Row[] {
    const who = this.who;
    if (coll === 'orders') {
      if (who === 'owner') return rows;
      if (who === 'shopkeeper') return rows.filter((r) => r.shop === TANYA);
      if (who === 'customer') return rows.filter((r) => r.customer === PEOPLE.customer.profile);
      return [];
    }
    if (coll === 'products') {
      if (who === 'owner') return rows;
      if (who === 'shopkeeper') return rows.filter((r) => r.shop === TANYA || r.is_active);
      return rows.filter((r) => r.is_active);
    }
    if (coll === 'addresses' || coll === 'wishlist') {
      const profile = who ? PEOPLE[who].profile : '';
      return rows.filter((r) => r.customer === profile);
    }
    if (coll === 'customers') {
      const profile = who ? PEOPLE[who].profile : '';
      return rows.filter((r) => r.id === profile);
    }
    if (coll === 'shopkeepers') return who === 'owner' ? rows : [];
    return rows;
  }

  /** A row as the engine answers it: with its _can, and what it expands. */
  private expand(coll: string, row: Row): Record<string, unknown> {
    const can = this.can(coll, row);
    const out: Record<string, unknown> = can ? { ...row, _can: can } : { ...row };
    if (coll !== 'orders') return out;
    const shop = this.db.shops.find((s) => s.id === row.shop);
    const shopCan = shop ? this.can('shops', shop) : undefined;
    return {
      ...out,
      shop: shop ? (shopCan ? { ...shop, _can: shopCan } : { ...shop }) : row.shop,
      order_items: this.db.order_items.filter((i) => i.order === row.id),
      order_events: this.db.order_events.filter((e) => e.order === row.id),
    };
  }

  private find(coll: string, idOrKey: string): Row | undefined {
    const rows = this.visible(coll, this.db[coll] || []);
    return rows.find(
      (r) => String(r.id) === idOrKey || (coll === 'categories' && r.slug === idOrKey) || (coll === 'orders' && r.order_code === idOrKey) || coll === 'business',
    );
  }

  /** The engine's answer to a request. */
  handle(method: string, url: string, body?: unknown, headers: Record<string, string> = {}): Answer {
    const u = new URL(url, 'http://admin.test');
    const path = u.pathname;
    this.calls.push({ method, path: path + u.search, body });
    const pin = headers['X-Admin-PIN'] || headers['x-admin-pin'];
    if (pin && path.startsWith('/api/') && !path.startsWith('/api/auth/')) {
      if (!this.pin) return refuse(401, 'no_pin', 'This app has no admin PIN set.');
      if (pin !== this.pin) return refuse(401, 'wrong_pin', 'That PIN is not right.');
      if (!this.who) return this.asPIN(method, url, body);
    }
    const seg = path.split('/').filter(Boolean).map(decodeURIComponent);
    if (seg[0] !== 'api') return refuse(404, 'not_found', 'Not here.');
    const s = schemaFor(this.who);
    s.auth = { sign_in: [...this.signIn], pin: Boolean(this.pin) };
    this.schemaPatch?.(s);

    if (path === '/api/_schema') return { status: 200, body: this.brand ? { ...s, brand: this.brand } : s };
    if (path === '/api/me') return { status: 200, body: this.me() };
    if (path === '/api/auth/logout') {
      this.who = null;
      return { status: 204, body: '' };
    }
    if (path === '/api/auth/otp/send') return { status: 200, body: { resend_after: 30 } };
    if (path === '/api/auth/otp/verify') {
      const b = (body || {}) as { phone?: string; code?: string };
      if (b.code !== '123456') return { status: 200, body: { verified: false, attempts_left: 4 } };
      const digits = String(b.phone || '');
      this.who = (Object.keys(PEOPLE) as Who[]).find((w) => PEOPLE[w].phone.endsWith(digits)) || 'customer';
      return { status: 200, body: { verified: true, user: { id: 'u1', name: PEOPLE[this.who].name, phone: `+91${digits}` } } };
    }
    if (path === '/api/uploads/ticket') {
      if (!this.who || this.who === 'customer') return refuse(403, 'forbidden', "You can't upload photos here.");
      const id = `${this.now()}${Math.random().toString(36).slice(2, 8)}`;
      return { status: 200, body: { upload_url: `/api/uploads/put/${id}`, max_bytes: 10 * 1024 * 1024 } };
    }

    if (!this.who && seg[1] !== 'c') return refuse(401, 'forbidden', 'Sign in first.');

    if (seg[1] === 'reports' && seg[2] === 'dashboard') return this.dashboard(u.searchParams);
    if (seg[1] === 'reports') return refuse(404, 'not_found', 'There is no such report.');
    if (seg[1] === 'exports' && seg[2] === 'orders') return this.exportOrders(u.searchParams);
    if (seg[1] !== 'c' || !seg[2]) return refuse(404, 'not_found', 'Not here.');

    const coll = seg[2];
    const doc = s.collections.find((c) => c.name === coll);
    if (!doc) return refuse(404, 'not_found', 'There is no such list.');
    const table = (this.db[coll] = this.db[coll] || []);

    if (seg.length === 3 && method === 'GET') {
      if (!doc.can.list && !doc.singleton) return refuse(403, 'forbidden', "You can't see these.");
      let rows = this.visible(coll, table);
      const q = u.searchParams;
      const filter = q.get('filter');
      if (filter) {
        const fn = coll === 'orders' ? ORDER_FILTERS[filter] : undefined;
        if (!fn) return refuse(400, 'invalid', `There is no filter ${filter}.`, 'filter');
        rows = rows.filter(fn);
      }
      const needle = (q.get('q') || '').trim().toLowerCase();
      if (needle) {
        rows = rows.filter((r) =>
          doc.fields.some((f) => ['text', 'slug', 'phone', 'email', 'sequence'].includes(f.type) && String(r[f.name] ?? '').toLowerCase().includes(needle)),
        );
      }
      for (const [k, v] of q.entries()) {
        if (['filter', 'q', 'sort', 'limit', 'after'].includes(k)) continue;
        rows = rows.filter((r) => String(r[k]) === v);
      }
      const order = q.get('sort') || (doc.order || [coll === 'orders' ? '-id' : 'id']).join(',');
      const keys = order.split(',').filter(Boolean);
      rows = [...rows].sort((a, b) => {
        for (const k of keys) {
          const desc = k.startsWith('-');
          const name = desc ? k.slice(1) : k;
          const x = a[name] as never;
          const y = b[name] as never;
          if (x === y) continue;
          const nx = Number(x);
          const ny = Number(y);
          const c =
            x !== null && y !== null && x !== '' && y !== '' && !Number.isNaN(nx) && !Number.isNaN(ny)
              ? nx - ny
              : String(x ?? '').localeCompare(String(y ?? ''));
          return desc ? -c : c;
        }
        return 0;
      });
      const limit = Math.min(Number(q.get('limit') || 50), 200);
      const after = Number(q.get('after') || 0);
      const page = rows.slice(after, after + limit);
      const next = after + limit < rows.length ? String(after + limit) : undefined;
      return { status: 200, body: { items: page.map((r) => this.expand(coll, r)), ...(next ? { next } : {}) } };
    }

    if (seg.length === 3 && method === 'POST') {
      if (!doc.can.create) return refuse(403, 'forbidden', "You can't add these.");
      const b = { ...((body || {}) as Record<string, unknown>) };
      if (this.who === 'shopkeeper' && doc.fields.some((f) => f.name === 'shop')) b.shop = TANYA;
      const err = this.check(coll, b, true);
      if (err) return err;
      for (const f of doc.fields) if (!(f.name in b) && f.default !== undefined) b[f.name] = f.default;
      if (coll === 'products' && !b.category) b.category = /cola|juice|water|drink/i.test(String(b.name)) ? 'beverages' : 'other';
      if (coll === 'shops') b.slug = String(b.name).toLowerCase().replace(/[^a-z0-9]+/g, '-');
      const row: Row = { ...b, id: String(Math.max(0, ...table.map((r) => Number(r.id) || 0)) + 1), created_at: new Date(this.now()).toISOString() };
      table.push(row);
      return { status: 201, body: this.expand(coll, row) };
    }

    const id = seg[3];
    const row = this.find(coll, id);

    if (seg.length === 4 && method === 'GET') {
      if (!row) return refuse(404, 'not_found', 'That is not here.');
      return { status: 200, body: this.expand(coll, row) };
    }
    if (seg.length === 4 && method === 'PATCH') {
      if (!row || !doc.can.update) return refuse(404, 'not_found', 'That is not here.');
      if (coll === 'shops' && this.who === 'shopkeeper' && row.id !== TANYA) return refuse(404, 'not_found', 'That is not here.');
      const b = { ...((body || {}) as Record<string, unknown>) };
      if (doc.can.fields) for (const k of Object.keys(b)) if (!doc.can.fields.includes(k)) delete b[k];
      const err = this.check(coll, { ...row, ...b }, false, b);
      if (err) return err;
      Object.assign(row, b, { updated_at: new Date(this.now()).toISOString() });
      return { status: 200, body: this.expand(coll, row) };
    }
    if (seg.length === 4 && method === 'DELETE') {
      if (!row || !doc.can.delete) return refuse(404, 'not_found', 'That is not here.');
      this.db[coll] = table.filter((r) => r !== row);
      return { status: 204, body: '' };
    }
    if (seg[4] === 'flows' && method === 'POST') {
      if (!row) return refuse(404, 'not_found', 'That is not here.');
      return this.transition(coll, row, seg[5], seg[6], (body || {}) as Record<string, unknown>);
    }
    if (seg[4] === 'actions' && method === 'POST') {
      if (!row) return refuse(404, 'not_found', 'That is not here.');
      const a = doc.actions?.find((x) => x.name === seg[5]);
      if (!a) return refuse(403, 'forbidden', "You can't do that here.");
      const b = (body || {}) as Record<string, unknown>;
      if (a.name === 'adjust_stock') {
        const d = Number(b.delta);
        if (!Number.isInteger(d)) return refuse(400, 'invalid', 'Enter a whole number.', 'delta');
        row.stock_count = Math.max(0, Number(row.stock_count) + d);
      }
      if (a.name === 'bill_sent') row.whatsapp_bill_sent_at = new Date(this.now()).toISOString();
      return { status: 200, body: this.expand(coll, row) };
    }
    return refuse(404, 'not_found', 'Not here.');
  }

  private check(coll: string, all: Record<string, unknown>, create: boolean, sent?: Record<string, unknown>): Answer | null {
    const msgs = MESSAGES[coll] || {};
    const has = (k: string) => (sent ? k in sent : true);
    for (const k of REQUIRED[coll] || []) {
      if (!has(k) && !create) continue;
      const v = all[k];
      if (v === undefined || v === null || String(v).trim() === '') return refuse(400, 'invalid', msgs[k] || `Enter the ${k}.`, k);
    }
    for (const k of ['phone', 'whatsapp']) {
      if (!has(k)) continue;
      const v = all[k];
      if (v && !PHONE_RE.test(String(v).replace(/[\s-]/g, ''))) return refuse(400, 'invalid', msgs[k] || 'Enter a 10-digit mobile number.', k);
    }
    if (has('upi_id') && all.upi_id && !/^[\w.-]+@[\w.-]+$/.test(String(all.upi_id))) return refuse(400, 'invalid', msgs.upi_id, 'upi_id');
    if (coll === 'products') {
      if (has('price') && !(Number(all.price) > 0)) return refuse(400, 'invalid', msgs.price, 'price');
      if ((has('mrp') || has('price')) && all.mrp !== null && all.mrp !== undefined && Number(all.mrp) < Number(all.price)) {
        return refuse(400, 'invalid', 'The MRP cannot be less than the price.');
      }
      if (has('stock_count') && Number(all.stock_count) < 0) return refuse(400, 'invalid', msgs.stock_count, 'stock_count');
    }
    if (coll === 'shops' && !all.pickup_available && !all.delivery_available) {
      return refuse(400, 'invalid', 'Keep at least one of pickup and delivery on.');
    }
    return null;
  }

  private transition(coll: string, row: Row, flow: string, name: string, body: Record<string, unknown>): Answer {
    const doc = schemaFor(this.who).collections.find((c) => c.name === coll)!;
    const fl = doc.flows?.find((f) => f.name === flow);
    const tr = fl?.transitions.find((t) => t.name === name);
    if (!fl || !tr) return refuse(403, 'forbidden', "You can't do that here.");
    // A step only a customer takes is theirs only on their own orders.
    if (tr.as && tr.as.every((r) => r === 'customer') && row.customer !== PEOPLE[this.who!].profile) {
      return refuse(404, 'not_found', 'That is not here.');
    }
    const state = String(row[flow]);
    const refused =
      flow === 'payment_status'
        ? name === 'mark_paid'
          ? 'This order has no UPI payment to mark.'
          : 'No refund is due on this order.'
        : 'This order cannot move to that status now.';
    if (tr.from && !tr.from.includes(state)) return refuse(409, 'conflict', refused);
    if (name === 'dispatch' && row.fulfilment !== 'delivery') return refuse(409, 'conflict', refused);
    if (name === 'ready' && row.fulfilment !== 'pickup') return refuse(409, 'conflict', refused);
    if (name === 'mark_paid' && (row.payment_method !== 'upi' || row.status === 'cancelled')) return refuse(409, 'conflict', refused);
    if (name === 'cancel') {
      if (tr.input?.length) {
        const reason = String(body.reason ?? '').trim();
        if (!reason) return refuse(400, 'invalid', 'Write a reason for cancelling.', 'reason');
        row.cancelled_by = 'shop';
        row.cancel_reason = reason.slice(0, 200);
      } else {
        row.cancelled_by = 'customer';
        row.cancel_reason = 'Cancelled by customer';
      }
      if (row.payment_status === 'paid' || row.payment_status === 'upi_claimed') row.payment_status = 'refund_due';
    }
    row[flow] = tr.to;
    row.updated_at = new Date(this.now()).toISOString();
    row[`${flow}_since`] = row.updated_at;
    if (flow === 'status') this.db.order_events.push({ id: String(this.db.order_events.length + 1), order: row.id, status: tr.to, at: row.updated_at });
    return { status: 200, body: this.expand(coll, row) };
  }

  private dashboard(q: URLSearchParams): Answer {
    if (this.who !== 'owner' && this.who !== 'shopkeeper') return refuse(403, 'forbidden', "You can't see this.");
    const day = new Date(this.now());
    day.setHours(0, 0, 0, 0);
    const shopIn = this.who === 'shopkeeper' ? TANYA : q.get('shop') || null;
    const os = this.db.orders.filter((o) => shopIn === null || o.shop === shopIn);
    const today = os.filter((o) => new Date(String(o.created_at)).getTime() >= day.getTime());
    const sum = (xs: Row[]) => xs.reduce((s, o) => s + Number(o.grand_total), 0);
    const body: Record<string, unknown> = {
      today_orders: today.filter((o) => o.status !== 'cancelled').length,
      today_sales: sum(today.filter((o) => o.status === 'delivered')),
      cod_to_collect: sum(today.filter((o) => o.payment_method === 'cod' && !['delivered', 'cancelled'].includes(String(o.status)))),
      upi_received: sum(today.filter((o) => o.payment_status === 'paid')),
      new_orders: os.filter((o) => o.status === 'pending').length,
      low_stock: this.db.products
        .filter((p) => (shopIn === null || p.shop === shopIn) && p.is_active && Number(p.stock_count) <= 5)
        .sort((a, b) => Number(a.stock_count) - Number(b.stock_count))
        .map((p) => ({ id: p.id, name: p.name, unit: p.unit, shop: this.db.shops.find((s) => s.id === p.shop)?.name, stock_count: p.stock_count })),
    };
    if (this.who === 'owner') {
      body.shops = this.db.shops.map((s) => {
        const mine = this.db.orders.filter((o) => o.shop === s.id);
        const t = mine.filter((o) => new Date(String(o.created_at)).getTime() >= day.getTime());
        return {
          shop_id: s.id,
          name: s.name,
          today_orders: t.filter((o) => o.status !== 'cancelled').length,
          today_sales: sum(t.filter((o) => o.status === 'delivered')),
          month_orders: mine.filter((o) => o.status !== 'cancelled').length,
          month_sales: sum(mine.filter((o) => o.status === 'delivered')),
        };
      });
    }
    return { status: 200, body };
  }

  private exportOrders(q: URLSearchParams): Answer {
    if (this.who !== 'owner' && this.who !== 'shopkeeper') return refuse(403, 'forbidden', "You can't download this.");
    const from = q.get('from') || '';
    const to = q.get('to') || '';
    if (!/^\d{4}-\d{2}-\d{2}$/.test(from) || !/^\d{4}-\d{2}-\d{2}$/.test(to) || from > to) {
      return refuse(400, 'invalid', 'Choose a from and a to date, the first not after the second.', 'from');
    }
    const head = 'Order ID,Date,Shop,Customer,Phone,Type,Total,Payment method,Payment status,Status';
    const lines = this.visible('orders', this.db.orders).map((o) =>
      [o.order_code, String(o.created_at).slice(0, 10), this.db.shops.find((s) => s.id === o.shop)?.name, o.customer_name, o.customer_phone, o.fulfilment, o.grand_total, o.payment_method, o.payment_status, o.status]
        .map((v) => `"${String(v ?? '').replace(/"/g, '""')}"`)
        .join(','),
    );
    return {
      status: 200,
      body: [head, ...lines].join('\n'),
      headers: { 'Content-Type': 'text/csv; charset=utf-8', 'Content-Disposition': `attachment; filename="orders-${from}-to-${to}.csv"` },
    };
  }

  // The PIN opens the admin as the staff (the owner), with no one signed in.
  private asPIN(method: string, url: string, body?: unknown): Answer {
    this.who = 'owner';
    try {
      const a = this.handle(method, url, body);
      if (url.startsWith('/api/me')) {
        const m = a.body as Record<string, unknown>;
        return { status: 200, body: { ...m, signed_in: false, user: null, name: '', pin: true } };
      }
      if (url.startsWith('/api/_schema')) {
        const d = a.body as { me: Record<string, unknown> };
        return { status: 200, body: { ...d, me: { ...d.me, signed_in: false, name: '' } } };
      }
      return a;
    } finally {
      this.who = null;
    }
  }

  /** A fetch that answers from this engine. */
  fetch = async (input: RequestInfo | URL, init: RequestInit = {}): Promise<Response> => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
    const method = (init.method || 'GET').toUpperCase();
    let body: unknown;
    if (typeof init.body === 'string' && init.body) body = JSON.parse(init.body);
    const a = this.handle(method, url, body, (init.headers || {}) as Record<string, string>);
    const headers = { 'Content-Type': 'application/json', ...(a.headers || {}) };
    const text = typeof a.body === 'string' ? a.body : JSON.stringify(a.body);
    return new Response(a.status === 204 ? null : text, { status: a.status, headers });
  };

  /** For the mock server: keeps an upload, answers its URL. */
  keep(id: string, type: string, data: Uint8Array): string {
    this.uploads.set(id, { type, data });
    return `/api/uploads/files/${id}`;
  }

  file(id: string) {
    return this.uploads.get(id);
  }
}
