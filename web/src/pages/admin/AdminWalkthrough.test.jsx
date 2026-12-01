import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { BAKERY, adminRoutes } from '../../test/adminFixtures.js';
import AdminWalkthrough, { walkthroughRunState } from './AdminWalkthrough.jsx';

// A project's walkthrough in the admin console: read-only, and Generate or
// Refresh with a reason, RAK paying, read again while its run goes.

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const IMG = '/api/admin/projects/p1/walkthrough/images';

const WALKTHROUGH = {
  version: 3,
  commit_sha: 'abc123',
  created_at: '2026-11-30T09:00:00Z',
  screens: 1,
  sections: [
    {
      id: 'admin',
      title: 'Admin',
      start: '/admin',
      screens: [
        { id: 'partners', title: 'Partner accounts', say: 'Every partner.', how: ['Open /admin', 'Tap Partner accounts'], image_url: `${IMG}/9`, thumb_url: `${IMG}/9?size=thumb` },
      ],
    },
  ],
};

const RUNNING = { build_id: 'b9', state: 'running', status: 'running', stage: 'run', cost_micros: 0, cost_paise: 0, created_at: '2026-11-30T10:00:00Z' };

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

function renderPanel(pollMs = 20) {
  return render(
    <MemoryRouter>
      <AdminWalkthrough project={{ id: 'p1', name: "Rosie's Bakery" }} pollMs={pollMs} />
    </MemoryRouter>,
  );
}

describe("a project's walkthrough in the admin console", () => {
  it('generates one for a reason, RAK paying, and reads its run until it is done', async () => {
    let state = { walkthrough: null, run: null, refusal: null };
    const { calls } = mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody()),
        'GET /api/admin/projects/p1/walkthrough': () => json(state),
        'POST /api/admin/projects/p1/walkthrough': () => {
          state = { walkthrough: null, run: RUNNING, refusal: { code: 'walkthrough_running', message: 'A walkthrough run of this project is already going.' } };
          return json({ run: RUNNING }, { status: 202 });
        },
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    const panel = within(await screen.findByRole('region', { name: 'Walkthrough' }));
    expect(await panel.findByText('No walkthrough yet.')).toBeInTheDocument();
    await user.click(panel.getByRole('button', { name: 'Generate walkthrough' }));

    const dialog = within(screen.getByRole('dialog', { name: "Generate the walkthrough of Rosie's Bakery?" }));
    expect(dialog.getByText(/RAK pays for it, up to \$6; the owner is charged nothing\./)).toBeInTheDocument();
    const go = dialog.getByRole('button', { name: 'Generate walkthrough, RAK pays' });
    expect(go).toBeDisabled();
    await user.type(dialog.getByLabelText('Why? (kept in the audit log)'), 'ok');
    expect(go).toBeDisabled();
    await user.type(dialog.getByLabelText('Why? (kept in the audit log)'), ' the owner asked');
    await user.click(go);
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(calls.find((c) => c.method === 'POST').body).toEqual({ reason: 'ok the owner asked' });
    expect(await panel.findByText('Shooting every screen')).toBeInTheDocument();
    expect(panel.getByRole('button', { name: 'Generate walkthrough' })).toBeDisabled();
    expect(panel.getByText('A walkthrough run of this project is already going.')).toBeInTheDocument();
  });

  it('reads a run again while it goes, then shows the walkthrough with Refresh', async () => {
    let state = { walkthrough: null, run: RUNNING, refusal: { code: 'walkthrough_running', message: 'A walkthrough run of this project is already going.' } };
    const { calls } = mockFetch({ 'GET /api/admin/projects/p1/walkthrough': () => json(state) });
    renderPanel();
    expect(await screen.findByText('Shooting every screen')).toBeInTheDocument();
    state = {
      walkthrough: WALKTHROUGH,
      run: { ...RUNNING, state: 'done', status: 'succeeded', stage: 'done', cost_micros: 2_400_000, cost_paise: 20_000, pr_url: 'https://github.com/rak-apps/rosies-bakery/pull/12' },
      refusal: null,
    };
    expect(await screen.findByText('Done')).toBeInTheDocument();
    expect(calls.filter((c) => c.method === 'GET').length).toBeGreaterThan(1);
    expect(screen.getByText(/Version 3, from .* · 1 screen\./)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'rak-apps/rosies-bakery/pull/12' })).toBeInTheDocument();
    expect(screen.getByText('$2.40')).toBeInTheDocument();
    const shot = screen.getByRole('button', { name: /Partner accounts/ });
    expect(shot.querySelector('img')).toHaveAttribute('src', `${IMG}/9?size=thumb`);
    expect(screen.getByRole('button', { name: 'Refresh walkthrough' })).toBeEnabled();
    // Done, it is read no more.
    const n = calls.length;
    await act(async () => {
      await new Promise((r) => setTimeout(r, 80));
    });
    expect(calls.length).toBe(n);
  });

  it('says why a run failed, and why one cannot start', async () => {
    mockFetch({
      'GET /api/admin/projects/p1/walkthrough': json({
        walkthrough: null,
        run: { ...RUNNING, state: 'failed', status: 'failed', error: 'The builder stopped after 40 minutes.' },
        refusal: { code: 'build_running', message: 'A build of this project runs now: make its walkthrough once it is done.' },
      }),
    });
    renderPanel();
    expect(await screen.findByText('The builder stopped after 40 minutes.')).toBeInTheDocument();
    expect(screen.getByText('Failed')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Generate walkthrough' })).toBeDisabled();
    expect(screen.getByText('A build of this project runs now: make its walkthrough once it is done.')).toBeInTheDocument();
  });

  it('shows a refusal of the run in the dialog', async () => {
    mockFetch({
      'GET /api/admin/projects/p1/walkthrough': json({ walkthrough: WALKTHROUGH, run: null, refusal: null }),
      'POST /api/admin/projects/p1/walkthrough': json({ error: 'The project has no live app yet.', code: 'not_live' }, { status: 409 }),
    });
    const user = userEvent.setup();
    renderPanel();
    await user.click(await screen.findByRole('button', { name: 'Refresh walkthrough' }));
    const dialog = within(screen.getByRole('dialog', { name: "Refresh the walkthrough of Rosie's Bakery?" }));
    await user.type(dialog.getByLabelText('Why? (kept in the audit log)'), 'Screens changed');
    await user.click(dialog.getByRole('button', { name: 'Refresh walkthrough, RAK pays' }));
    expect(await dialog.findByText('The project has no live app yet.')).toBeInTheDocument();
  });

  it('names each state', () => {
    expect(walkthroughRunState({ state: 'running' }).tone).toBe('progress');
    expect(walkthroughRunState({ state: 'done' }).label).toBe('Done');
    expect(walkthroughRunState({ state: 'failed' }).tone).toBe('err');
  });
});
