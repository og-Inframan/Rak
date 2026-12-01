import { describe, expect, it } from 'vitest';
import {
  RAK_EMAIL,
  chargeWords,
  creditsLabel,
  creditsWords,
  dayWords,
  nextCreditsPhrase,
  numberWord,
  planLines,
  priceWords,
  projectLimit,
  rupees,
  writeToUs,
} from './plans.js';
import { FREE, GO_LIVE, PRO, PRODUCTS } from '../test/helpers.jsx';

describe('plans in words', () => {
  it('says a price before GST, by month, year or once', () => {
    expect(priceWords(PRODUCTS[0])).toBe('₹499 + GST a month');
    expect(priceWords(PRODUCTS[1])).toBe('₹4,999 + GST a year');
    expect(priceWords(PRODUCTS[2])).toBe('₹1,760 + GST a month');
    expect(priceWords(PRODUCTS[3])).toBe('₹4,999 + GST, once');
    // Without the api's words, the paise in Indian grouping.
    expect(priceWords({ price_paise: 123456700, months: 3 })).toBe('₹12,34,567 + GST for 3 months');
    expect(rupees(207680)).toBe('₹2,076.80');
  });

  it("lists Free's every line, and each plan after it only what it adds", () => {
    expect(planLines(FREE)).toEqual({
      before: null,
      lines: [
        'A first working version, made with lighter AI',
        'Every step of your plan built, as far as your credits go',
        'One app',
        'Sleeps when nobody visits, and wakes on the next visit',
        'Google sign-in for your customers',
        'Phone sign-in with test numbers you set',
      ],
    });
    expect(planLines(GO_LIVE, FREE)).toEqual({
      before: 'Everything in Free, and:',
      lines: ['Always on', 'Phone sign-in codes by SMS'],
    });
    expect(planLines(PRO, GO_LIVE)).toEqual({
      before: 'Everything in Go Live, and:',
      lines: ['The best AI, to plan and build it', 'Three designs to pick from', 'Up to three apps'],
    });
  });

  it('says the Android app where the api says a plan has it, once', () => {
    const free = { ...FREE, android: false };
    const goLive = { ...GO_LIVE, android: true };
    const pro = { ...PRO, android: true };
    expect(planLines(free).lines).not.toContain('An Android app of your app, for Google Play');
    expect(planLines(goLive, free).lines).toEqual(['Always on', 'Phone sign-in codes by SMS', 'An Android app of your app, for Google Play']);
    expect(planLines(pro, goLive).lines).not.toContain('An Android app of your app, for Google Play');
  });

  it('says online payments where the api says a plan has them, once', () => {
    const free = { ...FREE, payments: false };
    const goLive = { ...GO_LIVE, payments: true };
    const pro = { ...PRO, payments: true };
    const words = 'Online payments into your own Razorpay account';
    expect(planLines(free).lines).not.toContain(words);
    expect(planLines(goLive, free).lines).toContain(words);
    expect(planLines(pro, goLive).lines).not.toContain(words);
  });

  it('says credits as the customer reads them, a balance rounded down', () => {
    expect(creditsWords(6.49)).toBe('6.4');
    expect(creditsWords(8)).toBe('8.0');
    expect(creditsWords(-0.01)).toBe('-0.1');
    expect(creditsWords(-1.5)).toBe('-1.5');
    expect(creditsLabel('6.4')).toBe('6.4 credits');
    expect(creditsLabel('1.0')).toBe('1.0 credit');
  });

  it("says what an entry spent, never nothing, and an admin's gift as given", () => {
    expect(chargeWords(0.004)).toBe('under 0.1 credits');
    expect(chargeWords(0.36)).toBe('0.4 credits');
    expect(chargeWords(1)).toBe('1.0 credit');
    expect(chargeWords(-5)).toBe('5.0 credits given');
  });

  it('says when the next credits come, from the plan that gives them', () => {
    const period = { ends_at: '2026-12-19T20:00:00Z' };
    expect(nextCreditsPhrase({ plan: FREE, period })).toMatch(/^your next 8 credits on 20 December/);
    expect(nextCreditsPhrase({ plan: PRO, period })).toMatch(/^your next 100 credits on 20 December/);
    // A paid plan that ends before the next month gives Free's.
    expect(nextCreditsPhrase({ plan: PRO, plan_until: '2026-12-10T00:00:00Z', period }, [FREE, PRO])).toMatch(/^your next 8 credits/);
    expect(nextCreditsPhrase({ plan: FREE })).toBe('');
  });

  it('says a date in India’s time, with the year only when it isn’t this year’s', () => {
    const now = new Date('2026-11-25T10:00:00Z');
    expect(dayWords('2026-12-19T20:00:00Z', now)).toBe('20 December');
    expect(dayWords('2027-01-02T00:00:00Z', now)).toBe('2 January 2027');
    expect(dayWords('', now)).toBe('');
  });

  it("holds New project at the plan's limit, saying why", () => {
    expect(projectLimit(null)).toBeNull();
    expect(projectLimit({ plan: FREE, apps: { count: 0, max: 1 } })).toBeNull();
    expect(projectLimit({ plan: FREE, apps: { count: 1, max: 1 } })).toEqual({
      words: 'Free has room for one app, and you have it.',
      upgrade: 'Go Pro for up to three.',
    });
    // A plan lowered keeps the projects made before.
    expect(projectLimit({ plan: GO_LIVE, apps: { count: 3, max: 1 } }).words).toBe(
      'Go Live has room for one app, and you have three from before.',
    );
    expect(projectLimit({ plan: PRO, apps: { count: 3, max: 3 } })).toEqual({
      words: 'Pro has room for three apps, and you have them.',
      upgrade: null,
    });
    expect(numberWord(12)).toBe('12');
  });

  it('writes to RAK at one address, named once', () => {
    expect(writeToUs('A RAK plan')).toBe(`mailto:${RAK_EMAIL}?subject=A%20RAK%20plan`);
  });
});

describe('planFeatures', () => {
  it("says what builds each plan's apps: the best AI, a faster one to build, or a lighter one", async () => {
    const { planFeatures } = await import('./plans.js');
    const first = (agents) => planFeatures({ agents, hosting: 'always_on', max_apps: 1 })[0];
    expect(first('full')).toEqual({ key: 'ai-full', text: 'The best AI, to plan and build it' });
    expect(first('haiku')).toEqual({ key: 'ai-haiku', text: 'The best AI to plan and design it, a faster one to build it' });
    expect(first('lite').key).toBe('ai-lite');
  });
});
