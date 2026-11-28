import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { adminBuild, adminRoutes, atPhoneWidth } from '../../test/adminFixtures.js';
import { BUILDS_EVERY_MS } from './AdminBuilds.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const project = { id: 'p1', name: "Rosie's Bakery", slug: 'rosies-bakery' };
const owner = { id: 'u1', email: 'rosie@example.com', name: 'Rosie Baker' };

function buildsBody(overrides = {}) {
  return {
    active: [
      adminBuild({
        id: 'b1',
        status: 'running',
        stage: 'run',
        finished_at: null,
        duration_seconds: 245,
        project,
        owner,
      }),
    ],
    active_more: false,
    failures: [
      adminBuild({
        id: 'b2',
        project_id: 'p2',
        title: 'A change',
        status: 'failed',
        error: 'out_of_credits: The builder needs 2 credits to start.',
        project: { id: 'p2', name: 'Studio Noor', slug: 'studio-noor' },
        owner: { id: 'u2', email: 'sam@example.com', name: '' },
      }),
    ],
    since: '7d',
    page: 1,
    limit: 50,
    has_more: false,
    at: '2026-11-28T10:00:00Z',
    ...overrides,
  };
}

describe('the builds page', () => {
  it('lists what is running and queued across RAK, and what failed with why', async () => {
    mockFetch(adminRoutes({ 'GET /api/admin/builds': json(buildsBody()) }));
    renderApp('/admin/builds');
    expect(await screen.findByRole('heading', { level: 1, name: 'Builds' })).toBeInTheDocument();
    const active = within(await screen.findByRole('list', { name: 'Builds running and queued' }));
    expect(active.getByRole('link', { name: "Rosie's Bakery" })).toHaveAttribute('href', '/admin/projects/p1');
    expect(active.getByRole('link', { name: 'Rosie Baker' })).toHaveAttribute('href', '/admin/accounts/u1');
    expect(active.getByText('Running')).toBeInTheDocument();
    expect(active.getByText('4 min 5 s')).toBeInTheDocument();
    expect(active.getByText(/Writing your app/)).toBeInTheDocument();
    const failed = within(screen.getByRole('list', { name: 'Builds that failed' }));
    expect(failed.getByRole('link', { name: 'Studio Noor' })).toBeInTheDocument();
    expect(failed.getByText('out_of_credits: The builder needs 2 credits to start.')).toBeInTheDocument();
  });

  it('reads them again every 15 seconds while it is open', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    let reads = 0;
    mockFetch(
      adminRoutes({
        'GET /api/admin/builds': () => {
          reads += 1;
          return json(reads === 1 ? buildsBody() : buildsBody({ active: [] }));
        },
      }),
    );
    renderApp('/admin/builds');
    await screen.findByRole('list', { name: 'Builds running and queued' });
    expect(reads).toBe(1);
    act(() => {
      vi.advanceTimersByTime(BUILDS_EVERY_MS);
    });
    await waitFor(() => expect(reads).toBe(2));
    expect(await screen.findByRole('heading', { name: 'Nothing is building' })).toBeInTheDocument();
  });

  it('reads the failures of another time, a page at a time', async () => {
    const { calls } = mockFetch(adminRoutes({ 'GET /api/admin/builds': json(buildsBody({ has_more: true })) }));
    const user = userEvent.setup();
    renderApp('/admin/builds');
    await screen.findByRole('list', { name: 'Builds that failed' });
    await user.click(screen.getByRole('radio', { name: 'Last day' }));
    await waitFor(() => expect(calls.some((c) => c.url.includes('since=1d'))).toBe(true));
    await user.click(screen.getByRole('button', { name: 'Older' }));
    await waitFor(() => expect(calls.some((c) => c.url.includes('page=2') && c.url.includes('since=1d'))).toBe(true));
  });

  it('says when nothing is building or failing, and is usable at a phone’s width', async () => {
    atPhoneWidth(360);
    mockFetch(adminRoutes({ 'GET /api/admin/builds': json(buildsBody({ active: [], failures: [] })) }));
    renderApp('/admin/builds');
    expect(await screen.findByRole('heading', { name: 'Nothing is building' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'No failures' })).toBeInTheDocument();
    expect(within(screen.getByRole('navigation', { name: 'Admin' })).getByRole('link', { name: 'Builds' })).toHaveClass('active');
  });
});
