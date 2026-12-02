import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { STEPS, USER, atPhoneWidth, build, json, mockFetch, project, renderApp, spec } from '../../test/helpers.jsx';
import QRCode, { makeQR, qrPath } from '../../components/QRCode.jsx';
import { adminOf, projectApps, shareText, specSaysNoAdmin, whatsAppShareURL } from './apps.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

const OWN = 'https://web-rosies-bakery.prod-802407c6.inframan.live';
const PARTNER = 'https://partner-rosies-bakery.prod-802407c6.inframan.live';
const APPS = [
  { name: 'partner', title: 'Partner app', for: 'Shopkeepers list their stock and prices.', url: PARTNER },
  { name: 'rider', title: 'Rider app', for: 'Riders take the deliveries.', url: '' },
];
const ADMIN_SPEC = '# Cake orders\n\n## Users\n- **Staff**: mark orders ready\n\n## Admin\nAccess: PIN\nPIN: 482913\n- See new orders\n\n## Look and feel\n- Mood: warm';

/** GET /api/projects/{id}/android's answer for one of the project's apps. */
function android(app, overrides = {}) {
  const partner = app === 'partner';
  const host = (partner ? PARTNER : OWN).replace('https://', '');
  return {
    android: {
      app,
      apps: [
        { name: '', title: "Rosie's Bakery", url: OWN },
        { name: 'partner', title: 'Partner app', url: PARTNER },
        { name: 'rider', title: 'Rider app', url: '' },
      ],
      available: true,
      reason: '',
      package_id: partner ? 'live.inframan.rosiesbakery.partner' : 'live.inframan.rosiesbakery',
      app_name: partner ? "Rosie's Bakery Partner app" : "Rosie's Bakery",
      launcher_name: partner ? 'Partner app' : "Rosie's",
      version_code: 1,
      version_name: '1.0.0',
      host,
      locked: false,
      upload_sha256: '',
      play_sha256: '',
      asset_links: { state: 'none', url: `https://${host}/.well-known/assetlinks.json` },
      builds: [],
      ...overrides,
    },
  };
}

const READY = {
  id: 'ab1',
  app: '',
  kind: 'apk',
  status: 'ready',
  version_code: 1,
  version_name: '1.0.0',
  filename: 'rosies-bakery-1.0.0.apk',
  size: 2200000,
  created_at: new Date().toISOString(),
  finished_at: new Date().toISOString(),
  expires_at: new Date(Date.now() + 3600 * 1000).toISOString(),
  download_url: '/api/projects/p1/android/builds/ab1/file',
};

function live(overrides = {}) {
  return project({ status: 'live', live_url: `${OWN}/`, backend: 'engine', apps: APPS, ...overrides });
}

function routes(body, extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': json(body),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    'GET /api/projects/p1/android': json(android('', { locked: true, builds: [READY] })),
    'GET /api/projects/p1/android?app=partner': json(android('partner')),
    ...extra,
  };
}

const liveBody = (p = live(), s = spec({ status: 'accepted', steps: STEPS, markdown: ADMIN_SPEC })) => ({
  project: p,
  spec: s,
  builds: [build({ status: 'succeeded', stage: 'done' })],
});

const home = () => screen.findByRole('region', { name: 'Home' });
const at = () => screen.getByTestId('location').textContent;
const shareOf = (link) => new URL(link.getAttribute('href')).searchParams.get('text');

