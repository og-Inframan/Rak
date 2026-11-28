// One row: its facts, the rows expanded with it (an order's items, its
// history, its shop), and what may be done to it now.

import { useCallback, useEffect, useState } from 'react';
import { api, ApiError } from '../api';
import { useApp } from '../ctx';
import { Value } from '../fields';
import { ago, dateTime, guessType, humanize, money, plain, titleOf } from '../format';
import {
  amountField,
  collection,
  expanded,
  flowFieldNames,
  idOf,
  isOwn,
  openActions,
  openSteps,
  photoField,
  rowDeletable,
  rowEditable,
  typeIn,
} from '../model';
import { forget, useRefLabels } from '../refs';
import { Link, navigate } from '../router';
import type { CollectionDoc, FieldDoc, Row } from '../schema';
import { isDirect, MoveDialog, moveIsGrave, moveKey, moveLabel, take, type Move } from '../steps';
import { Banner, Confirm, ErrorBox, Icon, PageSkeleton, Spinner, StateBadge, useToast } from '../ui';

const SKIP = new Set(['id', '_can', 'expand']);

export function RowPage({ coll, id, back = true }: { coll: CollectionDoc; id: string; back?: boolean }) {
  const [row, setRow] = useState<Row | null>(null);
  const [error, setError] = useState<unknown>(null);

  const load = useCallback(async () => {
    try {
      setError(null);
      setRow(await api.get(coll.name, id));
    } catch (e) {
      setError(e);
    }
  }, [coll.name, id]);

  useEffect(() => {
    setRow(null);
    load();
  }, [load]);

  return (
    <>
      {back && !coll.singleton && coll.can.list ? (
        <Link to={`/c/${coll.name}`} className="back">
          <Icon name="back" /> {coll.label}
        </Link>
      ) : null}
      {error ? (
        <ErrorBox
          error={error}
          onRetry={(error as ApiError).status === 404 ? undefined : load}
          title={(error as ApiError).status === 404 ? 'This is not here.' : "This didn't load."}
        />
      ) : !row ? (
        <PageSkeleton />
      ) : (
        <RowView coll={coll} row={row} onRow={setRow} reload={load} />
      )}
    </>
  );
}

