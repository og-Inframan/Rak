import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { CHOICE_KEY } from '../../lib/notify.js';
import { Celebration } from './Moments.jsx';
import {
  PALETTES,
  STEPS,
  USER,
  atPhoneWidth,
  build,
  designCard,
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

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';
const HELLO = [message(1, { role: 'user', text: 'I run a bakery.' }), message(2, { text: 'Lovely, a plan.' })];

/** The browser's notifications, as a test can watch them. */
function fakeNotifications({ permission = 'granted', answer = 'granted' } = {}) {
  const shown = [];
  function FakeNotification(title, options = {}) {
    this.title = title;
    this.options = options;
    this.close = vi.fn();
    shown.push(this);
  }
  FakeNotification.permission = permission;
  FakeNotification.requestPermission = vi.fn(async () => {
    FakeNotification.permission = answer;
    return answer;
  });
  window.Notification = FakeNotification;
  return { shown, N: FakeNotification };
}

let visibility = 'visible';
let focused = true;

function setPage({ hidden, hasFocus }) {
  visibility = hidden ? 'hidden' : 'visible';
  focused = hasFocus;
}

async function leavePage() {
  setPage({ hidden: true, hasFocus: false });
  await act(async () => {
    document.dispatchEvent(new Event('visibilitychange'));
  });
}

async function comeBack() {
  setPage({ hidden: false, hasFocus: true });
  await act(async () => {
    document.dispatchEvent(new Event('visibilitychange'));
    window.dispatchEvent(new Event('focus'));
  });
}

beforeEach(() => {
  setPage({ hidden: false, hasFocus: true });
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => visibility });
  vi.spyOn(document, 'hasFocus').mockImplementation(() => focused);
  localStorage.clear();
});

afterEach(() => {
  vi.unstubAllGlobals();
  delete document.visibilityState;
  delete window.Notification;
  localStorage.clear();
});

/** A notice as the orchestrator keeps one. */
function notice(id, sentence, data = {}) {
  return message(id, {
    kind: 'notice',
    text: sentence,
    data: { event: 'live', build_id: 'b1', build_kind: 'initial', step: 1, steps: 3, title: 'Browse shops', url: LIVE, sentence, ...data },
  });
}

const STEP1 = notice(
  3,
  `Step 1 of 3, Browse shops, is live: ${LIVE}. Now building step 2 of 3: List your shop.`,
  { next: { build_id: 'b2', build_kind: 'steps', step: 2, steps: 3, title: 'List your shop' } },
);
const ALL_LIVE = notice(3, `Your app is live: ${LIVE}.`, { event: 'all_live', step: 1, steps: 1 });

/** The transcript, and the notices after a point, as the backend answers them. */
function transcript(saved, notices) {
  return (call) => {
    const q = new URL(call.url, 'http://rak.test').searchParams;
    if (!q.has('after')) return json({ messages: saved });
    const after = Number(q.get('after') || 0);
    return json({ messages: notices().filter((m) => m.id > after), more: false });
  };
}

/**
 * A build that runs, and ends with its notice as its events are first read
 * once `ends()` says so (at once by default).
 */
function buildThatEnds(theNotice, { steps = STEPS, ends = () => true } = {}) {
  const running = build({ status: 'running', stage: 'smoke' });
  const done = build({ status: 'succeeded', stage: 'done' });
  let ended = false;
  let kept = [];
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': () =>
      ended
        ? json({ project: project({ status: 'live', live_url: LIVE }), spec: spec({ status: 'accepted', steps }), builds: [done] })
        : json({ project: project({ status: 'building' }), spec: spec({ status: 'accepted', steps }), build: running, builds: [running] }),
    'GET /api/projects/p1/messages': transcript(HELLO, () => kept),
    'GET /api/projects/p1/builds/b1/events': () => {
      if (!ends()) return json({ build: running, events: [] });
      ended = true;
      kept = [theNotice];
      return json({ build: done, events: [] });
    },
  };
}

const toastNamed = (name) => screen.findByRole('group', { name });

