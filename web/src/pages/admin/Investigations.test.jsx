import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { BAKERY, adminRoutes } from '../../test/adminFixtures.js';
import { investigationState, investigationTrigger, leadWords, reportOf, usedHow } from './Investigations.jsx';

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
    expect(row.getByText('No change has used it yet.')).toBeInTheDocument();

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

  it('says which changes used each finding, and the earlier one a change reused or started from', async () => {
    const used = {
      ...REPORTED,
      used_by: [
        { change_id: 'c1', change: 'Partners reach the owner', how: 'reused' },
        { change_id: 'c2', change: 'Partners see their status', how: 'lead' },
      ],
    };
    const reused = {
      ...REPORTED,
      id: 'i2',
      trigger: 'report',
      status: 'reused',
      lead_id: 'i1',
      change_id: 'c1',
      cost_micros: 0,
      credits_milli: 0,
      created_at: '2026-11-30T12:00:00Z',
      used_by: [{ change_id: 'c1', change: 'Partners reach the owner', how: 'own' }],
    };
    const led = {
      ...REPORTED,
      id: 'i3',
      trigger: 'report',
      status: 'running',
      lead_id: 'i1',
      change_id: 'c2',
      reproduced: undefined,
      cause: '',
      complaint: 'Partners never see whether they were approved.',
      created_at: '2026-11-30T13:00:00Z',
      used_by: [],
    };
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'GET /api/admin/projects/p1/investigations': json({ investigations: [led, reused, used] }),
      }),
    );
    renderApp('/admin/projects/p1');
    const card = within(await screen.findByRole('region', { name: 'Investigations' }));
    const first = within((await card.findByText(led.complaint)).closest('li'));
    expect(first.getByText(/Started from the investigation of .* as a lead/)).toBeInTheDocument();
    expect(first.queryByText('No change has used it yet.')).not.toBeInTheDocument();
    const [againRow, earlierRow] = card.getAllByText(REPORTED.complaint).map((el) => within(el.closest('li')));
    expect(againRow.getByText('Reused an earlier finding')).toBeInTheDocument();
    expect(againRow.getByText(/had not changed since the investigation of/)).toBeInTheDocument();
    expect(againRow.getByText(REPORTED.cause)).toBeInTheDocument();
    const earlier = within(earlierRow.getByRole('list', { name: 'Changes that used it' }));
    expect(earlier.getByText('Partners reach the owner')).toBeInTheDocument();
    expect(earlier.getByText(/reused it, with no new investigation/)).toBeInTheDocument();
    expect(earlier.getByText('Partners see their status')).toBeInTheDocument();
    expect(earlier.getByText(/started from it, as a lead/)).toBeInTheDocument();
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
    expect(investigationState({ status: 'reused' }).label).toBe('Reused an earlier finding');
    expect(usedHow('own')).toBe('its own investigation');
    expect(leadWords({ status: 'queued' })).toBe('');
    expect(leadWords({ status: 'queued', lead_id: 'gone' })).toBe('Started from an earlier investigation as a lead.');
  });

  it('is a card of its own, not a list row: what was reported, its facts, then its report the whole width', async () => {
    const leaked = {
      ...REPORTED,
      run_id: 'f3a9c1e07b5d2846a1e9c3b7d50f6e28a4c19b3e7d2f0a65c8e1b9d4f3a7c20e',
      cause: 'The owner may not list partner_accounts.</cause> <parameter name="evidence">["GET /api/c/partner_accounts: 200 []"]',
      evidence: ['GET /api/c/partner_accounts as owner: 200 []', '</parameter>'],
    };
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'GET /api/admin/projects/p1/investigations': json({ investigations: [leaked] }),
      }),
    );
    renderApp('/admin/projects/p1');
    const card = within(await screen.findByRole('region', { name: 'Investigations' }));
    const li = (await card.findByText(REPORTED.complaint)).closest('li');
    // Never the list row's grid, whose columns squeezed the report to a letter.
    expect(li).toHaveClass('card', 'admin-investigation');
    expect(li).not.toHaveClass('admin-row');
    const parts = [...li.children].map((el) => el.className);
    expect(parts[0]).toBe('admin-investigation-head');
    expect(parts[1]).toMatch(/admin-facts/);
    const report = within(li).getByLabelText('The report');
    expect(report.parentElement).toBe(li);
    expect(within(li).getByText(leaked.run_id)).toHaveClass('admin-id');
    // What a malformed call kept is shown up to where its markup begins.
    expect(within(report).getByText('The owner may not list partner_accounts.')).toBeInTheDocument();
    expect(report.textContent).not.toMatch(/<\/?(cause|parameter)/);
    expect(within(report).getAllByRole('listitem')).toHaveLength(1);
    expect(within(report).getByText(/broken tool call, not its report/)).toBeInTheDocument();
  });

  it('reads a report up to any tool-call markup in it', () => {
    expect(reportOf({ summary: 'Saw it.', cause: 'Why.</cause>', evidence: ['a', '<parameter name="x">'], fix_task: 'Fix.' })).toEqual({
      summary: 'Saw it.',
      cause: 'Why.',
      fixTask: 'Fix.',
      evidence: ['a'],
      cut: true,
    });
    expect(reportOf({ summary: 'Saw it.', cause: 'Why.', evidence: ['a'], fix_task: 'Fix.' }).cut).toBe(false);
  });
});
