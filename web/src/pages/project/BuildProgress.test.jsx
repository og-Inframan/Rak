import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import BuildProgress, { MOMENT_MS, POLL_MS } from './BuildProgress.jsx';
import { STEPS, build, json, mockFetch, spec } from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

// Lets the fetch mock's promises settle; only setTimeout is faked.
async function settle() {
  for (let i = 0; i < 5; i++) {
    await act(async () => {
      await new Promise((resolve) => setImmediate(resolve));
    });
  }
}

async function advance(ms) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
  await settle();
}

// A step of the timeline, by its words.
const step = (name) =>
  within(screen.getByRole('list', { name: 'Build steps' }))
    .getByText(name)
    .closest('li');

function ev(id, stage, message) {
  return { id, build_id: 'b1', at: '2026-11-25T08:21:00Z', stage, message };
}

describe('the build timeline', () => {
  it('polls every 3 seconds for the events after the last, and stops once the build is done', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const answers = [
      {
        build: build({ status: 'running', stage: 'app' }),
        events: [ev(1, 'repo', 'Made rosies-bakery'), ev(2, 'app', 'Made the application')],
      },
      { build: build({ status: 'running', stage: 'run' }), events: [ev(3, 'run', 'The builder started')] },
      { build: build({ status: 'succeeded', stage: 'done' }), events: [ev(4, 'smoke', 'Your app answered')] },
    ];
    let n = 0;
    const { calls } = mockFetch({
      'GET /api/projects/p1/builds/b1/events': () => json(answers[Math.min(n++, answers.length - 1)]),
    });
    const onFinished = vi.fn();
    render(<BuildProgress projectId="p1" build={build({ status: 'queued' })} onFinished={onFinished} />);

    expect(POLL_MS).toBe(3000);
    await settle();
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe('/api/projects/p1/builds/b1/events?after=0');
    // The log, and the newest line under the step it belongs to.
    expect(screen.getAllByText('Made the application')).toHaveLength(2);
    expect(screen.getByText('Made rosies-bakery')).toBeInTheDocument();
    expect(step('Getting the builder ready')).toHaveClass('is-active');
    expect(step('Setting up your project')).toHaveClass('is-done');
    expect(step('Writing your app')).toHaveClass('is-upcoming');

    // Nothing more until 3 seconds have passed.
    await advance(2999);
    expect(calls).toHaveLength(1);
    await advance(1);
    expect(calls).toHaveLength(2);
    expect(calls[1].url).toBe('/api/projects/p1/builds/b1/events?after=2');
    expect(step('Writing your app')).toHaveClass('is-active');
    expect(screen.getAllByText('The builder started').length).toBeGreaterThan(0);

    await advance(3000);
    expect(calls).toHaveLength(3);
    expect(calls[2].url).toBe('/api/projects/p1/builds/b1/events?after=3');
    expect(onFinished).toHaveBeenCalledTimes(1);
    expect(onFinished.mock.calls[0][0].status).toBe('succeeded');
    for (const name of [
      'Setting up your project',
      'Getting the builder ready',
      'Writing your app',
      'Checking it',
      'Putting it live',
      'Testing it live',
    ]) {
      expect(step(name)).toHaveClass('is-done');
    }

    // Done: no more polling.
    await advance(30000);
    expect(calls).toHaveLength(3);
    expect(onFinished).toHaveBeenCalledTimes(1);
  });

  it('marks the step a failed build stopped at, and asks no more', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const { calls } = mockFetch({
      'GET /api/projects/p1/builds/b1/events': json({
        build: build({ status: 'failed', stage: 'release', error: 'The release failed its health check.' }),
        events: [ev(9, 'release', 'The release failed')],
      }),
    });
    const onFinished = vi.fn();
    render(<BuildProgress projectId="p1" build={build({ status: 'running', stage: 'release' })} onFinished={onFinished} />);
    await settle();
    expect(step('Putting it live')).toHaveClass('is-failed');
    expect(step('Checking it')).toHaveClass('is-done');
    expect(step('Testing it live')).toHaveClass('is-upcoming');
    expect(onFinished).toHaveBeenCalledTimes(1);
    await advance(10000);
    expect(calls).toHaveLength(1);
  });

  it('keeps polling through a failed read, and says so', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    let n = 0;
    const { calls } = mockFetch({
      'GET /api/projects/p1/builds/b1/events': () =>
        n++ === 0
          ? json({ error: 'RAK is restarting.', code: 'unavailable' }, { status: 503 })
          : json({ build: build({ status: 'running', stage: 'run' }), events: [] }),
    });
    render(<BuildProgress projectId="p1" build={build({ status: 'running', stage: 'run' })} />);
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('RAK is restarting.');
    await advance(3000);
    expect(calls).toHaveLength(2);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it("names the plan's step it builds", async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const stepped = spec({ status: 'accepted', steps: [...STEPS, { title: 'Opening hours', description: 'Each shop says when it is open.' }] });
    const running = build({ kind: 'step', step: 2, status: 'running', stage: 'run' });
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': json({ build: running, events: [] }) });
    const { unmount } = render(<BuildProgress projectId="p1" build={running} spec={stepped} />);
    await settle();
    expect(screen.getByRole('heading', { name: 'Step 2 of 4: List your shop' })).toBeInTheDocument();
    expect(screen.getByText(/Your app stays live meanwhile\./)).toBeInTheDocument();
    unmount();

    const fix = build({ kind: 'fix', step: 1, status: 'running', stage: 'run', attempt: 2 });
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': json({ build: fix, events: [] }) });
    render(<BuildProgress projectId="p1" build={fix} spec={stepped} />);
    await settle();
    expect(screen.getByRole('heading', { name: 'Fixing step 1 of 4: Browse shops' })).toBeInTheDocument();
    expect(screen.getByText('Try 2')).toBeInTheDocument();
  });

  it('names the step its run is at, when one run builds the steps after the first, and says each going live', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const stepped = spec({ status: 'accepted', steps: STEPS });
    const at = (o) => build({ kind: 'steps', first_step: 2, step: 2, task: 'step', status: 'running', stage: 'run', ...o });
    const answers = [
      at({}),
      at({ stage: 'release' }),
      at({ step: 3, live_through: 2 }),
      at({ step: 3, live_through: 2, stage: 'smoke' }),
      at({ step: 3, live_through: 3, task: '' }),
      at({ step: 3, live_through: 3, task: '', status: 'succeeded', stage: 'done' }),
    ];
    let n = 0;
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': () => json({ build: answers[Math.min(n++, answers.length - 1)], events: [] }) });
    const onProgress = vi.fn();
    const onFinished = vi.fn();
    render(<BuildProgress projectId="p1" build={answers[0]} spec={stepped} onProgress={onProgress} onFinished={onFinished} />);
    await settle();
    expect(screen.getByRole('heading', { name: 'Step 2 of 3: List your shop' })).toBeInTheDocument();
    expect(screen.getByText(/One run builds steps 2 to 3; step 1 of 3 is live\. Running for .*Your app stays live meanwhile\./)).toBeInTheDocument();
    expect(onProgress).not.toHaveBeenCalled();
    await advance(POLL_MS);
    expect(onProgress).not.toHaveBeenCalled();
    // Step 2 live: the run is at step 3.
    await advance(POLL_MS);
    expect(screen.getByRole('heading', { name: 'Step 3 of 3: The admin page' })).toBeInTheDocument();
    expect(screen.getByText(/steps 1 to 2 of 3 are live\./)).toBeInTheDocument();
    expect(onProgress).toHaveBeenCalledTimes(1);
    expect(onProgress.mock.calls[0][0]).toMatchObject({ live_through: 2, step: 3 });
    await advance(POLL_MS);
    expect(onProgress).toHaveBeenCalledTimes(1);
    // Step 3 live.
    await advance(POLL_MS);
    expect(onProgress).toHaveBeenCalledTimes(2);
    expect(screen.getByText(/all 3 steps are live\./)).toBeInTheDocument();
    await advance(POLL_MS);
    expect(onFinished).toHaveBeenCalledTimes(1);
  });

  it('says a steps run at a fix is fixing, and one at a change is making it', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const stepped = spec({ status: 'accepted', steps: STEPS });
    const fixing = build({ kind: 'steps', first_step: 2, step: 2, task: 'fix', status: 'running', stage: 'run' });
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': json({ build: fixing, events: [] }) });
    const { unmount } = render(<BuildProgress projectId="p1" build={fixing} spec={stepped} />);
    await settle();
    expect(screen.getByRole('heading', { name: 'Fixing step 2 of 3: List your shop' })).toBeInTheDocument();
    expect(screen.getByText(/so the builder is fixing it/)).toBeInTheDocument();
    unmount();
    const changing = build({ kind: 'steps', first_step: 2, step: 3, live_through: 2, task: 'change', task_change_id: 'c1', status: 'running', stage: 'run' });
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': json({ build: changing, events: [] }) });
    render(<BuildProgress projectId="p1" build={changing} spec={stepped} />);
    await settle();
    expect(screen.getByRole('heading', { name: 'Making your change' })).toBeInTheDocument();
  });

  it('counts the wait for a design as writing the app', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const waiting = build({ step: 1, status: 'queued', stage: 'go' });
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': json({ build: waiting, events: [] }) });
    render(<BuildProgress projectId="p1" build={waiting} spec={spec({ status: 'accepted', steps: STEPS })} />);
    await settle();
    expect(step('Setting up your project')).toHaveClass('is-done');
    expect(step('Getting the builder ready')).toHaveClass('is-done');
    expect(step('Writing your app')).toHaveClass('is-active');
  });
});

