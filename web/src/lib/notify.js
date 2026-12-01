// Moments and pings (docs/plans/live-build.md, R3): what the project page
// tells the customer as their build moves on, in the app and, once they said
// yes, in the browser's own notifications.
//
// A moment is read from what the page already has: RAK's notices (a step
// live, the app live, a change live, a build that stopped), and a planner's
// turn that ended waiting for the customer (a question, a palette, a design).
// Nothing here asks the server for anything.
//
// The rules, so it is never noisy:
// - One moment once: each has a key, and a key told before is not told again.
// - In the app, one toast at a time; a moment that comes while the tab is
//   hidden waits for the customer to come back, and the most important one
//   shown then.
// - The tab's title says it while the tab is hidden, and is put back on return.
// - A browser notification only after the customer said yes in RAK's own words
//   and then the browser's, and never while they are looking at the page: one
//   notification on screen at a time (each replaces the last), and one of a
//   kind a minute.

/** Where the customer's answer to "Want a ping when it's ready?" is kept, per browser. */
export const CHOICE_KEY = 'rak.pings';

/** Moments of one kind closer together than this make one notification. */
export const COALESCE_MS = 60_000;

/** The kinds of moment. */
export const MOMENT = {
  STEP_LIVE: 'step_live',
  DONE: 'done',
  CHANGE_LIVE: 'change_live',
  FAILED: 'failed',
  NEEDS_YOU: 'needs_you',
};

/** Which moment is said when several came while the customer was away. */
const PRIORITY = { failed: 5, done: 4, change_live: 3, step_live: 2, needs_you: 1 };

export function priorityOf(moment) {
  return PRIORITY[moment?.kind] ?? 0;
}

// --- The customer's answer, remembered per browser ------------------------------

