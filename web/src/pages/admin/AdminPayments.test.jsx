import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { adminRoutes, atPhoneWidth } from '../../test/adminFixtures.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

const PAID = {
  id: 'pay1',
  user: { id: 'u2', email: 'sam@example.com', name: 'Sam Rao' },
  product: 'pro_month',
  product_name: 'Pro, one month',
  plan: 'pro',
  amount_paise: 207680,
  gst_paise: 31680,
  status: 'paid',
  order_id: 'order_Nx81',
  payment_id: 'pay_Nx81',
  created_at: '2026-11-26T10:00:00Z',
  paid_at: '2026-11-26T10:02:00Z',
};
const FAILED = { ...PAID, id: 'pay2', status: 'failed', order_id: 'order_Nx82', paid_at: null, payment_id: '' };

function paymentsPage(payments = [PAID, FAILED], overrides = {}) {
  return { payments, total: payments.length, page: 1, limit: 50, has_more: false, ...overrides };
}

describe('the payments page', () => {
  it('lists who paid for what, how much and how it went, read-only', async () => {
    mockFetch(adminRoutes({ 'GET /api/admin/payments': json(paymentsPage()) }));
    renderApp('/admin/payments');
    expect(await screen.findByRole('heading', { level: 1, name: 'Payments' })).toBeInTheDocument();
    const list = within(await screen.findByRole('list', { name: 'Payments' }));
    const paid = within(list.getByText('order_Nx81').closest('li'));
    expect(paid.getByRole('link', { name: 'Sam Rao' })).toHaveAttribute('href', '/admin/accounts/u2');
    expect(paid.getByText('Pro, one month')).toBeInTheDocument();
    expect(paid.getByText('₹2,076.80')).toBeInTheDocument();
    expect(paid.getByText('with ₹316.80 GST')).toBeInTheDocument();
    expect(paid.getByText('Paid')).toBeInTheDocument();
    expect(within(list.getByText('order_Nx82').closest('li')).getByText('Didn’t go through')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /refund/i })).not.toBeInTheDocument();
  });

  it('opens filtered from the overview, and filters by status, time and search', async () => {
    const { calls } = mockFetch(adminRoutes({ 'GET /api/admin/payments': json(paymentsPage([PAID])) }));
    const user = userEvent.setup();
    renderApp('/admin/payments?status=paid&period=7d');
    await screen.findByText('order_Nx81');
    expect(calls.find((c) => c.url.startsWith('/api/admin/payments?')).url).toBe('/api/admin/payments?status=paid&period=7d&page=1');
    expect(screen.getByLabelText('Status')).toHaveValue('paid');
    await user.selectOptions(screen.getByLabelText('When'), 'all');
    await waitFor(() => expect(calls.some((c) => c.url === '/api/admin/payments?status=paid&page=1')).toBe(true));
    await user.type(screen.getByLabelText('Find a payment'), 'order_Nx81{Enter}');
    await waitFor(() => expect(calls.some((c) => c.url.includes('q=order_Nx81'))).toBe(true));
  });

  it('says when there are none, and is usable at a phone’s width', async () => {
    atPhoneWidth(360);
    mockFetch(adminRoutes({ 'GET /api/admin/payments': json(paymentsPage([])) }));
    renderApp('/admin/payments');
    expect(await screen.findByRole('heading', { name: 'No payments yet' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'See the accounts' })).toHaveAttribute('href', '/admin/accounts');
  });
});
