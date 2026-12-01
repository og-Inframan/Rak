import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  PALETTES,
  PRO,
  STEPS,
  USER,
  accountBody,
  build,
  choiceReply,
  designCard,
  event,
  json,
  message,
  mockFetch,
  palettesCard,
  project,
  renderApp,
  spec,
  sse,
} from '../../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const HELLO = [message(1, { role: 'user', text: 'Hello' }), message(2, { text: 'Hi! What does your business do?' })];

function routes(extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/account': json(accountBody()),
    'GET /api/projects/p1': json({ project: project(), builds: [] }),
    'GET /api/projects/p1/messages': json({ messages: HELLO }),
    'GET /api/projects/p1/test-numbers': json({ numbers: [], max: 10, phone_codes: false }),
    // A live app's Android app card has nothing to say here.
    'GET /api/projects/p1/android': json({ android: { available: false, reason: 'not_live' } }),
    ...extra,
  };
}

const OUT_OF_CREDITS = {
  error: 'You have used this month’s credits. Free gives 8 more on 20 December, or upgrade for more now.',
  code: 'out_of_credits',
  balance: -0.1,
  plan: 'free',
};

/** What the page shows now: home, or the section it is at. */
const stateOf = async () => {
  await waitFor(() => expect(document.querySelector('.project-main')).not.toBeNull());
  return document.querySelector('.project-main');
};

