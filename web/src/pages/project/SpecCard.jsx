import { forwardRef, useId, useState } from 'react';
import { startBuild } from '../../api/rak.js';
import Dialog from '../../components/Dialog.jsx';
import Icon from '../../components/Icon.jsx';
import Markdown from '../../components/Markdown.jsx';
import { Badge, Button, Card, ErrorNote } from '../../components/ui.jsx';

const SPEC_STATUS = {
  proposed: { label: 'Ready to build', tone: 'accent' },
  accepted: { label: 'Approved', tone: 'ok' },
  superseded: { label: 'Replaced', tone: 'neutral' },
};

/**
 * The planner's plan. The customer reads it, and Build it — behind a short
 * confirmation, since a build takes about 20 minutes — starts the build.
 */
const SpecCard = forwardRef(function SpecCard({ projectId, spec, buildActive, onBuildStarted }, headingRef) {
  const bodyId = useId();
  const [open, setOpen] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const status = SPEC_STATUS[spec.status] ?? { label: spec.status, tone: 'neutral' };
  const proposed = spec.status === 'proposed';

  const start = async () => {
    setBusy(true);
    setError(null);
    try {
      const build = await startBuild(projectId, spec.id);
      setConfirming(false);
      onBuildStarted?.(build);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className={`spec-card${proposed ? ' is-proposed' : ''}`} id="spec-card" aria-labelledby={`${bodyId}-title`}>
      <div className="card-head">
        <span className="card-kicker">
          <Icon name="doc" size={14} />
          Your plan · v{spec.version}
        </span>
        <Badge tone={status.tone}>{status.label}</Badge>
      </div>
      <h2 id={`${bodyId}-title`} className="card-title spec-title" ref={headingRef} tabIndex={-1}>
        {spec.title}
      </h2>
      {spec.summary ? <p className="spec-summary">{spec.summary}</p> : null}

      {spec.markdown ? (
        <>
          <button
            type="button"
            className="disclosure"
            aria-expanded={open}
            aria-controls={bodyId}
            onClick={() => setOpen((v) => !v)}
          >
            <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
            {open ? 'Hide the full plan' : 'Read the full plan'}
          </button>
          <div id={bodyId} className="spec-markdown" hidden={!open}>
            {open ? <Markdown>{spec.markdown}</Markdown> : null}
          </div>
        </>
      ) : null}

      {proposed ? (
        <div className="spec-actions">
          <Button variant="primary" size="lg" icon="rocket" onClick={() => setConfirming(true)} disabled={buildActive}>
            Build it
          </Button>
          <p className="muted small">
            {buildActive
              ? 'A build is running. You can build this plan once it ends.'
              : 'Not quite right? Tell the planner what to change and it will write a new version.'}
          </p>
        </div>
      ) : spec.status === 'accepted' ? (
        <p className="muted small">You approved this plan. It is what the builder works from.</p>
      ) : null}

      <Dialog
        open={confirming}
        onClose={() => setConfirming(false)}
        busy={busy}
        title="Build this app?"
        description={`RAK will build “${spec.title}” from this plan and put it live at its own address. A build takes about 20 minutes. You can keep chatting while it runs.`}
        footer={
          <>
            <Button variant="ghost" onClick={() => setConfirming(false)} disabled={busy}>
              Not yet
            </Button>
            <Button variant="primary" onClick={start} busy={busy}>
              Start the build
            </Button>
          </>
        }
      >
        <ErrorNote error={error} compact />
      </Dialog>
    </Card>
  );
});

export default SpecCard;