describe('the live view', () => {
  const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';
  const designed = (o = {}) => spec({ status: 'accepted', steps: STEPS, design: { message_id: 42 }, ...o });
  const act_ = (id, words, o = {}) => ({ id, build_id: 'b1', at: '2026-11-26T08:00:00Z', step: 1, words, ...o });
  const feedWords = () =>
    within(screen.getByRole('list', { name: 'What the builder is doing' }))
      .getAllByRole('listitem')
      .map((li) => li.textContent);
  const frames = () => [...document.querySelectorAll('.lb-screen iframe')];

  it("shows what the builder does beside the design being built, and asks for the feed after what it read", async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const running = build({ step: 1, status: 'running', stage: 'run' });
    const answers = [
      { build: running, events: [], activity: [act_(7, 'Reading your plan'), act_(8, 'Designing the Menu page')] },
      { build: running, events: [], activity: [act_(9, 'Running the tests', { done: true })] },
      { build: running, events: [], activity: [] },
    ];
    let n = 0;
    const { calls } = mockFetch({
      'GET /api/projects/p1/builds/b1/events': () => json(answers[Math.min(n++, answers.length - 1)]),
    });
    render(<BuildProgress projectId="p1" build={running} spec={designed()} />);
    await settle();
    expect(feedWords()).toEqual(['Reading your plan', 'Designing the Menu page']);
    // The design being built, in the phone beside it.
    expect(frames()).toHaveLength(1);
    expect(frames()[0]).toHaveAttribute('src', '/api/projects/p1/designs/42');
    expect(screen.getByText('The design being built')).toBeInTheDocument();

    await advance(POLL_MS);
    expect(calls[1].url).toBe('/api/projects/p1/builds/b1/events?after=0&activity_after=8');
    // The new line comes in as the feed plays it out.
    await advance(0);
    expect(feedWords().slice(-1)).toEqual(['Running the tests: done']);
    await advance(POLL_MS);
    expect(calls[2].url).toBe('/api/projects/p1/builds/b1/events?after=0&activity_after=9');
  });

  it("says the build's own stage where the builder is not writing", async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const releasing = build({ step: 1, status: 'running', stage: 'release' });
    mockFetch({
      'GET /api/projects/p1/builds/b1/events': json({ build: releasing, events: [], activity: [act_(1, 'Handing over what it built')] }),
    });
    render(<BuildProgress projectId="p1" build={releasing} spec={designed()} />);
    await settle();
    expect(feedWords()).toEqual(['Handing over what it built', 'Putting it live']);
  });

  it('holds the app in the middle of the loop RAK builds in, the stage it is at lit', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    let at = build({ step: 1, status: 'running', stage: 'run' });
    mockFetch({
      'GET /api/projects/p1/builds/b1/events': () => json({ build: at, events: [], activity: [act_(1, 'Adding the cart')] }),
    });
    const { container } = render(<BuildProgress projectId="p1" build={at} spec={designed()} />);
    await settle();
    const loop = () => within(screen.getByRole('list', { name: 'How RAK builds this step' }));
    const now = () => loop().getAllByRole('listitem').find((li) => li.getAttribute('aria-current') === 'step');
    // Plan and design are done; it is coding.
    expect(now()).toHaveTextContent('Code: Writes the frontend, backend and database, now');
    expect(loop().getByText('Plan').closest('li')).toHaveClass('is-done');
    // The phone is in the middle of the loop, what the builder is doing under it.
    const center = container.querySelector('.sdlc-center');
    expect(center.querySelector('.lb-screen iframe')).toHaveAttribute('src', '/api/projects/p1/designs/42');
    expect(within(center).getByRole('list', { name: 'What the builder is doing' })).toBeInTheDocument();
    expect(center.querySelector('.lb-preview').compareDocumentPosition(center.querySelector('.lb-feed'))).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    // It is kept within the screen, from where it starts.
    expect(container.querySelector('.sdlc-loop').style.getPropertyValue('--loop-above')).toMatch(/^\d+px$/);

    at = build({ step: 1, status: 'running', stage: 'release' });
    await advance(POLL_MS);
    expect(now()).toHaveTextContent('Release: Puts it live on its own servers, now');
    expect(loop().getByText('Test').closest('li')).toHaveClass('is-done');
  });

  it('says how far through the plan it is, and roughly how long is left, from what a step took', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const began = new Date(Date.now() - 4 * 60000).toISOString();
    const second = build({ kind: 'step', step: 2, status: 'running', stage: 'run' });
    let pace = { step_seconds: 600, step_started_at: began };
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': () => json({ build: second, events: [], pace }) });
    const { unmount } = render(<BuildProgress projectId="p1" build={second} spec={designed()} />);
    await settle();
    expect(screen.getByRole('list', { name: "Your plan's steps: 1 of 3 live" })).toBeInTheDocument();
    expect(screen.getByText('Step 2 of 3')).toBeInTheDocument();
    expect(screen.getByText('About 6 minutes left')).toBeInTheDocument();
    unmount();

    // With no step built before to go by, it says nothing of time.
    pace = { step_started_at: began };
    render(<BuildProgress projectId="p1" build={second} spec={designed()} />);
    await settle();
    expect(screen.queryByText(/left$/)).not.toBeInTheDocument();
    expect(screen.queryByText('Nearly there')).not.toBeInTheDocument();
  });

  it('shows the live app once a version is live, loads it again as each step goes live, and says so for a moment', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const stepped = designed();
    const at = (o) => build({ kind: 'steps', first_step: 2, step: 2, task: 'step', status: 'running', stage: 'run', ...o });
    const answers = [
      { build: at({}), events: [], live_url: LIVE, live_frame: true },
      { build: at({ step: 3, live_through: 2 }), events: [{ id: 5, stage: 'smoke', message: `Step 2 of 3, List your shop, is live at ${LIVE}.` }], live_url: LIVE, live_frame: true },
      { build: at({ step: 3, live_through: 2 }), events: [], live_url: LIVE, live_frame: true },
    ];
    let n = 0;
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': () => json(answers[Math.min(n++, answers.length - 1)]) });
    render(<BuildProgress projectId="p1" build={answers[0].build} spec={stepped} />);
    await settle();
    expect(frames()).toHaveLength(1);
    expect(frames()[0]).toHaveAttribute('src', `${LIVE}/`);
    expect(screen.getByText('Your app, live')).toBeInTheDocument();
    fireEvent.load(frames()[0]);
    expect(within(document.querySelector('.lb-moment-slot')).queryByText(/is live/)).not.toBeInTheDocument();

    await advance(POLL_MS);
    // Step 2 went live: said over the phone, and the app is loaded again.
    expect(document.querySelector('.lb-moment-slot')).toHaveTextContent('Step 2 is live');
    expect(frames()).toHaveLength(2);
    fireEvent.load(frames()[1]);
    expect(frames()).toHaveLength(1);

    // Said once, for a while.
    await advance(POLL_MS);
    expect(document.querySelector('.lb-moment-slot')).toHaveTextContent('Step 2 is live');
    await advance(MOMENT_MS);
    expect(document.querySelector('.lb-moment-slot')).toBeEmptyDOMElement();
    expect(frames()).toHaveLength(1);
  });

  it("says the first version is live when the app's address comes, and a change when it goes live", async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const first = build({ step: 1, status: 'running', stage: 'smoke' });
    const answers = [
      { build: first, events: [] },
      { build: first, events: [], live_url: LIVE, live_frame: false },
    ];
    let n = 0;
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': () => json(answers[Math.min(n++, answers.length - 1)]) });
    const { unmount } = render(<BuildProgress projectId="p1" build={first} spec={designed()} />);
    await settle();
    expect(screen.getByText('The design being built')).toBeInTheDocument();
    await advance(POLL_MS);
    expect(document.querySelector('.lb-moment-slot')).toHaveTextContent('Step 1 is live');
    // An app that does not let RAK show it: the design stays, with a link to the app.
    expect(frames()[0]).toHaveAttribute('src', '/api/projects/p1/designs/42');
    expect(screen.getByRole('link', { name: /Open your app/ })).toHaveAttribute('href', `${LIVE}/`);
    unmount();

    const changing = build({ kind: 'steps', first_step: 2, step: 3, live_through: 2, task: 'change', task_change_id: 'c1', status: 'running', stage: 'smoke' });
    const changed = [
      { build: changing, events: [], live_url: LIVE, live_frame: true },
      { build: changing, events: [{ id: 9, stage: 'smoke', message: `The change is live at ${LIVE}.` }], live_url: LIVE, live_frame: true },
    ];
    n = 0;
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': () => json(changed[Math.min(n++, changed.length - 1)]) });
    render(<BuildProgress projectId="p1" build={changing} spec={designed()} />);
    await settle();
    await advance(POLL_MS);
    expect(document.querySelector('.lb-moment-slot')).toHaveTextContent('Your change is live');
  });

  it('tells each going-live once, however many reads say it, and a step by what the run put live', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const at = (o) => build({ kind: 'steps', first_step: 2, step: 2, task: 'step', status: 'running', stage: 'run', ...o });
    // Step 2 is put live; its event is read a poll later, when the run is at a change.
    const answers = [
      { build: at({}), events: [], live_url: LIVE, live_frame: true },
      { build: at({ step: 3, live_through: 2, task: 'change', task_change_id: 'c1' }), events: [], live_url: LIVE, live_frame: true },
      {
        build: at({ step: 3, live_through: 2, task: 'change', task_change_id: 'c1' }),
        events: [{ id: 5, stage: 'smoke', message: `Step 2 of 3, List your shop, is live at ${LIVE}.` }],
        live_url: LIVE,
        live_frame: true,
      },
    ];
    let n = 0;
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': () => json(answers[Math.min(n++, answers.length - 1)]) });
    render(<BuildProgress projectId="p1" build={answers[0].build} spec={designed()} />);
    await settle();
    fireEvent.load(frames()[0]);
    await advance(POLL_MS);
    expect(document.querySelector('.lb-moment-slot')).toHaveTextContent('Step 2 is live');
    fireEvent.load(frames()[1]);
    await advance(MOMENT_MS);
    expect(document.querySelector('.lb-moment-slot')).toBeEmptyDOMElement();
    expect(frames()).toHaveLength(1);
  });

  it("tells the first version once, whether its address or its line is read first", async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const first = build({ step: 1, status: 'running', stage: 'smoke' });
    const answers = [
      { build: first, events: [] },
      { build: first, events: [], live_url: LIVE },
      { build: first, events: [{ id: 3, stage: 'done', message: `Step 1 of 3, Browse shops, is live at ${LIVE}.` }], live_url: LIVE },
    ];
    let n = 0;
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': () => json(answers[Math.min(n++, answers.length - 1)]) });
    render(<BuildProgress projectId="p1" build={first} spec={designed()} />);
    await settle();
    await advance(POLL_MS);
    expect(document.querySelector('.lb-moment-slot')).toHaveTextContent('Step 1 is live');
    await advance(MOMENT_MS - POLL_MS);
    await advance(POLL_MS);
    // The line came: no second moment.
    expect(document.querySelector('.lb-moment-slot')).toBeEmptyDOMElement();
  });

  it("keeps what the builder did, without the phone, once the build has ended", async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const done = build({ status: 'succeeded', stage: 'done' });
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': json({ build: done, events: [], activity: [act_(1, 'Designing the Menu page')] }) });
    render(<BuildProgress projectId="p1" build={done} spec={designed()} />);
    await settle();
    expect(within(screen.getByRole('list', { name: 'What the builder did' })).getByText('Designing the Menu page')).toBeInTheDocument();
    expect(frames()).toHaveLength(0);
  });
});
