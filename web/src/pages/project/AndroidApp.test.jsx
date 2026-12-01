import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { GO_LIVE, USER, accountBody, json, mockFetch, project, renderApp } from '../../test/helpers.jsx';
import { BUILD_POLL_MS, formatPlayKey, keptWords, packageProblem, playKeyProblem, sizeWords } from './AndroidApp.jsx';

const LIVE = project({ status: 'live', live_url: 'https://web-rosies-bakery.example.live' });
const HOST = 'web-rosies-bakery.example.live';
const UPLOAD = 'AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99';
const PLAY_HEX = '1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f809';
const PLAY = formatPlayKey(PLAY_HEX);

/** GET /api/projects/{id}/android's answer, as the api writes it. */
function android(overrides = {}) {
  const { asset_links: links, ...rest } = overrides;
  return {
    android: {
      available: true,
      reason: '',
      package_id: 'live.inframan.rosiesbakery',
      app_name: "Rosie's Bakery · Sidhpura",
      launcher_name: "Rosie's Bakery",
      version_code: 1,
      version_name: '1.0.0',
      host: HOST,
      locked: false,
      upload_sha256: '',
      play_sha256: '',
      asset_links: { state: 'none', url: `https://${HOST}/.well-known/assetlinks.json`, ...links },
      ...rest,
    },
  };
}

function routes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/account': json(accountBody({ plan: GO_LIVE })),
    'GET /api/projects/p1': json({ project: LIVE, builds: [] }),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    'GET /api/projects/p1/android': json(android()),
    ...extra,
  };
}

/** A request the test answers when it says. */
function held() {
  let release;
  const promise = new Promise((resolve) => {
    release = resolve;
  });
  return { handler: () => promise, release: (res) => release(res) };
}

const card = async () => within(await screen.findByRole('region', { name: 'Android app' }));

let originalCreate;
let originalRevoke;
let clicked;
const blobs = [];

beforeEach(() => {
  clicked = [];
  blobs.length = 0;
  originalCreate = URL.createObjectURL;
  originalRevoke = URL.revokeObjectURL;
  Object.defineProperty(URL, 'createObjectURL', {
    configurable: true,
    writable: true,
    value: vi.fn((blob) => {
      blobs.push(blob);
      return `blob:http://localhost/file-${blobs.length}`;
    }),
  });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, writable: true, value: vi.fn() });
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click() {
    clicked.push({ href: this.href, download: this.download, inPage: document.body.contains(this) });
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  Object.defineProperty(URL, 'createObjectURL', { configurable: true, writable: true, value: originalCreate });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, writable: true, value: originalRevoke });
});

describe('what the customer types', () => {
  it('takes a package name as Google Play does', () => {
    expect(packageProblem('live.inframan.rosiesbakery')).toBeNull();
    expect(packageProblem('com.Rosies_Bakery.app2')).toBeNull();
    expect(packageProblem('')).toBe('Give your app a package name.');
    expect(packageProblem('rosiesbakery')).toMatch(/two or more words joined by dots/);
    expect(packageProblem('live.1nframan')).toMatch(/each starting with a letter/);
    expect(packageProblem('live..inframan')).toMatch(/joined by dots/);
    expect(packageProblem('live.inframan.rosies bakery')).toMatch(/joined by dots/);
    expect(packageProblem(`live.${'a'.repeat(150)}`)).toMatch(/too long/);
  });

  it('takes a SHA-256 of 32 bytes, with colons or without, and writes it as Play Console does', () => {
    expect(playKeyProblem(PLAY_HEX)).toBeNull();
    expect(playKeyProblem(PLAY)).toBeNull();
    expect(playKeyProblem(` ${PLAY.toLowerCase()} `)).toBeNull();
    expect(formatPlayKey(PLAY_HEX)).toBe(PLAY);
    expect(PLAY).toMatch(/^([0-9A-F]{2}:){31}[0-9A-F]{2}$/);
    expect(formatPlayKey('AB:CD')).toBe('');
    expect(playKeyProblem('AB:CD:EF')).toMatch(/32 pairs of letters and digits/);
    expect(playKeyProblem(`${PLAY_HEX}00`)).toMatch(/32 pairs/);
    expect(playKeyProblem(PLAY_HEX.replace('1a', 'zz'))).toMatch(/32 pairs/);
    expect(playKeyProblem('a'.repeat(40))).toMatch(/That is the SHA-1/);
    expect(playKeyProblem(UPLOAD.replace(/:/g, ''), { uploadSha256: UPLOAD })).toMatch(/That is your upload key/);
  });
});

