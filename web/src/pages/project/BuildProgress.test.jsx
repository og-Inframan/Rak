import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen, within } from '@testing-library/react';
import BuildProgress, { POLL_MS } from './BuildProgress.jsx';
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
    expect(step('Making your repository')).toHaveClass('is-done');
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
      'Making your repository',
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

  it('counts the wait for a design as writing the app', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const waiting = build({ step: 1, status: 'queued', stage: 'go' });
    mockFetch({ 'GET /api/projects/p1/builds/b1/events': json({ build: waiting, events: [] }) });
    render(<BuildProgress projectId="p1" build={waiting} spec={spec({ status: 'accepted', steps: STEPS })} />);
    await settle();
    expect(step('Making your repository')).toHaveClass('is-done');
    expect(step('Getting the builder ready')).toHaveClass('is-done');
    expect(step('Writing your app')).toHaveClass('is-active');
  });
});
