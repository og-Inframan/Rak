// The frame: the phone's menu, signing in and out, who the admin is for.

import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { renderAdmin } from './render';
import { MockEngine } from './mockEngine';

describe('on a phone', () => {
  it('opens the menu from the top bar, goes where it is told, and closes', async () => {
    renderAdmin('/', 'owner');
    const menu = await screen.findByRole('button', { name: 'Menu' });
    expect(menu).toHaveAttribute('aria-expanded', 'false');
    await userEvent.click(menu);
    const sheet = screen.getByRole('dialog', { name: 'Menu' });
    expect(menu).toHaveAttribute('aria-expanded', 'true');
    const nav = within(sheet).getByRole('navigation', { name: 'Admin' });
    // Work first, then what is kept, then the downloads, then what is only read.
    const heads = [...nav.querySelectorAll('.nav__head')].map((h) => h.textContent);
    expect(heads).toEqual(['Work', 'Manage', 'Downloads', 'Read only', 'Your own account']);
    expect(within(nav).getAllByRole('link').map((l) => l.textContent)).toEqual([
      'Home', 'Dashboard', 'Orders', 'Shops', 'Shopkeepers', 'Products', 'Delivery areas', 'Business', 'Orders (CSV)', 'Categories',
      'Your profile', 'Addresses', 'Wishlist',
    ]);
    await userEvent.click(within(nav).getByRole('link', { name: 'Orders' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Menu' })).not.toBeInTheDocument());
    expect(window.location.pathname).toBe('/admin/c/orders');
    await screen.findByRole('heading', { name: 'Orders', level: 1 });
  });

  it('closes the menu with Escape and gives the focus back', async () => {
    renderAdmin('/', 'owner');
    const menu = await screen.findByRole('button', { name: 'Menu' });
    await userEvent.click(menu);
    await userEvent.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Menu' })).not.toBeInTheDocument();
    expect(menu).toHaveFocus();
  });

  it('makes every list a list of cards whose steps are buttons', async () => {
    renderAdmin('/c/orders', 'owner');
    const list = await screen.findByRole('list', { name: 'Orders' });
    await waitFor(() => expect(within(list).getAllByRole('listitem')).toHaveLength(3));
    for (const li of within(list).getAllByRole('listitem')) {
      expect(li).toHaveClass('rowcard');
      expect(within(li).getAllByRole('button').length).toBeGreaterThan(0);
    }
  });
});

describe('the home screen', () => {
  it('shows the dashboard’s numbers and the way to each part', async () => {
    renderAdmin('/', 'owner');
    await screen.findByRole('heading', { name: 'Hello, Owner' });
    const tile = (await screen.findAllByText('New orders')).find((e) => e.closest('.tile'))!;
    expect(tile.closest('.tile')).toHaveClass('tile--lit');
    expect(screen.getByRole('heading', { name: 'Low stock' })).toBeInTheDocument();
    const keep = screen.getByRole('heading', { name: 'What you keep' }).parentElement!;
    expect(within(keep).getByRole('link', { name: /Orders.*New first/ })).toHaveAttribute('href', '/admin/c/orders');
  });

  const tileValue = async (label: string) =>
    (await screen.findAllByText(label)).find((e) => e.closest('.tile'))!.closest('.tile')!.querySelector('.tile__value')!.textContent;

  it('formats each number by the type the engine says', async () => {
    renderAdmin('/', 'owner');
    await waitFor(async () => expect(await tileValue('Today sales')).toMatch(/^₹/));
    expect(await tileValue('COD to collect')).toMatch(/^₹/);
    expect(await tileValue('Today orders')).not.toMatch(/₹/);
  });

  it('formats by the type, not the name: a value said money is money, one said a count is a number', async () => {
    const engine = new MockEngine('owner');
    engine.schemaPatch = (s) => {
      for (const v of s.reports[0].value_types!) {
        if (v.name === 'today_orders') v.type = 'money';
        if (v.name === 'today_sales') v.type = 'count';
      }
    };
    renderAdmin('/', 'owner', engine);
    await waitFor(async () => expect(await tileValue('Today orders')).toMatch(/^₹/));
    expect(await tileValue('Today sales')).not.toMatch(/₹/);
  });

  it('links each row of a report’s list to its record', async () => {
    renderAdmin('/', 'owner');
    const low = (await screen.findByRole('heading', { name: 'Low stock' })).closest('section')!;
    await waitFor(() => expect(within(low).getAllByRole('link').length).toBeGreaterThan(0));
    expect(within(low).getByRole('link', { name: 'Amul Kool Kesar' })).toHaveAttribute('href', '/admin/c/products/12');
    const shops = screen.getByRole('heading', { name: 'Shops', level: 2 }).closest('section')!;
    expect(within(shops).getByRole('link', { name: 'Tanya Agency' })).toHaveAttribute('href', '/admin/c/shops/shop-tanya');
  });

  it('a shopkeeper’s says their numbers without the owner’s list of shops', async () => {
    renderAdmin('/', 'shopkeeper');
    await screen.findByRole('heading', { name: 'Low stock' });
    expect(screen.getAllByText('Today orders')).toHaveLength(1);
    expect(screen.queryByRole('heading', { name: 'Shops', level: 2 })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Shopkeepers/ })).not.toBeInTheDocument();
  });
});

describe('signing in', () => {
  it('asks a person who is not signed in to sign in, by phone, and lets them in', async () => {
    const engine = new MockEngine(null);
    renderAdmin('/', null, engine);
    await screen.findByRole('heading', { name: 'Sign in' });
    expect(screen.getByRole('link', { name: 'Continue with Google' })).toHaveAttribute(
      'href',
      '/api/auth/google/start?next=%2Fadmin%2F',
    );
    await userEvent.type(screen.getByLabelText('Mobile number'), '98765 43210');
    await userEvent.click(screen.getByRole('button', { name: 'Send code' }));
    const code = await screen.findByLabelText('Code sent to +91 98765 43210');
    await userEvent.type(code, '111111');
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByText("That code isn't right. 4 tries left.")).toBeInTheDocument();
    await userEvent.type(code, '123456');
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
    await screen.findByRole('heading', { name: 'Hello, Tanya' });
  });

  it('signs out', async () => {
    renderAdmin('/', 'owner');
    await screen.findByRole('heading', { name: 'Hello, Owner' });
    const side = screen.getByRole('complementary', { name: 'Menu' });
    await userEvent.click(within(side).getByRole('button', { name: 'Sign out' }));
    await screen.findByRole('heading', { name: 'Sign in' });
  });

  it('tells a customer the admin is for the people who run the app', async () => {
    renderAdmin('/', 'customer');
    expect(await screen.findByText('This page is for the people who run Apni Dukaan.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to Apni Dukaan' })).toHaveAttribute('href', '/');
  });
});

