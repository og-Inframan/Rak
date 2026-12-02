import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import { BAKERY, adminRoutes } from '../../test/adminFixtures.js';
import { stoppedWords } from './AdminFirstBuildResume.jsx';
import { ACTION_KINDS, actionLabel, detailsWords } from './adminWords.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

function projectBody(resume) {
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
    first_build_resume: resume,
  };
}

const QUEUED = { id: 'b3', project_id: 'p1', kind: 'step', step: 3, status: 'queued', stage: 'repo' };

describe("an admin's Try again on a first build that stopped", () => {
  it('builds the step again for the customer, then reads the page again', async () => {
    let reads = 0;
    const { calls } = mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': () => {
          reads += 1;
          return json(projectBody(reads === 1 ? { step: 3, steps: 5 } : null));
        },
        'POST /api/admin/projects/p1/build/resume': json({ build: QUEUED }, { status: 202 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    expect(await screen.findByRole('heading', { level: 2, name: 'The first build stopped' })).toBeInTheDocument();
    expect(screen.getByText('Steps 1 to 2 are live; step 3 of 5 didn’t make it.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Try again from step 3' }));
    expect(await screen.findByRole('status')).toHaveTextContent('Tried again for the customer: step 3 is queued.');
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/admin/projects/p1/build/resume');
    expect(post.headers.get('X-RAK')).toBe('1');
    await waitFor(() => expect(reads).toBe(2));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Try again from step 3' })).not.toBeInTheDocument());
  });

  it('a refusal says why, in place', async () => {
    mockFetch(
      adminRoutes({
        'GET /api/admin/projects/p1': json(projectBody({ step: 2, steps: 3 })),
        'POST /api/admin/projects/p1/build/resume': json(
          { error: 'This build has no step to try again: it finished, or never put a step live.', code: 'nothing_to_resume' },
          { status: 409 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/admin/projects/p1');
    await user.click(await screen.findByRole('button', { name: 'Try again from step 2' }));
    const card = within(screen.getByRole('region', { name: 'The first build stopped' }));
    expect(await card.findByRole('alert')).toHaveTextContent('This build has no step to try again');
    expect(screen.getByRole('button', { name: 'Try again from step 2' })).toBeEnabled();
  });

  it('is not there where no first build stopped', async () => {
    mockFetch(adminRoutes({ 'GET /api/admin/projects/p1': json(projectBody(null)) }));
    renderApp('/admin/projects/p1');
    await screen.findByRole('heading', { level: 1, name: "Rosie's Bakery" });
    expect(screen.queryByRole('heading', { name: 'The first build stopped' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Try again from step/ })).not.toBeInTheDocument();
  });
});

describe('the words for a first build tried again', () => {
  it('says where it stopped', () => {
    expect(stoppedWords(2, 3)).toBe('Step 1 is live; step 2 of 3 didn’t make it.');
    expect(stoppedWords(4, 6)).toBe('Steps 1 to 3 are live; step 4 of 6 didn’t make it.');
    expect(stoppedWords(2)).toBe('Step 1 is live; step 2 didn’t make it.');
  });

  it('names it in the audit log, and has a filter for it', () => {
    expect(actionLabel('build.resume')).toBe('Tried a stopped build again for the customer');
    expect(detailsWords({ action: 'build.resume', details: { build_id: 'b3', step: 3 } })).toBe(
      'From step 3, stopped part-way; the customer’s credits pay',
    );
    expect(ACTION_KINDS.map((k) => k.id)).toContain('build');
  });
});
