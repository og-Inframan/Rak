// A project's apps, every one an equal (docs/plans/several-apps.md): the app
// at the project's own address (its name and live_url) and each of its
// others (project.apps), in the project's order, each with its address to
// open, copy, share and scan, its Android app, and the admin where the app
// serves it. The owner never hears of a "main" one.

import { safeHref } from '../../lib/format.js';

/**
 * Every app of the project, in its order, each {name, title, for, url}:
 * `name` '' is the app at the project's own address, its title the
 * project's name; the others are project.apps'. `url` is '' for an app no
 * release has given an address yet. None for a project with no name.
 */
export function projectApps(project) {
  if (!project) return [];
  const str = (v) => (typeof v === 'string' ? v : '');
  const own = { name: '', title: str(project.name) || 'Your app', for: '', url: safeHref(project.live_url) ?? '' };
  const others = (Array.isArray(project.apps) ? project.apps : [])
    .filter((a) => a && typeof a.name === 'string' && a.name)
    .map((a) => ({ name: a.name, title: str(a.title) || a.name, for: str(a.for), url: safeHref(a.url) ?? '' }));
  return [own, ...others];
}

/** The apps of the project that are live at an address. */
export function liveApps(apps) {
  return apps.filter((a) => a.url);
}

/** An app's id on the page, for its card's address and its labels. */
export function appKey(app) {
  return app.name || 'own';
}

/**
 * Whether the spec says the app has no admin: its Admin section is
 * "None." (planner/AGENT.md, Proposing the spec), as a landing page's is.
 */
export function specSaysNoAdmin(markdown) {
  if (typeof markdown !== 'string') return false;
  const m = markdown.match(/^##\s+Admin\s*$([\s\S]*?)(?=^##\s|(?![\s\S]))/m);
  if (!m) return false;
  return /^\s*none\b/i.test(m[1]);
}

/**
 * The admin, where the owner and the staff manage everything the apps
 * keep, or null where there is none: {url, app}, `app` the name of the app
 * that serves it ('' the one at the project's own address, the address the
 * builder gives it). An app with no server has none; nor one whose spec
 * says None.
 */
export function adminOf(project, spec = null) {
  const base = safeHref(project?.live_url);
  if (!base) return null;
  if (project.backend !== 'engine' && project.backend !== 'go') return null;
  if (specSaysNoAdmin(spec?.markdown)) return null;
  return { url: new URL('/admin', base).href, app: '' };
}

/** An address as WhatsApp's share sends it: a chat to send text in, to anyone. */
export function whatsAppShareURL(text) {
  return `https://wa.me/?text=${encodeURIComponent(text)}`;
}

/**
 * What sharing an app sends: its title (with the project's name where its
 * title is not that) and its address, on a line of its own so WhatsApp
 * makes it a link.
 */
export function shareText(app, projectName = '') {
  const title = app.title || projectName || 'My app';
  const named = projectName && title !== projectName ? `${title} of ${projectName}` : title;
  return `${named}\n${app.url}`;
}
