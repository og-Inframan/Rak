import { useCallback, useEffect, useId, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useAccount } from '../account/AccountContext.jsx';
import { useAuth } from '../auth/AuthContext.jsx';
import { getAdminAccounts, getPlans, giveAdminCredits, giveAdminPlan } from '../api/rak.js';
import Dialog from '../components/Dialog.jsx';
import { Page } from '../components/Layout.jsx';
import { Badge, Button, ErrorNote, Skeleton } from '../components/ui.jsx';
import { creditsWords, dayWords, planName } from '../lib/plans.js';
import AdminGallery from './admin/AdminGallery.jsx';

/** The plans an admin can give, if GET /api/plans doesn't answer. */
const PLANS = [
  { id: 'free', name: 'Free' },
  { id: 'go_live', name: 'Go Live' },
  { id: 'pro', name: 'Pro' },
];

function PlanDialog({ target, plans, onClose, onDone }) {
  const planId = useId();
  const daysId = useId();
  const [plan, setPlan] = useState('pro');
  const [days, setDays] = useState('30');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  useEffect(() => {
    if (!target) return;
    setPlan(target.plan && target.plan !== 'free' ? target.plan : 'pro');
    setDays('30');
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
      const answer = await giveAdminPlan(target.user.id, plan, free ? 0 : n);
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

function CreditsDialog({ target, onClose, onDone }) {
  const amountId = useId();
  const noteId = useId();
  const [amount, setAmount] = useState('');
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  useEffect(() => {
    if (!target) return;
    setAmount('');
    setNote('');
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
      const answer = await giveAdminCredits(target.user.id, n, words);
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

function AccountRow({ entry, plans, onPlan, onCredits }) {
  const until = entry.plan_until ? dayWords(entry.plan_until) : '';
  const out = Number(entry.balance) <= 0;
  return (
    <li className="admin-row card">
      <div className="admin-who">
        <strong className="admin-name">{entry.user?.name || entry.user?.email}</strong>
        {entry.user?.name ? <span className="admin-email">{entry.user.email}</span> : null}
      </div>
      <dl className="admin-facts">
        <div>
          <dt>Plan</dt>
          <dd>
            <Badge tone={entry.plan === 'free' ? 'neutral' : 'accent'}>{planName(entry.plan, plans)}</Badge>
            {until ? <span className="admin-until">until {until}</span> : null}
          </dd>
        </div>
        <div>
          <dt>Credits</dt>
          <dd className={out ? 'is-out' : ''}>
            {creditsWords(entry.balance)} of {entry.granted}
          </dd>
        </div>
        <div>
          <dt>Apps</dt>
          <dd>{entry.projects ?? 0}</dd>
        </div>
      </dl>
      <div className="admin-actions">
        <Button variant="secondary" size="sm" onClick={() => onPlan(entry)} aria-label={`Give ${entry.user?.email} a plan`}>
          Give a plan
        </Button>
        <Button variant="ghost" size="sm" onClick={() => onCredits(entry)} aria-label={`Give or take ${entry.user?.email}'s credits`}>
          Change credits
        </Button>
      </div>
    </li>
  );
}

/**
 * Every account, for RAK's admins: its plan and credits, a plan given for
 * days, credits given or taken; and every live app, hidden from the gallery
 * or shown again.
 */
export default function Admin() {
  const auth = useAuth();
  const { reload: reloadAccount } = useAccount();
  const searchId = useId();
  const [accounts, setAccounts] = useState(null);
  const [plans, setPlans] = useState(PLANS);
  const [error, setError] = useState(null);
  const [missing, setMissing] = useState(false);
  const [query, setQuery] = useState('');
  const [giving, setGiving] = useState(null);
  const [crediting, setCrediting] = useState(null);
  const [done, setDone] = useState('');

  const load = useCallback(async () => {
    setError(null);
    try {
      setAccounts(await getAdminAccounts());
    } catch (err) {
      if (err?.status === 404) setMissing(true);
      else if (err?.status !== 401) setError(err);
    }
  }, []);

  useEffect(() => {
    document.title = 'Accounts · RAK';
    load();
    getPlans()
      .then((data) => {
        if (data.plans.length) setPlans(data.plans);
      })
      .catch(() => {});
  }, [load]);

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!accounts) return [];
    if (!q) return accounts;
    return accounts.filter((a) => `${a.user?.email ?? ''} ${a.user?.name ?? ''}`.toLowerCase().includes(q));
  }, [accounts, query]);

  // The answer is the customer's row as it is now; without one, the list is read again.
  const finished = (target) => (words, row) => {
    setGiving(null);
    setCrediting(null);
    setDone(words);
    if (row?.user?.id) setAccounts((list) => list?.map((a) => (a.user?.id === row.user.id ? row : a)) ?? list);
    else load();
    if (target?.user?.id && target.user.id === auth.user?.id) reloadAccount();
  };

  if (missing) {
    return (
      <Page>
        <div className="empty card">
          <h1>Nothing here</h1>
          <p className="muted">This page doesn’t exist.</p>
          <Link to="/" className="btn btn-secondary btn-md">
            <span>Go home</span>
          </Link>
        </div>
      </Page>
    );
  }

  return (
    <Page className="admin-page">
      <div className="page-head">
        <div>
          <h1>Accounts</h1>
          <p className="muted">Every account, with its plan and this month’s credits.</p>
        </div>
      </div>
      {done ? (
        <p className="note note-ok" role="status">
          {done}
        </p>
      ) : null}
      {error ? (
        <ErrorNote error={error} title="The accounts didn't load." onRetry={load} />
      ) : accounts === null ? (
        <ul className="admin-list" aria-label="Loading the accounts">
          {[0, 1, 2].map((i) => (
            <li key={i} className="admin-row card">
              <Skeleton width="45%" height={16} />
              <Skeleton width="70%" height={12} />
            </li>
          ))}
        </ul>
      ) : (
        <>
          <label className="field admin-search" htmlFor={searchId}>
            <span className="field-label">Find an account</span>
            <input
              id={searchId}
              className="input"
              type="search"
              placeholder="Email or name"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
          {shown.length ? (
            <ul className="admin-list" aria-label="Accounts">
              {shown.map((entry) => (
                <AccountRow key={entry.user?.id ?? entry.user?.email} entry={entry} plans={plans} onPlan={setGiving} onCredits={setCrediting} />
              ))}
            </ul>
          ) : (
            <p className="muted">{accounts.length ? 'No account matches that.' : 'There are no accounts yet.'}</p>
          )}
        </>
      )}
      {accounts !== null ? <AdminGallery plans={plans} /> : null}
      <PlanDialog target={giving} plans={plans} onClose={() => setGiving(null)} onDone={finished(giving)} />
      <CreditsDialog target={crediting} onClose={() => setCrediting(null)} onDone={finished(crediting)} />
    </Page>
  );
}
