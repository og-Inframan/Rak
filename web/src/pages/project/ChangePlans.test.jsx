import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { listChanges, resumeChange } from '../../api/rak.js';
import {
  changeName,
  changeSteps,
  estimateWords,
  planProgress,
  planStanding,
  planStepNow,
} from '../../lib/changes.js';
import { MOMENT, momentOfNotice, momentWords } from '../../lib/notify.js';
import { buildTitle, liveMomentWords } from '../../lib/words.js';
import { USER, build, json, message, mockFetch, project, renderApp, spec } from '../../test/helpers.jsx';
import { PlanApps, moreAppsWords } from './ChangePlans.jsx';
import { proposedWords } from './Chat.jsx';
import { noticeLook } from './Notice.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';
const DONE = build({ id: 'b1', status: 'succeeded', stage: 'done', created_at: '2026-11-20T08:20:00Z' });

const PORTAL_STEPS = [
  { title: 'Seller sign-in', description: 'Sellers sign in with their phone number and see their own page.' },
  { title: 'Product list', description: 'A seller adds products with a photo, a price and how many are left.' },
  { title: 'Orders', description: 'A seller sees the orders for their products and marks each one sent.' },
];

/** A change plan as the api answers it. */
function plan(overrides = {}) {
  return {
    id: 'c1',
    project_id: 'p1',
    title: 'Seller portal',
    description: 'Let the shops you work with sell through your app, each with a page of their own.',
    steps: PORTAL_STEPS,
    status: 'proposed',
    amends: null,
    created_at: '2026-11-25T09:00:00Z',
    progress: PORTAL_STEPS.map(() => ({ state: 'pending' })),
    step_now: 0,
    estimate: { credits_low: 6, credits_high: 9 },
    ...overrides,
  };
}

function routes(projectBody, extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': typeof projectBody === 'function' ? projectBody : json(projectBody),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    'GET /api/projects/p1/changes': json({ changes: [] }),
    ...extra,
  };
}

const live = (o = {}) => project({ status: 'live', live_url: LIVE, ...o });
/** What the page shows now: home, or the section it is at. */
const stateOf = async () => {
  await waitFor(() => expect(document.querySelector('.project-main')).not.toBeNull());
  return document.querySelector('.project-main');
};
/** The side bar, on a desktop. */
const nav = () => within(screen.getByRole('navigation', { name: 'Your project' }));

