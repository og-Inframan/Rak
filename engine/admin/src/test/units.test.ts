// The pieces that read the schema, without a screen.

import { describe, expect, it } from 'vitest';
import { applyBrand, contrast } from '../brand';
import { humanize, money, setLocale, singular, timeOfDay, titleOf } from '../format';
import { guessType } from '../format';
import {
  actingRole,
  createFields,
  editFields,
  inputFields,
  isOwn,
  isStaff,
  navSections,
  openActions,
  openSteps,
  rowDeletable,
  rowEditable,
  stepperOf,
  summaryFields,
  typeIn,
} from '../model';
import { signInWays } from '../pages/SignIn';
import { schemaFor } from './fixtures';

const coll = (who: Parameters<typeof schemaFor>[0], name: string) => schemaFor(who).collections.find((c) => c.name === name)!;
const can = (transitions: string[], actions: string[] = [], update = false, del = false) => ({ update, delete: del, transitions, actions });

describe('the schema, read', () => {
  it('groups the owner’s menu: work, what is kept, what is read, their own', () => {
    const nav = navSections(schemaFor('owner'));
    expect(nav.work.map((c) => c.name)).toEqual(['orders']);
    expect(nav.manage.map((c) => c.name)).toEqual(['shops', 'shopkeepers', 'products', 'delivery_areas', 'business']);
    expect(nav.reference.map((c) => c.name)).toEqual(['categories']);
    expect(nav.own.map((c) => c.name)).toEqual(['customers', 'addresses', 'wishlist']);
  });

  it('knows who the admin is for: the engine says', () => {
    expect(isStaff(schemaFor('owner'))).toBe(true);
    expect(isStaff(schemaFor('shopkeeper'))).toBe(true);
    expect(isStaff(schemaFor('customer'))).toBe(false);
    // Read, not guessed: a customer the engine calls staff is staff, an owner it does not is not.
    const cust = schemaFor('customer');
    cust.me.staff = true;
    expect(isStaff(cust)).toBe(true);
    const owner = schemaFor('owner');
    owner.me.staff = false;
    expect(isStaff(owner)).toBe(false);
  });

  it('groups a person’s own collections by what the engine says is theirs', () => {
    const s = schemaFor('customer');
    expect(isOwn(s, coll('customer', 'addresses'))).toBe(true);
    expect(isOwn(s, coll('customer', 'orders'))).toBe(false);
    expect(navSections(s).own.map((c) => c.name)).toEqual(['customers', 'addresses', 'wishlist']);
    // The flag, not the shape: a collection it calls the person's own is theirs.
    s.collections.find((c) => c.name === 'orders')!.own = true;
    s.collections.find((c) => c.name === 'wishlist')!.own = false;
    expect(navSections(s).own.map((c) => c.name)).toEqual(['customers', 'addresses', 'orders']);
  });

  it('draws forms with the fields a person writes, and none the engine sets', () => {
    expect(createFields(coll('owner', 'products')).map((f) => f.name)).toEqual([
      'shop', 'name', 'name_hindi', 'category', 'unit', 'price', 'mrp', 'stock_count', 'is_active', 'photo', 'featured',
    ]);
    expect(editFields(coll('shopkeeper', 'shops')).map((f) => f.name)).toEqual([
      'photo', 'phone', 'whatsapp', 'upi_id', 'opens_at', 'closes_at', 'is_open', 'pickup_available', 'delivery_available',
    ]);
    expect(editFields(coll('owner', 'shops')).map((f) => f.name)).not.toContain('slug');
  });

  it('offers a row the steps and actions its _can names, in the file’s order', () => {
    const owner = schemaFor('owner');
    const orders = coll('owner', 'orders');
    const names = (row: Record<string, unknown>) => openSteps(orders, row, owner.me).map((s) => `${s.flow.name}.${s.transition.name}`);
    // A packed pickup order: Ready, never Dispatch.
    expect(names({ status: 'packed', fulfilment: 'pickup', _can: can(['status.ready', 'status.cancel']) })).toEqual(['status.ready', 'status.cancel']);
    expect(names({ status: 'packed', fulfilment: 'delivery', _can: can(['status.dispatch', 'status.cancel']) })).toEqual(['status.dispatch', 'status.cancel']);
    // _can is the engine's word even where the state says otherwise.
    expect(names({ status: 'delivered', _can: can(['payment_status.refunded', 'status.cancel']) })).toEqual(['status.cancel', 'payment_status.refunded']);
    expect(names({ status: 'pending', _can: can([]) })).toEqual([]);
    expect(openActions(orders, { _can: can([], []) })).toEqual([]);
    expect(openActions(orders, { _can: can([], ['bill_sent']) }).map((a) => a.name)).toEqual(['bill_sent']);
    // update and delete are the row's.
    const shops = coll('shopkeeper', 'shops');
    expect(rowEditable(shops, { id: 'shop-gupta', _can: can([], [], false) })).toBe(false);
    expect(rowEditable(shops, { id: 'shop-tanya', _can: can([], [], true) })).toBe(true);
    expect(rowDeletable(coll('owner', 'products'), { _can: can([], [], true, false) })).toBe(false);
  });

  it('opens a step by its state where an engine sends no _can', () => {
    const owner = schemaFor('owner');
    const orders = coll('owner', 'orders');
    expect(actingRole(orders, owner.me)).toBe('owner');
    const names = (row: Record<string, unknown>) => openSteps(orders, row, owner.me).map((s) => s.transition.name);
    // The customer's "I have paid" is not the owner's, though the owner is a customer too.
    expect(names({ status: 'pending', payment_status: 'upi_claimed' })).toEqual(['confirm', 'cancel', 'mark_paid']);
    expect(names({ status: 'delivered', payment_status: 'refund_due' })).toEqual(['refunded']);
    const cust = schemaFor('customer');
    expect(openSteps(coll('customer', 'orders'), { status: 'pending', payment_status: 'upi_pending' }, cust.me).map((s) => s.transition.name)).toEqual(['cancel', 'claim']);
  });

  it('finds the step that moves stock, and the number it moves, from what the action sets', () => {
    const products = coll('owner', 'products');
    expect(products.actions![0].sets).toEqual(['stock_count']);
    const s = stepperOf(products)!;
    expect(s.action.name).toBe('adjust_stock');
    expect(s.field?.name).toBe('stock_count');
    // Named for nothing it moves, it still moves what it sets.
    const renamed = structuredClone(products);
    renamed.actions![0].name = 'restock';
    expect(stepperOf(renamed)!.field?.name).toBe('stock_count');
    // What it sets, not its name: an action that sets nothing whole moves no number shown.
    renamed.actions![0].name = 'adjust_stock';
    renamed.actions![0].sets = ['name'];
    expect(stepperOf(renamed)!.field).toBeUndefined();
  });

  it('formats a value by the type the engine says', () => {
    const r = schemaFor('owner').reports[0];
    expect(typeIn(r.value_types, 'today_sales', 120, guessType)).toBe('money');
    expect(typeIn(r.value_types, 'today_orders', 3, guessType)).toBe('count');
    expect(typeIn(coll('owner', 'shops').computed_types, 'open_now', true, guessType)).toBe('bool');
    // An engine that says nothing: a guess from the name.
    expect(typeIn(undefined, 'today_sales', 120, guessType)).toBe('money');
  });

  it('offers only the ways to sign in the app turns on', () => {
    expect(signInWays({ sign_in: ['phone_otp', 'google'], pin: false })).toEqual({ google: true, phone: true, pin: false });
    expect(signInWays({ sign_in: ['google'], pin: true })).toEqual({ google: true, phone: false, pin: true });
    expect(signInWays(undefined)).toEqual({ google: true, phone: true, pin: true });
  });

  it('says a row by its name, a card by a few facts', () => {
    setLocale('Asia/Kolkata', 'INR');
    const s = schemaFor('owner');
    expect(titleOf(coll('owner', 'orders'), { id: '7', order_code: 'AD-1007' })).toBe('AD-1007');
    expect(titleOf(coll('owner', 'business'), { id: 'b' })).toBe('Business');
    expect(summaryFields(s, coll('owner', 'orders'), s.me).map((f) => f.name)).toEqual(['shop', 'customer_name', 'customer_phone', 'fulfilment']);
    const keeper = schemaFor('shopkeeper');
    expect(summaryFields(keeper, coll('shopkeeper', 'orders'), keeper.me).map((f) => f.name)).not.toContain('shop');
  });

  it('asks a report or an export only what the person’s scope leaves open', () => {
    const owner = schemaFor('owner');
    expect(inputFields(owner, owner.reports[0].input)).toEqual([{ name: 'shop', label: 'Shop', type: 'ref', to: 'shops', optional: true }]);
    expect(inputFields(owner, owner.exports[0].input).map((f) => f.name)).toEqual(['shop']);
    const keeper = schemaFor('shopkeeper');
    expect(inputFields(keeper, keeper.reports[0].input)).toEqual([]);
  });
});