export function RowView({
  coll,
  row,
  onRow,
  reload,
  head = true,
  edit = true,
}: {
  coll: CollectionDoc;
  row: Row;
  onRow: (r: Row) => void;
  reload: () => void;
  head?: boolean;
  /** Offer Edit where the row may be changed (a page with an Edit of its own says no). */
  edit?: boolean;
}) {
  const { schema, me } = useApp();
  const toast = useToast();
  const id = idOf(row);
  const name = titleOf(coll, row);
  const labels = useRefLabels(schema, coll);
  const amount = amountField(coll);
  const photo = photoField(coll);
  const [busy, setBusy] = useState('');
  const [dialog, setDialog] = useState<Move | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [notice, setNotice] = useState('');

  const moves: Move[] = [
    ...openSteps(coll, row, me).map((s) => ({ kind: 'step' as const, flow: s.flow, transition: s.transition })),
    ...openActions(coll, row).map((a) => ({ kind: 'action' as const, action: a })),
  ];
  const editable = edit && rowEditable(coll, row);
  const forward = moves.filter((m) => m.kind === 'step' && !moveIsGrave(m));
  const primary = forward[0];
  const rest = [...moves.filter((m) => m !== primary && !moveIsGrave(m)), ...moves.filter((m) => m !== primary && moveIsGrave(m))];

  async function go(m: Move) {
    if (!isDirect(m)) return setDialog(m);
    setBusy(moveKey(m));
    setNotice('');
    try {
      const next = await take(coll, id, m);
      onRow({ ...row, ...next });
      toast(`${moveLabel(m)}.`);
      reload();
    } catch (e) {
      setNotice((e as ApiError).message);
    } finally {
      setBusy('');
    }
  }

  const flows = flowFieldNames(coll);
  const empty = (v: unknown) => v === null || v === undefined || v === '';
  // A ref whose row the person cannot name (a customer's own record, an address) says nothing: it is left out.
  const unnamed = (f: FieldDoc) => {
    if (f.type !== 'ref') return false;
    const v = expanded(row, f.name) ?? row[f.name];
    if (v && typeof v === 'object') return false;
    const to = f.to ? collection(schema, f.to) : undefined;
    return !to || !to.can.list || isOwn(schema, to);
  };
  const fields = coll.fields.filter(
    (f) => f.type !== 'id' && !flows.has(f.name) && f.name !== photo?.name && f.name !== amount?.name && !unnamed(f),
  );
  const filled = fields.filter((f) => !empty(expanded(row, f.name) ?? row[f.name]));
  const blank = fields.filter((f) => empty(expanded(row, f.name) ?? row[f.name]));
  const [showBlank, setShowBlank] = useState(false);
  const shown = showBlank ? fields : filled;
  const expandNames = new Set(coll.expand || []);
  const known = new Set([...coll.fields.map((f) => f.name), ...(coll.computed || []), ...expandNames]);
  const extra = Object.keys(row).filter((k) => !SKIP.has(k) && !known.has(k) && !flows.has(k) && typeof row[k] !== 'object');

  return (
    <article aria-labelledby={head ? 'row-title' : undefined} aria-label={head ? undefined : name}>
      {head ? (
      <header className="rowhead">
        <div className="rowhead__line">
          <h1 id="row-title">{name}</h1>
          {amount && row[amount.name] !== undefined && row[amount.name] !== null ? (
            <span className="rowhead__amount">{money(row[amount.name])}</span>
          ) : null}
        </div>
        {(coll.flows || []).some((f) => row[f.name]) ? (
          <div className="rowcard__badges">
            {(coll.flows || []).map((f) =>
              row[f.name] ? <StateBadge key={f.name} state={String(row[f.name])} label={coll.flows!.length > 1 ? humanize(f.name) : undefined} /> : null,
            )}
          </div>
        ) : null}
        {typeof row.created_at === 'string' ? <p className="muted small">Made {ago(row.created_at)}</p> : null}
        {photo && row[photo.name] ? <img className="rowhead__photo" src={String(row[photo.name])} alt={`${photo.label} of ${name}`} /> : null}
      </header>
      ) : null}

      {moves.length || editable || rowDeletable(coll, row) ? (
        <div className="acts" role="group" aria-label="What to do">
          {primary ? (
            <div className="acts__primary">
              <button type="button" className="btn btn--primary btn--big" onClick={() => go(primary)} disabled={Boolean(busy)}>
                {busy === moveKey(primary) ? <Spinner /> : <Icon name="check" />}
                {moveLabel(primary)}
              </button>
            </div>
          ) : null}
          <div className="acts__row">
            {rest.map((m) => (
              <button
                key={moveKey(m)}
                type="button"
                className={`btn${moveIsGrave(m) ? ' btn--danger' : ''}`}
                onClick={() => go(m)}
                disabled={Boolean(busy)}
              >
                {busy === moveKey(m) ? <Spinner /> : null}
                {moveLabel(m)}
              </button>
            ))}
            {editable ? (
              <Link className="btn" to={`/c/${coll.name}/${encodeURIComponent(id)}/edit`}>
                <Icon name="edit" /> Edit
              </Link>
            ) : null}
            {rowDeletable(coll, row) ? (
              <button type="button" className="btn btn--danger" onClick={() => setDeleting(true)}>
                <Icon name="trash" /> Delete
              </button>
            ) : null}
          </div>
          {notice ? <Banner tone="err">{notice}</Banner> : null}
        </div>
      ) : null}

      <section className="card section" aria-labelledby="facts-h">
        <h2 id="facts-h">Details</h2>
        <dl className="facts">
          {shown.map((f) => (
            <div key={f.name}>
              <dt>{f.label}</dt>
              <dd>
                <RefOrValue field={f} value={expanded(row, f.name) ?? row[f.name]} labels={labels[f.name]} />
              </dd>
            </div>
          ))}
          {(coll.computed || []).map((c) =>
            row[c] !== undefined && typeof row[c] !== 'object' ? (
              <div key={c}>
                <dt>{humanize(c)}</dt>
                <dd>{plain({ type: typeIn(coll.computed_types, c, row[c], guessType) }, row[c])}</dd>
              </div>
            ) : null,
          )}
          {extra.map((k) => (
            <div key={k}>
              <dt>{humanize(k)}</dt>
              <dd>{plain({ type: guessType(k, row[k]) }, row[k])}</dd>
            </div>
          ))}
        </dl>
        {blank.length ? (
          <button type="button" className="btn btn--quiet" style={{ marginTop: 8 }} onClick={() => setShowBlank((v) => !v)} aria-expanded={showBlank}>
            {showBlank ? 'Hide the empty ones' : `Show ${blank.length} empty ${blank.length === 1 ? 'one' : 'ones'}`}
          </button>
        ) : null}
      </section>

      {[...expandNames].map((n) => {
        const v = expanded(row, n);
        if (Array.isArray(v)) return <Related key={n} name={n} rows={v as Row[]} coll={coll} />;
        return null;
      })}

      {dialog ? (
        <MoveDialog
          coll={coll}
          row={row}
          rowTitle={name}
          move={dialog}
          onClose={() => setDialog(null)}
          onDone={(next) => {
            const m = dialog;
            setDialog(null);
            onRow({ ...row, ...next });
            toast(`${moveLabel(m)}.`);
            reload();
          }}
        />
      ) : null}
      {deleting ? (
        <Confirm
          title={`Delete ${name}?`}
          body="It goes for good: it can't be brought back here."
          yes="Delete"
          grave
          onClose={() => setDeleting(false)}
          onYes={async () => {
            await api.remove(coll.name, id);
            forget(coll.name);
            toast(`${name} is deleted.`);
            navigate(`/c/${coll.name}`, { replace: true });
          }}
        />
      ) : null}
    </article>
  );
}