/** localStorage where it can be reached: a private window or a sandbox may refuse it. */
function storageOf(storage) {
  if (storage !== undefined) return storage;
  try {
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

/** "yes", "no", or null for not asked (or not kept). */
export function readChoice(storage) {
  try {
    const v = storageOf(storage)?.getItem(CHOICE_KEY);
    return v === 'yes' || v === 'no' ? v : null;
  } catch {
    return null;
  }
}

export function writeChoice(choice, storage) {
  try {
    const s = storageOf(storage);
    if (!s) return;
    if (choice == null) s.removeItem(CHOICE_KEY);
    else s.setItem(CHOICE_KEY, choice);
  } catch {
    // Not kept: the customer may be asked again on the next build.
  }
}

// --- The browser ----------------------------------------------------------------

/**
 * Pings that reach a browser that is closed (Web Push, a later track) plug in
 * here, from the same "Want a ping?" moment:
 *
 * - `supported()`: true where it can ping even where this page can't show a
 *   notification itself (Chrome on Android needs a service worker for one).
 * - `accepted({permission, projectId})`: called once the customer said yes
 *   and the browser answered: where to subscribe.
 * - `show({title, body, tag, icon, data})`: shows a notification its own way
 *   (a service worker's `showNotification`); true when it did.
 *
 * Returns a function that takes it out again.
 */
let provider = null;
export function setPingProvider(next) {
  provider = next ?? null;
  return () => {
    if (provider === next) provider = null;
  };
}

/** The browser's permission: "granted", "denied", "default", or "unsupported". */
export function browserPermission(win = globalThis) {
  const N = win?.Notification;
  if (typeof N !== 'function') return 'unsupported';
  const p = N.permission;
  return p === 'granted' || p === 'denied' ? p : 'default';
}

/**
 * Whether this page can show a notification itself: Chrome on Android has the
 * Notification API but refuses `new Notification`, which only a service
 * worker can show there.
 */
export function pageCanNotify(win = globalThis) {
  if (browserPermission(win) === 'unsupported') return false;
  const ua = String(win?.navigator?.userAgent ?? '');
  return !/Android/i.test(ua);
}

function providerSupported() {
  try {
    return Boolean(provider?.supported?.());
  } catch {
    return false;
  }
}

/**
 * Whether to ask "Want a ping when it's ready?": the browser can ping, it has
 * not been told no, and the customer has not answered. Once they said no it is
 * never asked again in this browser. A yes whose browser permission was
 * reset since (the site's settings cleared) is asked again: they wanted pings.
 */
export function shouldOffer({ win = globalThis, storage } = {}) {
  const permission = browserPermission(win);
  if (permission === 'unsupported' || permission === 'denied') return false;
  if (!pageCanNotify(win) && !providerSupported()) return false;
  const choice = readChoice(storage);
  return choice == null || (choice === 'yes' && permission === 'default');
}

/** Whether pings are on: the customer said yes, and so did the browser. */
export function pingsOn({ win = globalThis, storage } = {}) {
  return readChoice(storage) === 'yes' && browserPermission(win) === 'granted';
}

/** The browser's own question, asked once the customer said yes; older Safari answers by callback. */
function requestPermission(N) {
  return new Promise((resolve) => {
    let done = false;
    const settle = (p) => {
      if (done) return;
      done = true;
      resolve(p === 'granted' || p === 'denied' ? p : 'default');
    };
    try {
      const answer = N.requestPermission(settle);
      if (answer && typeof answer.then === 'function') answer.then(settle, () => settle('default'));
    } catch {
      settle('default');
    }
  });
}

/**
 * The customer said yes to "Want a ping?": remembered, and only now the
 * browser asked. Resolves with the browser's answer. A browser prompt closed
 * without an answer forgets the yes, so the next build asks again.
 */
export async function sayYes({ win = globalThis, storage, projectId = '' } = {}) {
  writeChoice('yes', storage);
  let permission = browserPermission(win);
  if (permission === 'default') permission = await requestPermission(win.Notification);
  if (permission === 'default') writeChoice(null, storage);
  try {
    await provider?.accepted?.({ permission, projectId });
  } catch {
    // A later track's subscription failing never undoes the pings here.
  }
  return permission;
}

/** "No thanks": remembered, and never asked again in this browser. */
export function sayNo({ storage } = {}) {
  writeChoice('no', storage);
}

// --- Moments --------------------------------------------------------------------

/**
 * What a notice of RAK's tells, as a moment; null for one that tells nothing
 * to celebrate or look at. A step live with nothing built after it (a Free
 * app's one step, or the last) is the app done.
 */
export function momentOfNotice(notice) {
  if (!notice || notice.id == null) return null;
  const data = notice.data ?? {};
  let sentence = notice.text || data.sentence || '';
  // A live note's way to what changed, step by step, is the chat's to show,
  // not a moment's.
  const guide = typeof data.guide === 'string' ? data.guide.trim() : '';
  if (guide && sentence.trimEnd().endsWith(guide)) sentence = sentence.trimEnd().slice(0, -guide.length).trimEnd();
  const base = {
    key: `notice:${notice.id}`,
    url: typeof data.url === 'string' ? data.url : '',
    step: Number(data.step) || 0,
    steps: Number(data.steps) || 0,
    title: typeof data.title === 'string' ? data.title : '',
    next: data.next ?? null,
    sentence,
    // A change plan's step (docs/plans/change-plans.md): which of how many, and the plan's title.
    changeStep: Number(data.change_step ?? (data.build_kind === 'change' ? data.step : 0)) || 0,
    changeSteps: Number(data.change_steps ?? (data.build_kind === 'change' ? data.steps : 0)) || 0,
    plan: typeof (data.change_title ?? data.plan_title) === 'string' ? (data.change_title ?? data.plan_title) : '',
  };
  switch (data.event) {
    case 'live':
      return { ...base, kind: base.next ? MOMENT.STEP_LIVE : MOMENT.DONE };
    case 'all_live':
      return { ...base, kind: MOMENT.DONE };
    case 'change_live':
    case 'change_step_live':
    case 'change_done':
    case 'plan_live':
      return { ...base, kind: MOMENT.CHANGE_LIVE };
    case 'failed':
      return { ...base, kind: MOMENT.FAILED, credits: /waits for credits/i.test(sentence) };
    default:
      return null;
  }
}

let turnSeq = 0;

/**
 * A planner's turn that ended, as a moment: what it left for the customer
 * (designs, palettes, questions, a change or a plan to read, or its words).
 * `turn` is {id, cards: [{kind}], spec, change, text}.
 */
export function momentOfTurn(turn) {
  if (!turn) return null;
  const cards = Array.isArray(turn.cards) ? turn.cards : [];
  const count = (kind) => cards.filter((c) => c?.kind === kind).length;
  let need = 'reply';
  let n = 0;
  if ((n = count('design'))) need = 'designs';
  else if ((n = count('palettes'))) need = 'palettes';
  else if ((n = count('questions'))) need = 'questions';
  else if (turn.change) need = 'change';
  else if (turn.spec) need = 'plan';
  return { key: `turn:${turn.id ?? `local-${++turnSeq}`}`, kind: MOMENT.NEEDS_YOU, need, count: n };
}

/**
 * A moment in the customer's words: the notification's title and body, the
 * tab's title, the toast's heading and line, what its button does, and
 * whether it is celebrated ('big' for the app done).
 */
export function momentWords(m, { project = '' } = {}) {
  const app = project || 'Your app';
  switch (m?.kind) {
    case MOMENT.STEP_LIVE: {
      const step = m.step ? `Step ${m.step}` : 'A new part';
      const what = m.title || (m.step ? `Step ${m.step}` : 'It');
      let after = '';
      if (m.next?.step) after = ` Step ${m.next.step} is on its way.`;
      else if (m.next) after = ' Your change is on its way.';
      return {
        title: `✨ ${step} is live`,
        body: `${what} is up in ${app}.${after}`,
        tab: `✨ ${step} is live — RAK`,
        heading: `${step} is live!`,
        text: `${what} is up for your customers.${after}`,
        action: m.url ? 'open' : null,
        celebrate: true,
      };
    }
    case MOMENT.DONE: {
      const all = m.steps > 1 && m.step === m.steps;
      return {
        title: '✨ Your app is live',
        body: `${app} is ready. Tap to see it.`,
        tab: '✨ Your app is live — RAK',
        heading: 'Your app is live!',
        text: all ? `All ${m.steps} steps are built. ${app} is ready for your customers.` : `${app} is ready for your customers.`,
        action: m.url ? 'open' : null,
        celebrate: 'big',
      };
    }
    case MOMENT.CHANGE_LIVE:
      if (m.changeSteps > 1 && m.changeStep > 0 && m.changeStep < m.changeSteps) {
        // A step of a change plan, with steps still to build.
        const of = `Step ${m.changeStep} of ${m.changeSteps}`;
        const what = m.title || of;
        return {
          title: `✨ ${of} is live`,
          body: `${what} is up in ${app}. Step ${m.changeStep + 1} is on its way.`,
          tab: `✨ ${of} is live — RAK`,
          heading: `${of} is live!`,
          text: `${what} is up for your customers${m.plan ? `, part of ${m.plan}` : ''}. Step ${m.changeStep + 1} is on its way.`,
          action: m.url ? 'open' : null,
          celebrate: true,
        };
      }
      if (m.changeSteps > 1) {
        return {
          title: '✨ Your change is live',
          body: `${m.plan || 'Your change'} is built: all ${m.changeSteps} steps are live in ${app}.`,
          tab: '✨ Your change is live — RAK',
          heading: 'Your change is live!',
          text: `All ${m.changeSteps} steps${m.plan ? ` of ${m.plan}` : ''} are live. Tell the planner if anything else should change.`,
          action: m.url ? 'open' : null,
          celebrate: 'big',
        };
      }
      return {
        title: '✨ Your change is live',
        body: `${app} is up to date. Tap to see it.`,
        tab: '✨ Your change is live — RAK',
        heading: 'Your change is live!',
        text: 'Take a look. Tell the planner if anything else should change.',
        action: m.url ? 'open' : null,
        celebrate: true,
      };
    case MOMENT.FAILED:
      return m.credits
        ? {
            title: 'Your build is waiting for credits',
            body: 'Nothing more is built until there are credits again.',
            tab: 'Waiting for credits — RAK',
            heading: 'Your build is waiting for credits',
            text: 'Nothing more is built until there are credits again. Your app stays as it was.',
            action: 'see',
            celebrate: false,
          }
        : {
            title: 'Your build needs a look',
            body: 'It stopped before it finished. Tap to see what happened.',
            tab: 'Your build needs a look — RAK',
            heading: 'The build stopped',
            text: 'Your app stays as it was. See what happened, and tell the planner what to do next.',
            action: 'see',
            celebrate: false,
          };
    case MOMENT.NEEDS_YOU:
      return needsYouWords(m);
    default:
      return null;
  }
}

function needsYouWords(m) {
  const words = (emoji, heading, text, action = 'show') => ({
    title: `${emoji} ${heading}`,
    body: text,
    tab: `${emoji} ${heading} — RAK`,
    heading,
    text,
    action,
    celebrate: false,
  });
  switch (m.need) {
    case 'designs':
      return m.count > 1
        ? words('🎨', 'Your designs are ready', 'Pick the one you like, and RAK builds it.')
        : words('🎨', 'Your design is ready', 'Build with it, and RAK starts your app.');
    case 'palettes':
      return words('🎨', 'Pick a palette', 'Your plan is ready. Pick the colours that feel like your business.');
    case 'questions':
      return words('💬', 'The planner has a question', 'Answer it, and the planner carries on.');
    case 'change':
      return words('📝', 'A change waits for you', 'Read it, and accept it to have it built.');
    case 'plan':
      return words('📝', 'Your plan is ready', 'Read it, and tell the planner if anything should change.');
    default:
      return words('💬', 'The planner answered', 'It’s your turn in the chat.', null);
  }
}

/** A planner's words are in the chat already: only something to pick or read is a toast on return. */
function toastsOnReturn(m) {
  return m.kind !== MOMENT.NEEDS_YOU || m.need !== 'reply';
}

// --- The notifier -----------------------------------------------------------------

/**
 * One project page's moments. `moment(m)` tells one; the notifier decides
 * what is shown where:
 *
 * - `onShow(m, words)` is the in-app toast, called at once while the page is
 *   visible, or as the customer comes back to it (the most important moment
 *   that came meanwhile). A moment that needs the customer is shown in the
 *   chat itself, so it is a toast only when it came while they were away.
 * - While the tab is hidden its title says the moment, and is put back on
 *   return.
 * - While the customer is not looking (the tab hidden, or the window not
 *   focused) and pings are on, a browser notification: clicking it focuses the
 *   page and calls `onClick(m)`.
 *
 * `project` is the project's name, or a function that answers it now.
 */
export function createNotifier({
  win = globalThis.window ?? globalThis,
  doc = globalThis.document,
  storage,
  now = () => Date.now(),
  project = '',
  tag = 'rak',
  icon = '/favicon.svg',
  onShow,
  onClick,
} = {}) {
  const seen = new Set();
  let pending = null; // the moment to show once the customer is back
  let original = null; // the title before the tab said a moment
  let shown = null; // the notification on screen
  let last = null; // {kind, at} of the last notification
  let disposed = false;

  const projectName = () => (typeof project === 'function' ? project() : project) || '';
  const visible = () => !doc || doc.visibilityState !== 'hidden';
  const looking = () => {
    if (!visible()) return false;
    try {
      return typeof doc?.hasFocus !== 'function' || doc.hasFocus();
    } catch {
      return true;
    }
  };

  const badge = (words) => {
    if (!doc || !words?.tab) return;
    if (original == null) original = doc.title;
    doc.title = words.tab;
  };

  const unbadge = () => {
    if (!doc || original == null) return;
    doc.title = original;
    original = null;
  };

  const closeShown = () => {
    try {
      shown?.close?.();
    } catch {
      // gone already
    }
    shown = null;
  };

  const showHere = (m, words, options) => {
    if (disposed || !pageCanNotify(win)) return;
    try {
      closeShown();
      const n = new win.Notification(words.title, options);
      n.onclick = () => {
        try {
          win.focus?.();
        } catch {
          // A browser that won't let a page take focus still opens it.
        }
        try {
          n.close?.();
        } catch {
          // closed already
        }
        if (shown === n) shown = null;
        onClick?.(m);
      };
      shown = n;
    } catch {
      // A browser that refuses notifications here: the tab's title says it.
    }
  };

  const ping = (m, words) => {
    if (!pingsOn({ win, storage })) return;
    const at = now();
    if (last && last.kind === m.kind && at - last.at < COALESCE_MS) return;
    last = { kind: m.kind, at };
    const options = { body: words.body, tag, icon, data: { key: m.key } };
    const p = provider;
    if (!p?.show) {
      showHere(m, words, options);
      return;
    }
    // A later track's way of showing it (a service worker's), else here.
    Promise.resolve()
      .then(() => p.show({ title: words.title, ...options }))
      .then(
        (done) => (done ? null : showHere(m, words, options)),
        () => showHere(m, words, options),
      );
  };

  const back = () => {
    if (disposed) return;
    if (visible()) {
      unbadge();
      if (pending) {
        const m = pending;
        pending = null;
        if (toastsOnReturn(m)) onShow?.(m, momentWords(m, { project: projectName() }));
      }
    }
    if (looking()) closeShown();
  };

  doc?.addEventListener?.('visibilitychange', back);
  win?.addEventListener?.('focus', back);

  return {
    /** Tells a moment: true when it was new. */
    moment(m) {
      if (disposed || !m?.key || seen.has(m.key)) return false;
      const words = momentWords(m, { project: projectName() });
      if (!words) return false;
      seen.add(m.key);
      if (visible()) {
        if (m.kind !== MOMENT.NEEDS_YOU) onShow?.(m, words);
      } else {
        if (!pending || priorityOf(m) >= priorityOf(pending)) pending = m;
        badge(momentWords(pending, { project: projectName() }));
      }
      if (!looking()) ping(m, words);
      return true;
    },
    /** Puts the title back and lets go of the page. */
    dispose() {
      disposed = true;
      doc?.removeEventListener?.('visibilitychange', back);
      win?.removeEventListener?.('focus', back);
      unbadge();
      closeShown();
    },
  };
}
