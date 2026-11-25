import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, build, json, mockFetch, project, renderApp, spec } from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';

function routes(projectBody, extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': typeof projectBody === 'function' ? projectBody : json(projectBody),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    ...extra,
  };
}

describe("a project's state", () => {
  it('a live app: its link, prominent, and a change to accept', async () => {
    const change = { id: 'c1', project_id: 'p1', description: 'Add a **gluten-free** filter to the menu.', status: 'proposed' };
    const done = build({ id: 'b1', status: 'succeeded', stage: 'done' });
    const changeBuild = build({ id: 'b2', kind: 'change', change_id: 'c1', spec_id: undefined, status: 'queued' });
    let accepted = false;
    const { calls } = mockFetch(
      routes(
        () =>
          accepted
            ? json({
                project: project({ status: 'changing', live_url: LIVE }),
                spec: spec({ status: 'accepted' }),
                change: { ...change, status: 'accepted' },
                build: changeBuild,
                builds: [changeBuild, done],
              })
            : json({
                project: project({ status: 'live', live_url: LIVE }),
                spec: spec({ status: 'accepted' }),
                change,
                builds: [done],
              }),
        {
          'POST /api/projects/p1/changes/c1/accept': () => {
            accepted = true;
            return json({ build: changeBuild }, { status: 202 });
          },
          'GET /api/projects/p1/builds/b2/events': json({ build: changeBuild, events: [] }),
        },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');

    const state = await screen.findByRole('complementary', { name: 'Your app' });
    expect(await within(state).findByRole('heading', { name: 'Your app is live' })).toBeInTheDocument();
    const open = within(state).getByRole('link', { name: /Open your app/ });
    expect(open).toHaveAttribute('href', `${LIVE}/`);
    expect(open).toHaveAttribute('target', '_blank');
    expect(open).toHaveAttribute('rel', expect.stringContaining('noopener'));
    expect(within(state).getByText('web-rosies-bakery.prod-802407c6.inframan.live')).toBeInTheDocument();

    expect(within(state).getByText('gluten-free').tagName).toBe('STRONG');
    await user.click(within(state).getByRole('button', { name: 'Accept change' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/changes/c1/accept');
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(await within(state).findByRole('heading', { name: 'Making your change' })).toBeInTheDocument();
    expect(within(state).getByRole('heading', { name: 'Your change is being built' })).toBeInTheDocument();
    expect(within(state).getByText('Live · updating')).toBeInTheDocument();
  });

  it("a failed build: what went wrong, in the backend's words", async () => {
    const failed = build({
      status: 'failed',
      stage: 'run',
      error: 'The builder ran out of turns before it opened a pull request.',
    });
    mockFetch(
      routes(
        {
          project: project({ status: 'failed', error: 'The build failed.' }),
          spec: spec({ status: 'accepted' }),
          builds: [failed],
        },
        { 'GET /api/projects/p1/builds/b1/events': json({ build: failed, events: [] }) },
      ),
    );
    renderApp('/projects/p1');
    const state = await screen.findByRole('complementary', { name: 'Your app' });
    expect(await within(state).findByRole('heading', { name: 'The build didn’t finish' })).toBeInTheDocument();
    expect(within(state).getByText('The builder ran out of turns before it opened a pull request.')).toBeInTheDocument();
    expect(await within(state).findByRole('heading', { name: 'How far it got' })).toBeInTheDocument();
    expect(within(state).queryByRole('button', { name: 'Build it' })).not.toBeInTheDocument();
  });

  it('a build running when the page opens is followed, and the project read again once it ends', async () => {
    const running = build({ status: 'running', stage: 'release' });
    let reads = 0;
    const { calls } = mockFetch(
      routes(
        () => {
          reads += 1;
          return reads === 1
            ? json({
                project: project({ status: 'building' }),
                spec: spec({ status: 'accepted' }),
                build: running,
                builds: [running],
              })
            : json({
                project: project({ status: 'live', live_url: LIVE }),
                spec: spec({ status: 'accepted' }),
                builds: [build({ status: 'succeeded', stage: 'done' })],
              });
        },
        {
          'GET /api/projects/p1/builds/b1/events': json({
            build: build({ status: 'succeeded', stage: 'done' }),
            events: [{ id: 5, build_id: 'b1', at: '2026-11-25T08:40:00Z', stage: 'smoke', message: 'Your app answered.' }],
          }),
        },
      ),
    );
    renderApp('/projects/p1');
    expect(await screen.findByRole('heading', { name: 'Your app is live' })).toBeInTheDocument();
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/projects/p1')).toHaveLength(2));
  });

  it('a project that is not there says so', async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ error: 'No such project.', code: 'not_found' }, { status: 404 }),
      'GET /api/projects/p1/messages': json({ error: 'No such project.', code: 'not_found' }, { status: 404 }),
    });
    renderApp('/projects/p1');
    expect(await screen.findByRole('heading', { name: 'This project isn’t here' })).toBeInTheDocument();
  });
});
