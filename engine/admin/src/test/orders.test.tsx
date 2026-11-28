// The owner's orders: the collection's named filters as tabs, a step taken
// from a card, a grave step through its dialog with the refusal at its field.

import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { callsOf, renderAdmin } from './render';

const cards = () => within(screen.getByRole('list', { name: 'Orders' })).getAllByRole('listitem');
const titles = () => cards().map((li) => within(li).getAllByRole('link')[0].textContent);

describe('the owner’s orders', () => {
  it('shows the filters as tabs, the first chosen, and moves between them', async () => {
    const { engine } = renderAdmin('/c/orders', 'owner');
    const tabs = await screen.findByRole('navigation', { name: 'Orders by status' });
    const links = within(tabs).getAllByRole('link');
    expect(links.map((l) => l.textContent)).toEqual(['New', 'Progress', 'Done', 'Cancelled', 'All']);
    expect(within(tabs).getByRole('link', { name: 'New' })).toHaveAttribute('aria-current', 'page');

    await waitFor(() => expect(titles()).toEqual(['AD-1008', 'AD-1007', 'AD-1006']));
    expect(callsOf(engine)).toContain('GET /api/c/orders?filter=new&limit=30');

    await userEvent.click(within(tabs).getByRole('link', { name: 'Progress' }));
    await waitFor(() => expect(titles()).toEqual(['AD-1005', 'AD-1004']));
    expect(within(tabs).getByRole('link', { name: 'Progress' })).toHaveAttribute('aria-current', 'page');
    expect(window.location.search).toContain('tab=progress');

    // Each card says its states and its total.
    const packed = cards()[1];
    expect(within(packed).getByText('Packed')).toBeInTheDocument();
    expect(within(packed).getByText('Paid')).toBeInTheDocument();
    expect(within(packed).getByText('₹210')).toBeInTheDocument();
    // A packed delivery order's card offers Dispatch, never Ready.
    expect(within(packed).getByRole('button', { name: 'Dispatch' })).toBeInTheDocument();
    expect(within(packed).queryByRole('button', { name: 'Ready' })).not.toBeInTheDocument();
  });

  it('takes a step from a card: a pending order is confirmed and leaves New', async () => {
    const { engine } = renderAdmin('/c/orders', 'owner');
    await waitFor(() => expect(titles()).toContain('AD-1007'));
    const card = cards().find((li) => li.textContent?.includes('AD-1007'))!;
    // The steps open from pending: Confirm leads, Cancel asks.
    const buttons = within(card).getAllByRole('button').map((b) => b.textContent);
    expect(buttons[0]).toBe('Confirm');
    expect(buttons).toContain('Cancel');
    expect(buttons).not.toContain('Packed');

    await userEvent.click(within(card).getByRole('button', { name: 'Confirm' }));
    await screen.findByText('AD-1007: Confirm.');
    expect(callsOf(engine)).toContain('POST /api/c/orders/7/flows/status/confirm');
    expect(engine.db.orders.find((o) => o.id === '7')!.status).toBe('confirmed');
    await waitFor(() => expect(titles()).toEqual(['AD-1008', 'AD-1006']));
  });

  it('cancels through a dialog, with the refusal at the reason', async () => {
    const { engine } = renderAdmin('/c/orders/7', 'owner');
    await screen.findByRole('heading', { name: 'AD-1007', level: 1 });
    // A grave step comes last, after the ones that move the order on.
    const group = screen.getByRole('group', { name: 'What to do' });
    const names = within(group).getAllByRole('button').map((b) => b.textContent?.trim());
    expect(names[0]).toBe('Confirm');
    expect(names.indexOf('Cancel')).toBeGreaterThan(names.indexOf('Bill sent'));

    await userEvent.click(within(group).getByRole('button', { name: 'Cancel' }));
    const dialog = await screen.findByRole('dialog', { name: 'Cancel: AD-1007' });
    const reason = within(dialog).getByLabelText('Reason');
    expect(reason).toHaveFocus();

    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    const error = await within(dialog).findByText('Write a reason for cancelling.');
    expect(reason).toHaveAttribute('aria-invalid', 'true');
    expect(reason.getAttribute('aria-describedby')).toBe(error.id);
    expect(reason).toHaveFocus();
    expect(engine.db.orders.find((o) => o.id === '7')!.status).toBe('pending');

    await userEvent.type(reason, 'Customer asked on the phone');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(engine.db.orders.find((o) => o.id === '7')).toMatchObject({ status: 'cancelled', cancel_reason: 'Customer asked on the phone' });
    expect(callsOf(engine)).toContain('POST /api/c/orders/7/flows/status/cancel');
    await waitFor(() => expect(screen.getAllByText('Cancelled').length).toBeGreaterThan(0));
  });

  it('shows an order with its items, its history and its shop', async () => {
    renderAdmin('/c/orders/6', 'owner');
    await screen.findByRole('heading', { name: 'AD-1006', level: 1 });
    const items = screen.getByRole('table');
    expect(within(items).getByText('Thums Up')).toBeInTheDocument();
    expect(within(items).getByText('Items total').closest('tr')).toHaveTextContent('₹160');
    const history = screen.getByRole('heading', { name: 'History' }).closest('section')!;
    expect(within(history).getByText('Pending')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Tanya Agency' })).toHaveAttribute('href', '/admin/c/shops/shop-tanya');
    // A UPI order the customer says is paid can be marked paid.
    expect(screen.getByRole('button', { name: 'Mark paid' })).toBeInTheDocument();
  });

  it('offers a packed order only the next step its fulfilment allows', async () => {
    renderAdmin('/c/orders/4', 'owner');
    await screen.findByRole('heading', { name: 'AD-1004', level: 1 });
    // Packed, for delivery: Dispatch, never Ready (the engine's _can says).
    const group = screen.getByRole('group', { name: 'What to do' });
    expect(within(group).getByRole('button', { name: 'Dispatch' })).toBeInTheDocument();
    expect(within(group).queryByRole('button', { name: 'Ready' })).not.toBeInTheDocument();
  });

  it('packs a pickup order, and then offers Ready, not Dispatch', async () => {
    const { engine } = renderAdmin('/c/orders/5', 'owner');
    await screen.findByRole('heading', { name: 'AD-1005', level: 1 });
    const group = () => screen.getByRole('group', { name: 'What to do' });
    await userEvent.click(within(group()).getByRole('button', { name: 'Pack' }));
    await waitFor(() => expect(engine.db.orders.find((o) => o.id === '5')!.status).toBe('packed'));
    await waitFor(() => expect(within(group()).getByRole('button', { name: 'Ready' })).toBeInTheDocument());
    expect(within(group()).queryByRole('button', { name: 'Dispatch' })).not.toBeInTheDocument();
  });

  it('says the server’s sentence where a step is refused', async () => {
    const { engine } = renderAdmin('/c/orders/4', 'owner');
    await screen.findByRole('heading', { name: 'AD-1004', level: 1 });
    // Someone else dispatched it while the page was open: the engine refuses.
    engine.db.orders.find((o) => o.id === '4')!.status = 'out_for_delivery';
    await userEvent.click(screen.getByRole('button', { name: 'Dispatch' }));
    expect(await screen.findByText('This order cannot move to that status now.')).toBeInTheDocument();
  });
});
