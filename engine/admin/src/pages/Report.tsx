// A report: its values as tiles, its lists as short cards.

import { useCallback, useEffect, useState } from 'react';
import { api } from '../api';
import { useApp } from '../ctx';
import { Field, fromForm, type FormValue } from '../fields';
import { collection, inputFields, typeIn } from '../model';
import { guessType, humanize, plain } from '../format';
import { Link } from '../router';
import type { ReportDoc, ReportListDoc, Row } from '../schema';
import { Badge, Empty, ErrorBox, Sk } from '../ui';

/** A report value's type, as the engine says it (a guess from its name for an engine that does not). */
function valueType(r: ReportDoc, name: string, v: unknown): string {
  return typeIn(r.value_types, name, v, guessType);
}

const NUMERIC = new Set(['int', 'count', 'money']);

export interface ReportState {
  data: Record<string, unknown> | null;
  error: unknown;
  reload: () => void;
  input: Record<string, FormValue>;
  setInput: (name: string, v: FormValue) => void;
}

/** Reads a report, again each minute while it is in view. */
export function useReport(report: ReportDoc): ReportState {
  const { schema } = useApp();
  const [data, setData] = useState<Record<string, unknown> | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [input, setInputs] = useState<Record<string, FormValue>>({});

  const query = Object.fromEntries(
    inputFields(schema, report.input)
      .map((f) => [f.name, fromForm(f, input[f.name] ?? '')])
      .filter(([, v]) => v !== null && v !== '')
      .map(([k, v]) => [k, String(v)]),
  ) as Record<string, string>;
  const qkey = JSON.stringify(query);

  const load = useCallback(async () => {
    try {
      setError(null);
      setData(await api.report(report.name, JSON.parse(qkey)));
    } catch (e) {
      setError(e);
    }
  }, [report.name, qkey]);

  useEffect(() => {
    setData(null);
    load();
    const t = setInterval(() => document.visibilityState === 'visible' && load(), 60_000);
    return () => clearInterval(t);
  }, [load]);

  return { data, error, reload: load, input, setInput: (n, v) => setInputs((s) => ({ ...s, [n]: v })) };
}

export function ReportPage({ report }: { report: ReportDoc }) {
  const state = useReport(report);
  return (
    <section aria-labelledby="report-title">
      <div className="head">
        <h1 id="report-title">{humanize(report.name)}</h1>
      </div>
      <ReportInputs report={report} state={state} />
      <ReportValues report={report} state={state} />
      <ReportLists report={report} state={state} />
    </section>
  );
}

/** What a report may be narrowed to (the owner's "which shop"). */
export function ReportInputs({ report, state }: { report: ReportDoc; state: ReportState }) {
  const { schema } = useApp();
  const fields = inputFields(schema, report.input);
  if (!fields.length) return null;
  return (
    <div className="tools" style={{ maxWidth: 420 }}>
      {fields.map((f) => (
        <div key={f.name} style={{ flex: 1 }}>
          <Field field={f} value={state.input[f.name] ?? ''} onChange={(v) => state.setInput(f.name, v)} empty={`All ${schema.collections.find((c) => c.name === f.to)?.label.toLowerCase() || ''}`.trim()} />
        </div>
      ))}
    </div>
  );
}

export function ReportValues({ report, state }: { report: ReportDoc; state: ReportState }) {
  const { data, error, reload } = state;
  if (error) return <ErrorBox error={error} onRetry={reload} title={`${humanize(report.name)} didn't load.`} />;
  if (!report.values.length) return null;
  if (!data) {
    return (
      <div role="status" aria-busy="true" aria-live="polite">
        <span className="visually-hidden">Loading {humanize(report.name)}…</span>
        <div className="tiles" aria-hidden="true">
          {report.values.map((v) => (
            <div key={v} className="card tile">
              <Sk w="70%" h={14} />
              <Sk w="50%" h={28} />
            </div>
          ))}
        </div>
      </div>
    );
  }
  return (
    <div className="tiles">
      {report.values.map((v) => (
        <div key={v} className={`card tile${lit(v, data[v]) ? ' tile--lit' : ''}`}>
          <span className="tile__label">{humanize(v)}</span>
          <span className="tile__value">{plain({ type: valueType(report, v, data[v]) }, data[v] ?? 0)}</span>
        </div>
      ))}
    </div>
  );
}

