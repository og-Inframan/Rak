import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { GO_LIVE, USER, accountBody, json, mockFetch, project, renderApp } from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

function routes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/account': json(accountBody()),
    'GET /api/projects/p1': json({ project: project({ status: 'live', live_url: 'https://web-rosies-bakery.example.live' }), builds: [] }),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    'GET /api/projects/p1/test-numbers': json({ numbers: [{ phone: '9876543210', created_at: '2026-11-25T08:00:00Z' }], max: 10, phone_codes: false }),
    ...extra,
  };
}

const panel = async () => within(await screen.findByRole('region', { name: 'Test phone numbers' }));

describe('test phone numbers', () => {
  it('lists the numbers on a plan with no phone codes, and says why they are there', async () => {
    mockFetch(routes());
    renderApp('/projects/p1/test-numbers');
    const numbers = await panel();
    expect(numbers.getByText(/Free doesn’t send sign-in codes by text message/)).toBeInTheDocument();
    expect(numbers.getByRole('link', { name: 'Go Live sends real codes by SMS.' })).toHaveAttribute('href', '/pricing');
    const list = within(await numbers.findByRole('list', { name: 'Your test numbers' }));
    expect(list.getByText('9876543210')).toBeInTheDocument();
  });

  it('adds a number with its own code, and shows the code once', async () => {
    const { calls } = mockFetch(
      routes({
        'POST /api/projects/p1/test-numbers': (call) =>
          json({ phone: '9123456780', code: call.body.code, created_at: '2026-11-25T09:00:00Z' }, { status: 201 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/test-numbers');
    const numbers = await panel();
    await numbers.findByText('9876543210');
    await user.type(numbers.getByLabelText('Phone number'), '+91 91234 56780');
    await user.type(numbers.getByLabelText('Its code (optional)'), '27a1828');
    await user.click(numbers.getByRole('button', { name: 'Add number' }));

    expect(calls.find((c) => c.method === 'POST').body).toEqual({ phone: '+91 91234 56780', code: '271828' });
    const shown = await numbers.findByRole('status');
    expect(shown).toHaveTextContent('The code for 9123456780 is');
    expect(within(shown).getByText('271828')).toBeInTheDocument();
    expect(shown).toHaveTextContent('it is shown only this once');
    expect(within(numbers.getByRole('list', { name: 'Your test numbers' })).getByText('9123456780')).toBeInTheDocument();
    // Done puts it away: it is not shown again.
    await user.click(within(shown).getByRole('button', { name: 'Done' }));
    expect(numbers.queryByText('271828')).not.toBeInTheDocument();
    expect(numbers.getByLabelText('Phone number')).toHaveValue('');
  });

  it('without a code, RAK picks one', async () => {
    const { calls } = mockFetch(
      routes({ 'POST /api/projects/p1/test-numbers': json({ phone: '9123456780', code: '640392', created_at: 'x' }, { status: 201 }) }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/test-numbers');
    const numbers = await panel();
    await numbers.findByText('9876543210');
    await user.type(numbers.getByLabelText('Phone number'), '9123456780');
    await user.click(numbers.getByRole('button', { name: 'Add number' }));
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ phone: '9123456780' });
    expect(within(await numbers.findByRole('status')).getByText('640392')).toBeInTheDocument();
  });

  it("a code too easy to guess, or a number that isn't one, is said under its field", async () => {
    let n = 0;
    mockFetch(
      routes({
        'POST /api/projects/p1/test-numbers': () =>
          n++ === 0
            ? json({ error: 'Pick a code that is harder to guess than 123456.', code: 'weak_code' }, { status: 400 })
            : json({ error: 'That isn’t a mobile number RAK can read.', code: 'invalid_phone' }, { status: 400 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/test-numbers');
    const numbers = await panel();
    await numbers.findByText('9876543210');
    const code = numbers.getByLabelText('Its code (optional)');
    await user.type(numbers.getByLabelText('Phone number'), '9123456780');
    await user.type(code, '12345');
    await user.click(numbers.getByRole('button', { name: 'Add number' }));
    // Five digits is not a code: said before anything is sent.
    expect(code).toHaveAccessibleDescription('A code is six digits.');
    await user.type(code, '6');
    await user.click(numbers.getByRole('button', { name: 'Add number' }));
    await waitFor(() => expect(code).toHaveAccessibleDescription('Pick a code that is harder to guess than 123456.'));
    expect(code).toHaveAttribute('aria-invalid', 'true');

    await user.clear(code);
    await user.click(numbers.getByRole('button', { name: 'Add number' }));
    const phone = numbers.getByLabelText('Phone number');
    await waitFor(() => expect(phone).toHaveAccessibleDescription('That isn’t a mobile number RAK can read.'));
  });

  it('removes a number', async () => {
    const { calls } = mockFetch(routes({ 'DELETE /api/projects/p1/test-numbers/9876543210': json(undefined, { status: 204 }) }));
    const user = userEvent.setup();
    renderApp('/projects/p1/test-numbers');
    const numbers = await panel();
    await user.click(await numbers.findByRole('button', { name: 'Remove 9876543210' }));
    await waitFor(() => expect(numbers.queryByText('9876543210')).not.toBeInTheDocument());
    expect(calls.find((c) => c.method === 'DELETE').url).toBe('/api/projects/p1/test-numbers/9876543210');
    expect(numbers.getByText('No test numbers yet.')).toBeInTheDocument();
  });

  it('with every number made, says to remove one first', async () => {
    const all = Array.from({ length: 10 }, (_, i) => ({ phone: `98765432${String(i).padStart(2, '0')}`, created_at: 'x' }));
    mockFetch(routes({ 'GET /api/projects/p1/test-numbers': json({ numbers: all, max: 10, phone_codes: false }) }));
    renderApp('/projects/p1/test-numbers');
    const numbers = await panel();
    expect(await numbers.findByText('You have all ten test numbers. Remove one to add another.')).toBeInTheDocument();
    expect(numbers.queryByRole('form', { name: 'Add a test number' })).not.toBeInTheDocument();
  });

  it('is not shown on a plan that sends real codes', async () => {
    const { calls } = mockFetch(routes({ 'GET /api/account': json(accountBody({ plan: GO_LIVE })) }));
    renderApp('/projects/p1');
    await screen.findByRole('region', { name: 'Home' });
    expect(screen.queryByRole('link', { name: 'Test numbers' })).not.toBeInTheDocument();
    await screen.findByRole('link', { name: /credits/ });
    expect(screen.queryByRole('region', { name: 'Test phone numbers' })).not.toBeInTheDocument();
    expect(calls.some((c) => c.url.includes('test-numbers'))).toBe(false);
  });
});
