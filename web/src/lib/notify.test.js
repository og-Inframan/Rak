import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  CHOICE_KEY,
  COALESCE_MS,
  MOMENT,
  browserPermission,
  createNotifier,
  momentOfNotice,
  momentOfTurn,
  momentWords,
  pageCanNotify,
  pingsOn,
  readChoice,
  sayNo,
  sayYes,
  setPingProvider,
  shouldOffer,
  writeChoice,
} from './notify.js';

const DESKTOP = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5) AppleWebKit/537.36 Chrome/131.0 Safari/537.36';
const ANDROID = 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36';

function memoryStorage(initial = {}) {
  const m = new Map(Object.entries(initial));
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k),
    map: m,
  };
}

const brokenStorage = {
  getItem: () => {
    throw new Error('SecurityError');
  },
  setItem: () => {
    throw new Error('QuotaExceededError');
  },
  removeItem: () => {
    throw new Error('SecurityError');
  },
};

/** A browser with the Notification API: its permission, and what it answers when asked. */
function fakeBrowser({ permission = 'default', answer = 'granted', ua = DESKTOP } = {}) {
  const shown = [];
  class FakeNotification {
    constructor(title, options = {}) {
      this.title = title;
      this.options = options;
      this.closed = false;
      shown.push(this);
    }

    close() {
      this.closed = true;
    }
  }
  FakeNotification.permission = permission;
  FakeNotification.requestPermission = vi.fn(async () => {
    FakeNotification.permission = answer;
    return answer;
  });
  const win = Object.assign(new EventTarget(), {
    Notification: FakeNotification,
    navigator: { userAgent: ua },
    focus: vi.fn(),
  });
  return { win, shown, N: FakeNotification };
}

/** A page: whether it is visible, and whether its window has focus. */
function fakePage({ hidden = false, focused = true, title = "Rosie's Bakery · RAK" } = {}) {
  const doc = Object.assign(new EventTarget(), {
    title,
    visibilityState: hidden ? 'hidden' : 'visible',
    focused,
    hasFocus() {
      return this.focused;
    },
  });
  return doc;
}

function leave(doc, win, { hidden = true } = {}) {
  doc.visibilityState = hidden ? 'hidden' : 'visible';
  doc.focused = false;
  doc.dispatchEvent(new Event('visibilitychange'));
  win.dispatchEvent(new Event('blur'));
}

function comeBack(doc, win) {
  doc.visibilityState = 'visible';
  doc.focused = true;
  doc.dispatchEvent(new Event('visibilitychange'));
  win.dispatchEvent(new Event('focus'));
}

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';

function notice(id, data) {
  return { id, kind: 'notice', role: 'assistant', text: data.sentence ?? '', data: { url: LIVE, ...data } };
}

const STEP_1 = notice(3, {
  event: 'live',
  step: 1,
  steps: 4,
  title: 'See our work',
  next: { build_id: 'b2', build_kind: 'steps', step: 2, steps: 4, title: 'Gallery' },
  sentence: 'Step 1 of 4, See our work, is live.',
});
const STEP_2 = notice(4, {
  event: 'live',
  step: 2,
  steps: 4,
  title: 'Gallery',
  next: { build_id: 'b2', build_kind: 'steps', step: 3, steps: 4 },
});
const ALL = notice(9, { event: 'all_live', step: 4, steps: 4, sentence: 'All 4 steps are live.' });
const FAILED = notice(10, { event: 'failed', url: undefined, sentence: 'Your app did not go live: the release failed.' });

afterEach(() => {
  setPingProvider(null);
});

