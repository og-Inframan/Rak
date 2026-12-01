import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { acceptChangeForCustomer, getPendingChange } from '../../api/admin.js';
import Dialog from '../../components/Dialog.jsx';
import { Badge, Button, Card, ErrorNote } from '../../components/ui.jsx';
import { creditsWords, planName } from '../../lib/plans.js';
import { useAdminRead } from './AdminBits.jsx';
import { when } from './adminWords.js';

/** The refusals a customer's plan or credits give, which their account page can put right. */
const ACCOUNT_REFUSALS = new Set(['out_of_credits', 'plan_limit']);

/** How many steps, in words: "1 step", "3 steps". */
function stepsWords(n) {
  return `${n} step${n === 1 ? '' : 's'}`;
}

/** About what a change's steps cost the customer: "about 6–18 credits". */
export function estimateWords(estimate) {
  const low = Number(estimate?.credits_low) || 0;
  const high = Number(estimate?.credits_high) || 0;
  if (!low && !high) return '';
  return low === high ? `about ${low} credits` : `about ${low}–${high} credits`;
}

/** What accepting a change for the customer came to, in a sentence. */
export function acceptedWords(got) {
  if (got?.amended) return 'Accepted for the customer: the steps left of the change being built are replaced with it.';
  if (got?.waitsFor) return 'Accepted for the customer: it runs once the build under way is done.';
  return 'Accepted for the customer: the change has started.';
}

/**
 * Asks before accepting the change on the customer's behalf: what it is, and
 * that their credits pay for it, as if they had accepted it. A refusal (their
 * credits, the app not live, a newer change) is said in place, in the words
 * the customer would read.
 */
function AcceptDialog({ open, project, pending, onClose, onAccepted }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  useEffect(() => {
    if (open) {
      setBusy(false);
      setError(null);
    }
  }, [open]);
  const change = pending?.change;
  if (!change) return null;

  const accept = async () => {
    setBusy(true);
    setError(null);
    try {
      const got = await acceptChangeForCustomer(project.id, change.id);
      setBusy(false);
      onAccepted(got);
    } catch (err) {
      setBusy(false);
      setError(err);
    }
  };

  const cost = estimateWords(change.estimate);
  const steps = stepsWords(change.steps?.length || 1);
  const owner = project.owner?.id;
  const refusedByAccount = error && typeof error === 'object' && ACCOUNT_REFUSALS.has(error.code);
  return (
    <Dialog
      open={open}
      onClose={onClose}
      busy={busy}
      title="Accept this change for the customer?"
      description={`RAK support accepts “${change.title || 'the change'}” on the customer’s behalf, as if they had accepted it in their chat.`}
      className="admin-convo-dialog"
    >
      <div className="stack">
        <ul className="admin-move-points">
          <li>
            The customer’s credits pay for it, as if they had accepted it themselves
            {cost ? `: ${cost} for its ${steps}` : ''}. They have {creditsWords(pending.balance)} credits left
            {pending.plan ? ` on ${planName(pending.plan)}` : ''}.
          </li>
          <li>Their chat says RAK support accepted it on their behalf.</li>
          <li>Kept in the audit log, with your name.</li>
        </ul>
        {error ? (
          <>
            <ErrorNote
              error={typeof error === 'string' ? error : error.message}
              title="Refused, as it would be for the customer"
              compact
            />
            {refusedByAccount && owner ? (
              <p className="muted small">
                <Link to={`/admin/accounts/${owner}`}>Their account</Link> can give them credits or a plan.
              </p>
            ) : null}
          </>
        ) : null}
        <div className="dialog-footer">
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" icon="check" busy={busy} onClick={accept}>
            Accept for customer
          </Button>
        </div>
      </div>
    </Dialog>
  );
}

/**
 * The project's pending change: the newest the planner proposed, which the
 * customer has not accepted. Accept for customer accepts it on their behalf
 * (api/internal/web/admin_changes.go): their credits pay, the audit log keeps
 * who accepted it, and their chat says RAK support did. Nothing is shown where
 * no change is pending.
 */
export default function AdminPendingChange({ project, onAccepted }) {
  const { data, error, reload, setData } = useAdminRead((signal) => getPendingChange(project.id, { signal }), [project.id]);
  const [confirming, setConfirming] = useState(false);
  const [done, setDone] = useState('');
  const change = data?.change ?? null;

  const accepted = (got) => {
    setConfirming(false);
    setDone(acceptedWords(got));
    // Pending no more: read again, with the project's page.
    setData((d) => (d ? { ...d, change: null } : d));
    reload();
    onAccepted?.();
  };

  if (error) {
    return (
      <Card aria-label="Pending change">
        <h2 className="card-title">Pending change</h2>
        <ErrorNote error={error} compact onRetry={reload} />
      </Card>
    );
  }
  if (!change) {
    if (!done) return null;
    return (
      <Card aria-label="Pending change">
        <h2 className="card-title">Pending change</h2>
        <p role="status">{done}</p>
      </Card>
    );
  }
  const steps = Array.isArray(change.steps) ? change.steps : [];
  return (
    <Card aria-label="Pending change">
      <h2 className="card-title">Pending change</h2>
      <p>
        <strong>{change.title || 'A change'}</strong>{' '}
        <Badge tone="neutral">{change.amends ? 'Amends the change being built' : 'Waiting for the customer'}</Badge>
      </p>
      <p className="muted small">
        Proposed {when(change.created_at)} · {stepsWords(steps.length || 1)}
        {estimateWords(change.estimate) ? ` · ${estimateWords(change.estimate)}` : ''}
        {change.fixes_report ? ' · fixes something the customer reported' : ''}
      </p>
      {change.description ? <p className="muted">{change.description}</p> : null}
      {steps.length > 1 ? (
        <ol className="admin-steps">
          {steps.map((s, i) => (
            <li key={i}>
              <strong>{s.title}</strong>
              {s.description ? <span className="muted"> — {s.description}</span> : null}
            </li>
          ))}
        </ol>
      ) : null}
      <div className="admin-actions">
        <Button variant="primary" size="sm" icon="check" onClick={() => setConfirming(true)}>
          Accept for customer
        </Button>
      </div>
      <AcceptDialog
        open={confirming}
        project={project}
        pending={data}
        onClose={() => setConfirming(false)}
        onAccepted={accepted}
      />
    </Card>
  );
}
