/**
 * The loop RAK builds each step of an app in (its SDLC): plan it, design it,
 * code it, test it, release it, check it live, and round again for the next
 * step. Shown as an ellipse around the app being built (SdlcLoop.jsx), and
 * on the landing page.
 */
export const LOOP = [
  { key: 'plan', label: 'Plan', words: 'Turns your idea into steps' },
  { key: 'design', label: 'Design', words: 'The look you pick' },
  { key: 'code', label: 'Code', words: 'Writes the frontend, backend and database' },
  { key: 'test', label: 'Test', words: 'Runs its tests and checks each screen' },
  { key: 'release', label: 'Release', words: 'Puts it live on its own servers' },
  { key: 'check', label: 'Check live', words: 'Tries the live app, then starts the next step' },
];

/** The loop's stage a build's stage is at: its index in LOOP. */
export function loopIndexOfStage(stage) {
  switch (stage) {
    case 'pull_request':
    case 'merge':
      return 3;
    case 'release':
      return 4;
    case 'smoke':
      return 5;
    default:
      // Queued, the repository, the builder getting ready, and the builder
      // writing are all its coding.
      return 2;
  }
}

/**
 * Each stage of the loop for a build: done, active, failed or upcoming. The
 * plan and the design come before any build, so they are done.
 * @returns {Array<'done' | 'active' | 'failed' | 'upcoming'>}
 */
export function loopStatesOf(build) {
  if (!build) return LOOP.map(() => 'upcoming');
  if (build.status === 'succeeded' || build.stage === 'done') return LOOP.map(() => 'done');
  const at = loopIndexOfStage(build.stage);
  return LOOP.map((_, i) => {
    if (i < at) return 'done';
    if (i > at) return 'upcoming';
    return build.status === 'failed' ? 'failed' : 'active';
  });
}

/** The loop's states with `at` as the stage being done: for the landing page's demonstration. */
export function loopStatesAt(at) {
  return LOOP.map((_, i) => (i < at ? 'done' : i === at ? 'active' : 'upcoming'));
}
