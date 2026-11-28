// Sidhpura's SchemaDoc for its owner, a shopkeeper and a customer, written
// from engine/core/schema.go and engine/testdata/sidhpura.app.yaml (until the
// reads agent's golden JSON lands in engine/core/testdata/), and rows to go
// with them. The tests and the mock server (scripts/mock-server.ts) read them.

import type { CollectionDoc, FieldDoc, FlowDoc, SchemaDoc, TransitionDoc } from '../schema';

export type Who = 'owner' | 'shopkeeper' | 'customer';

const f = (name: string, label: string, type: string, extra: Partial<FieldDoc> = {}): FieldDoc => ({ name, label, type, ...extra });
const no = { list: false, get: false, create: false, update: false, delete: false };

const categories = (): CollectionDoc => ({
  name: 'categories',
  label: 'Categories',
  key: ['slug'],
  fields: [
    f('slug', 'Slug', 'slug'),
    f('name', 'Name', 'text', { max: 60 }),
    f('short', 'Short', 'text', { max: 30 }),
    f('name_hindi', 'Name in Hindi', 'text', { max: 60 }),
    f('short_hindi', 'Short in Hindi', 'text', { max: 30 }),
    f('position', 'Position', 'int'),
  ],
  can: { ...no, list: true, get: true },
  order: ['position'],
});

const shopFields = (): FieldDoc[] => [
  f('slug', 'Slug', 'slug'),
  f('name', 'Name', 'text', { required: true, max: 80, hint: "Enter the shop's name." }),
  f('photo', 'Photo', 'photo'),
  f('description', 'Description', 'text', { max: 300 }),
  f('address', 'Address', 'text', { required: true, max: 200, hint: "Enter the shop's address." }),
  f('area', 'Area', 'text', { required: true, max: 100, hint: "Enter the shop's area." }),
  f('phone', 'Phone', 'phone', { hint: 'Enter a 10-digit mobile number for the phone and WhatsApp.' }),
  f('whatsapp', 'WhatsApp', 'phone', { hint: 'Enter a 10-digit mobile number for the phone and WhatsApp.' }),
  f('upi_id', 'UPI ID', 'upi_id', { hint: 'That UPI ID does not look right. It is like name@bank.' }),
  f('opens_at', 'Opens at', 'time_of_day', { default: '07:00', hint: 'Enter the opening and closing time as hours and minutes, like 07:00.' }),
  f('closes_at', 'Closes at', 'time_of_day', { default: '22:00', hint: 'Enter the opening and closing time as hours and minutes, like 07:00.' }),
  f('is_open', 'Is open', 'bool', { default: true }),
  f('pickup_available', 'Pickup available', 'bool', { default: true }),
  f('delivery_available', 'Delivery available', 'bool', { default: true }),
];

const SHOPKEEPER_SHOP_FIELDS = ['photo', 'phone', 'whatsapp', 'upi_id', 'opens_at', 'closes_at', 'is_open', 'pickup_available', 'delivery_available'];

const shops = (who: Who): CollectionDoc => ({
  name: 'shops',
  label: 'Shops',
  fields: shopFields(),
  computed: ['open_now'],
  can:
    who === 'owner'
      ? { list: true, get: true, create: true, update: true, delete: false }
      : who === 'shopkeeper'
        ? { list: true, get: true, create: false, update: true, delete: false, fields: SHOPKEEPER_SHOP_FIELDS }
        : { ...no, list: true, get: true },
});

const shopkeepers = (): CollectionDoc => ({
  name: 'shopkeepers',
  label: 'Shopkeepers',
  fields: [
    f('shop', 'Shop', 'ref', { to: 'shops' }),
    f('name', 'Name', 'text', { required: true, max: 80, hint: "Enter the shopkeeper's name." }),
    f('phone', 'Phone', 'phone', { required: true, hint: "Enter the shopkeeper's 10-digit mobile number." }),
    f('email', 'Email', 'email', { hint: 'That Google email does not look right.' }),
  ],
  can: { list: true, get: true, create: true, update: false, delete: true },
});

