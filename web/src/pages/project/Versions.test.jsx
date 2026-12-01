import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { GO_LIVE, USER, accountBody, atPhoneWidth, build, json, mockFetch, project, renderApp } from '../../test/helpers.jsx';
import { currentBuild } from './Project.jsx';
import { projectView, sectionsOf } from './sections.js';
import Versions, { VERSIONS_POLL_MS, VERSIONS_SHOWN, undoneBy, versionTitle } from './Versions.jsx';

/** A version as GET /api/projects/{id}/versions writes it. */
function version(overrides = {}) {
  return {
    id: 'v1',
    title: 'Step 1 of 3: Order a cake',
    kind: 'step',
    live_at: '2026-11-25T08:00:00Z',
    live: false,
    undone: false,
    can_go_back: true,
    ...overrides,
  };
}

const LIST = [
  version({ id: 'v3', title: 'Add reviews', kind: 'change', live: true, can_go_back: false, live_at: '2026-11-25T10:00:00Z' }),
  version({ id: 'v2', title: 'Step 2 of 3: Pick a time', live_at: '2026-11-25T09:00:00Z' }),
  version({
    id: 'v1',
    can_go_back: false,
    why_not: 'Your app got its server and database after this version, so RAK cannot take it back past that.',
  }),
];

const answer = (versions = LIST, restore = null, busy = false) => ({ versions, restore, busy });

const card = async () => within(await screen.findByRole('region', { name: 'Versions' }));

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('what going back undoes', () => {
  it('is every version after it that is not undone already', () => {
    const list = [version({ id: 'c' }), version({ id: 'b', undone: true }), version({ id: 'a' }), version({ id: 'z' })];
    expect(undoneBy(list, list[2]).map((v) => v.id)).toEqual(['c']);
    expect(undoneBy(list, list[0])).toEqual([]);
    expect(undoneBy(list, { id: 'nope' })).toEqual([]);
  });

  it('names a going back by the version it put back', () => {
    expect(versionTitle(version({ kind: 'restore', restores: 'Step 1 of 3: Order a cake' }))).toBe(
      'Went back to “Step 1 of 3: Order a cake”',
    );
    expect(versionTitle(version({ kind: 'move', title: '' }))).toBe('Moved onto RAK’s new engine');
  });
});