describe('asking for pings', () => {
  it('offers while unasked, and only once the customer says yes is the browser asked', async () => {
    const { win, N } = fakeBrowser({ permission: 'default', answer: 'granted' });
    const storage = memoryStorage();
    expect(browserPermission(win)).toBe('default');
    expect(shouldOffer({ win, storage })).toBe(true);
    expect(pingsOn({ win, storage })).toBe(false);
    // Asking "Want a ping?" asks the browser nothing.
    expect(N.requestPermission).not.toHaveBeenCalled();

    expect(await sayYes({ win, storage })).toBe('granted');
    expect(N.requestPermission).toHaveBeenCalledTimes(1);
    expect(storage.map.get(CHOICE_KEY)).toBe('yes');
    expect(pingsOn({ win, storage })).toBe(true);
    expect(shouldOffer({ win, storage })).toBe(false);
  });

  it('a no is remembered in this browser, and never asked again', () => {
    const { win, N } = fakeBrowser();
    const storage = memoryStorage();
    sayNo({ storage });
    expect(readChoice(storage)).toBe('no');
    expect(shouldOffer({ win, storage })).toBe(false);
    // A page read again later, in the same browser.
    expect(shouldOffer({ win, storage: memoryStorage({ [CHOICE_KEY]: 'no' }) })).toBe(false);
    expect(N.requestPermission).not.toHaveBeenCalled();
    expect(pingsOn({ win, storage })).toBe(false);
  });

  it('a browser that says no is not asked again; a prompt closed unanswered asks again next build', async () => {
    const blocked = fakeBrowser({ answer: 'denied' });
    const storage = memoryStorage();
    expect(await sayYes({ win: blocked.win, storage })).toBe('denied');
    expect(shouldOffer({ win: blocked.win, storage: memoryStorage() })).toBe(false);
    expect(pingsOn({ win: blocked.win, storage })).toBe(false);

    const closed = fakeBrowser({ answer: 'default' });
    const kept = memoryStorage();
    expect(await sayYes({ win: closed.win, storage: kept })).toBe('default');
    expect(readChoice(kept)).toBeNull();
    expect(shouldOffer({ win: closed.win, storage: kept })).toBe(true);
  });

  it('a yes whose browser permission was reset since is asked again', () => {
    const { win } = fakeBrowser({ permission: 'default' });
    expect(shouldOffer({ win, storage: memoryStorage({ [CHOICE_KEY]: 'yes' }) })).toBe(true);
    const granted = fakeBrowser({ permission: 'granted' });
    expect(shouldOffer({ win: granted.win, storage: memoryStorage({ [CHOICE_KEY]: 'yes' }) })).toBe(false);
  });

  it('a yes where the browser allowed pings before asks it nothing', async () => {
    const { win, N } = fakeBrowser({ permission: 'granted' });
    const storage = memoryStorage();
    expect(shouldOffer({ win, storage })).toBe(true);
    expect(await sayYes({ win, storage })).toBe('granted');
    expect(N.requestPermission).not.toHaveBeenCalled();
  });

  it("older Safari's callback answer is taken", async () => {
    const { win, N } = fakeBrowser();
    N.requestPermission = vi.fn((cb) => {
      cb('granted');
      return undefined;
    });
    expect(await sayYes({ win, storage: memoryStorage() })).toBe('granted');
  });

  it('offers nothing where the browser has no notifications, or can only show them from a service worker', () => {
    const storage = memoryStorage();
    expect(browserPermission({})).toBe('unsupported');
    expect(shouldOffer({ win: {}, storage })).toBe(false);
    expect(shouldOffer({ win: fakeBrowser({ permission: 'denied' }).win, storage })).toBe(false);
    const android = fakeBrowser({ ua: ANDROID }).win;
    expect(pageCanNotify(android)).toBe(false);
    expect(shouldOffer({ win: android, storage })).toBe(false);
  });

  it('keeps working when storage refuses: unasked, and nothing thrown', () => {
    const { win } = fakeBrowser();
    expect(readChoice(brokenStorage)).toBeNull();
    expect(() => writeChoice('no', brokenStorage)).not.toThrow();
    expect(() => sayNo({ storage: brokenStorage })).not.toThrow();
    expect(shouldOffer({ win, storage: brokenStorage })).toBe(true);
    expect(readChoice(null)).toBeNull();
  });

  it('a push provider plugs into the same yes, and may offer where the page cannot show one', async () => {
    const accepted = vi.fn();
    const android = fakeBrowser({ ua: ANDROID });
    const off = setPingProvider({ supported: () => true, accepted });
    expect(shouldOffer({ win: android.win, storage: memoryStorage() })).toBe(true);
    expect(await sayYes({ win: android.win, storage: memoryStorage(), projectId: 'p1' })).toBe('granted');
    expect(accepted).toHaveBeenCalledWith({ permission: 'granted', projectId: 'p1' });
    off();
    expect(shouldOffer({ win: android.win, storage: memoryStorage() })).toBe(false);
  });
});

