import { useEffect, useRef, useState } from 'react';
import { getBuildEvents } from '../../api/rak.js';
import Icon, { Spinner } from '../../components/Icon.jsx';
import { Button, Card, ErrorNote } from '../../components/ui.jsx';
import { clock, duration } from '../../lib/format.js';
import {
  BUILD_STEPS,
  buildTitle,
  buildsFix,
  isActiveBuild,
  isStepsRun,
  liveStepsOf,
  stageLabel,
  stepOfStage,
  stepsRunLine,
  stepStates,
} from '../../lib/words.js';

export const POLL_MS = 3000;
const SHOWN_EVENTS = 8;

function StepIcon({ state }) {
  if (state === 'done') return <Icon name="check" size={14} />;
  if (state === 'failed') return <Icon name="x" size={14} />;
  if (state === 'active') return <Spinner size={14} />;
  return null;
}

const STATE_WORDS = { done: 'done', active: 'in progress', failed: 'failed', upcoming: 'not started' };

/**
 * A build's progress: which step of the plan it builds ("Step 1 of 4: Browse
 * shops"), its stages in words and the lines it has written. While the build
 * is queued or running it asks for what is new every 3 seconds; once it has
 * ended it asks no more and says so (onFinished).
 *
 * A steps run (one run builds the steps after the first, each live as it
 * goes) is named by the step, change or fix it is at now, and says how many
 * steps are live; each time one more goes live it says so (onProgress, with
 * the build as it is now), so the page can show the steps live in turn.
 */
export default function BuildProgress({ projectId, build: initial, spec = null, onFinished, onProgress, pollMs = POLL_MS, title }) {
  const [build, setBuild] = useState(initial);
  const [events, setEvents] = useState([]);
  const [error, setError] = useState(null);
  const [loaded, setLoaded] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const after = useRef(0);
  const finished = useRef(onFinished);
  finished.current = onFinished;
  const progressed = useRef(onProgress);
  progressed.current = onProgress;
  const liveSeen = useRef(liveStepsOf(initial));

  // The build is followed by its ID: a parent that renders again with a newer
  // copy of it does not start the polling over.
  useEffect(() => {
    let stopped = false;
    let timer = null;
    const wasActive = isActiveBuild(initial);

    const tick = async () => {
      let ended = false;
      try {
        const answer = await getBuildEvents(projectId, initial.id, after.current);
        if (stopped) return;
        const next = answer.build ?? initial;
        setBuild(next);
        if (isStepsRun(next) && liveStepsOf(next) > liveSeen.current) {
          // One more of the run's steps is live.
          liveSeen.current = liveStepsOf(next);
          progressed.current?.(next);
        }
        if (answer.events.length) {
          setEvents((list) => {
            const seen = new Set(list.map((e) => e.id));
            return [...list, ...answer.events.filter((e) => !seen.has(e.id))];
          });
          after.current = Math.max(after.current, ...answer.events.map((e) => Number(e.id) || 0));
        }
        setError(null);
        setLoaded(true);
        ended = !isActiveBuild(next);
        if (ended && wasActive) finished.current?.(next);
      } catch (err) {
        if (stopped) return;
        if (err?.status === 401) return; // signed out: the sign-in page takes over
        setError(err);
        setLoaded(true);
      }
      if (!stopped && !ended) timer = setTimeout(tick, pollMs);
    };

    tick();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [projectId, initial.id, pollMs]);

  const states = stepStates(build);
  const active = isActiveBuild(build);
  const currentStep = stepOfStage(build?.stage);
  const latest = events[events.length - 1];
  const shown = showAll ? events : events.slice(-SHOWN_EVENTS);
  const started = build?.started_at || build?.created_at;
  const elapsed = started ? duration(started, build?.finished_at || Date.now()) : '';

  const later = build?.kind === 'step' || isStepsRun(build);
  const run = stepsRunLine(build, spec);
  let summary;
  if (build?.status === 'queued') summary = 'Waiting for a builder to pick it up.';
  else if (active) summary = `Running for ${elapsed || 'under a minute'}.${later ? ' Your app stays live meanwhile.' : ''}`;
  else if (build?.status === 'succeeded') summary = elapsed ? `Finished in ${elapsed}.` : 'Finished.';
  else if (build?.status === 'failed') summary = 'It stopped before it finished.';
  if (summary && run) summary = `${run} ${summary}`;

  return (
    <Card className="build-card" aria-labelledby={`build-${build?.id}-title`}>
      <div className="card-head">
        <div>
          <h2 id={`build-${build?.id}-title`} className="card-title">
            {title ?? buildTitle(build, spec)}
          </h2>
          {summary ? <p className="card-sub">{summary}</p> : null}
        </div>
        {build?.attempt > 1 ? <span className="pill">Try {build.attempt}</span> : null}
      </div>

      {buildsFix(build) && active ? (
        <p className="note note-info">The release didn’t pass its checks, so the builder is fixing it.</p>
      ) : null}

      <ol className="timeline" aria-label="Build steps">
        {BUILD_STEPS.map((step, i) => (
          <li key={step.key} className={`timeline-step is-${states[i]}`}>
            <span className="timeline-dot">
              <StepIcon state={states[i]} />
            </span>
            <div className="timeline-text">
              <span className="timeline-label">
                {step.label}
                <span className="visually-hidden">: {STATE_WORDS[states[i]]}</span>
              </span>
              {i === currentStep && states[i] === 'active' && latest && stepOfStage(latest.stage) === i ? (
                <span className="timeline-latest">{latest.message}</span>
              ) : null}
            </div>
          </li>
        ))}
      </ol>

      <p className="visually-hidden" role="status">
        {active && currentStep >= 0
          ? `${BUILD_STEPS[currentStep].label}.`
          : build?.status === 'succeeded'
            ? 'The build finished.'
            : ''}
      </p>

      {error ? (
        <ErrorNote error={error} compact title={active ? 'Couldn’t get the latest progress. Trying again.' : undefined} />
      ) : null}

      {events.length ? (
        <div className="build-log">
          <div className="build-log-head">
            <h3>What’s happened</h3>
            {events.length > SHOWN_EVENTS ? (
              <Button variant="ghost" size="sm" onClick={() => setShowAll((v) => !v)} aria-expanded={showAll}>
                {showAll ? 'Show fewer' : `Show all ${events.length}`}
              </Button>
            ) : null}
          </div>
          <ol className="build-events">
            {shown.map((event) => (
              <li key={event.id}>
                <time dateTime={event.at}>{clock(event.at)}</time>
                <span className="build-event-stage">{stageLabel(event.stage)}</span>
                <span className="build-event-text">{event.message}</span>
              </li>
            ))}
          </ol>
        </div>
      ) : !loaded ? null : active ? (
        <p className="muted small">Progress will appear here as the build goes.</p>
      ) : null}
    </Card>
  );
}
