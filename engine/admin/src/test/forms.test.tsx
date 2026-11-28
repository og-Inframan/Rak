// Forms drawn from field types: only the fields a role may write, and a
// refusal at the field it is about.

import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { callsOf, renderAdmin } from './render';

const SHOPKEEPER_FIELDS = ['Phone', 'WhatsApp', 'UPI ID', 'Opens at', 'Closes at', 'Open', 'Pickup available', 'Delivery available'];

describe('a shopkeeper', () => {
  it('sees only their shop’s fields in its form, and saves only what changed', async () => {
    const { engine } = renderAdmin('/c/shops/shop-tanya/edit', 'shopkeeper');
    const form = await screen.findByRole('form', { name: 'Edit Tanya Agency' });
    for (const label of SHOPKEEPER_FIELDS) expect(within(form).getByLabelText(label)).toBeInTheDocument();
    expect(within(form).getByText('Photo')).toBeInTheDocument();
    for (const label of ['Name', 'Address', 'Area', 'Description', 'Slug']) {
      expect(within(form).queryByLabelText(label)).not.toBeInTheDocument();
    }
    expect(within(form).getByLabelText('Opens at')).toHaveValue('07:00');
    expect(within(form).getByLabelText('Open')).toBeChecked();

    await userEvent.click(within(form).getByLabelText('Open'));
    await userEvent.click(within(form).getByRole('button', { name: 'Save' }));
    await screen.findByText('Saved.');
    const patch = engine.calls.find((c) => c.method === 'PATCH');
    expect(patch).toEqual({ method: 'PATCH', path: '/api/c/shops/shop-tanya', body: { is_open: false } });
    expect(engine.db.shops.find((s) => s.id === 'shop-tanya')!.is_open).toBe(false);
  });

  it('changes only their own shop from the list', async () => {
    renderAdmin('/c/shops', 'shopkeeper');
    await screen.findByRole('link', { name: 'Gupta Kirana Store' });
    const list = screen.getByRole('list', { name: 'Shops' });
    const card = (name: string) => within(list).getAllByRole('listitem').find((li) => li.textContent?.includes(name))!;
    const mine = card('Tanya Agency');
    const theirs = card('Gupta Kirana Store');
    expect(within(mine).getByRole('switch', { name: 'Open: Tanya Agency' })).toBeInTheDocument();
    expect(within(theirs).queryByRole('switch')).not.toBeInTheDocument();
    // No one adds a shop but the owner.
    expect(screen.queryByRole('link', { name: /Add shop/ })).not.toBeInTheDocument();
  });

  it('is told another shop is not theirs to change, by its address', async () => {
    const { engine } = renderAdmin('/c/shops/shop-gupta/edit', 'shopkeeper');
    expect(await screen.findByText("You can't change Gupta Kirana Store.")).toBeInTheDocument();
    expect(screen.queryByRole('form')).not.toBeInTheDocument();
    expect(engine.calls.some((c) => c.method === 'PATCH')).toBe(false);
  });

  it('is offered no Edit on another shop’s page', async () => {
    renderAdmin('/c/shops/shop-gupta', 'shopkeeper');
    await screen.findByRole('heading', { name: 'Gupta Kirana Store', level: 1 });
    expect(screen.queryByRole('link', { name: 'Edit' })).not.toBeInTheDocument();
  });

  it('is offered Edit on their own shop’s page', async () => {
    renderAdmin('/c/shops/shop-tanya', 'shopkeeper');
    await screen.findByRole('heading', { name: 'Tanya Agency', level: 1 });
    expect(screen.getByRole('link', { name: 'Edit' })).toHaveAttribute('href', '/admin/c/shops/shop-tanya/edit');
  });

  it('adds a product to their own shop, which is chosen for them', async () => {
    const { engine } = renderAdmin('/c/products/new', 'shopkeeper');
    const form = await screen.findByRole('form', { name: 'Add product' });
    expect(within(form).getByText('Yours')).toBeInTheDocument();
    expect(within(form).queryByRole('combobox', { name: 'Shop' })).not.toBeInTheDocument();
    await userEvent.type(within(form).getByLabelText('Name'), 'Kinley Soda');
    await userEvent.type(within(form).getByLabelText('Unit'), '750 ml');
    await userEvent.type(within(form).getByLabelText('Price'), '20');
    await userEvent.click(within(form).getByRole('button', { name: 'Add product' }));
    await screen.findByText('Kinley Soda is added.');
    const post = engine.calls.find((c) => c.method === 'POST');
    expect(post?.body).toMatchObject({ shop: 'shop-tanya', name: 'Kinley Soda', unit: '750 ml', price: 20, stock_count: 0, is_active: true });
    // Its page, after.
    await screen.findByRole('heading', { name: 'Kinley Soda', level: 1 });
  });

  it('lists the products of their own shop', async () => {
    const { engine } = renderAdmin('/c/products', 'shopkeeper');
    await screen.findByRole('link', { name: 'Thums Up' });
    expect(callsOf(engine)).toContain('GET /api/c/products?limit=30&shop=shop-tanya');
    expect(screen.queryByRole('link', { name: 'Parle-G' })).not.toBeInTheDocument();
  });
});

