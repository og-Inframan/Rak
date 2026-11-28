// An export: a date range (where it has one) and the download.

import { useState } from 'react';
import { ApiError, download } from '../api';
import { useApp } from '../ctx';
import { Field, fromForm, type FormValue } from '../fields';
import { inputFields } from '../model';
import { humanize, today } from '../format';
import type { ExportDoc } from '../schema';
import { Banner, Icon, Spinner, useToast } from '../ui';

const PRESETS: { label: string; from: () => string; to: () => string }[] = [
  { label: 'Today', from: () => today(), to: () => today() },
  { label: 'Last 7 days', from: () => today(-6), to: () => today() },
  { label: 'This month', from: () => `${today().slice(0, 8)}01`, to: () => today() },
  { label: 'Last 30 days', from: () => today(-29), to: () => today() },
];

export function ExportPage({ exp }: { exp: ExportDoc }) {
  const toast = useToast();
  const { schema } = useApp();
  const extraFields = inputFields(schema, exp.input);
  const [from, setFrom] = useState(() => today(-29));
  const [to, setTo] = useState(() => today());
  const [extra, setExtra] = useState<Record<string, FormValue>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<ApiError | null>(null);
  const label = humanize(exp.name);

  async function go(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const input: Record<string, string> = {};
    if (exp.range) {
      input.from = from;
      input.to = to;
    }
    for (const f of extraFields) {
      const v = fromForm(f, extra[f.name] ?? '');
      if (v !== null && v !== '') input[f.name] = String(v);
    }
    try {
      const file = await download(exp.name, input, `${exp.name}${exp.range ? `-${from}-to-${to}` : ''}.${exp.format || 'csv'}`);
      toast(`${file} is downloaded.`);
    } catch (err) {
      setError(err as ApiError);
    } finally {
      setBusy(false);
    }
  }

  const at = (f: string) => (error && error.field === f ? error.message : undefined);
  const general = error && !(error.field && ['from', 'to', ...extraFields.map((f) => f.name)].includes(error.field)) ? error.message : '';

  return (
    <section aria-labelledby="export-title">
      <div className="head">
        <h1 id="export-title">
          {label} <span className="muted">({(exp.format || 'csv').toUpperCase()})</span>
        </h1>
      </div>
      <form className="form card section" onSubmit={go} noValidate>
        <p className="muted">A spreadsheet of {label.toLowerCase()}, one row each{exp.range ? ', made in the days you choose' : ''}.</p>
        {exp.range ? (
          <>
            <div className="presets" role="group" aria-label="Choose the days">
              {PRESETS.map((p) => {
                const on = from === p.from() && to === p.to();
                return (
                  <button
                    key={p.label}
                    type="button"
                    className="tab"
                    aria-pressed={on}
                    onClick={() => {
                      setFrom(p.from());
                      setTo(p.to());
                    }}
                  >
                    {p.label}
                  </button>
                );
              })}
            </div>
            <div className="daterow">
              <DateField id="x-from" label="From" value={from} onChange={setFrom} error={at('from')} />
              <DateField id="x-to" label="To" value={to} onChange={setTo} error={at('to')} />
            </div>
            {exp.max_days ? <p className="field__hint">At most {exp.max_days} days at a time.</p> : null}
          </>
        ) : null}
        {extraFields.map((f) => (
          <Field
            key={f.name}
            field={f}
            value={extra[f.name] ?? ''}
            error={at(f.name)}
            empty={`All ${schema.collections.find((c) => c.name === f.to)?.label.toLowerCase() || ''}`.trim()}
            onChange={(v) => setExtra((s) => ({ ...s, [f.name]: v }))}
          />
        ))}
        {general ? <Banner tone="err">{general}</Banner> : null}
        <div>
          <button type="submit" className="btn btn--primary btn--big" disabled={busy}>
            {busy ? <Spinner /> : <Icon name="download" />}
            {busy ? 'Making the file…' : `Download ${(exp.format || 'csv').toUpperCase()}`}
          </button>
        </div>
        {exp.columns.length ? (
          <div className="field">
            <span className="field__label">What it has</span>
            <div className="chips">
              {exp.columns.map((c) => (
                <span key={c} className="chip">
                  {c}
                </span>
              ))}
            </div>
          </div>
        ) : null}
      </form>
    </section>
  );
}

function DateField({ id, label, value, onChange, error }: { id: string; label: string; value: string; onChange: (v: string) => void; error?: string }) {
  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <input
        id={id}
        className="input"
        type="date"
        value={value}
        max={today()}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? `${id}-e` : undefined}
      />
      {error ? (
        <p id={`${id}-e`} className="field__error">
          {error}
        </p>
      ) : null}
    </div>
  );
}
