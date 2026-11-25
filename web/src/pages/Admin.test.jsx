import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, accountBody, json, mockFetch, plansBody, renderApp } from '../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const ROSIE = { user: { id: 'u1', email: 'rosie@example.com', name: 'Rosie Baker' }, plan: 'free', plan_until: null, balance: 6.37, granted: 8, projects: 1 };
const SAM = { user: { id: 'u2', email: 'sam@example.com', name: '' }, plan: 'pro', plan_until: '2026-12-24T00:00:00Z', balance: -0.4, granted: 100, projects: 4 };

function routes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/account': json(accountBody({ admin: true })),
    'GET /api/plans': json(plansBody()),
    'GET /api/admin/accounts': json({ accounts: [ROSIE, SAM] }),
    ...extra,
  };
}

const row = (email) => screen.getByText(email).closest('li');

describe('the admin page', () => {
  it('lists every account with its plan and credits, and finds one', async () => {
    mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/admin');
    expect(await screen.findByRole('heading', { level: 1, name: 'Accounts' })).toBeInTheDocument();
    const list = within(await screen.findByRole('list', { name: 'Accounts' }));
    expect(list.getAllByRole('listitem')).toHaveLength(2);
    const rosie = within(row('rosie@example.com'));
    expect(rosie.getByText('Rosie Baker')).toBeInTheDocument();
    expect(rosie.getByText('Free')).toBeInTheDocument();
    expect(rosie.getByText('6.3 of 8')).toBeInTheDocument();
    const sam = within(row('sam@example.com'));
    expect(sam.getByText('Pro')).toBeInTheDocument();
    expect(sam.getByText('until 24 December')).toBeInTheDocument();
    expect(sam.getByText('-0.4 of 100')).toBeInTheDocument();
    expect(sam.getByText('4')).toBeInTheDocument();

    await user.type(screen.getByLabelText('Find an account'), 'SAM');
    expect(within(screen.getByRole('list', { name: 'Accounts' })).getAllByRole('listitem')).toHaveLength(1);
  });

  it('gives a plan for some days, and shows the row as it is now', async () => {
    const { calls } = mockFetch(
      routes({ 'POST /api/admin/accounts/u1/plan': json({ account: { ...ROSIE, plan: 'go_live', plan_until: '2027-01-24T00:00:00Z' } }) }),
    );
    const user = userEvent.setup();
    renderApp('/admin');
    await screen.findByText('rosie@example.com');
    await user.click(screen.getByRole('button', { name: 'Give rosie@example.com a plan' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Give a plan' }));
    await user.selectOptions(dialog.getByLabelText('Plan'), 'go_live');
    const days = dialog.getByLabelText('For how many days');
    await user.clear(days);
    await user.type(days, '60');
    await user.click(dialog.getByRole('button', { name: 'Give the plan' }));

    expect(calls.find((c) => c.method === 'POST').body).toEqual({ plan: 'go_live', days: 60 });
    expect(await screen.findByRole('status')).toHaveTextContent('rosie@example.com is on Go Live for 60 days.');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(within(row('rosie@example.com')).getByText('until 24 January 2027')).toBeInTheDocument();
  });

  it('gives Free with no days', async () => {
    const { calls } = mockFetch(routes({ 'POST /api/admin/accounts/u2/plan': json({ account: { ...SAM, plan: 'free', plan_until: null } }) }));
    const user = userEvent.setup();
    renderApp('/admin');
    await screen.findByText('sam@example.com');
    await user.click(screen.getByRole('button', { name: 'Give sam@example.com a plan' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Give a plan' }));
    await user.selectOptions(dialog.getByLabelText('Plan'), 'free');
    expect(dialog.getByLabelText('For how many days')).toBeDisabled();
    await user.click(dialog.getByRole('button', { name: 'Give the plan' }));
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ plan: 'free', days: 0 });
  });

  it('gives or takes credits, with what the customer reads', async () => {
    const { calls } = mockFetch(routes({ 'POST /api/admin/accounts/u1/credits': json({ account: { ...ROSIE, balance: 1.37 } }) }));
    const user = userEvent.setup();
    renderApp('/admin');
    await screen.findByText('rosie@example.com');
    await user.click(screen.getByRole('button', { name: "Give or take rosie@example.com's credits" }));
    const dialog = within(screen.getByRole('dialog', { name: 'Give or take credits' }));
    await user.type(dialog.getByLabelText('Credits'), '-5');
    await user.type(dialog.getByLabelText('What the customer reads'), 'Taken back: a test');
    await user.click(dialog.getByRole('button', { name: 'Take credits' }));
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ credits: -5, note: 'Taken back: a test' });
    expect(await screen.findByRole('status')).toHaveTextContent('Took 5 credits from rosie@example.com.');
    expect(within(row('rosie@example.com')).getByText('1.3 of 8')).toBeInTheDocument();
  });

  it("a refusal is said in the dialog, in the api's words", async () => {
    mockFetch(
      routes({ 'POST /api/admin/accounts/u1/credits': json({ error: 'Credits are a number from -10000 to 10000.', code: 'invalid_credits' }, { status: 400 }) }),
    );
    const user = userEvent.setup();
    renderApp('/admin');
    await screen.findByText('rosie@example.com');
    await user.click(screen.getByRole('button', { name: "Give or take rosie@example.com's credits" }));
    const dialog = within(screen.getByRole('dialog', { name: 'Give or take credits' }));
    await user.type(dialog.getByLabelText('Credits'), '5');
    await user.click(dialog.getByRole('button', { name: 'Give credits' }));
    expect(await dialog.findByRole('alert')).toHaveTextContent('Credits are a number from -10000 to 10000.');
  });

  it('is nothing for anyone else', async () => {
    mockFetch(routes({ 'GET /api/account': json(accountBody()), 'GET /api/admin/accounts': json({ error: 'Not found.', code: 'not_found' }, { status: 404 }) }));
    renderApp('/admin');
    expect(await screen.findByRole('heading', { name: 'Nothing here' })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'Accounts' })).not.toBeInTheDocument());
  });
});
