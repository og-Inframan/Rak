import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { BAKERY, adminRoutes, atPhoneWidth } from '../../test/adminFixtures.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

const ago = (minutes) => new Date(Date.now() - minutes * 60e3).toISOString();

function move(overrides = {}) {
  return {
    id: 'm1',
    project_id: 'p1',
    project: { id: 'p1', name: "Rosie's Bakery", slug: 'rosies-bakery' },
    build_id: 'b9',
    state: 'running',
    reason: 'Its server is a few routes',
    asked_by_email: 'boss@rak.example',
    old_tables: ['products', 'orders'],
    error: '',
    cost_micros: 1_200_000,
    cost_paise: 10560,
    created_at: ago(30),
    started_at: ago(20),
    finished_at: null,
    ...overrides,
  };
}

function movesPage(moves = [move()], overrides = {}) {
  return {
    moves,
    total: moves.length,
    page: 1,
    limit: 50,
    has_more: false,
    counts: { queued: 1, running: 1, live: 3, failed: 1, stopped: 0 },
    on_go: 4,
    ...overrides,
  };
}

function projectBody(project = {}) {
  return {
    project: { ...BAKERY, cost_micros: 4_000_000, backend: 'go', ...project },
    spec: null,
    builds: [],
    builds_more: false,
    gallery: { live: true, shown: true, hidden: false, hidden_at: null },
    conversation: { messages: 0, customer_messages: 0, conversations: 0 },
    cost_paise: 35200,
    test_numbers: [],
    audit: [],
  };
}

