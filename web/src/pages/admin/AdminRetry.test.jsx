import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { event, json, mockFetch, renderApp, sse } from '../../test/helpers.jsx';
import { BAKERY, adminRoutes } from '../../test/adminFixtures.js';
import { conversationLines } from './AdminProject.jsx';
import { retryWords } from './adminWords.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

function projectBody() {
  return {
    project: { ...BAKERY, cost_micros: 0 },
    spec: null,
    builds: [],
    builds_more: false,
    gallery: null,
    conversation: { messages: 2, customer_messages: 1, conversations: 1 },
    cost_paise: 0,
    test_numbers: [],
    audit: [],
  };
}

const ASK = { id: 1, role: 'user', kind: 'text', text: 'I want cake orders', created_at: '2026-11-21T09:00:00Z' };
const FIRST = { id: 2, role: 'assistant', kind: 'text', text: 'A first answer.', created_at: '2026-11-21T09:01:00Z' };

async function openConversation(user) {
  renderApp('/admin/projects/p1');
  await screen.findByRole('heading', { level: 1, name: "Rosie's Bakery" });
  await user.click(screen.getByRole('button', { name: 'Show conversation' }));
  const dialog = within(screen.getByRole('dialog', { name: 'Read the conversation?' }));
  await user.type(dialog.getByLabelText('Why are you reading it?'), 'She says it stopped');
  await user.click(dialog.getByRole('button', { name: 'Show conversation' }));
  return within(await screen.findByRole('dialog', { name: "Rosie's Bakery: the conversation" }));
}

describe("an admin's Retry of a customer's last message", () => {
  it('asks again for the reason given, streams the answer, then shows the old one replaced and who retried', async () => {
    let retried = false;
    const stream = sse(
      [
        event('retry', { retry: { id: 7, message_id: 1, by_admin: true, admin_email: 'boss@rak.example' }, message: ASK, replaced: [2] }),
        event('text', { delta: 'A better answer.' }),
        event('done', { message: { id: 3, role: 'assistant', text: 'A better answer.' } }),
      ],
      { gated: true },
    );
    const { calls } = mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'POST /api/admin/projects/p1/conversation': () =>
          json(
            retried
              ? {
                  messages: [
                    ASK,
                    { ...FIRST, replaced_at: '2026-11-21T09:05:00Z', replaced_by: 7 },
                    { id: 3, role: 'assistant', kind: 'text', text: 'A better answer.', created_at: '2026-11-21T09:05:10Z' },
                  ],
                  cut: false,
                  retries: [
                    {
                      id: 7,
                      message_id: 1,
                      by_admin: true,
                      admin_email: 'boss@rak.example',
                      after_message_id: 2,
                      status: 'answered',
                      reply_id: 3,
                      cost_paise: 11,
                      started_at: '2026-11-21T09:05:00Z',
                    },
                  ],
                  retry: { message_id: 1, reply_id: 3, allowed: true },
                }
              : { messages: [ASK, FIRST], cut: false, retries: [], retry: { message_id: 1, reply_id: 2, allowed: true } },
          ),
        'POST /api/admin/projects/p1/conversation/retry': () => {
          retried = true;
          return stream.response;
        },
      }),
    );
    const user = userEvent.setup();
    const dialog = await openConversation(user);
    expect(dialog.getByText('A first answer.')).toBeInTheDocument();

    await user.click(dialog.getByRole('button', { name: 'Retry the last message' }));
    const post = calls.find((c) => c.url === '/api/admin/projects/p1/conversation/retry');
    expect(post.body).toEqual({ message_id: 1, reason: 'She says it stopped' });
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(await dialog.findByText('Asking the planner again…')).toBeInTheDocument();
    await act(async () => stream.gate());
    await act(async () => stream.gate());
    expect(await dialog.findByText('A better answer.')).toBeInTheDocument();
    await act(async () => stream.gate());

    // Read again: the old answer marked replaced, the line of who retried,
    // and the new answer.
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/admin/projects/p1/conversation').length).toBe(2));
    const messages = within(await dialog.findByRole('list', { name: 'Messages' }));
    const old = messages.getByText('A first answer.').closest('li');
    await waitFor(() => expect(old).toHaveClass('is-replaced'));
    expect(within(old).getByText('Replaced: the customer no longer sees it')).toBeInTheDocument();
    expect(messages.getByText(/^Retried by boss@rak\.example at .* · RAK paid ₹0\.11$/)).toBeInTheDocument();
    expect(messages.getByText('A better answer.').closest('li')).not.toHaveClass('is-replaced');
  });

  it("says why where it can't be asked again, and offers no button", async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'POST /api/admin/projects/p1/conversation': json({
          messages: [ASK, FIRST],
          cut: false,
          retries: [],
          retry: {
            message_id: 1,
            reply_id: 2,
            allowed: false,
            code: 'answer_building',
            reason: "A build runs from the planner's last answer: it can't be asked again while it runs.",
          },
        }),
      }),
    );
    const user = userEvent.setup();
    const dialog = await openConversation(user);
    expect(dialog.getByText("A build runs from the planner's last answer: it can't be asked again while it runs.")).toBeInTheDocument();
    expect(dialog.queryByRole('button', { name: 'Retry the last message' })).not.toBeInTheDocument();
  });

  it('says a refused retry in place, and keeps the conversation', async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'POST /api/admin/projects/p1/conversation': json({
          messages: [ASK, FIRST],
          cut: false,
          retries: [],
          retry: { message_id: 1, reply_id: 2, allowed: true },
        }),
        'POST /api/admin/projects/p1/conversation/retry': json(
          { error: "The planner is already answering the customer's last message again.", code: 'retry_running' },
          { status: 409 },
        ),
      }),
    );
    const user = userEvent.setup();
    const dialog = await openConversation(user);
    await user.click(dialog.getByRole('button', { name: 'Retry the last message' }));
    expect(await dialog.findByText("The planner is already answering the customer's last message again.")).toBeInTheDocument();
    expect(dialog.getByText('A first answer.')).toBeInTheDocument();
  });
});

