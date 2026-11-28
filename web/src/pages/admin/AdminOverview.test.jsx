import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { adminRoutes, atPhoneWidth, overviewBody } from '../../test/adminFixtures.js';
import { statChars } from './AdminBits.jsx';
import { tileCredits, tileDollars, tileRupees } from './adminWords.js';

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

    // At four digits a tile's money is whole rupees, the exact amount its title.
    expect(within(stat('Money', 'Revenue')).getByText('₹8,307')).toBeInTheDocument();
    expect(within(stat('Money', 'Revenue')).getByTitle('₹8,307.20')).toBeInTheDocument();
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

// What Chrome draws, measured at 360 px (2026-11-28): a stat tile's number
// is 121 px wide inside its padding, and Bodoni Moda's characters are these
// many em wide.
const TILE_AT_360 = 121;
const EM = { digit: 0.58, '₹': 0.542, $: 0.554, ',': 0.214, '.': 0.2 };
const drawnEm = (text) => [...text].reduce((w, ch) => w + (EM[ch] ?? (/\d/.test(ch) ? EM.digit : 1)), 0);

describe('a stat tile’s number', () => {
  it('shows a 7-digit revenue on one line in its tile at 360 px', async () => {
    atPhoneWidth(360);
    mockFetch(adminRoutes({ 'GET /api/admin/overview': json(overviewBody({ revenue: { paise: 123456789, gst_paise: 18832392, payments: 12 } })) }));
    renderApp('/admin');
    await screen.findByRole('region', { name: 'Money' });
    const value = stat('Money', 'Revenue').querySelector('.admin-stat-value');
    // Whole rupees, one word: nothing in it a line can break at.
    expect(within(value).getByText('₹12,34,568')).toHaveAttribute('aria-hidden', 'true');
    expect(value.textContent).toMatch(/^₹12,34,568/);
    expect(value).toHaveAttribute('title', '₹12,34,567.89');
    // A screen reader reads the exact amount.
    expect(within(value).getByText('₹12,34,567.89')).toHaveClass('visually-hidden');
    expect(value.style.getPropertyValue('--chars')).toBe('8.8');

    // The stylesheet never wraps it, and sizes it to its length.
    const css = readFileSync(resolve(process.cwd(), 'src/styles/admin.css'), 'utf8');
    const rule = css.match(/\.admin-stat-value \{([^}]*)\}/)[1];
    expect(rule).toMatch(/white-space: nowrap;/);
    expect(rule).not.toMatch(/overflow-wrap/);
    const [, min, perChar, max] = rule.match(/clamp\((\d+)px, calc\(100cqi \/ \(var\(--chars, 1\) \* ([\d.]+)\)\), (\d+)px\)/).map(Number);
    const size = Math.min(max, Math.max(min, TILE_AT_360 / (8.8 * perChar)));
    expect(drawnEm('₹12,34,568') * size).toBeLessThanOrEqual(TILE_AT_360);
    expect(size).toBeGreaterThan(20);
  });

  it('is whole units at four digits or more, and counts a separator as less than a digit', () => {
    expect(tileRupees(99999)).toEqual({ value: '₹999.99' });
    expect(tileRupees(858568)).toEqual({ value: '₹8,586', exact: '₹8,585.68' });
    expect(tileRupees(800000)).toEqual({ value: '₹8,000' });
    expect(tileDollars(1_234_560_000)).toEqual({ value: '$1,235', exact: '$1,234.56' });
    expect(tileDollars(43_000_000)).toEqual({ value: '$43.00' });
    expect(tileCredits(12345.6)).toEqual({ value: '12,346', exact: '12,345.6' });
    expect(tileCredits(412.5)).toEqual({ value: '412.5' });
    expect(statChars('₹12,34,568')).toBe(8.8);
    expect(statChars('7')).toBe(1);
    expect(statChars('')).toBe(1);
    // Every character the tiles show is narrower than the 0.62 em it is given.
    for (const [ch, w] of Object.entries(EM)) expect(w).toBeLessThanOrEqual(ch === ',' || ch === '.' ? 0.4 * 0.62 : 0.62);
  });
});
