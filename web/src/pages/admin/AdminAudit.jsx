import { useEffect } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { listAudit } from '../../api/admin.js';
import { AdminEmpty, AdminError, AdminHead, FilterChip, FilterSelect, ListSkeleton, Pager, useAdminRead } from './AdminBits.jsx';
import { ACTION_KINDS, actionLabel, detailsWords, when } from './adminWords.js';

const ACTION_OPTIONS = [{ value: '', label: 'Every action' }, ...ACTION_KINDS.map((a) => ({ value: a.id, label: a.label }))];

function AuditRow({ a }) {
  return (
    <li className="admin-row card">
      <div className="admin-who">
        <strong className="admin-name">{actionLabel(a.action)}</strong>
        <span className="admin-email">
          {when(a.at)} · {a.admin_email}
        </span>
      </div>
      <dl className="admin-facts">
        {a.user_id ? (
          <div>
            <dt>Account</dt>
            <dd>
              <Link to={`/admin/accounts/${a.user_id}`}>{a.user_name || a.user_email || 'An account no longer here'}</Link>
            </dd>
          </div>
        ) : null}
        {a.project_id ? (
          <div>
            <dt>Project</dt>
            <dd>
              <Link to={`/admin/projects/${a.project_id}`}>{a.project_name || 'A project no longer here'}</Link>
            </dd>
          </div>
        ) : null}
        {detailsWords(a) ? (
          <div>
            <dt>What</dt>
            <dd>{detailsWords(a)}</dd>
          </div>
        ) : null}
      </dl>
      <p className={a.reason ? 'admin-audit-reason' : 'admin-dim small'}>{a.reason ? `Why: ${a.reason}` : 'No reason given.'}</p>
    </li>
  );
}

/**
 * The audit log: every admin action, and every reading of a customer's
 * conversation, newest first: who, what, about whom, when, and why.
 */
export default function AdminAudit() {
  const [params, setParams] = useSearchParams();
  const action = params.get('action') ?? '';
  const user = params.get('user') ?? '';
  const project = params.get('project') ?? '';
  const page = Math.max(1, Number(params.get('page')) || 1);
  const { data, error, loading, reload } = useAdminRead(
    (signal) => listAudit({ action, user, project, page }, { signal }),
    [action, user, project, page],
  );

  useEffect(() => {
    document.title = 'Audit · RAK admin';
  }, []);

  const set = (changes) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(changes)) {
      if (v) next.set(k, String(v));
      else next.delete(k);
    }
    if (!('page' in changes)) next.delete('page');
    setParams(next, { replace: true });
  };

  const rows = data?.entries ?? [];
  const named = rows[0];
  return (
    <>
      <AdminHead title="Audit log" lede="Everything admins did, and every time one read a customer’s conversation." />
      <div className="admin-filters">
        <FilterSelect label="Action" value={action} onChange={(v) => set({ action: v })} options={ACTION_OPTIONS} />
        {user ? (
          <FilterChip onClear={() => set({ user: '' })} clearLabel="Show every account">
            Account: {named?.user_id === user ? named.user_name || named.user_email : 'one account'}
          </FilterChip>
        ) : null}
        {project ? (
          <FilterChip onClear={() => set({ project: '' })} clearLabel="Show every project">
            Project: {named?.project_id === project ? named.project_name : 'one project'}
          </FilterChip>
        ) : null}
      </div>
      {error ? (
        <AdminError error={error} title="The audit log didn’t load." onRetry={reload} />
      ) : loading && !data ? (
        <ListSkeleton label="Loading the audit log" />
      ) : rows.length ? (
        <>
          <ul className="admin-list" aria-label="Audit log" aria-busy={loading || undefined}>
            {rows.map((a) => (
              <AuditRow key={a.id} a={a} />
            ))}
          </ul>
          <Pager page={data.page} limit={data.limit} hasMore={data.has_more} onPage={(n) => set({ page: n })} />
        </>
      ) : action || user || project ? (
        <AdminEmpty
          title="Nothing matches"
          action={
            <Link className="btn btn-secondary btn-md" to="/admin/audit">
              <span>See all of it</span>
            </Link>
          }
        >
          No admin action matches those filters.
        </AdminEmpty>
      ) : (
        <AdminEmpty title="Nothing yet">
          When an admin gives a plan or credits, hides an app or reads a conversation, it’s kept here.{' '}
          <Link to="/admin/accounts">Go to the accounts</Link>.
        </AdminEmpty>
      )}
    </>
  );
}
