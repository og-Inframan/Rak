import { useEffect, useId, useState } from 'react';
import { givePlan, giveCredits } from '../../api/admin.js';
import Dialog from '../../components/Dialog.jsx';
import { Button, ErrorNote } from '../../components/ui.jsx';
import { planName } from '../../lib/plans.js';

/** The plans an admin can give, if GET /api/plans doesn't answer. */
export const PLANS = [
  { id: 'free', name: 'Free' },
  { id: 'go_live', name: 'Go Live' },
  { id: 'pro', name: 'Pro' },
];

/** Why, which the audit log keeps and the customer never reads. */
function ReasonField({ id, value, onChange }) {
  return (
    <label className="field" htmlFor={id}>
      <span className="field-label">Why (only admins see this)</span>
      <input
        id={id}
        className="input"
        type="text"
        maxLength={500}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder="Kept in the audit log"
      />
    </label>
  );
}

/** Gives an account a plan for some days, Free for none; why is kept in the audit log. */
export function PlanDialog({ target, plans, onClose, onDone }) {
  const planId = useId();
  const daysId = useId();
  const reasonId = useId();
  const [plan, setPlan] = useState('pro');
  const [days, setDays] = useState('30');
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  useEffect(() => {
    if (!target) return;
    setPlan(target.plan && target.plan !== 'free' ? target.plan : 'pro');
    setDays('30');
    setReason('');
    setError(null);
    setBusy(false);
  }, [target]);

  const free = plan === 'free';
  const n = Number(days);
  const valid = free || (Number.isInteger(n) && n > 0 && n <= 3660);

  const submit = async (e) => {
    e.preventDefault();
    if (!valid) return;
    setBusy(true);
    setError(null);
    try {
      const answer = await givePlan(target.user.id, plan, free ? 0 : n, reason.trim());
      onDone(`${target.user.email} is on ${planName(plan, plans)}${free ? '' : ` for ${n} day${n === 1 ? '' : 's'}`}.`, answer?.account);
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={Boolean(target)}
      onClose={onClose}
      busy={busy}
      title="Give a plan"
      description={target ? `For ${target.user.name || target.user.email}. It starts now.` : ''}
    >
      <form className="stack" onSubmit={submit}>
        <label className="field" htmlFor={planId}>
          <span className="field-label">Plan</span>
          <select id={planId} className="input" value={plan} onChange={(e) => setPlan(e.target.value)}>
            {plans.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <label className="field" htmlFor={daysId}>
          <span className="field-label">For how many days</span>
          <input
            id={daysId}
            className="input"
            type="number"
            inputMode="numeric"
            min={1}
            max={3660}
            value={free ? '' : days}
            disabled={free}
            placeholder={free ? 'Free has no end' : ''}
            onChange={(e) => setDays(e.target.value)}
          />
        </label>
        <ReasonField id={reasonId} value={reason} onChange={setReason} />
        <ErrorNote error={error} compact />
        <div className="dialog-footer">
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!valid}>
            Give the plan
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

/** Gives or takes credits: a note the customer reads, and why, which only admins read. */
export function CreditsDialog({ target, onClose, onDone }) {
  const amountId = useId();
  const noteId = useId();
  const reasonId = useId();
  const [amount, setAmount] = useState('');
  const [note, setNote] = useState('');
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  useEffect(() => {
    if (!target) return;
    setAmount('');
    setNote('');
    setReason('');
    setError(null);
    setBusy(false);
  }, [target]);

  const n = Number(amount);
  const valid = amount.trim() !== '' && Number.isFinite(n) && n !== 0 && Math.abs(n) <= 10000;

  const submit = async (e) => {
    e.preventDefault();
    if (!valid) return;
    setBusy(true);
    setError(null);
    try {
      const words = note.trim() || (n > 0 ? 'Credits from RAK' : 'Credits taken back by RAK');
      const answer = await giveCredits(target.user.id, n, words, reason.trim());
      onDone(n > 0 ? `Gave ${target.user.email} ${n} credits.` : `Took ${-n} credits from ${target.user.email}.`, answer?.account);
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={Boolean(target)}
      onClose={onClose}
      busy={busy}
      title="Give or take credits"
      description={target ? `For ${target.user.name || target.user.email}: a number to give, or below zero to take.` : ''}
    >
      <form className="stack" onSubmit={submit}>
        <label className="field" htmlFor={amountId}>
          <span className="field-label">Credits</span>
          <input
            id={amountId}
            className="input"
            type="number"
            inputMode="decimal"
            step="0.1"
            value={amount}
            onChange={(e) => setAmount(e.target.value)}
            placeholder="5, or -5 to take"
            required
          />
        </label>
        <label className="field" htmlFor={noteId}>
          <span className="field-label">What the customer reads</span>
          <input
            id={noteId}
            className="input"
            type="text"
            maxLength={120}
            value={note}
            onChange={(e) => setNote(e.target.value)}
            placeholder={n < 0 ? 'Credits taken back by RAK' : 'Credits from RAK'}
          />
        </label>
        <ReasonField id={reasonId} value={reason} onChange={setReason} />
        <ErrorNote error={error} compact />
        <div className="dialog-footer">
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!valid}>
            {n < 0 ? 'Take credits' : 'Give credits'}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
