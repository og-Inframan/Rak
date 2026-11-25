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

/** A build's kind (store.BuildKind) as the title of its progress. */
export function buildTitle(build, spec) {
  const step = stepLabel(build, spec);
  switch (build?.kind) {
    case 'change':
      return 'Making your change';
    case 'fix':
      return step ? `Fixing ${step.charAt(0).toLowerCase()}${step.slice(1)}` : 'Fixing your app';
    default:
      return step || 'Building your app';
  }
}

const BUILDS_A_STEP = new Set(['initial', 'step', 'fix']);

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
  const ofSteps = (b) => b && BUILDS_A_STEP.has(b.kind) && stepOfBuild(b) > 0 && !isBackgroundBuild(b);
  let live = 0;
  for (const b of builds) {
    if (b.status === 'succeeded' && ofSteps(b)) live = Math.max(live, stepOfBuild(b));
  }
  const building = isActiveBuild(active) && ofSteps(active) ? stepOfBuild(active) : 0;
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
