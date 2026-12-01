import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { BAKERY, adminBuild, adminRoutes, atPhoneWidth } from '../../test/adminFixtures.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

const SALON = {
  ...BAKERY,
  id: 'p2',
  name: 'Studio Noor',
  slug: 'studio-noor',
  status: 'failed',
  state: 'failed',
  live_url: '',
  error: 'The release failed: the api did not start.',
  owner: { id: 'u2', email: 'sam@example.com', name: '', plan: 'pro', plan_until: '2026-12-24T00:00:00Z' },
};

function projectsPage(projects = [BAKERY, SALON], overrides = {}) {
  return { projects, total: projects.length, page: 1, limit: 50, has_more: false, ...overrides };
}

function projectBody(overrides = {}) {
  return {
    project: { ...BAKERY, cost_micros: 4_000_000 },
    spec: {
      id: 's1',
      version: 2,
      kind: 'web_app',
      title: 'Cake orders',
      summary: 'Customers order cakes and pick a time to collect.',
      markdown: '# Cake orders\n\nThe whole plan.',
      steps: [{ title: 'Order a cake', description: 'A menu and an order form.' }, { title: 'Pay with UPI' }],
      status: 'accepted',
      created_at: '2026-11-21T10:00:00Z',
    },
    builds: [
      adminBuild({ id: 'b2', title: 'Step 2', status: 'failed', error: 'The release failed: the tests did not pass.', run_url: '', run_id: 'run-2', pr_url: '' }),
      adminBuild(),
    ],
    builds_more: true,
    gallery: { live: true, shown: true, hidden: false, hidden_at: null },
    conversation: { messages: 14, customer_messages: 6, conversations: 2 },
    cost_paise: 35200,
    test_numbers: [{ phone: '••••••3210', created_at: '2026-11-22T10:00:00Z' }],
    audit: [],
    ...overrides,
  };
}

describe('the projects list', () => {
  it('lists every project with its owner, state and last activity, and filters by state, plan and search', async () => {
    const { calls } = mockFetch(adminRoutes({ 'GET /api/admin/projects': json(projectsPage()) }));
    const user = userEvent.setup();
    renderApp('/admin/projects');
    expect(await screen.findByRole('heading', { level: 1, name: 'Projects' })).toBeInTheDocument();
    const list = within(await screen.findByRole('list', { name: 'Projects' }));
    expect(list.getAllByRole('listitem')).toHaveLength(2);
    const bakery = within(list.getByRole('link', { name: "Rosie's Bakery" }).closest('li'));
    expect(bakery.getByRole('link', { name: "Rosie's Bakery" })).toHaveAttribute('href', '/admin/projects/p1');
    expect(bakery.getByRole('link', { name: 'Rosie Baker' })).toHaveAttribute('href', '/admin/accounts/u1');
    expect(bakery.getByText('Live')).toBeInTheDocument();
    expect(bakery.getByText('web-rosies-bakery.prod.inframan.live')).toBeInTheDocument();
    const salon = within(list.getByRole('link', { name: 'Studio Noor' }).closest('li'));
    expect(salon.getByText('Failed')).toBeInTheDocument();
    expect(salon.getByText('The release failed: the api did not start.')).toBeInTheDocument();

    await user.selectOptions(screen.getByLabelText('State'), 'failed');
    await waitFor(() => expect(calls.some((c) => c.url.includes('state=failed'))).toBe(true));
    await user.selectOptions(screen.getByLabelText('Owner’s plan'), 'pro');
    await waitFor(() => expect(calls.some((c) => c.url.includes('plan=pro') && c.url.includes('state=failed'))).toBe(true));
    await user.type(screen.getByLabelText('Find a project'), 'noor{Enter}');
    await waitFor(() => expect(calls.some((c) => c.url.includes('q=noor'))).toBe(true));
  });

  it('opens sorted by cost from the overview, each row saying what it cost', async () => {
    const { calls } = mockFetch(adminRoutes({ 'GET /api/admin/projects': json(projectsPage([{ ...BAKERY, cost_micros: 12_340_000 }])) }));
    renderApp('/admin/projects?sort=cost&period=7d');
    expect(await screen.findByText('$12.34')).toBeInTheDocument();
    expect(screen.getByText('Cost, 7 days')).toBeInTheDocument();
    expect(calls.find((c) => c.url.startsWith('/api/admin/projects?')).url).toContain('sort=cost');
  });

  it('says when there are none, and is usable at a phone’s width', async () => {
    atPhoneWidth(360);
    mockFetch(adminRoutes({ 'GET /api/admin/projects': json(projectsPage([])) }));
    renderApp('/admin/projects');
    expect(await screen.findByRole('heading', { name: 'No projects yet' })).toBeInTheDocument();
    expect(screen.getByRole('navigation', { name: 'Admin' })).toBeInTheDocument();
  });
});

