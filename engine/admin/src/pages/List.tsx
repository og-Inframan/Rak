// A collection's rows: its named filters as tabs, a search, an order, and a
// page at a time. Each row is a card with what may be done to it now.

import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api, ApiError } from '../api';
import { useApp } from '../ctx';
import { ago, humanize, money, plain, singular, titleField, titleOf, lowerFirst } from '../format';
import {
  amountField,
  editFields,
  idOf,
  openActions,
  openSteps,
  orderChoices,
  photoField,
  quickToggleOf,
  rowEditable,
  stepperOf,
  summaryFields,
} from '../model';
import { forget, useRefLabels, type Labels } from '../refs';
import { Link, setQuery, useLocation } from '../router';
import type { CollectionDoc, Row } from '../schema';
import { isDirect, MoveDialog, moveKey, moveLabel, take, type Move } from '../steps';
import { Empty, ErrorBox, Icon, ListSkeleton, Spinner, StateBadge, useToast } from '../ui';

const PAGE = 30;
const POLL_MS = 30_000;
const ALL = 'all';

export function ListPage({ coll }: { coll: CollectionDoc }) {
  const { query } = useLocation();
  const filters = coll.filters || [];
  const tab = query.get('tab') || (filters.length ? filters[0] : ALL);
  const q = query.get('q') || '';
  const order = query.get('sort') || '';
  const [search, setSearch] = useState(q);
  const [items, setItems] = useState<Row[] | null>(null);
  const [next, setNext] = useState<string | undefined>();
  const [error, setError] = useState<unknown>(null);
  const [more, setMore] = useState(false);
  const [fresh, setFresh] = useState<Set<string>>(new Set());
  const seen = useRef<Set<string> | null>(null);
  const paged = useRef(false);
  const title = titleField(coll);

  const { me, schema } = useApp();
  // A role with a scope (a shopkeeper's shop) lists its own rows: the scope's
  // ref field is asked for by its value.
  const scoped = useMemo(() => scopedEq(coll, me.scope || {}), [coll, me.scope]);
  const params = useMemo(
    () => ({ filter: tab === ALL ? undefined : tab, q: q || undefined, sort: order || undefined, limit: PAGE, eq: scoped }),
    [tab, q, order, scoped],
  );

  const load = useCallback(
    async (quiet = false) => {
      try {
        const page = await api.list(coll.name, params);
        const rows = page.items || [];
        setError(null);
        setItems(rows);
        setNext(page.next);
        paged.current = false;
        const ids = rows.map(idOf);
        if (quiet && seen.current) {
          const added = ids.filter((i) => !seen.current!.has(i));
          if (added.length) setFresh((f) => new Set([...f, ...added]));
        }
        seen.current = new Set(ids);
      } catch (e) {
        if (!quiet) setError(e);
      }
    },
    [coll.name, params],
  );

  useEffect(() => {
    setItems(null);
    setError(null);
    setFresh(new Set());
    seen.current = null;
    load();
  }, [load]);

  // The first page is read again while it is in view: new rows come in by themselves.
  useEffect(() => {
    const t = setInterval(() => {
      if (document.visibilityState === 'visible' && !paged.current) load(true);
    }, POLL_MS);
    return () => clearInterval(t);
  }, [load]);

  useEffect(() => setSearch(q), [q]);
  const typing = useRef<ReturnType<typeof setTimeout>>();
  const onSearch = (v: string) => {
    setSearch(v);
    clearTimeout(typing.current);
    typing.current = setTimeout(() => setQuery({ q: v.trim() || undefined }), 300);
  };

  async function loadMore() {
    if (!next) return;
    setMore(true);
    try {
      const page = await api.list(coll.name, { ...params, after: next });
      setItems((xs) => [...(xs || []), ...(page.items || [])]);
      setNext(page.next);
      paged.current = true;
    } catch (e) {
      setError(e);
    } finally {
      setMore(false);
    }
  }

  const replace = (row: Row) => setItems((xs) => (xs ? xs.map((x) => (idOf(x) === idOf(row) ? { ...x, ...row } : x)) : xs));

  const labels = useRefLabels(schema, coll);
  const orders = orderChoices(coll, title && title.type === 'text' ? title.name : undefined);
  const tabs = filters.length ? [...filters, ALL] : [];
  const tabLabel = (t: string) => (t === ALL ? 'All' : humanize(t));

  return (
    <section aria-labelledby="list-title">
      <div className="head">
        <h1 id="list-title">{coll.label}</h1>
        {coll.can.create ? (
          <div className="head__actions">
            <Link to={`/c/${coll.name}/new`} className="btn btn--primary">
              <Icon name="plus" /> Add {lowerFirst(singular(coll.label))}
            </Link>
          </div>
        ) : null}
      </div>

      {tabs.length ? (
        <nav className="tabs" aria-label={`${coll.label} by status`}>
          {tabs.map((t) => (
            <Link
              key={t}
              to={`/c/${coll.name}?${new URLSearchParams({ tab: t, ...(q ? { q } : {}), ...(order ? { sort: order } : {}) })}`}
              className="tab"
              aria-current={t === tab ? 'page' : undefined}
            >
              {tabLabel(t)}
            </Link>
          ))}
        </nav>
      ) : null}

      <div className="tools">
        <div className="search">
          <Icon name="search" />
          <label className="visually-hidden" htmlFor="list-q">
            Search {coll.label.toLowerCase()}
          </label>
          <input
            id="list-q"
            className="input"
            type="search"
            placeholder={`Search ${coll.label.toLowerCase()}`}
            value={search}
            onChange={(e) => onSearch(e.target.value)}
            enterKeyHint="search"
          />
        </div>
        <label className="visually-hidden" htmlFor="list-order">
          Order
        </label>
        <select
          id="list-order"
          className="input"
          value={order}
          onChange={(e) => setQuery({ sort: e.target.value || undefined })}
        >
          {orders.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      </div>

      {error && !items ? (
        <ErrorBox error={error} onRetry={() => load()} title={`${coll.label} didn't load.`} />
      ) : !items ? (
        <ListSkeleton label={`Loading ${coll.label.toLowerCase()}…`} />
      ) : !items.length ? (
        q ? (
          <Empty title={`Nothing matches “${q}”.`} icon="search" action={<button type="button" className="btn" onClick={() => setQuery({ q: undefined })}>Clear the search</button>}>
            Try another word, or look in another tab.
          </Empty>
        ) : tab !== ALL ? (
          <Empty
            title={`No ${lowerFirst(coll.label)} in ${tabLabel(tab)}.`}
            action={
              <Link className="btn" to={`/c/${coll.name}?tab=${ALL}`}>
                See all {lowerFirst(coll.label)}
              </Link>
            }
          >
            {coll.flows?.length ? 'New ones show here by themselves.' : ''}
          </Empty>
        ) : (
          <Empty
            title={`No ${lowerFirst(coll.label)} yet.`}
            action={
              coll.can.create ? (
                <Link className="btn btn--primary" to={`/c/${coll.name}/new`}>
                  <Icon name="plus" /> Add the first
                </Link>
              ) : undefined
            }
          >
            {coll.can.create ? `Add the first ${lowerFirst(singular(coll.label))}.` : 'They show here once there are some.'}
          </Empty>
        )
      ) : (
        <>
          {error ? (
            <p className="field__error" role="alert" style={{ marginBottom: 10 }}>
              {(error as Error).message}
            </p>
          ) : null}
          <ul className="rows rows--grid" aria-label={coll.label}>
            {items.map((r) => (
              <RowCard key={idOf(r)} coll={coll} row={r} labels={labels} fresh={fresh.has(idOf(r))} onRow={replace} onMoved={() => load(true)} />
            ))}
          </ul>
          {next ? (
            <div className="more">
              <button type="button" className="btn" onClick={loadMore} disabled={more}>
                {more ? <Spinner /> : null} {more ? 'Loading…' : 'Show more'}
              </button>
            </div>
          ) : null}
        </>
      )}
    </section>
  );
}

/** One row of a list: its name, its states, a few facts, and its steps. */
export function RowCard({
  coll,
  row,
  labels,
  fresh,
  onRow,
  onMoved,
}: {
  coll: CollectionDoc;
  row: Row;
  labels: Labels;
  fresh?: boolean;
  onRow: (row: Row) => void;
  onMoved: () => void;
}) {
  const { me, schema } = useApp();
  const toast = useToast();
  const id = idOf(row);
  const name = titleOf(coll, row);
  const amount = amountField(coll);
  const photo = photoField(coll);
  const summary = summaryFields(schema, coll, me, titleField(coll));
  const editable = rowEditable(coll, row);
  const quick = editable ? quickToggleOf(coll) : undefined;
  const quickAllowed = quick && editFields(coll).some((f) => f.name === quick.name);
  const actions = openActions(coll, row);
  const found = stepperOf(coll);
  // The stepper is the row's where the engine lets the person take its action on it.
  const stepper = found && actions.includes(found.action) ? found : undefined;
  const [busy, setBusy] = useState('');
  const [dialog, setDialog] = useState<Move | null>(null);

  const moves: Move[] = [
    ...openSteps(coll, row, me).map((s) => ({ kind: 'step' as const, flow: s.flow, transition: s.transition })),
    ...actions.filter((a) => a !== found?.action).map((a) => ({ kind: 'action' as const, action: a })),
  ];
  // The steps that move a row on come first, then those that ask, then the grave.
  const ranked = [...moves.filter(isDirect), ...moves.filter((m) => !isDirect(m))].slice(0, 4);
  const primary = ranked.find((m) => isDirect(m) && m.kind === 'step');

  async function go(m: Move) {
    if (!isDirect(m)) return setDialog(m);
    setBusy(moveKey(m));
    try {
      const next = await take(coll, id, m);
      onRow(next);
      toast(`${name}: ${moveLabel(m)}.`);
      onMoved();
    } catch (e) {
      toast((e as ApiError).message, true);
    } finally {
      setBusy('');
    }
  }

  async function toggle(v: boolean) {
    if (!quick) return;
    setBusy('toggle');
    onRow({ ...row, [quick.name]: v });
    try {
      const next = await api.update(coll.name, id, { [quick.name]: v });
      onRow(next);
      forget(coll.name);
    } catch (e) {
      onRow({ ...row, [quick.name]: !v });
      toast((e as ApiError).message, true);
    } finally {
      setBusy('');
    }
  }

  async function step(delta: number) {
    if (!stepper) return;
    const k = stepper.input.name;
    const field = stepper.field?.name;
    setBusy('step');
    if (field) onRow({ ...row, [field]: Math.max(0, Number(row[field] || 0) + delta) });
    try {
      const next = await api.action(coll.name, id, stepper.action.name, { [k]: delta });
      onRow(next);
    } catch (e) {
      if (field) onRow(row);
      toast((e as ApiError).message, true);
    } finally {
      setBusy('');
    }
  }

  const meta = summary
    .map((f) => {
      const v = row[f.name];
      if (v === null || v === undefined || v === '') return '';
      if (f.type === 'ref') {
        if (typeof v === 'object') return titleRef(v as Row);
        return labels[f.name]?.get(String(v)) || '';
      }
      return plain(f, v);
    })
    .filter((s, i, all) => s && s !== '—' && all.indexOf(s) === i)
    .slice(0, 3);
  const when = coll.flows?.length && typeof row.created_at === 'string' ? ago(row.created_at) : '';

  const flowStates = (coll.flows || []).map((f) => ({ flow: f, state: row[f.name] }));
  const thumb = photo ? row[photo.name] : undefined;

  return (
    <li className={`rowcard${fresh ? ' rowcard--fresh' : ''}`}>
      <div className="rowcard__top">
        {photo ? (
          thumb ? (
            <img className="rowcard__thumb" src={String(thumb)} alt="" loading="lazy" />
          ) : (
            <span className="rowcard__thumb rowcard__thumb--none" aria-hidden="true">
              {name.charAt(0).toUpperCase()}
            </span>
          )
        ) : null}
        <div className="rowcard__main">
          {coll.can.get ? (
            <Link className="rowcard__title" to={`/c/${coll.name}/${encodeURIComponent(id)}`}>
              {name}
              {fresh ? <span className="visually-hidden"> (new)</span> : null}
            </Link>
          ) : (
            <strong className="report-title">{name}</strong>
          )}
          {meta.length ? <p className="rowcard__meta">{meta.join(' · ')}</p> : null}
          {when ? <p className="rowcard__when">{when}</p> : null}
        </div>
        {amount && row[amount.name] !== undefined && row[amount.name] !== null ? (
          <span className="rowcard__amount">{money(row[amount.name])}</span>
        ) : null}
      </div>

      {flowStates.some((s) => s.state) || fresh ? (
        <div className="rowcard__badges">
          {fresh ? <span className="badge badge--warn badge--plain">New</span> : null}
          {flowStates.map(({ flow, state }) =>
            state ? <StateBadge key={flow.name} state={String(state)} /> : null,
          )}
        </div>
      ) : null}

      {ranked.length || (quick && quickAllowed) || stepper ? (
        <div className="rowcard__acts">
          {ranked.map((m) => {
            const k = moveKey(m);
            const isPrimary = m === primary;
            const grave = !isDirect(m) && m.kind === 'step' && /cancel|reject|refund|void|delete|remove/i.test(`${m.transition.name}`);
            return (
              <button
                key={k}
                type="button"
                className={`btn${isPrimary ? ' btn--primary' : grave ? ' btn--quiet' : ''}`}
                disabled={Boolean(busy)}
                onClick={() => go(m)}
              >
                {busy === k ? <Spinner /> : null}
                {moveLabel(m)}
              </button>
            );
          })}
          {stepper ? (
            <span className="stepper" role="group" aria-label={`${stepper.field?.label || stepper.action.label} of ${name}`}>
              {stepper.field ? <span className="stepper__label">{stepper.field.label}</span> : null}
              <button
                type="button"
                className="btn"
                aria-label={`One less: ${name}`}
                disabled={Boolean(busy) || (stepper.field ? Number(row[stepper.field.name] || 0) <= 0 : false)}
                onClick={() => step(-1)}
              >
                −
              </button>
              {stepper.field ? (
                <span className="stepper__value" aria-live="polite">
                  {String(row[stepper.field.name] ?? 0)}
                </span>
              ) : null}
              <button type="button" className="btn" aria-label={`One more: ${name}`} disabled={Boolean(busy)} onClick={() => step(1)}>
                +
              </button>
            </span>
          ) : null}
          {quick && quickAllowed ? (
            <label className="switch switch--compact" style={{ marginLeft: 'auto' }}>
              <input
                type="checkbox"
                role="switch"
                checked={Boolean(row[quick.name])}
                disabled={busy === 'toggle'}
                onChange={(e) => toggle(e.target.checked)}
                aria-label={`${quick.label}: ${name}`}
              />
              <span aria-hidden="true">{quick.label}</span>
            </label>
          ) : null}
        </div>
      ) : null}

      {dialog ? (
        <MoveDialog
          coll={coll}
          row={row}
          rowTitle={name}
          move={dialog}
          onClose={() => setDialog(null)}
          onDone={(next) => {
            setDialog(null);
            onRow(next);
            toast(`${name}: ${moveLabel(dialog)}.`);
            onMoved();
          }}
        />
      ) : null}
    </li>
  );
}

/** The ref fields of coll that the person's scope fixes, with their values. */
export function scopedEq(coll: CollectionDoc, scope: Record<string, string>): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  for (const f of coll.fields) if (f.type === 'ref' && scope[f.name] !== undefined) out[f.name] = String(scope[f.name]);
  return Object.keys(out).length ? out : undefined;
}

function titleRef(r: Row): string {
  return String(r.name ?? r.title ?? r.label ?? r.id ?? '');
}

