import { describe, expect, it } from 'vitest';
import { goLiveWords, planGains } from './plans.js';
import { FREE, GO_LIVE, PRO } from '../test/helpers.jsx';

describe('what a plan gives over another', () => {
  it("says what Pro makes better than Free, from the plans' numbers", () => {
    expect(planGains(FREE, PRO).map((g) => g.text)).toEqual([
      '100 credits a month, where Free gives 8: more of your app built, and more changes',
      'The best builders, for a fuller, more finished app',
      'Three designs to choose from',
      'Always on: your app opens at once, and never sleeps',
      'Real phone sign-in codes by SMS',
      'Up to three apps',
    ]);
  });

  it('never names steps: every plan builds every step, as far as its credits go', () => {
    expect(planGains(FREE, PRO).some((g) => /step/i.test(g.text))).toBe(false);
    expect(planGains({ ...FREE, max_steps: 1 }, { ...PRO, max_steps: 6 }).map((g) => g.key)).toEqual(
      planGains(FREE, PRO).map((g) => g.key),
    );
  });

  it('says only what Go Live adds, and Go Live in a few words', () => {
    const gains = planGains(FREE, GO_LIVE);
    expect(gains.map((g) => g.key)).toEqual(['credits', 'always-on', 'sms']);
    expect(goLiveWords(gains)).toBe('always on, with real phone sign-in');
    expect(goLiveWords(gains.filter((g) => g.key === 'sms'))).toBe('with real phone sign-in');
    expect(goLiveWords([])).toBe('');
  });

  it('says nothing while a plan is not known, or of the same plan', () => {
    expect(planGains(null, PRO)).toEqual([]);
    expect(planGains(FREE, null)).toEqual([]);
    expect(planGains(PRO, PRO)).toEqual([]);
  });
});
