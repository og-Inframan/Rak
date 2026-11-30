import { describe, expect, it } from 'vitest';
import {
  buildStepsMeter,
  liveMomentWords,
  stageNowWords,
  timeLeft,
  timeLeftWords,
  buildTitle,
  buildsChange,
  buildsFix,
  isBackgroundBuild,
  isChangeRun,
  isStepsRun,
  liveStepsOf,
  stepLabel,
  stepOfStage,
  stepsProgress,
  stepsRunLine,
  BUILD_STEPS,
  waitsForCredits,
} from './words.js';
import { STEPS, build, spec } from '../test/helpers.jsx';

const stepped = spec({ status: 'accepted', steps: STEPS });

describe("a build's step in words", () => {
  it('names the step of a plan built in steps', () => {
    expect(stepLabel(build({ step: 1 }), stepped)).toBe('Step 1 of 3: Browse shops');
    expect(stepLabel(build({ kind: 'step', step: 2 }), stepped)).toBe('Step 2 of 3: List your shop');
    // An initial build from before steps builds step 1.
    expect(stepLabel(build({ step: undefined }), stepped)).toBe('Step 1 of 3: Browse shops');
    // A change builds no step; a plan from before steps has none to name.
    expect(stepLabel(build({ kind: 'change', step: 0 }), stepped)).toBe('');
    expect(stepLabel(build({ step: 1 }), spec())).toBe('');
  });

  it('titles the progress by it', () => {
    expect(buildTitle(build({ kind: 'step', step: 2 }), stepped)).toBe('Step 2 of 3: List your shop');
    expect(buildTitle(build({ kind: 'fix', step: 2 }), stepped)).toBe('Fixing step 2 of 3: List your shop');
    expect(buildTitle(build({ kind: 'fix', step: 0 }), stepped)).toBe('Fixing your app');
    expect(buildTitle(build({ kind: 'change' }), stepped)).toBe('Making your change');
    expect(buildTitle(build({ kind: 'move_to_engine', step: 0 }), stepped)).toBe('Moving your app to RAK’s new engine');
    expect(buildTitle(build(), spec())).toBe('Building your app');
  });

  it('knows the background build: the first, with no spec yet', () => {
    expect(isBackgroundBuild(build({ spec_id: '' }))).toBe(true);
    expect(isBackgroundBuild(build({ spec_id: undefined }))).toBe(true);
    expect(isBackgroundBuild(build({ spec_id: 's1' }))).toBe(false);
    expect(isBackgroundBuild(build({ kind: 'change', spec_id: '' }))).toBe(false);
  });

  it('counts the go stage as writing the app', () => {
    expect(BUILD_STEPS[stepOfStage('go')].label).toBe('Writing your app');
  });

  it('waits for the builder before writing, and for the hosting only as it goes live', () => {
    // The app and builder stages make the two applications and wait for
    // the builder's own release: no hosting is waited for before writing.
    expect(BUILD_STEPS[stepOfStage('app')].label).toBe('Getting the builder ready');
    expect(BUILD_STEPS[stepOfStage('builder')].label).toBe('Getting the builder ready');
    const writing = stepOfStage('run');
    expect(BUILD_STEPS.slice(0, writing).some((s) => /hosting/i.test(s.label))).toBe(false);
    // The app's release, its hosting's first, is the end's.
    expect(BUILD_STEPS[stepOfStage('release')].label).toBe('Putting it live');
    expect(stepOfStage('release')).toBeGreaterThan(writing);
  });
});

