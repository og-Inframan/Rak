import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { getAdminWalkthrough, startWalkthrough } from '../../api/admin.js';
import Dialog from '../../components/Dialog.jsx';
import { WalkthroughScreens } from '../../components/Walkthrough.jsx';
import { Badge, Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { rupees } from '../../lib/plans.js';
import { dollars, when } from './adminWords.js';

// A project's walkthrough in the admin console (api/internal/web/
// walkthrough.go): what the owner sees in their project's Walkthrough,
// read-only, and a run of the project's builder that shoots every screen of
// every app to make it whole, or make it again. RAK pays; the reason is kept
// in the audit log.

/** How often a run under way is read again. */
export const WALKTHROUGH_POLL_MS = 10_000;

/** The fewest characters of a reason (the api's). */
export const MIN_REASON = 3;

/** A run's state, in words and a tone. */
export function walkthroughRunState(run) {
  switch (run?.state) {
    case 'running':
      return { label: 'Shooting every screen', tone: 'progress' };
    case 'done':
      return { label: 'Done', tone: 'ok' };
    case 'failed':
      return { label: 'Failed', tone: 'err' };
    default:
      return { label: run?.state || 'Unknown', tone: 'neutral' };
  }
}

/** Asks why, and says that RAK pays; the run is started, and the panel reads it as it goes. */
export function WalkthroughDialog({ open, project, refresh, onClose, onStarted }) {
  const reasonId = useId();
  const hintId = useId();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  useEffect(() => {
    if (open) {
      setReason('');
      setError(null);
      setBusy(false);
    }
  }, [open]);
  const text = reason.trim();
  const valid = text.length >= MIN_REASON;
  const action = refresh ? 'Refresh walkthrough' : 'Generate walkthrough';
  const submit = async (e) => {
    e.preventDefault();
    if (!valid) return;
    setBusy(true);
    setError(null);
    try {
      const got = await startWalkthrough(project.id, text);
      setBusy(false);
      onStarted?.(got?.run ?? null);
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={onClose}
      busy={busy}
      title={`${refresh ? 'Refresh' : 'Generate'} the walkthrough of ${project?.name ?? 'the app'}?`}
      description="The app’s builder runs it in its own run on test data, shoots every screen of every app (each app’s home and every page, and the admin’s home and each of its lists) with what to press boxed, and opens one pull request of the walkthrough alone, which RAK merges. No code changes and nothing is released."
      className="admin-move-dialog"
    >
      <form className="stack" onSubmit={submit}>
        <ul className="admin-move-points">
          <li>RAK pays for it, up to $6; the owner is charged nothing.</li>
          <li>It takes up to 40 minutes. The owner is told in the chat once it is there.</li>
        </ul>
        <label className="field" htmlFor={reasonId}>
          <span className="field-label">Why? (kept in the audit log)</span>
          <input
            id={reasonId}
            className="input"
            type="text"
            maxLength={500}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder="The owner asked where their screens are"
            aria-describedby={hintId}
            required
          />
        </label>
        <p id={hintId} className="field-hint">
          At least {MIN_REASON} characters.
        </p>
        <ErrorNote error={error} compact />
        <div className="dialog-footer">
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!valid}>
            {action}, RAK pays
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

/** The newest run that made the walkthrough: its state, cost, pull request, and why it failed. */
function RunRow({ run }) {
  const state = walkthroughRunState(run);
  return (
    <dl className="admin-facts" aria-label="The last run">
      <div>
        <dt>Last run</dt>
        <dd>
          <Badge tone={state.tone} pulse={run.state === 'running'}>
            {state.label}
          </Badge>{' '}
          <span className="admin-until">{when(run.created_at)}</span>
        </dd>
      </div>
      <div>
        <dt>Cost</dt>
        <dd>
          {dollars(run.cost_micros)} <span className="admin-until">≈ {rupees(run.cost_paise)} · RAK’s</span>
        </dd>
      </div>
      {run.pr_url ? (
        <div>
          <dt>Pull request</dt>
          <dd>
            <a href={run.pr_url} target="_blank" rel="noopener noreferrer">
              {run.pr_url.replace(/^https:\/\/github\.com\//, '')}
            </a>
          </dd>
        </div>
      ) : null}
      {run.state === 'failed' && run.error ? (
        <div>
          <dt>Why</dt>
          <dd className="admin-reason">{run.error}</dd>
        </div>
      ) : null}
    </dl>
  );
}

/**
 * The project's walkthrough panel: the walkthrough, read-only, and Generate
 * (or Refresh) with a reason, read again while its run is under way.
 */
export default function AdminWalkthrough({ project, pollMs = WALKTHROUGH_POLL_MS }) {
  const [data, setData] = useState(null);
  const [error, setError] = useState(null);
  const [asking, setAsking] = useState(false);
  const seq = useRef(0);
  const load = useCallback(async () => {
    const mine = ++seq.current;
    try {
      const got = await getAdminWalkthrough(project.id);
      if (mine !== seq.current) return;
      setData({ walkthrough: got?.walkthrough ?? null, run: got?.run ?? null, refusal: got?.refusal ?? null });
      setError(null);
    } catch (err) {
      if (mine === seq.current) setError(err);
    }
  }, [project.id]);
  useEffect(() => {
    load();
    return () => {
      seq.current += 1;
    };
  }, [load]);
  const running = data?.run?.state === 'running';
  useEffect(() => {
    if (!running) return undefined;
    const t = setInterval(load, pollMs);
    return () => clearInterval(t);
  }, [running, load, pollMs]);

  const wt = data?.walkthrough ?? null;
  const refusal = data?.refusal ?? null;
  return (
    <Card aria-label="Walkthrough">
      <h2 className="card-title">Walkthrough</h2>
      <p className="muted small">
        Every screen of the app, how to reach it and what it does, with a picture of each: what the owner sees in their
        project’s Walkthrough. RAK reads it again as each change goes live.
      </p>
      {error ? (
        <ErrorNote error={error} compact onRetry={load} />
      ) : data === null ? (
        <Skeleton width="60%" height={12} />
      ) : (
        <>
          <p className="small">
            {wt
              ? `Version ${wt.version}, from ${when(wt.created_at)} · ${wt.screens} ${wt.screens === 1 ? 'screen' : 'screens'}.`
              : 'No walkthrough yet.'}
          </p>
          <div className="admin-actions">
            <Button variant="secondary" size="sm" icon="photo" onClick={() => setAsking(true)} disabled={Boolean(refusal)}>
              {wt ? 'Refresh walkthrough' : 'Generate walkthrough'}
            </Button>
            {refusal ? <span className="muted small">{refusal.message}</span> : null}
          </div>
          {data.run ? <RunRow run={data.run} /> : null}
          {wt ? <WalkthroughScreens walkthrough={wt} /> : null}
        </>
      )}
      <WalkthroughDialog
        open={asking}
        project={project}
        refresh={Boolean(wt)}
        onClose={() => setAsking(false)}
        onStarted={(run) => {
          setAsking(false);
          if (run) setData((d) => ({ ...(d ?? {}), run, refusal: { code: 'walkthrough_running', message: 'A walkthrough run of this project is already going.' } }));
          load();
        }}
      />
    </Card>
  );
}