describe('moments on the project page', () => {
  it('a step that goes live is a toast with a celebration, and nothing in the browser while they look', async () => {
    const { shown } = fakeNotifications();
    localStorage.setItem(CHOICE_KEY, 'yes');
    mockFetch(buildThatEnds(STEP1));
    renderApp('/projects/p1');
    const toast = await toastNamed('Step 1 is live!');
    expect(toast).toHaveTextContent('Browse shops is up for your customers. Step 2 is on its way.');
    expect(toast.querySelector('[data-celebration]')).not.toBeNull();
    expect(within(toast).getByRole('link', { name: /Open your app/ })).toHaveAttribute('href', `${LIVE}/`);
    expect(shown).toHaveLength(0);
    expect(document.title).toBe("Rosie's Bakery · RAK");
    // Closed by hand.
    await userEvent.setup().click(within(toast).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('group', { name: 'Step 1 is live!' })).not.toBeInTheDocument();
  });

  it('the app done while the tab is hidden: the tab says so, the browser pings, and the toast waits for their return', async () => {
    const { shown } = fakeNotifications();
    localStorage.setItem(CHOICE_KEY, 'yes');
    // The build ends only once the customer has left: on a slow machine it could end, and be told, before.
    let left = false;
    mockFetch(buildThatEnds(ALL_LIVE, { steps: [STEPS[0]], ends: () => left }));
    renderApp('/projects/p1');
    await screen.findByRole('log');
    await waitFor(() => expect(document.title).toBe("Rosie's Bakery · RAK"));
    await leavePage();
    left = true;

    await waitFor(() => expect(document.title).toBe('✨ Your app is live — RAK'));
    expect(shown).toHaveLength(1);
    expect(shown[0].title).toBe('✨ Your app is live');
    expect(shown[0].options.body).toBe("Rosie's Bakery is ready. Tap to see it.");
    expect(screen.queryByRole('group', { name: 'Your app is live!' })).not.toBeInTheDocument();

    await comeBack();
    expect(document.title).toBe("Rosie's Bakery · RAK");
    const toast = await toastNamed('Your app is live!');
    expect(toast.querySelector('[data-celebration="big"]')).not.toBeNull();
    expect(shown[0].close).toHaveBeenCalled();
  });

  it('no ping without a yes: the tab says so all the same', async () => {
    const { shown } = fakeNotifications();
    mockFetch(buildThatEnds(STEP1));
    renderApp('/projects/p1');
    await screen.findByRole('log');
    await leavePage();
    await waitFor(() => expect(document.title).toBe('✨ Step 1 is live — RAK'));
    expect(shown).toHaveLength(0);
  });

  it('designs that come while the customer is away: the tab says so, and on return Show me takes them there', async () => {
    fakeNotifications();
    const stream = sse(
      [
        event('message', { message: message(3, { role: 'user', text: 'Purple, please.' }) }),
        event('text', { delta: 'Two designs.' }),
        event('card', { message: designCard(4, 'Menu first', 'The menu is the home page.', PALETTES[1]) }),
        event('card', { message: designCard(5, 'Order first', 'A big Order button.', PALETTES[1]) }),
        event('done', { message: message(6, { text: 'Two designs.' }) }),
      ],
      { gated: true },
    );
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ project: project({ status: 'spec_proposed' }), spec: spec({ steps: STEPS, palette: PALETTES[1] }), builds: [] }),
      'GET /api/projects/p1/messages': json({ messages: HELLO }),
      'POST /api/projects/p1/messages': () => stream.response,
    });
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Lovely, a plan.');
    await user.type(screen.getByLabelText('Message the planner'), 'Purple, please.{Enter}');
    await leavePage();
    for (let i = 0; i < 5; i++) await act(async () => stream.gate());
    await waitFor(() => expect(document.title).toBe('🎨 Your designs are ready — RAK'));

    const scrolled = vi.spyOn(Element.prototype, 'scrollIntoView');
    await comeBack();
    const toast = await toastNamed('Your designs are ready');
    expect(toast.querySelector('[data-celebration]')).toBeNull();
    await user.click(within(toast).getByRole('button', { name: 'Show me' }));
    const shownCard = scrolled.mock.contexts.at(-1);
    expect(shownCard).toHaveAttribute('data-card-kind', 'designs');
  });

  it('on a phone, a question that came while the chat was closed: Show me opens the chat at it', async () => {
    atPhoneWidth(390);
    fakeNotifications();
    const stream = sse(
      [
        event('message', { message: message(3, { role: 'user', text: 'Add opening hours.' }) }),
        event('text', { delta: 'One question.' }),
        event('card', { message: questionsCard(4) }),
        event('done', { message: message(5, { text: 'One question.' }) }),
      ],
      { gated: true },
    );
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({
        project: project({ status: 'live', live_url: LIVE }),
        spec: spec({ status: 'accepted', steps: STEPS }),
        builds: [build({ status: 'succeeded', stage: 'done' })],
      }),
      'GET /api/projects/p1/messages': json({ messages: HELLO }),
      'POST /api/projects/p1/messages': () => stream.response,
    });
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await user.click(await screen.findByRole('button', { name: 'Open the chat' }));
    await user.type(await screen.findByLabelText('Message the planner'), 'Add opening hours.{Enter}');
    await user.click(screen.getByRole('button', { name: 'Close the chat' }));
    await leavePage();
    for (let i = 0; i < 4; i++) await act(async () => stream.gate());
    await waitFor(() => expect(document.title).toBe('💬 The planner has a question — RAK'));

    const scrolled = vi.spyOn(Element.prototype, 'scrollIntoView');
    await comeBack();
    const toast = await toastNamed('The planner has a question');
    await user.click(within(toast).getByRole('button', { name: 'Show me' }));
    expect(screen.getByTestId('location')).toHaveTextContent('/projects/p1/chat');
    const card = document.querySelector('[data-card-kind="questions"]');
    await waitFor(() => expect(card).toHaveFocus());
    expect(scrolled.mock.contexts.at(-1)).toBe(card);
  });

  it('what the planner says while they look is no toast', async () => {
    fakeNotifications();
    const stream = sse([
      event('text', { delta: 'A question.' }),
      event('done', { message: message(4, { text: 'A question?' }) }),
    ]);
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ project: project(), builds: [] }),
      'GET /api/projects/p1/messages': json({ messages: HELLO }),
      'POST /api/projects/p1/messages': () => stream.response,
    });
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Lovely, a plan.');
    await user.type(screen.getByLabelText('Message the planner'), 'Hello.{Enter}');
    await within(screen.getByRole('log')).findByText('A question?');
    expect(screen.queryByRole('group', { name: /planner/ })).not.toBeInTheDocument();
    expect(document.title).toBe("Rosie's Bakery · RAK");
  });
});

