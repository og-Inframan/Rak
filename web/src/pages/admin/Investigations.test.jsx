import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { BAKERY, adminRoutes } from '../../test/adminFixtures.js';
import { investigationState, investigationTrigger } from './Investigations.jsx';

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
    conversation: { messages: 0, customer_messages: 0, conversations: 0 },
    cost_paise: 0,
    test_numbers: [],
    audit: [],
  };
}

const REPORTED = {
  id: 'i1',
  project_id: 'p1',
  trigger: 'operator',
  complaint: 'A delivery partner registered, but the owner never saw them.',
  status: 'reported',
  run_id: 'run-i1',
  reproduced: true,
  cause: 'The owner may not list partner_accounts.',
  evidence: ['GET /api/c/partner_accounts as owner: 200 []'],
  fix_task: 'Let the owner list partner_accounts.',
  summary: 'Registered as a delivery partner, then listed them as the owner.',
  cost_micros: 640_000,
  credits_milli: 5_632,
  created_at: '2026-11-30T09:00:00Z',
};

describe("a project's investigations", () => {
  it('lists each with its report, and asks for one with what is broken and why', async () => {
    let asked = false;
    const { calls } = mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'GET /api/admin/projects/p1/investigations': () =>
          json({
            investigations: asked
              ? [{ ...REPORTED, id: 'i2', status: 'queued', complaint: 'Orders vanish.', reproduced: undefined, cost_micros: 0, credits_milli: 0 }, REPORTED]
              : [REPORTED],
          }),
        'POST /api/admin/projects/p1/investigations': () => {
          asked = true;
          return json({ investigation: { id: 'i2', status: 'queued' } }, { status: 202 });
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    const card = within(await screen.findByRole('region', { name: 'Investigations' }));
    const row = within((await card.findByText(REPORTED.complaint)).closest('li'));
    expect(row.getByText('Reproduced')).toBeInTheDocument();
    expect(row.getByText('$0.64')).toBeInTheDocument();
    expect(row.getByText(/5\.6 credits/)).toBeInTheDocument();
    expect(row.getByText(REPORTED.cause)).toBeInTheDocument();
    expect(row.getByText(REPORTED.evidence[0])).toBeInTheDocument();
    expect(row.getByText(REPORTED.fix_task)).toBeInTheDocument();

    await user.click(card.getByRole('button', { name: 'Investigate' }));
    const dialog = within(screen.getByRole('dialog', { name: "Investigate Rosie's Bakery?" }));
    const go = dialog.getByRole('button', { name: 'Investigate' });
    expect(go).toBeDisabled();
    await user.type(dialog.getByLabelText('What is broken?'), 'Orders vanish.');
    await user.type(dialog.getByLabelText('Why investigate it? (optional)'), 'The owner wrote');
    await user.click(go);
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ complaint: 'Orders vanish.', reason: 'The owner wrote' });
    expect(await card.findByText('Orders vanish.')).toBeInTheDocument();
    expect(card.getByText('Waiting to start')).toBeInTheDocument();
    // One of an admin's is under way: the api takes no second.
    expect(card.getByRole('button', { name: 'Investigate' })).toBeDisabled();
  });

  it('says a refusal in the dialog', async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'POST /api/admin/projects/p1/investigations': json(
          { error: "This project's builders are not an application of their own, so it has no investigator.", code: 'no_investigator' },
          { status: 409 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    const card = within(await screen.findByRole('region', { name: 'Investigations' }));
    expect(await card.findByText('None yet.')).toBeInTheDocument();
    await user.click(card.getByRole('button', { name: 'Investigate' }));
    const dialog = within(screen.getByRole('dialog'));
    await user.type(dialog.getByLabelText('What is broken?'), 'Orders vanish.');
    await user.click(dialog.getByRole('button', { name: 'Investigate' }));
    expect(await dialog.findByRole('alert')).toHaveTextContent('has no investigator');
  });

  it('words each state, and who pays', () => {
    expect(investigationState({ status: 'reported', reproduced: false }).label).toBe('Not reproduced');
    expect(investigationState({ status: 'running' }).open).toBe(true);
    expect(investigationState({ status: 'no_report' }).label).toBe('No report');
    expect(investigationTrigger({ trigger: 'report' })).toMatch(/customer/);
    expect(investigationTrigger({ trigger: 'operator' })).toMatch(/RAK pays/);
  });
});