// A value that asks for attention: new work waiting.
function lit(name: string, v: unknown): boolean {
  return /(^|_)(new|pending|waiting|due)(_|$)/.test(name) && Number(v) > 0;
}

export function ReportLists({ report, state }: { report: ReportDoc; state: ReportState }) {
  if (!state.data) return null;
  return (
    <>
      {report.lists.map((l) => (
        <ReportList key={l} name={l} rows={Array.isArray(state.data![l]) ? (state.data![l] as Row[]) : null} report={report} />
      ))}
    </>
  );
}

function ReportList({ name, rows, report }: { name: string; rows: Row[] | null; report: ReportDoc }) {
  const { schema } = useApp();
  if (rows === null) return null; // not given to this person
  const label = humanize(name);
  const doc: ReportListDoc | undefined = report.list_docs?.find((l) => l.name === name);
  const typeOf = (k: string, v: unknown) => typeIn(doc?.fields, k, v, guessType);
  // The item field that names its row, and the row's page where the person may open it.
  const target = doc ? collection(schema, doc.from) : undefined;
  const linkKey = doc?.key && target && (target.can.get || target.can.list) ? doc.key : undefined;
  // The key names the row (its link), and is not said as a fact of it.
  const hidden = (k: string) => (doc ? k === doc.key || k === 'id' : k === 'id' || /(^|_)id$/.test(k));
  const keys = (report.list_fields?.[name] || (rows.length ? Object.keys(rows[0]) : [])).filter((k) => !hidden(k));
  const isNum = (k: string) => NUMERIC.has(typeOf(k, rows.find((r) => r[k] !== null && r[k] !== undefined)?.[k]));
  const titleKey = keys.find((k) => !isNum(k)) || keys[0];
  const words = keys.filter((k) => k !== titleKey && !isNum(k));
  const nums = keys.filter((k) => k !== titleKey && isNum(k));
  // One number: it stands at the row's right. Several: named, in a grid.
  const lone = nums.length === 1 ? nums[0] : undefined;
  return (
    <section className="block" aria-labelledby={`rl-${name}`}>
      <h2 id={`rl-${name}`}>{label}</h2>
      {!rows.length ? (
        <div className="card">
          <Empty title={`Nothing in ${label.toLowerCase()}.`} icon="check" />
        </div>
      ) : (
        <ul className="rows rows--grid">
          {rows.map((r, i) => (
            <li key={String((linkKey && r[linkKey]) ?? r.id ?? i)} className="rowcard">
              <div className="rowcard__top">
                <div className="rowcard__main">
                  {linkKey && r[linkKey] !== undefined && r[linkKey] !== null && r[linkKey] !== '' ? (
                    <Link className="rowcard__title" to={`/c/${target!.name}/${encodeURIComponent(String(r[linkKey]))}`}>
                      {String(r[titleKey] ?? '')}
                    </Link>
                  ) : (
                    <strong className="report-title">{String(r[titleKey] ?? '')}</strong>
                  )}
                  {words.length ? (
                    <p className="rowcard__meta">
                      {words
                        .map((k) => plain({ type: typeOf(k, r[k]) }, r[k]))
                        .filter((x) => x && x !== '—')
                        .join(' · ')}
                    </p>
                  ) : null}
                </div>
                {lone ? (
                  <span className="lone">
                    <span className="lone__label">{humanize(lone)}</span>
                    {Number(r[lone]) === 0 && ['int', 'count'].includes(typeOf(lone, r[lone])) ? (
                      <Badge tone="err" plain>
                        0
                      </Badge>
                    ) : (
                      <span className="lone__value">{plain({ type: typeOf(lone, r[lone]) }, r[lone])}</span>
                    )}
                  </span>
                ) : null}
              </div>
              {nums.length > 1 ? (
                <dl className="minis">
                  {nums.map((k) => (
                    <div key={k}>
                      <dt>{humanize(k)}</dt>
                      <dd>{plain({ type: typeOf(k, r[k]) }, r[k])}</dd>
                    </div>
                  ))}
                </dl>
              ) : null}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