describe('Want a ping when it’s ready?', () => {
  function running() {
    const b = build({ status: 'running', stage: 'run' });
    return {
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ project: project({ status: 'building' }), spec: spec({ status: 'accepted', steps: STEPS }), build: b, builds: [b] }),
      'GET /api/projects/p1/messages': json({ messages: HELLO }),
      'GET /api/projects/p1/builds/b1/events': json({ build: b, events: [] }),
    };
  }

  it('is asked as the build runs, in RAK’s words, and only a yes asks the browser', async () => {
    const { N } = fakeNotifications({ permission: 'default', answer: 'granted' });
    mockFetch(running());
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const offer = await screen.findByRole('group', { name: 'Want a ping when it’s ready?' });
    expect(N.requestPermission).not.toHaveBeenCalled();
    await user.click(within(offer).getByRole('button', { name: 'Yes, ping me' }));
    expect(N.requestPermission).toHaveBeenCalledTimes(1);
    expect(await screen.findByText('Done. You’ll get a ping when it’s ready.')).toBeInTheDocument();
    expect(localStorage.getItem(CHOICE_KEY)).toBe('yes');
  });

  it('a browser that says no is told plainly', async () => {
    fakeNotifications({ permission: 'default', answer: 'denied' });
    mockFetch(running());
    const user = userEvent.setup();
    renderApp('/projects/p1');
    const offer = await screen.findByRole('group', { name: 'Want a ping when it’s ready?' });
    await user.click(within(offer).getByRole('button', { name: 'Yes, ping me' }));
    expect(await screen.findByText(/Your browser said no, so there won’t be pings\./)).toBeInTheDocument();
  });

  it('No thanks is remembered in this browser, and never asked again', async () => {
    const { N } = fakeNotifications({ permission: 'default' });
    mockFetch(running());
    const user = userEvent.setup();
    const { unmount } = renderApp('/projects/p1');
    const offer = await screen.findByRole('group', { name: 'Want a ping when it’s ready?' });
    await user.click(within(offer).getByRole('button', { name: 'No thanks' }));
    expect(screen.queryByRole('group', { name: 'Want a ping when it’s ready?' })).not.toBeInTheDocument();
    expect(localStorage.getItem(CHOICE_KEY)).toBe('no');
    unmount();

    renderApp('/projects/p1');
    await screen.findByRole('list', { name: 'Build steps' });
    expect(screen.queryByRole('group', { name: 'Want a ping when it’s ready?' })).not.toBeInTheDocument();
    expect(N.requestPermission).not.toHaveBeenCalled();
  });

  it('is not asked with nothing being built, or where the browser has no notifications', async () => {
    fakeNotifications({ permission: 'default' });
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects/p1': json({ project: project(), builds: [] }),
      'GET /api/projects/p1/messages': json({ messages: HELLO }),
    });
    const { unmount } = renderApp('/projects/p1');
    await within(await screen.findByRole('log')).findByText('Lovely, a plan.');
    expect(screen.queryByRole('group', { name: 'Want a ping when it’s ready?' })).not.toBeInTheDocument();
    unmount();

    delete window.Notification;
    mockFetch(running());
    renderApp('/projects/p1');
    await screen.findByRole('list', { name: 'Build steps' });
    expect(screen.queryByRole('group', { name: 'Want a ping when it’s ready?' })).not.toBeInTheDocument();
  });
});

describe('the celebration', () => {
  function motion(reduce) {
    vi.stubGlobal('matchMedia', (query) => ({
      matches: reduce && query.includes('prefers-reduced-motion'),
      media: query,
      addEventListener() {},
      removeEventListener() {},
    }));
  }

  it('the app done: the lights come on, and a few sparks rise', () => {
    motion(false);
    const { container } = render(<Celebration big />);
    expect(container.querySelector('[data-celebration="big"]')).not.toBeNull();
    expect(container.querySelector('.moment-lights')).not.toBeNull();
    expect(container.querySelectorAll('.moment-spark').length).toBeGreaterThan(0);
  });

  it('with reduced motion the lights are simply on, and nothing rises', () => {
    motion(true);
    const { container } = render(<Celebration big />);
    expect(container.querySelector('.moment-lights')).not.toBeNull();
    expect(container.querySelectorAll('.moment-spark')).toHaveLength(0);
  });

  it('a step live is the lights alone', () => {
    motion(false);
    const { container } = render(<Celebration />);
    expect(container.querySelector('[data-celebration="small"]')).not.toBeNull();
    expect(container.querySelectorAll('.moment-spark')).toHaveLength(0);
  });
});