describe('words', () => {
  it('makes names into words', () => {
    expect(humanize('out_for_delivery')).toBe('Out for delivery');
    expect(humanize('upi_id')).toBe('UPI ID');
    expect(humanize('cod_due')).toBe('COD due');
    expect(singular('Delivery areas')).toBe('Delivery area');
    expect(singular('Categories')).toBe('Category');
    expect(timeOfDay('07:00')).toBe('7:00 am');
    expect(timeOfDay('22:30')).toBe('10:30 pm');
  });
  it('says money in the app’s currency', () => {
    setLocale('Asia/Kolkata', 'INR');
    expect(money(1250)).toBe('₹1,250');
    expect(money(40.5)).toBe('₹40.50');
    expect(money(null)).toBe('—');
  });
});

describe('the brand', () => {
  it('takes the app’s colours and keeps words readable', () => {
    const name = applyBrand(
      { background: '#fbf8f1', surface: '#f3eedf', text: '#1d1a14', muted: '#615a4b', primary: '#136c3a', 'on-primary': '#ffffff', 'font-body': '"Hind", system-ui, sans-serif' },
      'apni-dukaan',
    );
    expect(name).toBe('Apni Dukaan');
    const st = document.documentElement.style;
    expect(document.documentElement.hasAttribute('data-brand')).toBe(true);
    expect(st.getPropertyValue('--accent')).toBe('#136c3a');
    expect(st.getPropertyValue('--accent-text')).toBe('#ffffff');
    expect(st.getPropertyValue('--accent-ink')).toBe('#136c3a');
    expect(st.getPropertyValue('--bg')).toBe('#fbf8f1');
    expect(document.querySelector('link#brand-fonts')?.getAttribute('href')).toBe('https://fonts.googleapis.com/css2?family=Hind&display=swap');
    expect(contrast('#136c3a', '#fbf8f1')!).toBeGreaterThan(4.5);
  });
  it('leaves RAK’s own look where there is no brand', () => {
    document.documentElement.removeAttribute('style');
    expect(applyBrand(undefined, 'apni-dukaan')).toBe('Apni Dukaan');
    expect(document.documentElement.hasAttribute('data-brand')).toBe(false);
  });
});
