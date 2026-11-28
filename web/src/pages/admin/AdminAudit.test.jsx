import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { adminRoutes, atPhoneWidth } from '../../test/adminFixtures.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

const ENTRIES = [
  {
    id: 3,
    at: '2026-11-27T10:00:00Z',
    admin_email: 'boss@rak.example',
    action: 'conversation.view',
    user_id: 'u1',
    user_email: 'rosie@example.com',
    user_name: 'Rosie Baker',
    project_id: 'p1',
    project_name: "Rosie's Bakery",
    reason: 'She wrote that the planner stopped',
    details: { messages: 14, cut: false },
  },
  {
    id: 2,
    at: '2026-11-26T10:00:00Z',
    admin_email: 'boss@rak.example',
    action: 'plan.give',
    user_id: 'u1',
    user_email: 'rosie@example.com',
    user_name: 'Rosie Baker',
    reason: '',
    details: { plan: 'go_live', days: 30 },
  },
  {
    id: 1,
    at: '2026-11-25T10:00:00Z',
    admin_email: 'boss@rak.example',
    action: 'gallery.hide',
    user_id: 'u9',
    project_id: 'p9',
    reason: '',
    details: { hidden: true },
  },
];

describe('the audit log', () => {
  it('lists every admin action and conversation read: who, what, about whom, when and why', async () => {
    mockFetch(adminRoutes({ 'GET /api/admin/audit': json({ entries: ENTRIES, page: 1, limit: 50, has_more: false }) }));
    renderApp('/admin/audit');
    expect(await screen.findByRole('heading', { level: 1, name: 'Audit log' })).toBeInTheDocument();
    const list = within(await screen.findByRole('list', { name: 'Audit log' }));
    const read = within(list.getByText('Read a conversation').closest('li'));
    expect(read.getByRole('link', { name: 'Rosie Baker' })).toHaveAttribute('href', '/admin/accounts/u1');
    expect(read.getByRole('link', { name: "Rosie's Bakery" })).toHaveAttribute('href', '/admin/projects/p1');
    expect(read.getByText('Why: She wrote that the planner stopped')).toBeInTheDocument();
    expect(read.getByText('14 messages')).toBeInTheDocument();
    expect(within(list.getByText('Gave a plan').closest('li')).getByText('Go Live for 30 days')).toBeInTheDocument();
    expect(within(list.getByText('Gave a plan').closest('li')).getByText('No reason given.')).toBeInTheDocument();
    // What it named may be gone: the row stays.
    expect(within(list.getByText('Hid from the gallery').closest('li')).getByText('A project no longer here')).toBeInTheDocument();
  });

  it('filters by action, and by the account or project it was opened for', async () => {
    const { calls } = mockFetch(adminRoutes({ 'GET /api/admin/audit': json({ entries: ENTRIES.slice(0, 2), page: 1, limit: 50, has_more: true }) }));
    const user = userEvent.setup();
    renderApp('/admin/audit?user=u1');
    await screen.findByRole('list', { name: 'Audit log' });
    expect(calls.find((c) => c.url.startsWith('/api/admin/audit?')).url).toContain('user=u1');
    expect(screen.getByText('Account: Rosie Baker')).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText('Action'), 'conversation');
    await waitFor(() => expect(calls.some((c) => c.url.includes('action=conversation') && c.url.includes('user=u1'))).toBe(true));
    await user.click(screen.getByRole('button', { name: 'Show every account' }));
    expect(screen.getByTestId('location')).toHaveTextContent('/admin/audit?action=conversation');
    await user.click(screen.getByRole('button', { name: 'Older' }));
    await waitFor(() => expect(calls.some((c) => c.url.includes('page=2'))).toBe(true));
  });

  it('says when nothing is kept yet, and is usable at a phone’s width', async () => {
    atPhoneWidth(360);
    mockFetch(adminRoutes({ 'GET /api/admin/audit': json({ entries: [], page: 1, limit: 50, has_more: false }) }));
    renderApp('/admin/audit');
    expect(await screen.findByRole('heading', { name: 'Nothing yet' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to the accounts' })).toHaveAttribute('href', '/admin/accounts');
  });
});

describe('the gallery page', () => {
  it('is the gallery’s admin, as it was', async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/gallery': json({
          apps: [
            {
              project_id: 'p1',
              name: "Rosie's Bakery",
              slug: 'rosies-bakery',
              description: '',
              live_url: 'https://web-rosies.prod.inframan.live',
              live_at: '2026-11-21T10:00:00Z',
              has_preview: true,
              owner: { id: 'u1', email: 'rosie@example.com', name: 'Rosie' },
              plan: 'free',
              shown: true,
              hidden: false,
              hidden_at: null,
            },
          ],
        }),
      }),
    );
    atPhoneWidth(360);
    renderApp('/admin/gallery');
    expect(await screen.findByRole('heading', { level: 1, name: 'Gallery' })).toBeInTheDocument();
    expect(await screen.findByRole('button', { name: "Hide Rosie's Bakery from the gallery" })).toBeInTheDocument();
    expect(screen.getByText('In the gallery')).toBeInTheDocument();
  });
});
