import { useEffect } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { listPayments } from '../../api/admin.js';
import { Badge } from '../../components/ui.jsx';
import { rupees } from '../../lib/plans.js';
import { AdminEmpty, AdminError, AdminHead, FilterSelect, ListSkeleton, Pager, SearchForm, useAdminRead } from './AdminBits.jsx';
import { paymentStatus, PERIODS, when } from './adminWords.js';

const STATUS_OPTIONS = [
  { value: '', label: 'Any status' },
  { value: 'paid', label: 'Paid' },
  { value: 'created', label: 'Not finished' },
  { value: 'failed', label: 'Didn’t go through' },
];
const PERIOD_OPTIONS = PERIODS.map((p) => ({ value: p.id, label: p.label }));

function PaymentRow({ p }) {
  const status = paymentStatus(p.status);
  return (
    <li className="admin-row card">
      <div className="admin-who">
        <Link className="admin-name" to={`/admin/accounts/${p.user.id}`}>
          {p.user.name || p.user.email}
        </Link>
        {p.user.name ? <span className="admin-email">{p.user.email}</span> : null}
      </div>
      <dl className="admin-facts">
        <div>
          <dt>What</dt>
          <dd>{p.product_name}</dd>
        </div>
        <div>
          <dt>Amount</dt>
          <dd>
            {rupees(p.amount_paise)} <span className="admin-until">with {rupees(p.gst_paise)} GST</span>
          </dd>
        </div>
        <div>
          <dt>Status</dt>
          <dd>
            <Badge tone={status.tone}>{status.label}</Badge>
          </dd>
        </div>
        <div>
          <dt>{p.paid_at ? 'Paid on' : 'Started on'}</dt>
          <dd>{when(p.paid_at || p.created_at)}</dd>
        </div>
        <div>
          <dt>Order</dt>
          <dd className="admin-mono">{p.order_id}</dd>
        </div>
      </dl>
    </li>
  );
}

/** Every payment the gateway was asked for, newest first: who, for what, how much, and how it went. Read-only. */
export default function AdminPayments() {
  const [params, setParams] = useSearchParams();
  const status = params.get('status') ?? '';
  const period = params.get('period') ?? 'all';
  const q = params.get('q') ?? '';
  const page = Math.max(1, Number(params.get('page')) || 1);
  const { data, error, loading, reload } = useAdminRead(
    (signal) => listPayments({ status, period: period === 'all' ? '' : period, q, page }, { signal }),
    [status, period, q, page],
  );

  useEffect(() => {
    document.title = 'Payments · RAK admin';
  }, []);

  const set = (changes) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(changes)) {
      if (v && !(k === 'period' && v === 'all')) next.set(k, String(v));
      else next.delete(k);
    }
    if (!('page' in changes)) next.delete('page');
    setParams(next, { replace: true });
  };

  const rows = data?.payments ?? [];
  const filtered = Boolean(status || q || period !== 'all');
  return (
    <>
      <AdminHead
        title="Payments"
        lede={data ? `${(data.total ?? 0).toLocaleString('en-IN')} payment${data.total === 1 ? '' : 's'}${filtered ? ' match' : ''}. Amounts include GST.` : 'What customers paid, through Razorpay.'}
      />
      <div className="admin-filters">
        <SearchForm label="Find a payment" placeholder="Name, email or order" value={q} onSearch={(v) => set({ q: v })} />
        <FilterSelect label="Status" value={status} onChange={(v) => set({ status: v })} options={STATUS_OPTIONS} />
        <FilterSelect label="When" value={period} onChange={(v) => set({ period: v })} options={PERIOD_OPTIONS} />
      </div>
      {error ? (
        <AdminError error={error} title="The payments didn’t load." onRetry={reload} />
      ) : loading && !data ? (
        <ListSkeleton label="Loading the payments" />
      ) : rows.length ? (
        <>
          <ul className="admin-list" aria-label="Payments" aria-busy={loading || undefined}>
            {rows.map((p) => (
              <PaymentRow key={p.id} p={p} />
            ))}
          </ul>
          <Pager page={data.page} limit={data.limit} total={data.total} hasMore={data.has_more} onPage={(n) => set({ page: n })} />
        </>
      ) : filtered ? (
        <AdminEmpty
          title="No payment matches"
          action={
            <Link className="btn btn-secondary btn-md" to="/admin/payments">
              <span>See every payment</span>
            </Link>
          }
        >
          Nothing matches those filters.
        </AdminEmpty>
      ) : (
        <AdminEmpty title="No payments yet">
          When someone buys a plan, it’s listed here. <Link to="/admin/accounts">See the accounts</Link>.
        </AdminEmpty>
      )}
    </>
  );
}