describe("a project's page", () => {
  it('shows its owner, address, spec, builds with what each cost, its gallery and the size of its conversation', async () => {
    mockFetch(adminRoutes({ 'GET /api/admin/projects/p1': json(projectBody()) }));
    renderApp('/admin/projects/p1');
    expect(await screen.findByRole('heading', { level: 1, name: "Rosie's Bakery" })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Rosie Baker' })).toHaveAttribute('href', '/admin/accounts/u1');
    expect(screen.getByRole('link', { name: 'web-rosies-bakery.prod.inframan.live' })).toHaveAttribute(
      'href',
      'https://web-rosies-bakery.prod.inframan.live/',
    );
    expect(screen.getByRole('link', { name: 'github.com/rak-apps/rosies-bakery' })).toBeInTheDocument();
    expect(screen.getByText('On the wall')).toBeInTheDocument();
    expect(screen.getByText('Cake orders')).toBeInTheDocument();
    expect(screen.getByText('Pay with UPI')).toBeInTheDocument();
    expect(screen.getByText(/14 messages, 6 from the customer, in 2 conversations/)).toBeInTheDocument();
    expect(screen.getByText('••••••3210')).toBeInTheDocument();

    const builds = within(screen.getByRole('list', { name: 'Builds' }));
    const step1 = within(builds.getByText('Step 1').closest('li'));
    expect(step1.getByText('Done')).toBeInTheDocument();
    expect(step1.getByText('19 min')).toBeInTheDocument();
    expect(step1.getByText('22.0')).toBeInTheDocument();
    expect(step1.getByText('$2.50')).toBeInTheDocument();
    expect(step1.getByRole('link', { name: /Inframan run/ })).toHaveAttribute('href', 'https://alpha.inframan.example/agents/svc-builder/runs/run-1');
    expect(step1.getByRole('link', { name: /Pull request #3/ })).toBeInTheDocument();
    const step2 = within(builds.getByText('Step 2').closest('li'));
    expect(step2.getByText('The release failed: the tests did not pass.')).toBeInTheDocument();
    expect(step2.getByText('run-2')).toBeInTheDocument();
    // Builds are the orchestrator's: nothing here starts or stops one.
    expect(screen.queryByRole('button', { name: /retry|stop/i })).not.toBeInTheDocument();
    // The conversation's words are not on the page.
    expect(screen.queryByRole('list', { name: 'Messages' })).not.toBeInTheDocument();
  });

  it("shows each of the project's other apps at its address, or when it goes live", async () => {
    const apps = [
      { name: 'partner', title: 'Partner app', for: 'Shopkeepers', url: 'https://partner-rosies-bakery.prod.inframan.live' },
      { name: 'staff', title: 'Staff app', for: 'Staff', url: '' },
    ];
    mockFetch(adminRoutes({ 'GET /api/admin/projects/p1': json(projectBody({ project: { ...BAKERY, apps } })) }));
    renderApp('/admin/projects/p1');
    const where = within(await screen.findByRole('region', { name: 'Where it is' }));
    expect(where.getByText('Partner app')).toBeInTheDocument();
    expect(where.getByRole('link', { name: 'partner-rosies-bakery.prod.inframan.live' })).toHaveAttribute(
      'href',
      'https://partner-rosies-bakery.prod.inframan.live/',
    );
    expect(where.getByText('Staff app')).toBeInTheDocument();
    expect(where.getByText('Live with the next release')).toBeInTheDocument();
  });

  it("opens a build's stages, and its older builds a page at a time", async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'GET /api/admin/projects/p1/builds/b1/events': json({ events: [{ id: 1, build_id: 'b1', at: '2026-11-21T10:02:00Z', stage: 'repo', message: 'Made rak-apps/rosies-bakery.' }] }),
        'GET /api/admin/projects/p1/builds': json({ builds: [adminBuild({ id: 'b0', title: 'Getting ready (before Build it)' })], page: 2, limit: 20, has_more: false }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    const builds = within(await screen.findByRole('list', { name: 'Builds' }));
    await user.click(within(builds.getByText('Step 1').closest('li')).getByRole('button', { name: 'Stages' }));
    expect(await screen.findByText('Made rak-apps/rosies-bakery.')).toBeInTheDocument();
    expect(screen.getByText('Setting up your project')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Show older builds' }));
    expect(await screen.findByText('Getting ready (before Build it)')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Show older builds' })).not.toBeInTheDocument();
  });

  it('shows the conversation only for a reason, which the api keeps in the audit log', async () => {
    let audited = false;
    const { calls } = mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': () =>
          json(
            projectBody({
              audit: audited
                ? [{ id: 1, at: new Date().toISOString(), admin_email: 'boss@rak.example', action: 'conversation.view', reason: 'She asked why it stopped', details: { messages: 2 } }]
                : [],
            }),
          ),
        'POST /api/admin/projects/p1/conversation': () => {
          audited = true;
          return json({
            messages: [
              { id: 1, role: 'user', kind: 'text', text: 'I want cake orders', created_at: '2026-11-21T09:00:00Z' },
              { id: 2, role: 'assistant', kind: 'text', text: 'Lovely. Who orders?', created_at: '2026-11-21T09:01:00Z' },
            ],
            cut: false,
          });
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    await screen.findByRole('heading', { level: 1, name: "Rosie's Bakery" });
    await user.click(screen.getByRole('button', { name: 'Show conversation' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Read the conversation?' }));
    const show = dialog.getByRole('button', { name: 'Show conversation' });
    expect(show).toBeDisabled();
    expect(calls.some((c) => c.method === 'POST')).toBe(false);
    await user.type(dialog.getByLabelText('Why are you reading it?'), 'She asked why it stopped');
    await user.click(show);
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ reason: 'She asked why it stopped' });
    const messages = within(await screen.findByRole('list', { name: 'Messages' }));
    expect(messages.getByText('I want cake orders')).toBeInTheDocument();
    expect(messages.getByText(/Customer/)).toBeInTheDocument();
    expect(messages.getByText(/Planner/)).toBeInTheDocument();
    // The page reads its audit again: the reading is listed.
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(await screen.findByText('Read a conversation')).toBeInTheDocument();
    expect(screen.getByText('Why: She asked why it stopped')).toBeInTheDocument();
  });

  it('says a refused reading in the dialog, and shows nothing', async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'POST /api/admin/projects/p1/conversation': json(
          { error: 'RAK could not record that you read this conversation, so it is not shown. Try again in a moment.', code: 'audit_failed' },
          { status: 500 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    await screen.findByRole('heading', { level: 1, name: "Rosie's Bakery" });
    await user.click(screen.getByRole('button', { name: 'Show conversation' }));
    const dialog = within(screen.getByRole('dialog'));
    await user.type(dialog.getByLabelText('Why are you reading it?'), 'Checking a complaint');
    await user.click(dialog.getByRole('button', { name: 'Show conversation' }));
    expect(await dialog.findByRole('alert')).toHaveTextContent('RAK could not record that you read this conversation');
    expect(screen.queryByRole('list', { name: 'Messages' })).not.toBeInTheDocument();
  });

  it('is usable at a phone’s width', async () => {
    atPhoneWidth(360);
    mockFetch(adminRoutes({ 'GET /api/admin/projects/p1': json(projectBody({ spec: null, builds: [], builds_more: false })) }));
    renderApp('/admin/projects/p1');
    expect(await screen.findByRole('heading', { level: 1, name: "Rosie's Bakery" })).toBeInTheDocument();
    expect(screen.getByText('Nothing built yet.')).toBeInTheDocument();
    expect(screen.getByText(/No spec proposed yet/)).toBeInTheDocument();
  });
});
