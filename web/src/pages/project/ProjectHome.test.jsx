import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  FREE,
  STEPS,
  USER,
  accountBody,
  atPhoneWidth,
  build,
  event,
  json,
  message,
  mockFetch,
  project,
  questionsCard,
  renderApp,
  spec,
  sse,
} from '../../test/helpers.jsx';
import { DOCK_KEY } from './ChatDock.jsx';
import { hasStarted, projectView, sectionsOf } from './sections.js';

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';
const DONE = build({ status: 'succeeded', stage: 'done' });

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

function routes(body, extra = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': typeof body === 'function' ? body : json(body),
    'GET /api/projects/p1/messages': json({ messages: [] }),
    ...extra,
  };
}

const at = () => screen.getByTestId('location').textContent;
const home = () => screen.findByRole('region', { name: 'Home' });
const tiles = (group) => within(screen.getByRole('region', { name: group })).getAllByRole('link');
const words = (links) => links.map((a) => a.textContent);

const states = {
  planning: { project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS }), builds: [] },
  building: (() => {
    const b = build({ status: 'running', stage: 'run' });
    return { project: project({ status: 'building' }), spec: spec({ status: 'accepted', steps: STEPS }), build: b, builds: [b] };
  })(),
  live: {
    project: project({ status: 'live', live_url: LIVE }),
    spec: spec({ status: 'accepted', steps: STEPS }),
    change: { id: 'c1', project_id: 'p1', description: 'A gluten-free filter.', status: 'proposed' },
    builds: [DONE],
  },
  failed: (() => {
    const b = build({ status: 'failed', stage: 'run', error: 'The builder ran out of turns.' });
    return { project: project({ status: 'failed', error: 'The build failed.' }), spec: spec({ status: 'accepted' }), builds: [b] };
  })(),
};

describe('which sections a project has', () => {
  const ids = (data, o) => sectionsOf(projectView(data, o)).map((s) => s.id);

  it('none of an app before its first build, but the plan', () => {
    expect(hasStarted(states.planning)).toBe(false);
    expect(ids(states.planning)).toEqual(['spec']);
    // The background build a palette choice begins is no app yet.
    const background = build({ spec_id: '', status: 'running', stage: 'go' });
    expect(hasStarted({ ...states.planning, build: background, builds: [background] })).toBe(false);
  });

  it('while it is built: its progress, lit, and the plan', () => {
    expect(hasStarted(states.building)).toBe(true);
    const s = sectionsOf(projectView(states.building));
    expect(s.map((x) => x.id)).toEqual(['build', 'spec']);
    expect(s[0]).toMatchObject({ label: 'Progress', badge: { tone: 'progress' } });
  });

  it('live: the app’s own parts, a change waiting, and what was built', () => {
    const s = sectionsOf(projectView(states.live));
    expect(s.map((x) => x.id)).toEqual(['changes', 'spec', 'builds', 'walkthrough', 'versions', 'design', 'android', 'payments', 'domain', 'data']);
    expect(s.find((x) => x.id === 'changes').badge).toMatchObject({ tone: 'accent', words: 'waiting for you' });
  });

  it('failed: the last build, marked, and Test numbers and Go Pro where the plan has them', () => {
    expect(sectionsOf(projectView(states.failed)).map((x) => [x.id, x.label, x.badge?.tone ?? ''])).toEqual([
      ['build', 'Last build', 'err'],
      ['spec', 'What we’re building', ''],
      ['builds', 'Builds', ''],
    ]);
    const free = accountBody({ plan: FREE });
    expect(ids({ ...states.live, change: null }, { account: free })).toEqual([
      'spec',
      'builds',
      'walkthrough',
      'versions',
      'design',
      'android',
      'payments',
      'domain',
      'data',
      'test-numbers',
      'go-pro',
    ]);
  });
});

