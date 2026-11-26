import { forwardRef, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { usePlan } from '../../account/AccountContext.jsx';
import { acceptChange } from '../../api/rak.js';
import Icon, { Spinner } from '../../components/Icon.jsx';
import Markdown from '../../components/Markdown.jsx';
import { Badge, Button, ButtonLink, Card, ErrorNote } from '../../components/ui.jsx';
import { displayURL, safeHref } from '../../lib/format.js';
import { buildsChange, stepOfBuild } from '../../lib/words.js';
import { GALLERY_PATH } from '../gallery/GalleryNotice.jsx';

const STEP_STATE = {
  live: { words: 'Live', icon: 'check' },
  building: { words: 'Building', icon: null },
  failed: { words: 'Didn’t make it', icon: 'x' },
  later: { words: 'Later', icon: null },
};

/** Which of the plan's steps are live, which is being built, and which come later. */
function LiveSteps({ steps }) {
  const live = steps.filter((s) => s.state === 'live').length;
  const building = steps.find((s) => s.state === 'building');
  let summary = `${live} of ${steps.length} steps are live.`;
  if (live === steps.length) summary = `All ${steps.length} steps are live.`;
  else if (live === 1) summary = `Step 1 of ${steps.length} is live.`;
  return (
    <div className="live-steps">
      <p className="live-steps-summary">
        {summary}
        {building ? ` Building step ${building.n}: ${building.title}.` : ''}
      </p>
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
    </div>
  );
}

/**
 * The app's address, as large as anything on the page, and, for a plan built
 * in steps, which of them are live. `preview` is where the design it was
 * built from is served, shown as the app's face. `inGallery` says the app is
 * in RAK's gallery (a Free app's, the api says).
 */
export function LiveCard({ project, changing, steps = null, preview = null, inGallery = false }) {
  const href = safeHref(project.live_url);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!copied) return undefined;
    const t = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(t);
  }, [copied]);

  if (!href) return null;
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(href);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };

  return (
    <Card className={`live-card${preview ? ' has-preview' : ''}`} aria-labelledby="live-title">
      {preview ? (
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
      <div className="card-head">
        <Badge tone={changing ? 'progress' : 'ok'} pulse>
          {changing ? 'Live · updating' : 'Live'}
        </Badge>
      </div>
      <h2 id="live-title" className="card-title">
        Your app is live
      </h2>
      <a className="live-url" href={href} target="_blank" rel="noopener noreferrer">
        {displayURL(project.live_url)}
      </a>
      {steps ? <LiveSteps steps={steps} /> : null}
      <div className="live-actions">
        <ButtonLink variant="primary" href={href} target="_blank" rel="noopener noreferrer" iconAfter="external">
          Open your app
        </ButtonLink>
        {navigator.clipboard ? (
          <Button variant="ghost" icon={copied ? 'check' : 'copy'} onClick={copy}>
            {copied ? 'Copied' : 'Copy link'}
          </Button>
        ) : null}
      </div>
      <p className="muted small">
        {changing
          ? 'It stays live, as it is, while the next part is built.'
          : 'Want something different? Tell the planner, and it will propose a change.'}
      </p>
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
  return 'It starts once the build running now is done.';
}

/**
 * A change the planner proposed to a live app, with Accept change. Accepted
 * while a step (or another change) is being built, it waits and runs next:
 * `waitsFor` is the build it waits for.
 */
export const ChangeCard = forwardRef(function ChangeCard(
  { projectId, change, buildActive, waitsFor = null, onBuildStarted, onWaiting },
  headingRef,
) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const proposed = change.status === 'proposed';
  const waiting = !proposed && Boolean(waitsFor);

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

  let badge = { tone: 'progress', words: 'Being built' };
  if (proposed) badge = { tone: 'accent', words: 'Waiting for you' };
  else if (waiting) badge = { tone: 'neutral', words: 'Next in line' };

  return (
    <Card className={`change-card${proposed ? ' is-proposed' : ''}`} id="change-card" aria-labelledby="change-title">
      <div className="card-head">
        <span className="card-kicker">
          <Icon name="spark" size={14} />
          Change request
        </span>
        <Badge tone={badge.tone}>{badge.words}</Badge>
      </div>
      <h2 id="change-title" className="card-title" ref={headingRef} tabIndex={-1}>
        {proposed ? 'The planner proposes a change' : waiting ? 'Your change is next' : 'Your change is being built'}
      </h2>
      <Markdown className="change-text">{change.description}</Markdown>
      {proposed ? (
        <div className="spec-actions">
          <Button variant="primary" icon="check" onClick={accept} busy={busy}>
            Accept change
          </Button>
          <p className="muted small">
            {buildActive
              ? 'Something is being built right now. Accept, and your change runs as soon as it’s done.'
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

/** What went wrong, in the backend's own words. */
export function FailureCard({ project, build }) {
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
          ? 'Nothing more is built for now. Once you have credits again, tell the planner, and it can start the build again.'
          : live
          ? 'Your app is still live as it was before. Tell the planner what happened, and it can propose another change.'
          : 'Tell the planner what you’d like to do next. It can write a new plan, and you can build again.'}
      </p>
    </Card>
  );
}
