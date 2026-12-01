import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { BAKERY, adminRoutes } from '../../test/adminFixtures.js';
import { acceptChangeForCustomer, getPendingChange } from '../../api/admin.js';
import { acceptedWords, estimateWords } from './AdminPendingChange.jsx';
import { actionLabel, detailsWords } from './adminWords.js';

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
    conversation: { messages: 4, customer_messages: 2, conversations: 1 },
    cost_paise: 0,
    test_numbers: [],
    audit: [],
  };
}

const CHANGE = {
  id: 'c1',
  title: 'A menu page',
  description: 'Adds a menu page with the day’s items.',
  steps: [
    { title: 'The menu', description: 'A page that lists the items.' },
    { title: 'Prices', description: 'Each item’s price.' },
  ],
  apps: [],
  fixes_report: false,
  created_at: '2026-11-29T09:00:00Z',
  estimate: { credits_low: 4, credits_high: 12 },
};

function pending(change = CHANGE) {
  return json({ change, plan: 'free', balance: 6.37 });
}

const PENDING = 'GET /api/admin/projects/p1/changes/pending';
const ACCEPT = 'POST /api/admin/projects/p1/changes/c1/accept';

async function openProject() {
  renderApp('/admin/projects/p1');
  await screen.findByRole('heading', { level: 1, name: "Rosie's Bakery" });
}

describe("an admin's Accept for customer", () => {
  it('shows nothing where no change is pending', async () => {
    mockFetch(adminRoutes({ 'GET /api/admin/projects/p1': json(projectBody()) }));
    await openProject();
    await screen.findByRole('region', { name: 'The conversation' });
    expect(screen.queryByRole('region', { name: 'Pending change' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Accept for customer' })).not.toBeInTheDocument();
  });

  it('accepts the pending change after saying the customer’s credits pay, then reads the project again', async () => {
    let accepted = false;
    const { calls } = mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        [PENDING]: () => (accepted ? json({ change: null }) : pending()),
        [ACCEPT]: () => {
          accepted = true;
          return json(
            { change: { ...CHANGE, status: 'accepted' }, build: { id: 'b9', kind: 'change', change_id: 'c1' } },
            { status: 202 },
          );
        },
      }),
    );
    const user = userEvent.setup();
    await openProject();
    const card = within(await screen.findByRole('region', { name: 'Pending change' }));
    expect(card.getByText('A menu page')).toBeInTheDocument();
    expect(card.getByText('Adds a menu page with the day’s items.')).toBeInTheDocument();
    expect(card.getByText(/2 steps · about 4–12 credits/)).toBeInTheDocument();

    await user.click(card.getByRole('button', { name: 'Accept for customer' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Accept this change for the customer?' }));
    expect(dialog.getByText(/The customer’s credits pay for it, as if they had accepted it themselves: about 4–12 credits for its 2 steps\. They have 6\.3 credits left on Free\./)).toBeInTheDocument();
    expect(dialog.getByText('Their chat says RAK support accepted it on their behalf.')).toBeInTheDocument();
    const reads = calls.filter((c) => c.method === 'GET' && c.url === '/api/admin/projects/p1').length;

    await user.click(dialog.getByRole('button', { name: 'Accept for customer' }));
    const post = calls.find((c) => c.method === 'POST' && c.url === '/api/admin/projects/p1/changes/c1/accept');
    expect(post.body).toBeUndefined();
    expect(post.headers.get('X-RAK')).toBe('1');

    expect(await screen.findByRole('status')).toHaveTextContent('Accepted for the customer: the change has started.');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Accept for customer' })).not.toBeInTheDocument();
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.url === '/api/admin/projects/p1').length).toBe(reads + 1));
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/admin/projects/p1/changes/pending').length).toBe(2));
  });

  it('says a refusal in place, in the customer’s words, and links to their account for credits', async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        [PENDING]: pending(),
        [ACCEPT]: json(
          {
            error: 'You have used this month’s credits. Free gives 8 more on 1 December, or upgrade for more now.',
            code: 'out_of_credits',
            balance: 0.2,
            plan: 'free',
          },
          { status: 402 },
        ),
      }),
    );
    const user = userEvent.setup();
    await openProject();
    const card = within(await screen.findByRole('region', { name: 'Pending change' }));
    await user.click(card.getByRole('button', { name: 'Accept for customer' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Accept this change for the customer?' }));
    await user.click(dialog.getByRole('button', { name: 'Accept for customer' }));
    const alert = await dialog.findByRole('alert');
    expect(alert).toHaveTextContent('Refused, as it would be for the customer');
    expect(alert).toHaveTextContent('You have used this month’s credits.');
    // Not the customer's own Go Pro: the admin's way is the customer's account.
    expect(within(alert).queryByRole('link')).not.toBeInTheDocument();
    expect(dialog.getByRole('link', { name: 'Their account' })).toHaveAttribute('href', '/admin/accounts/u1');
    expect(dialog.getByRole('button', { name: 'Accept for customer' })).toBeEnabled();
  });

  it('says a change that is no longer the newest, with no account link', async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        [PENDING]: pending(),
        [ACCEPT]: json({ error: 'This change request is no longer the newest one proposed.', code: 'change_not_current' }, { status: 409 }),
      }),
    );
    const user = userEvent.setup();
    await openProject();
    const card = within(await screen.findByRole('region', { name: 'Pending change' }));
    await user.click(card.getByRole('button', { name: 'Accept for customer' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Accept this change for the customer?' }));
    await user.click(dialog.getByRole('button', { name: 'Accept for customer' }));
    expect(await dialog.findByRole('alert')).toHaveTextContent('This change request is no longer the newest one proposed.');
    expect(dialog.queryByRole('link', { name: 'Their account' })).not.toBeInTheDocument();
  });
});

describe("the pending change's API", () => {
  it('reads the pending change and accepts it at the admin console’s routes', async () => {
    const { calls } = mockFetch({
      [PENDING]: pending(),
      [ACCEPT]: json({ change: { id: 'c0' }, amended: true, build: { id: 'b1' } }, { status: 202 }),
    });
    expect(await getPendingChange('p1')).toEqual({ change: CHANGE, plan: 'free', balance: 6.37 });
    expect(await acceptChangeForCustomer('p1', 'c1')).toEqual({
      build: { id: 'b1' },
      change: { id: 'c0' },
      waitsFor: null,
      amended: true,
    });
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([PENDING, ACCEPT]);
  });

  it('rejects with the customer’s refusal', async () => {
    mockFetch({ [ACCEPT]: json({ error: 'A change is made to a live app, and this one is not live.', code: 'project_not_live' }, { status: 409 }) });
    await expect(acceptChangeForCustomer('p1', 'c1')).rejects.toMatchObject({ status: 409, code: 'project_not_live' });
  });
});

describe('the words of an accepted change', () => {
  it('says what it came to, its estimate, and its audit row', () => {
    expect(acceptedWords({ waitsFor: { id: 'b1' } })).toBe('Accepted for the customer: it runs once the build under way is done.');
    expect(acceptedWords({ amended: true })).toMatch(/steps left of the change being built/);
    expect(estimateWords({ credits_low: 2, credits_high: 2 })).toBe('about 2 credits');
    expect(estimateWords({})).toBe('');
    expect(actionLabel('change.accept')).toBe('Accepted a change for the customer');
    expect(detailsWords({ action: 'change.accept', details: { title: 'A menu page', outcome: 'started' } })).toBe(
      '“A menu page”, started; the customer’s credits pay',
    );
    expect(detailsWords({ action: 'change.accept', details: { outcome: 'waits' } })).toMatch(/^The change, to run once/);
  });
});