const products = (who: Who): CollectionDoc => ({
  name: 'products',
  label: 'Products',
  fields: [
    f('shop', 'Shop', 'ref', { to: 'shops' }),
    f('name', 'Name', 'text', { required: true, max: 80, hint: "Enter the product's name." }),
    f('name_hindi', 'Name in Hindi', 'text', { max: 80 }),
    f('category', 'Category', 'ref', { to: 'categories', hint: 'Choose one of the categories.' }),
    f('unit', 'Unit', 'text', { required: true, max: 30, hint: 'Enter the unit, like 750 ml or 1 kg.' }),
    f('price', 'Price', 'money', { max: 100000, hint: 'Enter a price above ₹0.' }),
    f('mrp', 'MRP', 'money'),
    f('stock_count', 'Stock count', 'int', { min: 0, max: 100000, default: 0, hint: 'Stock must be 0 or more.' }),
    f('is_active', 'Is active', 'bool', { default: true }),
    f('photo', 'Photo', 'photo'),
    f('featured', 'Featured', 'bool', { default: false }),
  ],
  computed: ['pack'],
  can: who === 'customer' ? { ...no, list: true, get: true } : { list: true, get: true, create: true, update: true, delete: true },
  actions:
    who === 'customer'
      ? undefined
      : [{ name: 'adjust_stock', label: 'Adjust stock', input: [f('delta', 'Delta', 'int', { min: -100000, max: 100000 })] }],
});

const deliveryAreas = (who: Who): CollectionDoc => ({
  name: 'delivery_areas',
  label: 'Delivery areas',
  fields: [
    f('name', 'Name', 'text', { required: true, max: 80, hint: "Enter the area's name." }),
    f('kind', 'Kind', 'enum', { values: ['town', 'village'], hint: 'Choose town or village.' }),
    f('position', 'Position', 'int', { default: 0 }),
  ],
  can: who === 'owner' ? { list: true, get: true, create: true, update: false, delete: true } : { ...no, list: true, get: true },
  order: ['position', 'id'],
});

const business = (who: Who): CollectionDoc => ({
  name: 'business',
  label: 'Business',
  singleton: true,
  fields: [
    f('phone', 'Phone', 'phone', { hint: 'Enter a 10-digit mobile number for the phone and WhatsApp.' }),
    f('whatsapp', 'WhatsApp', 'phone', { hint: 'Enter a 10-digit mobile number for the phone and WhatsApp.' }),
    f('email', 'Email', 'email', { hint: 'That email does not look right.' }),
    f('address', 'Address', 'text', { max: 300 }),
  ],
  can: { ...no, get: true, update: who === 'owner' },
});

const customers = (): CollectionDoc => ({
  name: 'customers',
  label: 'Customers',
  fields: [
    f('name', 'Name', 'text', { required: true, max: 80, hint: 'Please tell us your name.' }),
    f('phone', 'Phone', 'phone', { hint: 'Enter a 10-digit Indian mobile number.' }),
    f('email', 'Email', 'email', { readonly: true }),
    f('language', 'Language', 'enum', { values: ['hinglish', 'hindi'], default: 'hinglish', hint: 'Choose Hinglish or Hindi.' }),
  ],
  can: { ...no, get: true, update: true, fields: ['name', 'phone', 'language'] },
});

const addresses = (): CollectionDoc => ({
  name: 'addresses',
  label: 'Addresses',
  fields: [
    f('customer', 'Customer', 'ref', { to: 'customers', readonly: true }),
    f('label', 'Label', 'enum', { values: ['Home', 'Work', 'Other'], hint: 'Choose Home, Work or Other as the label.' }),
    f('custom_label', 'Custom label', 'text', { max: 30 }),
    f('house_street', 'House and street', 'text', { required: true, max: 200, hint: 'Please enter the house or street.' }),
    f('area', 'Area', 'ref', { to: 'delivery_areas', by: 'name', hint: 'Choose an area from the list.' }),
    f('village', 'Village', 'text', { max: 60 }),
    f('landmark', 'Landmark', 'text', { max: 120 }),
    f('pincode', 'Pincode', 'text', { default: '207246', hint: 'The pincode must be 6 digits.' }),
    f('is_default', 'Is default', 'bool'),
  ],
  can: { list: true, get: true, create: true, update: true, delete: true },
});

const wishlist = (): CollectionDoc => ({
  name: 'wishlist',
  label: 'Wishlist',
  key: ['customer', 'product'],
  fields: [
    f('customer', 'Customer', 'ref', { to: 'customers', readonly: true }),
    f('product', 'Product', 'ref', { to: 'products', hint: 'That product was not found.' }),
  ],
  can: { list: true, get: false, create: true, update: false, delete: true },
});

