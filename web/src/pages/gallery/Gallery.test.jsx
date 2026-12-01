import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  PALETTES,
  PRO,
  USER,
  accountBody,
  choiceReply,
  designCard,
  galleryApp,
  json,
  message,
  mockFetch,
  palettesCard,
  plansBody,
  project,
  renderApp,
  spec,
} from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const signedOut = () => json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 });
const visitor = (extra = {}) => ({
  'GET /api/me': signedOut(),
  'GET /api/auth/config': json({ google: true, dev_login: false }),
  'GET /api/plans': json(plansBody()),
  ...extra,
});
const apps = (from, to) => Array.from({ length: to - from + 1 }, (_, i) => galleryApp(from + i));

describe('Built with RAK, on the landing page', () => {
  it('shows the newest six, each with its design, its line and Open the app, and the way to all of them', async () => {
    const { calls } = mockFetch(visitor({ 'GET /api/showcase?limit=6': json({ apps: apps(1, 6), next: 'c6', total: 9 }) }));
    renderApp('/');
    const band = within(await screen.findByRole('region', { name: 'Built with RAK' }));
    const list = within(await band.findByRole('list', { name: 'The newest apps built with RAK' }));
    const cards = list.getAllByRole('listitem');
    expect(cards).toHaveLength(6);

    const first = within(list.getByRole('listitem', { name: 'App 1' }));
    expect(first.getByText('What app 1 does.')).toBeInTheDocument();
    const open = first.getByRole('link', { name: 'Open the app' });
    expect(open).toHaveAttribute('href', 'https://web-app-1.prod.inframan.live/');
    expect(open).toHaveAttribute('target', '_blank');
    expect(open).toHaveAttribute('rel', 'noopener noreferrer');
    // The design, never the live app: sandboxed with nothing allowed, loaded as it comes near.
    const frame = cards[0].querySelector('iframe');
    expect(frame).toHaveAttribute('src', '/api/showcase/app-1/preview');
    expect(frame).toHaveAttribute('sandbox', '');
    expect(frame).toHaveAttribute('loading', 'lazy');
    expect(frame).toHaveAttribute('referrerpolicy', 'no-referrer');
    expect(frame.getAttribute('src')).not.toContain('inframan.live');

    expect(band.getByRole('link', { name: 'See everything RAK has built' })).toHaveAttribute('href', '/built-with-rak');
    expect(calls.filter((c) => c.url.startsWith('/api/showcase'))).toHaveLength(1);
  });

  it('says the first apps are being built while there are none', async () => {
    mockFetch(visitor({ 'GET /api/showcase?limit=6': json({ apps: [], next: null, total: 0 }) }));
    renderApp('/');
    const band = within(await screen.findByRole('region', { name: 'Built with RAK' }));
    expect(await band.findByRole('heading', { name: 'The first apps are being built' })).toBeInTheDocument();
    expect(band.getByRole('link', { name: 'Build yours' })).toHaveAttribute('href', '/signin?next=%2Fprojects');
    expect(band.queryByRole('link', { name: 'See everything RAK has built' })).not.toBeInTheDocument();
  });
});

