import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { getMove, listMoves } from '../../api/admin.js';
import Icon from '../../components/Icon.jsx';
import { Badge, Button, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { timeAgo } from '../../lib/format.js';
import { rupees } from '../../lib/plans.js';
import { AdminEmpty, AdminError, AdminHead, FilterSelect, ListSkeleton, Pager, Stat, useAdminRead } from './AdminBits.jsx';
import { count, dollars, MOVE_STATES, moveEnded, moveState, when } from './adminWords.js';
import MoveDialog from './MoveDialog.jsx';

const STATE_OPTIONS = [{ value: '', label: 'Any state' }, ...MOVE_STATES.map((s) => ({ value: s.id, label: s.label }))];

/** A move's report, read when it is opened: what the builder said, and RAK's checks. */
export function MoveReport({ move }) {
  const [report, setReport] = useState(move.report ?? null);
  const [error, setError] = useState(null);
  const load = async () => {
    setError(null);
    try {
      const got = await getMove(move.id);
      setReport(got?.move?.report ?? '');
    } catch (err) {
      setError(err);
    }
  };
  useEffect(() => {
    if (move.report == null) load();
    // Read once, as it is opened.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [move.id]);
  if (error) return <ErrorNote error={error} compact onRetry={load} />;
  if (report == null) return <Skeleton width="60%" height={12} />;
  if (!report) return <p className="muted small">{noReportWords(move)}</p>;
  return <pre className="admin-spec admin-move-report">{report}</pre>;
}

/** Why a move has no report, in a line: it has not written one yet, or it ended without one. */
export function noReportWords(move) {
  if (!moveEnded(move)) return 'No report yet: the builder writes one as the move ends.';
  if (move?.state === 'failed') return 'No report: the move failed before the builder wrote one. Why it failed is above.';
  if (move?.state === 'stopped') return 'No report: the move was stopped before the builder wrote one.';
  return 'No report: the builder wrote none for this move.';
}

/** Where a move stands, in a line: when it was asked for, started, ended, and what it waits for. */
export function moveWhen(m) {
  if (m.finished_at) return `Ended ${timeAgo(m.finished_at)}`;
  if (m.started_at) return `Started ${timeAgo(m.started_at)}`;
  if (m.waiting) return m.waiting;
  return `Asked for ${timeAgo(m.created_at)}`;
}

/** One move: its app, where it stands, who asked and why, what it cost RAK, and its report. */
export function MoveRow({ m, withProject = true }) {
  const [open, setOpen] = useState(false);
  const state = moveState(m.state);
  return (
    <li className="admin-row card">
      <div className="admin-who">
        {withProject ? (
          <Link className="admin-name" to={`/admin/projects/${m.project_id}`}>
            {m.project?.name || 'A project'}
          </Link>
        ) : (
          <strong className="admin-name">Move to rak-engine</strong>
        )}
        <span className="admin-email">{moveWhen(m)}</span>
      </div>
      <dl className="admin-facts">
        <div>
          <dt>State</dt>
          <dd>
            <Badge tone={state.tone} pulse={m.state === 'running'}>
              {state.label}
            </Badge>
          </dd>
        </div>
        <div>
          <dt>Asked by</dt>
          <dd>{m.asked_by_email || 'An admin'}</dd>
        </div>
        <div>
          <dt>Tables</dt>
          <dd>{m.old_tables?.length ? m.old_tables.join(', ') : m.state === 'queued' ? 'Read as it starts' : 'None read'}</dd>
        </div>
        <div>
          <dt>Cost to RAK</dt>
          <dd>
            {dollars(m.cost_micros)} <span className="admin-until">≈ {rupees(m.cost_paise)}</span>
          </dd>
        </div>
      </dl>
      {m.reason ? <p className="admin-move-meta">Why: {m.reason}</p> : null}
      {m.error ? <p className="admin-reason">{m.error}</p> : null}
      {moveEnded(m) || m.state === 'running' ? (
        <div className="admin-actions">
          <button type="button" className="disclosure" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
            <Icon name="chevronDown" size={16} className={open ? 'rot-180' : ''} />
            <span>{open ? 'Hide the report' : 'The report'}</span>
          </button>
        </div>
      ) : null}
      {open ? <MoveReport move={m} /> : null}
    </li>
  );
}

/**
 * The moves of Go apps onto rak-engine: how many are in each state and how
 * many apps are still on Go, each move with its report, and Move every Go
 * app. The moves run one at a time, the next once the one before has ended.
 */
export default function AdminMoves() {
  const [params, setParams] = useSearchParams();
  const state = params.get('state') ?? '';
  const page = Math.max(1, Number(params.get('page')) || 1);
  const [asking, setAsking] = useState(false);
  const [asked, setAsked] = useState(null);
  const { data, error, loading, reload } = useAdminRead((signal) => listMoves({ state, page }, { signal }), [state, page]);

  useEffect(() => {
    document.title = 'Moves to rak-engine · RAK admin';
  }, []);

  // While a move runs or waits, the list is read again now and then.
  const busy = Boolean(data?.counts?.running || data?.counts?.queued);
  useEffect(() => {
    if (!busy) return undefined;
    const t = setInterval(reload, 15000);
    return () => clearInterval(t);
  }, [busy, reload]);

  const set = (changes) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(changes)) {
      if (v) next.set(k, String(v));
      else next.delete(k);
    }
    if (!('page' in changes)) next.delete('page');
    setParams(next, { replace: true });
  };

  const rows = data?.moves ?? [];
  const counts = data?.counts ?? {};
  const onGo = data?.on_go ?? 0;
  return (
    <>
      <AdminHead
        title="Moves to rak-engine"
        lede="Go apps moved onto rak-engine, one at a time: the builder writes app.yaml, RAK checks the live app, and only then is it moved."
      >
        <Button variant="primary" icon="rocket" onClick={() => setAsking(true)} disabled={!onGo}>
          Move every Go app
        </Button>
      </AdminHead>
      {asked ? (
        <p className="note" role="status">
          {asked.length === 1 ? 'A move was asked for.' : `${count(asked.length)} moves were asked for.`} They run one at a time.
        </p>
      ) : null}
      {data ? (
        <div className="admin-stats" role="group" aria-label="Moves by state">
          <Stat label="On Go" value={count(onGo)} hint="Apps still to move" />
          {MOVE_STATES.map((s) => (
            <Stat key={s.id} label={s.label} value={count(counts[s.id])} />
          ))}
        </div>
      ) : null}
      <div className="admin-filters">
        <FilterSelect label="State" value={state} onChange={(v) => set({ state: v })} options={STATE_OPTIONS} />
      </div>
      {error ? (
        <AdminError error={error} title="The moves didn’t load." onRetry={reload} />
      ) : loading && !data ? (
        <ListSkeleton label="Loading the moves" />
      ) : rows.length ? (
        <>
          <ul className="admin-list" aria-label="Moves" aria-busy={loading || undefined}>
            {rows.map((m) => (
              <MoveRow key={m.id} m={m} />
            ))}
          </ul>
          <Pager page={data.page} limit={data.limit} total={data.total} hasMore={data.has_more} onPage={(n) => set({ page: n })} />
        </>
      ) : state ? (
        <AdminEmpty
          title="No move in that state"
          action={
            <Button variant="secondary" onClick={() => set({ state: '' })}>
              Show every move
            </Button>
          }
        />
      ) : (
        <AdminEmpty
          title="No moves yet"
          action={
            onGo ? (
              <Button variant="secondary" onClick={() => setAsking(true)}>
                Move every Go app
              </Button>
            ) : null
          }
        >
          {onGo
            ? `${count(onGo)} app${onGo === 1 ? ' runs' : 's run'} a Go backend. Move one from its page, or every one from here.`
            : 'No app runs a Go backend: there is nothing to move.'}
        </AdminEmpty>
      )}
      <MoveDialog
        open={asking}
        every={onGo}
        onClose={() => setAsking(false)}
        onMoved={(moves) => {
          setAsking(false);
          setAsked(moves);
          reload();
        }}
      />
    </>
  );
}
