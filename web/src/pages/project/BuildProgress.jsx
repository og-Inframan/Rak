import { useEffect, useRef, useState } from 'react';
import { getBuildEvents } from '../../api/rak.js';
import Icon, { Spinner } from '../../components/Icon.jsx';
import SdlcLoop from '../../components/SdlcLoop.jsx';
import { Button, Card, ErrorNote } from '../../components/ui.jsx';
import { clock, duration } from '../../lib/format.js';
import { changeStepOfBuild, changeSteps, planProgress } from '../../lib/changes.js';
import { loopStatesOf } from '../../lib/loop.js';
import {
  BUILD_STEPS,
  buildStepsMeter,
  buildTitle,
  buildsChange,
  changeStepLabel,
  buildsFix,
  isActiveBuild,
  isChangeRun,
  isStepsRun,
  liveMomentWords,
  liveStepsOf,
  stageLabel,
  stageNowWords,
  stepOfBuild,
  stepOfStage,
  stepsRunLine,
  stepStates,
  timeLeft,
  timeLeftWords,
  waitsForCredits,
} from '../../lib/words.js';
import { BuildPreview, LiveFeed, mergeFeed } from './LiveBuild.jsx';

export const POLL_MS = 3000;
const SHOWN_EVENTS = 8;
/** How long the preview says a step went live. */
export const MOMENT_MS = 5000;
/** A line of the build's events that says something went live. */
const WENT_LIVE = /\bis live at\b/;

function StepIcon({ state }) {
  if (state === 'done') return <Icon name="check" size={14} />;
  if (state === 'failed') return <Icon name="x" size={14} />;
  if (state === 'active') return <Spinner size={14} />;
  return null;
}

const STATE_WORDS = { done: 'done', active: 'in progress', failed: 'failed', upcoming: 'not started' };

/** The plan's steps as a strip of lights: lit for live, pulsing for the one being built. */
function StepsMeter({ steps, label = "Your plan's steps" }) {
  const live = steps.filter((s) => s.state === 'live').length;
  const building = steps.find((s) => s.state === 'building');
  const words = building
    ? `Step ${building.n} of ${steps.length}`
    : live === steps.length
      ? `All ${steps.length} steps live`
      : `${live} of ${steps.length} steps live`;
  return (
    <div className="lb-steps">
      <ol className="lb-steps-bar" aria-label={`${label}: ${live} of ${steps.length} live`}>
        {steps.map((s) => (
          <li key={s.n} className={`lb-step is-${s.state}`} title={s.title || undefined}>
            <span className="visually-hidden">
              Step {s.n}
              {s.title ? `, ${s.title}` : ''}: {s.state === 'live' ? 'live' : s.state === 'building' ? 'being built' : 'later'}
            </span>
          </li>
        ))}
      </ol>
      <span className="lb-steps-words" aria-hidden="true">
        {words}
      </span>
    </div>
  );
}

/**
 * A change plan's steps as a build of one of them sees them: live as the api
 * says, the one it builds being built, the rest later. Null for a build of
 * no change plan.
 */
export function changeStepsMeter(build, change) {
  if (!changeStepLabel(build, change)) return null;
  const n = changeStepOfBuild(build);
  const done = build.status === 'succeeded';
  return planProgress(change).map((s) => {
    let state = 'later';
    if (s.state === 'live' || (done && s.n === n)) state = 'live';
    else if (s.n === n && isActiveBuild(build)) state = 'building';
    return { n: s.n, title: s.title, state };
  });
}

/**
 * A build's progress: which step of the plan it builds ("Step 1 of 4: Browse
 * shops"), its stages in words and the lines it has written. While the build
 * is queued or running it asks for what is new every 3 seconds; once it has
 * ended it asks no more and says so (onFinished).
 *
 * While it is built, its live view: a phone showing the design being built,
 * or the app itself once a version is live, loaded again as each step goes
 * live with a moment that says so, held in the loop RAK builds each step in
 * (plan, design, code, test, release, check live: SdlcLoop.jsx), the stage
 * it is at lit; under the phone, in the loop's middle, what the builder does
 * now, in the customer's words (its live feed, played out a second or so
 * apart); and how far through the plan's steps it is, with roughly how long
 * is left. On a phone it all fits on one screen.
 *
 * A steps run (one run builds the steps after the first, each live as it
 * goes) is named by the step, change or fix it is at now, and says how many
 * steps are live; each time one more goes live it says so (onProgress, with
 * the build as it is now), so the page can show the steps live in turn.
 *
 * `compact` is the build on the project's home screen: its title (which
 * says the step of the plan), how far through it is, what it is doing now
 * and roughly how long is left, with `more` (the way to the whole of it)
 * under them. It is the same card, followed as it is in full: the page
 * switches between the two without starting the polling over.
 */
