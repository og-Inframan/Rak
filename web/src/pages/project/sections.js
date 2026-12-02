// The project page's parts, each a screen of its own at its own address
// (/projects/:id/<section>): which there are for the project as it stands,
// what each is called, its icon, and the badge its tile carries.

import { changeOfBuild } from '../../lib/changes.js';
import { isActiveBuild, isBackgroundBuild, stepsProgress, waitsForCredits } from '../../lib/words.js';
import { plansShown } from './ChangePlans.jsx';
import { showsGoProNext } from './GoProNext.jsx';

/**
 * The build the page is about: the backend's active one, else the newest. A
 * going back to an earlier version is no build of the app: the Versions
 * section says it.
 */
export function currentBuild(data) {
  if (data?.build && !isRestore(data.build)) return data.build;
  const builds = (data?.builds ?? []).filter((b) => !isRestore(b));
  builds.sort((a, b) => new Date(b.created_at || 0) - new Date(a.created_at || 0));
  return builds[0] ?? null;
}

/** A going back to an earlier version of the app (the api's build kind restore). */
function isRestore(build) {
  return build?.kind === 'restore';
}

/** The going back to an earlier version under way, or null. */
export function restoreUnderWay(data) {
  const b = data?.build;
  return isRestore(b) && isActiveBuild(b) ? b : null;
}

/**
 * Whether the project has an app yet: it is live, or its first build has
 * started (the background build a palette choice begins is not one). Until
 * then the project is its conversation with the planner.
 */
export function hasStarted(data) {
  const project = data?.project;
  if (!project) return false;
  if (project.live_url) return true;
  if (['building', 'live', 'changing', 'failed'].includes(project.status)) return true;
  return [data.build, ...(data.builds ?? [])].some((b) => b && !isBackgroundBuild(b));
}

/**
 * The project as the page shows it: what is built, what failed, and what
 * waits for the owner. `history` is the change plans read (useChangePlans).
 */
export function projectView(data, { account = null, upgraded = null, history = null } = {}) {
  const { project, spec = null, change = null } = data;
  const build = currentBuild(data);
  const active = isActiveBuild(build);
  // The background build, begun by a palette choice, is a quiet line until a design is built with.
  const background = active && isBackgroundBuild(build);
  // A change plan that failed past its fix is its change card's: which step, why, and Try again from it.
  const planFailed = change?.status === 'failed' && !active && !waitsForCredits(build);
  const failed =
    !active && !planFailed && ((build?.status === 'failed' && !isBackgroundBuild(build)) || project.status === 'failed');
  const changing = project.status === 'changing' || (active && Boolean(project.live_url));
  // An accepted change is shown while its build runs, or while it waits for the build running now;
  // one whose build failed is the failure card's, but a plan stopped at a step, which is its own.
  const showChange = Boolean(change) && (change.status === 'proposed' || (change.status === 'accepted' && active) || planFailed);
  const waitsFor = change?.status === 'accepted' && active && build.change_id !== change.id ? build : null;
  const steps = spec?.status === 'accepted' ? stepsProgress(spec, data.builds, active ? build : null) : null;
  // After a Free build: what a paid plan adds, until one is bought.
  const goPro = !upgraded && showsGoProNext({ plan: account?.plan, project, spec, build, change });
  // The change plan a build makes: the newest change, or one of the history's.
  const plan = changeOfBuild(build, change, history?.list);
  const amended = change?.amends ? changeOfBuild({ change_id: change.amends }, history?.list) : null;
  const plans = plansShown(history?.list, change, showChange ? change.id : null);
  // The builds that ended, newest first: the app's history.
  const finished = [...(data.builds ?? [])]
    .filter((b) => b && !isActiveBuild(b) && !isBackgroundBuild(b) && b.status !== 'cancelled')
    .sort((a, b) => new Date(b.created_at || 0) - new Date(a.created_at || 0));
  return {
    project,
    spec,
    change,
    build,
    active,
    background,
    planFailed,
    failed,
    changing,
    showChange,
    waitsFor,
    steps,
    goPro,
    upgraded,
    plan,
    amended,
    plans,
    history,
    finished,
    live: Boolean(project.live_url),
    started: hasStarted(data),
    // The app being built now (not the background build): its progress is on top.
    building: active && !background,
    // A build whose progress has its own screen: one being built, or one that stopped.
    showsBuild: Boolean(build) && !background && (active || failed || planFailed),
    testNumbers: Boolean(account?.plan) && account.plan.phone_codes === false,
    // A going back to an earlier version under way: its section says it.
    restoring: Boolean(restoreUnderWay(data)),
  };
}

