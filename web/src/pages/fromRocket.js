// "Moving from Rocket?": the page for people whose apps are on Rocket
// (rocket.new), which told its users on 28 November 2026 that it is closing,
// and the landing's banner that leads to it. RAK is not connected with
// Rocket: its name is used here only to say what is happening to it.

/** The page's address. The second one sends people to the first. */
export const FROM_ROCKET_PATH = '/from-rocket';
export const FROM_ROCKET_ALIAS = '/moving-from-rocket';

/**
 * Say that a person's own domain can point at their app on RAK. RAK can't do
 * that yet: leave this false until it can. On, the page lists it among what
 * RAK gives and answers its question with yes.
 */
export const CUSTOM_DOMAINS = false;

/**
 * An offer for people moving from Rocket, in one sentence, shown under the
 * page's first sign-in. Empty, nothing is shown: RAK has no such offer.
 */
export const OFFER = '';

/** Rocket's dates, as it told its users (TechCrunch, 29 November 2026). */
export const ROCKET = {
  /** The last day anyone can build or change an app on Rocket. */
  buildingStops: '2026-12-05',
  /** Rocket closes for good: the apps it hosts go offline. */
  closes: '2026-12-31',
  source: 'https://techcrunch.com/2026/11/29/rocket-an-indian-rival-to-lovable-and-replit-is-shutting-down/',
};

/** The landing's banner shows until this moment, India's midnight as 2027 starts. */
export const BANNER_UNTIL = '2027-01-01T00:00:00+05:30';