describe('credits in the chat', () => {
  it("each turn's charge changes the header's credits", async () => {
    const stream = sse([
      event('text', { delta: 'Lovely!' }),
      event('done', { message: message(4, { text: 'Lovely!' }) }),
      event('credits', { balance: 6.21, balance_words: '6.2' }),
    ]);
    mockFetch(routes({ 'POST /api/projects/p1/messages': () => stream.response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    expect(await screen.findByRole('link', { name: /6\.4 credits/ })).toBeInTheDocument();
    await screen.findByText('Hello');
    await user.type(screen.getByLabelText('Message the planner'), 'I run a bakery.{Enter}');
    expect(await screen.findByRole('link', { name: /6\.2 credits/ })).toHaveTextContent('6.2 credits');
  });

  it('out of credits: its sentence, with Go Pro, and the words kept to send later', async () => {
    mockFetch(routes({ 'POST /api/projects/p1/messages': json(OUT_OF_CREDITS, { status: 402 }) }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await screen.findByText('Hello');
    const box = screen.getByLabelText('Message the planner');
    await user.type(box, 'Add a menu.{Enter}');
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(OUT_OF_CREDITS.error);
    expect(within(alert).getByRole('link', { name: 'Go Pro' })).toHaveAttribute('href', '/account');
    expect(box).toHaveValue('Add a menu.');
  });

  it('out of credits on Pro has no Go Pro: its sentence says when they come again', async () => {
    const refusal = { ...OUT_OF_CREDITS, error: 'You have used this month’s credits. Your next 100 come on 20 December.', plan: 'pro' };
    mockFetch(
      routes({
        'GET /api/account': json(accountBody({ plan: PRO })),
        'POST /api/projects/p1/messages': json(refusal, { status: 402 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await screen.findByText('Hello');
    await user.type(screen.getByLabelText('Message the planner'), 'Add a menu.{Enter}');
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Your next 100 come on 20 December.');
    expect(within(alert).queryByRole('link')).not.toBeInTheDocument();
  });

  it("RAK's own cap on Free says its sentence, and where the plans are", async () => {
    const busy = {
      error: 'RAK has done all the free building it can for now. Try again after 12:00 AM on 26 November, or upgrade to go on now.',
      code: 'rak_busy',
    };
    mockFetch(routes({ 'POST /api/projects/p1/messages': json(busy, { status: 503 }) }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await screen.findByText('Hello');
    await user.type(screen.getByLabelText('Message the planner'), 'Add a menu.{Enter}');
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(busy.error);
    expect(within(alert).getByRole('link', { name: 'See the plans' })).toHaveAttribute('href', '/pricing');
  });
});

describe('a design on Free', () => {
  const drawn = [
    message(1, { role: 'user', text: 'Cakes.' }),
    palettesCard(2),
    message(3, { text: 'The plan, and three palettes.' }),
    choiceReply(4, 2, 1),
    designCard(5, 'Crust', 'Warm and plain.', PALETTES[1]),
    message(6, { text: 'Your design.' }),
  ];
  const proposed = json({ project: project({ status: 'spec_proposed' }), spec: spec({ palette: PALETTES[1] }), builds: [] });

  it('says under the one design that Pro shows three', async () => {
    mockFetch(routes({ 'GET /api/projects/p1': proposed, 'GET /api/projects/p1/messages': json({ messages: drawn }) }));
    renderApp('/projects/p1/spec');
    const log = await screen.findByRole('log');
    await within(log).findByText('Your design.');
    const note = await within(log).findByText((_, el) => el?.classList?.contains('locked-note') && el.textContent === 'Free shows one design. Go Pro for three.');
    expect(within(note).getByRole('link', { name: 'Go Pro for three.' })).toHaveAttribute('href', '/pricing');
    // The plan card says one design, not three.
    const state = await stateOf();
    expect(within(state).getByText('Build with the design in the chat')).toBeInTheDocument();
  });

  it('says nothing of it on Pro', async () => {
    mockFetch(
      routes({
        'GET /api/account': json(accountBody({ plan: PRO })),
        'GET /api/projects/p1': proposed,
        'GET /api/projects/p1/messages': json({ messages: drawn }),
      }),
    );
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    await within(log).findByText('Your design.');
    await screen.findByRole('link', { name: /credits/ });
    expect(within(log).queryByText(/shows one design/)).not.toBeInTheDocument();
  });

  it('a build refused for credits says so under the design, with Go Pro', async () => {
    mockFetch(
      routes({
        'GET /api/projects/p1': proposed,
        'GET /api/projects/p1/messages': json({ messages: drawn }),
        'POST /api/projects/p1/build': json({ ...OUT_OF_CREDITS, error: 'A build needs 2 credits, and you have 0.4.' }, { status: 402 }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    await within(log).findByText('Your design.');
    const crust = within(log).getByRole('listitem', { name: 'Crust' });
    await user.click(within(crust).getByRole('button', { name: 'Build with this design' }));
    const alert = await within(crust).findByRole('alert');
    expect(alert).toHaveTextContent('A build needs 2 credits, and you have 0.4.');
    expect(within(alert).getByRole('link', { name: 'Go Pro' })).toHaveAttribute('href', '/account');
  });
});

describe('the plan card on Free', () => {
  it('names its one step, with nothing said of steps Free would not build', async () => {
    const one = spec({ steps: [{ title: 'Order a cake', description: 'Pick a cake and a time to collect it.' }] });
    mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: one, builds: [] }) }));
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    expect(await within(state).findByRole('heading', { name: 'Built in one step' })).toBeInTheDocument();
    expect(within(state).getByText('Order a cake')).toBeInTheDocument();
    expect(within(state).getByText('Pick a cake and a time to collect it.')).toBeInTheDocument();
    await screen.findByRole('link', { name: /credits/ });
    expect(within(state).queryByText(/smallest app|in one step\./)).not.toBeInTheDocument();
    expect(within(state).queryByRole('link', { name: /step by step/ })).not.toBeInTheDocument();
  });

  it('a plan of several steps says Free builds every one, as far as its credits go', async () => {
    mockFetch(routes({ 'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS }), builds: [] }) }));
    renderApp('/projects/p1/spec');
    const state = await stateOf();
    expect(await within(state).findByRole('heading', { name: 'Built in 3 steps' })).toBeInTheDocument();
    expect(within(state).getByText('Every step is built and put live in turn, as far as your credits go.')).toBeInTheDocument();
    await screen.findByRole('link', { name: /credits/ });
    expect(within(state).queryByText(/Go Pro/)).not.toBeInTheDocument();
  });

  it('a build the orchestrator stopped for credits says so, with Go Pro', async () => {
    const failed = build({ status: 'failed', stage: 'run', error: 'out_of_credits: A build needs 2 credits, and you have 0.4.' });
    mockFetch(
      routes({
        'GET /api/projects/p1': json({ project: project({ status: 'failed' }), spec: spec({ status: 'accepted' }), build: failed, builds: [failed] }),
        'GET /api/projects/p1/builds/b1/events': json({ build: failed, events: [] }),
      }),
    );
    renderApp('/projects/p1');
    const state = await stateOf();
    expect(await within(state).findByRole('heading', { name: 'The build needs more credits' })).toBeInTheDocument();
    expect(within(state).getByText('A build needs 2 credits, and you have 0.4.')).toBeInTheDocument();
    expect(within(state).queryByText(/out_of_credits/)).not.toBeInTheDocument();
    expect(await within(state).findByRole('link', { name: 'Go Pro' })).toHaveAttribute('href', '/account');
  });
});

describe('a change refused for credits', () => {
  it('says so on the change, with Go Pro', async () => {
    const live = project({ status: 'live', live_url: 'https://web-rosies-bakery.example.live' });
    mockFetch(
      routes({
        'GET /api/projects/p1': json({
          project: live,
          spec: spec({ status: 'accepted' }),
          change: { id: 'c1', project_id: 'p1', status: 'proposed', description: 'Add a menu page.' },
          builds: [build({ status: 'succeeded', stage: 'done' })],
        }),
        'POST /api/projects/p1/changes/c1/accept': json(OUT_OF_CREDITS, { status: 402 }),
        'GET /api/projects/p1/imports': json({ can_import: true, why: '', import: null }),
        'GET /api/projects/p1/walkthrough': json({ walkthrough: null }),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1/changes');
    const state = await stateOf();
    await user.click(await within(state).findByRole('button', { name: 'Accept change' }));
    const alert = await within(state).findByRole('alert');
    expect(alert).toHaveTextContent(OUT_OF_CREDITS.error);
    expect(within(alert).getByRole('link', { name: 'Go Pro' })).toBeInTheDocument();
  });
});

describe('new projects at the plan’s limit', () => {
  it('New project is held, saying why', async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/account': json(accountBody({ apps: { count: 1, max: 1 } })),
      'GET /api/projects': json({ projects: [project()] }),
    });
    const user = userEvent.setup();
    renderApp('/projects');
    await screen.findByRole('link', { name: "Rosie's Bakery" });
    const button = screen.getByRole('button', { name: 'New project' });
    await waitFor(() => expect(button).toBeDisabled());
    const why = screen.getByText(/Free has room for one app, and you have it\./);
    expect(button).toHaveAttribute('aria-describedby', why.id);
    expect(within(why).getByRole('link', { name: 'Go Pro for up to three.' })).toHaveAttribute('href', '/account');
    await user.click(button);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it("a refusal at the plan's limit says its sentence in the dialog", async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/account': json(accountBody()),
      'GET /api/projects': json({ projects: [] }),
      'POST /api/projects': json({ error: 'Free has room for one app. Go Pro for up to three.', code: 'plan_limit', upgrade: true }, { status: 403 }),
    });
    const user = userEvent.setup();
    renderApp('/projects');
    await screen.findByText('No projects yet');
    await user.click(screen.getAllByRole('button', { name: 'New project' })[0]);
    const dialog = screen.getByRole('dialog', { name: 'New project' });
    await user.type(within(dialog).getByLabelText('Project name'), 'Second');
    await user.click(within(dialog).getByRole('button', { name: 'Create project' }));
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent('Free has room for one app. Go Pro for up to three.');
    expect(within(alert).getByRole('link', { name: 'See the plans' })).toHaveAttribute('href', '/pricing');
  });
});