describe('the home screen on a phone', () => {
  beforeEach(() => atPhoneWidth(390));

  it('a project with no app yet opens on its chat, the plan a tap away', async () => {
    mockFetch(routes(states.planning));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    expect(await screen.findByRole('log')).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Home' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Open the chat/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Close the chat' })).not.toBeInTheDocument();

    await user.click(screen.getByRole('link', { name: /^Your plan.*waiting for you/ }));
    expect(at()).toBe('/projects/p1/spec');
    expect(await screen.findByRole('heading', { level: 1, name: 'What we’re building' })).toHaveFocus();
    expect(screen.queryByRole('log')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(at()).toBe('/projects/p1');
    expect(await screen.findByRole('log')).toBeInTheDocument();
  });

  it('building: the build on top, and its tiles', async () => {
    mockFetch(routes(states.building, { 'GET /api/projects/p1/builds/b1/events': json({ build: states.building.build, events: [] }) }));
    renderApp('/projects/p1');
    const h = within(await home());
    expect(await h.findByRole('heading', { name: 'Step 1 of 3: Browse shops' })).toBeInTheDocument();
    expect(words(tiles('How it’s made'))).toEqual(['Progress, being built now', 'What we’re building']);
    expect(screen.queryByRole('region', { name: 'Your app' })).not.toBeInTheDocument();
  });

  it('live: the address on top, a change waiting, and a tile for each part', async () => {
    mockFetch(routes(states.live));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const h = within(await home());
    expect(await h.findByRole('heading', { name: 'Your app is live' })).toBeInTheDocument();
    expect(h.getByRole('link', { name: /Open your app/ })).toHaveAttribute('href', `${LIVE}/`);
    expect(words(tiles('Your app'))).toEqual(['Walkthrough', 'Versions', 'Design', 'Android app', 'Online payments', 'Your own domain', 'Bring your data']);
    expect(words(tiles('How it’s made'))).toEqual(['Changes, waiting for you', 'What we’re building', 'Builds']);

    // A tile opens its section as a screen of its own; Back comes home, to the tile.
    await user.click(h.getByRole('link', { name: 'Builds' }));
    expect(at()).toBe('/projects/p1/builds');
    expect(screen.queryByRole('region', { name: 'Home' })).not.toBeInTheDocument();
    expect(await screen.findByRole('heading', { level: 1, name: 'Builds' })).toHaveFocus();
    expect(screen.getByRole('list', { name: 'Builds, newest first' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(at()).toBe('/projects/p1');
    await waitFor(() => expect(screen.getByRole('link', { name: 'Builds' })).toHaveFocus());
  });

  it('failed: why, on top, with what to do next', async () => {
    mockFetch(routes(states.failed, { 'GET /api/projects/p1/builds/b1/events': json({ build: states.failed.builds[0], events: [] }) }));
    renderApp('/projects/p1');
    const h = within(await home());
    expect(await h.findByRole('heading', { name: 'The build didn’t finish' })).toBeInTheDocument();
    expect(h.getByText('The builder ran out of turns.')).toBeInTheDocument();
    expect(h.getByRole('link', { name: 'See how far it got' })).toHaveAttribute('href', '/projects/p1/build');
    expect(words(tiles('How it’s made'))).toEqual(['Last build, needs a look', 'What we’re building', 'Builds']);
  });
});

describe('the chat on a phone', () => {
  beforeEach(() => atPhoneWidth(390));

  it('waits behind its button, opens over the screen at its own address, and closes with × or Escape', async () => {
    mockFetch(routes(states.live));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await home();
    expect(screen.queryByRole('log')).not.toBeInTheDocument();
    const fab = screen.getByRole('button', { name: 'Open the chat' });

    await user.click(fab);
    expect(at()).toBe('/projects/p1/chat');
    expect(await screen.findByRole('log')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Close the chat' })).toHaveFocus();
    expect(screen.queryByRole('region', { name: 'Home' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Open the chat' })).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Close the chat' }));
    expect(at()).toBe('/projects/p1');
    expect(screen.queryByRole('log')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Open the chat' })).toHaveFocus();

    await user.click(screen.getByRole('button', { name: 'Open the chat' }));
    expect(await screen.findByRole('log')).toBeInTheDocument();
    await user.keyboard('{Escape}');
    expect(at()).toBe('/projects/p1');
    expect(screen.queryByRole('log')).not.toBeInTheDocument();
  });

  it('opened at its own address (Android’s Back closes it): × goes home', async () => {
    mockFetch(routes(states.live));
    const user = userEvent.setup();
    renderApp('/projects/p1/chat');
    expect(await screen.findByRole('log')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Close the chat' }));
    expect(at()).toBe('/projects/p1');
    expect(await home()).toBeInTheDocument();
  });

  it('its button lights while the planner waits for an answer', async () => {
    mockFetch(routes(states.live, { 'GET /api/projects/p1/messages': json({ messages: [message(1, { role: 'user', text: 'Hi' }), questionsCard(2)] }) }));
    renderApp('/projects/p1');
    await home();
    expect(await screen.findByRole('button', { name: 'Open the chat: the planner waits for you' })).toBeInTheDocument();
    expect(screen.getByTestId('chat-dot')).toBeInTheDocument();
  });

  it('its button lights when the planner answers while it is closed, and goes out once it is opened', async () => {
    const stream = sse(
      [event('message', { message: message(3, { role: 'user', text: 'Hello' }) }), event('text', { delta: 'Hi there.' }), event('done', { message: message(4, { text: 'Hi there.' }) })],
      { gated: true },
    );
    mockFetch(routes(states.live, { 'POST /api/projects/p1/messages': () => stream.response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await home();
    await user.click(screen.getByRole('button', { name: 'Open the chat' }));
    await user.type(await screen.findByLabelText('Message the planner'), 'Hello{Enter}');
    await user.click(screen.getByRole('button', { name: 'Close the chat' }));
    expect(screen.getByRole('button', { name: 'Open the chat' })).toBeInTheDocument();

    for (let i = 0; i < 3; i++) await act(async () => stream.gate());
    const lit = await screen.findByRole('button', { name: 'Open the chat: the planner answered' });
    expect(screen.getByTestId('chat-dot')).toBeInTheDocument();

    // The conversation was kept as it went on: the answer is there.
    await user.click(lit);
    expect(await within(screen.getByRole('log')).findByText('Hi there.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Close the chat' }));
    expect(screen.getByRole('button', { name: 'Open the chat' })).toBeInTheDocument();
    expect(screen.queryByTestId('chat-dot')).not.toBeInTheDocument();
  });
});

describe('the chat on a desktop', () => {
  it('a project with no app yet: the chat is the page, the plan in the side bar', async () => {
    mockFetch(routes(states.planning));
    renderApp('/projects/p1');
    expect(await screen.findByRole('log')).toBeInTheDocument();
    const nav = within(screen.getByRole('navigation', { name: 'Your project' }));
    expect(nav.getByRole('link', { name: 'Chat with the planner' })).toHaveAttribute('aria-current', 'page');
    expect(nav.getByRole('link', { name: /What we’re building/ })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Home' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Close the chat' })).not.toBeInTheDocument();
  });

  it('docked beside the sections; closed to its button, and that choice remembered', async () => {
    mockFetch(routes(states.live));
    const user = userEvent.setup();
    const first = renderApp('/projects/p1');
    await home();
    const log = screen.getByRole('log');
    await user.click(within(screen.getByRole('navigation', { name: 'Your project' })).getByRole('link', { name: 'Walkthrough' }));
    // The same conversation, kept as the section changes.
    expect(screen.getByRole('log')).toBe(log);

    await user.click(screen.getByRole('button', { name: 'Close the chat' }));
    expect(screen.queryByRole('log')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Open the chat' })).toHaveFocus();
    expect(localStorage.getItem(DOCK_KEY)).toBe('closed');
    first.unmount();

    renderApp('/projects/p1');
    await home();
    expect(screen.queryByRole('log')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Open the chat' }));
    expect(screen.getByRole('log')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Close the chat' })).toHaveFocus();
    expect(localStorage.getItem(DOCK_KEY)).toBe('open');
  });

  it('the chat’s own address opens it docked', async () => {
    localStorage.setItem(DOCK_KEY, 'closed');
    mockFetch(routes(states.live));
    renderApp('/projects/p1/chat');
    await home();
    expect(screen.getByRole('log')).toBeInTheDocument();
    await waitFor(() => expect(at()).toBe('/projects/p1'));
  });
});

describe('a section’s own address', () => {
  it('each section is a screen of its own', async () => {
    mockFetch(routes(states.live));
    renderApp('/projects/p1/builds');
    expect(await screen.findByRole('heading', { level: 2, name: 'Builds' })).toBeInTheDocument();
    const list = screen.getByRole('list', { name: 'Builds, newest first' });
    expect(within(list).getByText('Step 1 of 3: Browse shops')).toBeInTheDocument();
    expect(within(list).getByText(/^Finished/)).toBeInTheDocument();
    expect(within(screen.getByRole('navigation', { name: 'Your project' })).getByRole('link', { name: 'Builds' })).toHaveAttribute(
      'aria-current',
      'page',
    );
  });

  it('a section with nothing in it says so', async () => {
    mockFetch(routes({ ...states.live, change: null }));
    renderApp('/projects/p1/changes');
    expect(await screen.findByRole('heading', { name: 'No change waits for you' })).toBeInTheDocument();
  });

  it('an address of no section is home', async () => {
    mockFetch(routes(states.live));
    renderApp('/projects/p1/nothing-here');
    await waitFor(() => expect(at()).toBe('/projects/p1'));
    expect(await home()).toBeInTheDocument();
  });

  it('links from before go where their part now is: #project-state home, #change-card to the change', async () => {
    mockFetch(routes(states.live));
    const view = renderApp('/projects/p1#project-state');
    expect(await home()).toBeInTheDocument();
    expect(at()).toBe('/projects/p1');
    view.unmount();

    renderApp('/projects/p1#change-card');
    await waitFor(() => expect(at()).toBe('/projects/p1/changes'));
    expect(await screen.findByRole('button', { name: 'Accept change' })).toBeInTheDocument();
  });
});