describe('the Android app card', () => {
  it('shows a skeleton while it loads', async () => {
    const wait = held();
    mockFetch(routes({ 'GET /api/projects/p1/android': wait.handler }));
    renderApp('/projects/p1/android');
    const loading = await screen.findByRole('region', { name: 'Loading your Android app' });
    expect(loading).toHaveAttribute('aria-busy', 'true');
    wait.release(json(android()));
    expect(await card()).toBeTruthy();
  });

  it('says it did not load, and loads again with Try again', async () => {
    let n = 0;
    mockFetch(
      routes({
        'GET /api/projects/p1/android': () =>
          n++ === 0 ? json({ error: 'RAK ran into a problem.', code: 'internal' }, { status: 500 }) : json(android()),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const alert = await c.findByRole('alert');
    expect(alert).toHaveTextContent("Your Android app didn't load.");
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await c.findByRole('button', { name: 'Build to try (APK)' })).toBeInTheDocument();
    expect(c.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('on a plan without it, says what Go Live adds, with the plans', async () => {
    mockFetch(routes({ 'GET /api/projects/p1/android': json({ android: { available: false, reason: 'plan' } }) }));
    renderApp('/projects/p1/android');
    const c = await card();
    expect(c.getByText(/Go Live adds an Android app of this app/)).toBeInTheDocument();
    expect(c.getByRole('link', { name: 'See the plans' })).toHaveAttribute('href', '/pricing');
    expect(c.queryByRole('button', { name: /Download/ })).not.toBeInTheDocument();
  });

  it('where Android apps are not set up, says so quietly', async () => {
    mockFetch(routes({ 'GET /api/projects/p1/android': json({ android: { available: false, reason: 'not_set_up' } }) }));
    renderApp('/projects/p1/android');
    const c = await card();
    expect(c.getByText('Android apps aren’t set up on this RAK yet.')).toBeInTheDocument();
    expect(c.queryByRole('button')).not.toBeInTheDocument();
    expect(c.queryByRole('link')).not.toBeInTheDocument();
  });

  it('shows nothing before the project is live', async () => {
    const { calls } = mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'chatting' }), builds: [] }) }));
    renderApp('/projects/p1/android');
    expect(await screen.findByRole('heading', { name: 'Here once your app is live' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Android app' })).not.toBeInTheDocument();
    // Nor a way to it: the side bar names no Android app.
    expect(screen.queryByRole('link', { name: 'Android app' })).not.toBeInTheDocument();
    expect(calls.some((c) => c.url.includes('/android'))).toBe(false);
  });

  it('shows nothing where the api says the app is not live', async () => {
    const { calls } = mockFetch(routes({ 'GET /api/projects/p1/android': json({ android: { available: false, reason: 'not_live' } }) }));
    renderApp('/projects/p1/android');
    await waitFor(() => expect(calls.some((c) => c.url === '/api/projects/p1/android')).toBe(true));
    expect(await screen.findByRole('heading', { name: 'No Android app here yet' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Android app' })).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Loading your Android app' })).not.toBeInTheDocument();
  });

  it('shows the name, package, version and downloads of an app not downloaded yet', async () => {
    mockFetch(routes());
    renderApp('/projects/p1/android');
    const c = await card();
    expect(await c.findByText("Rosie's Bakery")).toBeInTheDocument();
    expect(c.getByText('Name under the icon')).toBeInTheDocument();
    expect(c.getByText("Rosie's Bakery · Sidhpura")).toBeInTheDocument();
    const pkg = c.getByLabelText('Package name');
    expect(pkg).toHaveValue('live.inframan.rosiesbakery');
    expect(pkg).toHaveAccessibleDescription(/You can change it until your first download/);
    expect(within(pkg.closest('form')).getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(c.getByRole('heading', { name: 'Version 1.0.0' })).toBeInTheDocument();
    expect(c.getByText(/Google Play counts this one as version code 1/)).toBeInTheDocument();
    expect(c.getByRole('button', { name: 'Build to try (APK)' })).toBeEnabled();
    expect(c.getByRole('button', { name: 'Build for Google Play (AAB)' })).toBeEnabled();
    expect(c.getByText(/The first one fixes the package name above for good/)).toBeInTheDocument();
    expect(c.getByLabelText('SHA-256 of the app signing key')).toHaveValue('');
    expect(c.getByText(/Setup → App signing/)).toBeInTheDocument();
    expect(c.getByText('Not published')).toBeInTheDocument();
    expect(c.getByText('RAK publishes it with your first download.')).toBeInTheDocument();
    // A project of one app picks none.
    expect(c.queryByRole('group', { name: 'Which app' })).not.toBeInTheDocument();
  });

  it('once downloaded, the package name is fixed, and says why', async () => {
    mockFetch(
      routes({
        'GET /api/projects/p1/android': json(
          android({ locked: true, upload_sha256: UPLOAD, asset_links: { state: 'live' } }),
        ),
      }),
    );
    renderApp('/projects/p1/android');
    const c = await card();
    expect(await c.findByText('live.inframan.rosiesbakery')).toBeInTheDocument();
    expect(c.queryByRole('textbox', { name: 'Package name' })).not.toBeInTheDocument();
    expect(c.getByText(/Google Play knows an app by its package name, so this one stays as it is now/)).toBeInTheDocument();
    expect(c.queryByText(/fixes the package name above/)).not.toBeInTheDocument();
    expect(c.getByText('Live')).toBeInTheDocument();
    expect(c.getByRole('link', { name: 'assetlinks.json' })).toHaveAttribute('href', `https://${HOST}/.well-known/assetlinks.json`);
  });

  it('saves the package name, and holds the downloads until it is saved', async () => {
    const { calls } = mockFetch(
      routes({
        'PUT /api/projects/p1/android': (call) => json(android({ package_id: call.body.package_id })),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const pkg = await c.findByLabelText('Package name');
    const save = within(pkg.closest('form')).getByRole('button', { name: 'Save' });
    expect(save).toBeDisabled();

    await user.clear(pkg);
    await user.type(pkg, 'in.rosies.bakery');
    expect(save).toBeEnabled();
    expect(c.getByRole('button', { name: 'Build to try (APK)' })).toBeDisabled();
    expect(c.getByText('Save the package name, or put it back, to build.')).toBeInTheDocument();

    await user.click(save);
    const put = await waitFor(() => {
      const found = calls.find((x) => x.method === 'PUT');
      expect(found).toBeTruthy();
      return found;
    });
    expect(put.url).toBe('/api/projects/p1/android');
    expect(put.body).toEqual({ package_id: 'in.rosies.bakery' });
    expect(put.headers.get('X-RAK')).toBe('1');
    await waitFor(() => expect(c.getByRole('button', { name: 'Build to try (APK)' })).toBeEnabled());
    expect(pkg).toHaveValue('in.rosies.bakery');
    expect(save).toBeDisabled();
    expect(c.queryByText(/Save the package name, or put it back/)).not.toBeInTheDocument();
  });

  it('says what is wrong with a package name before it is sent', async () => {
    const { calls } = mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const pkg = await c.findByLabelText('Package name');
    await user.clear(pkg);
    await user.type(pkg, 'rosies bakery');
    await user.click(within(pkg.closest('form')).getByRole('button', { name: 'Save' }));
    expect(pkg).toHaveAccessibleDescription(/two or more words joined by dots/);
    expect(pkg).toHaveAttribute('aria-invalid', 'true');
    expect(calls.some((x) => x.method === 'PUT')).toBe(false);
  });

  it('a refusal of the package name is said under it, in either shape the api writes', async () => {
    let n = 0;
    mockFetch(
      routes({
        'PUT /api/projects/p1/android': () =>
          n++ === 0
            ? json({ error: { code: 'package_taken', message: 'Another app already has this package name.' } }, { status: 409 })
            : json({ error: 'That package name is one Google Play refuses.', code: 'invalid' }, { status: 400 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const pkg = await c.findByLabelText('Package name');
    const save = within(pkg.closest('form')).getByRole('button', { name: 'Save' });
    await user.clear(pkg);
    await user.type(pkg, 'com.example.taken');
    await user.click(save);
    await waitFor(() => expect(pkg).toHaveAccessibleDescription('Another app already has this package name.'));
    expect(pkg).toHaveValue('com.example.taken');
    await user.click(save);
    await waitFor(() => expect(pkg).toHaveAccessibleDescription('That package name is one Google Play refuses.'));
  });

  it('a build runs on RAK, and its file is saved once it is ready', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const building = { id: 'b1', kind: 'apk', status: 'building', version_code: 1, version_name: '1.0.0', created_at: new Date().toISOString() };
      const ready = {
        ...building,
        status: 'ready',
        filename: 'rosies-bakery-1.0.0.apk',
        size: 2200000,
        finished_at: new Date().toISOString(),
        expires_at: new Date(Date.now() + 24 * 3600 * 1000).toISOString(),
        download_url: '/api/projects/p1/android/builds/b1/file',
      };
      let gets = 0;
      const { calls } = mockFetch(
        routes({
          'GET /api/projects/p1/android': () =>
            json(
              gets++ === 0
                ? android()
                : android({ locked: true, upload_sha256: UPLOAD, asset_links: { state: 'committed' }, builds: [ready] }),
            ),
          'POST /api/projects/p1/android/builds': () =>
            json({ android: android({ builds: [building] }).android, build: building, started: true }, { status: 202 }),
        }),
      );
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      renderApp('/projects/p1/android');
      const c = await card();
      const apk = await c.findByRole('button', { name: 'Build to try (APK)' });
      await user.click(apk);

      // It builds on RAK: the page may go.
      expect(await c.findByRole('status')).toHaveTextContent(
        'Building your APK… (about a minute) You can leave this page: it’ll be here to download when you come back.',
      );
      expect(apk).toHaveAttribute('aria-busy', 'true');
      expect(c.getByRole('button', { name: 'Build for Google Play (AAB)' })).toBeDisabled();
      expect(c.getByRole('button', { name: 'New version' })).toBeDisabled();
      const post = calls.find((x) => x.method === 'POST');
      expect(post.url).toBe('/api/projects/p1/android/builds');
      expect(post.body).toEqual({ kind: 'apk' });
      expect(post.headers.get('X-RAK')).toBe('1');

      // The card reads the app again until the build ends, then saves its file.
      await vi.advanceTimersByTimeAsync(BUILD_POLL_MS);
      await waitFor(() => expect(c.getByRole('status')).toHaveTextContent('Downloaded rosies-bakery-1.0.0.apk.'));
      expect(clicked).toEqual([
        { href: expect.stringMatching(/^http:\/\/localhost(:\d+)?\/api\/projects\/p1\/android\/builds\/b1\/file$/), download: 'rosies-bakery-1.0.0.apk', inPage: true },
      ]);
      const files = c.getByRole('list', { name: 'Your builds' });
      const link = within(files).getByRole('link', { name: 'Download APK 1.0.0' });
      expect(link).toHaveAttribute('href', '/api/projects/p1/android/builds/b1/file');
      expect(link).toHaveAttribute('download', 'rosies-bakery-1.0.0.apk');
      expect(files).toHaveTextContent('2.1 MB · kept until tomorrow');
      // The build fixed the package name.
      expect(c.queryByRole('textbox', { name: 'Package name' })).not.toBeInTheDocument();
      expect(c.getByText('Being published')).toBeInTheDocument();
      expect(apk).toBeEnabled();
      // It stops reading once nothing is under way.
      const reads = calls.filter((x) => x.url === '/api/projects/p1/android').length;
      await vi.advanceTimersByTimeAsync(BUILD_POLL_MS * 3);
      expect(calls.filter((x) => x.url === '/api/projects/p1/android')).toHaveLength(reads);
    } finally {
      vi.useRealTimers();
    }
  });

  it('a build under way when the page opens is shown, and its file offered, not saved by itself', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const building = { id: 'b2', kind: 'aab', status: 'building', version_code: 1, version_name: '1.0.0', created_at: new Date().toISOString() };
      let gets = 0;
      mockFetch(
        routes({
          'GET /api/projects/p1/android': () =>
            json(
              android({
                locked: true,
                upload_sha256: UPLOAD,
                builds: [
                  gets++ === 0
                    ? building
                    : {
                        ...building,
                        status: 'ready',
                        filename: 'rosies-bakery-1.0.0.aab',
                        size: 640 * 1024,
                        finished_at: new Date().toISOString(),
                        expires_at: new Date(Date.now() + 3600 * 1000).toISOString(),
                        download_url: '/api/projects/p1/android/builds/b2/file',
                      },
                ],
              }),
            ),
        }),
      );
      renderApp('/projects/p1/android');
      const c = await card();
      expect(await c.findByRole('status')).toHaveTextContent('Building your AAB…');
      expect(c.getByRole('button', { name: 'Build to try (APK)' })).toBeDisabled();
      await vi.advanceTimersByTimeAsync(BUILD_POLL_MS);
      const link = await c.findByRole('link', { name: 'Download AAB 1.0.0' });
      expect(link).toHaveAttribute('href', '/api/projects/p1/android/builds/b2/file');
      expect(c.getByRole('list', { name: 'Your builds' })).toHaveTextContent('640 KB · kept until');
      expect(clicked).toEqual([]);
      expect(c.queryByRole('status')).not.toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('a refused build is said in place, with the plans for a plan without it; a failed one says why', async () => {
    let n = 0;
    mockFetch(
      routes({
        'GET /api/projects/p1/android': json(
          android({
            builds: [
              {
                id: 'b3',
                kind: 'aab',
                status: 'failed',
                version_code: 1,
                version_name: '1.0.0',
                error: 'The Android app could not be built: the icon is not an SVG.',
                created_at: new Date().toISOString(),
                finished_at: new Date().toISOString(),
              },
            ],
          }),
        ),
        'POST /api/projects/p1/android/builds': () =>
          n++ === 0
            ? json({ error: 'Android apps are not set up here yet.', code: 'not_set_up' }, { status: 503 })
            : json({ error: { code: 'plan', message: 'Android apps come with Go Live and Pro.' }, plan: 'go_live' }, { status: 402 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const failed = await c.findByRole('alert');
    expect(failed).toHaveTextContent("Your AAB didn't build.");
    expect(failed).toHaveTextContent('The Android app could not be built: the icon is not an SVG.');

    await user.click(c.getByRole('button', { name: 'Build to try (APK)' }));
    await waitFor(() => expect(c.getAllByRole('alert')).toHaveLength(2));
    expect(c.getAllByRole('alert')[1]).toHaveTextContent("That build didn't start.Android apps are not set up here yet.");
    await user.click(c.getByRole('button', { name: 'Build for Google Play (AAB)' }));
    await waitFor(() => expect(c.getAllByRole('alert')[1]).toHaveTextContent('Android apps come with Go Live and Pro.'));
    expect(within(c.getAllByRole('alert')[1]).getByRole('link', { name: 'See the plans' })).toHaveAttribute('href', '/pricing');
    expect(clicked).toEqual([]);
    // The package is not fixed by a build that did not happen.
    expect(c.getByLabelText('Package name')).toBeInTheDocument();
  });

  it('New version raises the version', async () => {
    const { calls } = mockFetch(
      routes({ 'POST /api/projects/p1/android/version': json(android({ version_code: 2, version_name: '1.0.1' })) }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    expect(c.getByText(/Changes inside your app need no new version/)).toBeInTheDocument();
    await user.click(await c.findByRole('button', { name: 'New version' }));
    expect(await c.findByRole('heading', { name: 'Version 1.0.1' })).toBeInTheDocument();
    expect(c.getByText(/Google Play counts this one as version code 2/)).toBeInTheDocument();
    expect(c.getByText('Now version 1.0.1. Download the AAB again to upload it to Google Play.')).toBeInTheDocument();
    const post = calls.find((x) => x.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/android/version');
    expect(post.headers.get('X-RAK')).toBe('1');
  });

  it('says when the app’s icon changed since its last download, until a new version is made', async () => {
    mockFetch(
      routes({
        'GET /api/projects/p1/android': json(android({ locked: true, icon_changed: true })),
        'POST /api/projects/p1/android/version': json(android({ locked: true, version_code: 2, version_name: '1.0.1', icon_changed: true })),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    expect(await c.findByText(/Your app’s icon has changed since its last download/)).toBeInTheDocument();
    await user.click(c.getByRole('button', { name: 'New version' }));
    expect(await c.findByText('Now version 1.0.1. Download the AAB again to upload it to Google Play.')).toBeInTheDocument();
    expect(c.queryByText(/Your app’s icon has changed/)).not.toBeInTheDocument();
  });

  it('says nothing of the icon while it is the one built', async () => {
    mockFetch(routes());
    renderApp('/projects/p1/android');
    const c = await card();
    expect(await c.findByRole('heading', { name: 'Version 1.0.0' })).toBeInTheDocument();
    expect(c.queryByText(/icon has changed/)).not.toBeInTheDocument();
  });

  it('checks the Play app signing key, and saves it as Play Console writes it', async () => {
    const { calls } = mockFetch(
      routes({
        'GET /api/projects/p1/android': json(android({ locked: true, upload_sha256: UPLOAD, asset_links: { state: 'live' } })),
        'PUT /api/projects/p1/android': (call) => json(android({ locked: true, upload_sha256: UPLOAD, play_sha256: call.body.play_sha256, asset_links: { state: 'committed' } })),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const key = await c.findByLabelText('SHA-256 of the app signing key');
    const save = within(key.closest('form')).getByRole('button', { name: 'Save' });
    expect(save).toBeDisabled();

    await user.type(key, 'AB:CD:EF');
    await user.click(save);
    expect(key).toHaveAccessibleDescription(/32 pairs of letters and digits/);
    expect(key).toHaveAttribute('aria-invalid', 'true');

    await user.clear(key);
    await user.type(key, 'a1'.repeat(20));
    await user.click(save);
    expect(key).toHaveAccessibleDescription(/That is the SHA-1/);

    await user.clear(key);
    await user.type(key, UPLOAD);
    await user.click(save);
    expect(key).toHaveAccessibleDescription(/That is your upload key/);
    expect(calls.some((x) => x.method === 'PUT')).toBe(false);

    await user.clear(key);
    await user.type(key, PLAY_HEX);
    expect(key).not.toHaveAttribute('aria-invalid');
    await user.click(save);
    await waitFor(() => expect(calls.some((x) => x.method === 'PUT')).toBe(true));
    expect(calls.find((x) => x.method === 'PUT').body).toEqual({ play_sha256: PLAY });
    await waitFor(() => expect(key).toHaveValue(PLAY));
    expect(c.getByText('Being published')).toBeInTheDocument();
    expect(save).toBeDisabled();
  });

  it('a refusal of the Play key is said under it', async () => {
    mockFetch(
      routes({
        'PUT /api/projects/p1/android': json(
          { error: { code: 'invalid', message: 'That is not a SHA-256 RAK can read.' } },
          { status: 400 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const key = await c.findByLabelText('SHA-256 of the app signing key');
    await user.type(key, PLAY);
    await user.click(within(key.closest('form')).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(key).toHaveAccessibleDescription('That is not a SHA-256 RAK can read.'));
  });

  it('says how to publish on Google Play, and how to try it on a phone', async () => {
    mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const open = await c.findByRole('button', { name: 'How to publish on Google Play' });
    expect(open).toHaveAttribute('aria-expanded', 'false');
    expect(c.queryByRole('list', { name: 'Publishing on Google Play' })).not.toBeInTheDocument();
    await user.click(open);
    expect(open).toHaveAttribute('aria-expanded', 'true');
    const steps = within(c.getByRole('list', { name: 'Publishing on Google Play' }));
    expect(steps.getByText(/It costs \$25, once/)).toBeInTheDocument();
    expect(steps.getByText(/upload it to a test track/)).toBeInTheDocument();
    expect(steps.getByText(/512 × 512 pixels/)).toBeInTheDocument();
    expect(steps.getByText(/privacy policy page/)).toBeInTheDocument();
    expect(steps.getByText(/at least 12 testers keep the app installed for 14 days/)).toBeInTheDocument();
    expect(steps.getByText(/Send it to Production/)).toBeInTheDocument();
    const phone = within(c.getByRole('list', { name: 'Trying it on a phone' }));
    expect(phone.getByText(/allow installing unknown apps/)).toBeInTheDocument();
  });
});

describe('a project of several apps', () => {
  const PARTNER_HOST = 'partner-rosies-bakery.example.live';
  const APPS = [
    { name: '', title: "Rosie's Bakery", url: `https://${HOST}` },
    { name: 'partner', title: 'Partner app', url: `https://${PARTNER_HOST}` },
    { name: 'staff', title: 'Staff app', url: '' },
  ];
  const main = (overrides = {}) => android({ app: '', apps: APPS, ...overrides });
  const partner = (overrides = {}) =>
    android({
      app: 'partner',
      apps: APPS,
      package_id: 'live.inframan.rosiesbakery.partner',
      app_name: "Rosie's Bakery Partner app",
      launcher_name: 'Partner app',
      host: PARTNER_HOST,
      asset_links: { url: `https://${PARTNER_HOST}/.well-known/assetlinks.json` },
      ...overrides,
    });
  const staff = { android: { app: 'staff', apps: APPS, available: false, reason: 'not_live', builds: [] } };

  it('picks the app whose Android app the card shows, each with its own', async () => {
    const wait = held();
    const { calls } = mockFetch(
      routes({
        'GET /api/projects/p1/android': json(main()),
        'GET /api/projects/p1/android?app=partner': wait.handler,
        'GET /api/projects/p1/android?app=staff': json(staff),
        'POST /api/projects/p1/android/builds?app=partner': () => {
          const building = { id: 'b7', app: 'partner', kind: 'apk', status: 'building', version_code: 1, version_name: '1.0.0', created_at: new Date().toISOString() };
          return json({ android: partner({ builds: [building] }).android, build: building, started: true }, { status: 202 });
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const which = await c.findByRole('group', { name: 'Which app' });
    const mainButton = within(which).getByRole('button', { name: 'Main app' });
    const partnerButton = within(which).getByRole('button', { name: 'Partner app' });
    expect(mainButton).toHaveAttribute('aria-pressed', 'true');
    expect(partnerButton).toHaveAttribute('aria-pressed', 'false');
    expect(within(which).getByRole('button', { name: 'Staff app' })).toBeInTheDocument();
    expect(c.getByLabelText('Package name')).toHaveValue('live.inframan.rosiesbakery');
    expect(c.getByText(/Your app, opened full screen on Android phones/)).toBeInTheDocument();

    // The partner app's is read, the picker staying while it is.
    await user.click(partnerButton);
    expect(partnerButton).toHaveAttribute('aria-pressed', 'true');
    expect(c.getByLabelText('Loading the Android app of Partner app')).toHaveAttribute('aria-busy', 'true');
    expect(c.queryByLabelText('Package name')).not.toBeInTheDocument();
    wait.release(json(partner()));
    expect(await c.findByText(/Partner app as an Android app of its own/)).toBeInTheDocument();
    expect(c.getByLabelText('Package name')).toHaveValue('live.inframan.rosiesbakery.partner');
    expect(c.getByText("Rosie's Bakery Partner app")).toBeInTheDocument();

    // A build of it is the partner app's.
    await user.click(c.getByRole('button', { name: 'Build to try (APK)' }));
    expect(await c.findByRole('status')).toHaveTextContent('Building your APK…');
    const post = calls.find((x) => x.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/android/builds?app=partner');
    expect(post.body).toEqual({ kind: 'apk' });

    // An app not live at its address yet has none yet.
    await user.click(within(which).getByRole('button', { name: 'Staff app' }));
    expect(
      await c.findByText('Staff app gets an Android app of its own once it is live at its address. It goes live with your app’s next release.'),
    ).toBeInTheDocument();
    expect(c.queryByRole('button', { name: /Build/ })).not.toBeInTheDocument();
    expect(within(c.getByRole('group', { name: 'Which app' })).getByRole('button', { name: 'Staff app' })).toHaveAttribute('aria-pressed', 'true');

    // And back.
    await user.click(within(c.getByRole('group', { name: 'Which app' })).getByRole('button', { name: 'Main app' }));
    await waitFor(() => expect(c.getByLabelText('Package name')).toHaveValue('live.inframan.rosiesbakery'));
    expect(calls.filter((x) => x.method === 'GET' && x.url.startsWith('/api/projects/p1/android')).map((x) => x.url)).toEqual([
      '/api/projects/p1/android',
      '/api/projects/p1/android?app=partner',
      '/api/projects/p1/android?app=staff',
      '/api/projects/p1/android',
    ]);
  });

  it('an answer for an app the card has been switched from is not shown', async () => {
    const wait = held();
    mockFetch(
      routes({
        'GET /api/projects/p1/android': json(main()),
        'GET /api/projects/p1/android?app=partner': wait.handler,
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/android');
    const c = await card();
    const which = await c.findByRole('group', { name: 'Which app' });
    await user.click(within(which).getByRole('button', { name: 'Partner app' }));
    await user.click(within(which).getByRole('button', { name: 'Main app' }));
    await waitFor(() => expect(c.getByLabelText('Package name')).toHaveValue('live.inframan.rosiesbakery'));
    wait.release(json(partner()));
    await new Promise((r) => setTimeout(r, 20));
    expect(c.getByLabelText('Package name')).toHaveValue('live.inframan.rosiesbakery');
    expect(within(which).getByRole('button', { name: 'Main app' })).toHaveAttribute('aria-pressed', 'true');
  });

  it('while another app’s Android app builds, this one waits for it', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const other = { id: 'b8', app: 'partner', kind: 'aab', status: 'building', version_code: 1, version_name: '1.0.0', created_at: new Date().toISOString() };
      let gets = 0;
      const { calls } = mockFetch(
        routes({ 'GET /api/projects/p1/android': () => json(gets++ === 0 ? main({ other_build: other }) : main()) }),
      );
      renderApp('/projects/p1/android');
      const c = await card();
      expect(await c.findByRole('status')).toHaveTextContent(
        'RAK is building the Android app of Partner app just now. This one can be built once that’s done.',
      );
      expect(c.getByRole('button', { name: 'Build to try (APK)' })).toBeDisabled();
      expect(c.getByRole('button', { name: 'Build for Google Play (AAB)' })).toBeDisabled();
      expect(c.getByRole('button', { name: 'New version' })).toBeEnabled();
      // It reads the card again until that build ends.
      await vi.advanceTimersByTimeAsync(BUILD_POLL_MS);
      await waitFor(() => expect(c.getByRole('button', { name: 'Build to try (APK)' })).toBeEnabled());
      expect(c.queryByRole('status')).not.toBeInTheDocument();
      const reads = calls.filter((x) => x.url === '/api/projects/p1/android').length;
      await vi.advanceTimersByTimeAsync(BUILD_POLL_MS * 2);
      expect(calls.filter((x) => x.url === '/api/projects/p1/android')).toHaveLength(reads);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('the project’s other apps beside its live address', () => {
  const page = (apps) =>
    routes({ 'GET /api/projects/p1': json({ project: { ...LIVE, apps }, builds: [] }) });

  it('links each live one by its title, and says when one that is not yet goes live', async () => {
    mockFetch(
      page([
        { name: 'partner', title: 'Partner app', for: 'Shopkeepers', url: 'https://partner-rosies-bakery.example.live' },
        { name: 'staff', title: 'Staff app', for: 'Staff', url: '' },
      ]),
    );
    renderApp('/projects/p1');
    const list = within(await screen.findByRole('list', { name: 'Your other apps' }));
    const link = list.getByRole('link', { name: /Partner app/ });
    expect(link).toHaveAttribute('href', 'https://partner-rosies-bakery.example.live/');
    expect(link).toHaveTextContent('partner-rosies-bakery.example.live');
    expect(list.getByText('Staff app')).toBeInTheDocument();
    expect(list.getByText('goes live with the next release')).toBeInTheDocument();
    expect(list.queryByRole('link', { name: /Staff app/ })).not.toBeInTheDocument();
  });

  it('shows nothing for a project of one app', async () => {
    mockFetch(page([]));
    renderApp('/projects/p1');
    await screen.findByRole('heading', { name: 'Your app is live' });
    expect(screen.queryByRole('list', { name: 'Your other apps' })).not.toBeInTheDocument();
  });
});

describe('how a build’s file is said', () => {
  it('says a size as a person reads it', () => {
    expect(sizeWords(0)).toBe('');
    expect(sizeWords(500)).toBe('1 KB');
    expect(sizeWords(640 * 1024)).toBe('640 KB');
    expect(sizeWords(2.2 * 1024 * 1024)).toBe('2.2 MB');
  });

  it('says until when a file is kept', () => {
    const now = new Date(2026, 10, 29, 10, 0);
    expect(keptWords('', now)).toBe('');
    expect(keptWords(new Date(2026, 10, 29, 16, 30).toISOString(), now)).toMatch(/^until \d/);
    expect(keptWords(new Date(2026, 10, 30, 9, 15).toISOString(), now)).toMatch(/^until tomorrow, /);
    expect(keptWords(new Date(2026, 11, 2, 9, 15).toISOString(), now)).toMatch(/^until (?!tomorrow).*2.*, .*9:15/);
  });
});
