// What the admin console says of RAK's numbers and states.

import { planName, rupees } from '../../lib/plans.js';
import { humanize } from '../../lib/words.js';

/** The periods the overview, and the lists it links to, count by. */
export const PERIODS = [
  { id: 'today', label: 'Today' },
  { id: '7d', label: '7 days' },
  { id: '30d', label: '30 days' },
  { id: 'all', label: 'All time' },
];

export function periodLabel(id) {
  return PERIODS.find((p) => p.id === id)?.label ?? 'All time';
}

/** A project's state, as the lists file it. */
export const STATES = [
  { id: 'planning', label: 'Planning', tone: 'neutral' },
  { id: 'building', label: 'Building', tone: 'progress' },
  { id: 'live', label: 'Live', tone: 'ok' },
  { id: 'failed', label: 'Failed', tone: 'err' },
];

export function stateOf(id) {
  return STATES.find((s) => s.id === id) ?? { id, label: humanize(id) || 'Unknown', tone: 'neutral' };
}

/** A build's status in words, with its tone. */
const BUILD_STATUS = {
  queued: { label: 'Queued', tone: 'neutral' },
  running: { label: 'Running', tone: 'progress' },
  succeeded: { label: 'Done', tone: 'ok' },
  failed: { label: 'Failed', tone: 'err' },
  cancelled: { label: 'Cancelled', tone: 'neutral' },
};

export function buildStatus(status) {
  return BUILD_STATUS[status] ?? { label: humanize(status) || 'Unknown', tone: 'neutral' };
}

const PAYMENT_STATUS = {
  paid: { label: 'Paid', tone: 'ok' },
  created: { label: 'Not finished', tone: 'neutral' },
  failed: { label: 'Didn’t go through', tone: 'err' },
};

export function paymentStatus(status) {
  return PAYMENT_STATUS[status] ?? { label: humanize(status) || 'Unknown', tone: 'neutral' };
}

/** An audit row's action in words. */
const ACTIONS = {
  'plan.give': 'Gave a plan',
  'credits.give': 'Changed credits',
  'conversation.view': 'Read a conversation',
  'conversation.retry': 'Asked the planner again',
  'change.accept': 'Accepted a change for the customer',
  'build.resume': 'Tried a stopped build again for the customer',
  'gallery.hide': 'Hid from the gallery',
  'gallery.show': 'Showed in the gallery',
  'engine.move': 'Asked for a move to rak-engine',
  'admin.request': 'Changed something',
};

export function actionLabel(action) {
  return ACTIONS[action] ?? humanize(String(action || '').replace(/\./g, ' '));
}

/** The kinds of action the audit log is filtered by. */
export const ACTION_KINDS = [
  { id: 'plan', label: 'Plans given' },
  { id: 'credits', label: 'Credits changed' },
  { id: 'conversation', label: 'Conversations read or retried' },
  { id: 'change', label: 'Changes accepted for customers' },
  { id: 'build', label: 'Builds tried again for customers' },
  { id: 'gallery', label: 'Gallery' },
  { id: 'engine', label: 'Moves to rak-engine' },
];

/** How an account signs in, in words. */
export function signInLabel(kind) {
  if (kind === 'google') return 'Google';
  if (kind === 'dev') return 'Development sign-in';
  return humanize(kind);
}

