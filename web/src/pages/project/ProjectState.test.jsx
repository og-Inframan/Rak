import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { PALETTES, STEPS, USER, build, json, mockFetch, project, renderApp, spec } from '../../test/helpers.jsx';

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

  it('a change that adds an app says which, before it is accepted', async () => {
    const change = {
      id: 'c1',
      project_id: 'p1',
      description: 'A partner app for the shopkeepers.',
      status: 'proposed',
      apps: [{ name: 'partner', title: 'Partner app', for: 'Shopkeepers list their stock and prices.' }],
    };
    mockFetch(
      routes({
        project: project({ status: 'live', live_url: LIVE }),
        spec: spec({ status: 'accepted' }),
        change,
        builds: [build({ id: 'b1', status: 'succeeded', stage: 'done' })],
      }),
    );
    renderApp('/projects/p1');

    const state = await screen.findByRole('complementary', { name: 'Your app' });
    const apps = await within(state).findByRole('list', { name: 'The apps it adds' });
    expect(within(apps).getByText('Partner app')).toBeInTheDocument();
    expect(within(apps).getByText('partner')).toBeInTheDocument();
    expect(within(apps).getByText('Shopkeepers list their stock and prices.')).toBeInTheDocument();
    expect(within(apps).queryByRole('link')).not.toBeInTheDocument();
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

  it('while it is built, the build comes first on a phone, with no strip pointing down to it', async () => {
    const running = build({ status: 'running', stage: 'run' });
    mockFetch(
      routes(
        { project: project({ status: 'building' }), spec: spec({ status: 'accepted' }), build: running, builds: [running] },
        { 'GET /api/projects/p1/builds/b1/events': json({ build: running, events: [], activity: [] }) },
      ),
    );
    const { container } = renderApp('/projects/p1');
    expect(await screen.findByRole('list', { name: 'How RAK builds this step' })).toBeInTheDocument();
    // The layout says so, and app.css puts the build above the chat on a phone.
    expect(container.querySelector('.project-layout')).toHaveClass('is-building');
    expect(container.querySelector('.state-strip')).toBeNull();
    expect(screen.queryByText('Your app is being built')).not.toBeInTheDocument();
  });

  it('once live, the strip points down to it again and the chat comes first', async () => {
    mockFetch(
      routes({
        project: project({ status: 'live', live_url: LIVE }),
        spec: spec({ status: 'accepted' }),
        builds: [build({ status: 'succeeded', stage: 'done' })],
      }),
    );
    const { container } = renderApp('/projects/p1');
    expect(await screen.findByRole('link', { name: 'Your app is live' })).toHaveAttribute('href', '#project-state');
    expect(container.querySelector('.project-layout')).not.toHaveClass('is-building');
  });

  it('a project named from its plan is shown by its new name once it is read again', async () => {
    // Made with the customer's first words; RAK names it from the plan's
    // title before its repository is made (the orchestrator's repo stage).
    const running = build({ status: 'running', stage: 'repo' });
    let reads = 0;
    const { calls } = mockFetch(
      routes(
        () => {
          reads += 1;
          return reads === 1
            ? json({
                project: project({ name: 'a website for a jewellery store', slug: 'a-website-for-a-jewellery-pgo5m', status: 'building' }),
                spec: spec({ title: 'Snip & Shine', status: 'accepted' }),
                build: running,
                builds: [running],
              })
            : json({
                project: project({ name: 'Snip & Shine', slug: 'snip-shine-k3m9q', status: 'live', live_url: LIVE }),
                spec: spec({ title: 'Snip & Shine', status: 'accepted' }),
                builds: [build({ status: 'succeeded', stage: 'done' })],
              });
        },
        {
          'GET /api/projects/p1/builds/b1/events': json({ build: build({ status: 'succeeded', stage: 'done' }), events: [] }),
        },
      ),
    );
    renderApp('/projects/p1');
    expect(await screen.findByRole('heading', { level: 1, name: 'a website for a jewellery store' })).toBeInTheDocument();
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/projects/p1')).toHaveLength(2));
    expect(await screen.findByRole('heading', { level: 1, name: 'Snip & Shine' })).toBeInTheDocument();
    await waitFor(() => expect(document.title).toBe('Snip & Shine · RAK'));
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

  it('a live app built in steps: which are live, which is building, and a change that waits for it', async () => {
    const stepped = spec({ status: 'accepted', steps: STEPS, palette: PALETTES[0] });
    const first = build({ id: 'b1', step: 1, status: 'succeeded', stage: 'done', created_at: '2026-11-25T08:20:00Z' });
    const second = build({ id: 'b2', kind: 'step', step: 2, status: 'running', stage: 'run', created_at: '2026-11-25T08:40:00Z' });
    const change = { id: 'c1', project_id: 'p1', description: 'Show opening hours on each shop.', status: 'proposed' };
    let accepted = false;
    const { calls } = mockFetch(
      routes(
        () =>
          json({
            project: project({ status: 'changing', live_url: LIVE }),
            spec: stepped,
            change: accepted ? { ...change, status: 'accepted' } : change,
            build: second,
            builds: [second, first],
          }),
        {
          'POST /api/projects/p1/changes/c1/accept': () => {
            accepted = true;
            return json({ change: { ...change, status: 'accepted' }, waits_for: second }, { status: 202 });
          },
          'GET /api/projects/p1/builds/b2/events': json({ build: second, events: [] }),
        },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const state = await screen.findByRole('complementary', { name: 'Your app' });

    // The live card: step 1 live, step 2 building, step 3 later.
    expect(await within(state).findByText('Step 1 of 3 is live. Building step 2: List your shop.')).toBeInTheDocument();
    const steps = within(state).getAllByRole('listitem').filter((li) => li.classList.contains('live-step'));
    const words = (li) => `${li.querySelector('.live-step-title').textContent}: ${li.querySelector('.live-step-state').textContent}`;
    expect(steps.map(words)).toEqual(['Browse shops: Live', 'List your shop: Building', 'The admin page: Later']);
    expect(within(state).getByText('Live · updating')).toBeInTheDocument();

    // The progress names the step it builds, and says the app stays live.
    expect(within(state).getByRole('heading', { name: 'Step 2 of 3: List your shop' })).toBeInTheDocument();
    expect(within(state).getByText(/Your app stays live meanwhile\./)).toBeInTheDocument();

    // A change accepted now waits for the step, and runs next.
    expect(within(state).getByText(/Something is being built right now/)).toBeInTheDocument();
    await user.click(within(state).getByRole('button', { name: 'Accept change' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/changes/c1/accept');
    expect(await within(state).findByRole('heading', { name: 'Your change is next' })).toBeInTheDocument();
    expect(within(state).getByText('Next in line')).toBeInTheDocument();
    expect(within(state).getByText('Accepted. It starts once step 2 is done. Your app stays live meanwhile.')).toBeInTheDocument();
    // No build was made for it: the one running is still step 2's.
    expect(within(state).queryByRole('heading', { name: 'Making your change' })).not.toBeInTheDocument();
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/projects/p1').length).toBe(2));
    expect(within(state).getByRole('heading', { name: 'Your change is next' })).toBeInTheDocument();
  });

  it('the steps after the first in one run: each shown live as the run puts it live', async () => {
    const stepped = spec({ status: 'accepted', steps: STEPS, palette: PALETTES[0] });
    const first = build({ id: 'b1', step: 1, status: 'succeeded', stage: 'done', created_at: '2026-11-25T08:20:00Z' });
    const run = (o) =>
      build({ id: 'b2', kind: 'steps', first_step: 2, step: 2, task: 'step', status: 'running', stage: 'run', created_at: '2026-11-25T08:40:00Z', ...o });
    let reads = 0;
    const { calls } = mockFetch(
      routes(
        () => {
          reads += 1;
          const b = reads === 1 ? run({}) : run({ step: 3, live_through: 2 });
          return json({ project: project({ status: 'changing', live_url: LIVE }), spec: stepped, build: b, builds: [b, first] });
        },
        // The run has put step 2 live by the time its progress is read.
        { 'GET /api/projects/p1/builds/b2/events': json({ build: run({ step: 3, live_through: 2 }), events: [] }) },
      ),
    );
    renderApp('/projects/p1');
    const state = await screen.findByRole('complementary', { name: 'Your app' });
    expect(await within(state).findByText('2 of 3 steps are live. Building step 3: The admin page.')).toBeInTheDocument();
    const steps = within(state).getAllByRole('listitem').filter((li) => li.classList.contains('live-step'));
    const words = (li) => `${li.querySelector('.live-step-title').textContent}: ${li.querySelector('.live-step-state').textContent}`;
    expect(steps.map(words)).toEqual(['Browse shops: Live', 'List your shop: Live', 'The admin page: Building']);
    expect(within(state).getByRole('heading', { name: 'Step 3 of 3: The admin page' })).toBeInTheDocument();
    expect(within(state).getByText(/One run builds steps 2 to 3; steps 1 to 2 of 3 are live\./)).toBeInTheDocument();
    // The project is read again, and the chat looks for the step's notice.
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/projects/p1').length).toBeGreaterThanOrEqual(2));
  });

  it('every step live says so; a step that did not make it is marked', async () => {
    const stepped = spec({ status: 'accepted', steps: STEPS });
    const builds = [
      build({ id: 'b3', kind: 'step', step: 3, status: 'failed', stage: 'release', created_at: '2026-11-25T09:00:00Z', error: 'The release failed its checks twice.' }),
      build({ id: 'b2', kind: 'step', step: 2, status: 'succeeded', stage: 'done', created_at: '2026-11-25T08:40:00Z' }),
      build({ id: 'b1', step: 1, status: 'succeeded', stage: 'done', created_at: '2026-11-25T08:20:00Z' }),
    ];
    mockFetch(
      routes(
        { project: project({ status: 'live', live_url: LIVE }), spec: stepped, builds },
        { 'GET /api/projects/p1/builds/b3/events': json({ build: builds[0], events: [] }) },
      ),
    );
    renderApp('/projects/p1');
    const state = await screen.findByRole('complementary', { name: 'Your app' });
    expect(await within(state).findByText('2 of 3 steps are live.')).toBeInTheDocument();
    expect(within(state).getByText('Didn’t make it')).toBeInTheDocument();
    expect(within(state).getByRole('heading', { name: 'The last build didn’t finish' })).toBeInTheDocument();
    expect(within(state).getByText('The release failed its checks twice.')).toBeInTheDocument();
  });

  it('the plan proposed and the background build running: no progress card, one quiet line', async () => {
    const background = build({ spec_id: '', status: 'queued', stage: 'go' });
    mockFetch(
      routes({
        project: project({ status: 'spec_proposed' }),
        spec: spec({ steps: STEPS, palette: PALETTES[0] }),
        build: background,
        builds: [background],
      }),
    );
    renderApp('/projects/p1');
    const state = await screen.findByRole('complementary', { name: 'Your app' });
    expect(await within(state).findByText('Getting your app’s home ready…')).toBeInTheDocument();
    expect(within(state).queryByRole('list', { name: 'Build steps' })).not.toBeInTheDocument();
    expect(within(state).queryByRole('heading', { name: /didn’t finish/ })).not.toBeInTheDocument();
  });

  it('a background build that failed or was cancelled is not shown as a failure', async () => {
    for (const status of ['failed', 'cancelled']) {
      const background = build({ spec_id: '', status, stage: 'go', error: 'Waited a day for a design.' });
      mockFetch(
        routes({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS, palette: PALETTES[0] }), builds: [background] }),
      );
      const view = renderApp('/projects/p1');
      const state = await screen.findByRole('complementary', { name: 'Your app' });
      await within(state).findByText('Pick a design');
      expect(within(state).queryByText('Waited a day for a design.')).not.toBeInTheDocument();
      expect(within(state).queryByText('Getting your app’s home ready…')).not.toBeInTheDocument();
      expect(within(state).queryByRole('list', { name: 'Build steps' })).not.toBeInTheDocument();
      view.unmount();
      vi.unstubAllGlobals();
    }
  });
});