describe('the Built with RAK page', () => {
  it('lists the apps 24 at a time, and Load more adds the next page', async () => {
    const { calls } = mockFetch(
      visitor({
        'GET /api/showcase': json({ apps: apps(1, 24), next: 'page-2', total: 30 }),
        'GET /api/showcase?cursor=page-2': json({ apps: apps(25, 30), next: null, total: 30 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/built-with-rak');
    expect(await screen.findByRole('heading', { level: 1, name: 'Built with RAK' })).toBeInTheDocument();
    const list = await screen.findByRole('list', { name: 'Apps built with RAK' });
    expect(within(list).getAllByRole('listitem')).toHaveLength(24);
    expect(screen.getByText(/An app here sleeps while nobody visits/)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(within(list).getAllByRole('listitem')).toHaveLength(30));
    expect(within(list).getByRole('listitem', { name: 'App 30' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument();
    expect(calls.map((c) => c.url).filter((u) => u.startsWith('/api/showcase'))).toEqual(['/api/showcase', '/api/showcase?cursor=page-2']);
  });

  it('shows cards in the gallery’s shape while it loads', async () => {
    let answer;
    mockFetch(visitor({ 'GET /api/showcase': () => new Promise((resolve) => (answer = resolve)) }));
    renderApp('/built-with-rak');
    expect(await screen.findByRole('list', { name: 'Loading the apps' })).toBeInTheDocument();
    answer(json({ apps: apps(1, 2), next: null, total: 2 }));
    expect(await screen.findByRole('list', { name: 'Apps built with RAK' })).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Loading the apps' })).not.toBeInTheDocument();
  });

  it('says so when it cannot be read, and Try again reads it again', async () => {
    let tries = 0;
    mockFetch(
      visitor({
        'GET /api/showcase': () => {
          tries += 1;
          return tries === 1
            ? json({ error: 'RAK’s gallery couldn’t be read. Try again in a moment.', code: 'unavailable' }, { status: 503 })
            : json({ apps: apps(1, 1), next: null, total: 1 });
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/built-with-rak');
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('The gallery didn’t load.');
    expect(alert).toHaveTextContent('RAK’s gallery couldn’t be read.');
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('listitem', { name: 'App 1' })).toBeInTheDocument();
  });

  it('keeps what it shows when the next page does not load', async () => {
    let tries = 0;
    mockFetch(
      visitor({
        'GET /api/showcase': json({ apps: apps(1, 24), next: 'page-2', total: 25 }),
        'GET /api/showcase?cursor=page-2': () => {
          tries += 1;
          return tries === 1
            ? json({ error: 'RAK is restarting.', code: 'unavailable' }, { status: 503 })
            : json({ apps: [galleryApp(25)], next: null, total: 25 });
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/built-with-rak');
    const list = await screen.findByRole('list', { name: 'Apps built with RAK' });
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('More apps didn’t load.');
    expect(within(list).getAllByRole('listitem')).toHaveLength(24);
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(within(list).getAllByRole('listitem')).toHaveLength(25));
  });

  it('shows an app built with no design by its initial, with no frame', async () => {
    mockFetch(visitor({ 'GET /api/showcase': json({ apps: [galleryApp(1, { name: 'Bare', has_preview: false })], next: null, total: 1 }) }));
    renderApp('/built-with-rak');
    const card = await screen.findByRole('listitem', { name: 'Bare' });
    expect(card.querySelector('iframe')).toBeNull();
    expect(within(card).getByText('B')).toBeInTheDocument();
  });

  it('says the first apps are being built while there are none', async () => {
    mockFetch(visitor({ 'GET /api/showcase': json({ apps: [], next: null, total: 0 }) }));
    renderApp('/built-with-rak');
    expect(await screen.findByRole('heading', { name: 'The first apps are being built' })).toBeInTheDocument();
  });
});

describe('the Free plan says its apps are in the gallery', () => {
  it('on its plan card and in the questions, on the pricing page; no paid card does', async () => {
    mockFetch(visitor());
    renderApp('/pricing');
    const plans = within(await screen.findByRole('list', { name: 'Plans' }));
    const free = within(plans.getByRole('listitem', { name: 'Free' }));
    const note = free.getByText((_, el) => el?.classList?.contains('plan-gallery'));
    expect(note).toHaveTextContent('Free apps appear in RAK’s gallery of what it has built. Go Live or Go Pro to keep yours out.');
    expect(within(note).getByRole('link', { name: 'RAK’s gallery' })).toHaveAttribute('href', '/built-with-rak');
    for (const name of ['Go Live', 'Pro']) {
      expect(within(plans.getByRole('listitem', { name })).queryByText(/gallery/)).not.toBeInTheDocument();
    }
    expect(screen.getByText('Will other people see my app?')).toBeInTheDocument();
  });

  it('where the design is built with, on Free and not on Pro', async () => {
    const drawn = [
      message(1, { role: 'user', text: 'Cakes.' }),
      palettesCard(2),
      choiceReply(4, 2, 1),
      designCard(5, 'Crust', 'Warm and plain.', PALETTES[1]),
      message(6, { text: 'Your design.' }),
    ];
    const routes = (account) => ({
      'GET /api/me': json({ user: USER }),
      'GET /api/account': json(account),
      'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec({ palette: PALETTES[1] }), builds: [] }),
      'GET /api/projects/p1/messages': json({ messages: drawn }),
      'GET /api/projects/p1/test-numbers': json({ numbers: [], max: 10, phone_codes: false }),
    });
    mockFetch(routes(accountBody()));
    const { unmount } = renderApp('/projects/p1');
    const log = await screen.findByRole('log', {}, { timeout: 4000 });
    await within(log).findByText('Your design.');
    const note = await within(log).findByText((_, el) => el?.classList?.contains('drow-gallery'));
    expect(note).toHaveTextContent('Free apps appear in RAK’s gallery of what it has built. Go Live or Go Pro to keep yours out.');
    unmount();

    vi.unstubAllGlobals();
    mockFetch(routes(accountBody({ plan: PRO })));
    renderApp('/projects/p1');
    const again = await screen.findByRole('log', {}, { timeout: 4000 });
    await within(again).findByText('Your design.');
    await screen.findByRole('link', { name: /credits/ });
    expect(within(again).queryByText(/RAK’s gallery/)).not.toBeInTheDocument();
  });

  it('on a Free owner’s account', async () => {
    mockFetch({ 'GET /api/me': json({ user: USER }), 'GET /api/account': json(accountBody()), 'GET /api/plans': json(plansBody()), 'GET /api/projects': json({ projects: [] }) });
    renderApp('/account');
    const plan = within(await screen.findByRole('region', { name: 'Free' }));
    expect(plan.getByText(/Your live app appears in/)).toHaveTextContent(
      'Your live app appears in RAK’s gallery of what it has built. Go Live or Go Pro to keep it out.',
    );
  });
});

describe('an owner’s live app', () => {
  const live = (gallery) =>
    json({
      project: project({ status: 'live', live_url: 'https://web-rosies-bakery.prod.inframan.live' }),
      spec: spec({ status: 'accepted' }),
      builds: [],
      ...(gallery === undefined ? {} : { gallery }),
    });
  const routes = (body) => ({
    'GET /api/me': json({ user: USER }),
    'GET /api/account': json(accountBody()),
    'GET /api/projects/p1': body,
    'GET /api/projects/p1/messages': json({ messages: [] }),
    'GET /api/projects/p1/test-numbers': json({ numbers: [], max: 10, phone_codes: false }),
  });

  it('says it is in RAK’s gallery, and links to it', async () => {
    mockFetch(routes(live({ shown: true })));
    renderApp('/projects/p1');
    const card = (await screen.findByRole('heading', { name: 'Your app is live' }, { timeout: 4000 })).closest('section');
    const line = within(card).getByText((_, el) => el?.classList?.contains('live-gallery'));
    expect(line).toHaveTextContent('Your app is in RAK’s gallery.');
    expect(within(line).getByRole('link', { name: 'RAK’s gallery' })).toHaveAttribute('href', '/built-with-rak');
  });

  it('says nothing of the gallery where it is not in it', async () => {
    mockFetch(routes(live({ shown: false })));
    renderApp('/projects/p1');
    const card = (await screen.findByRole('heading', { name: 'Your app is live' }, { timeout: 4000 })).closest('section');
    expect(within(card).queryByText(/gallery/)).not.toBeInTheDocument();
  });
});

describe('the gallery on the admin page', () => {
  const ROSIES = {
    project_id: 'p1',
    name: "Rosie's Bakery",
    slug: 'rosies-bakery',
    description: 'Cakes.',
    live_url: 'https://web-rosies-bakery.prod.inframan.live',
    live_at: '2026-11-20T08:00:00Z',
    has_preview: true,
    owner: { id: 'u1', email: 'rosie@example.com', name: 'Rosie Baker' },
    plan: 'free',
    shown: true,
    hidden: false,
    hidden_at: null,
    featured: false,
    featured_at: null,
  };
  const NOOR = { ...ROSIES, project_id: 'p2', name: 'Studio Noor', slug: 'studio-noor', owner: { id: 'u2', email: 'sam@example.com', name: '' }, plan: 'pro', shown: false };
  const routes = (extra = {}) => ({
    'GET /api/me': json({ user: USER }),
    'GET /api/account': json(accountBody({ admin: true })),
    'GET /api/plans': json(plansBody()),
    'GET /api/admin/accounts': json({ accounts: [] }),
    'GET /api/admin/gallery': json({ apps: [ROSIES, NOOR] }),
    ...extra,
  });

  it('lists every live app with where it stands, and hides one and shows it again', async () => {
    const { calls } = mockFetch(
      routes({
        'POST /api/admin/projects/p1/gallery': (call) =>
          json({ app: { ...ROSIES, hidden: call.body.hidden, shown: !call.body.hidden, hidden_at: call.body.hidden ? '2026-11-26T08:00:00Z' : null } }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/gallery');
    const list = within(await screen.findByRole('list', { name: 'Live apps' }));
    const rosie = () => within(list.getByText("Rosie's Bakery").closest('li'));
    expect(rosie().getByText('In the gallery')).toBeInTheDocument();
    expect(rosie().getByText('rosie@example.com')).toBeInTheDocument();
    expect(within(list.getByText('Studio Noor').closest('li')).getByText('Pro: kept out')).toBeInTheDocument();

    await user.click(rosie().getByRole('button', { name: "Hide Rosie's Bakery from the gallery" }));
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ hidden: true });
    expect(calls.find((c) => c.method === 'POST').headers.get('X-RAK')).toBe('1');
    expect(await screen.findByRole('status')).toHaveTextContent("Rosie's Bakery is hidden from the gallery.");
    expect(rosie().getByText('Hidden')).toBeInTheDocument();

    await user.click(rosie().getByRole('button', { name: "Show Rosie's Bakery in the gallery again" }));
    expect(calls.filter((c) => c.method === 'POST')[1].body).toEqual({ hidden: false });
    await waitFor(() => expect(rosie().getByText('In the gallery')).toBeInTheDocument());
  });

  it('features any live app, a paid owner’s too, and stops featuring it', async () => {
    const { calls } = mockFetch(
      routes({
        'POST /api/admin/projects/p2/gallery/featured': (call) =>
          json({
            app: {
              ...NOOR,
              featured: call.body.featured,
              shown: call.body.featured,
              featured_at: call.body.featured ? '2026-11-26T08:00:00Z' : null,
            },
          }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/gallery');
    const list = within(await screen.findByRole('list', { name: 'Live apps' }));
    const noor = () => within(list.getByText('Studio Noor').closest('li'));
    expect(noor().getByText('Pro: kept out')).toBeInTheDocument();

    await user.click(noor().getByRole('button', { name: 'Feature Studio Noor in the gallery' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toContain('/api/admin/projects/p2/gallery/featured');
    expect(post.body).toEqual({ featured: true });
    expect(await screen.findByRole('status')).toHaveTextContent('Studio Noor is featured in the gallery.');
    expect(noor().getByText('Featured')).toBeInTheDocument();

    await user.click(noor().getByRole('button', { name: 'Stop featuring Studio Noor in the gallery' }));
    expect(calls.filter((c) => c.method === 'POST')[1].body).toEqual({ featured: false });
    await waitFor(() => expect(noor().getByText('Pro: kept out')).toBeInTheDocument());
    expect(screen.getByRole('status')).toHaveTextContent('Studio Noor is no longer featured.');
  });

  it('says a featured app stays out while it is hidden', async () => {
    mockFetch(
      routes({
        'GET /api/admin/gallery': json({ apps: [{ ...ROSIES, hidden: true, shown: false, hidden_at: '2026-11-25T08:00:00Z' }] }),
        'POST /api/admin/projects/p1/gallery/featured': () =>
          json({ app: { ...ROSIES, hidden: true, shown: false, featured: true, featured_at: '2026-11-26T08:00:00Z' } }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/gallery');
    const list = within(await screen.findByRole('list', { name: 'Live apps' }));
    const rosie = within(list.getByText("Rosie's Bakery").closest('li'));
    await user.click(rosie.getByRole('button', { name: "Feature Rosie's Bakery in the gallery" }));
    expect(await screen.findByRole('status')).toHaveTextContent(
      "Rosie's Bakery is featured, but stays out of the gallery while it is hidden.",
    );
    expect(rosie.getByText('Hidden')).toBeInTheDocument();
  });

  it('says so where the apps did not load', async () => {
    mockFetch(routes({ 'GET /api/admin/gallery': json({ error: 'RAK is restarting.', code: 'unavailable' }, { status: 503 }) }));
    renderApp('/admin/gallery');
    const section = within(await screen.findByRole('region', { name: 'Built with RAK' }));
    expect(await section.findByRole('alert')).toHaveTextContent('The gallery’s apps didn’t load.');
  });
});
