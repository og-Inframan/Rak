import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, event, json, mockFetch, project, renderApp, spec, sse } from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

function routes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': json({ project: project(), builds: [] }),
    'GET /api/projects/p1/messages': json({
      messages: [
        { id: 1, project_id: 'p1', role: 'user', text: 'Hello', created_at: '2026-11-25T08:00:00Z' },
        {
          id: 2,
          project_id: 'p1',
          role: 'assistant',
          text: 'Hi! **What** does your business do?',
          created_at: '2026-11-25T08:00:05Z',
        },
      ],
    }),
    ...extra,
  };
}

describe('the chat', () => {
  it('shows the conversation, with Markdown rendered', async () => {
    mockFetch(routes());
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    expect(await within(log).findByText('Hello')).toBeInTheDocument();
    expect(within(log).getByText('What').tagName).toBe('STRONG');
  });

  it('sends a message and streams the answer in as the planner writes it', async () => {
    const stream = sse(
      [
        event('message', { message: { id: 3, project_id: 'p1', role: 'user', text: 'I run a bakery.' } }),
        event('tool', { tool: 'rak_get_project', summary: 'Looked at your project' }),
        event('text', { delta: 'Lovely! ' }),
        event('text', { delta: 'What do you bake?' }),
        event('spec', { spec: spec() }),
        event('done', { message: { id: 4, project_id: 'p1', role: 'assistant', text: 'Lovely! What do you bake?' } }),
      ],
      { gated: true },
    );
    const { calls } = mockFetch(routes({ 'POST /api/projects/p1/messages': () => stream.response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');

    const box = await screen.findByLabelText('Message the planner');
    await screen.findByText('Hello');
    await user.type(box, 'I run a bakery.{Enter}');

    // The message shows at once, as sending; the box is cleared.
    const log = screen.getByRole('log');
    expect(within(log).getByText('I run a bakery.')).toBeInTheDocument();
    expect(within(log).getByText('Sending…')).toBeInTheDocument();
    expect(box).toHaveValue('');

    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/messages');
    expect(post.body).toEqual({ text: 'I run a bakery.' });
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(post.init.credentials).toBe('same-origin');

    // The customer's message, saved.
    await act(async () => stream.gate());
    await waitFor(() => expect(within(log).queryByText('Sending…')).not.toBeInTheDocument());

    // A tool step is a quiet line.
    await act(async () => stream.gate());
    expect(await within(log).findByText('Looked at your project')).toBeInTheDocument();

    // The words arrive as they are written.
    await act(async () => stream.gate());
    expect(await within(log).findByText('Lovely!')).toBeInTheDocument();
    await act(async () => stream.gate());
    expect(await within(log).findByText('Lovely! What do you bake?')).toBeInTheDocument();

    // The spec is the page's before the answer ends: the side bar says it waits, and the chat opens it.
    await act(async () => stream.gate());
    expect(await screen.findByRole('link', { name: /What we’re building.*waiting for you/ })).toBeInTheDocument();
    expect(within(log).getByText(/Wrote plan v1/)).toBeInTheDocument();
    await user.click(within(log).getByRole('button', { name: 'Review the plan' }));
    expect(screen.getByTestId('location')).toHaveTextContent('/projects/p1/spec');
    const state = document.querySelector('.project-main');
    expect(await within(state).findByRole('heading', { name: 'Cake orders' })).toBeInTheDocument();
    // No Build it: palettes, then a design, come first.
    expect(within(state).queryByRole('button', { name: 'Build it' })).not.toBeInTheDocument();
    expect(within(state).getByText('Palettes come next')).toBeInTheDocument();
    // The conversation goes on beside it, where it was.
    expect(screen.getByRole('log')).toBe(log);

    // Done: the answer stays, and the project is read again.
    await act(async () => stream.gate());
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/projects/p1').length).toBe(2));
    expect(within(log).getByText('Lovely! What do you bake?')).toBeInTheDocument();
    expect(screen.getByText('The planner answered.')).toBeInTheDocument();
  });

  it("shows an error event's words in place, never in an alert", async () => {
    const alert = vi.spyOn(window, 'alert').mockImplementation(() => {});
    const stream = sse([
      event('message', { message: { id: 3, project_id: 'p1', role: 'user', text: 'Hi' } }),
      event('text', { delta: 'Let me look' }),
      event('error', { code: 'planner_unavailable', message: 'The planner is busy right now. Try again in a minute.' }),
    ]);
    mockFetch(routes({ 'POST /api/projects/p1/messages': () => stream.response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');

    const box = await screen.findByLabelText('Message the planner');
    await screen.findByText('Hello');
    await user.type(box, 'Hi{Enter}');

    const note = await screen.findByText('The planner is busy right now. Try again in a minute.');
    expect(note.closest('[role="alert"]')).toBeInTheDocument();
    expect(screen.getByText('Let me look')).toBeInTheDocument();
    expect(alert).not.toHaveBeenCalled();
  });

  it('says so when the answer is cut off, and can read the conversation again', async () => {
    const stream = sse([event('text', { delta: 'Half an' })]);
    const { calls } = mockFetch(routes({ 'POST /api/projects/p1/messages': () => stream.response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const box = await screen.findByLabelText('Message the planner');
    await screen.findByText('Hello');
    await user.type(box, 'Hi{Enter}');
    expect(await screen.findByText(/The connection closed before the planner finished/)).toBeInTheDocument();
    const reads = () => calls.filter((c) => c.method === 'GET' && c.url === '/api/projects/p1/messages').length;
    expect(reads()).toBe(1);
    await user.click(screen.getByRole('button', { name: 'Reload the conversation' }));
    await waitFor(() => expect(reads()).toBe(2));
  });

  it('keeps the text and says why when the message is refused before it is sent', async () => {
    mockFetch(
      routes({
        'POST /api/projects/p1/messages': json(
          { error: "You've sent 60 messages this hour.", code: 'rate_limited' },
          { status: 429, headers: { 'Retry-After': '300' } },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const box = await screen.findByLabelText('Message the planner');
    await screen.findByText('Hello');
    await user.type(box, 'One more thing{Enter}');
    expect(await screen.findByText(/You've sent 60 messages this hour\. Try again in 5 minutes\./)).toBeInTheDocument();
    expect(box).toHaveValue('One more thing');
    expect(within(screen.getByRole('log')).queryByText('One more thing')).not.toBeInTheDocument();
  });

  // A whole spec pasted in fits: the count shows near the limit, and past it
  // the message is held back with what to do.
  it('takes a long message, and says what to do with one too long', async () => {
    const { calls } = mockFetch(routes());
    renderApp('/projects/p1');
    const box = await screen.findByLabelText('Message the planner');
    await screen.findByText('Hello');
    const send = screen.getByRole('button', { name: 'Send' });

    fireEvent.change(box, { target: { value: 'a'.repeat(4500) } });
    expect(screen.getByText('Enter sends · Shift+Enter for a new line')).toBeInTheDocument();
    expect(send).toBeEnabled();

    fireEvent.change(box, { target: { value: 'a'.repeat(18500) } });
    expect(screen.getByText('18,500 of 20,000 characters')).toBeInTheDocument();
    expect(send).toBeEnabled();

    fireEvent.change(box, { target: { value: 'a'.repeat(20001) } });
    expect(
      screen.getByText('Too long to send: 20,001 of 20,000 characters. Cut it down, or send it in two parts.'),
    ).toHaveClass('is-error');
    expect(send).toBeDisabled();
    fireEvent.keyDown(box, { key: 'Enter' });
    expect(calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('sends a 401 to sign in, keeping the page', async () => {
    mockFetch(
      routes({
        'POST /api/projects/p1/messages': json({ error: 'Sign in again.', code: 'unauthenticated' }, { status: 401 }),
        'GET /api/auth/config': json({ google: true, dev_login: false }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const box = await screen.findByLabelText('Message the planner');
    await screen.findByText('Hello');
    await user.type(box, 'Hi{Enter}');
    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent('/signin?next=%2Fprojects%2Fp1'));
    expect(await screen.findByRole('heading', { name: 'Sign in to RAK' })).toBeInTheDocument();
  });
});
