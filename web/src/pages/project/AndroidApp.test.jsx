import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { GO_LIVE, USER, accountBody, json, mockFetch, project, renderApp } from '../../test/helpers.jsx';
import { formatPlayKey, packageProblem, playKeyProblem } from './AndroidApp.jsx';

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
    renderApp('/projects/p1');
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
    renderApp('/projects/p1');
    const c = await card();
    const alert = await c.findByRole('alert');
    expect(alert).toHaveTextContent("Your Android app didn't load.");
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await c.findByRole('button', { name: 'Download to try (APK)' })).toBeInTheDocument();
    expect(c.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('on a plan without it, says what Go Live adds, with the plans', async () => {
    mockFetch(routes({ 'GET /api/projects/p1/android': json({ android: { available: false, reason: 'plan' } }) }));
    renderApp('/projects/p1');
    const c = await card();
    expect(c.getByText(/Go Live adds an Android app of this app/)).toBeInTheDocument();
    expect(c.getByRole('link', { name: 'See the plans' })).toHaveAttribute('href', '/pricing');
    expect(c.queryByRole('button', { name: /Download/ })).not.toBeInTheDocument();
  });

  it('where Android apps are not set up, says so quietly', async () => {
    mockFetch(routes({ 'GET /api/projects/p1/android': json({ android: { available: false, reason: 'not_set_up' } }) }));
    renderApp('/projects/p1');
    const c = await card();
    expect(c.getByText('Android apps aren’t set up on this RAK yet.')).toBeInTheDocument();
    expect(c.queryByRole('button')).not.toBeInTheDocument();
    expect(c.queryByRole('link')).not.toBeInTheDocument();
  });

  it('shows nothing before the project is live', async () => {
    const { calls } = mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'chatting' }), builds: [] }) }));
    renderApp('/projects/p1');
    await screen.findByRole('complementary', { name: 'Your app' });
    expect(screen.queryByRole('region', { name: 'Android app' })).not.toBeInTheDocument();
    expect(calls.some((c) => c.url.includes('/android'))).toBe(false);
  });

  it('shows nothing where the api says the app is not live', async () => {
    const { calls } = mockFetch(routes({ 'GET /api/projects/p1/android': json({ android: { available: false, reason: 'not_live' } }) }));
    renderApp('/projects/p1');
    await waitFor(() => expect(calls.some((c) => c.url === '/api/projects/p1/android')).toBe(true));
    await screen.findByRole('heading', { name: 'Your app is live' });
    expect(screen.queryByRole('region', { name: 'Android app' })).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Loading your Android app' })).not.toBeInTheDocument();
  });

  it('shows the name, package, version and downloads of an app not downloaded yet', async () => {
    mockFetch(routes());
    renderApp('/projects/p1');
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
    expect(c.getByRole('button', { name: 'Download to try (APK)' })).toBeEnabled();
    expect(c.getByRole('button', { name: 'Download for Google Play (AAB)' })).toBeEnabled();
    expect(c.getByText(/The first one fixes the package name above for good/)).toBeInTheDocument();
    expect(c.getByLabelText('SHA-256 of the app signing key')).toHaveValue('');
    expect(c.getByText(/Setup → App signing/)).toBeInTheDocument();
    expect(c.getByText('Not published')).toBeInTheDocument();
    expect(c.getByText('RAK publishes it with your first download.')).toBeInTheDocument();
  });

  it('once downloaded, the package name is fixed, and says why', async () => {
    mockFetch(
      routes({
        'GET /api/projects/p1/android': json(
          android({ locked: true, upload_sha256: UPLOAD, asset_links: { state: 'live' } }),
        ),
      }),
    );
    renderApp('/projects/p1');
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
    renderApp('/projects/p1');
    const c = await card();
    const pkg = await c.findByLabelText('Package name');
    const save = within(pkg.closest('form')).getByRole('button', { name: 'Save' });
    expect(save).toBeDisabled();

    await user.clear(pkg);
    await user.type(pkg, 'in.rosies.bakery');
    expect(save).toBeEnabled();
    expect(c.getByRole('button', { name: 'Download to try (APK)' })).toBeDisabled();
    expect(c.getByText('Save the package name, or put it back, to download.')).toBeInTheDocument();

    await user.click(save);
    const put = await waitFor(() => {
      const found = calls.find((x) => x.method === 'PUT');
      expect(found).toBeTruthy();
      return found;
    });
    expect(put.url).toBe('/api/projects/p1/android');
    expect(put.body).toEqual({ package_id: 'in.rosies.bakery' });
    expect(put.headers.get('X-RAK')).toBe('1');
    await waitFor(() => expect(c.getByRole('button', { name: 'Download to try (APK)' })).toBeEnabled());
    expect(pkg).toHaveValue('in.rosies.bakery');
    expect(save).toBeDisabled();
    expect(c.queryByText(/Save the package name, or put it back/)).not.toBeInTheDocument();
  });

  it('says what is wrong with a package name before it is sent', async () => {
    const { calls } = mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1');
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
    renderApp('/projects/p1');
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

  it('a download builds the file, and saves it with its own name', async () => {
    const wait = held();
    let gets = 0;
    const { calls } = mockFetch(
      routes({
        'GET /api/projects/p1/android': () => json(android(gets++ === 0 ? {} : { locked: true, upload_sha256: UPLOAD, asset_links: { state: 'committed' } })),
        'POST /api/projects/p1/android/build': wait.handler,
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const c = await card();
    const apk = await c.findByRole('button', { name: 'Download to try (APK)' });
    await user.click(apk);

    expect(await c.findByRole('status')).toHaveTextContent('Building your Android app… (about a minute)');
    expect(apk).toHaveAttribute('aria-busy', 'true');
    expect(c.getByRole('button', { name: 'Download for Google Play (AAB)' })).toBeDisabled();
    expect(c.getByRole('button', { name: 'New version' })).toBeDisabled();
    const post = calls.find((x) => x.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/android/build');
    expect(post.body).toEqual({ kind: 'apk' });
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(post.init.credentials).toBe('same-origin');

    wait.release(
      new Response('PK\u0003\u0004 an apk', {
        status: 200,
        headers: {
          'Content-Type': 'application/vnd.android.package-archive',
          'Content-Disposition': 'attachment; filename="rosies-bakery-1.0.0.apk"',
          'X-Upload-SHA256': UPLOAD,
        },
      }),
    );

    await waitFor(() => expect(c.getByRole('status')).toHaveTextContent('Downloaded rosies-bakery-1.0.0.apk.'));
    expect(clicked).toEqual([{ href: 'blob:http://localhost/file-1', download: 'rosies-bakery-1.0.0.apk', inPage: true }]);
    expect(blobs).toHaveLength(1);
    expect(await blobs[0].text()).toBe('PK\u0003\u0004 an apk');
    expect(document.querySelector('a[download]')).toBeNull();
    // The download fixed the package name: the card reads the app again.
    expect(await c.findByText('live.inframan.rosiesbakery')).toBeInTheDocument();
    expect(c.queryByRole('textbox', { name: 'Package name' })).not.toBeInTheDocument();
    expect(c.getByText('Being published')).toBeInTheDocument();
    expect(c.getByText('Being published with your app’s next release.')).toBeInTheDocument();
    expect(apk).toBeEnabled();
  });

  it('the AAB is saved with the name the api gives, else the slug and version', async () => {
    let n = 0;
    const { calls } = mockFetch(
      routes({
        'POST /api/projects/p1/android/build': () =>
          new Response('aab', {
            status: 200,
            headers:
              n++ === 0
                ? { 'Content-Type': 'application/octet-stream', 'Content-Disposition': "attachment; filename*=UTF-8''rosies-bakery-1.0.0.aab" }
                : { 'Content-Type': 'application/octet-stream' },
          }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const c = await card();
    const aab = await c.findByRole('button', { name: 'Download for Google Play (AAB)' });
    await user.click(aab);
    await waitFor(() => expect(clicked).toHaveLength(1));
    expect(clicked[0].download).toBe('rosies-bakery-1.0.0.aab');
    expect(calls.find((x) => x.method === 'POST').body).toEqual({ kind: 'aab' });
    await waitFor(() => expect(aab).toBeEnabled());
    await user.click(aab);
    await waitFor(() => expect(clicked).toHaveLength(2));
    expect(clicked[1].download).toBe('rosies-bakery-1.0.0.aab');
  });

  it('a refused download is said in place, with the plans for a plan without it', async () => {
    let n = 0;
    mockFetch(
      routes({
        'POST /api/projects/p1/android/build': () =>
          n++ === 0
            ? json({ error: { code: 'build_failed', message: 'The Android app could not be built. Try again in a few minutes.' } }, { status: 502 })
            : json({ error: { code: 'plan', message: 'Android apps come with Go Live and Pro.' }, plan: 'go_live' }, { status: 402 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const c = await card();
    await user.click(await c.findByRole('button', { name: 'Download to try (APK)' }));
    const alert = await c.findByRole('alert');
    expect(alert).toHaveTextContent("That download didn't work.");
    expect(alert).toHaveTextContent('The Android app could not be built. Try again in a few minutes.');
    expect(clicked).toEqual([]);
    expect(c.queryByRole('status')).not.toBeInTheDocument();

    await user.click(c.getByRole('button', { name: 'Download for Google Play (AAB)' }));
    await waitFor(() => expect(c.getByRole('alert')).toHaveTextContent('Android apps come with Go Live and Pro.'));
    expect(within(c.getByRole('alert')).getByRole('link', { name: 'See the plans' })).toHaveAttribute('href', '/pricing');
    // The package is not fixed by a download that did not happen.
    expect(c.getByLabelText('Package name')).toBeInTheDocument();
  });

  it('New version raises the version', async () => {
    const { calls } = mockFetch(
      routes({ 'POST /api/projects/p1/android/version': json(android({ version_code: 2, version_name: '1.0.1' })) }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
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

  it('checks the Play app signing key, and saves it as Play Console writes it', async () => {
    const { calls } = mockFetch(
      routes({
        'GET /api/projects/p1/android': json(android({ locked: true, upload_sha256: UPLOAD, asset_links: { state: 'live' } })),
        'PUT /api/projects/p1/android': (call) => json(android({ locked: true, upload_sha256: UPLOAD, play_sha256: call.body.play_sha256, asset_links: { state: 'committed' } })),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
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
    renderApp('/projects/p1');
    const c = await card();
    const key = await c.findByLabelText('SHA-256 of the app signing key');
    await user.type(key, PLAY);
    await user.click(within(key.closest('form')).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(key).toHaveAccessibleDescription('That is not a SHA-256 RAK can read.'));
  });

  it('says how to publish on Google Play, and how to try it on a phone', async () => {
    mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1');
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
