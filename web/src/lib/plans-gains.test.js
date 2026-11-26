import { describe, expect, it } from 'vitest';
import { goLiveWords, planGains } from './plans.js';
import { FREE, GO_LIVE, PRO } from '../test/helpers.jsx';

describe('what a plan gives over another', () => {
  it("says what Pro makes better than Free, from the plans' numbers", () => {
    expect(planGains(FREE, PRO).map((g) => g.text)).toEqual([
      'The best builders, for a fuller, more finished app',
      'Three designs to choose from',
      'Every step of your plan built, up to six, each live as it’s made',
      'Always on: your app opens at once, and never sleeps',
      'Real phone sign-in codes by SMS',
    ]);
  });

  it('says only what Go Live adds, and Go Live in a few words', () => {
    const gains = planGains(FREE, GO_LIVE);
    expect(gains.map((g) => g.key)).toEqual(['always-on', 'sms']);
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