export default function BuildProgress({
  projectId,
  build: initial,
  spec = null,
  change = null,
  onFinished,
  onProgress,
  pollMs = POLL_MS,
  title,
  compact = false,
  more = null,
}) {
  const [build, setBuild] = useState(initial);
  const [events, setEvents] = useState([]);
  const [error, setError] = useState(null);
  const [loaded, setLoaded] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const [feed, setFeed] = useState([]);
  const [view, setView] = useState({ pace: {}, liveURL: '', liveFrame: false });
  const [reload, setReload] = useState(0);
  const [moment, setMoment] = useState(null);
  const [now, setNow] = useState(() => Date.now());
  const after = useRef(0);
  const activityAfter = useRef(0);
  const finished = useRef(onFinished);
  finished.current = onFinished;
  const progressed = useRef(onProgress);
  progressed.current = onProgress;
  const liveSeen = useRef(liveStepsOf(initial));
  const specRef = useRef(spec);
  specRef.current = spec;
  const changeRef = useRef(change);
  changeRef.current = change;

  // The build is followed by its ID: a parent that renders again with a newer
  // copy of it does not start the polling over.
  useEffect(() => {
    let stopped = false;
    let timer = null;
    let first = true;
    let liveURL = '';
    const wasActive = isActiveBuild(initial);

    // Something went live: the preview loads the app again, and says so,
    // once for each thing that went live however many reads say it.
    const told = new Set();
    const wentLive = (key, words) => {
      if (told.has(key)) return;
      told.add(key);
      setReload((n) => n + 1);
      setMoment({ key: `${key}-${Date.now()}`, words });
    };

    const tick = async () => {
      let ended = false;
      try {
        const answer = await getBuildEvents(projectId, initial.id, after.current, { activityAfter: activityAfter.current });
        if (stopped) return;
        const next = answer.build ?? initial;
        setBuild(next);
        if (isStepsRun(next) && liveStepsOf(next) > liveSeen.current) {
          // One more of the run's steps is live.
          liveSeen.current = liveStepsOf(next);
          progressed.current?.(next);
          wentLive(`step-${liveSeen.current}`, liveMomentWords({ step: liveSeen.current, spec: specRef.current }));
        }
        if (!first) {
          for (const e of answer.events) {
            const said = e.message ?? '';
            if (!WENT_LIVE.test(said)) continue;
            if (/^The change\b/.test(said) || (!isStepsRun(next) && buildsChange(next))) {
              // A step of a change plan is told as its step: "Step 2 of 4 is live".
              // A change's steps run may be at its next step by the time its
              // line is read: the line says which went live.
              const plan = changeStepLabel(next, changeRef.current) ? changeRef.current : null;
              const named = /\bstep (\d+) of (\d+)\b/.exec(said);
              wentLive(
                `change-${e.id}`,
                liveMomentWords({
                  change: true,
                  changeStep: plan ? (isChangeRun(next) && named ? Number(named[1]) : changeStepOfBuild(next)) : 0,
                  changeSteps: plan ? changeSteps(plan).length : 0,
                }),
              );
            } else if (!isStepsRun(next)) {
              // A steps run's steps are told by what it has put live, above.
              wentLive(`step-${stepOfBuild(next)}`, liveMomentWords({ step: stepOfBuild(next), spec: specRef.current }));
            }
          }
          if (answer.liveURL && !liveURL && !buildsChange(next)) {
            // The app's first version is live: its address has come.
            wentLive(`step-${stepOfBuild(next)}`, liveMomentWords({ step: stepOfBuild(next), spec: specRef.current }));
          }
        }
        liveURL = answer.liveURL || liveURL;
        first = false;
        if (answer.events.length) {
          setEvents((list) => {
            const seen = new Set(list.map((e) => e.id));
            return [...list, ...answer.events.filter((e) => !seen.has(e.id))];
          });
          after.current = Math.max(after.current, ...answer.events.map((e) => Number(e.id) || 0));
        }
        if (answer.activity.length) {
          setFeed((list) => mergeFeed(list, answer.activity));
          activityAfter.current = Math.max(activityAfter.current, ...answer.activity.map((a) => Number(a.id) || 0));
        }
        setView((v) =>
          v.liveURL === answer.liveURL &&
          v.liveFrame === answer.liveFrame &&
          v.pace.step_seconds === answer.pace.step_seconds &&
          v.pace.step_started_at === answer.pace.step_started_at
            ? v
            : { pace: answer.pace, liveURL: answer.liveURL, liveFrame: answer.liveFrame },
        );
        setNow(Date.now());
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

  // The moment a step went live is said for a while, then lets the app be.
  useEffect(() => {
    if (!moment) return undefined;
    const t = setTimeout(() => setMoment(null), MOMENT_MS);
    return () => clearTimeout(t);
  }, [moment]);

  const states = stepStates(build);
  // A step handed back for credits is queued, not being built: it says so, and starts by itself.
  const waiting = waitsForCredits(build);
  const active = isActiveBuild(build) && !waiting;
  const currentStep = stepOfStage(build?.stage);
  const latest = events[events.length - 1];
  const shown = showAll ? events : events.slice(-SHOWN_EVENTS);
  const started = build?.started_at || build?.created_at;
  const elapsed = started ? duration(started, build?.finished_at || now) : '';

  const later = build?.kind === 'step' || isStepsRun(build) || buildsChange(build);
  const run = stepsRunLine(build, spec);
  let summary;
  if (waiting) {
    const why = String(build.error || '').replace(/^\s*out_of_credits:\s*/, '').trim();
    summary = `Waiting for credits${why ? `: ${why}` : '.'} It starts by itself once they come.`;
  } else if (build?.status === 'queued') summary = 'Waiting for a builder to pick it up.';
  else if (active) summary = `Running for ${elapsed || 'under a minute'}.${later ? ' Your app stays live meanwhile.' : ''}`;
  else if (build?.status === 'succeeded') summary = elapsed ? `Finished in ${elapsed}.` : 'Finished.';
  else if (build?.status === 'failed') summary = 'It stopped before it finished.';
  if (summary && run) summary = `${run} ${summary}`;

  const planMeter = active ? buildStepsMeter(build, spec) : null;
  const changeMeter = active && !planMeter ? changeStepsMeter(build, change) : null;
  const meter = planMeter ?? changeMeter;
  const left = active ? timeLeftWords(timeLeft(build, spec, view.pace, now)) : '';
  // The builder writes during the run; at every other stage of a build being
  // made, the feed's current line is the stage's own.
  const writing = active && build?.stage === 'run';
  const stageNow = active && (!writing || !feed.length) ? stageNowWords(build) : '';

  if (compact) {
    const said = active && writing && feed.length ? feed[feed.length - 1]?.words : '';
    const line = stageNow || said || (latest && stepOfStage(latest.stage) === currentStep ? latest.message : '');
    return (
      <Card className="build-card is-compact" aria-labelledby={`build-${build?.id}-title`}>
        <div className="card-head">
          <div>
            <h2 id={`build-${build?.id}-title`} className="card-title">
              {title ?? buildTitle(build, spec, change)}
            </h2>
            {summary ? <p className="card-sub">{summary}</p> : null}
          </div>
          {build?.attempt > 1 ? <span className="pill">Try {build.attempt}</span> : null}
        </div>

        <div className="build-mini">
          <ol className="build-mini-bar" aria-label="Build steps">
            {BUILD_STEPS.map((step, i) => (
              <li key={step.key} className={`build-mini-step is-${states[i]}`}>
                <span className="visually-hidden">
                  {step.label}: {STATE_WORDS[states[i]]}
                </span>
              </li>
            ))}
          </ol>
          {active && currentStep >= 0 ? (
            <p className="build-mini-now">
              <Spinner size={13} />
              <span className="build-mini-label">{BUILD_STEPS[currentStep].label}</span>
              {left ? <span className="build-mini-left">{left}</span> : null}
              {line ? <span className="build-mini-line">{line}</span> : null}
            </p>
          ) : null}
        </div>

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
        {more}
      </Card>
    );
  }

  return (
    <Card className="build-card" aria-labelledby={`build-${build?.id}-title`}>
      <div className="card-head">
        <div>
          <h2 id={`build-${build?.id}-title`} className="card-title">
            {title ?? buildTitle(build, spec, change)}
          </h2>
          {summary ? <p className="card-sub">{summary}</p> : null}
        </div>
        {build?.attempt > 1 ? <span className="pill">Try {build.attempt}</span> : null}
      </div>

      {meter || left ? (
        <div className="lb-progress">
          {meter ? <StepsMeter steps={meter} label={changeMeter ? 'Your change’s steps' : undefined} /> : null}
          {left ? <p className="lb-left">{left}</p> : null}
        </div>
      ) : null}

      {buildsFix(build) && active ? (
        <p className="note note-info">The release didn’t pass its checks, so the builder is fixing it.</p>
      ) : null}

      {active ? (
        <div className="lb-view has-loop">
          <div className="lb-view-in">
            <SdlcLoop states={loopStatesOf(build)} label="How RAK builds this step" fitScreen>
              <BuildPreview
                projectId={projectId}
                spec={spec}
                liveURL={view.liveURL}
                liveFrame={view.liveFrame}
                reload={reload}
                moment={moment}
              />
              <LiveFeed lines={feed} loaded={loaded} current={writing} now={stageNow} />
            </SdlcLoop>
          </div>
        </div>
      ) : feed.length ? (
        <div className="lb-view is-past">
          <div className="lb-view-in">
            <LiveFeed lines={feed} loaded={loaded} label="What the builder did" />
          </div>
        </div>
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
