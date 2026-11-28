import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import { USER, build, json, message, mockFetch, project, renderApp, spec } from '../../test/helpers.jsx';
import { getMessagesAfter } from '../../api/rak.js';
import { NOTICE_POLL_MS } from './Chat.jsx';

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';

/** A notice as the orchestrator keeps one. */
function notice(id, sentence, data = {}) {
  return message(id, {
    kind: 'notice',
    text: sentence,
    data: { event: 'live', build_id: 'b1', build_kind: 'initial', step: 1, steps: 4, title: 'See our work', url: LIVE, sentence, ...data },
  });
}

const STEP1 = `Step 1 of 4, See our work and book a cut, is live: ${LIVE}. Now building step 2 of 4: Full gallery of our work.`;

const HELLO = [message(1, { role: 'user', text: 'I run a salon.' }), message(2, { text: 'Lovely, a few questions.' })];

/** The transcript, and the notices after a point, as the backend answers them. */
function transcript(saved, { notices = () => [] } = {}) {
  return (call) => {
    const q = new URL(call.url, 'http://rak.test').searchParams;
    if (!q.has('after') && !q.has('kind')) return json({ messages: saved });
    const after = Number(q.get('after') || 0);
    const list = notices().filter((m) => m.id > after && (!q.get('kind') || m.kind === q.get('kind')));
    return json({ messages: list, more: false });
  };
}

// The chat's items, as their words, in the order shown.
function shown(log) {
  return within(log)
    .getAllByRole('article')
    .map((a) => a.textContent);
}

async function settle() {
  for (let i = 0; i < 5; i++) {
    await act(async () => {
      await new Promise((resolve) => setImmediate(resolve));
    });
  }
}

