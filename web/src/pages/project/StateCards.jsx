import { forwardRef, useEffect, useState } from 'react';
import { acceptChange } from '../../api/rak.js';
import Icon from '../../components/Icon.jsx';
import Markdown from '../../components/Markdown.jsx';
import { Badge, Button, ButtonLink, Card, ErrorNote } from '../../components/ui.jsx';
import { displayURL, safeHref } from '../../lib/format.js';

/** The app's address, as large as anything on the page. */
export function LiveCard({ project, changing }) {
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
    <Card className="live-card" aria-labelledby="live-title">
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
          ? 'It stays live, as it is, while your change is built.'
          : 'Want something different? Tell the planner, and it will propose a change.'}
      </p>
    </Card>
  );
}

/** A change the planner proposed to a live app, with Accept change. */
export const ChangeCard = forwardRef(function ChangeCard({ projectId, change, buildActive, onBuildStarted }, headingRef) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const proposed = change.status === 'proposed';

  const accept = async () => {
    setBusy(true);
    setError(null);
    try {
      const build = await acceptChange(projectId, change.id);
      onBuildStarted?.(build);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className={`change-card${proposed ? ' is-proposed' : ''}`} id="change-card" aria-labelledby="change-title">
      <div className="card-head">
        <span className="card-kicker">
          <Icon name="spark" size={14} />
          Change request
        </span>
        <Badge tone={proposed ? 'accent' : 'progress'}>{proposed ? 'Waiting for you' : 'Being built'}</Badge>
      </div>
      <h2 id="change-title" className="card-title" ref={headingRef} tabIndex={-1}>
        {proposed ? 'The planner proposes a change' : 'Your change is being built'}
      </h2>
      <Markdown className="change-text">{change.description}</Markdown>
      {proposed ? (
        <div className="spec-actions">
          <Button variant="primary" icon="check" onClick={accept} busy={busy} disabled={buildActive}>
            Accept change
          </Button>
          <p className="muted small">
            {buildActive
              ? 'A build is running. You can accept this once it ends.'
              : 'Accepting starts a build of about 20 minutes. Your app stays live meanwhile.'}
          </p>
        </div>
      ) : null}
      <ErrorNote error={error} compact />
    </Card>
  );
});

/** What went wrong, in the backend's own words. */
export function FailureCard({ project, build }) {
  const reason = build?.error || project.error || 'The build stopped without saying why.';
  const live = Boolean(project.live_url) && project.status !== 'failed';
  let title = 'The build didn’t finish';
  if (live) title = build?.kind === 'change' ? 'Your change didn’t go live' : 'The last build didn’t finish';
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
      <p className="muted small">
        {live
          ? 'Your app is still live as it was before. Tell the planner what happened, and it can propose another change.'
          : 'Tell the planner what you’d like to do next. It can write a new plan, and you can build again.'}
      </p>
    </Card>
  );
}
