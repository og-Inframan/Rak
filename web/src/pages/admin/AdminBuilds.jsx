import { useEffect } from 'react';
import { useSearchParams } from 'react-router-dom';
import { listBuilds } from '../../api/admin.js';
import { Badge } from '../../components/ui.jsx';
import { clock } from '../../lib/format.js';
import { AdminEmpty, AdminError, AdminHead, ListSkeleton, Pager, PeriodPicker, useAdminRead } from './AdminBits.jsx';
import { BuildRow } from './AdminProject.jsx';

/** How often the builds are read again while the page is open. */
export const BUILDS_EVERY_MS = 15_000;

const SINCE = [
  { id: '1d', label: 'Last day' },
  { id: '7d', label: '7 days' },
  { id: '30d', label: '30 days' },
];

/**
 * Every build queued or running across RAK, read again every 15 s while the
 * page is open and in front, and the builds that failed, each with why.
 */
export default function AdminBuilds() {
  const [params, setParams] = useSearchParams();
  const asked = params.get('since');
  const since = SINCE.some((s) => s.id === asked) ? asked : '7d';
  const page = Math.max(1, Number(params.get('page')) || 1);
  const { data, error, loading, reload } = useAdminRead((signal) => listBuilds({ since, page }, { signal }), [since, page]);

  useEffect(() => {
    document.title = 'Builds · RAK admin';
  }, []);

  useEffect(() => {
    const t = setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
      reload();
    }, BUILDS_EVERY_MS);
    return () => clearInterval(t);
  }, [reload]);

  const set = (changes) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(changes)) {
      if (v && !(k === 'since' && v === '7d')) next.set(k, String(v));
      else next.delete(k);
    }
    if (!('page' in changes)) next.delete('page');
    setParams(next, { replace: true });
  };

  const active = data?.active ?? [];
  const failures = data?.failures ?? [];
  return (
    <>
      <AdminHead title="Builds" lede="What the builders are doing across RAK, read again every 15 seconds.">
        {data?.at ? (
          <Badge tone="ok" pulse>
            Updated {clock(data.at)}
          </Badge>
        ) : null}
      </AdminHead>
      {error && !data ? (
        <AdminError error={error} title="The builds didn’t load." onRetry={reload} />
      ) : loading && !data ? (
        <ListSkeleton label="Loading the builds" />
      ) : data ? (
        <div className="admin-sections">
          {error ? <AdminError error={error} title="The builds couldn’t be read again." onRetry={reload} /> : null}
          <section className="admin-section" aria-label="Running and queued">
            <h2>Running and queued {active.length ? <span className="admin-count">{active.length}</span> : null}</h2>
            {active.length ? (
              <ul className="admin-list" aria-label="Builds running and queued">
                {active.map((b) => (
                  <BuildRow key={b.id} b={b} withProject />
                ))}
              </ul>
            ) : (
              <AdminEmpty title="Nothing is building">When a customer presses Build it, their build shows here.</AdminEmpty>
            )}
            {data.active_more ? <p className="muted small">And more: the oldest {active.length} are shown.</p> : null}
          </section>
          <section className="admin-section" aria-label="Failures">
            <div className="admin-section-head">
              <h2>Failures</h2>
              <PeriodPicker value={since} onChange={(id) => set({ since: id })} label="Failed in" options={SINCE} />
            </div>
            {failures.length ? (
              <>
                <ul className="admin-list" aria-label="Builds that failed">
                  {failures.map((b) => (
                    <BuildRow key={b.id} b={b} withProject />
                  ))}
                </ul>
                <Pager page={data.page} limit={data.limit} hasMore={data.has_more} onPage={(n) => set({ page: n })} label="Failures' pages" />
              </>
            ) : (
              <AdminEmpty title="No failures">No build failed in this time.</AdminEmpty>
            )}
          </section>
        </div>
      ) : null}
    </>
  );
}
