import { useCallback, useEffect, useId, useState } from 'react';
import { listChanges } from '../../api/rak.js';
import Icon, { Spinner } from '../../components/Icon.jsx';
import Markdown from '../../components/Markdown.jsx';
import { Badge, Card, ErrorNote } from '../../components/ui.jsx';
import {
  STEP_WORDS,
  changeName,
  isPlan,
  liveWhen,
  planProgress,
  planStanding,
  wasAccepted,
} from '../../lib/changes.js';
import { safeHref } from '../../lib/format.js';
import { dayWords } from '../../lib/plans.js';
import '../../styles/apps.css';

/** The dot of a step: a tick once live, a ring while built, its number otherwise. */
function StepDot({ step }) {
  let inner = step.n;
  if (step.state === 'live') inner = <Icon name="check" size={12} />;
  else if (step.state === 'failed') inner = <Icon name="x" size={12} />;
  else if (step.state === 'building') inner = <Spinner size={11} />;
  else if (step.state === 'waiting_credits') inner = <Icon name="pause" size={12} />;
  return (
    <span className="plan-step-dot" aria-hidden="true">
      {inner}
    </span>
  );
}

/** Where a step is, when it went live and what changed: the line under its title. */
function StepMeta({ step }) {
  const href = safeHref(step.prURL);
  const when = step.state === 'live' ? liveWhen(step.liveAt) : '';
  return (
    <p className="plan-step-meta">
      <span className="plan-step-state">{STEP_WORDS[step.state] ?? STEP_WORDS.pending}</span>
      {when ? (
        <>
          <span aria-hidden="true"> · </span>
          <time dateTime={step.liveAt}>{when}</time>
        </>
      ) : null}
      {href ? (
        <>
          <span aria-hidden="true"> · </span>
          <a className="plan-step-pr" href={href} target="_blank" rel="noopener noreferrer">
            See what changed
            <span className="visually-hidden"> in step {step.n}</span>
            <Icon name="external" size={12} />
          </a>
        </>
      ) : null}
    </p>
  );
}

function PlanStep({ step, showState, showErrors }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const title = step.title || `Step ${step.n}`;
  const words = step.description.trim();
  return (
    <li className={`plan-step is-${step.state}${showState ? ' shows-state' : ''}`}>
      <StepDot step={step} />
      <div className="plan-step-text">
        {words ? (
          <button
            type="button"
            className="plan-step-toggle"
            aria-expanded={open}
            aria-controls={id}
            onClick={() => setOpen((v) => !v)}
          >
            <span className="plan-step-title">
              <span className="visually-hidden">Step {step.n}: </span>
              {title}
            </span>
            <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
          </button>
        ) : (
          <span className="plan-step-title">
            <span className="visually-hidden">Step {step.n}: </span>
            {title}
          </span>
        )}
        {showState ? <StepMeta step={step} /> : null}
        {words ? (
          <div id={id} className="plan-step-desc" hidden={!open}>
            {open ? <Markdown>{words}</Markdown> : null}
          </div>
        ) : null}
        {showState && showErrors && step.state === 'failed' && step.error ? <p className="plan-step-error">{step.error}</p> : null}
      </div>
    </li>
  );
}

/**
 * A change plan's steps on a wire, numbered, each title opening what the
 * step does (folded, so the list stays short on a phone). With `showState`,
 * each says where it is (live, being built, waiting for credits, later, or
 * didn't make it), when it went live, and what changed; with `showErrors`,
 * why a step that failed didn't make it (where nothing beside it says so).
 */
export function PlanSteps({ steps, showState = false, showErrors = true, label }) {
  return (
    <ol className="plan-steps" aria-label={label}>
      {steps.map((step) => (
        <PlanStep key={step.n} step={step} showState={showState} showErrors={showErrors} />
      ))}
    </ol>
  );
}

/** How many apps a plan gives the project besides its main one: "One more app", "2 more apps". */
export function moreAppsWords(n) {
  return n === 1 ? 'One more app' : `${n} more apps`;
}

/**
 * The apps a spec gives the project, or a change adds or renames
 * (docs/plans/several-apps.md): each its title, the word its address begins
 * with, who it is for and, once a release gave it one, its address. Shown
 * under the steps; nothing for a plan of none.
 */
export function PlanApps({ apps, title, note }) {
  const id = useId();
  const list = Array.isArray(apps) ? apps.filter((a) => a?.name) : [];
  if (!list.length) return null;
  return (
    <div className="plan-apps">
      <h3 id={`${id}-apps`} className="spec-steps-title">
        {title ?? moreAppsWords(list.length)}
      </h3>
      <ul className="plan-apps-list" aria-labelledby={`${id}-apps`}>
        {list.map((app) => {
          const href = safeHref(app.url);
          return (
            <li key={app.name} className="plan-app">
              <span className="plan-app-icon" aria-hidden="true">
                <Icon name="phone" size={14} />
              </span>
              <div className="plan-app-text">
                <span className="plan-app-title">
                  {app.title || app.name}
                  {app.title ? (
                    <>
                      {' '}
                      <span className="plan-app-name">{app.name}</span>
                    </>
                  ) : null}
                </span>
                {app.for ? <span className="plan-app-for">{app.for}</span> : null}
                {href ? (
                  <a className="plan-app-url" href={href} target="_blank" rel="noopener noreferrer">
                    Open {app.title || app.name}
                    <Icon name="external" size={12} />
                  </a>
                ) : null}
              </div>
            </li>
          );
        })}
      </ul>
      {note ? <p className="muted small plan-apps-note">{note}</p> : null}
    </div>
  );
}

