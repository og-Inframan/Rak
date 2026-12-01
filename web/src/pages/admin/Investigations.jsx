import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { listInvestigations, startInvestigation } from '../../api/admin.js';
import Dialog from '../../components/Dialog.jsx';
import Icon from '../../components/Icon.jsx';
import { Badge, Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { withoutToolMarkup } from '../../lib/markup.js';
import { creditsWords } from '../../lib/plans.js';
import { dollars, when } from './adminWords.js';

/** The most of what is broken (the api's store.MaxComplaint). */
export const MAX_COMPLAINT = 4000;

/** How often an investigation under way is read again. */
export const INVESTIGATION_POLL_MS = 15_000;

/** An investigation's state, in words and a tone. */
export function investigationState(inv) {
  switch (inv?.status) {
    case 'queued':
      return { label: 'Waiting to start', tone: 'neutral', open: true };
    case 'running':
      return { label: 'Investigating', tone: 'progress', open: true };
    case 'reported':
      return inv.reproduced ? { label: 'Reproduced', tone: 'ok' } : { label: 'Not reproduced', tone: 'neutral' };
    case 'reused':
      return { label: 'Reused an earlier finding', tone: 'ok' };
    case 'no_report':
      return { label: 'No report', tone: 'err' };
    case 'failed':
      return { label: 'Failed', tone: 'err' };
    default:
      return { label: inv?.status || 'Unknown', tone: 'neutral' };
  }
}

/** Who asked for it, and who pays. */
export function investigationTrigger(inv) {
  return inv?.trigger === 'report' ? 'A customer’s bug report, before its fix' : 'Asked here: RAK pays';
}

/** How a change used an investigation's finding (the api's used_by), in words. */
export function usedHow(how) {
  switch (how) {
    case 'reused':
      return 'reused it, with no new investigation';
    case 'lead':
      return 'started from it, as a lead';
    default:
      return 'its own investigation';
  }
}

/** Whether an investigation has a report: its own, or the earlier one it reused. */
export function investigationFound(inv) {
  return inv?.status === 'reported' || inv?.status === 'reused';
}

/**
 * The earlier investigation one started from (lead) or reused, in words:
 * its date where the list has it.
 */
export function leadWords(inv, lead) {
  if (!inv?.lead_id) return '';
  const of = lead ? `the investigation of ${when(lead.created_at)}` : 'an earlier investigation';
  return inv.status === 'reused'
    ? `The app had not changed since ${of}, which reproduced this: its report is reused, and nothing was investigated again.`
    : `Started from ${of} as a lead.`;
}

/** The changes that used an investigation's finding, or that none has yet. */
function UsedBy({ inv }) {
  const uses = Array.isArray(inv.used_by) ? inv.used_by : [];
  if (!uses.length) return <p className="muted small">No change has used it yet.</p>;
  return (
    <ul className="admin-move-points" aria-label="Changes that used it">
      {uses.map((u) => (
        <li key={`${u.change_id}-${u.how}`}>
          <strong>{u.change || 'A change'}</strong>: {usedHow(u.how)}
        </li>
      ))}
    </ul>
  );
}

/**
 * The investigator's report as it is shown: each text up to where any
 * tool-call markup it holds begins (lib/markup.js), the evidence left
 * empty by that dropped, and whether anything was cut.
 */
export function reportOf(inv) {
  const summary = withoutToolMarkup(inv?.summary ?? '');
  const cause = withoutToolMarkup(inv?.cause ?? '');
  const fix = withoutToolMarkup(inv?.fix_task ?? '');
  const evidence = (Array.isArray(inv?.evidence) ? inv.evidence : []).map((e) => withoutToolMarkup(e));
  return {
    summary: summary.text,
    cause: cause.text,
    fixTask: fix.text,
    evidence: evidence.map((e) => e.text).filter((e) => e.trim()),
    cut: summary.cut || cause.cut || fix.cut || evidence.some((e) => e.cut),
  };
}

/**
 * What was reported, four lines of it until it is asked for whole: Show all
 * of it only where the four lines cut it.
 */
function Complaint({ text }) {
  const [whole, setWhole] = useState(false);
  const [cut, setCut] = useState(false);
  const ref = useRef(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (whole || !el) return undefined;
    const measure = () => setCut(el.scrollHeight > el.clientHeight + 1);
    measure();
    if (typeof ResizeObserver === 'undefined') return undefined;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [whole, text]);
  return (
    <div className="admin-investigation-complaint">
      <p ref={ref} className={whole ? 'admin-investigation-what' : 'admin-investigation-what is-clamped'}>
        {text}
      </p>
      {cut || whole ? (
        <button type="button" className="disclosure admin-more-text" aria-expanded={whole} onClick={() => setWhole((v) => !v)}>
          {whole ? 'Show less' : 'Show all of it'}
        </button>
      ) : null}
    </div>
  );
}

/**
 * One investigation: what was reported, its facts, and what the
 * investigator found. A card of its own, never a list row's grid: its
 * report runs the card's whole width under its facts.
 */
function InvestigationRow({ inv, lead }) {
  const found = investigationFound(inv);
  const [open, setOpen] = useState(found);
  const state = investigationState(inv);
  const credits = (Number(inv.credits_milli) || 0) / 1000;
  const from = leadWords(inv, lead);
  const report = reportOf(inv);
  return (
    <li className="card admin-investigation">
      <div className="admin-investigation-head">
        <Complaint text={inv.complaint} />
        <span className="admin-investigation-meta">
          {investigationTrigger(inv)} · {when(inv.created_at)}
        </span>
      </div>
      <dl className="admin-facts">
        <div>
          <dt>Status</dt>
          <dd>
            <Badge tone={state.tone} pulse={inv.status === 'running'}>
              {state.label}
            </Badge>
          </dd>
        </div>
        <div>
          <dt>Cost</dt>
          <dd>
            {dollars(inv.cost_micros)} <span className="admin-until">· {creditsWords(credits)} credits</span>
          </dd>
        </div>
        {inv.run_id ? (
          <div className="admin-investigation-run">
            <dt>Run</dt>
            <dd className="admin-mono admin-dim admin-id">{inv.run_id}</dd>
          </div>
        ) : null}
      </dl>
      {inv.error ? <p className="admin-reason">{inv.error}</p> : null}
      {from ? <p className="muted small">{from}</p> : null}
      {found ? <UsedBy inv={inv} /> : null}
      {found ? (
        <>
          <button type="button" className="disclosure" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
            <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
            <span>{open ? 'Hide the report' : 'The report'}</span>
          </button>
          {open ? (
            <div className="stack admin-investigation-report" aria-label="The report">
              {report.summary ? <p>{report.summary}</p> : null}
              {report.cause ? (
                <p>
                  <strong>The cause:</strong> {report.cause}
                </p>
              ) : null}
              {report.evidence.length ? (
                <div className="admin-investigation-part">
                  <strong>The evidence</strong>
                  <ul className="admin-move-points">
                    {report.evidence.map((e, i) => (
                      <li key={i} className="admin-evidence">
                        {e}
                      </li>
                    ))}
                  </ul>
                </div>
              ) : null}
              {report.fixTask ? (
                <div className="admin-investigation-part">
                  <strong>The fix, as a task for the builder</strong>
                  <pre className="admin-spec">{report.fixTask}</pre>
                </div>
              ) : null}
              {report.cut ? (
                <p className="muted small">
                  Part of what the investigator wrote was a broken tool call, not its report, and is left out here.
                </p>
              ) : null}
            </div>
          ) : null}
        </>
      ) : null}
    </li>
  );
}

/**
 * Asks what is broken, and why an admin asks (kept in the audit log). The
 * investigation is queued; the card reads it as it goes.
 */
export function InvestigateDialog({ open, project, onClose, onStarted }) {
  const complaintId = useId();
  const hintId = useId();
  const reasonId = useId();
  const [complaint, setComplaint] = useState('');
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  useEffect(() => {
    if (open) {
      setComplaint('');
      setReason('');
      setError(null);
      setBusy(false);
    }
  }, [open]);

  const text = complaint.trim();
  const valid = text.length > 0 && text.length <= MAX_COMPLAINT;
  const submit = async (e) => {
    e.preventDefault();
    if (!valid) return;
    setBusy(true);
    setError(null);
    try {
      const got = await startInvestigation(project.id, text, reason.trim());
      setBusy(false);
      onStarted?.(got?.investigation ?? null);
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
      title={`Investigate ${project?.name ?? 'the app'}?`}
      description="RAK’s investigator runs the app in its own run with test people signed in, reproduces what you describe, finds its cause and says how to fix it. It changes no code."
      className="admin-move-dialog"
    >
      <form className="stack" onSubmit={submit}>
        <ul className="admin-move-points">
          <li>RAK pays for it, about $1 at most; the owner is charged nothing.</li>
          <li>It takes up to 20 minutes. Its report comes here.</li>
        </ul>
        <label className="field" htmlFor={complaintId}>
          <span className="field-label">What is broken?</span>
          <textarea
            id={complaintId}
            className="input"
            rows={4}
            maxLength={MAX_COMPLAINT}
            value={complaint}
            onChange={(e) => setComplaint(e.target.value)}
            placeholder="Who did what, what happened, and what should have"
            aria-describedby={hintId}
            required
          />
        </label>
        <p id={hintId} className="field-hint">
          {complaint.length > MAX_COMPLAINT - 200
            ? `${complaint.length} of ${MAX_COMPLAINT} characters`
            : 'In the customer’s words if you have them.'}
        </p>
        <label className="field" htmlFor={reasonId}>
          <span className="field-label">Why investigate it? (optional)</span>
          <input
            id={reasonId}
            className="input"
            type="text"
            maxLength={500}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder="The owner wrote to support"
          />
        </label>
        <ErrorNote error={error} compact />
        <div className="dialog-footer">
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!valid}>
            Investigate
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

/**
 * A project's investigations: Investigate, and each investigation with its
 * report, read again while one is under way.
 */
export default function InvestigationsCard({ project }) {
  const [list, setList] = useState(null);
  const [error, setError] = useState(null);
  const [asking, setAsking] = useState(false);
  const seq = useRef(0);
  const load = useCallback(async () => {
    const mine = ++seq.current;
    try {
      const got = await listInvestigations(project.id);
      if (mine !== seq.current) return;
      setList(Array.isArray(got?.investigations) ? got.investigations : []);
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
  const underWay = Boolean(list?.some((inv) => investigationState(inv).open));
  // The api takes one of an admin's at a time; a customer's report's runs beside it.
  const asked = Boolean(list?.some((inv) => inv.trigger !== 'report' && investigationState(inv).open));
  useEffect(() => {
    if (!underWay) return undefined;
    const t = setInterval(load, INVESTIGATION_POLL_MS);
    return () => clearInterval(t);
  }, [underWay, load]);

  return (
    <Card aria-label="Investigations">
      <h2 className="card-title">Investigations</h2>
      <p className="muted small">
        Something broken in the app? RAK’s investigator reproduces it in its own run and finds why. It changes nothing.
      </p>
      <div className="admin-actions">
        <Button variant="secondary" size="sm" icon="spark" onClick={() => setAsking(true)} disabled={asked}>
          Investigate
        </Button>
        {asked ? <span className="muted small">One is under way.</span> : null}
      </div>
      {error ? (
        <ErrorNote error={error} compact onRetry={load} />
      ) : list === null ? (
        <Skeleton width="60%" height={12} />
      ) : list.length ? (
        <ul className="admin-list" aria-label="Investigations">
          {list.map((inv) => (
            <InvestigationRow key={inv.id} inv={inv} lead={list.find((l) => l.id === inv.lead_id)} />
          ))}
        </ul>
      ) : (
        <p className="muted small">None yet.</p>
      )}
      <InvestigateDialog
        open={asking}
        project={project}
        onClose={() => setAsking(false)}
        onStarted={() => {
          setAsking(false);
          load();
        }}
      />
    </Card>
  );
}
