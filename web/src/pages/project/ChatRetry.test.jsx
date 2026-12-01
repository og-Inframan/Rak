import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, event, json, mockFetch, project, renderApp, sse } from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const ASK = { id: 3, project_id: 'p1', role: 'user', text: 'I run a bakery.', created_at: '2026-11-25T08:01:00Z' };
const STEP = { id: 4, project_id: 'p1', role: 'tool', text: 'Looked at your project', created_at: '2026-11-25T08:01:02Z' };
const ANSWER = { id: 5, project_id: 'p1', role: 'assistant', text: 'A first answer.', created_at: '2026-11-25T08:01:05Z' };

function routes({ messages, retry, extra = {} } = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': json({ project: project(), builds: [] }),
    'GET /api/projects/p1/messages': json({
      messages: messages ?? [
        { id: 1, project_id: 'p1', role: 'user', text: 'Hello', created_at: '2026-11-25T08:00:00Z' },
        { id: 2, project_id: 'p1', role: 'assistant', text: 'Hi! What do you do?', created_at: '2026-11-25T08:00:05Z' },
        ASK,
        STEP,
        ANSWER,
      ],
    }),
    'GET /api/projects/p1/retry': json({ retry: retry === undefined ? { message_id: 3, reply_id: 5, allowed: true } : retry }),
    ...extra,
  };
}

async function openChat() {
  renderApp('/projects/p1');
  const log = await screen.findByRole('log');
  await within(log).findByText('A first answer.', {}, { timeout: 3000 }).catch(() => null);
  return log;
}

