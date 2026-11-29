import { useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useAccount } from '../../account/AccountContext.jsx';
import { useAuth } from '../../auth/AuthContext.jsx';
import { getLedger, getPerson } from '../../api/admin.js';
import { getPlans } from '../../api/rak.js';
import { BackLink } from '../../components/Layout.jsx';
import { Badge, Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { displayURL, safeHref, timeAgo } from '../../lib/format.js';
import { chargeWords, creditsWords, dayWords, planName, rupees } from '../../lib/plans.js';
import { CreditsDialog, PlanDialog, PLANS } from './AccountDialogs.jsx';
import { AdminError, useAdminRead } from './AdminBits.jsx';
import { actionLabel, appsFull, appsWords, detailsWords, paymentStatus, projectAppsWords, signInLabel, stateOf, when } from './adminWords.js';

/**
 * The month in a sentence: its days, what work spent, and what admins gave or
 * took apart, so a gift never reads as negative spending.
 */
export function periodWords(period) {
  const parts = [`${dayWords(period.starts_at)} to ${dayWords(period.ends_at)}`];
  const work = Number(period.work ?? period.spent) || 0;
  parts.push(`${creditsWords(Math.max(work, 0))} spent on work`);
  const given = Number(period.given) || 0;
  if (given > 0) parts.push(`${creditsWords(given)} given by admins`);
  else if (given < 0) parts.push(`${creditsWords(-given)} taken by admins`);
  return parts.join(' · ');
}

function PersonSkeleton() {
  return (
    <div className="stack" aria-busy="true" aria-label="Loading the account">
      <Skeleton width={260} height={30} />
      <Skeleton width="50%" height={14} />
      <div className="admin-grid">
        {[0, 1].map((i) => (
          <div key={i} className="card">
            <Skeleton width="40%" height={14} />
            <Skeleton width="70%" height={22} />
          </div>
        ))}
      </div>
    </div>
  );
}

const REF_WORDS = { planner_turn: 'Planner', build_run: 'Builder', sms: 'SMS', admin: 'Admin' };

/** The credit entries, newest first, each with what it was for and, an admin's, why. */
function Ledger({ userId, first, firstMore }) {
  const [entries, setEntries] = useState(first);
  const [more, setMore] = useState(firstMore);
  const [page, setPage] = useState(1);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  useEffect(() => {
    setEntries(first);
    setMore(firstMore);
    setPage(1);
  }, [first, firstMore]);

  const loadMore = async () => {
    setBusy(true);
    setError(null);
    try {
      const next = await getLedger(userId, page + 1);
      setEntries((list) => [...list, ...(next?.entries ?? [])]);
      setMore(Boolean(next?.has_more));
      setPage((n) => n + 1);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  if (!entries.length) return <p className="muted">No credits spent or given yet.</p>;
  return (
    <>
      <ul className="admin-ledger" aria-label="Credit entries">
        {entries.map((e) => (
          <li key={e.id} className="admin-ledger-row">
            <div className="admin-ledger-what">
              <span className="admin-ledger-note">{e.note || REF_WORDS[e.ref] || e.ref}</span>
              <span className="admin-ledger-meta">
                {when(e.at)} · {REF_WORDS[e.ref] ?? e.ref}
                {e.project_name ? (
                  <>
                    {' · '}
                    <Link to={`/admin/projects/${e.project_id}`}>{e.project_name}</Link>
                  </>
                ) : null}
              </span>
              {e.reason ? (
                <span className="admin-ledger-reason">
                  Why: {e.reason}
                  {e.admin_email ? ` (${e.admin_email})` : ''}
                </span>
              ) : null}
            </div>
            <span className={`admin-ledger-credits${e.credits < 0 ? ' is-given' : ''}`}>{chargeWords(e.credits)}</span>
          </li>
        ))}
      </ul>
      <ErrorNote error={error} compact />
      {more ? (
        <Button variant="ghost" size="sm" busy={busy} onClick={loadMore}>
          Show older entries
        </Button>
      ) : null}
    </>
  );
}

/** What admins did about the account, newest first. */
export function AuditList({ rows, empty, allTo }) {
  if (!rows?.length) return <p className="muted">{empty}</p>;
  return (
    <>
      <ul className="admin-audit-list" aria-label="Admin actions">
        {rows.map((a) => (
          <li key={a.id} className="admin-audit-row">
            <strong>{actionLabel(a.action)}</strong>
            <span className="admin-audit-meta">
              {when(a.at)} · {a.admin_email}
            </span>
            {detailsWords(a) ? <span>{detailsWords(a)}</span> : null}
            {a.reason ? <span className="admin-audit-reason">Why: {a.reason}</span> : null}
          </li>
        ))}
      </ul>
      {allTo ? (
        <Link className="admin-more-link" to={allTo}>
          All of it in the audit log
        </Link>
      ) : null}
    </>
  );
}

/**
 * One customer, for an admin: their plan and when it ends, this month's
 * credits and every entry, their payments and projects, when they came and
 * were last seen, and how they sign in. A plan or credits are given here, each
 * with why, which the audit log keeps.
 */
export default function AdminAccount() {
  const { userId } = useParams();
  const auth = useAuth();
  const { reload: reloadAccount } = useAccount();
  const [plans, setPlans] = useState(PLANS);
  const [giving, setGiving] = useState(null);
  const [crediting, setCrediting] = useState(null);
  const [done, setDone] = useState('');
  const { data, error, loading, reload } = useAdminRead((signal) => getPerson(userId, { signal }), [userId]);

  useEffect(() => {
    getPlans()
      .then((d) => {
        if (d?.plans?.length) setPlans(d.plans);
      })
      .catch(() => {});
  }, []);
  useEffect(() => {
    document.title = `${data?.account?.user?.name || data?.account?.user?.email || 'An account'} · RAK admin`;
  }, [data]);

  const finished = (words) => {
    setGiving(null);
    setCrediting(null);
    setDone(words);
    reload();
    if (userId === auth.user?.id) reloadAccount();
  };

  if (error) {
    return (
      <>
        <BackLink to="/admin/accounts">Accounts</BackLink>
        <AdminError error={error} title="This account didn’t load." onRetry={reload} />
      </>
    );
  }
  if (loading && !data) return <PersonSkeleton />;
  if (!data) return null;

  const a = data.account;
  const until = a.plan_until ? dayWords(a.plan_until) : '';
  return (
    <>
      <BackLink to="/admin/accounts">Accounts</BackLink>
      <div className="admin-head">
        <div>
          <h1>{a.user.name || a.user.email}</h1>
          {a.user.name ? <p className="muted">{a.user.email}</p> : null}
        </div>
        <div className="admin-head-tools">
          <Button variant="secondary" size="sm" onClick={() => setGiving(a)} aria-label={`Give ${a.user.email} a plan`}>
            Give a plan
          </Button>
          <Button variant="ghost" size="sm" onClick={() => setCrediting(a)} aria-label={`Give or take ${a.user.email}'s credits`}>
            Change credits
          </Button>
        </div>
      </div>
      {done ? (
        <p className="note note-ok" role="status">
          {done}
        </p>
      ) : null}

      <div className="admin-grid">
        <Card aria-label="The account">
          <h2 className="card-title">Plan</h2>
          <dl className="admin-facts admin-facts-stack">
            <div>
              <dt>Plan</dt>
              <dd>
                <Badge tone={a.plan === 'free' ? 'neutral' : 'accent'}>{planName(a.plan, plans)}</Badge>
                {until ? <span className="admin-until">until {until}</span> : null}
              </dd>
            </div>
            <div>
              <dt>Apps</dt>
              <dd className={appsFull(a) ? 'is-out' : ''}>
                {appsWords(a)}{' '}
                <span className="admin-until">
                  {'across '}
                  {a.projects === 1 ? '1 project' : `${a.projects ?? 0} projects`}
                </span>
              </dd>
            </div>
            <div>
              <dt>Signed up</dt>
              <dd>{dayWords(a.created_at)}</dd>
            </div>
            <div>
              <dt>Last seen</dt>
              <dd>{a.last_seen_at ? timeAgo(a.last_seen_at) : 'Never'}</dd>
            </div>
            <div>
              <dt>Signs in with</dt>
              <dd>{(a.sign_ins ?? []).map(signInLabel).join(', ') || '—'}</dd>
            </div>
            <div>
              <dt>Phone</dt>
              <dd className="admin-dim">None kept</dd>
            </div>
          </dl>
        </Card>
        <Card aria-label="Credits">
          <h2 className="card-title">Credits this month</h2>
          <p className="admin-big">
            {creditsWords(data.period.balance)} <span className="muted small">of {data.period.granted} left</span>
          </p>
          <p className="muted small">{periodWords(data.period)}</p>
        </Card>
      </div>

      <Card aria-label="Credit entries">
        <h2 className="card-title">Credit entries</h2>
        <Ledger userId={userId} first={data.ledger ?? []} firstMore={Boolean(data.ledger_more)} />
      </Card>

      <Card aria-label="Projects">
        <h2 className="card-title">Projects</h2>
        {data.projects?.length ? (
          <ul className="admin-list admin-list-tight">
            {data.projects.map((p) => {
              const state = stateOf(p.state);
              const href = safeHref(p.live_url);
              return (
                <li key={p.id} className="admin-mini-row">
                  <Link to={`/admin/projects/${p.id}`} className="admin-name">
                    {p.name}
                  </Link>
                  <Badge tone={state.tone}>{state.label}</Badge>
                  <span className="admin-dim">{projectAppsWords(p)}</span>
                  {href ? (
                    <a className="admin-address" href={href} target="_blank" rel="noopener noreferrer">
                      {displayURL(p.live_url)}
                    </a>
                  ) : null}
                </li>
              );
            })}
          </ul>
        ) : (
          <p className="muted">No projects yet.</p>
        )}
      </Card>

      <Card aria-label="Payments">
        <h2 className="card-title">Payments</h2>
        {data.payments?.length ? (
          <ul className="admin-ledger">
            {data.payments.map((p) => {
              const status = paymentStatus(p.status);
              return (
                <li key={p.id} className="admin-ledger-row">
                  <div className="admin-ledger-what">
                    <span className="admin-ledger-note">{p.product_name}</span>
                    <span className="admin-ledger-meta">
                      {when(p.created_at)} · <span className="admin-mono">{p.order_id}</span>
                    </span>
                  </div>
                  <span className="admin-ledger-credits">{rupees(p.amount_paise)}</span>
                  <Badge tone={status.tone}>{status.label}</Badge>
                </li>
              );
            })}
          </ul>
        ) : (
          <p className="muted">No payments.</p>
        )}
      </Card>

      <Card aria-label="Admin actions">
        <h2 className="card-title">What admins did</h2>
        <AuditList rows={data.audit} empty="No admin has acted on this account." allTo={`/admin/audit?user=${a.user.id}`} />
      </Card>

      <PlanDialog target={giving} plans={data?.plans?.length ? data.plans : plans} onClose={() => setGiving(null)} onDone={finished} />
      <CreditsDialog target={crediting} onClose={() => setCrediting(null)} onDone={finished} />
    </>
  );
}
