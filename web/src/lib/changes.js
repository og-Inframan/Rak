// A change to a live app is a plan of steps (docs/plans/change-plans.md): a
// title, an overview (its description) and 1 to 6 steps, each built through
// the first build's loop (build, test, release, live check, next). These read
// the change JSON as the api answers it: {id, title, description, steps:
// [{title, description}], status, amends, created_at, progress: [{state,
// live_at, pr_url, error}], step_now, estimate: {credits_low, credits_high}}.

import { clock } from './format.js';
import { dayWords } from './plans.js';

/** Where a step of a change plan is (the api's progress[].state). */
export const STEP_STATES = new Set(['pending', 'building', 'waiting_credits', 'live', 'failed']);

/** A step's state in words, for its line. */
export const STEP_WORDS = {
  pending: 'Later',
  building: 'Being built',
  waiting_credits: 'Waits for credits',
  live: 'Live',
  failed: 'Didn’t make it',
};

/**
 * A change's steps, {title, description} each. A change kept before plans
 * has none, and is one step whose title is "" and description the change's.
 */
export function changeSteps(change) {
  if (!change) return [];
  const steps = Array.isArray(change.steps) ? change.steps.filter((s) => s && typeof s === 'object') : [];
  if (!steps.length) return [{ title: '', description: String(change.description ?? '') }];
  return steps.map((s) => ({ title: String(s.title ?? '').trim(), description: String(s.description ?? '') }));
}

/** Whether a change is a plan of several steps, shown step by step. */
export function isPlan(change) {
  return changeSteps(change).length > 1;
}

/** Markdown's marks taken out of a line, for a name. */
function plainLine(text) {
  const first =
    String(text ?? '')
      .split('\n')
      .map((l) => l.trim())
      .find(Boolean) ?? '';
  return first
    .replace(/^#+\s*/, '')
    .replace(/^[-*+]\s+/, '')
    .replace(/[*_`]/g, '')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .trim();
}

/**
 * A change's name: its title, else the first line of its description, cut
 * short at a word: what a change kept before plans is called in a list.
 */
export function changeName(change, max = 80) {
  const title = String(change?.title ?? '').trim();
  if (title) return title;
  const line = plainLine(change?.description);
  if (!line) return 'A change';
  if (line.length <= max) return line;
  const cut = line.slice(0, max);
  const at = cut.lastIndexOf(' ');
  return `${(at > max / 2 ? cut.slice(0, at) : cut).replace(/[\s,.;:–-]+$/, '')}…`;
}

/**
 * Each of a change's steps with where it is: {n, title, description, state,
 * liveAt, prURL, error}. A step the api says nothing of is pending; a change
 * done from before plans, with no progress at all, is live.
 */
export function planProgress(change) {
  const steps = changeSteps(change);
  const progress = Array.isArray(change?.progress) ? change.progress : [];
  return steps.map((s, i) => {
    const p = progress[i] && typeof progress[i] === 'object' ? progress[i] : {};
    let state = STEP_STATES.has(p.state) ? p.state : 'pending';
    if (!progress.length && change?.status === 'done') state = 'live';
    return {
      n: i + 1,
      title: s.title,
      description: s.description,
      state,
      liveAt: p.live_at || null,
      prURL: typeof p.pr_url === 'string' ? p.pr_url : '',
      error: typeof p.error === 'string' ? p.error : '',
    };
  });
}

/**
 * The step a change plan is at now, from 1: the api's step_now, else the step
 * being built or waiting for credits; 0 for none.
 */
export function planStepNow(change, steps = planProgress(change)) {
  const n = Number(change?.step_now) || 0;
  if (n >= 1 && n <= steps.length) return n;
  const now = steps.find((s) => s.state === 'building' || s.state === 'waiting_credits');
  return now ? now.n : 0;
}

/** The step a plan stopped at, or null. */
export function failedStep(change, steps = planProgress(change)) {
  return steps.find((s) => s.state === 'failed') ?? (change?.status === 'failed' ? steps[planStepNow(change, steps) - 1] ?? null : null);
}

/** How many of a plan's steps are live. */
export function liveCount(steps) {
  return steps.filter((s) => s.state === 'live').length;
}

/**
 * Where a plan stands, for its badge: {tone, words}. tone is a Badge's
 * (accent, progress, ok, err, neutral).
 */
export function planStanding(change, steps = planProgress(change)) {
  const total = steps.length;
  const live = liveCount(steps);
  if (change?.status === 'proposed') return { tone: 'accent', words: 'Waiting for you' };
  if (change?.status === 'failed' || steps.some((s) => s.state === 'failed')) {
    const f = failedStep(change, steps);
    return { tone: 'err', words: f && total > 1 ? `Stopped at step ${f.n}` : 'Stopped' };
  }
  if (change?.status === 'done' || (total && live === total)) {
    let words = 'Live';
    if (total === 2) words = 'Both steps live';
    else if (total > 2) words = `All ${total} steps live`;
    return { tone: 'ok', words };
  }
  if (change?.status === 'superseded') return { tone: 'neutral', words: 'Replaced' };
  const building = steps.find((s) => s.state === 'building');
  if (building) return { tone: 'progress', words: total > 1 ? `Building step ${building.n} of ${total}` : 'Being built' };
  if (steps.some((s) => s.state === 'waiting_credits')) return { tone: 'neutral', words: 'Waiting for credits' };
  if (live) return { tone: 'progress', words: `${live} of ${total} steps live` };
  return { tone: 'neutral', words: 'Next in line' };
}

/** Whether a change plan was ever built from: accepted, built, or stopped part way. */
export function wasAccepted(change) {
  if (!change) return false;
  if (change.status === 'accepted' || change.status === 'done' || change.status === 'failed') return true;
  return planProgress(change).some((s) => s.state === 'live' || s.state === 'building');
}

/** A number of credits as a person says an estimate: "3", "2.5". */
function creditNumber(n) {
  const r = Math.round(n * 10) / 10;
  return Number.isInteger(r) ? String(r) : r.toFixed(1);
}

/**
 * What a change is likely to cost, in words: "about 3–5 credits", "about 4
 * credits"; "" where the api gave no estimate.
 */
export function estimateWords(estimate) {
  const low = Number(estimate?.credits_low);
  const high = Number(estimate?.credits_high);
  const lo = Number.isFinite(low) && low > 0 ? low : null;
  const hi = Number.isFinite(high) && high > 0 ? high : null;
  if (lo == null && hi == null) return '';
  const a = creditNumber(lo ?? hi);
  const b = creditNumber(hi ?? lo);
  if (a === b || Number(b) < Number(a)) return `about ${a} credit${a === '1' ? '' : 's'}`;
  return `about ${a}–${b} credits`;
}

/** When a step went live, as a person says it: "25 November, 14:05". */
export function liveWhen(value, now = new Date()) {
  const day = dayWords(value, now);
  if (!day) return '';
  const time = clock(value);
  return time ? `${day}, ${time}` : day;
}

/**
 * The change plan a build makes, from what the page has: the project's
 * newest change, or the plans of its history. Null for a build of no change.
 */
export function changeOfBuild(build, ...lists) {
  const id = build?.change_id || build?.task_change_id;
  if (!id) return null;
  for (const list of lists) {
    for (const c of Array.isArray(list) ? list : [list]) if (c?.id === id) return c;
  }
  return null;
}

/** The step of a change plan a build builds, from 1: a change build from before plans builds step 1. */
export function changeStepOfBuild(build) {
  const n = Number(build?.change_step) || 0;
  return n > 0 ? n : 1;
}