describe('the Versions card', () => {
  it('lists the versions, newest first, and which is live now', async () => {
    mockFetch({ 'GET /api/projects/p1/versions': json(answer()) });
    render(<Versions projectId="p1" />);
    const c = await card();
    const items = c.getAllByRole('listitem');
    expect(items).toHaveLength(3);
    expect(items[0]).toHaveTextContent('Add reviews');
    expect(within(items[0]).getByText('Live now')).toBeInTheDocument();
    expect(within(items[0]).queryByRole('button')).not.toBeInTheDocument();
    expect(within(items[1]).getByRole('button', { name: 'Go back to Step 2 of 3: Pick a time' })).toBeEnabled();
    // One it cannot go back to says why, with no button.
    expect(items[2]).toHaveTextContent('got its server and database after this version');
    expect(within(items[2]).queryByRole('button')).not.toBeInTheDocument();
    expect(c.getByText(/never deletes your data/)).toBeInTheDocument();
  });

  it('asks first, in plain words, then goes back and follows it to its end', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let restore = null;
    const goneBack = [
      version({ id: 'r1', kind: 'restore', restores: 'Step 2 of 3: Pick a time', title: 'Went back to: Step 2 of 3: Pick a time', live: true, can_go_back: false }),
      { ...LIST[0], live: false, undone: true, can_go_back: false, why_not: 'This version was undone.' },
      { ...LIST[1], can_go_back: false, why_not: 'Your app is already this version.' },
      LIST[2],
    ];
    const { calls } = mockFetch({
      'GET /api/projects/p1/versions': () => json(restore?.status === 'done' ? answer(goneBack, restore) : answer(LIST, restore, Boolean(restore))),
      'POST /api/projects/p1/versions/v2/restore': () => {
        restore = { id: 'rs1', status: 'running', version_id: 'v2', to: 'Step 2 of 3: Pick a time', build_id: 'b9', created_at: '2026-11-25T11:00:00Z' };
        return json({ restore }, { status: 202 });
      },
    });
    const onChanged = vi.fn();
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(<Versions projectId="p1" onChanged={onChanged} />);
    const c = await card();
    await user.click(c.getByRole('button', { name: 'Go back to Step 2 of 3: Pick a time' }));
    const dialog = await screen.findByRole('dialog', { name: 'Go back to this version?' });
    expect(dialog).toHaveTextContent('Your app goes back to “Step 2 of 3: Pick a time”.');
    expect(dialog).toHaveTextContent('This is taken out of your app:');
    expect(within(dialog).getByRole('listitem')).toHaveTextContent('Add reviews');
    expect(dialog).toHaveTextContent('Your data stays.');
    // Nothing is sent before the customer says so.
    expect(calls.some((x) => x.method === 'POST')).toBe(false);
    await user.click(within(dialog).getByRole('button', { name: 'Go back' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    const post = calls.find((x) => x.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/versions/v2/restore');
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(await c.findByRole('status')).toHaveTextContent('Going back to “Step 2 of 3: Pick a time”');
    // Nothing else can be gone back to meanwhile.
    for (const b of c.queryAllByRole('button', { name: /^Go back to/ })) expect(b).toBeDisabled();
    expect(onChanged).toHaveBeenCalledTimes(1);

    restore = { ...restore, status: 'done', finished_at: '2026-11-25T11:04:00Z' };
    await act(() => vi.advanceTimersByTimeAsync(VERSIONS_POLL_MS));
    expect(await c.findByText('Your app is back to “Step 2 of 3: Pick a time”')).toBeInTheDocument();
    expect(onChanged).toHaveBeenCalledTimes(2);
    const items = c.getAllByRole('listitem');
    expect(items[0]).toHaveTextContent('Went back to “Step 2 of 3: Pick a time”');
    expect(within(items[0]).getByText('Live now')).toBeInTheDocument();
    expect(within(items[1]).getByText('Undone')).toBeInTheDocument();
  });

  it('says a going back that did not go live, once it ends', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let restore = { id: 'rs1', status: 'running', version_id: 'v2', to: 'Step 2 of 3: Pick a time', build_id: 'b9', created_at: '2026-11-25T11:00:00Z' };
    mockFetch({ 'GET /api/projects/p1/versions': () => json(answer(LIST, restore, restore.status === 'running')) });
    render(<Versions projectId="p1" />);
    const c = await card();
    expect(await c.findByRole('status')).toHaveTextContent('Going back');
    restore = { ...restore, status: 'failed', error: 'The release of the earlier version failed. RAK put main back as it was.' };
    await act(() => vi.advanceTimersByTimeAsync(VERSIONS_POLL_MS));
    const alert = await c.findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t go back to “Step 2 of 3: Pick a time”');
    expect(alert).toHaveTextContent('RAK put main back as it was.');
  });

  it('says why a going back was refused, in the dialog', async () => {
    mockFetch({
      'GET /api/projects/p1/versions': json(answer()),
      'POST /api/projects/p1/versions/v2/restore': json(
        { error: 'RAK is working on your app now. You can go back once it is done.', code: 'build_running' },
        { status: 409 },
      ),
    });
    const user = userEvent.setup();
    render(<Versions projectId="p1" />);
    const c = await card();
    await user.click(c.getByRole('button', { name: 'Go back to Step 2 of 3: Pick a time' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'Go back' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('You can go back once it is done.');
  });

  it('waits while RAK works on the app', async () => {
    mockFetch({
      'GET /api/projects/p1/versions': json(
        answer(LIST.map((v) => (v.id === 'v2' ? { ...v, can_go_back: false, why_not: 'RAK is working on your app now. You can go back once it is done.' } : v)), null, true),
      ),
    });
    render(<Versions projectId="p1" />);
    const c = await card();
    expect(c.getByText(/RAK is working on your app now/)).toBeInTheDocument();
    expect(c.queryAllByRole('button', { name: /^Go back to/ })).toHaveLength(0);
  });

  it('shows the newest few, and all of them when asked', async () => {
    const many = Array.from({ length: VERSIONS_SHOWN + 3 }, (_, i) =>
      version({ id: `v${i}`, title: `Version ${i}`, live: i === 0, can_go_back: i !== 0 }),
    );
    mockFetch({ 'GET /api/projects/p1/versions': json(answer(many)) });
    const user = userEvent.setup();
    render(<Versions projectId="p1" />);
    const c = await card();
    expect(c.getAllByRole('listitem')).toHaveLength(VERSIONS_SHOWN);
    await user.click(c.getByRole('button', { name: `Show all ${many.length} versions` }));
    expect(c.getAllByRole('listitem')).toHaveLength(many.length);
  });

  it('shows nothing for a project with no versions yet, and says when they did not load', async () => {
    let n = 0;
    mockFetch({
      'GET /api/projects/p1/versions': () =>
        n++ === 0 ? json({ error: 'RAK ran into a problem.', code: 'internal' }, { status: 500 }) : json(answer([])),
    });
    const user = userEvent.setup();
    const { container } = render(<Versions projectId="p1" />);
    const c = await card();
    const alert = await c.findByRole('status');
    expect(alert).toHaveTextContent('Your app’s versions didn’t load.');
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });
});

describe('on the project page', () => {
  const restoring = build({ id: 'b9', kind: 'restore', spec_id: '', status: 'running', stage: 'merge' });
  const built = build({ id: 'b1', status: 'succeeded', stage: 'done' });
  const LIVE = 'https://web-rosies-bakery.example.live';

  /** The project page's routes, for a live app going back to its step 2. */
  function goingBack(versions = answer(LIST, { id: 'rs1', status: 'running', version_id: 'v2', to: 'Step 2 of 3: Pick a time', build_id: 'b9', created_at: '2026-11-25T11:00:00Z' }, true)) {
    return {
      'GET /api/me': json({ user: USER }),
      'GET /api/account': json(accountBody({ plan: GO_LIVE })),
      'GET /api/projects/p1': json({
        project: project({ status: 'live', live_url: LIVE }),
        builds: [restoring, built],
        build: restoring,
      }),
      'GET /api/projects/p1/messages': json({ messages: [] }),
      'GET /api/projects/p1/android': json({ android: { available: false, reason: 'plan' } }),
      'GET /api/projects/p1/changes': json({ changes: [] }),
      'GET /api/projects/p1/versions': json(versions),
    };
  }

  it('is no build of the app while it goes back', () => {
    expect(currentBuild({ build: restoring, builds: [restoring, built] })).toBe(built);
    expect(currentBuild({ builds: [restoring, built] })).toBe(built);
    expect(currentBuild({ builds: [restoring] })).toBeNull();
  });

  it('is a section of a live app, its tile lit while the app goes back', () => {
    const live = { project: project({ status: 'live', live_url: LIVE }), builds: [built] };
    const ids = (data) => sectionsOf(projectView(data)).map((s) => s.id);
    expect(ids(live)).toContain('versions');
    expect(ids({ project: project({ status: 'building', live_url: '' }), build: build({ status: 'running' }), builds: [] })).not.toContain(
      'versions',
    );
    expect(sectionsOf(projectView(live)).find((s) => s.id === 'versions').badge).toBeNull();
    const back = sectionsOf(projectView({ ...live, build: restoring, builds: [restoring, built] }));
    expect(back.find((s) => s.id === 'versions').badge).toEqual({ tone: 'progress', words: 'going back now' });
    // The going back is no build of the app: no Progress section for it.
    expect(back.map((s) => s.id)).not.toContain('build');
  });

  it('shows a live app its versions in their own section', async () => {
    mockFetch(goingBack());
    renderApp('/projects/p1/versions');
    const c = await card();
    expect(await c.findByRole('status')).toHaveTextContent('Going back to “Step 2 of 3: Pick a time”');
    expect(c.getAllByRole('listitem')).toHaveLength(3);
    expect(screen.getAllByRole('region', { name: 'Versions' })).toHaveLength(1);
    // Its own link in the side bar on a desktop, as the section shown.
    const nav = within(screen.getByRole('navigation', { name: 'Your project' }));
    const link = nav.getAllByRole('link').find((a) => a.getAttribute('href') === '/projects/p1/versions');
    expect(link).toHaveAttribute('aria-current', 'page');
    expect(link).toHaveTextContent('going back now');
    // Not told as a build of the app.
    expect(screen.queryByText('Going back to an earlier version')).not.toBeInTheDocument();
  });

  it('puts a tile on a phone’s home screen, lit while the app goes back', async () => {
    atPhoneWidth(390);
    mockFetch(goingBack());
    renderApp('/projects/p1');
    const yourApp = within(await screen.findByRole('region', { name: 'Your app' }));
    const tile = yourApp.getByRole('link', { name: /Versions/ });
    expect(tile).toHaveAttribute('href', '/projects/p1/versions');
    expect(tile).toHaveTextContent('going back now');
    // The home screen says nothing of a build: the app is live while it goes back.
    expect(screen.queryByRole('region', { name: 'Versions' })).not.toBeInTheDocument();
    expect(screen.queryByText('Going back to an earlier version')).not.toBeInTheDocument();
  });

  it('says where versions come from while the app has none', async () => {
    mockFetch(goingBack(answer([])));
    renderApp('/projects/p1/versions');
    expect(await screen.findByText('No versions yet')).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Versions' })).not.toBeInTheDocument();
  });
});
