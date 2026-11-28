// A row's form: a new row, or a row changed. It shows only the fields the
// person may write, and puts a refusal at the field it is about.

import { useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../api';
import { useApp } from '../ctx';
import { Field, fromForm, startValue, toForm, type FormValue } from '../fields';
import { lowerFirst, singular, titleOf } from '../format';
import { createFields, editFields, idOf, rowEditable, scopedValue } from '../model';
import { forget } from '../refs';
import { Link, navigate } from '../router';
import type { CollectionDoc, FieldDoc, Row } from '../schema';
import { Banner, Empty, ErrorBox, Icon, PageSkeleton, Spinner, useToast } from '../ui';

export function FormPage({ coll, id }: { coll: CollectionDoc; id?: string }) {
  const [row, setRow] = useState<Row | null>(null);
  const [error, setError] = useState<unknown>(null);

  useEffect(() => {
    if (!id) return;
    let alive = true;
    setRow(null);
    api
      .get(coll.name, id)
      .then((r) => alive && setRow(r))
      .catch((e) => alive && setError(e));
    return () => {
      alive = false;
    };
  }, [coll.name, id]);

  if (id && error) return <ErrorBox error={error} title="This didn't load." />;
  if (id && !row) return <PageSkeleton />;
  if (row && !rowEditable(coll, row)) {
    return (
      <Empty title={`You can't change ${titleOf(coll, row)}.`} icon="edit">
        It is not yours to change.{' '}
        <Link to={`/c/${coll.name}/${encodeURIComponent(idOf(row))}`}>See it</Link>
      </Empty>
    );
  }
  return <RowForm coll={coll} row={row || undefined} />;
}

export function RowForm({ coll, row, onSaved }: { coll: CollectionDoc; row?: Row; onSaved?: (r: Row) => void }) {
  const { me } = useApp();
  const toast = useToast();
  const isNew = !row;
  const fields = isNew ? createFields(coll) : editFields(coll);
  const locked = (f: FieldDoc) => (isNew ? scopedValue(me, f) : undefined);
  const [values, setValues] = useState<Record<string, FormValue>>(() =>
    Object.fromEntries(
      fields.map((f) => {
        const lock = locked(f);
        if (lock !== undefined) return [f.name, lock];
        return [f.name, isNew ? startValue(f) : toForm(f, row![f.name])];
      }),
    ),
  );
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [banner, setBanner] = useState('');
  const [busy, setBusy] = useState(false);
  const inputs = useRef<Record<string, HTMLElement | null>>({});
  const top = useRef<HTMLDivElement>(null);
  const name = row ? titleOf(coll, row) : '';
  const back = row ? `/c/${coll.name}/${encodeURIComponent(idOf(row))}` : `/c/${coll.name}`;
  const what = lowerFirst(singular(coll.label));
  // Where a refusal lands, once the form is back from being sent (its inputs are disabled meanwhile).
  const [focusOn, setFocusOn] = useState<{ name: string } | null>(null);
  useEffect(() => {
    if (!focusOn) return;
    if (focusOn.name) {
      const el = inputs.current[focusOn.name];
      el?.focus();
      el?.scrollIntoView?.({ block: 'center' });
    } else {
      top.current?.scrollIntoView?.({ block: 'start' });
      top.current?.focus();
    }
  }, [focusOn]);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setErrors({});
    setBanner('');
    const body: Record<string, unknown> = {};
    for (const f of fields) {
      const v = fromForm(f, values[f.name]);
      if (isNew) {
        // A field left empty is not sent, so its default fills it.
        if (v === null || v === '') continue;
        body[f.name] = v;
      } else {
        const before = fromForm(f, toForm(f, row![f.name]));
        if (JSON.stringify(before) !== JSON.stringify(v)) body[f.name] = v;
      }
    }
    if (!isNew && !Object.keys(body).length) {
      setBusy(false);
      toast('Nothing changed.');
      navigate(back);
      return;
    }
    try {
      const saved = isNew ? await api.create(coll.name, body) : await api.update(coll.name, idOf(row), body);
      forget(coll.name);
      toast(isNew ? `${titleOf(coll, saved)} is added.` : 'Saved.');
      if (onSaved) onSaved(saved);
      else navigate(coll.singleton ? `/c/${coll.name}` : `/c/${coll.name}/${encodeURIComponent(idOf(saved) || idOf(row))}`, { replace: true });
    } catch (err) {
      const ae = err as ApiError;
      setBusy(false);
      const f = ae.field ? fields.find((x) => x.name === ae.field) : undefined;
      if (f) {
        setErrors({ [f.name]: ae.message });
        setFocusOn({ name: f.name });
      } else {
        setBanner(ae.message);
        setFocusOn({ name: '' });
      }
    }
  }

  return (
    <section aria-labelledby="form-title">
      <Link to={back} className="back">
        <Icon name="back" /> {row ? name : coll.label}
      </Link>
      <div className="head">
        <h1 id="form-title">{isNew ? `Add ${what}` : coll.singleton ? `Edit ${lowerFirst(coll.label)}` : `Edit ${name}`}</h1>
      </div>
      <div ref={top} tabIndex={-1} style={{ outline: 'none' }}>
        {banner ? (
          <div style={{ marginBottom: 16 }}>
            <Banner tone="err">{banner}</Banner>
          </div>
        ) : null}
      </div>
      {!fields.length ? (
        <Banner>There is nothing here you can change.</Banner>
      ) : (
        <form className="form" onSubmit={submit} noValidate aria-label={isNew ? `Add ${what}` : `Edit ${name || what}`}>
          {fields.map((f) => (
            <Field
              key={f.name}
              field={f}
              value={values[f.name]}
              error={errors[f.name]}
              disabled={busy}
              locked={locked(f)}
              inputRef={(el) => {
                inputs.current[f.name] = el;
              }}
              onChange={(v) => {
                setValues((s) => ({ ...s, [f.name]: v }));
                if (errors[f.name]) setErrors((e) => ({ ...e, [f.name]: '' }));
              }}
            />
          ))}
          <div className="formbar">
            <button type="submit" className="btn btn--primary btn--big" disabled={busy}>
              {busy ? <Spinner /> : null}
              {busy ? 'Saving…' : isNew ? `Add ${what}` : 'Save'}
            </button>
            <Link to={back} className="btn btn--big">
              Cancel
            </Link>
          </div>
        </form>
      )}
    </section>
  );
}