describe("the plan's steps, live and not", () => {
  it('says which are live, which is building and which come later', () => {
    const builds = [build({ id: 'b1', step: 1, status: 'succeeded', stage: 'done' })];
    const active = build({ id: 'b2', kind: 'step', step: 2, status: 'running', stage: 'run' });
    expect(stepsProgress(stepped, [active, ...builds], active).map((s) => s.state)).toEqual(['live', 'building', 'later']);
    expect(stepsProgress(stepped, builds, null).map((s) => s.state)).toEqual(['live', 'later', 'later']);
  });

  it('marks a step that failed for good', () => {
    const builds = [
      build({ id: 'b2', kind: 'step', step: 2, status: 'failed', created_at: '2026-11-25T09:00:00Z' }),
      build({ id: 'b1', step: 1, status: 'succeeded', created_at: '2026-11-25T08:00:00Z' }),
    ];
    expect(stepsProgress(stepped, builds, null).map((s) => s.state)).toEqual(['live', 'failed', 'later']);
  });

  it('counts the steps a change built ("Steps 2-3: …") once it is live', () => {
    const first = build({ id: 'b1', step: 1, status: 'succeeded', created_at: '2026-11-25T08:00:00Z' });
    const change = (o) => build({ id: 'c1', kind: 'change', change_id: 'ch1', live_through: 3, created_at: '2026-11-25T09:00:00Z', ...o });
    expect(stepsProgress(stepped, [change({ status: 'succeeded', stage: 'done' }), first], null).map((s) => s.state)).toEqual(['live', 'live', 'live']);
    expect(stepsProgress(stepped, [change({ status: 'failed' }), first], null).map((s) => s.state)).toEqual(['live', 'later', 'later']);
  });

  it('is nothing for a plan built in one go', () => {
    expect(stepsProgress(spec({ status: 'accepted' }), [], null)).toBe(null);
  });
});

// One run builds the steps after the first (kind steps), each live as it
// goes: `step` is the one it is at, `task` what it does there.
describe('the steps after the first in one run', () => {
  const run = (o = {}) => build({ id: 'b2', kind: 'steps', first_step: 2, step: 2, task: 'step', status: 'running', stage: 'run', ...o });
  const first = build({ id: 'b1', step: 1, status: 'succeeded', stage: 'done' });

  it('names the step, the change or the fix its run is at', () => {
    expect(buildTitle(run(), stepped)).toBe('Step 2 of 3: List your shop');
    expect(buildTitle(run({ step: 3, live_through: 2 }), stepped)).toBe('Step 3 of 3: The admin page');
    expect(buildTitle(run({ task: 'fix' }), stepped)).toBe('Fixing step 2 of 3: List your shop');
    expect(buildTitle(run({ task: 'change', task_change_id: 'c1', step: 3, live_through: 2 }), stepped)).toBe('Making your change');
    expect(buildTitle(run({ task: 'fix', task_change_id: 'c1', step: 3, live_through: 2 }), stepped)).toBe('Fixing your change');
    expect(buildsChange(run({ task: 'change', task_change_id: 'c1' }))).toBe(true);
    expect(buildsChange(run())).toBe(false);
  });

  it('says how many steps are live', () => {
    expect(liveStepsOf(run())).toBe(1);
    expect(liveStepsOf(run({ live_through: 2, step: 3 }))).toBe(2);
    expect(liveStepsOf(first)).toBe(0);
    expect(stepsRunLine(run(), stepped)).toBe('One run builds steps 2 to 3; step 1 of 3 is live.');
    expect(stepsRunLine(run({ live_through: 2, step: 3 }), stepped)).toBe('One run builds steps 2 to 3; steps 1 to 2 of 3 are live.');
    expect(stepsRunLine(run({ live_through: 3, step: 3, task: '' }), stepped)).toBe('One run builds steps 2 to 3; all 3 steps are live.');
    expect(stepsRunLine(run({ first_step: 3, step: 3 }), stepped)).toBe('One run builds step 3; steps 1 to 2 of 3 are live.');
    expect(stepsRunLine(first, stepped)).toBe('');
  });

  it('shows its steps going live one after another', () => {
    const states = (b) => stepsProgress(stepped, [b, first], b).map((s) => s.state);
    expect(states(run())).toEqual(['live', 'building', 'later']);
    expect(states(run({ live_through: 2, step: 3 }))).toEqual(['live', 'live', 'building']);
    // At a change the run builds no step; its steps live stay live.
    expect(states(run({ live_through: 2, step: 3, task: 'change', task_change_id: 'c1' }))).toEqual(['live', 'live', 'later']);
    // Its fix of a step is that step's.
    expect(states(run({ live_through: 2, step: 3, task: 'fix' }))).toEqual(['live', 'live', 'building']);
    // Once all are live, the run ending.
    expect(states(run({ live_through: 3, step: 3, task: '' }))).toEqual(['live', 'live', 'live']);
  });

  it('keeps what it put live after it ends, and marks the step it failed at', () => {
    const ended = run({ live_through: 2, step: 3, task: 'fix', status: 'failed', created_at: '2026-11-25T09:00:00Z' });
    expect(stepsProgress(stepped, [ended, first], null).map((s) => s.state)).toEqual(['live', 'live', 'failed']);
    const short = run({ live_through: 2, step: 3, status: 'succeeded', stage: 'done', created_at: '2026-11-25T09:00:00Z' });
    expect(stepsProgress(stepped, [short, first], null).map((s) => s.state)).toEqual(['live', 'live', 'later']);
  });
});

