import { useEffect } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { getOverview } from '../../api/admin.js';
import { Badge, Skeleton } from '../../components/ui.jsx';
import { timeAgo } from '../../lib/format.js';
import { rupees } from '../../lib/plans.js';
import { AdminEmpty, AdminError, AdminHead, PeriodPicker, Stat, useAdminRead } from './AdminBits.jsx';
import { count, creditsSum, periodLabel, PERIODS, tileCredits, tileDollars, tileRupees } from './adminWords.js';

const KNOWN = new Set(PERIODS.map((p) => p.id));

function OverviewSkeleton() {
  return (
    <div className="admin-sections" aria-busy="true" aria-label="Loading the overview">
      {[0, 1, 2].map((i) => (
        <section key={i} className="admin-section">
          <Skeleton width={140} height={18} />
          <div className="admin-stats">
            {[0, 1, 2].map((j) => (
              <div key={j} className="admin-stat">
                <Skeleton width="50%" height={12} />
                <Skeleton width="40%" height={28} />
              </div>
            ))}
          </div>
        </section>
      ))}
    </div>
  );
}

function Section({ title, children, note }) {
  return (
    <section className="admin-section" aria-label={title}>
      <h2>{title}</h2>
      <div className="admin-stats">{children}</div>
      {note ? <p className="muted small">{note}</p> : null}
    </section>
  );
}

/**
 * RAK's business in numbers: who came and pays, what was earned and spent,
 * what is being built and what failed. Each number opens the list it counts;
 * the period is in the address, so a look can be shared.
 */
export default function AdminOverview() {
  const [params, setParams] = useSearchParams();
  const asked = params.get('period');
  const period = KNOWN.has(asked) ? asked : '7d';
  const { data: o, error, loading, reload } = useAdminRead((signal) => getOverview(period, { signal }), [period]);

  useEffect(() => {
    document.title = 'Overview · RAK admin';
  }, []);

  const pick = (id) => setParams(id === '7d' ? {} : { period: id }, { replace: true });
  const inPeriod = periodLabel(period).toLowerCase();
  const qp = period === 'all' ? '' : `&period=${period}`;

  return (
    <>
      <AdminHead title="Overview" lede="RAK’s business at a glance. Each number opens the list it counts.">
        <PeriodPicker value={period} onChange={pick} />
      </AdminHead>
      {error ? (
        <AdminError error={error} title="The overview didn’t load." onRetry={reload} />
      ) : loading && !o ? (
        <OverviewSkeleton />
      ) : o ? (
        <div className="admin-sections">
          <Section title="People">
            <Stat label="Signed up today" value={count(o.signups.today)} to="/admin/accounts?since=today" />
            <Stat label="Last 7 days" value={count(o.signups.week)} to="/admin/accounts?since=7d" />
            <Stat label="Last 30 days" value={count(o.signups.month)} to="/admin/accounts?since=30d" />
            <Stat label="Everyone" value={count(o.people.total)} to="/admin/accounts" />
            <Stat label="On Free" value={count(o.people.by_plan.free)} to="/admin/accounts?plan=free" />
            <Stat label="On Go Live" value={count(o.people.by_plan.go_live)} to="/admin/accounts?plan=go_live" />
            <Stat label="On Pro" value={count(o.people.by_plan.pro)} to="/admin/accounts?plan=pro" />
            {o.people.by_plan.showcase ? (
              <Stat
                label="On Showcase"
                value={count(o.people.by_plan.showcase)}
                hint="RAK's own apps"
                to="/admin/accounts?plan=showcase"
              />
            ) : null}
            <Stat
              label="Paying customers"
              value={count(o.paying)}
              hint={`paid, ${inPeriod}`}
              to={`/admin/payments?status=paid${qp}`}
            />
          </Section>

          <Section
            title="Money"
            note={`Revenue includes GST. Credits are ₹10 of RAK’s real cost each. The planner’s cost is kept only as the credits it was charged.`}
          >
            <Stat
              label="Revenue"
              {...tileRupees(o.revenue.paise)}
              hint={`${count(o.revenue.payments)} payment${o.revenue.payments === 1 ? '' : 's'}, ${rupees(o.revenue.gst_paise)} GST`}
              to={`/admin/payments?status=paid${qp}`}
            />
            <Stat
              label="Credits spent"
              {...tileCredits(o.credits.spent)}
              hint={`planner ${creditsSum(o.credits.spent_by.planner)} · builds ${creditsSum(o.credits.spent_by.builds)} · SMS ${creditsSum(o.credits.spent_by.sms)}`}
              to={`/admin/accounts?sort=spent${period === 'all' ? '&period=all' : qp}`}
            />
            <Stat
              label="Credits granted"
              {...tileCredits(o.credits.granted)}
              hint={`plans’ months; admins gave ${creditsSum(o.credits.given)}, took ${creditsSum(o.credits.taken)}`}
              to="/admin/accounts"
            />
            <Stat
              label="Model cost, builds"
              {...tileDollars(o.cost.builds_micros + o.cost.previews_micros)}
              hint={`≈ ${rupees(o.cost.paise)}, recorded per run`}
              to={`/admin/projects?sort=cost${period === 'all' ? '&period=all' : qp}`}
            />
            <Stat label="Model cost, planner" {...tileRupees(o.cost.planner_paise)} hint="from its credits" />
          </Section>

          <Section title="Projects">
            <Stat label="Planning" value={count(o.projects.by_state.planning)} to="/admin/projects?state=planning" />
            <Stat label="Building" value={count(o.projects.by_state.building)} to="/admin/projects?state=building" />
            <Stat label="Live" value={count(o.projects.by_state.live)} to="/admin/projects?state=live" />
            <Stat
              label="Failed"
              value={count(o.projects.by_state.failed)}
              to="/admin/projects?state=failed"
              tone={o.projects.by_state.failed ? 'err' : undefined}
            />
            <Stat label="Apps live" value={count(o.apps.live)} to="/admin/projects?state=live" />
            <Stat label="On the wall" value={o.apps.on_wall == null ? '—' : count(o.apps.on_wall)} to="/admin/gallery" />
          </Section>

          <Section title="Builds now">
            <Stat label="Running" value={count(o.builds.running)} to="/admin/builds" />
            <Stat label="Queued" value={count(o.builds.queued)} to="/admin/builds" />
            <Stat label="Waiting for Build it" value={count(o.builds.background)} to="/admin/builds" />
            <Stat
              label="Failed, last day"
              value={count(o.failures.day)}
              to="/admin/builds?since=1d"
              tone={o.failures.day ? 'err' : undefined}
            />
          </Section>

          <section className="admin-section" aria-label="Failures in the last day">
            <h2>Failures in the last day</h2>
            {o.failures.recent.length ? (
              <ul className="admin-list">
                {o.failures.recent.map((b) => (
                  <li key={b.id} className="admin-row card">
                    <div className="admin-who">
                      <Link className="admin-name" to={`/admin/projects/${b.project_id}`}>
                        {b.project?.name || 'A project'}
                      </Link>
                      <span className="admin-email">
                        {b.title} · {timeAgo(b.finished_at)}
                      </span>
                    </div>
                    <p className="admin-reason admin-row-mid">{b.error || 'No reason recorded.'}</p>
                    <div className="admin-actions">
                      <Badge tone="err">Failed</Badge>
                    </div>
                  </li>
                ))}
              </ul>
            ) : (
              <AdminEmpty title="Nothing failed">
                No build failed in the last 24 hours. <Link to="/admin/builds">See the builds running now</Link>.
              </AdminEmpty>
            )}
          </section>
        </div>
      ) : null}
    </>
  );
}
