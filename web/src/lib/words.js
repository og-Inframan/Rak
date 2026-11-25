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
 */
export const BUILD_STEPS = [
  { key: 'repository', label: 'Making your repository', stages: ['repo'] },
  { key: 'hosting', label: 'Setting up hosting', stages: ['app', 'builder'] },
  { key: 'writing', label: 'Writing your app', stages: ['run'] },
  { key: 'checking', label: 'Checking it', stages: ['pull_request', 'merge'] },
  { key: 'publishing', label: 'Publishing', stages: ['release'] },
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

/** A build's kind (store.BuildKind) as the title of its progress. */
export function buildTitle(build) {
  switch (build?.kind) {
    case 'change':
      return 'Making your change';
    case 'fix':
      return 'Fixing your app';
    default:
      return 'Building your app';
  }
}
