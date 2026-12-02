import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { STEPS, USER, atPhoneWidth, build, json, mockFetch, project, renderApp, spec } from '../../test/helpers.jsx';
import { getProject, resumeBuild } from '../../api/rak.js';

// A first build that stopped part-way, step 1 live and step 2 failed (a
// cluster that could not be reached): its home's failure card has Try again
// from step 2 (api/internal/web/first_build_resume.go).

const LIVE = 'https://web-schoolsaathi.prod.inframan.live';
const STEP1 = build({ id: 'b1', kind: 'initial', step: 1, status: 'succeeded', stage: 'done', created_at: '2026-11-25T08:00:00Z' });
const STEP2 = build({
  id: 'b2',
  kind: 'step',
  step: 2,
  status: 'failed',
  stage: 'run',
  error: 'The run could not be started: connect to the cluster: i/o timeout',
  created_at: '2026-11-25T09:00:00Z',
});
const AGAIN = build({ id: 'b3', kind: 'step', step: 2, status: 'queued', stage: 'repo', created_at: '2026-11-25T10:00:00Z' });

function stopped(extra = {}) {
  return {
    project: project({ status: 'live', live_url: LIVE }),
    spec: spec({ status: 'accepted', steps: STEPS }),
    builds: [STEP2, STEP1],
    first_build_resume: { step: 2, steps: 3 },
    ...extra,
  };
}

function routes(get, extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': get,
    'GET /api/projects/p1/messages': json({ messages: [] }),
    'GET /api/projects/p1/builds/b2/events': json({ build: STEP2, events: [] }),
    'GET /api/projects/p1/builds/b3/events': json({ build: AGAIN, events: [] }),
    ...extra,
  };
}

const home = () => screen.findByRole('region', { name: 'Home' });

beforeEach(() => {
  localStorage.clear();
  atPhoneWidth(390);
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe('Try again from step N, on a first build that stopped', () => {
  it('builds the step again, pending while it is asked for, and reads the project again', async () => {
    let reads = 0;
    let answer;
    const posted = new Promise((resolve) => {
      answer = resolve;
    });
    const { calls } = mockFetch(
      routes(
        () => {
          reads += 1;
          return reads === 1 ? json(stopped()) : json(stopped({ build: AGAIN, builds: [AGAIN, STEP2, STEP1], first_build_resume: null }));
        },
        { 'POST /api/projects/p1/build/resume': () => posted },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const h = within(await home());
    expect(await h.findByRole('heading', { name: 'The last build didn’t finish' })).toBeInTheDocument();
    // What else to do stays as it was.
    expect(h.getByRole('button', { name: 'Tell the planner' })).toBeInTheDocument();
    const again = h.getByRole('button', { name: 'Try again from step 2' });
    expect(again.className).toContain('btn-primary');

    await user.click(again);
    await waitFor(() => expect(again).toBeDisabled());
    expect(again).toHaveAttribute('aria-busy', 'true');
    answer(json({ build: AGAIN }, { status: 202 }));

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Try again from step 2' })).not.toBeInTheDocument());
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/build/resume');
    expect(post.headers.get('X-RAK')).toBe('1');
    await waitFor(() => expect(reads).toBeGreaterThan(1));
    expect(screen.queryByRole('heading', { name: 'The last build didn’t finish' })).not.toBeInTheDocument();
  });

  it('a refusal says why, in place, and the button can be pressed again', async () => {
    mockFetch(
      routes(json(stopped()), {
        'POST /api/projects/p1/build/resume': json(
          { error: 'A build of this project is running: wait for it to finish.', code: 'build_running' },
          { status: 409 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const h = within(await home());
    const again = await h.findByRole('button', { name: 'Try again from step 2' });
    await user.click(again);
    expect(await h.findByRole('alert')).toHaveTextContent('A build of this project is running: wait for it to finish.');
    expect(h.getByRole('button', { name: 'Try again from step 2' })).toBeEnabled();
  });

  it('is not there where the read has no build to try again', async () => {
    mockFetch(routes(json(stopped({ first_build_resume: undefined }))));
    renderApp('/projects/p1');
    const h = within(await home());
    expect(await h.findByRole('heading', { name: 'The last build didn’t finish' })).toBeInTheDocument();
    expect(h.getByRole('button', { name: 'Tell the planner' })).toBeInTheDocument();
    expect(h.queryByRole('button', { name: /Try again/ })).not.toBeInTheDocument();
  });
});

describe('the try again api', () => {
  it('reads first_build_resume with the project, and posts the try again with X-RAK', async () => {
    const { calls } = mockFetch({
      'GET /api/projects/p1': json(stopped()),
      'GET /api/projects/p2': json({ project: project({ id: 'p2' }), builds: [] }),
      'POST /api/projects/p1/build/resume': json({ build: AGAIN }, { status: 202 }),
    });
    expect((await getProject('p1')).firstBuildResume).toEqual({ step: 2, steps: 3 });
    expect((await getProject('p2')).firstBuildResume).toBeNull();
    expect((await resumeBuild('p1')).build.id).toBe('b3');
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/build/resume');
    expect(post.headers.get('X-RAK')).toBe('1');
  });
});
