// What the backend's states are called on screen.

import { changeName, changeStepOfBuild, changeSteps } from './changes.js';

/** A project's status (store.ProjectStatus) in words, with its tone. */
export const PROJECT_STATUS = {
  chatting: { label: 'Planning', tone: 'neutral' },
  spec_proposed: { label: 'Plan ready', tone: 'accent' },
  building: { label: 'Building', tone: 'progress' },
  live: { label: 'Live', tone: 'ok' },
  changing: { label: 'Updating', tone: 'progress' },
  failed: { label: 'Needs attention', tone: 'err' },
};

export function projectStatus(status) {
  return PROJECT_STATUS[status] ?? { label: humanize(status) || 'Unknown', tone: 'neutral' };
}

export function humanize(word) {
  if (!word) return '';
  const s = String(word).replace(/_/g, ' ');
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/**
 * The build's steps as a customer reads them. Each step covers one or more of
 * the orchestrator's stages (store.BuildStage, in order).
 *
 * The app's hosting (its database, its images) is set up in the background
 * from the start, while the builder writes: the builder is released on its
 * own, in about a minute, so the wait before writing is the builder's alone.
 * The hosting is waited for only at the end, in "Putting it live".
 */
export const BUILD_STEPS = [
  { key: 'repository', label: 'Setting up your project', stages: ['repo'] },
  { key: 'builder', label: 'Getting the builder ready', stages: ['app', 'builder'] },
  { key: 'writing', label: 'Writing your app', stages: ['go', 'run'] },
  { key: 'checking', label: 'Checking it', stages: ['pull_request', 'merge'] },
  { key: 'live', label: 'Putting it live', stages: ['release'] },
  { key: 'testing', label: 'Testing it live', stages: ['smoke'] },
];

/** The step a stage belongs to: its index in BUILD_STEPS, or -1. */
export function stepOfStage(stage) {
  return BUILD_STEPS.findIndex((s) => s.stages.includes(stage));
}

/** A stage in words, for an event's line. */
export function stageLabel(stage) {
  const i = stepOfStage(stage);
  if (i >= 0) return BUILD_STEPS[i].label;
  if (stage === 'done') return 'Done';
  return humanize(stage);
}

export function isActiveBuild(build) {
  return Boolean(build) && (build.status === 'queued' || build.status === 'running');
}

/**
 * Each step's state for a build: done, active, failed or upcoming.
 * @returns {Array<'done' | 'active' | 'failed' | 'upcoming'>}
 */
export function stepStates(build) {
  const states = BUILD_STEPS.map(() => 'upcoming');
  if (!build) return states;
  if (build.status === 'succeeded' || build.stage === 'done') return states.map(() => 'done');
  if (build.status === 'queued' && (!build.stage || build.stage === 'repo')) return states;
  // A stage this page does not know is shown at the first step.
  const current = Math.max(0, stepOfStage(build.stage));
  for (let i = 0; i < current; i++) states[i] = 'done';
  states[current] = build.status === 'failed' ? 'failed' : 'active';
  return states;
}

/**
 * The background build: the first build, begun when a palette is chosen and
 * given its spec only at Build with this design (spec_id "" until then). The
 * customer sees it as one quiet line, not as a build's progress.
 */
export function isBackgroundBuild(build) {
  return Boolean(build) && build.kind === 'initial' && !build.spec_id;
}

/** The spec's steps, as the page names them: none for a spec built in one go. */
/**
 * What a spec builds, in the customer's words: its kind, landing_page or
 * web_app. A spec from before kinds is a web app.
 */
export function specKindLabel(spec) {
  return spec?.kind === 'landing_page' ? 'A landing page' : 'A web app';
}

export function specSteps(spec) {
  const steps = Array.isArray(spec?.steps) ? spec.steps : [];
  return steps.length > 1 ? steps : [];
}

/** The step of the spec a build builds, from 1; 0 for a change (or a fix of one). */
export function stepOfBuild(build) {
  if (!build) return 0;
  if (build.step > 0) return build.step;
  return build.kind === 'initial' ? 1 : 0;
}

/**
 * A build's step in words, "Step 1 of 4: Browse shops"; "" where the spec has
 * no steps or the build builds none (a change).
 */
export function stepLabel(build, spec) {
  const steps = specSteps(spec);
  const n = stepOfBuild(build);
  if (!steps.length || n < 1 || n > steps.length) return '';
  const title = steps[n - 1]?.title;
  return `Step ${n} of ${steps.length}${title ? `: ${title}` : ''}`;
}

/**
 * A build of the steps after the first in one run (kind steps): its run
 * builds them task by task, each live as it goes. `task` is what it is at:
 * a step (`step`), a change the owner accepted meanwhile (`change`, with
 * `task_change_id`), or a fix of a release that failed (`fix`); none once
 * nothing is left. A steps build with a `change_id` is a change's steps run
 * instead (isChangeRun), which builds no step of the spec.
 */
export function isStepsRun(build) {
  return Boolean(build) && build.kind === 'steps' && !build.change_id;
}

/**
 * A change's steps run (kind steps, with a `change_id`): one run builds the
 * steps of the change's plan after its first, from `change_step`, each its
 * own pull request, live as it goes; it is told as a change build of the
 * step it is at.
 */
export function isChangeRun(build) {
  return Boolean(build) && build.kind === 'steps' && Boolean(build.change_id);
}

/** Whether a build makes a change: a change build, a fix of one, a change's steps run, or a steps run at a change. */
export function buildsChange(build) {
  if (!build) return false;
  if (build.kind === 'change' || (build.kind === 'fix' && build.change_id) || isChangeRun(build)) return true;
  return isStepsRun(build) && (build.task === 'change' || (build.task === 'fix' && Boolean(build.task_change_id)));
}

/**
 * Whether a build waits for credits: the orchestrator could not start it for
 * credits (its error "out_of_credits: <sentence>"). A step after the first
 * is handed back, queued, and starts by itself once credits come; a first
 * build that could not start ended failed.
 */
export function waitsForCredits(build) {
  return (
    Boolean(build) &&
    (build.status === 'failed' || build.status === 'queued') &&
    /^\s*out_of_credits:/.test(String(build.error || ''))
  );
}

/** Whether a build fixes a release that failed: a fix build, or a steps run (or a change's) at a fix. */
export function buildsFix(build) {
  return Boolean(build) && (build.kind === 'fix' || ((isStepsRun(build) || isChangeRun(build)) && build.task === 'fix'));
}

/** How many of the plan's steps a steps run has put live, with those before its first. */
export function liveStepsOf(build) {
  if (!isStepsRun(build)) return 0;
  return Math.max(Number(build.live_through) || 0, (Number(build.first_step) || 0) - 1);
}

/**
 * A steps run in words: "One run builds steps 2 to 4; step 1 of 4 is live."
 * "" for any other build, or a plan with no steps.
 */
export function stepsRunLine(build, spec) {
  const steps = specSteps(spec);
  if (!isStepsRun(build) || !steps.length) return '';
  const total = steps.length;
  const first = Number(build.first_step) || stepOfBuild(build);
  const span = first >= total ? `step ${total}` : `steps ${first} to ${total}`;
  const live = liveStepsOf(build);
  let liveWords = `steps 1 to ${live} of ${total} are live`;
  if (live >= total) liveWords = `all ${total} steps are live`;
  else if (live === 1) liveWords = `step 1 of ${total} is live`;
  return `One run builds ${span}; ${liveWords}.`;
}

/**
 * The change plan's step a build builds, in words: "Seller portal: step 2 of
 * 4"; "" for a build of no change, or a change of one step. `change` is the
 * plan the build makes (its change_id), where the page has it.
 */
export function changeStepLabel(build, change) {
  if (!change || !build) return '';
  if (change.id !== (build.change_id || build.task_change_id)) return '';
  const steps = changeSteps(change);
  if (steps.length < 2) return '';
  const n = Math.min(changeStepOfBuild(build), steps.length);
  return `${changeName(change)}: step ${n} of ${steps.length}`;
}

/** A build's kind (store.BuildKind) as the title of its progress; `change` is the plan it makes. */
export function buildTitle(build, spec, change = null) {
  const step = stepLabel(build, spec);
  const fixing = (s) => `Fixing ${s.charAt(0).toLowerCase()}${s.slice(1)}`;
  const plan = changeStepLabel(build, change);
  if (plan && !isStepsRun(build)) return buildsFix(build) ? `Fixing ${plan}` : plan;
  switch (build?.kind) {
    case 'change':
      return 'Making your change';
    case 'move_to_engine':
      return 'Moving your app to RAK’s new engine';
    case 'restore':
      return 'Going back to an earlier version';
    case 'fix':
      return step ? fixing(step) : 'Fixing your app';
    case 'steps':
      // The step, change or fix its run is at now.
      if (buildsChange(build)) return build.task === 'fix' ? 'Fixing your change' : 'Making your change';
      if (build.task === 'fix') return step ? fixing(step) : 'Fixing your app';
      return step || 'Building your app';
    default:
      return step || 'Building your app';
  }
}

const BUILDS_A_STEP = new Set(['initial', 'step', 'fix', 'steps']);

/**
 * Where each of the spec's steps is: live (a build of it, or of a later one,
 * succeeded, or a change that built it), building (the active build builds it), failed (the newest build
 * built it and failed, and nothing runs), waiting (the newest build of it
 * waits for credits), or later. Null for a spec with no steps.
 * @returns {Array<{n: number, title: string, description: string, state: 'live' | 'building' | 'failed' | 'waiting' | 'later'}> | null}
 */
export function stepsProgress(spec, builds = [], active = null) {
  const steps = specSteps(spec);
  if (!steps.length) return null;
  // A build of a step, or a steps run at one (not at a change).
  const ofSteps = (b) => b && BUILDS_A_STEP.has(b.kind) && stepOfBuild(b) > 0 && !isBackgroundBuild(b) && !buildsChange(b);
  let live = 0;
  for (const b of [...builds, active]) {
    if (!b) continue;
    // A steps run's steps are live as it puts each live, whatever it is at now.
    if (isStepsRun(b)) live = Math.max(live, liveStepsOf(b));
    else if (b.status === 'succeeded' && ofSteps(b)) live = Math.max(live, stepOfBuild(b));
    // A change whose pull request built steps ("Steps 3-5: …") put them live.
    else if (b.status === 'succeeded' && b.kind === 'change') live = Math.max(live, Number(b.live_through) || 0);
  }
  const building = isActiveBuild(active) && ofSteps(active) && (!isStepsRun(active) || active.task) ? stepOfBuild(active) : 0;
  let failed = 0;
  let waiting = 0;
  if (!isActiveBuild(active)) {
    const newest = [...builds].sort((a, b) => new Date(b.created_at || 0) - new Date(a.created_at || 0))[0];
    if (newest?.status === 'failed' && ofSteps(newest) && stepOfBuild(newest) > live) {
      if (waitsForCredits(newest)) waiting = stepOfBuild(newest);
      else failed = stepOfBuild(newest);
    }
  }
  return steps.map((s, i) => {
    const n = i + 1;
    let state = 'later';
    if (n <= live) state = 'live';
    else if (n === building) state = 'building';
    else if (n === failed) state = 'failed';
    else if (n === waiting) state = 'waiting';
    return { n, title: s.title ?? '', description: s.description ?? '', state };
  });
}

// --- The live view of a build (docs/plans/live-build.md, R2) ---------------

/**
 * The plan's steps as a build sees them: those before the one it builds are
 * live, the one it builds is building, the rest come later. A steps run's
 * live steps are those it has put live. Null for a plan of one step, or a
 * build that builds no step (a change).
 * @returns {Array<{n: number, title: string, state: 'live' | 'building' | 'later'}> | null}
 */
export function buildStepsMeter(build, spec) {
  const steps = specSteps(spec);
  if (!steps.length || !build || buildsChange(build)) return null;
  const n = stepOfBuild(build);
  if (n < 1) return null;
  const live = isStepsRun(build) ? liveStepsOf(build) : n - 1;
  const done = build.status === 'succeeded';
  return steps.map((s, i) => {
    const k = i + 1;
    let state = 'later';
    if (k <= live || (done && k <= n)) state = 'live';
    else if (k === n && isActiveBuild(build) && (!isStepsRun(build) || build.task)) state = 'building';
    return { n: k, title: s.title ?? '', state };
  });
}

/**
 * How long a build has left, in seconds, roughly: what is left of the step it
 * builds, from what the project's steps took (pace, the events API's
 * {step_seconds, step_started_at}), and for a steps run the steps after it.
 * Null where it cannot tell: no step built yet to go by, a change, a step not
 * begun, or a last step already well past what a step takes.
 */
export function timeLeft(build, spec, pace, now = Date.now()) {
  const avg = Number(pace?.step_seconds) || 0;
  const started = pace?.step_started_at ? new Date(pace.step_started_at).getTime() : NaN;
  if (!isActiveBuild(build) || avg <= 0 || !Number.isFinite(started) || buildsChange(build)) return null;
  const n = stepOfBuild(build);
  if (n < 1) return null;
  let after = 0;
  if (isStepsRun(build)) {
    if (!build.task) return null;
    after = Math.max(0, specSteps(spec).length - n);
  }
  const elapsed = Math.max(0, (now - started) / 1000);
  const left = avg - elapsed;
  // Over by half a step and more, with nothing after it: it cannot tell.
  if (after === 0 && left < -avg / 2) return null;
  return Math.max(0, left) + after * avg;
}

/** Seconds left in words, never more exact than it can be: "About 15 minutes left". */
export function timeLeftWords(seconds) {
  if (seconds == null || !Number.isFinite(seconds)) return '';
  if (seconds < 90) return 'Nearly there';
  const minutes = seconds / 60;
  if (minutes < 10) return `About ${Math.round(minutes)} minutes left`;
  if (minutes < 55) return `About ${Math.round(minutes / 5) * 5} minutes left`;
  const halves = Math.max(2, Math.round(minutes / 30));
  if (halves === 2) return 'About an hour left';
  if (halves === 3) return 'About an hour and a half left';
  if (halves % 2) return `About ${(halves - 1) / 2}½ hours left`;
  return `About ${halves / 2} hours left`;
}

/**
 * What going live is called, for the moment the preview says so: "Step 2 is
 * live", "Your change is live", "Your app is live". A change plan's step is
 * its step of the plan (`changeStep` of `changeSteps`).
 */
export function liveMomentWords({ step = 0, change = false, spec = null, changeStep = 0, changeSteps: ofSteps = 0 } = {}) {
  if (change) {
    if (ofSteps > 1 && changeStep > 0 && changeStep < ofSteps) return `Step ${changeStep} of ${ofSteps} is live`;
    return 'Your change is live';
  }
  if (step > 0 && specSteps(spec).length) return `Step ${step} is live`;
  return 'Your app is live';
}

/** What the build does now, for the feed's line when the builder says nothing. */
export function stageNowWords(build) {
  if (!isActiveBuild(build)) return '';
  if (build.status === 'queued' && (!build.stage || build.stage === 'repo')) return 'Waiting for a builder';
  switch (build.stage) {
    case 'repo':
      return 'Setting up your project';
    case 'app':
    case 'builder':
      return 'Getting the builder ready';
    case 'go':
      return 'Handing your plan to the builder';
    case 'run':
      return 'The builder is starting';
    case 'pull_request':
    case 'merge':
      return 'Checking what it built';
    case 'release':
      return 'Putting it live';
    case 'smoke':
      return 'Testing it live';
    default:
      return '';
  }
}