describe('what the page knows of a project’s apps', () => {
  it('every app alike, the one at the project’s own address first, by the project’s name', () => {
    expect(projectApps(live())).toEqual([
      { name: '', title: "Rosie's Bakery", for: '', url: `${OWN}/` },
      { name: 'partner', title: 'Partner app', for: 'Shopkeepers list their stock and prices.', url: `${PARTNER}/` },
      { name: 'rider', title: 'Rider app', for: 'Riders take the deliveries.', url: '' },
    ]);
    expect(projectApps(project({ live_url: '' }))).toEqual([{ name: '', title: "Rosie's Bakery", for: '', url: '' }]);
    // Only http(s) addresses are links.
    expect(projectApps(live({ apps: [{ name: 'x', title: 'X', url: 'javascript:alert(1)' }] }))[1].url).toBe('');
    expect(projectApps(null)).toEqual([]);
  });

  it('the admin is where the app has a server and its plan gives it one', () => {
    expect(adminOf(live(), spec({ markdown: ADMIN_SPEC }))).toEqual({ url: `${OWN}/admin`, app: '' });
    expect(adminOf(live({ backend: 'go' }), spec({ markdown: ADMIN_SPEC }))?.url).toBe(`${OWN}/admin`);
    expect(adminOf(live({ backend: 'go' }), null)?.url).toBe(`${OWN}/admin`);
    // A landing page, with no server, has none; nor an app whose plan says None.
    expect(adminOf(live({ backend: undefined }), spec())).toBeNull();
    expect(adminOf(live({ backend: 'go' }), spec({ markdown: '# Page\n\n## Admin\nNone.\n\n## Look and feel\n- Mood: calm' }))).toBeNull();
    expect(adminOf(live({ live_url: '' }), spec())).toBeNull();
  });

  it('reads a plan’s Admin section', () => {
    expect(specSaysNoAdmin('## Admin\nNone.')).toBe(true);
    expect(specSaysNoAdmin('# X\n\n## Admin\n\nnone\n\n## Sample content\n- A')).toBe(true);
    expect(specSaysNoAdmin(ADMIN_SPEC)).toBe(false);
    expect(specSaysNoAdmin('# X\n\n### Admin notes\nNone.')).toBe(false);
    expect(specSaysNoAdmin(undefined)).toBe(false);
  });

  it('shares an app by its title, of the project, and its address on a line of its own', () => {
    const [own, partner] = projectApps(live());
    expect(shareText(own, "Rosie's Bakery")).toBe(`Rosie's Bakery\n${OWN}/`);
    expect(shareText(partner, "Rosie's Bakery")).toBe(`Partner app of Rosie's Bakery\n${PARTNER}/`);
    expect(whatsAppShareURL('A & B\nhttps://x.example/?a=1')).toBe('https://wa.me/?text=A%20%26%20B%0Ahttps%3A%2F%2Fx.example%2F%3Fa%3D1');
  });
});

describe('a QR code', () => {
  it('is drawn row by row, each run of dark modules one rectangle', () => {
    expect(qrPath([[true, true, false], [false, true, false], [false, false, false]])).toEqual({
      size: 3,
      d: 'M0 0h2v1h-2zM1 1h1v1h-1z',
    });
  });

  it('holds its address with the quiet zone around it, made once', async () => {
    const qr = await makeQR(`${OWN}/`);
    // A code is 21 modules or more, four of quiet zone on each side.
    expect(qr.size).toBeGreaterThanOrEqual(29);
    expect(qr.d).toMatch(/^M4 4h7v1h-7z/);
    expect(await makeQR(`${OWN}/`)).toBe(qr);
  });

  it('is an image named for what it opens', async () => {
    render(<QRCode value={`${PARTNER}/`} size={120} label="QR code of Partner app" />);
    const img = await screen.findByRole('img', { name: 'QR code of Partner app' });
    expect(img).toHaveAttribute('width', '120');
    expect(img.querySelector('path').getAttribute('d')).toMatch(/^M4 4h7v1h-7z/);
  });
});

