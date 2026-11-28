import { describe, expect, it } from 'vitest';
import { LOOP, loopIndexOfStage, loopStatesAt, loopStatesOf } from './loop.js';

describe('the loop RAK builds in', () => {
  it('is plan, design, code, test, release and check live, each said in a customer’s words', () => {
    expect(LOOP.map((s) => s.label)).toEqual(['Plan', 'Design', 'Code', 'Test', 'Release', 'Check live']);
    // Code says what it writes: the whole app.
    expect(LOOP[2].words).toBe('Writes the frontend, backend and database');
    expect(LOOP[4].words).toBe('Puts it live on its own servers');
    for (const stage of LOOP) expect(stage.words.length).toBeGreaterThan(0);
  });

  it("puts a build's stage on the loop", () => {
    for (const stage of ['queued', 'repo', 'app', 'builder', 'go', 'run', undefined]) expect(loopIndexOfStage(stage)).toBe(2);
    expect(loopIndexOfStage('pull_request')).toBe(3);
    expect(loopIndexOfStage('merge')).toBe(3);
    expect(loopIndexOfStage('release')).toBe(4);
    expect(loopIndexOfStage('smoke')).toBe(5);
  });

  it('lights what a build has been through, the stage it is at, and nothing after', () => {
    // The plan and the design are done before anything is built.
    expect(loopStatesOf({ status: 'running', stage: 'run' })).toEqual(['done', 'done', 'active', 'upcoming', 'upcoming', 'upcoming']);
    expect(loopStatesOf({ status: 'queued' })).toEqual(['done', 'done', 'active', 'upcoming', 'upcoming', 'upcoming']);
    expect(loopStatesOf({ status: 'running', stage: 'release' })).toEqual(['done', 'done', 'done', 'done', 'active', 'upcoming']);
    // A build that failed stopped at its stage.
    expect(loopStatesOf({ status: 'failed', stage: 'merge' })).toEqual(['done', 'done', 'done', 'failed', 'upcoming', 'upcoming']);
    // One that is done went all the way round.
    expect(loopStatesOf({ status: 'succeeded', stage: 'done' })).toEqual(LOOP.map(() => 'done'));
    expect(loopStatesOf(null)).toEqual(LOOP.map(() => 'upcoming'));
  });

  it('can be set at any stage, for the landing page', () => {
    expect(loopStatesAt(0)).toEqual(['active', 'upcoming', 'upcoming', 'upcoming', 'upcoming', 'upcoming']);
    expect(loopStatesAt(5)).toEqual(['done', 'done', 'done', 'done', 'done', 'active']);
  });
});