const STATUS = ['pending', 'confirmed', 'packed', 'out_for_delivery', 'ready_for_pickup', 'delivered', 'cancelled'];
const PAYMENT = ['cod_due', 'upi_pending', 'upi_claimed', 'paid', 'refund_due', 'refunded'];

const t = (name: string, label: string, from: string[], to: string, input?: FieldDoc[]): TransitionDoc => ({
  name,
  label,
  from,
  to,
  ...(input ? { input } : {}),
});

function orderFlows(who: Who): FlowDoc[] {
  if (who === 'customer') {
    return [
      { name: 'status', states: STATUS, transitions: [t('cancel', 'Cancel', ['pending', 'confirmed'], 'cancelled')] },
      {
        name: 'payment_status',
        states: PAYMENT,
        transitions: [
          t('claim', 'I have paid', ['upi_pending', 'upi_claimed'], 'upi_claimed', [
            f('utr', 'UTR', 'text', { hint: 'The UTR is 6 to 30 letters and digits. Leave it empty if you do not have it.' }),
          ]),
        ],
      },
    ];
  }
  return [
    {
      name: 'status',
      states: STATUS,
      transitions: [
        t('confirm', 'Confirm', ['pending'], 'confirmed'),
        t('pack', 'Packed', ['confirmed'], 'packed'),
        t('dispatch', 'Out for delivery', ['packed'], 'out_for_delivery'),
        t('ready', 'Ready for pickup', ['packed'], 'ready_for_pickup'),
        t('deliver', 'Delivered', ['out_for_delivery', 'ready_for_pickup'], 'delivered'),
        t('cancel', 'Cancel', ['pending', 'confirmed', 'packed', 'out_for_delivery', 'ready_for_pickup'], 'cancelled', [
          f('reason', 'Reason', 'text', { required: true, hint: 'Write a reason for cancelling.' }),
        ]),
      ],
    },
    {
      name: 'payment_status',
      states: PAYMENT,
      transitions: [t('mark_paid', 'Mark paid', ['upi_pending', 'upi_claimed'], 'paid'), t('refunded', 'Refunded', ['refund_due'], 'refunded')],
    },
  ];
}

const orders = (who: Who): CollectionDoc => ({
  name: 'orders',
  label: 'Orders',
  fields: [
    f('order_code', 'Order code', 'sequence', { readonly: true }),
    f('customer', 'Customer', 'ref', { to: 'customers', readonly: true }),
    f('shop', 'Shop', 'ref', { to: 'shops', by: 'slug', hint: 'We could not find that shop.' }),
    f('customer_name', 'Customer name', 'text', { required: true, max: 80, hint: 'Please tell us your name.' }),
    f('customer_phone', 'Customer phone', 'phone', { required: true, hint: 'Enter a 10-digit Indian mobile number.' }),
    f('fulfilment', 'Fulfilment', 'enum', { values: ['delivery', 'pickup'], hint: 'Choose delivery or pickup.' }),
    f('address', 'Address', 'ref', { to: 'addresses', hint: 'Choose one of your saved addresses.' }),
    f('address_text', 'Address text', 'text', { readonly: true }),
    f('note', 'Note', 'text', { max: 200 }),
    f('payment_method', 'Payment method', 'enum', { values: ['cod', 'upi'], hint: 'Choose how you will pay.' }),
    f('upi_reference', 'UPI reference', 'text'),
    f('cancelled_by', 'Cancelled by', 'enum', { values: ['', 'customer', 'shop', 'system'], readonly: true, default: '' }),
    f('cancel_reason', 'Cancel reason', 'text', { max: 200, readonly: true }),
    f('promise_min', 'Promise min', 'int', { readonly: true }),
    f('promise_max', 'Promise max', 'int', { readonly: true }),
    f('delivery_otp', 'Delivery OTP', 'random_digits', { readonly: true }),
    f('whatsapp_bill_sent_at', 'WhatsApp bill sent at', 'timestamp', { readonly: true }),
    f('status', 'Status', 'enum', { values: STATUS, readonly: true }),
    f('payment_status', 'Payment status', 'enum', { values: PAYMENT, readonly: true }),
    f('items_total', 'Items total', 'money', { readonly: true }),
    f('delivery_fee', 'Delivery fee', 'money', { readonly: true }),
    f('grand_total', 'Grand total', 'money', { readonly: true }),
    f('created_at', 'Created at', 'timestamp', { readonly: true }),
    f('updated_at', 'Updated at', 'timestamp', { readonly: true }),
  ],
  can: { ...no, list: true, get: true },
  filters: ['new', 'progress', 'done', 'cancelled'],
  flows: orderFlows(who),
  actions: who === 'customer' ? undefined : [{ name: 'bill_sent', label: 'Bill sent' }],
  checkout: who === 'customer' ? true : undefined,
  expand: ['shop', 'order_items', 'order_events'],
  order: ['-id'],
});

