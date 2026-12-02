import { forwardRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { usePlan } from '../../account/AccountContext.jsx';
import { acceptChange, resumeBuild, resumeChange } from '../../api/rak.js';
import Icon, { Spinner } from '../../components/Icon.jsx';
import Markdown from '../../components/Markdown.jsx';
import { Badge, Button, Card, ErrorNote } from '../../components/ui.jsx';
import { changeName, estimateWords, failedStep, liveCount, planProgress, planStepNow } from '../../lib/changes.js';
import { displayURL, safeHref } from '../../lib/format.js';
import { buildsChange, stepOfBuild } from '../../lib/words.js';
import { GALLERY_PATH } from '../gallery/GalleryNotice.jsx';
import { PlanApps, PlanSteps } from './ChangePlans.jsx';
import { AppImages } from './ChatImages.jsx';
import { LinkActions } from './Apps.jsx';
import { appKey, projectApps, shareText } from './apps.js';

const STEP_STATE = {
  live: { words: 'Live', icon: 'check' },
  building: { words: 'Building', icon: null },
  failed: { words: 'Didn’t make it', icon: 'x' },
  waiting: { words: 'Waits for credits', icon: 'pause' },
  later: { words: 'Later', icon: null },
};

/** Which of the plan's steps are live, which is being built, and which come later; `brief`, the line alone. */
function LiveSteps({ steps, brief = false }) {
  const live = steps.filter((s) => s.state === 'live').length;
  const building = steps.find((s) => s.state === 'building');
  const waiting = steps.find((s) => s.state === 'waiting');
  let summary = `${live} of ${steps.length} steps are live.`;
  if (live === steps.length) summary = `All ${steps.length} steps are live.`;
  else if (live === 1) summary = `Step 1 of ${steps.length} is live.`;
  let next = '';
  if (building) next = ` Building step ${building.n}: ${building.title}.`;
  else if (waiting) next = ` Step ${waiting.n} builds once credits come.`;
  return (
    <div className="live-steps">
      <p className="live-steps-summary">
        {summary}
        {next}
      </p>
      {brief ? null : (
        <ol className="live-steps-list" aria-label="Your app's steps">
          {steps.map((s) => {
            const state = STEP_STATE[s.state] ?? STEP_STATE.later;
            return (
              <li key={s.n} className={`live-step is-${s.state}`}>
                <span className="live-step-dot" aria-hidden="true">
                  {s.state === 'building' ? <Spinner size={11} /> : state.icon ? <Icon name={state.icon} size={12} /> : s.n}
                </span>
                <span className="live-step-title">{s.title}</span>
                <span className="live-step-state">{state.words}</span>
              </li>
            );
          })}
        </ol>
      )}
    </div>
  );
}

/** One of the project's apps on the live card: its title, who it is for, its address and its link's buttons. */
function LiveAppRow({ app, projectName, compact }) {
  return (
    <li className="live-app" data-app={appKey(app)}>
      <div className="live-app-head">
        <span className="live-app-title">{app.title}</span>
        {app.url ? null : <span className="live-app-soon">goes live with the next release</span>}
      </div>
      {app.for && !compact ? <span className="live-app-for">{app.for}</span> : null}
      {app.url ? (
        <>
          <a className="live-app-url" href={app.url} target="_blank" rel="noopener noreferrer" tabIndex={-1}>
            {displayURL(app.url)}
          </a>
          <LinkActions url={app.url} label={app.title} share={shareText(app, projectName)} />
        </>
      ) : null}
    </li>
  );
}

/** The admin on the live card: its address, to open, copy and scan on a phone. */
function LiveAdminRow({ admin }) {
  return (
    <div className="live-app live-admin">
      <div className="live-app-head">
        <span className="live-app-title">Admin</span>
        <span className="live-app-soon">for you and your staff</span>
      </div>
      <a className="live-app-url" href={admin.url} target="_blank" rel="noopener noreferrer" tabIndex={-1}>
        {displayURL(admin.url)}
      </a>
      <LinkActions url={admin.url} label="the admin" />
    </div>
  );
}

/**
 * The app's address, as large as anything on the page, and, for a plan built
 * in steps, which of them are live. A project of several apps lists every one
 * of them alike, in its order, each with its address and its buttons: Open,
 * Copy, Share on WhatsApp and its QR code (docs/plans/several-apps.md). The
 * admin, where the apps have one, is under them. `preview` is where the
 * design it was built from is served, shown as the app's face. `inGallery`
 * says the app is in RAK's gallery (a Free app's, the api says). `compact` is
 * the card on a phone's home screen: no face, and the steps in a line.
 * `more` (a link to the Apps section) comes under the apps.
 */
export function LiveCard({
  project,
  apps = null,
  admin = null,
  changing,
  steps = null,
  preview = null,
  inGallery = false,
  compact = false,
  more = null,
}) {
  const href = safeHref(project.live_url);
  if (!href) return null;
  const list = apps ?? projectApps(project);
  const several = list.length > 1;
  const title = several ? 'Your apps are live' : 'Your app is live';

  const badge = (
    <Badge tone={changing ? 'progress' : 'ok'} pulse>
      {changing ? 'Live · updating' : 'Live'}
    </Badge>
  );

  return (
    <Card
      className={`live-card${preview && !compact ? ' has-preview' : ''}${compact ? ' is-compact' : ''}${several ? ' has-apps' : ''}`}
      aria-labelledby="live-title"
    >
      {preview && !compact ? (
        <div className="live-preview">
          <div className="live-preview-phone">
            <iframe
              className="live-preview-frame"
              src={preview}
              title="The design your app was built from"
              sandbox=""
              loading="lazy"
              referrerPolicy="same-origin"
              tabIndex={-1}
            />
          </div>
        </div>
      ) : null}
      {compact ? (
        <div className="live-title-row">
          <h2 id="live-title" className="card-title">
            {title}
          </h2>
          {badge}
        </div>
      ) : (
        <>
          <div className="card-head">{badge}</div>
          <h2 id="live-title" className="card-title">
            {title}
          </h2>
        </>
      )}
      {several ? (
        <ul className="live-apps" aria-label="Your apps">
          {list.map((app) => (
            <LiveAppRow key={appKey(app)} app={app} projectName={project.name} compact={compact} />
          ))}
        </ul>
      ) : (
        <a className="live-url" href={href} target="_blank" rel="noopener noreferrer">
          {displayURL(project.live_url)}
        </a>
      )}
      {several ? null : (
        <LinkActions
          url={href}
          label="your app"
          openText="Open your app"
          openLabel="Open your app"
          primary
          share={shareText(list[0], project.name)}
          className="live-actions"
        />
      )}
      {admin ? <LiveAdminRow admin={admin} /> : null}
      {steps ? <LiveSteps steps={steps} brief={compact} /> : null}
      {more}
      {compact ? null : (
        <p className="muted small">
          {changing
            ? 'It stays live, as it is, while the next part is built.'
            : 'Want something different? Tell the planner, and it will propose a change.'}
        </p>
      )}
      {inGallery ? (
        <p className="live-gallery">
          <Icon name="spark" size={14} />
          <span>
            Your app is in <Link to={GALLERY_PATH}>RAK’s gallery</Link>.
          </span>
        </p>
      ) : null}
    </Card>
  );
}

/** What a change accepted while a build runs waits for, in words. */
export function changeWaitsFor(build) {
  const n = stepOfBuild(build);
  if (n > 0 && !buildsChange(build)) return `It starts once step ${n} is done.`;
  if (buildsChange(build)) return 'It starts once the change being built now is done.';
  return 'It starts once the build running now is done.';
}

/** Which of an amended plan's steps an amendment replaces, in words: "steps 3 to 4". */
function replacedWords(amended) {
  if (!amended) return '';
  const left = planProgress(amended).filter((s) => s.state === 'pending' || s.state === 'waiting_credits' || s.state === 'failed');
  if (!left.length) return '';
  const first = left[0].n;
  const last = left[left.length - 1].n;
  return first === last ? `step ${first}` : `steps ${first} to ${last}`;
}

/**
 * A change the planner proposed to a live app: a plan of steps, each built,
 * tested and put live in turn (docs/plans/change-plans.md). It shows the
 * plan's title, its overview, its numbered steps (each opening what it
 * does), what it is likely to cost, and one button that builds it all. A
 * change kept before plans is one step, shown as its description.
 *
 * Accepted while a step (or another change) is being built, it waits and
 * runs next: `waitsFor` is the build it waits for. While it is built, its
 * steps say where each is. A plan that failed past its fix says which step
 * and why, with Try again from that step (`onBuildStarted` with the build
 * that resumes it). An amendment (`amends`: the plan it changes, `amended`
 * where the page has it) replaces the steps of that plan not built yet.
 */
export const ChangeCard = forwardRef(function ChangeCard(
  { projectId, change, buildActive, waitsFor = null, amended = null, onBuildStarted, onWaiting, onResumed },
  headingRef,
) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const proposed = change.status === 'proposed';
  const failed = change.status === 'failed';
  const waiting = !proposed && !failed && Boolean(waitsFor);
  const steps = planProgress(change);
  const plan = steps.length > 1;
  const title = String(change.title ?? '').trim();
  const stuck = failed ? failedStep(change, steps) : null;
  const estimate = proposed ? estimateWords(change.estimate) : '';
  const amends = Boolean(change.amends);
  const now = planStepNow(change, steps);

  const accept = async () => {
    setBusy(true);
    setError(null);
    try {
      const answer = await acceptChange(projectId, change.id);
      if (answer.build) onBuildStarted?.(answer.build);
      else onWaiting?.(answer.change ?? { ...change, status: 'accepted' }, answer.waitsFor);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const resume = async () => {
    setBusy(true);
    setError(null);
    try {
      const answer = await resumeChange(projectId, change.id);
      if (answer.build) onBuildStarted?.(answer.build);
      else onResumed?.(answer.change ?? { ...change, status: 'accepted' });
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  let badge = { tone: 'progress', words: plan && now ? `Step ${now} of ${steps.length}` : 'Being built' };
  if (proposed) badge = { tone: 'accent', words: 'Waiting for you' };
  else if (failed) badge = { tone: 'err', words: plan && stuck ? `Stopped at step ${stuck.n}` : 'Stopped' };
  else if (waiting) badge = { tone: 'neutral', words: 'Next in line' };

  let heading = 'Your change is being built';
  if (proposed) heading = amends ? 'The planner proposes new steps' : 'The planner proposes a change';
  else if (failed) heading = 'Your change stopped';
  else if (waiting) heading = 'Your change is next';

  let button = 'Accept change';
  if (amends) button = 'Use these steps';
  else if (plan) button = `Build all ${steps.length} steps`;

  const replaced = replacedWords(amended);

  return (
    <Card
      className={`change-card${proposed ? ' is-proposed' : ''}${failed ? ' is-failed' : ''}`}
      id="change-card"
      aria-labelledby="change-title"
    >
      <div className="card-head">
        <span className="card-kicker">
          <Icon name="spark" size={14} />
          {amends ? 'New steps for your change' : 'Change request'}
        </span>
        <Badge tone={badge.tone}>{badge.words}</Badge>
      </div>
      <h2 id="change-title" className="card-title" ref={headingRef} tabIndex={-1}>
        {title || heading}
      </h2>
      {amends && proposed ? (
        <p className="note note-info change-amends">
          <Icon name="spark" size={16} className="note-icon" />
          <span className="note-body">
            <span>
              {amended ? (
                <>
                  These steps take the place of {replaced ? `${replaced} of ` : 'the steps not built yet of '}
                  <strong>{changeName(amended)}</strong>
                  {replaced ? ', which aren’t built yet' : ''}.
                </>
              ) : (
                'These steps take the place of the steps of the change in progress that aren’t built yet.'
              )}{' '}
              What is live, and the step being built now, stay.
            </span>
          </span>
        </p>
      ) : null}
      {change.description ? <Markdown className="change-text">{change.description}</Markdown> : null}

      {plan ? (
        <div className="change-steps">
          <h3 className="spec-steps-title">
            {proposed ? `In ${steps.length} steps, each live as soon as it’s made` : `${liveCount(steps)} of ${steps.length} steps live`}
          </h3>
          <PlanSteps
            steps={steps}
            showState={!proposed}
            showErrors={!failed}
            label={proposed ? 'The change’s steps' : 'Where each step is'}
          />
        </div>
      ) : null}
      <PlanApps apps={change.apps} title={proposed ? 'The apps it adds' : 'Its apps'} />
      {proposed ? <AppImages projectId={projectId} refresh={change.id} /> : null}

      {failed ? (
        <div className="change-failed">
          <div className="note note-err" role="status">
            <Icon name="alert" size={16} className="note-icon" />
            <div className="note-body">
              <strong className="note-title">
                {plan && stuck ? `Step ${stuck.n}${stuck.title ? `, ${stuck.title},` : ''} didn’t go live` : 'Your change didn’t go live'}
              </strong>
              <span>{stuck?.error || 'It stopped without saying why.'}</span>
            </div>
          </div>
          <div className="spec-actions">
            <Button variant="primary" icon="play" onClick={resume} busy={busy}>
              {plan && stuck ? `Try again from step ${stuck.n}` : 'Try again'}
            </Button>
            <p className="muted small">
              {plan && stuck && stuck.n < steps.length ? 'The steps after it wait. ' : ''}Your app stays live as it is. Or tell the
              planner what to change in the steps left.
            </p>
          </div>
        </div>
      ) : null}

      {proposed ? (
        <div className="spec-actions">
          {estimate ? (
            <p className="change-estimate">
              <span className="muted small">{plan ? `All ${steps.length} steps are likely to cost about` : 'It is likely to cost about'}</span>
              <span className="plan-credits">{estimate.replace(/^about /, '')}</span>
            </p>
          ) : null}
          <Button variant="primary" icon="check" onClick={accept} busy={busy}>
            {button}
          </Button>
          <p className="muted small">
            {buildActive
              ? amends
                ? 'The step being built now finishes first. Your app stays live meanwhile.'
                : 'Something is being built right now. Accept, and your change runs as soon as it’s done.'
              : plan
                ? 'Each step is built, tested and put live in turn, as far as your credits go. Your app stays live meanwhile.'
                : 'Accepting starts a build. Your app stays live meanwhile.'}
          </p>
        </div>
      ) : waiting ? (
        <p className="note note-info" role="status">
          Accepted. {changeWaitsFor(waitsFor)} Your app stays live meanwhile.
        </p>
      ) : null}
      <ErrorNote error={error} compact />
    </Card>
  );
});

/**
 * A build the orchestrator stopped for credits reads "out_of_credits: <its
 * sentence>": the sentence, and that it is credits.
 */
export function creditsFailure(reason) {
  const m = /^out_of_credits:\s*(.*)$/s.exec(String(reason || '').trim());
  return m ? m[1] || 'There weren’t enough credits left to build.' : null;
}

/**
 * Try again from step N: a first build that stopped part-way (the project's
 * first_build_resume, {step, steps}) built again from the step not live.
 * Pending while it is asked for, a refusal said in place, and
 * `onBuildStarted(build)` once the build is queued. Nothing where there is
 * no such build.
 */
export function TryAgainFromStep({ projectId, resume, onBuildStarted }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const step = Number(resume?.step);
  if (!projectId || !Number.isInteger(step) || step < 1) return null;
  const tryAgain = async () => {
    setBusy(true);
    setError(null);
    try {
      const answer = await resumeBuild(projectId);
      onBuildStarted?.(answer.build);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="try-again-step">
      <Button variant="primary" icon="play" onClick={tryAgain} busy={busy}>
        {`Try again from step ${step}`}
      </Button>
      <ErrorNote error={error} compact />
    </div>
  );
}

/** What went wrong, in the backend's own words; `children` (what to do next) come last. */
export function FailureCard({ project, build, children = null }) {
  const plan = usePlan();
  const said = build?.error || project.error || 'The build stopped without saying why.';
  const credits = creditsFailure(said);
  const reason = credits ?? said;
  const live = Boolean(project.live_url) && project.status !== 'failed';
  let title = 'The build didn’t finish';
  if (credits) title = 'The build needs more credits';
  else if (live) title = buildsChange(build) ? 'Your change didn’t go live' : 'The last build didn’t finish';
  return (
    <Card className="failure-card" aria-labelledby="failure-title">
      <div className="card-head">
        <span className="card-kicker err">
          <Icon name="alert" size={14} />
          What went wrong
        </span>
      </div>
      <h2 id="failure-title" className="card-title">
        {title}
      </h2>
      <blockquote className="failure-reason">{reason}</blockquote>
      {credits && plan?.id !== 'pro' ? (
        <Link to="/account" className="btn btn-primary btn-md failure-upgrade">
          <span>Go Pro</span>
        </Link>
      ) : null}
      <p className="muted small">
        {credits
          ? live
            ? 'Your app stays live as it is. What’s left is built once credits come: your next month’s, or a plan with more.'
            : 'Nothing is built for now. It starts once credits come: your next month’s, or a plan with more.'
          : live
          ? 'Your app is still live as it was before. Tell the planner what happened, and it can propose another change.'
          : 'Tell the planner what you’d like to do next. It can write a new plan, and you can build again.'}
      </p>
      {children}
    </Card>
  );
}