// One run builds a change's steps after its first (kind steps, with the
// change's change_id): it is told as a change build of the step it is at,
// and builds no step of the spec.
describe("a change's steps in one run", () => {
  const plan = { id: 'c1', title: 'Seller portal', steps: [{ title: 'Sign in' }, { title: 'Products' }, { title: 'Orders' }] };
  const run = (o = {}) =>
    build({ id: 'b3', kind: 'steps', change_id: 'c1', task_change_id: 'c1', change_step: 2, step: 0, first_step: 0, task: 'change', status: 'running', stage: 'run', ...o });
  const first = build({ id: 'b1', step: 1, status: 'succeeded', stage: 'done' });

  it('is a change, not a run of the spec’s steps', () => {
    expect(isChangeRun(run())).toBe(true);
    expect(isStepsRun(run())).toBe(false);
    expect(buildsChange(run())).toBe(true);
    expect(buildsChange(run({ task: '', task_change_id: '' }))).toBe(true);
    expect(buildsFix(run({ task: 'fix' }))).toBe(true);
    expect(buildsFix(run())).toBe(false);
  });

  it('names the step of the change it is at', () => {
    expect(buildTitle(run(), stepped, plan)).toBe('Seller portal: step 2 of 3');
    expect(buildTitle(run({ change_step: 3 }), stepped, plan)).toBe('Seller portal: step 3 of 3');
    expect(buildTitle(run({ task: 'fix' }), stepped, plan)).toBe('Fixing Seller portal: step 2 of 3');
  });

  it('says nothing of the spec’s steps', () => {
    expect(liveStepsOf(run())).toBe(0);
    expect(stepsRunLine(run(), stepped)).toBe('');
    expect(buildStepsMeter(run(), stepped)).toBe(null);
    expect(stepsProgress(stepped, [run(), first], run()).map((s) => s.state)).toEqual(['live', 'later', 'later']);
  });
});