const orderItems = (): CollectionDoc => ({
  name: 'order_items',
  label: 'Order items',
  fields: [
    f('order', 'Order', 'ref', { to: 'orders' }),
    f('product', 'Product', 'ref', { to: 'products' }),
    f('name', 'Name', 'text'),
    f('unit', 'Unit', 'text'),
    f('price', 'Price', 'money'),
    f('quantity', 'Quantity', 'int', { min: 1 }),
  ],
  can: { ...no },
});

const orderEvents = (): CollectionDoc => ({
  name: 'order_events',
  label: 'Order events',
  fields: [f('order', 'Order', 'ref', { to: 'orders' }), f('status', 'Status', 'text'), f('at', 'At', 'timestamp')],
  can: { ...no },
});

const ME: Record<Who, SchemaDoc['me']> = {
  owner: { signed_in: true, name: 'Rakesh Sharma', roles: ['owner', 'customer', 'anyone'], scope: {}, profile: '2' },
  shopkeeper: { signed_in: true, name: 'Tanya Gupta', roles: ['shopkeeper', 'customer', 'anyone'], scope: { shop: '1' }, profile: '3' },
  customer: { signed_in: true, name: 'Asha Verma', roles: ['customer', 'anyone'], scope: {}, profile: '1' },
};

/** Sidhpura's SchemaDoc as who sees it. */
export function schemaFor(who: Who | null): SchemaDoc {
  const base = { app: 'apni-dukaan', timezone: 'Asia/Kolkata', currency: 'INR', views: [{ name: 'catalog' }] };
  if (!who) {
    return {
      ...base,
      me: { signed_in: false, name: '', roles: ['anyone'], scope: {} },
      collections: [categories(), shops('customer'), products('customer'), deliveryAreas('customer'), business('customer')].map((c) =>
        c.name === 'products' ? { ...c, can: { ...no, list: true, get: true } } : c,
      ),
      reports: [],
      exports: [],
      uploads: false,
    };
  }
  const staff = who !== 'customer';
  const collections: CollectionDoc[] = [categories(), shops(who)];
  if (who === 'owner') collections.push(shopkeepers());
  collections.push(products(who), deliveryAreas(who), business(who), customers(), addresses(), wishlist(), orders(who), orderItems(), orderEvents());
  return {
    ...base,
    me: ME[who],
    collections,
    reports: staff
      ? [
          {
            name: 'dashboard',
            values: ['today_orders', 'today_sales', 'cod_to_collect', 'upi_received', 'new_orders'],
            lists: who === 'owner' ? ['low_stock', 'shops'] : ['low_stock'],
          },
        ]
      : [],
    exports: staff
      ? [
          {
            name: 'orders',
            format: 'csv',
            range: true,
            columns: [
              'Order ID', 'Date', 'Time', 'Shop', 'Customer', 'Phone', 'Type', 'Address', 'Items', 'Items total',
              'Delivery fee', 'Total', 'Payment method', 'Payment status', 'UTR', 'Status', 'Cancelled by', 'Cancel reason',
            ],
          },
        ]
      : [],
    uploads: staff,
  };
}

export const PEOPLE: Record<Who, { name: string; phone: string; email: string }> = {
  owner: { name: 'Rakesh Sharma', phone: '+919811100000', email: 'rakesh@example.com' },
  shopkeeper: { name: 'Tanya Gupta', phone: '+919876543210', email: '' },
  customer: { name: 'Asha Verma', phone: '+919812345678', email: 'asha@example.com' },
};
