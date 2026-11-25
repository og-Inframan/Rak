import { describe, expect, it } from 'vitest';
import { buildTitle, isBackgroundBuild, stepLabel, stepOfStage, stepsProgress, BUILD_STEPS } from './words.js';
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

  it('is nothing for a plan built in one go', () => {
    expect(stepsProgress(spec({ status: 'accepted' }), [], null)).toBe(null);
  });
});