function RefOrValue({ field, value, labels }: { field: FieldDoc; value: unknown; labels?: Map<string, string> }) {
  const { schema } = useApp();
  if (field.type === 'ref' && value !== null && value !== undefined && value !== '') {
    const target = field.to ? collection(schema, field.to) : undefined;
    const key = typeof value === 'object' ? idOf(value as Row) : String(value);
    const named = typeof value === 'object' ? (target ? titleOf(target, value as Row) : '') : labels?.get(String(value)) || '';
    if (!named) return <span className="muted">No. {key}</span>;
    const label = named;
    if (target?.can.get && key) {
      return <Link to={`/c/${target.name}/${encodeURIComponent(key)}`}>{label}</Link>;
    }
    return <>{label}</>;
  }
  return <Value field={field} value={value} labels={labels} />;
}

const HISTORY_TIME = ['at', 'created_at', 'time', 'when'];

/** The rows of another collection read with this one: a history as a timeline, the rest as a table. */
function Related({ name, rows, coll }: { name: string; rows: Row[]; coll: CollectionDoc }) {
  const { schema } = useApp();
  const target = collection(schema, name);
  const label = target?.label || humanize(name);
  const states = new Set((coll.flows || []).flatMap((f) => f.states));
  const timeKey = rows.length ? HISTORY_TIME.find((k) => k in rows[0]) : undefined;
  const stateKey = rows.length
    ? Object.keys(rows[0]).find((k) => typeof rows[0][k] === 'string' && (states.has(String(rows[0][k])) || k === 'status'))
    : undefined;

  if (timeKey && stateKey && !rows.some((r) => 'quantity' in r || 'price' in r)) {
    const sorted = [...rows].sort((a, b) => String(a[timeKey]).localeCompare(String(b[timeKey])));
    return (
      <section className="card section" aria-labelledby={`rel-${name}`}>
        <h2 id={`rel-${name}`}>History</h2>
        {!rows.length ? (
          <p className="muted">Nothing yet.</p>
        ) : (
          <ol className="timeline">
            {sorted.map((r, i) => (
              <li key={idOf(r) || i}>
                <span className="timeline__what">{humanize(String(r[stateKey]))}</span>
                <time className="muted small" dateTime={String(r[timeKey])}>
                  {dateTime(r[timeKey])}
                </time>
              </li>
            ))}
          </ol>
        )}
      </section>
    );
  }

  const back = new Set([coll.name.replace(/s$/, ''), coll.name]);
  const cols: { name: string; label: string; type: string }[] = rows.length
    ? Object.keys(rows[0])
        .filter((k) => !SKIP.has(k) && !back.has(k) && !/_at$/.test(k) && typeof rows[0][k] !== 'object')
        .filter((k) => !(target?.fields.find((f) => f.name === k)?.type === 'ref'))
        .map((k) => {
          const f = target?.fields.find((x) => x.name === k);
          return { name: k, label: f?.label || humanize(k), type: f?.type || guessType(k, rows[0][k]) };
        })
    : [];
  const qty = cols.find((c) => /^(quantity|qty|count)$/.test(c.name));
  const price = cols.find((c) => c.type === 'money' && /price|rate/.test(c.name));
  const lineTotal = qty && price;
  const total = lineTotal ? rows.reduce((s, r) => s + Number(r[qty.name] || 0) * Number(r[price.name] || 0), 0) : 0;
  const num = (t: string) => t === 'money' || t === 'int';

  return (
    <section className="card section" aria-labelledby={`rel-${name}`}>
      <h2 id={`rel-${name}`}>
        {label} <span className="muted small">({rows.length})</span>
      </h2>
      {!rows.length ? (
        <p className="muted">None.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                {cols.map((c) => (
                  <th key={c.name} scope="col" className={num(c.type) ? 'num' : undefined}>
                    {c.label}
                  </th>
                ))}
                {lineTotal ? (
                  <th scope="col" className="num">
                    Amount
                  </th>
                ) : null}
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => (
                <tr key={idOf(r) || i}>
                  {cols.map((c) => (
                    <td key={c.name} className={num(c.type) ? 'num' : undefined}>
                      {plain({ type: c.type }, r[c.name])}
                    </td>
                  ))}
                  {lineTotal ? <td className="num">{money(Number(r[qty.name] || 0) * Number(r[price.name] || 0))}</td> : null}
                </tr>
              ))}
            </tbody>
            {lineTotal ? (
              <tfoot>
                <tr>
                  <td colSpan={cols.length}>Items total</td>
                  <td className="num">{money(total)}</td>
                </tr>
              </tfoot>
            ) : null}
          </table>
        </div>
      )}
    </section>
  );
}