describe('moments, from what the page reads', () => {
  it('reads each notice as the moment it tells', () => {
    expect(momentOfNotice(STEP_1)).toMatchObject({ kind: MOMENT.STEP_LIVE, key: 'notice:3', step: 1, steps: 4, url: LIVE });
    expect(momentOfNotice(ALL)).toMatchObject({ kind: MOMENT.DONE, key: 'notice:9' });
    // A step live with nothing built after it (a Free app's one step) is the app done.
    expect(momentOfNotice(notice(5, { event: 'live', step: 1, steps: 4, title: 'See our work' }))).toMatchObject({ kind: MOMENT.DONE });
    expect(momentOfNotice(notice(6, { event: 'change_live' }))).toMatchObject({ kind: MOMENT.CHANGE_LIVE });
    expect(momentOfNotice(FAILED)).toMatchObject({ kind: MOMENT.FAILED, credits: false });
    expect(
      momentOfNotice(notice(7, { event: 'failed', sentence: 'Your app waits for credits, so RAK has not started building it.' })),
    ).toMatchObject({ kind: MOMENT.FAILED, credits: true });
    expect(momentOfNotice(notice(8, { event: 'something_new' }))).toBeNull();
    expect(momentOfNotice({ kind: 'notice', data: { event: 'live' } })).toBeNull();
  });

  it('reads a planner turn by what it left for the customer', () => {
    const design = { kind: 'design' };
    expect(momentOfTurn({ id: 12, cards: [design, design, design] })).toMatchObject({ key: 'turn:12', need: 'designs', count: 3 });
    expect(momentOfTurn({ id: 13, cards: [{ kind: 'palettes' }], spec: true })).toMatchObject({ need: 'palettes' });
    expect(momentOfTurn({ id: 14, cards: [{ kind: 'questions' }] })).toMatchObject({ need: 'questions' });
    expect(momentOfTurn({ id: 15, cards: [], change: true })).toMatchObject({ need: 'change' });
    expect(momentOfTurn({ id: 16, cards: [], spec: true })).toMatchObject({ need: 'plan' });
    expect(momentOfTurn({ id: 17, cards: [], text: 'Lovely!' })).toMatchObject({ need: 'reply' });
  });

  it('says each in the customer’s words', () => {
    const project = "Rosie's Bakery";
    expect(momentWords(momentOfNotice(STEP_1), { project })).toMatchObject({
      title: '✨ Step 1 is live',
      body: "See our work is up in Rosie's Bakery. Step 2 is on its way.",
      tab: '✨ Step 1 is live — RAK',
      heading: 'Step 1 is live!',
      action: 'open',
      celebrate: true,
    });
    expect(momentWords(momentOfNotice(ALL), { project })).toMatchObject({
      title: '✨ Your app is live',
      tab: '✨ Your app is live — RAK',
      text: "All 4 steps are built. Rosie's Bakery is ready for your customers.",
      celebrate: 'big',
    });
    expect(momentWords(momentOfNotice(FAILED))).toMatchObject({ tab: 'Your build needs a look — RAK', action: 'see', celebrate: false });
    expect(momentWords(momentOfTurn({ id: 1, cards: [{ kind: 'design' }] }))).toMatchObject({ heading: 'Your design is ready' });
    expect(momentWords(momentOfTurn({ id: 2, cards: [{ kind: 'design' }, { kind: 'design' }] }))).toMatchObject({
      tab: '🎨 Your designs are ready — RAK',
      action: 'show',
    });
  });
});