describe('a change plan, proposed', () => {
  it('shows its title, overview, numbered steps folded, what it will cost, and one button that builds it all', async () => {
    const proposed = plan();
    const first = build({ id: 'b2', kind: 'change', change_id: 'c1', change_step: 1, spec_id: undefined, status: 'queued', stage: 'repo' });
    let accepted = false;
    const { calls } = mockFetch(
      routes(
        () =>
          json(
            accepted
              ? {
                  project: live({ status: 'changing' }),
                  spec: spec({ status: 'accepted' }),
                  change: plan({ status: 'accepted', step_now: 1, progress: [{ state: 'building' }, { state: 'pending' }, { state: 'pending' }] }),
                  build: first,
                  builds: [first, DONE],
                }
              : { project: live(), spec: spec({ status: 'accepted' }), change: proposed, builds: [DONE] },
          ),
        {
          'POST /api/projects/p1/changes/c1/accept': () => {
            accepted = true;
            return json({ change: { ...proposed, status: 'accepted' }, build: first }, { status: 202 });
          },
          'GET /api/projects/p1/builds/b2/events': json({ build: first, events: [] }),
        },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/changes');
    const state = await stateOf();
    const card = within(await within(state).findByRole('region', { name: 'Seller portal' }));

    expect(card.getByText('Waiting for you')).toBeInTheDocument();
    expect(card.getByText('Let the shops you work with sell through your app, each with a page of their own.')).toBeInTheDocument();
    expect(card.getByRole('heading', { name: 'In 3 steps, each live as soon as it’s made' })).toBeInTheDocument();

    // Numbered, each title a button that opens what the step does; folded at first.
    const steps = within(card.getByRole('list', { name: 'The change’s steps' })).getAllByRole('listitem');
    expect(steps).toHaveLength(3);
    expect(steps.map((li) => li.querySelector('.plan-step-dot').textContent)).toEqual(['1', '2', '3']);
    const second = within(steps[1]).getByRole('button', { name: 'Step 2: Product list' });
    expect(second).toHaveAttribute('aria-expanded', 'false');
    expect(within(steps[1]).queryByText(/adds products with a photo/)).not.toBeInTheDocument();
    await user.click(second);
    expect(second).toHaveAttribute('aria-expanded', 'true');
    expect(within(steps[1]).getByText(/A seller adds products with a photo, a price and how many are left\./)).toBeVisible();
    // A proposed step says nothing of where it is.
    expect(within(steps[0]).queryByText('Later')).not.toBeInTheDocument();

    // What it is likely to cost, and one button.
    expect(card.getByText('6–9 credits')).toHaveClass('plan-credits');
    expect(card.getByText('All 3 steps are likely to cost about')).toBeInTheDocument();
    expect(card.getByText(/Each step is built, tested and put live in turn, as far as your credits go\./)).toBeInTheDocument();
    expect(card.queryByRole('button', { name: 'Accept change' })).not.toBeInTheDocument();
    await user.click(card.getByRole('button', { name: 'Build all 3 steps' }));

    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/changes/c1/accept');
    expect(post.headers.get('X-RAK')).toBe('1');
    // The build names the plan and the step, on top of the home screen.
    await user.click(nav().getByRole('link', { name: 'Home' }));
    expect(await within(await stateOf()).findByRole('heading', { name: 'Seller portal: step 1 of 3' })).toBeInTheDocument();
  });

  it('a change kept before plans reads as it did: its description, and Accept change', async () => {
    const old = { id: 'c1', project_id: 'p1', description: 'Add a **gluten-free** filter to the menu.', status: 'proposed' };
    mockFetch(routes({ project: live(), spec: spec({ status: 'accepted' }), change: old, builds: [DONE] }));
    renderApp('/projects/p1/changes');
    const state = await stateOf();
    expect(await within(state).findByRole('heading', { name: 'The planner proposes a change' })).toBeInTheDocument();
    expect(within(state).getByText('gluten-free').tagName).toBe('STRONG');
    expect(within(state).queryByRole('list', { name: 'The change’s steps' })).not.toBeInTheDocument();
    expect(within(state).queryByText(/credits/)).not.toBeInTheDocument();
    expect(within(state).getByRole('button', { name: 'Accept change' })).toBeInTheDocument();
  });

  it('an amendment says which steps of the plan in progress it replaces', async () => {
    const building = plan({
      status: 'accepted',
      steps: [...PORTAL_STEPS, { title: 'Payouts', description: 'Sellers see what they are owed.' }],
      progress: [{ state: 'live', live_at: '2026-11-25T10:00:00Z' }, { state: 'building' }, { state: 'pending' }, { state: 'pending' }],
      step_now: 2,
    });
    const amendment = plan({
      id: 'c2',
      title: 'Seller portal, simpler',
      description: 'Orders and payouts on one page, as you asked.',
      steps: [{ title: 'Orders and payouts', description: 'One page for a seller’s orders and what they are owed.' }],
      amends: 'c1',
      estimate: { credits_low: 2.5, credits_high: 2.5 },
    });
    const running = build({ id: 'b3', kind: 'change', change_id: 'c1', change_step: 2, spec_id: undefined, status: 'running', stage: 'run' });
    mockFetch(
      routes(
        { project: live({ status: 'changing' }), spec: spec({ status: 'accepted' }), change: amendment, build: running, builds: [running, DONE] },
        {
          'GET /api/projects/p1/changes': json({ changes: [amendment, building] }),
          'GET /api/projects/p1/builds/b3/events': json({ build: running, events: [] }),
        },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/changes');
    const state = await stateOf();
    const card = within(await within(state).findByRole('region', { name: 'Seller portal, simpler' }));
    expect(card.getByText('New steps for your change')).toBeInTheDocument();
    expect(
      await card.findByText((_, el) => el?.classList?.contains('change-amends') && el.textContent ===
        'These steps take the place of steps 3 to 4 of Seller portal, which aren’t built yet. What is live, and the step being built now, stay.'),
    ).toBeInTheDocument();
    expect(card.getByText('2.5 credits')).toHaveClass('plan-credits');
    expect(card.getByText('It is likely to cost about')).toBeInTheDocument();
    expect(card.getByRole('button', { name: 'Use these steps' })).toBeInTheDocument();
    expect(card.getByText('The step being built now finishes first. Your app stays live meanwhile.')).toBeInTheDocument();

    // The plan in progress is still the build's, found among the plans: named with its step.
    await user.click(nav().getByRole('link', { name: 'Home' }));
    expect(await within(await stateOf()).findByRole('heading', { name: 'Seller portal: step 2 of 4' })).toBeInTheDocument();
    await user.click(nav().getByRole('link', { name: 'Steps' }));
    const history = within(await within(await stateOf()).findByRole('region', { name: 'Your changes' }));
    expect(history.getByRole('heading', { name: 'Seller portal' })).toBeInTheDocument();
    expect(history.getByText('Building step 2 of 4')).toBeInTheDocument();
    // The proposal is the card's, not the history's.
    expect(history.queryByRole('heading', { name: 'Seller portal, simpler' })).not.toBeInTheDocument();
  });
});

describe('a change plan being built', () => {
  it('the build view names the plan and the step, and the card says where each step is', async () => {
    const building = plan({
      status: 'accepted',
      step_now: 2,
      progress: [{ state: 'live', live_at: '2026-11-25T10:00:00Z', pr_url: 'https://github.com/rak-apps/rosies-bakery/pull/7' }, { state: 'building' }, { state: 'pending' }],
    });
    const running = build({ id: 'b3', kind: 'change', change_id: 'c1', change_step: 2, spec_id: undefined, status: 'running', stage: 'run' });
    mockFetch(
      routes(
        { project: live({ status: 'changing' }), spec: spec({ status: 'accepted' }), change: building, build: running, builds: [running, DONE] },
        { 'GET /api/projects/p1/builds/b3/events': json({ build: running, events: [] }) },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/build');
    const state = await stateOf();

    // The build view: "Seller portal: step 2 of 3", the plan's steps lit, and the app stays live.
    const progress = within((await within(state).findByRole('heading', { name: 'Seller portal: step 2 of 3' })).closest('section'));
    expect(progress.getByRole('list', { name: 'Your change’s steps: 1 of 3 live' })).toBeInTheDocument();
    expect(progress.getByText('Step 2 of 3')).toBeInTheDocument();
    expect(progress.getByText(/Your app stays live meanwhile\./)).toBeInTheDocument();

    // The card: each step's state, the live one's time and what changed.
    await user.click(nav().getByRole('link', { name: 'Changes' }));
    const card = within(await within(await stateOf()).findByRole('region', { name: 'Seller portal' }));
    expect(card.getByText('Step 2 of 3')).toBeInTheDocument();
    expect(card.getByRole('heading', { name: '1 of 3 steps live' })).toBeInTheDocument();
    const steps = within(card.getByRole('list', { name: 'Where each step is' })).getAllByRole('listitem');
    expect(steps.map((li) => li.querySelector('.plan-step-state').textContent)).toEqual(['Live', 'Being built', 'Later']);
    expect(steps[1]).toHaveClass('is-building');
    expect(within(steps[0]).getByText(/^25 November, /)).toHaveAttribute('dateTime', '2026-11-25T10:00:00Z');
    expect(within(steps[0]).getByRole('link', { name: /See what changed/ })).toHaveAttribute(
      'href',
      'https://github.com/rak-apps/rosies-bakery/pull/7',
    );
    expect(card.queryByRole('button', { name: /Build all|Try again/ })).not.toBeInTheDocument();
  });

  it('a step that goes live is a moment of its step; the last, of the change', () => {
    expect(liveMomentWords({ change: true, changeStep: 2, changeSteps: 4 })).toBe('Step 2 of 4 is live');
    expect(liveMomentWords({ change: true, changeStep: 4, changeSteps: 4 })).toBe('Your change is live');
    expect(liveMomentWords({ change: true })).toBe('Your change is live');
    const change = plan();
    expect(buildTitle(build({ kind: 'change', change_id: 'c1', change_step: 3 }), null, change)).toBe('Seller portal: step 3 of 3');
    expect(buildTitle(build({ kind: 'fix', change_id: 'c1', change_step: 2 }), null, change)).toBe('Fixing Seller portal: step 2 of 3');
    // A change build from before plans builds step 1; a change of one step is named as before.
    expect(buildTitle(build({ kind: 'change', change_id: 'c1' }), null, change)).toBe('Seller portal: step 1 of 3');
    expect(buildTitle(build({ kind: 'change', change_id: 'c1' }), null, plan({ steps: [PORTAL_STEPS[0]] }))).toBe('Making your change');
    expect(buildTitle(build({ kind: 'change', change_id: 'c9' }), null, change)).toBe('Making your change');
  });
});

describe('a change plan that stopped', () => {
  const stopped = () =>
    plan({
      status: 'failed',
      step_now: 2,
      progress: [
        { state: 'live', live_at: '2026-11-25T10:00:00Z' },
        { state: 'failed', error: 'The release didn’t pass its checks twice: the products page answered 500.' },
        { state: 'pending' },
      ],
    });
  const failedBuild = build({
    id: 'b4',
    kind: 'fix',
    change_id: 'c1',
    change_step: 2,
    spec_id: undefined,
    status: 'failed',
    stage: 'smoke',
    created_at: '2026-11-25T11:00:00Z',
    error: 'The release didn’t pass its checks twice.',
  });

  it('says which step and why, and Try again from it resumes the plan', async () => {
    const resumed = build({ id: 'b5', kind: 'change', change_id: 'c1', change_step: 2, spec_id: undefined, status: 'queued', stage: 'repo', created_at: '2026-11-25T11:30:00Z' });
    let again = false;
    const { calls } = mockFetch(
      routes(
        () =>
          json(
            again
              ? {
                  project: live({ status: 'changing' }),
                  spec: spec({ status: 'accepted' }),
                  change: { ...stopped(), status: 'accepted', progress: [{ state: 'live' }, { state: 'building' }, { state: 'pending' }] },
                  build: resumed,
                  builds: [resumed, failedBuild, DONE],
                }
              : { project: live(), spec: spec({ status: 'accepted' }), change: stopped(), builds: [failedBuild, DONE] },
          ),
        {
          'POST /api/projects/p1/changes/c1/resume': () => {
            again = true;
            return json({ change: { ...stopped(), status: 'accepted' }, build: resumed }, { status: 202 });
          },
          'GET /api/projects/p1/builds/b4/events': json({ build: failedBuild, events: [] }),
          'GET /api/projects/p1/builds/b5/events': json({ build: resumed, events: [] }),
        },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/changes');
    const state = await stateOf();
    const card = within(await within(state).findByRole('region', { name: 'Seller portal' }));
    expect(card.getByText('Stopped at step 2')).toBeInTheDocument();
    expect(card.getByText('Step 2, Product list, didn’t go live')).toBeInTheDocument();
    // Why, said once: in the note, not again under the step.
    expect(card.getAllByText('The release didn’t pass its checks twice: the products page answered 500.')).toHaveLength(1);
    expect(card.getByText(/The steps after it wait\. Your app stays live as it is\./)).toBeInTheDocument();
    const steps = within(card.getByRole('list', { name: 'Where each step is' })).getAllByRole('listitem');
    expect(steps.map((li) => li.querySelector('.plan-step-state').textContent)).toEqual(['Live', 'Didn’t make it', 'Later']);
    // The plan's card says what failed: no second card for the same build, on home a line to it; how far it got stays.
    await user.click(nav().getByRole('link', { name: 'Home' }));
    const home = within(await stateOf());
    expect(home.queryByRole('region', { name: /didn’t go live|didn’t finish/ })).not.toBeInTheDocument();
    expect(home.getByRole('link', { name: /Your change stopped at step 2/ })).toHaveAttribute('href', '/projects/p1/changes');
    await user.click(nav().getByRole('link', { name: /Last build/ }));
    expect(await within(await stateOf()).findByRole('heading', { name: 'How far it got' })).toBeInTheDocument();

    await user.click(nav().getByRole('link', { name: /^Changes/ }));
    const stoppedCard = within(await within(await stateOf()).findByRole('region', { name: 'Seller portal' }));
    await user.click(stoppedCard.getByRole('button', { name: 'Try again from step 2' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/changes/c1/resume');
    expect(post.headers.get('X-RAK')).toBe('1');
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Try again from step 2' })).not.toBeInTheDocument());
    await user.click(nav().getByRole('link', { name: 'Home' }));
    expect(await within(await stateOf()).findByRole('heading', { name: 'Seller portal: step 2 of 3' })).toBeInTheDocument();
  });

  it('a resume refused says why, in place, and the button can be pressed again', async () => {
    mockFetch(
      routes(
        { project: live(), spec: spec({ status: 'accepted' }), change: stopped(), builds: [failedBuild, DONE] },
        {
          'POST /api/projects/p1/changes/c1/resume': json(
            { error: 'Something else is being built. Try again once it’s done.', code: 'build_running' },
            { status: 409 },
          ),
          'GET /api/projects/p1/builds/b4/events': json({ build: failedBuild, events: [] }),
        },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/changes');
    const state = await stateOf();
    const card = within(await within(state).findByRole('region', { name: 'Seller portal' }));
    const again = card.getByRole('button', { name: 'Try again from step 2' });
    await user.click(again);
    expect(await card.findByRole('alert')).toHaveTextContent('Something else is being built. Try again once it’s done.');
    expect(again).not.toBeDisabled();
  });
});

describe('what you have built since the app went live', () => {
  it('lists each change plan, newest first, its steps and when each went live', async () => {
    const newest = plan({
      id: 'c3',
      title: 'Seller portal',
      status: 'done',
      accepted_at: '2026-11-25T09:05:00Z',
      progress: [
        { state: 'live', live_at: '2026-11-25T10:00:00Z', pr_url: 'https://github.com/rak-apps/rosies-bakery/pull/7' },
        { state: 'live', live_at: '2026-11-25T10:40:00Z', pr_url: 'https://github.com/rak-apps/rosies-bakery/pull/8' },
        { state: 'live', live_at: '2026-11-25T11:20:00Z' },
      ],
    });
    const older = {
      id: 'c2',
      project_id: 'p1',
      title: 'Opening hours',
      description: 'Show the shop’s opening hours.',
      steps: [
        { title: 'Hours on the home page', description: 'The hours under the name.' },
        { title: 'Closed days', description: 'Say when it is closed.' },
      ],
      status: 'done',
      created_at: '2026-11-22T09:00:00Z',
      progress: [{ state: 'live', live_at: '2026-11-22T10:00:00Z' }, { state: 'live', live_at: '2026-11-22T10:30:00Z' }],
    };
    // A change kept before plans: no title, no steps, no progress.
    const oldest = { id: 'c1', project_id: 'p1', description: 'Add a **gluten-free** filter to the menu.', status: 'done', created_at: '2026-11-21T09:00:00Z' };
    const notBuilt = plan({ id: 'c0', title: 'Never accepted', status: 'superseded' });
    const { calls } = mockFetch(
      routes(
        { project: live(), spec: spec({ status: 'accepted' }), change: newest, builds: [DONE] },
        { 'GET /api/projects/p1/changes': json({ changes: [newest, older, oldest, notBuilt] }) },
      ),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/plan');
    const state = await stateOf();
    const history = within(await within(state).findByRole('region', { name: 'Your changes' }));
    expect(calls.some((c) => c.url === '/api/projects/p1/changes' && c.method === 'GET')).toBe(true);

    const plans = history.getAllByRole('listitem').filter((li) => li.classList.contains('change-plan'));
    expect(plans.map((li) => li.querySelector('.change-plan-title').textContent)).toEqual([
      'Seller portal',
      'Opening hours',
      'Add a gluten-free filter to the menu.',
    ]);
    const [first, second, third] = plans.map((li) => within(li));
    expect(first.getByText('All 3 steps live')).toBeInTheDocument();
    expect(first.getByText(/^Accepted 25 November · 3 steps$/)).toBeInTheDocument();
    // The newest is open: its steps, each with when it went live and what changed.
    expect(first.getByRole('button', { name: 'Hide its steps' })).toHaveAttribute('aria-expanded', 'true');
    const steps = first.getAllByRole('listitem');
    expect(steps.map((li) => li.querySelector('.plan-step-state').textContent)).toEqual(['Live', 'Live', 'Live']);
    expect(steps[1].querySelector('time')).toHaveAttribute('dateTime', '2026-11-25T10:40:00Z');
    expect(within(steps[1]).getByRole('link', { name: /See what changed/ })).toHaveAttribute(
      'href',
      'https://github.com/rak-apps/rosies-bakery/pull/8',
    );
    expect(within(steps[2]).queryByRole('link', { name: /See what changed/ })).not.toBeInTheDocument();

    // The rest fold to a line, and open.
    expect(second.getByText('Both steps live')).toBeInTheDocument();
    expect(second.getByText(/^Asked for on 22 November · 2 steps$/)).toBeInTheDocument();
    const toggle = second.getByRole('button', { name: 'Show its 2 steps' });
    expect(second.queryByText('Closed days')).not.toBeInTheDocument();
    await user.click(toggle);
    expect(second.getByText('Closed days')).toBeVisible();
    expect(second.getByRole('button', { name: 'Hide its steps' })).toBeInTheDocument();

    // A change of one step is one line: live, with no steps to open.
    expect(third.getByText('Live')).toBeInTheDocument();
    expect(third.queryByRole('button', { name: /its steps/ })).not.toBeInTheDocument();
    // One never accepted is not something built.
    expect(history.queryByText('Never accepted')).not.toBeInTheDocument();
  });

  it('a plan waiting for credits, or stopped, says so in the history', async () => {
    const waiting = plan({
      id: 'c2',
      status: 'accepted',
      progress: [{ state: 'live', live_at: '2026-11-25T10:00:00Z' }, { state: 'waiting_credits' }, { state: 'pending' }],
      step_now: 2,
    });
    const stopped = plan({ id: 'c1', title: 'Opening hours', status: 'failed', progress: [{ state: 'live' }, { state: 'failed', error: 'It broke.' }, { state: 'pending' }] });
    mockFetch(
      routes(
        { project: live(), spec: spec({ status: 'accepted' }), change: null, builds: [DONE] },
        { 'GET /api/projects/p1/changes': json({ changes: [waiting, stopped] }) },
      ),
    );
    renderApp('/projects/p1/plan');
    const history = within(await within(await stateOf()).findByRole('region', { name: 'Your changes' }));
    expect(history.getByText('Waiting for credits')).toBeInTheDocument();
    expect(history.getByText('Stopped at step 2')).toBeInTheDocument();
    const steps = history.getAllByRole('listitem').filter((li) => li.classList.contains('plan-step'));
    expect(steps.map((li) => li.querySelector('.plan-step-state').textContent)).toEqual(['Live', 'Waits for credits', 'Later']);
    // The history says why a step stopped: nothing beside it does.
    await userEvent.setup().click(history.getByRole('button', { name: 'Show its 3 steps' }));
    expect(history.getByText('It broke.')).toHaveClass('plan-step-error');
  });

  it('a change that gave the project apps shows them under its steps, and on the line of a change of one step', async () => {
    const SELLER = { name: 'seller', title: 'Seller app', for: 'Sellers list their products and see their orders.' };
    const portal = plan({
      id: 'c2',
      status: 'done',
      apps: [SELLER],
      progress: PORTAL_STEPS.map(() => ({ state: 'live', live_at: '2026-11-25T10:00:00Z' })),
    });
    const oneStep = {
      id: 'c1',
      project_id: 'p1',
      description: 'A rider app for the delivery riders.',
      status: 'done',
      created_at: '2026-11-21T09:00:00Z',
      apps: [{ name: 'rider', title: 'Rider app', for: 'Riders take the orders to deliver.' }],
    };
    mockFetch(
      routes(
        { project: live(), spec: spec({ status: 'accepted' }), change: null, builds: [DONE] },
        { 'GET /api/projects/p1/changes': json({ changes: [portal, oneStep] }) },
      ),
    );
    renderApp('/projects/p1/plan');
    const history = within(await within(await stateOf()).findByRole('region', { name: 'Your changes' }));
    const [first, second] = history
      .getAllByRole('listitem')
      .filter((li) => li.classList.contains('change-plan'))
      .map((li) => within(li));
    // The newest is open: its steps, then its apps.
    const apps = first.getByRole('list', { name: 'Its apps' });
    expect(within(apps).getByText('Seller app')).toBeInTheDocument();
    expect(within(apps).getByText('seller')).toHaveClass('plan-app-name');
    expect(within(apps).getByText('Sellers list their products and see their orders.')).toBeInTheDocument();
    const steps = first.getByRole('list', { name: 'Seller portal: its steps' });
    expect(steps.compareDocumentPosition(apps) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // A change of one step has no steps to open, so its apps are on its line.
    expect(within(second.getByRole('list', { name: 'Its apps' })).getByText('Rider app')).toBeInTheDocument();
  });

  it('nothing built since, or a project not live: no card', async () => {
    const { calls } = mockFetch(routes({ project: project({ status: 'spec_proposed' }), spec: spec(), builds: [] }));
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    await within(state).findByRole('region', { name: 'Cake orders' });
    expect(within(state).queryByRole('region', { name: 'Your changes' })).not.toBeInTheDocument();
    expect(nav().queryByRole('link', { name: 'Steps' })).not.toBeInTheDocument();
    // Not live, no change: nothing to read.
    expect(calls.some((c) => c.url === '/api/projects/p1/changes')).toBe(false);
  });
});

describe("a plan's apps", () => {
  it('lists each app with its title, its word and who it is for, and opens one with an address', () => {
    render(
      <PlanApps
        apps={[
          { name: 'partner', title: 'Partner app', for: 'Shopkeepers list their stock.', url: 'https://partner-shops.example' },
          { name: 'rider', title: 'Rider app', for: 'Riders deliver.', url: 'javascript:alert(1)' },
        ]}
        note="They share your app’s data."
      />,
    );
    expect(screen.getByRole('heading', { name: '2 more apps' })).toBeInTheDocument();
    const items = within(screen.getByRole('list', { name: '2 more apps' })).getAllByRole('listitem');
    expect(items.map((li) => li.querySelector('.plan-app-title').textContent)).toEqual(['Partner app partner', 'Rider app rider']);
    expect(within(items[0]).getByRole('link', { name: /Open Partner app/ })).toHaveAttribute('href', 'https://partner-shops.example/');
    // An address that is not a web page's is not a link.
    expect(within(items[1]).queryByRole('link')).not.toBeInTheDocument();
    expect(screen.getByText('They share your app’s data.')).toBeInTheDocument();
  });

  it('says nothing for a plan of none, and its heading in words', () => {
    for (const apps of [undefined, null, [], [{ title: 'No name' }]]) {
      const { container, unmount } = render(<PlanApps apps={apps} />);
      expect(container).toBeEmptyDOMElement();
      unmount();
    }
    expect(moreAppsWords(1)).toBe('One more app');
    expect(moreAppsWords(3)).toBe('3 more apps');
    render(<PlanApps apps={[{ name: 'staff', title: 'Staff', for: 'The staff.' }]} title="Its apps" />);
    expect(screen.getByRole('heading', { name: 'Its apps' })).toBeInTheDocument();
  });
});

describe('change plans in words', () => {
  it('reads a change kept before plans as one step, its description', () => {
    expect(changeSteps({ description: 'Add a menu.' })).toEqual([{ title: '', description: 'Add a menu.' }]);
    expect(changeSteps({ description: 'Add a menu.', steps: [] })).toHaveLength(1);
    expect(planProgress({ description: 'x', status: 'done' }).map((s) => s.state)).toEqual(['live']);
    expect(planProgress({ description: 'x', status: 'accepted' }).map((s) => s.state)).toEqual(['pending']);
    expect(changeName({ description: '## Add a **menu** page\n\nMore here.' })).toBe('Add a menu page');
    expect(changeName({ description: 'word '.repeat(40) })).toMatch(/^word( word)*…$/);
    expect(changeName({ title: 'Seller portal', description: 'x' })).toBe('Seller portal');
  });

  it('says an estimate as a person does, and nothing without one', () => {
    expect(estimateWords({ credits_low: 6, credits_high: 9 })).toBe('about 6–9 credits');
    expect(estimateWords({ credits_low: 2.46, credits_high: 2.5 })).toBe('about 2.5 credits');
    expect(estimateWords({ credits_low: 1, credits_high: 1 })).toBe('about 1 credit');
    expect(estimateWords({ credits_low: 0.8, credits_high: 1.25 })).toBe('about 0.8–1.3 credits');
    expect(estimateWords(null)).toBe('');
    expect(estimateWords({})).toBe('');
  });

  it("says where a plan stands, and the step it's at", () => {
    const p = (progress, status = 'accepted', o = {}) => plan({ status, progress: progress.map((state) => ({ state })), ...o });
    expect(planStanding(p(['pending', 'pending', 'pending'], 'proposed'))).toEqual({ tone: 'accent', words: 'Waiting for you' });
    expect(planStanding(p(['live', 'building', 'pending']))).toEqual({ tone: 'progress', words: 'Building step 2 of 3' });
    expect(planStanding(p(['live', 'waiting_credits', 'pending']))).toEqual({ tone: 'neutral', words: 'Waiting for credits' });
    expect(planStanding(p(['live', 'failed', 'pending'], 'failed'))).toEqual({ tone: 'err', words: 'Stopped at step 2' });
    expect(planStanding(p(['live', 'live', 'live'], 'done'))).toEqual({ tone: 'ok', words: 'All 3 steps live' });
    expect(planStanding(p(['pending', 'pending', 'pending']))).toEqual({ tone: 'neutral', words: 'Next in line' });
    expect(planStepNow(p(['live', 'building', 'pending']))).toBe(2);
    expect(planStepNow(p(['live', 'pending', 'pending'], 'accepted', { step_now: 3 }))).toBe(3);
  });

  it('says a proposal in the chat with its title and steps', () => {
    expect(proposedWords(plan())).toBe('Proposed a change: Seller portal, in 3 steps');
    expect(proposedWords(plan({ steps: [PORTAL_STEPS[0]] }))).toBe('Proposed a change: Seller portal');
    expect(proposedWords(plan({ amends: 'c0' }))).toBe('Proposed new steps: Seller portal');
    expect(proposedWords({ description: 'Add a menu.' })).toBe('Proposed a change to your app');
  });

  it("tells a plan's step going live, and its end, as the first build's steps are told", () => {
    const data = (o) => ({ event: 'change_live', build_id: 'b3', build_kind: 'change', url: LIVE, sentence: 'x', ...o });
    expect(noticeLook(data({ change_step: 2, change_steps: 4 }))).toEqual({ tone: 'ok', icon: 'check', label: 'Step 2 of 4 live' });
    expect(noticeLook(data({ change_step: 4, change_steps: 4 }))).toEqual({ tone: 'ok', icon: 'rocket', label: 'Change live' });
    expect(noticeLook(data({}))).toEqual({ tone: 'ok', icon: 'check', label: 'Change live' });

    const step = momentOfNotice(message(9, { kind: 'notice', text: 'x', data: data({ change_step: 2, change_steps: 4, title: 'Product list', change_title: 'Seller portal' }) }));
    expect(step.kind).toBe(MOMENT.CHANGE_LIVE);
    const words = momentWords(step, { project: "Rosie's Bakery" });
    expect(words.heading).toBe('Step 2 of 4 is live!');
    expect(words.text).toBe('Product list is up for your customers, part of Seller portal. Step 3 is on its way.');
    const end = momentWords(momentOfNotice(message(10, { kind: 'notice', text: 'x', data: data({ change_step: 4, change_steps: 4, change_title: 'Seller portal' }) })));
    expect(end.heading).toBe('Your change is live!');
    expect(end.text).toBe('All 4 steps of Seller portal are live. Tell the planner if anything else should change.');
    expect(end.celebrate).toBe('big');
  });
});

describe('the change plans api', () => {
  it('lists a project’s plans, and resumes one, with X-RAK', async () => {
    const { calls } = mockFetch({
      'GET /api/projects/p1/changes': json({ changes: [plan()] }),
      'GET /api/projects/p2/changes': json([plan({ id: 'c9' })]),
      'GET /api/projects/p3/changes': json({}),
      'POST /api/projects/p1/changes/c1/resume': json({ change: plan({ status: 'accepted' }), build: build({ id: 'b5' }) }, { status: 202 }),
    });
    expect((await listChanges('p1')).map((c) => c.id)).toEqual(['c1']);
    expect((await listChanges('p2')).map((c) => c.id)).toEqual(['c9']);
    expect(await listChanges('p3')).toEqual([]);
    const answer = await resumeChange('p1', 'c1');
    expect(answer.build.id).toBe('b5');
    expect(answer.change.status).toBe('accepted');
    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/projects/p1/changes/c1/resume');
    expect(post.headers.get('X-RAK')).toBe('1');
  });
});