describe('the live view in words', () => {
  const NOW = Date.parse('2026-11-26T09:00:00Z');
  const ago = (minutes) => new Date(NOW - minutes * 60000).toISOString();

  it('says how long is left roughly, never more exactly than it can', () => {
    expect(timeLeftWords(null)).toBe('');
    expect(timeLeftWords(40)).toBe('Nearly there');
    expect(timeLeftWords(4 * 60 + 10)).toBe('About 4 minutes left');
    expect(timeLeftWords(9.4 * 60)).toBe('About 9 minutes left');
    expect(timeLeftWords(13 * 60)).toBe('About 15 minutes left');
    expect(timeLeftWords(22 * 60)).toBe('About 20 minutes left');
    expect(timeLeftWords(58 * 60)).toBe('About an hour left');
    expect(timeLeftWords(95 * 60)).toBe('About an hour and a half left');
    expect(timeLeftWords(130 * 60)).toBe('About 2 hours left');
    expect(timeLeftWords(150 * 60)).toBe('About 2½ hours left');
  });

  it("works out what is left from what a step took here", () => {
    const pace = (minutes, startedMinutesAgo) => ({ step_seconds: minutes * 60, step_started_at: ago(startedMinutesAgo) });
    const running = (o) => build({ status: 'running', stage: 'run', ...o });
    // One step, four minutes into ten.
    expect(timeLeft(running({ step: 1 }), stepped, pace(10, 4), NOW)).toBe(360);
    // A steps run at step 2 of 3: what is left of it, and step 3.
    expect(timeLeft(running({ kind: 'steps', first_step: 2, step: 2, task: 'step' }), stepped, pace(10, 4), NOW)).toBe(960);
    // Past what a step takes, a little: nearly there; by half again, it cannot tell.
    expect(timeLeft(running({ step: 1 }), stepped, pace(10, 12), NOW)).toBe(0);
    expect(timeLeft(running({ step: 1 }), stepped, pace(10, 16), NOW)).toBe(null);
    // Nothing to go by, nothing begun, a change, a build that ended: nothing.
    expect(timeLeft(running({ step: 1 }), stepped, { step_started_at: ago(1) }, NOW)).toBe(null);
    expect(timeLeft(running({ step: 1 }), stepped, { step_seconds: 600 }, NOW)).toBe(null);
    expect(timeLeft(running({ kind: 'change', step: 0, change_id: 'c1' }), stepped, pace(10, 1), NOW)).toBe(null);
    expect(timeLeft(build({ status: 'succeeded', step: 1 }), stepped, pace(10, 1), NOW)).toBe(null);
    expect(timeLeft(running({ kind: 'steps', first_step: 2, step: 3, live_through: 3, task: '' }), stepped, pace(10, 1), NOW)).toBe(null);
  });

  it("lights the plan's steps: live, being built, later", () => {
    const states = (b) => buildStepsMeter(b, stepped)?.map((s) => s.state);
    expect(states(build({ status: 'running', stage: 'run', step: 1 }))).toEqual(['building', 'later', 'later']);
    expect(states(build({ kind: 'step', status: 'running', stage: 'run', step: 2 }))).toEqual(['live', 'building', 'later']);
    expect(states(build({ kind: 'steps', first_step: 2, step: 3, live_through: 2, task: 'step', status: 'running', stage: 'run' }))).toEqual([
      'live',
      'live',
      'building',
    ]);
    expect(states(build({ kind: 'change', status: 'running', change_id: 'c1' }))).toBe(undefined);
    expect(buildStepsMeter(build({ status: 'running', step: 1 }), spec())).toBe(null);
  });

  it('names what went live', () => {
    expect(liveMomentWords({ step: 2, spec: stepped })).toBe('Step 2 is live');
    expect(liveMomentWords({ step: 1, spec: spec() })).toBe('Your app is live');
    expect(liveMomentWords({ change: true, spec: stepped })).toBe('Your change is live');
  });

  it("says the build's stage where the builder is not writing", () => {
    expect(stageNowWords(build({ status: 'queued', stage: 'repo' }))).toBe('Waiting for a builder');
    expect(stageNowWords(build({ status: 'running', stage: 'builder' }))).toBe('Getting the builder ready');
    expect(stageNowWords(build({ status: 'running', stage: 'run' }))).toBe('The builder is starting');
    expect(stageNowWords(build({ status: 'running', stage: 'merge' }))).toBe('Checking what it built');
    expect(stageNowWords(build({ status: 'running', stage: 'smoke' }))).toBe('Testing it live');
    expect(stageNowWords(build({ status: 'succeeded', stage: 'done' }))).toBe('');
  });
});

describe('a build waiting for credits', () => {
  it('is a first build that ended for credits, or a later step handed back for them', () => {
    expect(waitsForCredits(build({ status: 'failed', error: 'out_of_credits: You have 0 credits left.' }))).toBe(true);
    expect(waitsForCredits(build({ status: 'queued', error: 'out_of_credits: You have 0 credits left.' }))).toBe(true);
    expect(waitsForCredits(build({ status: 'queued', error: '' }))).toBe(false);
    expect(waitsForCredits(build({ status: 'running', error: 'out_of_credits: x' }))).toBe(false);
    expect(waitsForCredits(build({ status: 'failed', error: 'The release failed.' }))).toBe(false);
  });
});