describe('the notices RAK writes in the chat', () => {
  it('shows a notice as a status line, its link a button', async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ project: project({ status: 'changing', live_url: LIVE }), builds: [] }),
      'GET /api/projects/p1/messages': transcript([...HELLO, notice(3, STEP1)]),
    });
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    const line = await within(log).findByRole('article', { name: 'From RAK' });
    expect(line).toHaveTextContent('Step 1 of 4, See our work and book a cut, is live:');
    expect(line).toHaveTextContent('Now building step 2 of 4: Full gallery of our work.');
    expect(line).toHaveAttribute('data-notice-event', 'live');
    expect(within(line).getByText('Live')).toBeInTheDocument();
    const open = within(line).getByRole('link', { name: /Open your app/ });
    expect(open).toHaveAttribute('href', `${LIVE}/`);
    expect(open).toHaveAttribute('target', '_blank');
    expect(open).toHaveAttribute('rel', 'noopener noreferrer');
    // The address in the sentence is a link too, shown without its scheme.
    expect(within(line).getByRole('link', { name: 'web-rosies-bakery.prod-802407c6.inframan.live' })).toHaveAttribute('href', `${LIVE}/`);
    // Not the planner's message, and not the customer's.
    expect(within(log).getAllByRole('article', { name: 'The planner' })).toHaveLength(1);
  });

  it('says an app moved onto RAK’s engine, its link a button', async () => {
    const moved = notice(3, `RAK moved your app onto its new engine: it works as before, with all its data, at ${LIVE}. Its admin is at ${LIVE}/admin.`, {
      event: 'moved',
      build_kind: 'move_to_engine',
      step: 0,
      steps: 0,
      title: '',
    });
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ project: project({ status: 'live', live_url: LIVE }), builds: [] }),
      'GET /api/projects/p1/messages': transcript([...HELLO, moved]),
    });
    renderApp('/projects/p1');
    const line = await within(await screen.findByRole('log')).findByRole('article', { name: 'From RAK' });
    expect(line).toHaveClass('is-ok');
    expect(within(line).getByText('Moved')).toBeInTheDocument();
    expect(line).toHaveTextContent('it works as before, with all its data');
    expect(within(line).getByRole('link', { name: /Open your app/ })).toHaveAttribute('href', `${LIVE}/`);
  });

  it('shows a failure calmly, with no link where nothing is live', async () => {
    const failed = notice(3, 'Your app did not go live: The builder could not be released. Nothing is live yet; tell the planner, and it can help you try again.', {
      event: 'failed',
      url: undefined,
    });
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ project: project({ status: 'failed' }), builds: [] }),
      'GET /api/projects/p1/messages': transcript([...HELLO, failed]),
    });
    renderApp('/projects/p1');
    const line = await within(await screen.findByRole('log')).findByRole('article', { name: 'From RAK' });
    expect(line).toHaveClass('is-err');
    expect(within(line).getByText('Didn’t go live')).toBeInTheDocument();
    expect(within(line).queryByRole('link')).not.toBeInTheDocument();
  });

  it('a notice written as the build ends appears without a reload, once, in its place', async () => {
    const running = build({ status: 'running', stage: 'smoke' });
    const done = build({ status: 'succeeded', stage: 'done' });
    let ended = false;
    let kept = [];
    const { calls } = mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': () =>
        ended
          ? json({ project: project({ status: 'changing', live_url: LIVE }), spec: spec({ status: 'accepted' }), builds: [done] })
          : json({ project: project({ status: 'building' }), spec: spec({ status: 'accepted' }), build: running, builds: [running] }),
      'GET /api/projects/p1/messages': transcript(HELLO, { notices: () => kept }),
      'GET /api/projects/p1/builds/b1/events': () => {
        // The build ends with its notice, in one write.
        ended = true;
        kept = [notice(3, STEP1)];
        return json({ build: done, events: [] });
      },
    });
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    const line = await within(log).findByRole('article', { name: 'From RAK' });
    expect(line).toHaveTextContent('Now building step 2 of 4');
    // After the conversation, as it was kept.
    expect(shown(log).at(-1)).toContain('Step 1 of 4, See our work and book a cut, is live');
    // The transcript was read once; the notices after the newest message it had.
    expect(calls.filter((c) => c.url === '/api/projects/p1/messages')).toHaveLength(1);
    const reads = calls.filter((c) => c.url.startsWith('/api/projects/p1/messages?'));
    expect(reads.length).toBeGreaterThan(0);
    expect(reads[0].url).toBe('/api/projects/p1/messages?after=2&kind=notice');
    // A second look finds it again: still one.
    await waitFor(() => expect(calls.filter((c) => c.url.startsWith('/api/projects/p1/messages?'))).toHaveLength(2), { timeout: 4500 });
    await settle();
    expect(within(log).getAllByRole('article', { name: 'From RAK' })).toHaveLength(1);
    // And it is said to a screen reader.
    expect(screen.getByText(STEP1, { selector: '[role="status"]' })).toBeInTheDocument();
  });

  it('looks for notices every 10 seconds while a build runs', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const running = build({ status: 'running', stage: 'run', kind: 'step', step: 2 });
    let kept = [];
    const { calls } = mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({
        project: project({ status: 'changing', live_url: LIVE }),
        spec: spec({ status: 'accepted' }),
        build: running,
        builds: [running],
      }),
      'GET /api/projects/p1/messages': transcript(HELLO, { notices: () => kept }),
      'GET /api/projects/p1/builds/b1/events': json({ build: running, events: [] }),
    });
    renderApp('/projects/p1');
    await settle();
    const log = screen.getByRole('log');
    expect(within(log).queryByRole('article', { name: 'From RAK' })).not.toBeInTheDocument();
    expect(NOTICE_POLL_MS).toBe(10000);
    const looks = () => calls.filter((c) => c.url.startsWith('/api/projects/p1/messages?')).length;
    expect(looks()).toBe(0);
    kept = [notice(3, 'Your change is live: ' + LIVE + '. Now building step 3 of 4: Prices.', { event: 'change_live', step: 0 })];
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NOTICE_POLL_MS);
    });
    await settle();
    expect(looks()).toBe(1);
    expect(within(log).getByRole('article', { name: 'From RAK' })).toHaveTextContent('Your change is live');
    // The next look asks after it, and finds nothing new.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(NOTICE_POLL_MS);
    });
    await settle();
    expect(calls.filter((c) => c.url.startsWith('/api/projects/p1/messages?')).at(-1).url).toBe('/api/projects/p1/messages?after=3&kind=notice');
    expect(within(log).getAllByRole('article', { name: 'From RAK' })).toHaveLength(1);
  });

  it('a notice already shown is not shown twice', async () => {
    const running = build({ status: 'running', stage: 'smoke' });
    const done = build({ status: 'succeeded', stage: 'done' });
    const n3 = notice(3, STEP1);
    const { calls } = mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ project: project({ status: 'building' }), spec: spec({ status: 'accepted' }), build: running, builds: [running] }),
      // The transcript has it already; the notices read after say it again.
      'GET /api/projects/p1/messages': (call) =>
        call.url.includes('?') ? json({ messages: [n3], more: false }) : json({ messages: [...HELLO, n3] }),
      'GET /api/projects/p1/builds/b1/events': json({ build: done, events: [] }),
    });
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    await within(log).findByRole('article', { name: 'From RAK' });
    await waitFor(() => expect(calls.some((c) => c.url.startsWith('/api/projects/p1/messages?'))).toBe(true));
    await settle();
    expect(within(log).getAllByRole('article', { name: 'From RAK' })).toHaveLength(1);
  });
});

describe('the notices API', () => {
  it('asks for the messages after one, of a kind', async () => {
    const { calls } = mockFetch({
      'GET /api/projects/p1/messages': json({ messages: [notice(9, 'Live.')], more: true }),
    });
    expect(await getMessagesAfter('p1', 7, { kind: 'notice' })).toEqual({ messages: [notice(9, 'Live.')], more: true });
    expect(calls[0].url).toBe('/api/projects/p1/messages?after=7&kind=notice');
    await getMessagesAfter('p1', -3);
    expect(calls[1].url).toBe('/api/projects/p1/messages?after=0');
  });
});