describe("an admin's Retry that gets no answer", () => {
  it("says the planner's refusal, and shows the conversation as it is then", async () => {
    let retried = false;
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'POST /api/admin/projects/p1/conversation': () =>
          json({
            messages: retried ? [ASK, { ...FIRST, replaced_at: 'x', replaced_by: 7 }] : [ASK, FIRST],
            cut: false,
            retries: retried ? [{ id: 7, by_admin: true, admin_email: 'boss@rak.example', after_message_id: 2, status: 'failed', started_at: '2026-11-21T09:05:00Z' }] : [],
            retry: { message_id: 1, reply_id: 0, allowed: true },
          }),
        'POST /api/admin/projects/p1/conversation/retry': () => {
          retried = true;
          return sse([
            event('retry', { retry: { id: 7 }, message: ASK, replaced: [2] }),
            event('error', { code: 'planner_unavailable', message: 'The planner could not be reached. Try again in a moment.' }),
          ]).response;
        },
      }),
    );
    const user = userEvent.setup();
    const dialog = await openConversation(user);
    await user.click(dialog.getByRole('button', { name: 'Retry the last message' }));
    expect(await dialog.findByText('The planner could not be reached. Try again in a moment.')).toBeInTheDocument();
    expect(await dialog.findByText(/^Retried by boss@rak\.example at .*: no answer came$/)).toBeInTheDocument();
    expect(dialog.getByRole('button', { name: 'Retry the last message' })).toBeEnabled();
  });
});

describe('the lines of a conversation with retries', () => {
  it("puts each retry after the last message there was as it began, in order, and says who asked", () => {
    const messages = [ASK, { ...FIRST, replaced_at: 'x', replaced_by: 1 }, { id: 3, role: 'assistant', text: 'B' }];
    const retries = [
      { id: 2, by_admin: false, after_message_id: 3, status: 'running', started_at: '2026-11-21T09:10:00Z' },
      { id: 1, by_admin: true, admin_email: 'boss@rak.example', after_message_id: 2, status: 'answered', started_at: '2026-11-21T09:05:00Z' },
    ];
    expect(conversationLines(messages, retries).map((l) => l.key)).toEqual(['m-1', 'm-2', 'r-1', 'm-3', 'r-2']);
    expect(retryWords(retries[0])).toMatch(/^Retried by the customer at .*: the planner is answering$/);
    expect(retryWords({ ...retries[1], status: 'failed' })).toMatch(/^Retried by boss@rak\.example at .*: no answer came$/);
  });
});
