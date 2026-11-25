// What the backend's states are called on screen.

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
  { key: 'repository', label: 'Making your repository', stages: ['repo'] },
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
 * nothing is left.
 */
export function isStepsRun(build) {
  return Boolean(build) && build.kind === 'steps';
}

/** Whether a build makes a change: a change build, a fix of one, or a steps run at one. */
export function buildsChange(build) {
  if (!build) return false;
  if (build.kind === 'change' || (build.kind === 'fix' && build.change_id)) return true;
  return isStepsRun(build) && (build.task === 'change' || (build.task === 'fix' && Boolean(build.task_change_id)));
}

/** Whether a build fixes a release that failed: a fix build, or a steps run at a fix. */
export function buildsFix(build) {
  return Boolean(build) && (build.kind === 'fix' || (isStepsRun(build) && build.task === 'fix'));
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

/** A build's kind (store.BuildKind) as the title of its progress. */
export function buildTitle(build, spec) {
  const step = stepLabel(build, spec);
  const fixing = (s) => `Fixing ${s.charAt(0).toLowerCase()}${s.slice(1)}`;
  switch (build?.kind) {
    case 'change':
      return 'Making your change';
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
 * succeeded), building (the active build builds it), failed (the newest build
 * built it and failed, and nothing runs), or later. Null for a spec with no
 * steps.
 * @returns {Array<{n: number, title: string, description: string, state: 'live' | 'building' | 'failed' | 'later'}> | null}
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
  }
  const building = isActiveBuild(active) && ofSteps(active) && (!isStepsRun(active) || active.task) ? stepOfBuild(active) : 0;
  let failed = 0;
  if (!isActiveBuild(active)) {
    const newest = [...builds].sort((a, b) => new Date(b.created_at || 0) - new Date(a.created_at || 0))[0];
    if (newest?.status === 'failed' && ofSteps(newest) && stepOfBuild(newest) > live) failed = stepOfBuild(newest);
  }
  return steps.map((s, i) => {
    const n = i + 1;
    let state = 'later';
    if (n <= live) state = 'live';
    else if (n === building) state = 'building';
    else if (n === failed) state = 'failed';
    return { n, title: s.title ?? '', description: s.description ?? '', state };
  });
}
