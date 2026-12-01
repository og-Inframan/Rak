// Plans and credits in words (docs/plans/plans-and-credits.md). The numbers are
// the api's (GET /api/plans, GET /api/account); this only says them.

/**
 * Where "Write to us" goes while RAK takes no payments yet, and for Done for
 * you's questions. Change it here; nothing else names it.
 */
export const RAK_EMAIL = 'hello@inframan.cloud';

/** A mailto link to RAK, with a subject. */
export function writeToUs(subject = 'RAK plans') {
  return `mailto:${RAK_EMAIL}?subject=${encodeURIComponent(subject)}`;
}

const NUMBERS = ['no', 'one', 'two', 'three', 'four', 'five', 'six', 'seven', 'eight', 'nine', 'ten'];

/** A small whole number as a word ("five"); larger ones as digits. */
export function numberWord(n) {
  return Number.isInteger(n) && n >= 0 && n < NUMBERS.length ? NUMBERS[n] : String(n);
}

function capital(s) {
  return s ? s.charAt(0).toUpperCase() + s.slice(1) : s;
}

/** "a month", "a year", "for 3 months". */
export function periodWords(months) {
  if (months === 1) return 'a month';
  if (months === 12) return 'a year';
  return `for ${months} months`;
}

/** A product's price as the pricing page says it: "₹499 + GST a month", "₹4,999 + GST, once". */
export function priceWords(product) {
  if (!product) return '';
  const price = product.price_words || rupees(product.price_paise);
  if (product.one_time) return `${price} + GST, once`;
  return `${price} + GST ${periodWords(product.months)}`;
}

/** Paise as rupees with Indian grouping: "₹1,760", "₹2,076.80". */
export function rupees(paise) {
  const n = Number(paise) || 0;
  const whole = Math.trunc(n / 100);
  const rest = Math.abs(n % 100);
  const grouped = whole.toLocaleString('en-IN');
  return rest ? `₹${grouped}.${String(rest).padStart(2, '0')}` : `₹${grouped}`;
}

/** A plan's monthly credits: "8 credits a month". */
export function monthlyCredits(plan) {
  const n = Number(plan?.monthly_credits) || 0;
  return `${n} credit${n === 1 ? '' : 's'} a month`;
}

/**
 * What a plan gives, one line each, keyed so a card can leave out what the
 * plan before it gives already. Only what the plan's numbers say.
 */
export function planFeatures(plan) {
  if (!plan) return [];
  const out = [];
  if (plan.agents === 'full') out.push({ key: 'ai-full', text: 'The best AI, to plan and build it' });
  else if (plan.agents === 'haiku') out.push({ key: 'ai-haiku', text: 'The best AI to plan and design it, a faster one to build it' });
  else out.push({ key: 'ai-lite', text: 'A first working version, made with lighter AI' });
  // Every plan builds the whole plan, and every change, step by step: only the credits limit it.
  out.push({ key: 'every-step', text: 'Every step of your plan built, as far as your credits go' });
  const designs = Number(plan.designs) || 1;
  if (designs > 1) out.push({ key: `designs-${designs}`, text: `${capital(numberWord(designs))} designs to pick from` });
  const apps = maxApps(plan);
  out.push({ key: `apps-${apps}`, text: apps === 1 ? 'One app' : `Up to ${numberWord(apps)} apps` });
  out.push(
    plan.hosting === 'scale_to_zero'
      ? { key: 'sleeps', text: 'Sleeps when nobody visits, and wakes on the next visit' }
      : { key: 'always-on', text: 'Always on' },
  );
  out.push({ key: 'google', text: 'Google sign-in for your customers' });
  out.push(
    plan.phone_codes
      ? { key: 'sms', text: 'Phone sign-in codes by SMS' }
      : { key: 'test-numbers', text: 'Phone sign-in with test numbers you set' },
  );
  // docs/plans/android-app.md: the api says which plans have it.
  if (plan.android === true) out.push({ key: 'android', text: 'An Android app of your app, for Google Play' });
  // The api says which plans' apps take payment online, through the owner's own Razorpay account.
  if (plan.payments === true) out.push({ key: 'payments', text: 'Online payments into your own Razorpay account' });
  // The api says which plans serve an app at its owner's own domain.
  if (plan.custom_domains === true) out.push({ key: 'own-domain', text: 'Your app at your own domain' });
  return out;
}

/**
 * A plan's card: every line for the first plan; for each after it, the lines
 * the plan before it doesn't give, under "Everything in Free, and:".
 * @returns {{ before: string | null, lines: string[] }}
 */
export function planLines(plan, previous = null) {
  const lines = planFeatures(plan);
  if (!previous) return { before: null, lines: lines.map((l) => l.text) };
  const had = new Set(planFeatures(previous).map((l) => l.key));
  return { before: `Everything in ${previous.name}, and:`, lines: lines.filter((l) => !had.has(l.key)).map((l) => l.text) };
}

/** A date as RAK says it, in India's time: "2 January", with the year when it isn't this year's. */
export function dayWords(value, now = new Date()) {
  const d = value instanceof Date ? value : new Date(value);
  if (!value || Number.isNaN(d.getTime())) return '';
  const opts = { day: 'numeric', month: 'long', timeZone: 'Asia/Kolkata' };
  const year = (x) => new Intl.DateTimeFormat('en-IN', { year: 'numeric', timeZone: 'Asia/Kolkata' }).format(x);
  if (year(d) !== year(now)) opts.year = 'numeric';
  return new Intl.DateTimeFormat('en-IN', opts).format(d);
}

/**
 * When the account's next credits come, for a sentence: "your next 8 credits
 * on 20 December". The plan the account is on as the next month starts gives
 * them, so a paid plan that ends before then gives Free's. "" where the
 * month's end isn't known.
 */
