import { afterEach, describe, expect, it, vi } from 'vitest';
import { getRetry, retryLastMessage } from './rak.js';
import { retryConversation } from './admin.js';
import { event, json, mockFetch, sse } from '../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('the Retry, as the api answers it', () => {
  it('reads what the api says of the last exchange, and nothing where it says nothing', async () => {
    mockFetch({
      'GET /api/projects/p1/retry': json({ retry: { message_id: 3, reply_id: 5, allowed: false, code: 'answering', reason: 'Wait.' } }),
      'GET /api/projects/p2/retry': json({ retry: null }),
    });
    expect(await getRetry('p1')).toEqual({ message_id: 3, reply_id: 5, allowed: false, code: 'answering', reason: 'Wait.' });
    expect(await getRetry('p2')).toBeNull();
  });

  it('asks again for the last message, and hands on the answer replaced before the new one', async () => {
    const stream = sse([
      event('retry', { retry: { id: 9 }, message: { id: 3 }, replaced: [4, 5, 'x'] }),
      event('text', { delta: 'Again.' }),
      event('done', { message: { id: 7, text: 'Again.' } }),
    ]);
    const { calls } = mockFetch({ 'POST /api/projects/p1/messages/retry': () => stream.response });
    const on = { onRetry: vi.fn(), onText: vi.fn(), onDone: vi.fn() };
    const { outcome } = await retryLastMessage('p1', 3, on);
    expect(outcome).toBe('done');
    expect(calls[0].body).toEqual({ message_id: 3 });
    expect(calls[0].headers.get('X-RAK')).toBe('1');
    expect(on.onRetry).toHaveBeenCalledWith({ retry: { id: 9 }, message: { id: 3 }, replaced: [4, 5] });
    expect(on.onText).toHaveBeenCalledWith('Again.');
    expect(on.onDone).toHaveBeenCalledWith({ id: 7, text: 'Again.' });
  });

  it("asks again as an admin, with the reason, on the admin's route", async () => {
    const stream = sse([event('retry', { replaced: [] }), event('done', { message: { id: 8 } })]);
    const { calls } = mockFetch({ 'POST /api/admin/projects/p1/conversation/retry': () => stream.response });
    const { outcome } = await retryConversation('p1', 3, 'She says it stopped', {});
    expect(outcome).toBe('done');
    expect(calls[0].body).toEqual({ message_id: 3, reason: 'She says it stopped' });
  });

  it('rejects a refusal before the stream with its words', async () => {
    mockFetch({
      'POST /api/projects/p1/messages/retry': json({ error: 'That is no longer your last message.', code: 'not_last' }, { status: 409 }),
    });
    await expect(retryLastMessage('p1', 2, {})).rejects.toMatchObject({ code: 'not_last', message: 'That is no longer your last message.' });
  });
});