describe('the notifier', () => {
  function rig({ hidden = false, focused = true, choice = 'yes', permission = 'granted', ua } = {}) {
    const { win, shown, N } = fakeBrowser({ permission, ua });
    const doc = fakePage({ hidden, focused });
    const storage = memoryStorage(choice ? { [CHOICE_KEY]: choice } : {});
    let t = 1_000_000;
    const toasts = [];
    const clicks = [];
    const n = createNotifier({
      win,
      doc,
      storage,
      now: () => t,
      project: "Rosie's Bakery",
      onShow: (m, words) => toasts.push({ m, words }),
      onClick: (m) => clicks.push(m),
    });
    return { n, win, doc, shown, N, toasts, clicks, advance: (ms) => (t += ms) };
  }

  it('while the customer looks: a toast, and nothing in the browser or the title', () => {
    const { n, doc, shown, toasts } = rig();
    expect(n.moment(momentOfNotice(STEP_1))).toBe(true);
    expect(toasts.map((x) => x.words.heading)).toEqual(['Step 1 is live!']);
    expect(shown).toHaveLength(0);
    expect(doc.title).toBe("Rosie's Bakery · RAK");
  });

  it('while the tab is hidden: the title says it, the browser pings, and the toast waits for their return', () => {
    const { n, win, doc, shown, toasts } = rig();
    leave(doc, win);
    n.moment(momentOfNotice(ALL));
    expect(doc.title).toBe('✨ Your app is live — RAK');
    expect(toasts).toHaveLength(0);
    expect(shown).toHaveLength(1);
    expect(shown[0].title).toBe('✨ Your app is live');
    expect(shown[0].options).toMatchObject({ body: "Rosie's Bakery is ready. Tap to see it.", tag: 'rak', icon: '/favicon.svg' });

    comeBack(doc, win);
    expect(doc.title).toBe("Rosie's Bakery · RAK");
    expect(toasts.map((x) => x.words.heading)).toEqual(['Your app is live!']);
    // They are looking now: the ping goes.
    expect(shown[0].closed).toBe(true);
  });

  it('one moment once, and one notification of a kind a minute', () => {
    const { n, win, doc, shown, advance } = rig();
    leave(doc, win);
    expect(n.moment(momentOfNotice(STEP_1))).toBe(true);
    expect(n.moment(momentOfNotice(STEP_1))).toBe(false);
    expect(shown).toHaveLength(1);
    advance(COALESCE_MS - 1);
    n.moment(momentOfNotice(STEP_2));
    expect(shown).toHaveLength(1);
    // The title says the newest.
    expect(doc.title).toBe('✨ Step 2 is live — RAK');
    advance(1);
    n.moment(momentOfNotice(ALL));
    // Another kind: its own notification, in the last one's place.
    expect(shown).toHaveLength(2);
    expect(shown[0].closed).toBe(true);
    expect(shown[1].title).toBe('✨ Your app is live');
  });

  it('back after several: the most important is the one toast', () => {
    const { n, win, doc, toasts } = rig();
    leave(doc, win);
    n.moment(momentOfNotice(STEP_1));
    n.moment(momentOfNotice(ALL));
    n.moment(momentOfTurn({ id: 20, cards: [] }));
    expect(doc.title).toBe('✨ Your app is live — RAK');
    comeBack(doc, win);
    expect(toasts.map((x) => x.m.kind)).toEqual([MOMENT.DONE]);
  });

  it('a visible window without focus: the toast now, and a ping, the title left alone', () => {
    const { n, doc, shown, toasts } = rig({ focused: false });
    n.moment(momentOfNotice(STEP_1));
    expect(toasts).toHaveLength(1);
    expect(shown).toHaveLength(1);
    expect(doc.title).toBe("Rosie's Bakery · RAK");
  });

  it('what needs the customer is no toast while they look: the chat shows it', () => {
    const { n, win, doc, shown, toasts } = rig();
    n.moment(momentOfTurn({ id: 21, cards: [{ kind: 'design' }, { kind: 'design' }] }));
    expect(toasts).toHaveLength(0);
    expect(shown).toHaveLength(0);
    leave(doc, win);
    n.moment(momentOfTurn({ id: 22, cards: [{ kind: 'questions' }] }));
    expect(doc.title).toBe('💬 The planner has a question — RAK');
    expect(shown.at(-1).title).toBe('💬 The planner has a question');
    comeBack(doc, win);
    expect(toasts.map((x) => x.words.heading)).toEqual(['The planner has a question']);
    // A plain answer while away: said in the title and a ping, but no toast on return.
    leave(doc, win);
    n.moment(momentOfTurn({ id: 23, cards: [], text: 'Lovely.' }));
    expect(doc.title).toBe('💬 The planner answered — RAK');
    comeBack(doc, win);
    expect(toasts).toHaveLength(1);
  });

  it('no pings without both yeses: the title still says it', () => {
    for (const setup of [{ choice: 'no' }, { choice: null }, { permission: 'default' }, { permission: 'denied' }]) {
      const { n, win, doc, shown } = rig(setup);
      leave(doc, win);
      n.moment(momentOfNotice(STEP_1));
      expect(shown).toHaveLength(0);
      expect(doc.title).toBe('✨ Step 1 is live — RAK');
      n.dispose();
    }
  });

  it('a ping clicked focuses the page, and says which moment', () => {
    const { n, win, doc, shown, clicks } = rig();
    leave(doc, win);
    const m = momentOfNotice(FAILED);
    n.moment(m);
    shown[0].onclick();
    expect(win.focus).toHaveBeenCalled();
    expect(shown[0].closed).toBe(true);
    expect(clicks).toEqual([m]);
  });

  it('a browser that refuses `new Notification` is no error: the title says it', () => {
    const { n, win, doc, N } = rig();
    win.Notification = function Refused() {
      throw new TypeError('Illegal constructor');
    };
    win.Notification.permission = N.permission;
    leave(doc, win);
    expect(() => n.moment(momentOfNotice(STEP_1))).not.toThrow();
    expect(doc.title).toBe('✨ Step 1 is live — RAK');
  });

  it("a push provider's own showing is used where it shows it", async () => {
    const show = vi.fn(async () => true);
    setPingProvider({ show });
    const { n, win, doc, shown } = rig({ ua: ANDROID });
    leave(doc, win);
    n.moment(momentOfNotice(ALL));
    await vi.waitFor(() => expect(show).toHaveBeenCalledTimes(1));
    expect(show.mock.calls[0][0]).toMatchObject({ title: '✨ Your app is live', tag: 'rak', data: { key: 'notice:9' } });
    expect(shown).toHaveLength(0);
  });

  it('let go: the title is put back, and nothing more is told', () => {
    const { n, win, doc, toasts } = rig();
    leave(doc, win);
    n.moment(momentOfNotice(STEP_1));
    n.dispose();
    expect(doc.title).toBe("Rosie's Bakery · RAK");
    comeBack(doc, win);
    expect(toasts).toHaveLength(0);
    expect(n.moment(momentOfNotice(ALL))).toBe(false);
  });
});