export function nextCreditsPhrase(account, plans = []) {
  const period = account?.period;
  if (!period?.ends_at) return '';
  const when = dayWords(period.ends_at);
  if (!when) return '';
  const ends = account.plan_until ? new Date(account.plan_until).getTime() : null;
  const startsNext = new Date(period.ends_at).getTime();
  let n = Number(account.plan?.monthly_credits) || 0;
  if (account.plan?.id !== 'free' && ends != null && ends <= startsNext) {
    n = Number(plans.find((p) => p.id === 'free')?.monthly_credits) || 0;
  }
  return n ? `your next ${n} credits on ${when}` : `new credits on ${when}`;
}

/** A number of credits as one decimal, rounded down, as RAK shows a balance: "6.4". */
export function creditsWords(credits) {
  const n = Number(credits);
  if (!Number.isFinite(n)) return '0.0';
  const whole = Math.floor(n * 10) / 10;
  if (whole === 0 && n < 0) return '-0.1';
  return whole.toFixed(1);
}

/**
 * What one entry spent, in words: "0.4 credits", "under 0.1 credits"; an entry
 * that gave credits (an admin's) reads "5.0 credits given".
 */
export function chargeWords(credits) {
  const n = Number(credits) || 0;
  if (n < 0) {
    const given = Math.abs(n);
    return `${given < 0.1 ? 'under 0.1' : given.toFixed(1)} credits given`;
  }
  if (n === 0) return 'nothing';
  if (n < 0.1) return 'under 0.1 credits';
  const one = (Math.round(n * 10) / 10).toFixed(1);
  return `${one} credit${one === '1.0' ? '' : 's'}`;
}

/** "6.4 credits", "1.0 credit". */
export function creditsLabel(words) {
  return `${words} credit${words === '1.0' ? '' : 's'}`;
}

/** A plan's name by its id, from a list of plans; the id in words otherwise. */
export function planName(id, plans = []) {
  const found = plans.find((p) => p.id === id);
  if (found) return found.name;
  if (id === 'go_live') return 'Go Live';
  if (id === 'pro') return 'Pro';
  if (id === 'free') return 'Free';
  return id ? capital(String(id).replace(/_/g, ' ')) : '';
}

/** How many apps a plan has room for, across an account's projects. */
function maxApps(plan) {
  return Number(plan?.max_apps ?? plan?.max_projects) || 1;
}

/**
 * Why New project can't be pressed, or null when it can: the plan's limit of
 * apps is reached (a plan lowered keeps the projects already made, and makes
 * no more). `upgrade` is what Pro would give, for a plan below it.
 * @returns {{ words: string, upgrade: string | null } | null}
 */
export function projectLimit(account) {
  // An app of a project counts as a project does: a project only groups its
  // apps. account.projects was the count before the API counted apps.
  const counted = account?.apps ?? account?.projects;
  const count = Number(counted?.count);
  const max = Number(counted?.max);
  if (!Number.isFinite(count) || !Number.isFinite(max) || max <= 0 || count < max) return null;
  const name = account?.plan?.name || 'Your plan';
  const room = max === 1 ? 'one app' : `${numberWord(max)} apps`;
  const upgrade = account?.plan?.id === 'pro' ? null : 'Go Pro for up to three.';
  if (count > max) return { words: `${name} has room for ${room}, and you have ${numberWord(count)} from before.`, upgrade };
  return { words: `${name} has room for ${room}, and you have ${max === 1 ? 'it' : 'them'}.`, upgrade };
}

/**
 * What a plan gives that a plan below it doesn't, one line each, from the two
 * plans' numbers alone: what "What Pro adds" says Pro (or Go Live) makes
 * better than Free. No plan builds more steps than another: every plan builds
 * every step, as far as its credits go. Empty while either isn't known.
 * @returns {Array<{ key: string, text: string }>}
 */
export function planGains(from, to) {
  if (!from || !to) return [];
  const out = [];
  const credits = Number(to.monthly_credits) || 0;
  const had = Number(from.monthly_credits) || 0;
  if (credits > had) {
    out.push({
      key: 'credits',
      text: `${credits} credits a month${had ? `, where ${from.name || 'yours'} gives ${had}` : ''}: more of your app built, and more changes`,
    });
  }
  if (to.agents === 'full' && from.agents !== 'full') {
    out.push({ key: 'builders', text: 'The best builders, for a fuller, more finished app' });
  }
  const designs = Number(to.designs) || 1;
  if (designs > (Number(from.designs) || 1)) {
    out.push({ key: 'designs', text: `${capital(numberWord(designs))} designs to choose from` });
  }
  if (to.hosting === 'always_on' && from.hosting !== 'always_on') {
    out.push({ key: 'always-on', text: 'Always on: your app opens at once, and never sleeps' });
  }
  if (to.phone_codes && !from.phone_codes) {
    out.push({ key: 'sms', text: 'Real phone sign-in codes by SMS' });
  }
  const apps = maxApps(to);
  if (apps > maxApps(from)) {
    out.push({ key: 'apps', text: `Up to ${numberWord(apps)} apps` });
  }
  return out;
}

/**
 * Go Live's offer in a few words, from what it gives over Free: "always on,
 * with real phone sign-in". "" where it gives neither.
 */
export function goLiveWords(gains = []) {
  const keys = new Set(gains.map((g) => g.key));
  if (keys.has('always-on') && keys.has('sms')) return 'always on, with real phone sign-in';
  if (keys.has('always-on')) return 'always on';
  if (keys.has('sms')) return 'with real phone sign-in';
  return '';
}
