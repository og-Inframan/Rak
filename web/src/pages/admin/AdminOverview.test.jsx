import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { adminRoutes, atPhoneWidth, overviewBody } from '../../test/adminFixtures.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

const stat = (section, label) => within(screen.getByRole('region', { name: section })).getByText(label).closest('a, div');

describe('the overview', () => {
  it('counts the business, each number opening the list it counts', async () => {
    mockFetch(adminRoutes({ 'GET /api/admin/overview': json(overviewBody()) }));
    renderApp('/admin');
    expect(await screen.findByRole('heading', { level: 1, name: 'Overview' })).toBeInTheDocument();
    await screen.findByRole('region', { name: 'People' });

    expect(stat('People', 'Signed up today')).toHaveAttribute('href', '/admin/accounts?since=today');
    expect(within(stat('People', 'Signed up today')).getByText('2')).toBeInTheDocument();
    expect(stat('People', 'Last 30 days')).toHaveAttribute('href', '/admin/accounts?since=30d');
    expect(within(stat('People', 'On Pro')).getByText('6')).toBeInTheDocument();
    expect(stat('People', 'On Pro')).toHaveAttribute('href', '/admin/accounts?plan=pro');
    expect(stat('People', 'Paying customers')).toHaveAttribute('href', '/admin/payments?status=paid&period=7d');

    expect(within(stat('Money', 'Revenue')).getByText('₹8,307.20')).toBeInTheDocument();
    expect(within(stat('Money', 'Revenue')).getByText('4 payments, ₹1,267.20 GST')).toBeInTheDocument();
    expect(within(stat('Money', 'Credits spent')).getByText('412.5')).toBeInTheDocument();
    expect(stat('Money', 'Credits spent')).toHaveAttribute('href', '/admin/accounts?sort=spent&period=7d');
    expect(within(stat('Money', 'Model cost, builds')).getByText('$43.00')).toBeInTheDocument();
    expect(within(stat('Money', 'Model cost, builds')).getByText('≈ ₹3,784, recorded per run')).toBeInTheDocument();
    expect(stat('Money', 'Model cost, builds')).toHaveAttribute('href', '/admin/projects?sort=cost&period=7d');

    expect(stat('Projects', 'Failed')).toHaveAttribute('href', '/admin/projects?state=failed');
    expect(within(stat('Projects', 'On the wall')).getByText('52')).toBeInTheDocument();
    expect(stat('Projects', 'On the wall')).toHaveAttribute('href', '/admin/gallery');
    expect(stat('Builds now', 'Failed, last day')).toHaveAttribute('href', '/admin/builds?since=1d');

    const failures = within(screen.getByRole('region', { name: 'Failures in the last day' }));
    expect(failures.getByRole('link', { name: 'Studio Noor' })).toHaveAttribute('href', '/admin/projects/p9');
    expect(failures.getByText('The release failed: the api did not start.')).toBeInTheDocument();
  });

  it('reads another period when one is picked, and keeps it in the address', async () => {
    const { calls } = mockFetch(adminRoutes({ 'GET /api/admin/overview': json(overviewBody()) }));
    const user = userEvent.setup();
    renderApp('/admin');
    await screen.findByRole('region', { name: 'People' });
    expect(calls.find((c) => c.url.startsWith('/api/admin/overview')).url).toBe('/api/admin/overview?period=7d');
    await user.click(screen.getByRole('radio', { name: '30 days' }));
    await waitFor(() => expect(calls.some((c) => c.url === '/api/admin/overview?period=30d')).toBe(true));
    expect(screen.getByTestId('location')).toHaveTextContent('/admin?period=30d');
    expect(stat('People', 'Paying customers')).toHaveAttribute('href', '/admin/payments?status=paid&period=30d');
    await user.click(screen.getByRole('radio', { name: 'All time' }));
    await waitFor(() => expect(calls.some((c) => c.url === '/api/admin/overview?period=all')).toBe(true));
    expect(stat('People', 'Paying customers')).toHaveAttribute('href', '/admin/payments?status=paid');
  });

  it('says nothing failed with a next step, and a failed read with Try again', async () => {
    let tries = 0;
    mockFetch(
      adminRoutes({
        'GET /api/admin/overview': () => {
          tries += 1;
          if (tries === 1) return json({ error: 'Something went wrong at RAK. Try again in a moment.', code: 'internal' }, { status: 500 });
          return json(overviewBody({ failures: { day: 0, recent: [] } }));
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin');
    expect(await screen.findByRole('alert')).toHaveTextContent('The overview didn’t load.');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('heading', { name: 'Nothing failed' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'See the builds running now' })).toHaveAttribute('href', '/admin/builds');
  });

  it('shows skeletons while it loads, and is usable at a phone’s width', async () => {
    atPhoneWidth(360);
    let answer;
    mockFetch(adminRoutes({ 'GET /api/admin/overview': () => new Promise((resolve) => (answer = resolve)) }));
    renderApp('/admin');
    expect(await screen.findByLabelText('Loading the overview')).toBeInTheDocument();
    answer(json(overviewBody()));
    expect(await screen.findByRole('region', { name: 'Money' })).toBeInTheDocument();
    expect(screen.getByRole('navigation', { name: 'Admin' })).toBeInTheDocument();
    expect(within(screen.getByRole('navigation', { name: 'Admin' })).getByRole('link', { name: 'Overview' })).toHaveClass('active');
  });
});