describe('the home screen of a project of several apps', () => {
  it('lists every app alike, each with its address to open, copy, share and scan, and the admin under them', async () => {
    mockFetch(routes(liveBody()));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const h = within(await home());
    expect(await h.findByRole('heading', { name: 'Your apps are live' })).toBeInTheDocument();
    const list = within(h.getByRole('list', { name: 'Your apps' }));
    const rows = list.getAllByRole('listitem');
    expect(rows.map((r) => r.querySelector('.live-app-title').textContent)).toEqual(["Rosie's Bakery", 'Partner app', 'Rider app']);

    // Each live app as every other: its address, Open, Copy, WhatsApp and its QR code.
    for (const [row, title, url, text] of [
      [rows[0], "Rosie's Bakery", OWN, `Rosie's Bakery\n${OWN}/`],
      [rows[1], 'Partner app', PARTNER, `Partner app of Rosie's Bakery\n${PARTNER}/`],
    ]) {
      const r = within(row);
      expect(r.getByText(url.replace('https://', ''))).toBeInTheDocument();
      const open = r.getByRole('link', { name: `Open ${title}` });
      expect(open).toHaveAttribute('href', `${url}/`);
      expect(open).toHaveAttribute('target', '_blank');
      const share = r.getByRole('link', { name: `Share ${title} on WhatsApp` });
      expect(share.getAttribute('href')).toMatch(/^https:\/\/wa\.me\/\?text=/);
      expect(shareOf(share)).toBe(text);
      expect(r.getByRole('button', { name: `Copy the link of ${title}` })).toBeInTheDocument();
      expect(r.getByRole('button', { name: `Show the QR code of ${title}` })).toBeInTheDocument();
    }
    expect(within(rows[1]).getByText('Shopkeepers list their stock and prices.')).toBeInTheDocument();
    // One not live yet says when it goes live, and has nothing to open.
    expect(within(rows[2]).getByText('goes live with the next release')).toBeInTheDocument();
    expect(within(rows[2]).queryByRole('link')).not.toBeInTheDocument();

    // The admin's address, to open, copy and scan.
    const admin = within(h.getByText('Admin').closest('.live-admin'));
    expect(admin.getByText(`${OWN.replace('https://', '')}/admin`)).toBeInTheDocument();
    expect(admin.getByRole('link', { name: 'Open the admin' })).toHaveAttribute('href', `${OWN}/admin`);
    expect(admin.getByRole('button', { name: 'Copy the link of the admin' })).toBeInTheDocument();
    expect(admin.queryByRole('link', { name: /WhatsApp/ })).not.toBeInTheDocument();

    // Copy copies the address.
    await user.click(within(rows[1]).getByRole('button', { name: 'Copy the link of Partner app' }));
    expect(await navigator.clipboard.readText()).toBe(`${PARTNER}/`);
    expect(within(rows[1]).getByRole('button', { name: 'Copied' })).toBeInTheDocument();

    // Its QR code, large, to scan from another phone.
    await user.click(within(rows[1]).getByRole('button', { name: 'Show the QR code of Partner app' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Scan to open Partner app' }));
    expect(await dialog.findByRole('img', { name: 'QR code of Partner app' })).toBeInTheDocument();
    expect(dialog.getByText(PARTNER.replace('https://', ''))).toBeInTheDocument();
    await user.click(dialog.getByRole('button', { name: 'Done' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    // No app is the main one.
    expect(document.body).not.toHaveTextContent(/main app/i);
    // And the Apps section is a link away.
    expect(h.getByRole('link', { name: /Each app’s Android app, and more/ })).toHaveAttribute('href', '/projects/p1/apps');
  });

  it('the side bar opens each live app alike', async () => {
    mockFetch(routes(liveBody()));
    renderApp('/projects/p1');
    await home();
    const nav = within(screen.getByRole('navigation', { name: 'Your project' }));
    expect(nav.getByRole('link', { name: "Open Rosie's Bakery" })).toHaveAttribute('href', `${OWN}/`);
    expect(nav.getByRole('link', { name: 'Open Partner app' })).toHaveAttribute('href', `${PARTNER}/`);
    expect(nav.queryByRole('link', { name: 'Open Rider app' })).not.toBeInTheDocument();
    expect(nav.getByRole('link', { name: 'Apps' })).toHaveAttribute('href', '/projects/p1/apps');
  });

  it('while a change is built, each live app is a line of its own', async () => {
    const b = build({ id: 'b2', kind: 'change', status: 'running', stage: 'run' });
    mockFetch(
      routes(
        { project: live({ status: 'changing' }), spec: spec({ status: 'accepted', steps: STEPS }), build: b, builds: [b] },
        { 'GET /api/projects/p1/builds/b2/events': json({ build: b, events: [] }) },
      ),
    );
    renderApp('/projects/p1');
    const h = within(await home());
    expect(await h.findByRole('link', { name: "Open Rosie's Bakery" })).toHaveAttribute('href', `${OWN}/`);
    expect(h.getByRole('link', { name: 'Open Partner app' })).toHaveAttribute('href', `${PARTNER}/`);
    expect(h.queryByRole('link', { name: 'Open Rider app' })).not.toBeInTheDocument();
  });

  it('on a phone, the same apps, their buttons by their icons', async () => {
    atPhoneWidth(390);
    mockFetch(routes(liveBody()));
    renderApp('/projects/p1');
    const h = within(await home());
    const list = within(await h.findByRole('list', { name: 'Your apps' }));
    expect(list.getAllByRole('listitem')).toHaveLength(3);
    expect(list.getByRole('link', { name: 'Share Partner app on WhatsApp' })).toBeInTheDocument();
    expect(within(h.getByRole('region', { name: 'Your app' })).getAllByRole('link')[0]).toHaveTextContent('Apps');
  });
});

describe('the home screen of a project of one app', () => {
  it('its address, Open your app, Copy, WhatsApp and its QR code, and the admin', async () => {
    mockFetch(routes(liveBody(live({ apps: [] }))));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const h = within(await home());
    expect(await h.findByRole('heading', { name: 'Your app is live' })).toBeInTheDocument();
    expect(h.queryByRole('list', { name: 'Your apps' })).not.toBeInTheDocument();
    expect(h.getByRole('link', { name: 'Open your app' })).toHaveAttribute('href', `${OWN}/`);
    expect(shareOf(h.getByRole('link', { name: 'Share your app on WhatsApp' }))).toBe(`Rosie's Bakery\n${OWN}/`);
    expect(h.getByRole('link', { name: 'Open the admin' })).toHaveAttribute('href', `${OWN}/admin`);
    await user.click(h.getByRole('button', { name: 'Show the QR code of your app' }));
    expect(await screen.findByRole('img', { name: 'QR code of your app' })).toBeInTheDocument();
    expect(h.getByRole('link', { name: /Its Android app, and more/ })).toHaveAttribute('href', '/projects/p1/apps');
  });

  it('a landing page, with no server, has no admin', async () => {
    mockFetch(routes(liveBody(live({ apps: [], backend: undefined }))));
    renderApp('/projects/p1');
    const h = within(await home());
    expect(await h.findByRole('link', { name: 'Open your app' })).toBeInTheDocument();
    expect(h.queryByRole('link', { name: 'Open the admin' })).not.toBeInTheDocument();
  });
});

describe('the Apps section', () => {
  const appCard = async (title) => within(await screen.findByRole('region', { name: title }));

  it('a card for every app, in the project’s order, each with its web app, QR code, share and Android app', async () => {
    const { calls } = mockFetch(routes(liveBody()));
    renderApp('/projects/p1/apps');
    expect(await screen.findByRole('heading', { name: 'Apps' })).toBeInTheDocument();
    const cards = [...document.querySelectorAll('.app-card')].map((c) => c.querySelector('.app-card-title').textContent);
    expect(cards).toEqual(["Rosie's Bakery", 'Partner app', 'Rider app']);

    for (const [title, url] of [
      ["Rosie's Bakery", OWN],
      ['Partner app', PARTNER],
    ]) {
      const card = await appCard(title);
      expect(card.getByText('Live')).toBeInTheDocument();
      const web = within(card.getByRole('region', { name: 'Web app' }));
      expect(web.getByRole('link', { name: url.replace('https://', '') })).toHaveAttribute('href', `${url}/`);
      expect(web.getByRole('link', { name: `Open ${title}` })).toHaveAttribute('href', `${url}/`);
      expect(shareOf(web.getByRole('link', { name: `Share ${title} on WhatsApp` }))).toContain(`${url}/`);
      expect(web.getByRole('button', { name: `Copy the link of ${title}` })).toBeInTheDocument();
      expect(await web.findByRole('img', { name: `QR code of ${title}` })).toBeInTheDocument();
      expect(card.getByRole('region', { name: 'Android app' })).toBeInTheDocument();
    }

    // Each app's Android app, its own: one with its APK ready to download, one not built yet.
    const own = within((await appCard("Rosie's Bakery")).getByRole('region', { name: 'Android app' }));
    expect(await own.findByRole('link', { name: 'Download APK 1.0.0' })).toHaveAttribute('href', '/api/projects/p1/android/builds/ab1/file');
    const partner = within((await appCard('Partner app')).getByRole('region', { name: 'Android app' }));
    expect(await partner.findByRole('button', { name: 'Build to try (APK)' })).toBeEnabled();
    expect(partner.queryByRole('link', { name: /Download/ })).not.toBeInTheDocument();
    expect(partner.getByText('live.inframan.rosiesbakery.partner')).toBeInTheDocument();

    // One not live yet says what comes here, and its Android app is not asked for.
    const rider = await appCard('Rider app');
    expect(rider.getByText('Riders take the deliveries.')).toBeInTheDocument();
    expect(rider.getByText('Not live yet')).toBeInTheDocument();
    expect(rider.getByText(/Rider app goes live with your project’s next release/)).toBeInTheDocument();
    expect(rider.queryByRole('img')).not.toBeInTheDocument();
    expect(calls.some((c) => c.url.includes('app=rider'))).toBe(false);

    expect(document.body).not.toHaveTextContent(/main app/i);
  });

  it('the admin is in the card of the app that serves it, with its address and QR code, and in no other', async () => {
    mockFetch(routes(liveBody()));
    renderApp('/projects/p1/apps');
    const own = await appCard("Rosie's Bakery");
    const admin = within(own.getByRole('region', { name: 'Admin' }));
    expect(admin.getByText(/Where you and your staff manage everything your apps keep/)).toBeInTheDocument();
    expect(admin.getByRole('link', { name: 'Open the admin' })).toHaveAttribute('href', `${OWN}/admin`);
    expect(admin.getByRole('button', { name: 'Copy the link of the admin' })).toBeInTheDocument();
    expect(await admin.findByRole('img', { name: 'QR code of the admin' })).toBeInTheDocument();
    expect((await appCard('Partner app')).queryByRole('region', { name: 'Admin' })).not.toBeInTheDocument();
    expect((await appCard('Rider app')).queryByRole('region', { name: 'Admin' })).not.toBeInTheDocument();
  });

  it('a project whose plan has no admin shows none', async () => {
    mockFetch(routes(liveBody(live({ backend: 'go' }), spec({ status: 'accepted', markdown: '# X\n\n## Admin\nNone.\n' }))));
    renderApp('/projects/p1/apps');
    const own = await appCard("Rosie's Bakery");
    await own.findByRole('region', { name: 'Web app' });
    expect(own.queryByRole('region', { name: 'Admin' })).not.toBeInTheDocument();
  });

  it('a project of one app: its card alone', async () => {
    mockFetch(routes(liveBody(live({ apps: [] }))));
    renderApp('/projects/p1/apps');
    const own = await appCard("Rosie's Bakery");
    expect(own.getByRole('region', { name: 'Web app' })).toBeInTheDocument();
    expect(own.getByRole('region', { name: 'Android app' })).toBeInTheDocument();
    expect(document.querySelectorAll('.app-card')).toHaveLength(1);
  });

  it('before the app is live: says what comes here, with no tile and nothing asked of the api', async () => {
    const { calls } = mockFetch(
      routes({ project: project({ status: 'building', backend: 'engine', apps: APPS }), spec: spec({ status: 'accepted' }), builds: [] }),
    );
    renderApp('/projects/p1/apps');
    expect(await screen.findByRole('heading', { name: 'Your apps appear here once they’re live' })).toBeInTheDocument();
    expect(screen.getByText(/its link to share on WhatsApp, its QR code to scan, its Android app, and the admin/)).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Apps' })).not.toBeInTheDocument();
    expect(document.querySelector('.app-card')).toBeNull();
    expect(calls.some((c) => c.url.includes('/android'))).toBe(false);
  });

  it('the Android app’s old address opens the Apps section', async () => {
    mockFetch(routes(liveBody()));
    renderApp('/projects/p1/android');
    await waitFor(() => expect(at()).toBe('/projects/p1/apps'));
    expect(await screen.findByRole('heading', { name: 'Apps' })).toBeInTheDocument();
    expect(await screen.findByRole('region', { name: 'Partner app' })).toBeInTheDocument();
  });
});
