// The admin console's answers, as api/internal/web/admin.go writes them.

import { vi } from 'vitest';
import { USER, accountBody, json, plansBody } from './helpers.jsx';

export const ROSIE = {
  user: { id: 'u1', email: 'rosie@example.com', name: 'Rosie Baker' },
  plan: 'free',
  plan_until: null,
  balance: 6.37,
  granted: 8,
  projects: 1,
  apps: { count: 1, max: 1 },
  created_at: '2026-11-20T10:00:00Z',
  last_seen_at: new Date(Date.now() - 2 * 3600e3).toISOString(),
  sign_ins: ['google'],
};

export const SAM = {
  user: { id: 'u2', email: 'sam@example.com', name: '' },
  plan: 'pro',
  plan_until: '2026-12-24T00:00:00Z',
  balance: -0.4,
  granted: 100,
  projects: 2,
  apps: { count: 3, max: 3 },
  created_at: '2026-11-25T10:00:00Z',
  last_seen_at: null,
  sign_ins: ['dev'],
};

export function accountsPage(accounts = [ROSIE, SAM], overrides = {}) {
  return { accounts, total: accounts.length, page: 1, limit: 50, has_more: false, ...overrides };
}

/** What every admin page reads before its own: who is signed in, an admin. */
export function adminRoutes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/admin/projects/p1/changes/pending': json({ change: null }),
    'GET /api/account': json(accountBody({ admin: true })),
    'GET /api/plans': json(plansBody()),
    'GET /api/admin/projects/p1/investigations': json({ investigations: [] }),
    'GET /api/admin/projects/p1/walkthrough': json({ walkthrough: null, run: null, refusal: null }),
    ...extra,
  };
}

export const BAKERY = {
  id: 'p1',
  name: "Rosie's Bakery",
  slug: 'rosies-bakery',
  status: 'live',
  state: 'live',
  live_url: 'https://web-rosies-bakery.prod.inframan.live',
  repo_url: 'https://github.com/rak-apps/rosies-bakery',
  created_at: '2026-11-21T10:00:00Z',
  active_at: new Date(Date.now() - 3600e3).toISOString(),
  owner: { id: 'u1', email: 'rosie@example.com', name: 'Rosie Baker', plan: 'free', plan_until: null },
};

export function adminBuild(overrides = {}) {
  return {
    id: 'b1',
    project_id: 'p1',
    kind: 'initial',
    title: 'Step 1',
    step: 1,
    attempt: 1,
    status: 'succeeded',
    stage: 'done',
    background: false,
    created_at: '2026-11-21T10:00:00Z',
    started_at: '2026-11-21T10:01:00Z',
    finished_at: '2026-11-21T10:20:00Z',
    duration_seconds: 1140,
    cost_micros: 2_500_000,
    cost_paise: 22000,
    credits: 22,
    run_id: 'run-1',
    run_url: 'https://alpha.inframan.example/agents/svc-builder/runs/run-1',
    pr_number: 3,
    pr_url: 'https://github.com/rak-apps/rosies-bakery/pull/3',
    ...overrides,
  };
}

export function overviewBody(overrides = {}) {
  return {
    period: { id: '7d', since: '2026-11-21T10:00:00Z', until: '2026-11-28T10:00:00Z' },
    signups: { today: 2, week: 9, month: 31, period: 9 },
    people: { total: 120, by_plan: { free: 104, go_live: 10, pro: 6 } },
    paying: 4,
    revenue: { paise: 830720, gst_paise: 126720, payments: 4 },
    credits: { granted: 960, given: 25, taken: 0, spent: 412.5, spent_by: { planner: 80.2, builds: 330.1, sms: 2.2 }, spent_paise: 412500 },
    cost: { builds_micros: 41_000_000, previews_micros: 2_000_000, micros: 43_000_000, paise: 378400, planner_paise: 80200 },
    projects: { by_state: { planning: 40, building: 3, live: 70, failed: 7 }, total: 120 },
    builds: { running: 2, queued: 1, background: 4 },
    failures: {
      day: 1,
      recent: [
        adminBuild({
          id: 'bf',
          status: 'failed',
          error: 'The release failed: the api did not start.',
          project: { id: 'p9', name: 'Studio Noor', slug: 'studio-noor' },
          project_id: 'p9',
          finished_at: new Date(Date.now() - 2 * 3600e3).toISOString(),
        }),
      ],
    },
    apps: { live: 70, on_wall: 52 },
    ...overrides,
  };
}

/** Renders at a phone's width: the console is used from a phone. */
export function atPhoneWidth(width = 360) {
  vi.stubGlobal('innerWidth', width);
  vi.stubGlobal('matchMedia', (query) => ({
    matches: /max-width/.test(query) ? Number(query.match(/(\d+)px/)?.[1]) >= width : !/min-width/.test(query),
    media: query,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
  }));
  window.dispatchEvent(new Event('resize'));
}
