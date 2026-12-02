import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { nextStep } from './SpecCard.jsx';
import {
  PALETTES,
  STEPS,
  USER,
  build,
  designCard,
  json,
  message,
  mockFetch,
  palettesCard,
  project,
  renderApp,
  spec,
} from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

function routes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS }), builds: [] }),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    ...extra,
  };
}

/** What the plan's own screen shows. */
const stateOf = async () => {
  await waitFor(() => expect(document.querySelector('.project-main')).not.toBeNull());
  return document.querySelector('.project-main');
};

describe('the plan card', () => {
  it('shows the plan, with the Markdown behind Read the full plan', async () => {
    mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1/spec');
    const state = await stateOf();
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

  it('lists the steps it is built in, step 1 the first live version, and has no Build it', async () => {
    mockFetch(routes());
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    expect(await within(state).findByRole('heading', { name: 'Built in 3 steps' })).toBeInTheDocument();
    const steps = within(state).getAllByRole('listitem');
    expect(steps).toHaveLength(3);
    expect(steps[0]).toHaveTextContent('Browse shops');
    expect(steps[0]).toHaveTextContent('the first live version');
    expect(steps[0]).toHaveTextContent('The home page lists the shops in town, with sample shops.');
    expect(steps[1]).toHaveTextContent('List your shop');
    expect(steps[1]).not.toHaveTextContent('the first live version');
    expect(steps[2]).toHaveTextContent('The admin page');
    expect(within(state).queryByRole('button', { name: /Build/ })).not.toBeInTheDocument();
  });

  it('says what it builds: a landing page, or a web app', async () => {
    mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec({ kind: 'landing_page' }), builds: [] }) }));
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    await within(state).findByRole('heading', { name: 'Cake orders' });
    expect(within(state).getByText('What it is')).toBeInTheDocument();
    expect(within(state).getByText('A landing page')).toBeInTheDocument();
  });

  it('a plan from before kinds is a web app', async () => {
    mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec({ kind: undefined }), builds: [] }) }));
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    await within(state).findByRole('heading', { name: 'Cake orders' });
    expect(within(state).getByText('A web app')).toBeInTheDocument();
    expect(within(state).queryByText('A landing page')).not.toBeInTheDocument();
  });

  it('a plan from before steps shows no steps', async () => {
    mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec(), builds: [] }) }));
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    await within(state).findByRole('heading', { name: 'Cake orders' });
    expect(within(state).queryByText(/Built in/)).not.toBeInTheDocument();
  });

  it('points to the palettes in the chat, and jumps to them', async () => {
    mockFetch(
      routes({
        'GET /api/projects/p1/messages': json({
          messages: [message(1, { role: 'user', text: 'I run a bakery' }), palettesCard(2), message(3, { text: 'Here is a plan.' })],
        }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    expect(await within(state).findByText('Pick a palette in the chat')).toBeInTheDocument();
    await user.click(within(state).getByRole('button', { name: 'Show the palettes' }));
    const card = document.querySelector('[data-card-kind="palettes"]');
    expect(card).toHaveFocus();
    expect(within(card).getByRole('heading', { name: 'Pick a palette' })).toBeInTheDocument();
  });

  it('with a palette chosen, points to the designs, and names the palette', async () => {
    const chosen = spec({ steps: STEPS, palette: PALETTES[1] });
    mockFetch(
      routes({
        'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: chosen, builds: [] }),
        'GET /api/projects/p1/messages': json({
          messages: [
            palettesCard(2),
            message(3, { text: 'Here is a plan.' }),
            message(4, { role: 'user', kind: 'choice', text: 'Bakehouse', data: { message_id: 2, index: 1, palette: PALETTES[1] } }),
            designCard(5, 'Search first', 'One big box.', PALETTES[1]),
            message(6, { text: 'A design in Bakehouse.' }),
          ],
        }),
      }),
    );
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    expect(await within(state).findByText('Pick a design in the chat')).toBeInTheDocument();
    expect(within(state).getByText(/The designs use Bakehouse/)).toBeInTheDocument();
    expect(within(state).getByRole('button', { name: 'Show the designs' })).toBeInTheDocument();
    // The plan's look: the palette, its colours listed by role.
    const colours = within(state).getByRole('list', { name: "Bakehouse's colours" });
    expect(within(colours).getAllByRole('listitem')).toHaveLength(6);
    expect(within(colours).getByText('Primary #8a3b12')).toBeInTheDocument();
  });

  it('the background build is one quiet line, not the build’s progress', async () => {
    const background = build({ spec_id: '', status: 'running', stage: 'app' });
    const { calls } = mockFetch(
      routes({
        'GET /api/projects/p1': json({
          project: project({ status: 'spec_proposed' }),
          spec: spec({ steps: STEPS, palette: PALETTES[0] }),
          build: background,
          builds: [background],
        }),
      }),
    );
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    expect(await within(state).findByRole('status')).toHaveTextContent('Getting your app’s home ready…');
    expect(within(state).queryByRole('list', { name: 'Build steps' })).not.toBeInTheDocument();
    expect(within(state).queryByRole('heading', { name: /Step 1 of 3|Building your app/ })).not.toBeInTheDocument();
    expect(calls.some((c) => c.url.includes('/builds/'))).toBe(false);
    // The side bar says the plan waits for the customer, not the build.
    expect(screen.getByRole('link', { name: /What we’re building.*waiting for you/ })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Progress/ })).not.toBeInTheDocument();
    // The header still says the plan is ready.
    expect(screen.getByText('Plan ready')).toBeInTheDocument();
  });

  it('once built with a design, says which step is being built', async () => {
    const running = build({ step: 1, status: 'running', stage: 'run' });
    mockFetch(
      routes({
        'GET /api/projects/p1': json({
          project: project({ status: 'building' }),
          spec: spec({
            status: 'accepted',
            steps: STEPS,
            palette: PALETTES[0],
            design: { message_id: 5, name: 'Search first', idea: 'One big box.', palette: PALETTES[0], has_html: true },
          }),
          build: running,
          builds: [running],
        }),
        'GET /api/projects/p1/builds/b1/events': json({ build: running, events: [] }),
      }),
    );
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    expect(await within(state).findByText('Building step 1 of 3…')).toBeInTheDocument();
    // The build itself is home's, and its own screen's: the side bar has it.
    expect(screen.getByRole('link', { name: /Progress.*being built now/ })).toHaveAttribute('href', '/projects/p1/build');
    expect(within(state).queryByRole('heading', { name: 'Step 1 of 3: Browse shops' })).not.toBeInTheDocument();
    expect(within(state).getByText('Approved')).toBeInTheDocument();
    const plan = within(state).getByRole('heading', { name: 'Cake orders' }).closest('section');
    expect(within(plan).getByText('Search first')).toBeInTheDocument();
    // Which step is being built is said, not only coloured.
    const [first, second] = within(plan).getAllByRole('listitem');
    expect(first).toHaveTextContent('Browse shops being built now');
    expect(second).not.toHaveTextContent('being built now');
    expect(within(state).queryByText('Getting your app’s home ready…')).not.toBeInTheDocument();
  });
});

