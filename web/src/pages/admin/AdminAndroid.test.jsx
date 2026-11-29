import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch } from '../../test/helpers.jsx';
import { BUILD_POLL_MS } from '../project/AndroidApp.jsx';
import AdminAndroid from './AdminAndroid.jsx';

let clicked;

beforeEach(() => {
  clicked = [];
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click() {
    clicked.push({ href: this.href, download: this.download });
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function android(overrides = {}) {
  return {
    android: {
      available: true,
      reason: '',
      package_id: 'live.inframan.rosiesbakery',
      app_name: "Rosie's Bakery · Sidhpura",
      launcher_name: "Rosie's Bakery",
      version_code: 1,
      version_name: '1.0.0',
      host: 'rosies-bakery.inframan.live',
      locked: false,
      asset_links: { state: 'none', url: '' },
      builds: [],
      ...overrides,
    },
  };
}

const card = async () => within(await screen.findByRole('region', { name: 'Android app' }));

describe("the admin's Android card", () => {
  it("builds a customer's app at the admin's routes and saves the file", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const building = { id: 'b1', kind: 'aab', status: 'building', version_code: 1, version_name: '1.0.0', created_at: new Date().toISOString() };
      const ready = {
        ...building,
        status: 'ready',
        filename: 'rosies-bakery-1.0.0.aab',
        size: 3100000,
        finished_at: new Date().toISOString(),
        expires_at: new Date(Date.now() + 24 * 3600 * 1000).toISOString(),
        download_url: '/api/admin/projects/p1/android/builds/b1/file',
      };
      let gets = 0;
      const { calls } = mockFetch({
        'GET /api/admin/projects/p1/android': () => json(gets++ === 0 ? android() : android({ locked: true, builds: [ready] })),
        'POST /api/admin/projects/p1/android/builds': () =>
          json({ android: android({ builds: [building] }).android, build: building, started: true }, { status: 202 }),
      });
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      render(<AdminAndroid projectId="p1" />);
      const c = await card();
      expect(await c.findByText('live.inframan.rosiesbakery')).toBeInTheDocument();
      expect(c.getByText(/The first build makes its signing key and fixes the package name/)).toBeInTheDocument();
      expect(c.getByText(/kept in the audit log/)).toBeInTheDocument();

      await user.click(c.getByRole('button', { name: 'Build AAB' }));
      expect(await c.findByRole('status')).toHaveTextContent('Building its AAB… (about a minute)');
      expect(c.getByRole('button', { name: 'Build APK' })).toBeDisabled();
      const post = calls.find((x) => x.method === 'POST');
      expect(post.url).toBe('/api/admin/projects/p1/android/builds');
      expect(post.body).toEqual({ kind: 'aab' });

      await vi.advanceTimersByTimeAsync(BUILD_POLL_MS);
      await waitFor(() => expect(c.getByRole('status')).toHaveTextContent('Downloaded rosies-bakery-1.0.0.aab.'));
      expect(clicked).toEqual([
        { href: expect.stringMatching(/\/api\/admin\/projects\/p1\/android\/builds\/b1\/file$/), download: 'rosies-bakery-1.0.0.aab' },
      ]);
      const link = within(c.getByRole('list', { name: 'Its builds' })).getByRole('link', { name: /Download AAB 1.0.0/ });
      expect(link).toHaveAttribute('href', '/api/admin/projects/p1/android/builds/b1/file');
      expect(c.getByText('Fixed')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('says why a build did not start', async () => {
    mockFetch({
      'GET /api/admin/projects/p1/android': () => json(android()),
      'POST /api/admin/projects/p1/android/builds': () =>
        json({ error: 'Android apps are not set up here yet.', code: 'not_set_up' }, { status: 503 }),
    });
    const user = userEvent.setup();
    render(<AdminAndroid projectId="p1" />);
    const c = await card();
    await user.click(await c.findByRole('button', { name: 'Build APK' }));
    expect(await c.findByText("That build didn't start.")).toBeInTheDocument();
    expect(c.getByText('Android apps are not set up here yet.')).toBeInTheDocument();
  });

  it('says an app not live has none yet, and shows nothing on an api from before', async () => {
    mockFetch({ 'GET /api/admin/projects/p1/android': () => json(android({ available: false, reason: 'not_live' })) });
    const { unmount } = render(<AdminAndroid projectId="p1" />);
    expect(await (await card()).findByText('Its Android app can be built once the app is live.')).toBeInTheDocument();
    unmount();

    mockFetch({ 'GET /api/admin/projects/p1/android': () => json({ error: 'There is no such API route.', code: 'not_found' }, { status: 404 }) });
    const { container } = render(<AdminAndroid projectId="p1" />);
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });

  it("picks one of the project's apps, and builds its Android app at ?app=", async () => {
    const apps = [
      { name: '', title: "Rosie's Bakery", url: 'https://web-rosies-bakery.inframan.live' },
      { name: 'partner', title: 'Partner app', url: 'https://partner-rosies-bakery.inframan.live' },
      { name: 'staff', title: 'Staff app', url: '' },
    ];
    const building = { id: 'b2', app: 'partner', kind: 'aab', status: 'building', version_code: 1, version_name: '1.0.0', created_at: new Date().toISOString() };
    const { calls } = mockFetch({
      'GET /api/admin/projects/p1/android': () => json(android({ app: '', apps })),
      'GET /api/admin/projects/p1/android?app=partner': () =>
        json(android({ app: 'partner', apps, package_id: 'live.inframan.rosiesbakery.partner', launcher_name: 'Partner app' })),
      'GET /api/admin/projects/p1/android?app=staff': () => json(android({ app: 'staff', apps, available: false, reason: 'not_live' })),
      'POST /api/admin/projects/p1/android/builds?app=partner': () =>
        json(
          { android: android({ app: 'partner', apps, builds: [building] }).android, build: building, started: true },
          { status: 202 },
        ),
    });
    const user = userEvent.setup();
    render(<AdminAndroid projectId="p1" />);
    const c = await card();
    const which = await c.findByRole('group', { name: 'Which app' });
    expect(within(which).getByRole('button', { name: 'Main app' })).toHaveAttribute('aria-pressed', 'true');
    expect(c.queryByText('Address')).not.toBeInTheDocument();

    await user.click(within(which).getByRole('button', { name: 'Partner app' }));
    expect(await c.findByText('live.inframan.rosiesbakery.partner')).toBeInTheDocument();
    expect(c.getByRole('link', { name: 'partner-rosies-bakery.inframan.live' })).toHaveAttribute(
      'href',
      'https://partner-rosies-bakery.inframan.live/',
    );
    await user.click(c.getByRole('button', { name: 'Build AAB' }));
    expect(await c.findByRole('status')).toHaveTextContent('Building its AAB…');
    expect(calls.find((x) => x.method === 'POST').url).toBe('/api/admin/projects/p1/android/builds?app=partner');

    await user.click(within(c.getByRole('group', { name: 'Which app' })).getByRole('button', { name: 'Staff app' }));
    expect(
      await c.findByText('Staff app’s Android app can be built once it is live at its address, after the app’s next release.'),
    ).toBeInTheDocument();
  });

  it("holds its builds while another of the project's apps builds", async () => {
    const apps = [
      { name: '', title: "Rosie's Bakery", url: 'https://web-rosies-bakery.inframan.live' },
      { name: 'partner', title: 'Partner app', url: 'https://partner-rosies-bakery.inframan.live' },
    ];
    mockFetch({
      'GET /api/admin/projects/p1/android?app=partner': () =>
        json(android({ app: 'partner', apps, other_build: { id: 'b3', app: '', kind: 'apk', status: 'building' } })),
      'GET /api/admin/projects/p1/android': () =>
        json(android({ app: '', apps, other_build: { id: 'b4', app: 'partner', kind: 'apk', status: 'building' } })),
    });
    render(<AdminAndroid projectId="p1" />);
    const c = await card();
    expect(await c.findByRole('status')).toHaveTextContent(
      'Building the Android app of Partner app first: this one can be built once that’s done.',
    );
    expect(c.getByRole('button', { name: 'Build APK' })).toBeDisabled();
    expect(c.getByRole('button', { name: 'Build AAB' })).toBeDisabled();
  });
});