describe('the Retry of the last exchange', () => {
  it("sits under the planner's last answer alone, and streams the new answer in its place", async () => {
    const stream = sse(
      [
        event('retry', { retry: { id: 9, message_id: 3, by_admin: false }, message: ASK, replaced: [4, 5] }),
        event('tool', { tool: 'rak_get_project', summary: 'Read the plan again' }),
        event('text', { delta: 'A better ' }),
        event('text', { delta: 'answer.' }),
        event('credits', { balance: 7.9, balance_words: '7.9' }),
        event('done', { message: { id: 7, project_id: 'p1', role: 'assistant', text: 'A better answer.' } }),
      ],
      { gated: true },
    );
    const { calls } = mockFetch(routes({ extra: { 'POST /api/projects/p1/messages/retry': () => stream.response } }));
    const user = userEvent.setup();
    const log = await openChat();

    // One Retry, under the last answer: none under the earlier one.
    const answer = (await within(log).findByText('A first answer.')).closest('article');
    const retry = await within(answer).findByRole('button', { name: 'Retry' });
    expect(within(log).getAllByRole('button', { name: 'Retry' })).toHaveLength(1);
    const earlier = within(log).getByText('Hi! What do you do?').closest('article');
    expect(within(earlier).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();

    await user.click(retry);
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/messages/retry');
    expect(post.body).toEqual({ message_id: 3 });
    expect(post.headers.get('X-RAK')).toBe('1');
    // Asked, not begun: the answer is still shown, its Retry busy.
    expect(within(log).getByText('A first answer.')).toBeInTheDocument();
    expect(within(log).getByRole('button', { name: 'Retrying…' })).toBeDisabled();

    // Begun: the answer it replaces leaves, its step with it, and the
    // customer's message stays, once.
    await act(async () => stream.gate());
    await waitFor(() => expect(within(log).queryByText('A first answer.')).not.toBeInTheDocument());
    expect(within(log).queryByText('Looked at your project')).not.toBeInTheDocument();
    expect(within(log).getAllByText('I run a bakery.')).toHaveLength(1);
    expect(within(log).queryByRole('button', { name: /Retry/ })).not.toBeInTheDocument();
    // The project beside the chat is read again (what the answer proposed is set aside).
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.url === '/api/projects/p1').length).toBe(2));

    await act(async () => stream.gate());
    expect(await within(log).findByText('Read the plan again')).toBeInTheDocument();
    await act(async () => stream.gate());
    await act(async () => stream.gate());
    expect(await within(log).findByText('A better answer.')).toBeInTheDocument();
    await act(async () => stream.gate());
    await act(async () => stream.gate());
    // Done: the Retry is read again.
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/projects/p1/retry').length).toBeGreaterThanOrEqual(2));
    expect(within(log).getByText('A better answer.')).toBeInTheDocument();
  });

  it("sits under the customer's message where no answer came", async () => {
    mockFetch(
      routes({
        messages: [
          ASK,
          { id: 4, project_id: 'p1', role: 'system', text: 'The planner could not answer: It stopped.', created_at: '2026-11-25T08:01:05Z' },
        ],
        retry: { message_id: 3, reply_id: 0, allowed: true },
      }),
    );
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    const message = (await within(log).findByText('I run a bakery.')).closest('article');
    expect(await within(message).findByRole('button', { name: 'Retry' })).toBeInTheDocument();
  });

  it("says why where it can't be asked again, and offers no button", async () => {
    const why = "Your app is being built from this answer, so the answer can't be asked again. Once it's built, send a new message to change it.";
    mockFetch(routes({ retry: { message_id: 3, reply_id: 5, allowed: false, code: 'answer_building', reason: why } }));
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    const answer = (await within(log).findByText('A first answer.')).closest('article');
    expect(await within(answer).findByText(why)).toBeInTheDocument();
    expect(within(log).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
  });

  it('offers none where the api says nothing of it', async () => {
    mockFetch({ ...routes(), 'GET /api/projects/p1/retry': json({ error: 'down', code: 'internal' }, { status: 500 }) });
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    await within(log).findByText('A first answer.');
    await new Promise((r) => setTimeout(r, 50));
    expect(within(log).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
  });

  it('keeps the answer and says why where the retry is refused', async () => {
    const { calls } = mockFetch(
      routes({
        extra: {
          'POST /api/projects/p1/messages/retry': json(
            { error: 'The planner is already answering your last message again. Wait for its answer.', code: 'retry_running' },
            { status: 409 },
          ),
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    const answer = (await within(log).findByText('A first answer.')).closest('article');
    await user.click(await within(answer).findByRole('button', { name: 'Retry' }));
    expect(await within(log).findByText('The planner is already answering your last message again. Wait for its answer.')).toBeInTheDocument();
    expect(within(log).getByText('A first answer.')).toBeInTheDocument();
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1);
  });

  it('takes the cards of the answer it replaces away with it', async () => {
    const palettes = {
      id: 6,
      project_id: 'p1',
      role: 'assistant',
      kind: 'palettes',
      text: 'Palettes',
      data: {
        palettes: [
          {
            name: 'Sunrise',
            mood: 'Warm',
            colors: { background: '#fff8f0', surface: '#ffffff', text: '#2b1d14', muted: '#7a6a5d', primary: '#c2410c', accent: '#0f766e' },
            fonts: { heading: 'Fraunces', body: 'Inter' },
          },
        ],
      },
      created_at: '2026-11-25T08:01:04Z',
    };
    const stream = sse([
      event('retry', { retry: { id: 9, message_id: 3 }, message: ASK, replaced: [4, 5, 6] }),
      event('text', { delta: 'No palettes this time.' }),
      event('done', { message: { id: 8, project_id: 'p1', role: 'assistant', text: 'No palettes this time.' } }),
    ]);
    mockFetch(
      routes({
        messages: [ASK, STEP, palettes, ANSWER],
        extra: { 'POST /api/projects/p1/messages/retry': () => stream.response },
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    expect(await within(log).findByText('Sunrise')).toBeInTheDocument();
    const answer = within(log).getByText('A first answer.').closest('article');
    await user.click(await within(answer).findByRole('button', { name: 'Retry' }));
    expect(await within(log).findByText('No palettes this time.')).toBeInTheDocument();
    expect(within(log).queryByText('Sunrise')).not.toBeInTheDocument();
  });

  it('offers none while an answer is being written', async () => {
    const stream = sse(
      [
        event('message', { message: { id: 10, project_id: 'p1', role: 'user', text: 'One more thing' } }),
        event('text', { delta: 'Thinking it over' }),
        event('done', { message: { id: 11, project_id: 'p1', role: 'assistant', text: 'Thinking it over' } }),
      ],
      { gated: true },
    );
    mockFetch(routes({ extra: { 'POST /api/projects/p1/messages': () => stream.response } }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    await within(log).findByRole('button', { name: 'Retry' });
    await user.type(screen.getByLabelText('Message the planner'), 'One more thing{Enter}');
    expect(within(log).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
    await act(async () => stream.gate());
    await act(async () => stream.gate());
    expect(await within(log).findByText('Thinking it over')).toBeInTheDocument();
    expect(within(log).queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
  });
});