/** Dollar micros as dollars: "$1.23", "$0.004". */
export function dollars(micros) {
  const n = (Number(micros) || 0) / 1_000_000;
  if (n !== 0 && Math.abs(n) < 0.01) return `$${n.toFixed(3)}`;
  return `$${n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}

/** A count with Indian grouping: "1,23,456". */
export function count(n) {
  return (Number(n) || 0).toLocaleString('en-IN');
}

/** Credits with one decimal, as the admin reads a sum: "1,234.5". */
export function creditsSum(n) {
  const v = Number(n) || 0;
  return v.toLocaleString('en-IN', { minimumFractionDigits: 0, maximumFractionDigits: 1 });
}

/**
 * Money and credits in a stat tile: at four digits or more, whole units
 * ("₹8,586"), so a tile's number stays short enough to fit it on a phone.
 * exact is the amount as it is ("₹8,585.68"), for the tile's title and for
 * screen readers; absent where the two read alike.
 */
function tileValue(value, exact) {
  return value === exact ? { value } : { value, exact };
}

export function tileRupees(paise) {
  const exact = rupees(paise);
  const n = (Number(paise) || 0) / 100;
  if (Math.abs(n) < 1000) return { value: exact };
  return tileValue(`₹${Math.round(n).toLocaleString('en-IN')}`, exact);
}

export function tileDollars(micros) {
  const exact = dollars(micros);
  const n = (Number(micros) || 0) / 1_000_000;
  if (Math.abs(n) < 1000) return { value: exact };
  return tileValue(`$${Math.round(n).toLocaleString('en-US')}`, exact);
}

export function tileCredits(credits) {
  const exact = creditsSum(credits);
  const n = Number(credits) || 0;
  if (Math.abs(n) < 1000) return { value: exact };
  return tileValue(Math.round(n).toLocaleString('en-IN'), exact);
}

/** Seconds as a length of time: "45 s", "4 min 12 s", "1 h 5 min". */
export function secondsWords(seconds) {
  if (seconds == null) return '';
  const s = Math.max(0, Math.round(Number(seconds) || 0));
  if (s < 60) return `${s} s`;
  const m = Math.floor(s / 60);
  if (m < 60) return s % 60 ? `${m} min ${s % 60} s` : `${m} min`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
}

/** A person's name as a list shows it: their name, or their email. */
export function whoName(user) {
  return user?.name || user?.email || 'Someone';
}

/** A date and time: "28 Nov, 14:05". */
export function when(value) {
  if (!value) return '';
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleString('en-IN', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', hour12: false });
}

/** What an audit row's details say, in a line. */
export function detailsWords(entry) {
  const d = entry?.details ?? {};
  switch (entry?.action) {
    case 'plan.give':
      return d.plan === 'free' || !d.days ? planName(d.plan) : `${planName(d.plan)} for ${d.days} day${d.days === 1 ? '' : 's'}`;
    case 'credits.give': {
      const n = Number(d.credits) || 0;
      const words = n > 0 ? `Gave ${creditsSum(n)} credits` : `Took ${creditsSum(-n)} credits`;
      return d.note ? `${words}: “${d.note}”` : words;
    }
    case 'conversation.view':
      return `${count(d.messages)} message${d.messages === 1 ? '' : 's'}${d.cut ? ', the newest of more' : ''}`;
    case 'conversation.retry': {
      const n = Number(d.replaced) || 0;
      return `The customer’s last message, for them${n ? `: ${count(n)} message${n === 1 ? '' : 's'} of the answer replaced` : ''}`;
    }
    case 'change.accept': {
      const what = d.title ? `“${d.title}”` : 'The change';
      if (d.outcome === 'waits') return `${what}, to run once the build under way is done; the customer’s credits pay`;
      if (d.outcome === 'amended') return `${what}, replacing the steps left of the change being built; the customer’s credits pay`;
      return `${what}, started; the customer’s credits pay`;
    }
    case 'build.resume':
      return `${Number(d.step) > 0 ? `From step ${d.step}` : 'The first build'}, stopped part-way; the customer’s credits pay`;
    case 'gallery.hide':
      return 'Hidden from the gallery';
    case 'gallery.show':
      return 'Shown in the gallery again';
    case 'engine.move':
      return d.every_go_app ? 'With every app on Go' : 'This app';
    default:
      return d.route ? String(d.route) : '';
  }
}

/**
 * A retry of a customer's last message as the conversation shows it: who
 * asked and when ("Retried by boss@rak.example at 28 Nov, 14:05"), what came
 * of it, and, for an admin's, what RAK paid for it (the customer paid
 * nothing).
 */
export function retryWords(r) {
  if (!r) return '';
  const who = r.by_admin ? r.admin_email || 'an admin' : 'the customer';
  const at = when(r.started_at);
  const head = at ? `Retried by ${who} at ${at}` : `Retried by ${who}`;
  if (r.status === 'running') return `${head}: the planner is answering`;
  const paid = r.by_admin && Number(r.cost_paise) > 0 ? ` · RAK paid ${rupees(r.cost_paise)}` : '';
  if (r.status === 'failed') return `${head}: no answer came${paid}`;
  return `${head}${paid}`;
}

/** What serves an app's API, in words, with its tone. */
const BACKENDS = {
  '': { label: 'No server', tone: 'neutral' },
  go: { label: 'Go', tone: 'neutral' },
  engine: { label: 'rak-engine', tone: 'ok' },
};

export function backendOf(id) {
  return BACKENDS[id ?? ''] ?? { label: humanize(id) || 'Unknown', tone: 'neutral' };
}

/** A move onto rak-engine's state, in words, with its tone. */
export const MOVE_STATES = [
  { id: 'queued', label: 'Waiting its turn', tone: 'neutral' },
  { id: 'running', label: 'Moving', tone: 'progress' },
  { id: 'live', label: 'Moved', tone: 'ok' },
  { id: 'failed', label: 'Failed', tone: 'err' },
  { id: 'stopped', label: 'Stopped', tone: 'neutral' },
];

export function moveState(id) {
  return MOVE_STATES.find((s) => s.id === id) ?? { id, label: humanize(id) || 'Unknown', tone: 'neutral' };
}

/** Whether a move has ended. */
export function moveEnded(m) {
  return m?.state === 'live' || m?.state === 'failed' || m?.state === 'stopped';
}

/**
 * An account's apps against its plan's room, as GET /api/admin/accounts
 * answers them ({count, max}): "2 of 3". A plan's limit counts apps across
 * the account's projects, each project's main app among them. An answer from
 * before apps were counted says only its projects, read as one app each.
 */
export function appsWords(entry) {
  const apps = entry?.apps;
  if (apps && Number.isFinite(apps.count)) {
    return apps.max > 0 ? `${apps.count} of ${apps.max}` : String(apps.count);
  }
  return String(entry?.projects ?? 0);
}

/** An account at or past its plan's room for apps. */
export function appsFull(entry) {
  const apps = entry?.apps;
  return Boolean(apps && apps.max > 0 && apps.count >= apps.max);
}

/** A project's apps, its main one among them: "3 apps". */
export function projectAppsWords(project) {
  const n = 1 + (Array.isArray(project?.apps) ? project.apps.filter((a) => a && a.name).length : 0);
  return n === 1 ? '1 app' : `${n} apps`;
}
