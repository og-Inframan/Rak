import data from './apps.json';

// The project's apps. A project is its main app and, where its plan gives it
// more, other apps besides: each for its own people (the shop's partners, its
// riders, its staff), served by these same pages and the same backend at
// /api/, but at an address of its own, https://<name>-…, whose first word is
// the app's name. apps.json lists them; RAK writes both files: never edit
// either.
//
// Build each app's pages behind a component of its own, picked in App.jsx:
//
//   import { currentApp } from './rak/apps.js';
//
//   const app = currentApp();
//   if (app?.name === 'partner') return <PartnerApp />;
//   return <MainApp />; // the main app, and an app not built yet
//
// Each address is its own origin: a person signs in to each app on its own.
//
// An app may be served at its owner's own domains too (shop.example.com).
// Where any app has one, RAK writes domains.json beside apps.json: each
// domain, and the app it is of ("" for the main app). A repository whose apps
// have none has no such file, which is why it is looked for, not imported.

/** The apps besides the main one: { name, title, for, url }, url "" before its first release. */
export const APPS = (Array.isArray(data?.apps) ? data.apps : []).filter((a) => a && typeof a.name === 'string');

const domainFiles = import.meta.glob('./domains.json', { eager: true, import: 'default' });

/** The apps' own domains: domain → the app's name, '' for the main app. */
export const DOMAINS = (() => {
  const list = Object.values(domainFiles)[0]?.domains;
  if (!list || typeof list !== 'object' || Array.isArray(list)) return {};
  const out = {};
  for (const [domain, name] of Object.entries(list)) {
    if (typeof name === 'string') out[domain.toLowerCase()] = name;
  }
  return out;
})();

// The app chosen with ?app=, kept for the tab.
const KEY = 'rak-app';

function named(name) {
  return APPS.find((a) => a.name === name) || null;
}

/**
 * The app a host is, where it is one of the apps' own domains: the app, null
 * for the main app's, undefined for a host that is no app's own domain.
 */
export function appOfDomain(hostname, domains = DOMAINS) {
  const host = String(hostname || '').toLowerCase().replace(/\.$/, '');
  if (!host || !Object.prototype.hasOwnProperty.call(domains, host)) return undefined;
  return named(domains[host]);
}

function kept() {
  try {
    return window.sessionStorage.getItem(KEY);
  } catch {
    return null; // storage refused: a sandboxed frame, a private window
  }
}

function keep(name) {
  try {
    if (name) window.sessionStorage.setItem(KEY, name);
    else window.sessionStorage.removeItem(KEY);
  } catch {
    // Not kept: the choice lasts this page.
  }
}

/**
 * The app the page is in: one of APPS, or null for the main app.
 *
 * ?app=<name> wins, and is kept for the tab (sessionStorage), so the pages
 * after it stay in that app: how an app is seen on any address, the main
 * app's too, before it has one of its own. ?app=main, or ?app= alone, goes
 * back to the main app; a name of no app is passed over. Otherwise it is the
 * app chosen before in the tab, or the app whose own domain the host is
 * (DOMAINS), or the address's: its host's first label up to its first hyphen
 * ("partner" of partner-shop.….live), where that is one of APPS' names.
 */
export function currentApp(location = window.location) {
  const asked = new URLSearchParams(location?.search || '').get('app');
  if (asked !== null) {
    const name = asked.trim().toLowerCase();
    if (name === '' || name === 'main') {
      keep(null);
      return null;
    }
    const app = named(name);
    if (app) {
      keep(app.name);
      return app;
    }
  }
  const chosen = named(kept());
  if (chosen) return chosen;
  const own = appOfDomain(location?.hostname);
  if (own !== undefined) return own;
  const first = String(location?.hostname || '').toLowerCase().split('.')[0].split('-')[0];
  return named(first);
}

/** An app's address from apps.json, or null where it has none yet. */
export function appURL(name) {
  const app = named(name);
  return app && app.url ? app.url : null;
}
