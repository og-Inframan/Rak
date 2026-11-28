// The pieces that read the schema, without a screen.

import { describe, expect, it } from 'vitest';
import { applyBrand, contrast } from '../brand';
import { humanize, money, setLocale, singular, timeOfDay, titleOf } from '../format';
import { actingRole, createFields, editFields, inputFields, isOwn, isStaff, navSections, openSteps, stepperOf, summaryFields } from '../model';
import { evalWhen } from '../when';
import { schemaFor } from './fixtures';

const coll = (who: Parameters<typeof schemaFor>[0], name: string) => schemaFor(who).collections.find((c) => c.name === name)!;

describe('when', () => {
  const row = { fulfilment: 'delivery', payment_method: 'upi', status: 'packed', payment_status: 'upi_claimed', mrp: null };
  it('reads the conditions a step is written with', () => {
    expect(evalWhen("fulfilment == 'delivery'", row)).toBe(true);
    expect(evalWhen("fulfilment == 'pickup'", row)).toBe(false);
    expect(evalWhen("payment_method == 'upi' && status != 'cancelled'", row)).toBe(true);
    expect(evalWhen("status == 'pending' || (payment_method == 'upi' && payment_status in ['upi_pending', 'upi_claimed'])", row)).toBe(true);
    expect(evalWhen("!(status in ['delivered', 'cancelled'])", row)).toBe(true);
    expect(evalWhen('mrp == null', row)).toBe(true);
    expect(evalWhen('', row)).toBe(true);
  });
  it('cannot tell what it does not read: a function, a path, a field the row lacks', () => {
    expect(evalWhen('items.size() > 0', row)).toBeUndefined();
    expect(evalWhen('shop.open_now', row)).toBeUndefined();
    expect(evalWhen("nothing == 'x'", row)).toBeUndefined();
    expect(evalWhen("fulfilment == 'pickup' && nothing == 'x'", row)).toBe(false);
    expect(evalWhen("fulfilment == 'delivery' || nothing == 'x'", row)).toBe(true);
    expect(evalWhen("fulfilment == ", row)).toBeUndefined();
  });
});

describe('the schema, read', () => {
  it('groups the owner’s menu: work, what is kept, what is read, their own', () => {
    const nav = navSections(schemaFor('owner'));
    expect(nav.work.map((c) => c.name)).toEqual(['orders']);
    expect(nav.manage.map((c) => c.name)).toEqual(['shops', 'shopkeepers', 'products', 'delivery_areas', 'business']);
    expect(nav.reference.map((c) => c.name)).toEqual(['categories']);
    expect(nav.own.map((c) => c.name)).toEqual(['customers', 'addresses', 'wishlist']);
  });

  it('knows who the admin is for', () => {
    expect(isStaff(schemaFor('owner'))).toBe(true);
    expect(isStaff(schemaFor('shopkeeper'))).toBe(true);
    expect(isStaff(schemaFor('customer'))).toBe(false);
    const s = schemaFor('customer');
    expect(isOwn(s, coll('customer', 'addresses'))).toBe(true);
    expect(isOwn(s, coll('customer', 'orders'))).toBe(false);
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

  it('opens the steps of a row’s state through the role the person acts as', () => {
    const owner = schemaFor('owner');
    const orders = coll('owner', 'orders');
    expect(actingRole(orders, owner.me)).toBe('owner');
    const names = (row: Record<string, unknown>) => openSteps(orders, row, owner.me).map((s) => s.transition.name);
    // The customer's "I have paid" is not the owner's, though the owner is a customer too.
    expect(names({ status: 'pending', payment_status: 'upi_claimed' })).toEqual(['confirm', 'cancel', 'mark_paid']);
    expect(names({ status: 'packed', payment_status: 'cod_due' })).toEqual(['dispatch', 'ready', 'cancel']);
    expect(names({ status: 'delivered', payment_status: 'refund_due' })).toEqual(['refunded']);
    // With a `when` (proposed), the one a pickup order cannot take goes.
    const withWhen = structuredClone(orders);
    withWhen.flows![0].transitions.find((t) => t.name === 'dispatch')!.when = "fulfilment == 'delivery'";
    withWhen.flows![0].transitions.find((t) => t.name === 'ready')!.when = "fulfilment == 'pickup'";
    expect(openSteps(withWhen, { status: 'packed', payment_status: 'cod_due', fulfilment: 'pickup' }, owner.me).map((s) => s.transition.name)).toEqual(['ready', 'cancel']);
    // A row the server says more of wins.
    expect(openSteps(orders, { status: 'pending', _can: { transitions: { status: ['cancel'] } } }, owner.me).map((s) => s.transition.name)).toEqual(['cancel']);

    const cust = schemaFor('customer');
    const corders = coll('customer', 'orders');
    expect(openSteps(corders, { status: 'pending', payment_status: 'upi_pending' }, cust.me).map((s) => s.transition.name)).toEqual(['cancel', 'claim']);
  });

  it('finds the step that moves stock, and the number it moves', () => {
    const s = stepperOf(coll('owner', 'products'))!;
    expect(s.action.name).toBe('adjust_stock');
    expect(s.field?.name).toBe('stock_count');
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
