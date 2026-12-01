import { useEffect } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { listAccounts } from '../../api/admin.js';
import { Badge } from '../../components/ui.jsx';
import { timeAgo } from '../../lib/format.js';
import { creditsWords, dayWords, planName } from '../../lib/plans.js';
import { AdminEmpty, AdminError, AdminHead, FilterSelect, ListSkeleton, Pager, SearchForm, useAdminRead } from './AdminBits.jsx';
import { appsFull, appsWords, creditsSum, periodLabel, PERIODS, signInLabel } from './adminWords.js';

const PLAN_OPTIONS = [
  { value: '', label: 'Any plan' },
  { value: 'free', label: 'Free' },
  { value: 'go_live', label: 'Go Live' },
  { value: 'pro', label: 'Pro' },
];

const SINCE_OPTIONS = [
  { value: '', label: 'Any time' },
  { value: 'today', label: 'Today' },
  { value: '7d', label: 'Last 7 days' },
  { value: '30d', label: 'Last 30 days' },
];

const SORT_OPTIONS = [
  { value: '', label: 'Newest first' },
  { value: 'spent', label: 'Spent the most' },
];

const PERIOD_OPTIONS = PERIODS.map((p) => ({ value: p.id, label: p.label }));

function AccountRow({ entry, sorted, period }) {
  const until = entry.plan_until ? dayWords(entry.plan_until) : '';
  const out = Number(entry.balance) <= 0;
  return (
    <li className="admin-row card">
      <div className="admin-who">
        <Link className="admin-name" to={`/admin/accounts/${entry.user.id}`}>
          {entry.user.name || entry.user.email}
        </Link>
        {entry.user.name ? <span className="admin-email">{entry.user.email}</span> : null}
      </div>
      <dl className="admin-facts">
        <div>
          <dt>Plan</dt>
          <dd>
            <Badge tone={entry.plan === 'free' ? 'neutral' : 'accent'}>{planName(entry.plan)}</Badge>
            {until ? <span className="admin-until">until {until}</span> : null}
          </dd>
        </div>
        <div>
          <dt>Credits</dt>
          <dd className={out ? 'is-out' : ''}>
            {creditsWords(entry.balance)} of {entry.granted}
          </dd>
        </div>
        {sorted ? (
          <div>
            <dt>Spent, {periodLabel(period).toLowerCase()}</dt>
            <dd>{creditsSum(entry.spent)}</dd>
          </div>
        ) : null}
        <div>
          <dt>Apps</dt>
          <dd className={appsFull(entry) ? 'is-out' : ''}>{appsWords(entry)}</dd>
        </div>
        <div>
          <dt>Projects</dt>
          <dd>{entry.projects ?? 0}</dd>
        </div>
        <div>
          <dt>Signed up</dt>
          <dd>{dayWords(entry.created_at)}</dd>
        </div>
        <div>
          <dt>Last seen</dt>
          <dd>{entry.last_seen_at ? timeAgo(entry.last_seen_at) : 'Never'}</dd>
        </div>
        <div>
          <dt>Signs in with</dt>
          <dd>{(entry.sign_ins ?? []).map(signInLabel).join(', ') || '—'}</dd>
        </div>
      </dl>
    </li>
  );
}

/**
 * Every account, newest first or by what it spent: found by name or email,
 * filtered by plan and when it signed up, a page at a time. Each opens the
 * person's page.
 */
export default function AdminAccounts() {
  const [params, setParams] = useSearchParams();
  const q = params.get('q') ?? '';
  const plan = params.get('plan') ?? '';
  const since = params.get('since') ?? '';
  const sort = params.get('sort') ?? '';
  const period = params.get('period') ?? '30d';
  const page = Math.max(1, Number(params.get('page')) || 1);
  const { data, error, loading, reload } = useAdminRead(
    (signal) => listAccounts({ q, plan, since, sort, period: sort ? period : '', page }, { signal }),
    [q, plan, since, sort, period, page],
  );

  useEffect(() => {
    document.title = 'Accounts · RAK admin';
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

  const rows = data?.accounts ?? [];
  const filtered = Boolean(q || plan || since);
  return (
    <>
      <AdminHead
        title="Accounts"
        lede={data ? `${(data.total ?? 0).toLocaleString('en-IN')} account${data.total === 1 ? '' : 's'}${filtered ? ' match' : ''}.` : 'Everyone who signed up.'}
      />
      <div className="admin-filters">
        <SearchForm label="Find an account" placeholder="Name or email" value={q} onSearch={(v) => set({ q: v })} />
        <FilterSelect label="Plan" value={plan} onChange={(v) => set({ plan: v })} options={PLAN_OPTIONS} />
        <FilterSelect label="Signed up" value={since} onChange={(v) => set({ since: v })} options={SINCE_OPTIONS} />
        <FilterSelect label="Order" value={sort} onChange={(v) => set({ sort: v })} options={SORT_OPTIONS} />
        {sort === 'spent' ? <FilterSelect label="Spent in" value={period} onChange={(v) => set({ period: v })} options={PERIOD_OPTIONS} /> : null}
      </div>
      <p className="muted small admin-note">RAK keeps no phone numbers of its customers yet: they sign in with Google.</p>
      {error ? (
        <AdminError error={error} title="The accounts didn’t load." onRetry={reload} />
      ) : loading && !data ? (
        <ListSkeleton label="Loading the accounts" />
      ) : rows.length ? (
        <>
          <ul className="admin-list" aria-label="Accounts" aria-busy={loading || undefined}>
            {rows.map((entry) => (
              <AccountRow key={entry.user.id} entry={entry} sorted={sort === 'spent'} period={period} />
            ))}
          </ul>
          <Pager page={data.page} limit={data.limit} total={data.total} hasMore={data.has_more} onPage={(n) => set({ page: n })} />
        </>
      ) : filtered ? (
        <AdminEmpty
          title="No account matches"
          action={
            <Link className="btn btn-secondary btn-md" to="/admin/accounts">
              <span>Clear the filters</span>
            </Link>
          }
        >
          Nothing matches {q ? `“${q}”` : 'those filters'}.
        </AdminEmpty>
      ) : (
        <AdminEmpty title="No accounts yet">When someone signs in to RAK, they’re listed here.</AdminEmpty>
      )}
    </>
  );
}
