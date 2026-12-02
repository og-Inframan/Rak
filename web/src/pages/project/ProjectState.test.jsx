import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { PALETTES, STEPS, USER, atPhoneWidth, build, json, mockFetch, project, renderApp, spec } from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';

/** The home screen's region: the app as it stands, and its tiles. */
const home = () => screen.findByRole('region', { name: 'Home' });
/** The side bar, on a desktop. */
const nav = () => within(screen.getByRole('navigation', { name: 'Your project' }));
/** What a section of the page shows (it has its own screen, and no region of its own). */
const shown = () => within(document.querySelector('.project-main'));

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

    const state = within(await home());
    expect(await state.findByRole('heading', { name: 'Your app is live' })).toBeInTheDocument();
    const open = state.getByRole('link', { name: /Open your app/ });
    expect(open).toHaveAttribute('href', `${LIVE}/`);
    expect(open).toHaveAttribute('target', '_blank');
    expect(open).toHaveAttribute('rel', expect.stringContaining('noopener'));
    expect(state.getByText('web-rosies-bakery.prod-802407c6.inframan.live')).toBeInTheDocument();

    // The change waits for its owner: a line on the home screen opens it.
    await user.click(state.getByRole('link', { name: /A change waits for you/ }));
    expect(screen.getByTestId('location')).toHaveTextContent('/projects/p1/changes');
    expect(shown().getByText('gluten-free').tagName).toBe('STRONG');
    await user.click(shown().getByRole('button', { name: 'Accept change' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/changes/c1/accept');
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(await shown().findByRole('heading', { name: 'Your change is being built' })).toBeInTheDocument();

    // Home: the change being built on top, the app still live under it.
    await user.click(nav().getByRole('link', { name: 'Home' }));
    const now = within(await home());
    expect(await now.findByRole('heading', { name: 'Making your change' })).toBeInTheDocument();
    expect(now.getByText(/Live at/)).toBeInTheDocument();
    expect(now.queryByRole('link', { name: /A change waits for you/ })).not.toBeInTheDocument();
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
    renderApp('/projects/p1/changes');

    const apps = await screen.findByRole('list', { name: 'The apps it adds' });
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
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const state = within(await home());
    expect(await state.findByRole('heading', { name: 'The build didn’t finish' })).toBeInTheDocument();
    expect(state.getByText('The builder ran out of turns before it opened a pull request.')).toBeInTheDocument();
    expect(state.queryByRole('button', { name: 'Build it' })).not.toBeInTheDocument();
    // How far it got is a screen of its own.
    await user.click(state.getByRole('link', { name: 'See how far it got' }));
    expect(await shown().findByRole('heading', { name: 'How far it got' })).toBeInTheDocument();
    expect(shown().getByRole('list', { name: 'Build steps' })).toBeInTheDocument();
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

  it('on a phone, while it is built: its progress on top of the home screen, and the whole of it a tap away', async () => {
    atPhoneWidth(390);
    const running = build({ status: 'running', stage: 'run' });
    mockFetch(
      routes(
        { project: project({ status: 'building' }), spec: spec({ status: 'accepted', steps: STEPS }), build: running, builds: [running] },
        { 'GET /api/projects/p1/builds/b1/events': json({ build: running, events: [], activity: [] }) },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const state = within(await home());
    expect(await state.findByRole('heading', { name: 'Step 1 of 3: Browse shops' })).toBeInTheDocument();
    expect(state.getByText('Writing your app')).toBeInTheDocument();
    // Not the loop and the phone: those are the build's own screen.
    expect(state.queryByRole('list', { name: 'How RAK builds this step' })).not.toBeInTheDocument();
    // The chat waits behind its button.
    expect(screen.queryByRole('log')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Open the chat' })).toBeInTheDocument();

    await user.click(state.getByRole('link', { name: /See it being built/ }));
    expect(screen.getByTestId('location')).toHaveTextContent('/projects/p1/build');
    expect(await screen.findByRole('list', { name: 'How RAK builds this step' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1, name: 'Progress' })).toHaveFocus();
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(screen.getByTestId('location')).toHaveTextContent(/\/projects\/p1$/);
  });

  it('on a phone, a live app opens on its home screen: its address on top, a tile for each part', async () => {
    atPhoneWidth(390);
    mockFetch(
      routes({
        project: project({ status: 'live', live_url: LIVE }),
        spec: spec({ status: 'accepted' }),
        builds: [build({ status: 'succeeded', stage: 'done' })],
      }),
    );
    renderApp('/projects/p1');
    const state = within(await home());
    expect(await state.findByRole('heading', { name: 'Your app is live' })).toBeInTheDocument();
    const yourApp = within(state.getByRole('region', { name: 'Your app' }));
    expect(yourApp.getAllByRole('link').map((a) => a.textContent)).toEqual([
      'Apps',
      'Walkthrough',
      'Versions',
      'Design',
      'Online payments',
      'Your own domain',
      'Bring your data',
    ]);
    const making = within(state.getByRole('region', { name: 'How it’s made' }));
    expect(making.getAllByRole('link').map((a) => a.textContent)).toEqual(['What we’re building', 'Builds']);
    expect(making.getByRole('link', { name: 'Builds' })).toHaveAttribute('href', '/projects/p1/builds');
    expect(screen.queryByRole('log')).not.toBeInTheDocument();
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
    const state = within(await home());

    // The progress names the step it builds, and says the app stays live.
    expect(await state.findByRole('heading', { name: 'Step 2 of 3: List your shop' })).toBeInTheDocument();
    expect(state.getByText(/Your app stays live meanwhile\./)).toBeInTheDocument();
    expect(state.getByText(/Live at/)).toBeInTheDocument();

    // The plan: step 1 live, step 2 being built now.
    await user.click(nav().getByRole('link', { name: 'What we’re building' }));
    expect(await shown().findByText('being built now')).toBeInTheDocument();

    // A change accepted now waits for the step, and runs next.
    await user.click(nav().getByRole('link', { name: /^Changes/ }));
    expect(shown().getByText(/Something is being built right now/)).toBeInTheDocument();
    await user.click(shown().getByRole('button', { name: 'Accept change' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/changes/c1/accept');
    expect(await shown().findByRole('heading', { name: 'Your change is next' })).toBeInTheDocument();
    expect(shown().getByText('Next in line')).toBeInTheDocument();
    expect(shown().getByText('Accepted. It starts once step 2 is done. Your app stays live meanwhile.')).toBeInTheDocument();
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/projects/p1').length).toBe(2));
    expect(shown().getByRole('heading', { name: 'Your change is next' })).toBeInTheDocument();

    // Home says so too; no build was made for it: the one running is still step 2's.
    await user.click(nav().getByRole('link', { name: 'Home' }));
    const now = within(await home());
    expect(now.getByRole('link', { name: /Your change is next/ })).toHaveTextContent('It starts once step 2 is done.');
    expect(now.queryByRole('heading', { name: 'Making your change' })).not.toBeInTheDocument();
    expect(now.getByRole('heading', { name: 'Step 2 of 3: List your shop' })).toBeInTheDocument();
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
    const state = within(await home());
    expect(await state.findByRole('heading', { name: 'Step 3 of 3: The admin page' })).toBeInTheDocument();
    expect(state.getByText(/One run builds steps 2 to 3; steps 1 to 2 of 3 are live\./)).toBeInTheDocument();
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
    const state = await home();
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
    renderApp('/projects/p1/spec');
    expect(await screen.findByText('Getting your app’s home ready…')).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Build steps' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: /didn’t finish/ })).not.toBeInTheDocument();
    // No app yet: no Progress in the side bar, and the chat docked beside the plan.
    expect(screen.queryByRole('link', { name: /Progress/ })).not.toBeInTheDocument();
    expect(screen.getByRole('log')).toBeInTheDocument();
  });

  it('a background build that failed or was cancelled is not shown as a failure', async () => {
    for (const status of ['failed', 'cancelled']) {
      const background = build({ spec_id: '', status, stage: 'go', error: 'Waited a day for a design.' });
      mockFetch(
        routes({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS, palette: PALETTES[0] }), builds: [background] }),
      );
      const view = renderApp('/projects/p1/spec');
      await screen.findByText('Pick a design');
      expect(screen.queryByText('Waited a day for a design.')).not.toBeInTheDocument();
      expect(screen.queryByText('Getting your app’s home ready…')).not.toBeInTheDocument();
      expect(screen.queryByRole('list', { name: 'Build steps' })).not.toBeInTheDocument();
      expect(screen.queryByRole('link', { name: /Last build/ })).not.toBeInTheDocument();
      view.unmount();
      vi.unstubAllGlobals();
    }
  });
});