/** When a plan was accepted (or asked for, where the api says no more), in words. */
function whenWords(change) {
  if (change.accepted_at) return `Accepted ${dayWords(change.accepted_at)}`;
  const day = dayWords(change.created_at);
  return day ? `Asked for on ${day}` : '';
}

function PlanEntry({ change, amended, startOpen }) {
  const id = useId();
  const [open, setOpen] = useState(startOpen);
  const steps = planProgress(change);
  const standing = planStanding(change, steps);
  const plan = isPlan(change);
  const only = steps[0];
  const meta = [whenWords(change), plan ? `${steps.length} steps` : ''].filter(Boolean).join(' · ');
  const onlyWhen = !plan && only?.state === 'live' ? liveWhen(only.liveAt) : '';
  const onlyPR = !plan ? safeHref(only?.prURL) : null;
  return (
    <li className="change-plan" aria-labelledby={`${id}-title`}>
      <div className="change-plan-head">
        <h3 id={`${id}-title`} className="change-plan-title">
          {changeName(change)}
        </h3>
        <Badge tone={standing.tone}>{standing.words}</Badge>
      </div>
      {meta || onlyWhen ? (
        <p className="change-plan-meta">
          {meta}
          {onlyWhen ? (
            <>
              {meta ? <span aria-hidden="true"> · </span> : null}
              Live <time dateTime={only.liveAt}>{onlyWhen}</time>
            </>
          ) : null}
          {onlyPR ? (
            <>
              <span aria-hidden="true"> · </span>
              <a className="plan-step-pr" href={onlyPR} target="_blank" rel="noopener noreferrer">
                See what changed
                <Icon name="external" size={12} />
              </a>
            </>
          ) : null}
        </p>
      ) : null}
      {change.amends ? (
        <p className="change-plan-amends">
          New steps for {amended ? changeName(amended) : 'the change before it'}, in place of those not built yet.
        </p>
      ) : null}
      {plan ? (
        <>
          <button type="button" className="disclosure change-plan-toggle" aria-expanded={open} aria-controls={id} onClick={() => setOpen((v) => !v)}>
            <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
            {open ? 'Hide its steps' : `Show its ${steps.length} steps`}
          </button>
          <div id={id} hidden={!open}>
            {open ? (
              <>
                <PlanSteps steps={steps} showState label={`${changeName(change)}: its steps`} />
                <PlanApps apps={change.apps} title="Its apps" />
              </>
            ) : null}
          </div>
        </>
      ) : (
        <PlanApps apps={change.apps} title="Its apps" />
      )}
    </li>
  );
}

/**
 * The project's change plans, newest first (GET /api/projects/:id/changes),
 * read again whenever `key` changes: as a plan is accepted, a step goes live
 * or a build ends. Read only while `enabled` (a live app, or one with a
 * change). `list` is null until read.
 */
export function useChangePlans(projectId, { enabled = true, key = '' } = {}) {
  const [state, setState] = useState({ list: null, error: null, for: projectId });
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    if (!enabled || !projectId) return undefined;
    let live = true;
    listChanges(projectId).then(
      (list) => {
        if (live) setState({ list, error: null, for: projectId });
      },
      (error) => {
        if (!live || error?.status === 401) return;
        setState((s) => ({ list: s.for === projectId ? s.list : null, error, for: projectId }));
      },
    );
    return () => {
      live = false;
    };
  }, [projectId, enabled, key, nonce]);

  const reload = useCallback(() => setNonce((n) => n + 1), []);
  const mine = state.for === projectId;
  return { list: mine ? state.list : null, error: mine ? state.error : null, reload };
}

/**
 * The history as it is shown: the plans read, each replaced by the project's
 * newest change where that is fresher, and only those ever built from
 * (accepted, built, or stopped part way), newest first. `hide` is the plan
 * the change card shows, left out here.
 */
export function plansShown(list, change = null, hide = null) {
  const out = Array.isArray(list) ? [...list] : [];
  if (change?.id) {
    const at = out.findIndex((c) => c.id === change.id);
    if (at >= 0) out[at] = { ...out[at], ...change };
    else out.unshift(change);
  }
  return out.filter((c) => c && wasAccepted(c) && c.id !== hide);
}

/**
 * What has been built since the app went live: each change plan, newest
 * first, its title, when it was accepted, how it stands, and its steps, each
 * with where it is and when it went live. The newest is open; the rest fold
 * to a line, so the card is easy to scan on a phone. Nothing is shown while
 * there is none.
 */
export default function ChangePlans({ plans, all = plans, error = null, onRetry }) {
  // Nothing read yet, or nothing built since: no card. A history that didn't load is said beside what is known.
  if (!plans.length) return null;
  const byID = new Map(all.map((c) => [c.id, c]));
  return (
    <Card className="change-plans-card" aria-labelledby="change-plans-title">
      <div className="card-head">
        <span className="card-kicker">
          <Icon name="spark" size={14} />
          Since your app went live
        </span>
      </div>
      <h2 id="change-plans-title" className="card-title">
        Your changes
      </h2>
      <ol className="change-plans" aria-label="Your changes, newest first">
        {plans.map((change, i) => (
          <PlanEntry key={change.id} change={change} amended={change.amends ? byID.get(change.amends) : null} startOpen={i === 0} />
        ))}
      </ol>
      {error ? <ErrorNote error={error} title="This may be out of date." onRetry={onRetry} compact /> : null}
    </Card>
  );
}