describe('a plan of several apps', () => {
  const APPS = [
    { name: 'partner', title: 'Partner app', for: 'Shopkeepers list their stock and prices.' },
    { name: 'rider', title: 'Rider app', for: 'Delivery riders take the orders to deliver.' },
  ];

  it('shows the apps it gives the project under its steps, each its title, its word and who it is for', async () => {
    mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS, apps: APPS }), builds: [] }) }));
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    const heading = await within(state).findByRole('heading', { name: '2 more apps' });
    const apps = within(state).getByRole('list', { name: '2 more apps' });
    const items = within(apps).getAllByRole('listitem');
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent('Partner app');
    expect(items[0].querySelector('.plan-app-name')).toHaveTextContent('partner');
    expect(items[0]).toHaveTextContent('Shopkeepers list their stock and prices.');
    expect(items[1]).toHaveTextContent('Rider app');
    expect(within(state).getByText('Each of your apps opens at its own address, and they all share the same data and sign-in.')).toBeInTheDocument();
    expect(state).not.toHaveTextContent(/main app/i);
    // Under the steps: the steps come first.
    const steps = within(state).getByRole('heading', { name: 'Built in 3 steps' });
    expect(steps.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // Before its first release, an app has no address to open.
    expect(within(apps).queryByRole('link')).not.toBeInTheDocument();
  });

  it('says one more app, and nothing of apps for a plan of none', async () => {
    mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS, apps: APPS.slice(0, 1) }), builds: [] }) }));
    const { unmount } = renderApp('/projects/p1/spec');
    const state = await stateOf();
    expect(await within(state).findByRole('heading', { name: 'One more app' })).toBeInTheDocument();
    unmount();

    for (const apps of [[], undefined]) {
      mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS, apps }), builds: [] }) }));
      const view = renderApp('/projects/p1/spec');
      const plain = await stateOf();
      await within(plain).findByRole('heading', { name: 'Built in 3 steps' });
      expect(within(plain).queryByRole('heading', { name: /more app/ })).not.toBeInTheDocument();
      expect(within(plain).queryByText(/Each of your apps opens/)).not.toBeInTheDocument();
      view.unmount();
    }
  });
});

describe('what comes next, in words', () => {
  const proposed = spec({ steps: STEPS });

  it('palettes, before there are any and once they are shown', () => {
    expect(nextStep(proposed, null, {}).title).toBe('Palettes come next');
    expect(nextStep(proposed, null, { palettes: true })).toMatchObject({ title: 'Pick a palette in the chat', show: 'palettes' });
  });

  it('a design, while it is drawn and once there are some', () => {
    const chosen = { ...proposed, palette: PALETTES[2] };
    expect(nextStep(chosen, null, { palettes: true })).toMatchObject({ title: 'Pick a design' });
    expect(nextStep(chosen, null, { palettes: true }).detail).toMatch(/drawing three designs in Night market/);
    expect(nextStep(chosen, null, { designs: true })).toMatchObject({ title: 'Pick a design in the chat', show: 'designs' });
  });

  it('the step being built, and nothing for a change or the background build', () => {
    const accepted = { ...proposed, status: 'accepted' };
    expect(nextStep(accepted, build({ step: 1, status: 'running' })).title).toBe('Building step 1 of 3…');
    expect(nextStep(accepted, build({ kind: 'step', step: 3, status: 'queued' })).title).toBe('Building step 3 of 3…');
    expect(nextStep(accepted, build({ kind: 'change', step: 0, status: 'running' }))).toBe(null);
    expect(nextStep(accepted, build({ spec_id: '', status: 'running' }))).toBe(null);
    expect(nextStep(accepted, build({ status: 'succeeded' }))).toBe(null);
    expect(nextStep({ ...spec({ status: 'accepted' }) }, build({ status: 'running' })).title).toBe('Building your app…');
  });
});