export const GROUPS = [
  { id: 'app', title: 'Your app' },
  { id: 'making', title: 'How it’s made' },
];

const ALL = [
  { id: 'build', group: 'making', icon: 'tool' },
  { id: 'changes', group: 'making', icon: 'spark', label: 'Changes' },
  { id: 'spec', group: 'making', icon: 'doc', label: 'What we’re building' },
  { id: 'plan', group: 'making', icon: 'list', label: 'Steps' },
  { id: 'builds', group: 'making', icon: 'clock', label: 'Builds' },
  { id: 'apps', group: 'app', icon: 'apps', label: 'Apps' },
  { id: 'walkthrough', group: 'app', icon: 'map', label: 'Walkthrough' },
  { id: 'versions', group: 'app', icon: 'history', label: 'Versions' },
  { id: 'design', group: 'app', icon: 'photo', label: 'Design' },
  { id: 'payments', group: 'app', icon: 'card', label: 'Online payments' },
  { id: 'domain', group: 'app', icon: 'globe', label: 'Your own domain' },
  { id: 'data', group: 'app', icon: 'database', label: 'Bring your data' },
  { id: 'test-numbers', group: 'app', icon: 'key', label: 'Test numbers' },
  { id: 'go-pro', group: 'app', icon: 'rocket', label: 'Go Pro' },
];

/** Every section the page knows, by its address; 'chat' is the conversation's own. */
export const SECTION_IDS = new Set([...ALL.map((s) => s.id), 'chat']);

/**
 * Where the address of a section that moved goes: the Android app is each
 * app's own, in its card of the Apps section.
 */
export const MOVED_SECTIONS = { android: 'apps' };

/** A tile's badge: something waits for the owner, something is happening, or something needs a look. */
const WAITING = { tone: 'accent', words: 'waiting for you' };
const WORKING = { tone: 'progress', words: 'being built now' };
const NEEDS_LOOK = { tone: 'err', words: 'needs a look' };
const GOING_BACK = { tone: 'progress', words: 'going back now' };

/**
 * The sections there are for the project as it stands, in order, each
 * {id, group, icon, label, badge}: the label is its tile's, its link's in
 * the side bar, and its screen's title. A section that has nothing to
 * show is left out: Apps, the Walkthrough, Versions, Online payments, Your
 * own domain and Bring your data until the app is live, Test
 * numbers where the plan sends no real codes, Go Pro where "What Pro adds"
 * shows.
 */
export function sectionsOf(view) {
  const has = {
    build: view.showsBuild,
    changes: view.showChange,
    spec: Boolean(view.spec),
    plan: view.plans.length > 0,
    builds: view.finished.length > 0,
    apps: view.live,
    walkthrough: view.live,
    versions: view.live,
    design: view.live,
    payments: view.live,
    domain: view.live,
    data: view.live,
    'test-numbers': view.testNumbers,
    'go-pro': view.goPro || Boolean(view.upgraded),
  };
  const out = [];
  for (const s of ALL) {
    if (!has[s.id]) continue;
    let { label } = s;
    let badge = null;
    if (s.id === 'build') {
      label = view.active ? 'Progress' : 'Last build';
      badge = view.active ? WORKING : NEEDS_LOOK;
    } else if (s.id === 'changes') {
      if (view.change?.status === 'proposed') badge = WAITING;
      else if (view.planFailed) badge = NEEDS_LOOK;
    } else if (s.id === 'spec' && view.spec?.status === 'proposed') {
      badge = WAITING;
    } else if (s.id === 'versions' && view.restoring) {
      badge = GOING_BACK;
    }
    out.push({ ...s, label, badge });
  }
  return out;
}

/** A section's title on its own screen, for one the page has no tile for now. */
export function sectionTitle(id) {
  if (id === 'build') return 'Progress';
  return ALL.find((s) => s.id === id)?.label ?? '';
}

/** The project's own address, and a section's. */
export function projectPath(projectId, section = '') {
  const base = `/projects/${encodeURIComponent(projectId)}`;
  return section ? `${base}/${section}` : base;
}

/**
 * Where an old in-page link goes (a #fragment of the page before sections):
 * the Walkthrough's, and the cards that had an id. Undefined for any other.
 */
export const HASH_SECTIONS = {
  walkthrough: 'walkthrough',
  'project-state': '',
  'change-card': 'changes',
  'spec-card': 'spec',
};

/** The state a link inside the project carries: Back goes back to where it came from. */
export const IN_PROJECT = { inProject: true };