describe('downloads', () => {
  it('downloads the orders for the days chosen, and shows a refused range at its field', async () => {
    const created: string[] = [];
    const orig = URL.createObjectURL;
    URL.createObjectURL = () => {
      created.push('blob');
      return 'blob:x';
    };
    URL.revokeObjectURL = () => {};
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    const { engine } = renderAdmin('/x/orders', 'owner');
    await screen.findByRole('heading', { name: /Orders/, level: 1 });
    const from = screen.getByLabelText('From') as HTMLInputElement;
    const to = screen.getByLabelText('To') as HTMLInputElement;
    await userEvent.click(screen.getByRole('button', { name: 'Last 7 days' }));
    expect(screen.getByRole('button', { name: 'Last 7 days' })).toHaveAttribute('aria-pressed', 'true');
    await userEvent.click(screen.getByRole('button', { name: 'Download CSV' }));
    await screen.findByText(/orders-.*\.csv is downloaded\./);
    expect(created).toHaveLength(1);
    expect(click).toHaveBeenCalledTimes(1);
    expect(engine.calls.at(-1)!.path).toBe(`/api/exports/orders?from=${from.value}&to=${to.value}`);

    // A from after the to: the engine's sentence, at the From field.
    await userEvent.clear(from);
    await userEvent.type(from, '2026-12-31');
    await userEvent.clear(to);
    await userEvent.type(to, '2026-01-01');
    await userEvent.click(screen.getByRole('button', { name: 'Download CSV' }));
    const err = await screen.findByText('Choose a from and a to date, the first not after the second.');
    expect(from).toHaveAttribute('aria-describedby', err.id);
    URL.createObjectURL = orig;
  });
});

describe('the ways to sign in', () => {
  it('offers only those the app turns on', async () => {
    const engine = new MockEngine(null);
    engine.signIn = ['google'];
    engine.pin = '';
    renderAdmin('/', null, engine);
    await screen.findByRole('heading', { name: 'Sign in' });
    expect(screen.getByRole('link', { name: 'Continue with Google' })).toBeInTheDocument();
    expect(screen.queryByLabelText('Mobile number')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Use the admin PIN instead' })).not.toBeInTheDocument();
  });

  it('opens the PIN at once where it is the only way', async () => {
    const engine = new MockEngine(null);
    engine.signIn = [];
    renderAdmin('/', null, engine);
    await screen.findByRole('heading', { name: 'Sign in' });
    expect(screen.queryByRole('link', { name: 'Continue with Google' })).not.toBeInTheDocument();
    expect(screen.getByLabelText('Admin PIN')).toBeInTheDocument();
  });
});

describe('the admin PIN', () => {
  it('opens the admin as its staff, and a wrong one is said at the PIN', async () => {
    const engine = new MockEngine(null);
    renderAdmin('/', null, engine);
    await userEvent.click(await screen.findByRole('button', { name: 'Use the admin PIN instead' }));
    const pin = screen.getByLabelText('Admin PIN');
    await userEvent.type(pin, '1111');
    await userEvent.click(screen.getByRole('button', { name: 'Open with the PIN' }));
    const err = await screen.findByText('That PIN is not right.');
    expect(pin).toHaveAttribute('aria-describedby', err.id);
    expect(sessionStorage.getItem('rak-admin-pin')).toBeNull();

    await userEvent.clear(pin);
    await userEvent.type(pin, '4321');
    await userEvent.click(screen.getByRole('button', { name: 'Open with the PIN' }));
    await screen.findByRole('heading', { name: 'Dashboard' });
    expect(sessionStorage.getItem('rak-admin-pin')).toBe('4321');
    // Every call carries it.
    expect(engine.calls.at(-1)!.path).toMatch(/^\/api\/reports\/dashboard/);
    sessionStorage.clear();
  });
});