describe('a refusal', () => {
  it('lands at its field: the price the engine refused', async () => {
    renderAdmin('/c/products/new', 'owner');
    const form = await screen.findByRole('form', { name: 'Add product' });
    await waitFor(() => expect(within(form).getByLabelText('Shop')).not.toBeDisabled());
    await userEvent.selectOptions(within(form).getByLabelText('Shop'), 'Tanya Agency');
    await userEvent.type(within(form).getByLabelText('Name'), 'Kinley Soda');
    await userEvent.type(within(form).getByLabelText('Unit'), '750 ml');
    await userEvent.type(within(form).getByLabelText('Price'), '0');
    await userEvent.click(within(form).getByRole('button', { name: 'Add product' }));

    const price = within(form).getByLabelText('Price');
    const error = await within(form).findByText('Enter a price above ₹0.');
    expect(price).toHaveAttribute('aria-invalid', 'true');
    expect(price.getAttribute('aria-describedby')).toBe(error.id);
    await waitFor(() => expect(price).toHaveFocus());
    // The other fields keep what was typed.
    expect(within(form).getByLabelText('Name')).toHaveValue('Kinley Soda');

    // Put right, the error goes as it is typed.
    await userEvent.clear(price);
    await userEvent.type(price, '20');
    expect(within(form).queryByText('Enter a price above ₹0.')).not.toBeInTheDocument();
  });

  it('with no field of the form is said above it', async () => {
    renderAdmin('/c/products/1/edit', 'owner');
    const form = await screen.findByRole('form', { name: 'Edit Thums Up' });
    await userEvent.type(within(form).getByLabelText('MRP'), '{Backspace}{Backspace}10');
    await userEvent.click(within(form).getByRole('button', { name: 'Save' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('The MRP cannot be less than the price.');
  });
});

describe('the owner', () => {
  it('chooses a ref by its name, and the field’s choices as buttons', async () => {
    renderAdmin('/c/delivery_areas/new', 'owner');
    const form = await screen.findByRole('form', { name: 'Add delivery area' });
    const kind = within(form).getByRole('group', { name: 'Kind' });
    expect(within(kind).getAllByRole('radio').map((r) => r.closest('label')!.textContent)).toEqual(['Town', 'Village']);
  });

  it('keeps the business’s one row', async () => {
    const { engine } = renderAdmin('/c/business', 'owner');
    await screen.findByRole('heading', { name: 'Business', level: 1 });
    expect(screen.getAllByText('+91 81715 16616', { selector: 'a' })).toHaveLength(2);
    await userEvent.click(screen.getByRole('button', { name: 'Edit' }));
    const form = await screen.findByRole('form');
    await userEvent.type(within(form).getByLabelText('Email'), 'hello@apnidukaan.in');
    await userEvent.click(within(form).getByRole('button', { name: 'Save' }));
    await screen.findByText('Saved.');
    expect(engine.db.business[0].email).toBe('hello@apnidukaan.in');
  });

  it('moves stock by a step from the products list', async () => {
    const { engine } = renderAdmin('/c/products', 'owner');
    await screen.findByRole('link', { name: 'Thums Up' });
    const stock = screen.getByRole('group', { name: 'Stock count of Thums Up' });
    expect(within(stock).getByText('48')).toBeInTheDocument();
    await userEvent.click(within(stock).getByRole('button', { name: 'One more: Thums Up' }));
    await waitFor(() => expect(within(stock).getByText('49')).toBeInTheDocument());
    expect(engine.calls.find((c) => c.path === '/api/c/products/1/actions/adjust_stock')?.body).toEqual({ delta: 1 });
  });
});
