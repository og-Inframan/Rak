import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, build, json, mockFetch, project, renderApp, spec } from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

function routes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec(), builds: [] }),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    ...extra,
  };
}

describe('the spec card', () => {
  it('shows the plan, with the Markdown behind Read the full plan', async () => {
    mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const state = await screen.findByRole('complementary', { name: 'Your app' });
    expect(await within(state).findByRole('heading', { name: 'Cake orders' })).toBeInTheDocument();
    expect(within(state).getByText('Customers order cakes online and choose when to collect them.')).toBeInTheDocument();
    expect(within(state).getByText(/v1/)).toBeInTheDocument();
    expect(within(state).queryByText('Pick a collection time')).not.toBeInTheDocument();

    const toggle = within(state).getByRole('button', { name: 'Read the full plan' });
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await user.click(toggle);
    expect(within(state).getByText('Pick a collection time')).toBeInTheDocument();
    expect(within(state).getByRole('button', { name: 'Hide the full plan' })).toHaveAttribute('aria-expanded', 'true');
  });

  it('Build it asks first, then posts the spec with X-RAK: 1 and shows the build', async () => {
    const queued = build({ status: 'queued', stage: 'repo' });
    let started = false;
    const { calls } = mockFetch(
      routes({
        // Read again after Build it, the project has its build.
        'GET /api/projects/p1': () =>
          started
            ? json({
                project: project({ status: 'building' }),
                spec: spec({ status: 'accepted' }),
                build: queued,
                builds: [queued],
              })
            : json({ project: project({ status: 'spec_proposed' }), spec: spec(), builds: [] }),
        'POST /api/projects/p1/build': () => {
          started = true;
          return json({ build: queued }, { status: 202 });
        },
        'GET /api/projects/p1/builds/b1/events': json({ build: queued, events: [] }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await user.click(await screen.findByRole('button', { name: 'Build it' }));

    // A short confirmation: nothing is sent until it is confirmed.
    const dialog = screen.getByRole('dialog', { name: 'Build this app?' });
    expect(within(dialog).getByText(/about 20 minutes/)).toBeInTheDocument();
    expect(calls.some((c) => c.method === 'POST')).toBe(false);

    await user.click(within(dialog).getByRole('button', { name: 'Start the build' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/build');
    expect(post.body).toEqual({ spec_id: 's1' });
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(post.headers.get('Content-Type')).toBe('application/json');

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(await screen.findByRole('heading', { name: 'Building your app' })).toBeInTheDocument();
    expect(screen.getByText('Waiting for a builder to pick it up.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Build it' })).not.toBeInTheDocument();
  });

  it('Not yet closes the confirmation and starts nothing', async () => {
    const { calls } = mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await user.click(await screen.findByRole('button', { name: 'Build it' }));
    await user.click(screen.getByRole('button', { name: 'Not yet' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it("shows a refusal in the dialog, in the backend's words", async () => {
    mockFetch(
      routes({
        'POST /api/projects/p1/build': json(
          { error: 'A newer plan replaced this one. Build the newest plan.', code: 'spec_superseded' },
          { status: 409 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await user.click(await screen.findByRole('button', { name: 'Build it' }));
    await user.click(screen.getByRole('button', { name: 'Start the build' }));
    const dialog = screen.getByRole('dialog');
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('A newer plan replaced this one. Build the newest plan.');
  });
});
