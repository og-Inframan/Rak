import { useEffect } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { listProjects } from '../../api/admin.js';
import { Badge } from '../../components/ui.jsx';
import { displayURL, safeHref, timeAgo } from '../../lib/format.js';
import { planName } from '../../lib/plans.js';
import { AdminEmpty, AdminError, AdminHead, FilterSelect, ListSkeleton, Pager, SearchForm, useAdminRead } from './AdminBits.jsx';
import { backendOf, dollars, moveState, periodLabel, PERIODS, STATES, stateOf } from './adminWords.js';

const STATE_OPTIONS = [{ value: '', label: 'Any state' }, ...STATES.map((s) => ({ value: s.id, label: s.label }))];
const PLAN_OPTIONS = [
  { value: '', label: 'Any plan' },
  { value: 'free', label: 'Free' },
  { value: 'go_live', label: 'Go Live' },
  { value: 'pro', label: 'Pro' },
];
const SORT_OPTIONS = [
  { value: '', label: 'Newest activity' },
  { value: 'cost', label: 'Cost the most' },
];
const PERIOD_OPTIONS = PERIODS.map((p) => ({ value: p.id, label: p.label }));

function ProjectRow({ p, sorted, period }) {
  const state = stateOf(p.state);
  const href = safeHref(p.live_url);
  return (
    <li className="admin-row card">
      <div className="admin-who">
        <Link className="admin-name" to={`/admin/projects/${p.id}`}>
          {p.name}
        </Link>
        <span className="admin-email">
          <Link to={`/admin/accounts/${p.owner?.id}`}>{p.owner?.name || p.owner?.email}</Link>
        </span>
      </div>
      <dl className="admin-facts">
        <div>
          <dt>State</dt>
          <dd>
            <Badge tone={state.tone} pulse={p.state === 'building'}>
              {state.label}
            </Badge>
          </dd>
        </div>
        <div>
          <dt>Plan</dt>
          <dd>{planName(p.owner?.plan)}</dd>
        </div>
        <div>
          <dt>Backend</dt>
          <dd>
            {backendOf(p.backend).label}
            {p.move && p.move.state !== 'live' ? (
              <>
                {' '}
                <Badge tone={moveState(p.move.state).tone} pulse={p.move.state === 'running'}>
                  {moveState(p.move.state).label}
                </Badge>
              </>
            ) : null}
          </dd>
        </div>
        <div>
          <dt>Last active</dt>
          <dd>{timeAgo(p.active_at)}</dd>
        </div>
        {sorted ? (
          <div>
            <dt>Cost, {periodLabel(period).toLowerCase()}</dt>
            <dd>{dollars(p.cost_micros)}</dd>
          </div>
        ) : null}
        {href ? (
          <div>
            <dt>Address</dt>
            <dd>
              <a className="admin-address" href={href} target="_blank" rel="noopener noreferrer">
                {displayURL(p.live_url)}
              </a>
            </dd>
          </div>
        ) : null}
      </dl>
      {p.state === 'failed' && p.error ? <p className="admin-reason">{p.error}</p> : null}
    </li>
  );
}

/**
 * Every project, the newest activity first or by what its builds cost: found
 * by its name, slug or owner, filtered by its state and its owner's plan.
 * Each opens its page.
 */
export default function AdminProjects() {
  const [params, setParams] = useSearchParams();
  const q = params.get('q') ?? '';
  const state = params.get('state') ?? '';
  const plan = params.get('plan') ?? '';
  const sort = params.get('sort') ?? '';
  const period = params.get('period') ?? '30d';
  const page = Math.max(1, Number(params.get('page')) || 1);
  const { data, error, loading, reload } = useAdminRead(
    (signal) => listProjects({ q, state, plan, sort, period: sort ? period : '', page }, { signal }),
    [q, state, plan, sort, period, page],
  );

  useEffect(() => {
    document.title = 'Projects · RAK admin';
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

  const rows = data?.projects ?? [];
  const filtered = Boolean(q || state || plan);
  return (
    <>
      <AdminHead
        title="Projects"
        lede={data ? `${(data.total ?? 0).toLocaleString('en-IN')} project${data.total === 1 ? '' : 's'}${filtered ? ' match' : ''}.` : 'Every app being planned, built or live.'}
      />
      <div className="admin-filters">
        <SearchForm label="Find a project" placeholder="Name, slug or owner" value={q} onSearch={(v) => set({ q: v })} />
        <FilterSelect label="State" value={state} onChange={(v) => set({ state: v })} options={STATE_OPTIONS} />
        <FilterSelect label="Owner’s plan" value={plan} onChange={(v) => set({ plan: v })} options={PLAN_OPTIONS} />
        <FilterSelect label="Order" value={sort} onChange={(v) => set({ sort: v })} options={SORT_OPTIONS} />
        {sort === 'cost' ? <FilterSelect label="Cost in" value={period} onChange={(v) => set({ period: v })} options={PERIOD_OPTIONS} /> : null}
      </div>
      {error ? (
        <AdminError error={error} title="The projects didn’t load." onRetry={reload} />
      ) : loading && !data ? (
        <ListSkeleton label="Loading the projects" />
      ) : rows.length ? (
        <>
          <ul className="admin-list" aria-label="Projects" aria-busy={loading || undefined}>
            {rows.map((p) => (
              <ProjectRow key={p.id} p={p} sorted={sort === 'cost'} period={period} />
            ))}
          </ul>
          <Pager page={data.page} limit={data.limit} total={data.total} hasMore={data.has_more} onPage={(n) => set({ page: n })} />
        </>
      ) : filtered ? (
        <AdminEmpty
          title="No project matches"
          action={
            <Link className="btn btn-secondary btn-md" to="/admin/projects">
              <span>Clear the filters</span>
            </Link>
          }
        >
          Nothing matches {q ? `“${q}”` : 'those filters'}.
        </AdminEmpty>
      ) : (
        <AdminEmpty title="No projects yet">When a customer starts an app, it’s listed here.</AdminEmpty>
      )}
    </>
  );
}