describe('the moves to rak-engine', () => {
  it('lists each move with where it stands, why, what it cost RAK, and its report', async () => {
    const stopped = move({
      id: 'm2',
      project_id: 'p2',
      project: { id: 'p2', name: 'Studio Noor', slug: 'studio-noor' },
      state: 'stopped',
      finished_at: ago(5),
      error: 'The builder stopped the move: backend/internal/api/courier.go:42 calls the courier’s API.',
    });
    mockFetch(
      adminRoutes({
        'GET /api/admin/migrations/engine': json(movesPage([move(), stopped])),
        'GET /api/admin/migrations/engine/m2': json({ move: { ...stopped, report: 'Nothing of the app changed.\n\nThe builder’s report: courier.go:42.' } }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/migrations');
    expect(await screen.findByRole('heading', { level: 1, name: 'Moves to rak-engine' })).toBeInTheDocument();
    const stats = within(await screen.findByRole('group', { name: 'Moves by state' }));
    expect(stats.getByText('On Go').closest('.admin-stat')).toHaveTextContent('4');
    expect(stats.getByText('Moved').closest('.admin-stat')).toHaveTextContent('3');

    const list = within(screen.getByRole('list', { name: 'Moves' }));
    const bakery = within(list.getByRole('link', { name: "Rosie's Bakery" }).closest('li'));
    expect(bakery.getByRole('link', { name: "Rosie's Bakery" })).toHaveAttribute('href', '/admin/projects/p1');
    expect(bakery.getByText('Moving')).toBeInTheDocument();
    expect(bakery.getByText('products, orders')).toBeInTheDocument();
    expect(bakery.getByText('Why: Its server is a few routes')).toBeInTheDocument();
    expect(bakery.getByText('$1.20')).toBeInTheDocument();

    const noor = within(list.getByRole('link', { name: 'Studio Noor' }).closest('li'));
    expect(noor.getByText('Stopped')).toBeInTheDocument();
    expect(noor.getByText(/courier.go:42 calls the courier’s API/)).toBeInTheDocument();
    await user.click(noor.getByRole('button', { name: 'The report' }));
    expect(await noor.findByText(/Nothing of the app changed/)).toBeInTheDocument();
  });

  it('moves every Go app only for a reason, which the api keeps for each', async () => {
    atPhoneWidth(360);
    let asked = false;
    const { calls } = mockFetch(
      adminRoutes({
        'GET /api/admin/migrations/engine': () => json(asked ? movesPage() : movesPage([], { counts: {}, total: 0 })),
        'POST /api/admin/migrations/engine': () => {
          asked = true;
          return json({ moves: [move(), move({ id: 'm3', state: 'queued', started_at: null })] }, { status: 202 });
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/migrations');
    expect(await screen.findByRole('heading', { name: 'No moves yet' })).toBeInTheDocument();
    expect(screen.getByText(/4 apps run a Go backend/)).toBeInTheDocument();
    // Usable at a phone's width: the console's nav, and the page's one action.
    expect(screen.getByRole('navigation', { name: 'Admin' })).toBeInTheDocument();
    await user.click(screen.getAllByRole('button', { name: 'Move every Go app' })[0]);
    const dialog = within(screen.getByRole('dialog', { name: 'Move every Go app to rak-engine?' }));
    expect(dialog.getByText(/Only once its checks pass is it on rak-engine/)).toBeInTheDocument();
    expect(dialog.getByText(/the owner is charged nothing/)).toBeInTheDocument();
    const go = dialog.getByRole('button', { name: 'Move them' });
    expect(go).toBeDisabled();
    await user.type(dialog.getByLabelText('Why move every app on Go (4)?'), 'ok');
    expect(go).toBeDisabled();
    await user.type(dialog.getByLabelText('Why move every app on Go (4)?'), ' — the engine is ready');
    await user.click(go);
    const post = calls.find((c) => c.method === 'POST');
    expect(post.body).toEqual({ reason: 'ok — the engine is ready' });
    expect(await screen.findByRole('status')).toHaveTextContent('2 moves were asked for. They run one at a time.');
    expect(await screen.findByRole('list', { name: 'Moves' })).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('says what the api refused in the dialog, and asks nothing more', async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/migrations/engine': json(movesPage([], { total: 0 })),
        'POST /api/admin/migrations/engine': json({ error: 'Site has no server to move. Nothing was asked for.', code: 'not_go' }, { status: 409 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/migrations');
    await screen.findByRole('heading', { name: 'No moves yet' });
    await user.click(screen.getAllByRole('button', { name: 'Move every Go app' })[0]);
    const dialog = within(screen.getByRole('dialog'));
    await user.type(dialog.getByRole('textbox'), 'Every one of them');
    await user.click(dialog.getByRole('button', { name: 'Move them' }));
    expect(await dialog.findByRole('alert')).toHaveTextContent('Site has no server to move');
  });

  it('is in the console’s nav', async () => {
    mockFetch(adminRoutes({ 'GET /api/admin/migrations/engine': json(movesPage()) }));
    renderApp('/admin/migrations');
    const nav = within(await screen.findByRole('navigation', { name: 'Admin' }));
    expect(nav.getByRole('link', { name: 'Moves' })).toHaveAttribute('href', '/admin/migrations');
  });
});

describe("a project's backend", () => {
  it('moves a Go app from its page, for a reason', async () => {
    atPhoneWidth(360);
    let asked = false;
    const { calls } = mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': () => json(projectBody(asked ? { move: move({ state: 'queued', started_at: null, waiting: 'It waits for the app’s build under way to end.' }) } : {})),
        'POST /api/admin/migrations/engine': () => {
          asked = true;
          return json({ moves: [move({ state: 'queued' })] }, { status: 202 });
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    await screen.findByRole('heading', { level: 1, name: "Rosie's Bakery" });
    const card = within(screen.getByRole('region', { name: 'Its backend' }));
    expect(card.getByText('Go')).toBeInTheDocument();
    await user.click(card.getByRole('button', { name: 'Move to the engine' }));
    const dialog = within(screen.getByRole('dialog', { name: "Move Rosie's Bakery to rak-engine?" }));
    await user.type(dialog.getByLabelText("Why move Rosie's Bakery?"), 'Its server is three routes');
    await user.click(dialog.getByRole('button', { name: 'Move it' }));
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ reason: 'Its server is three routes', project_ids: ['p1'] });
    // The page reads it again: the move waits its turn, and is not asked for twice.
    const after = within(await screen.findByRole('region', { name: 'Its backend' }));
    expect(await after.findByText('Waiting its turn')).toBeInTheDocument();
    expect(after.getByText('It waits for the app’s build under way to end.')).toBeInTheDocument();
    expect(after.queryByRole('button', { name: 'Move to the engine' })).not.toBeInTheDocument();
  });

  it('shows an app on the engine with its move’s report, and offers no move', async () => {
    const live = move({ state: 'live', finished_at: ago(2), report: 'The app is live on rak-engine.\n\nRAK’s checks: /healthz answered.' });
    mockFetch(adminRoutes({ 'GET /api/admin/projects/p1': json(projectBody({ backend: 'engine', move: live })) }));
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    const card = within(await screen.findByRole('region', { name: 'Its backend' }));
    expect(card.getByText('rak-engine')).toBeInTheDocument();
    expect(card.getByText('Moved')).toBeInTheDocument();
    expect(card.queryByRole('button', { name: 'Move to the engine' })).not.toBeInTheDocument();
    await user.click(card.getByRole('button', { name: 'The move’s report' }));
    expect(card.getByText(/RAK’s checks: \/healthz answered/)).toBeInTheDocument();
    expect(card.getByRole('link', { name: 'Every move' })).toHaveAttribute('href', '/admin/migrations');
  });

  it('is said on each project of the list', async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects': json({
          projects: [
            { ...BAKERY, backend: 'go', move: move({ state: 'failed', finished_at: ago(1) }) },
            { ...BAKERY, id: 'p2', name: 'Studio Noor', backend: 'engine', move: move({ state: 'live' }) },
          ],
          total: 2,
          page: 1,
          limit: 50,
          has_more: false,
        }),
      }),
    );
    renderApp('/admin/projects');
    const list = within(await screen.findByRole('list', { name: 'Projects' }));
    const bakery = within(list.getByRole('link', { name: "Rosie's Bakery" }).closest('li'));
    expect(bakery.getByText('Go')).toBeInTheDocument();
    expect(bakery.getByText('Failed')).toBeInTheDocument();
    const noor = within(list.getByRole('link', { name: 'Studio Noor' }).closest('li'));
    expect(noor.getByText('rak-engine')).toBeInTheDocument();
    await waitFor(() => expect(noor.queryByText('Moved')).not.toBeInTheDocument());
  });
});
