import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, request, setUnauthorizedHandler } from './client.js';
import { getBuildEvents, sendMessage, startBuild } from './rak.js';
import { event, json, mockFetch, sse } from '../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('the api client', () => {
  it('sends X-RAK: 1 and the cookie on a mutation, and not X-RAK on a read', async () => {
    const { calls } = mockFetch({
      'GET /api/projects': json({ projects: [] }),
      'POST /api/projects/p1/build': json({ build: { id: 'b1' } }, { status: 202 }),
    });
    await request('/api/projects');
    await startBuild('p1', 's1');
    expect(calls[0].headers.get('X-RAK')).toBeNull();
    expect(calls[0].init.credentials).toBe('same-origin');
    expect(calls[1].method).toBe('POST');
    expect(calls[1].headers.get('X-RAK')).toBe('1');
    expect(calls[1].headers.get('Content-Type')).toBe('application/json');
    expect(calls[1].init.credentials).toBe('same-origin');
    expect(calls[1].body).toEqual({ spec_id: 's1' });
  });

  it("turns {error, code} into an ApiError with the backend's words", async () => {
    mockFetch({
      'POST /api/projects/p1/build': json({ error: 'A build is already running.', code: 'build_running' }, { status: 409 }),
    });
    const err = await startBuild('p1', 's1').catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err.message).toBe('A build is already running.');
    expect(err.code).toBe('build_running');
    expect(err.status).toBe(409);
  });

  it('hands a 401 to the sign-in handler, unless the caller asked to see it', async () => {
    mockFetch({
      'GET /api/projects': json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 }),
      'GET /api/me': json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 }),
    });
    const handler = vi.fn();
    const off = setUnauthorizedHandler(handler);
    await expect(request('/api/projects')).rejects.toMatchObject({ status: 401, code: 'unauthenticated' });
    expect(handler).toHaveBeenCalledTimes(1);
    await expect(request('/api/me', { allow401: true })).rejects.toMatchObject({ status: 401 });
    expect(handler).toHaveBeenCalledTimes(1);
    off();
  });

  it('asks for build events after the last one seen', async () => {
    const { calls } = mockFetch({
      'GET /api/projects/p1/builds/b1/events': json({ build: { id: 'b1', status: 'running' }, events: [] }),
    });
    await getBuildEvents('p1', 'b1', 41);
    expect(calls[0].url).toBe('/api/projects/p1/builds/b1/events?after=41');
  });
});

describe('sending a message', () => {
  function handlers() {
    return {
      onMessage: vi.fn(),
      onText: vi.fn(),
      onTool: vi.fn(),
      onSpec: vi.fn(),
      onChange: vi.fn(),
      onDone: vi.fn(),
      onError: vi.fn(),
    };
  }

  it('posts the text and reads each event of the answer', async () => {
    const stream = sse([
      event('message', { message: { id: 1, role: 'user', text: 'I run a bakery' } }),
      event('text', { delta: 'Lovely. ' }),
      event('tool', { tool: 'rak_get_project', summary: 'Looked at your project' }),
      // An event split across two chunks.
      'event: text\ndata: {"delta":"What do',
      ' you sell?"}\n\n',
      event('spec', { spec: { id: 's1', version: 1, title: 'Cake orders' } }),
      event('change', { change: { id: 'c1', description: 'Add a menu' } }),
      event('done', { message: { id: 2, role: 'assistant', text: 'Lovely. What do you sell?' } }),
    ]);
    const { calls } = mockFetch({ 'POST /api/projects/p1/messages': () => stream.response });
    const on = handlers();
    const result = await sendMessage('p1', 'I run a bakery', on);

    expect(result).toEqual({ outcome: 'done' });
    expect(calls[0].body).toEqual({ text: 'I run a bakery' });
    expect(calls[0].headers.get('X-RAK')).toBe('1');
    expect(calls[0].headers.get('Accept')).toBe('text/event-stream');
    expect(on.onMessage).toHaveBeenCalledWith({ id: 1, role: 'user', text: 'I run a bakery' });
    expect(on.onText.mock.calls.map((c) => c[0])).toEqual(['Lovely. ', 'What do you sell?']);
    expect(on.onTool).toHaveBeenCalledWith({ tool: 'rak_get_project', summary: 'Looked at your project' });
    expect(on.onSpec).toHaveBeenCalledWith({ id: 's1', version: 1, title: 'Cake orders' });
    expect(on.onChange).toHaveBeenCalledWith({ id: 'c1', description: 'Add a menu' });
    expect(on.onDone).toHaveBeenCalledWith({ id: 2, role: 'assistant', text: 'Lovely. What do you sell?' });
    expect(on.onError).not.toHaveBeenCalled();
  });

  it('says a stream that ends before done or error was cut off', async () => {
    const stream = sse([event('text', { delta: 'Half an' }), 'event: text\ndata: {"delta":" answ']);
    mockFetch({ 'POST /api/projects/p1/messages': () => stream.response });
    const on = handlers();
    expect(await sendMessage('p1', 'Hi', on)).toEqual({ outcome: 'cut' });
    expect(on.onText).toHaveBeenCalledTimes(1);
    expect(on.onDone).not.toHaveBeenCalled();
  });

  it('says a connection that drops mid-answer was cut off', async () => {
    let sent = false;
    const body = new ReadableStream({
      pull(controller) {
        if (!sent) {
          sent = true;
          controller.enqueue(new TextEncoder().encode(event('text', { delta: 'Hello' })));
        } else controller.error(new TypeError('network error'));
      },
    });
    mockFetch({
      'POST /api/projects/p1/messages': () => new Response(body, { headers: { 'Content-Type': 'text/event-stream' } }),
    });
    expect(await sendMessage('p1', 'Hi', handlers())).toEqual({ outcome: 'cut' });
  });

  it('hands an error event its code and message, and reads nothing after it', async () => {
    const stream = sse([
      event('text', { delta: 'Let me' }),
      event('error', { code: 'planner_unavailable', message: 'The planner is busy. Try again in a minute.' }),
      event('text', { delta: 'ignored' }),
    ]);
    mockFetch({ 'POST /api/projects/p1/messages': () => stream.response });
    const on = handlers();
    expect(await sendMessage('p1', 'Hi', on)).toEqual({ outcome: 'error' });
    expect(on.onError).toHaveBeenCalledWith({
      code: 'planner_unavailable',
      message: 'The planner is busy. Try again in a minute.',
    });
    expect(on.onText).toHaveBeenCalledTimes(1);
  });

  it('rejects a refusal before the stream begins, with when to try again', async () => {
    mockFetch({
      'POST /api/projects/p1/messages': json(
        { error: "You've sent 60 messages this hour.", code: 'rate_limited' },
        { status: 429, headers: { 'Retry-After': '120' } },
      ),
    });
    const err = await sendMessage('p1', 'Hi', handlers()).catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 429, code: 'rate_limited', retryAfter: 120 });
  });
});
