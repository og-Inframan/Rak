// A field of a form, drawn from its FieldDoc: a text box, a number with its
// currency, choices, a switch, a time, a photo, a picker for a ref. And a
// field's value as a page shows it.

import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import { api, kitPost, OFFLINE, sentenceOf } from './api';
import { useApp } from './ctx';
import { currencySymbol, humanize, phone, plain } from './format';
import { collection, refKey, refValueOf } from './model';
import { labelMap, rowsOf } from './refs';
import type { FieldDoc, Row } from './schema';
import { Icon, Spinner } from './ui';
import { titleOf } from './format';

export type FormValue = string | boolean | null;

/** A field's value as the form holds it, from what a row holds. */
export function toForm(field: FieldDoc, v: unknown): FormValue {
  if (field.type === 'bool') return Boolean(v);
  if (v === null || v === undefined) return '';
  if (field.type === 'ref') return refKey(v);
  if (typeof v === 'object') return '';
  if (field.type === 'phone') return phone(v).replace(/\u00a0/g, ' ');
  return String(v);
}

/** What the form's value is sent as; undefined leaves it out. */
export function fromForm(field: FieldDoc, v: FormValue): unknown {
  if (field.type === 'bool') return Boolean(v);
  const s = v === null ? '' : String(v);
  if (field.type === 'int') {
    if (s.trim() === '') return null;
    const n = Number(s);
    return Number.isFinite(n) ? Math.trunc(n) : s;
  }
  if (field.type === 'money') {
    if (s.trim() === '') return null;
    const n = Number(s.replace(/,/g, ''));
    return Number.isFinite(n) ? n : s;
  }
  if (field.type === 'ref') return s === '' ? null : s;
  return s;
}

/** The value a create form starts with: the field's default, else empty. */
export function startValue(field: FieldDoc): FormValue {
  if (field.default !== undefined && field.default !== null) return toForm(field, field.default);
  if (field.type === 'bool') return false;
  return '';
}

interface InputProps {
  field: FieldDoc;
  value: FormValue;
  onChange: (v: FormValue) => void;
  error?: string;
  disabled?: boolean;
  inputRef?: (el: HTMLElement | null) => void;
  /** A ref the person's scope fixes: shown, never chosen. */
  locked?: string;
  /** What a ref's empty choice says ("All shops"); "Choose…" otherwise. */
  empty?: string;
}

/** A field with its label, its input and the refusal that is about it. */
export function Field(props: InputProps) {
  const { field, error } = props;
  const id = useId();
  const errId = `${id}-err`;

  if (field.type === 'bool') {
    return (
      <div className="field">
        <label className="switch">
          <input
            ref={props.inputRef as (el: HTMLInputElement | null) => void}
            id={id}
            type="checkbox"
            role="switch"
            checked={Boolean(props.value)}
            onChange={(e) => props.onChange(e.target.checked)}
            disabled={props.disabled}
            aria-invalid={error ? true : undefined}
            aria-describedby={error ? errId : undefined}
            name={field.name}
          />
          <span className="field__label">{field.label}</span>
        </label>
        {error ? (
          <p id={errId} className="field__error">
            {error}
          </p>
        ) : null}
      </div>
    );
  }

  if (field.type === 'enum' && (field.values?.length || 0) <= 4 && !props.locked) {
    return (
      <fieldset className="field segs-wrap" aria-describedby={error ? errId : undefined} style={{ border: 0, padding: 0, margin: 0 }}>
        <legend className="field__label" style={{ marginBottom: 6, padding: 0 }}>
          {field.label}
        </legend>
        <div className="segs">
          {(field.values || []).map((v, i) => (
            <label key={v || '_'} className="seg">
              <input
                ref={i === 0 ? (props.inputRef as (el: HTMLInputElement | null) => void) : undefined}
                type="radio"
                name={`${id}-${field.name}`}
                value={v}
                checked={props.value === v}
                onChange={() => props.onChange(v)}
                disabled={props.disabled}
                aria-invalid={error ? true : undefined}
              />
              <span>{v === '' ? 'None' : humanize(v)}</span>
            </label>
          ))}
        </div>
        {error ? (
          <p id={errId} className="field__error" style={{ marginTop: 6 }}>
            {error}
          </p>
        ) : null}
      </fieldset>
    );
  }

  if (field.type === 'photo') {
    return <PhotoField {...props} />;
  }

  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {field.label}
      </label>
      <Control {...props} id={id} errId={errId} />
      {hintOf(field) ? <p className="field__hint">{hintOf(field)}</p> : null}
      {error ? (
        <p id={errId} className="field__error">
          {error}
        </p>
      ) : null}
    </div>
  );
}

function hintOf(field: FieldDoc): string {
  if (field.type === 'upi_id') return 'Like name@bank.';
  if (field.type === 'phone') return 'A 10-digit mobile number.';
  return '';
}

function Control(props: InputProps & { id: string; errId: string }) {
  const { field, value, onChange, error, disabled, id, errId } = props;
  const common = {
    id,
    name: field.name,
    disabled,
    'aria-invalid': error ? true : undefined,
    'aria-describedby': error ? errId : undefined,
    'aria-required': field.required || undefined,
  } as const;
  const str = value === null || value === undefined ? '' : String(value);

  switch (field.type) {
    case 'ref':
      return <RefPicker {...props} id={id} errId={errId} />;
    case 'enum':
      return (
        <select
          {...common}
          ref={props.inputRef as (el: HTMLSelectElement | null) => void}
          className="input"
          value={str}
          onChange={(e) => onChange(e.target.value)}
        >
          {!field.values?.includes('') ? <option value="">{props.empty || 'Choose…'}</option> : null}
          {(field.values || []).map((v) => (
            <option key={v} value={v}>
              {v === '' ? 'None' : humanize(v)}
            </option>
          ))}
        </select>
      );
    case 'money':
      return (
        <div className="affix">
          <span className="affix__pre" aria-hidden="true">
            {currencySymbol()}
          </span>
          <input
            {...common}
            ref={props.inputRef as (el: HTMLInputElement | null) => void}
            className="input"
            type="text"
            inputMode="decimal"
            autoComplete="off"
            value={str}
            onChange={(e) => onChange(e.target.value.replace(/[^\d.,-]/g, ''))}
          />
        </div>
      );
    case 'int':
      return (
        <input
          {...common}
          ref={props.inputRef as (el: HTMLInputElement | null) => void}
          className="input"
          type="number"
          inputMode="numeric"
          step={1}
          min={field.min}
          max={field.max}
          value={str}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case 'time_of_day':
      return (
        <input
          {...common}
          ref={props.inputRef as (el: HTMLInputElement | null) => void}
          className="input"
          type="time"
          value={str}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case 'timestamp':
      return (
        <input
          {...common}
          ref={props.inputRef as (el: HTMLInputElement | null) => void}
          className="input"
          type="datetime-local"
          value={str.slice(0, 16)}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    default: {
      const long = field.type === 'text' && (field.max ?? 0) > 120;
      if (long) {
        return (
          <textarea
            {...common}
            ref={props.inputRef as (el: HTMLTextAreaElement | null) => void}
            className="input"
            maxLength={field.max}
            rows={3}
            value={str}
            onChange={(e) => onChange(e.target.value)}
          />
        );
      }
      const kind: Record<string, Partial<React.InputHTMLAttributes<HTMLInputElement>>> = {
        phone: { type: 'tel', inputMode: 'tel', autoComplete: 'tel', placeholder: '98765 43210' },
        email: { type: 'email', inputMode: 'email', autoComplete: 'email', autoCapitalize: 'off', spellCheck: false },
        upi_id: { type: 'text', autoCapitalize: 'off', spellCheck: false, placeholder: 'name@bank' },
        slug: { type: 'text', autoCapitalize: 'off', spellCheck: false },
      };
      return (
        <input
          {...common}
          ref={props.inputRef as (el: HTMLInputElement | null) => void}
          className="input"
          type="text"
          maxLength={field.max}
          {...(kind[field.type] || {})}
          value={str}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    }
  }
}

// ── A ref: the rows it may point at, by their names.

function RefPicker(props: InputProps & { id: string; errId: string }) {
  const { schema } = useApp();
  const { field, value, onChange, id, errId, error, disabled, locked } = props;
  const target = field.to ? collection(schema, field.to) : undefined;
  const [rows, setRows] = useState<Row[] | null>(null);
  const [many, setMany] = useState(false);
  const [failed, setFailed] = useState('');

  useEffect(() => {
    if (!target?.can.list) return;
    let alive = true;
    rowsOf(target.name)
      .then((r) => {
        if (!alive) return;
        setRows(r);
        setMany(r.length > 12);
      })
      .catch((e) => alive && setFailed((e as Error).message));
    return () => {
      alive = false;
    };
  }, [target]);

  const names = useMemo(() => (target && rows ? labelMap(target, rows) : new Map<string, string>()), [target, rows]);
  const str = value === null || value === undefined ? '' : String(value);

  if (locked !== undefined) {
    return (
      <div className="picker__chosen" id={id} aria-describedby={errId}>
        <span>{names.get(locked) || locked}</span>
        <span className="muted small">Yours</span>
      </div>
    );
  }

  if (!target || !target.can.list || failed) {
    return (
      <input
        id={id}
        className="input"
        value={str}
        onChange={(e) => onChange(e.target.value)}
        disabled={disabled}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? errId : undefined}
        ref={props.inputRef as (el: HTMLInputElement | null) => void}
        placeholder={field.by ? humanize(field.by) : 'ID'}
      />
    );
  }

  if (!rows) {
    return (
      <div className="picker__chosen" aria-busy="true">
        <span className="muted">Loading {target.label.toLowerCase()}…</span>
        <Spinner />
      </div>
    );
  }

  if (!many) {
    return (
      <select
        id={id}
        className="input"
        value={str}
        disabled={disabled}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? errId : undefined}
        ref={props.inputRef as (el: HTMLSelectElement | null) => void}
      >
        <option value="">{props.empty || 'Choose…'}</option>
        {rows.map((r) => {
          const v = refValueOf(r, target);
          return (
            <option key={v} value={v}>
              {titleOf(target, r)}
            </option>
          );
        })}
        {str && !names.has(str) ? <option value={str}>{str}</option> : null}
      </select>
    );
  }

  return <SearchPicker {...props} rows={rows} names={names} />;
}

function SearchPicker(
  props: InputProps & { id: string; errId: string; rows: Row[]; names: Map<string, string> },
): ReactNode {
  const { schema } = useApp();
  const { field, value, onChange, id, errId, error, rows, names } = props;
  const target = collection(schema, field.to!)!;
  const [q, setQ] = useState('');
  const [found, setFound] = useState<Row[]>(rows);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const listId = `${id}-list`;
  const str = value === null || value === undefined ? '' : String(value);
  const timer = useRef<ReturnType<typeof setTimeout>>();

  useEffect(() => {
    clearTimeout(timer.current);
    const needle = q.trim().toLowerCase();
    const local = rows.filter((r) => {
      const t = `${titleOf(target, r)} ${refValueOf(r, target)}`.toLowerCase();
      return !needle || t.includes(needle);
    });
    setFound(local.slice(0, 50));
    setActive(0);
    if (needle && local.length < 5) {
      timer.current = setTimeout(() => {
        api
          .list(target.name, { q: q.trim(), limit: 50 })
          .then((p) => setFound(p.items || []))
          .catch(() => {});
      }, 250);
    }
    return () => clearTimeout(timer.current);
  }, [q, rows, target]);

  if (str && !open) {
    return (
      <div className="picker__chosen" id={id}>
        <span>{names.get(str) || str}</span>
        <button
          type="button"
          className="btn btn--quiet"
          onClick={() => {
            setOpen(true);
            setQ('');
          }}
          aria-describedby={error ? errId : undefined}
        >
          Change
        </button>
      </div>
    );
  }

  const choose = (r: Row) => {
    onChange(refValueOf(r, target));
    setOpen(false);
    setQ('');
  };

  return (
    <div className="picker">
      <input
        id={id}
        className="input"
        type="search"
        role="combobox"
        aria-expanded={found.length > 0}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={found[active] ? `${listId}-${active}` : undefined}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? errId : undefined}
        placeholder={`Search ${target.label.toLowerCase()}`}
        value={q}
        ref={props.inputRef as (el: HTMLInputElement | null) => void}
        onChange={(e) => setQ(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown') {
            e.preventDefault();
            setActive((a) => Math.min(a + 1, found.length - 1));
          } else if (e.key === 'ArrowUp') {
            e.preventDefault();
            setActive((a) => Math.max(a - 1, 0));
          } else if (e.key === 'Enter' && found[active]) {
            e.preventDefault();
            choose(found[active]);
          } else if (e.key === 'Escape' && str) {
            setOpen(false);
          }
        }}
      />
      {found.length ? (
        <ul className="picker__list" id={listId} role="listbox" aria-label={target.label}>
          {found.map((r, i) => (
            <li key={refValueOf(r, target)}>
              <button
                type="button"
                id={`${listId}-${i}`}
                role="option"
                aria-selected={i === active}
                onClick={() => choose(r)}
                tabIndex={-1}
              >
                <span>{titleOf(target, r)}</span>
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="field__hint">Nothing matches “{q}”.</p>
      )}
    </div>
  );
}

// ── A photo: up to RAK Kit, which keeps it and answers its URL.

const MAX_BYTES = 10 * 1024 * 1024;

function PhotoField({ field, value, onChange, error, disabled, inputRef }: InputProps) {
  const id = useId();
  const [phase, setPhase] = useState<'idle' | 'ticket' | 'up'>('idle');
  const [progress, setProgress] = useState(0);
  const [failed, setFailed] = useState('');
  const url = typeof value === 'string' ? value : '';
  const busy = phase !== 'idle';

  async function upload(file: File | undefined) {
    if (!file) return;
    setFailed('');
    if (!file.type.startsWith('image/')) return setFailed("That file isn't a photo. Choose a JPEG, PNG, WebP or GIF.");
    if (file.size > MAX_BYTES) return setFailed('That photo is more than 10 MB. Choose a smaller one.');
    setPhase('ticket');
    try {
      const t = await kitPost('/api/uploads/ticket');
      const uploadURL = t.data.upload_url;
      if (!t.ok || typeof uploadURL !== 'string') throw new Error(sentenceOf(t.data, t.ok ? 502 : t.status));
      setPhase('up');
      setProgress(0);
      const out = await send(uploadURL, file, setProgress);
      onChange(out);
    } catch (e) {
      setFailed((e as Error).message);
    } finally {
      setPhase('idle');
    }
  }

  const shown = failed || error;
  return (
    <div className="field">
      <span className="field__label" id={`${id}-l`}>
        {field.label}
      </span>
      <div className="photo">
        {url ? (
          <img className="photo__img" src={url} alt={`${field.label}: the chosen photo`} />
        ) : (
          <span className="photo__img" aria-hidden="true">
            <Icon name="photo" />
          </span>
        )}
        <div className="photo__btns">
          <input
            ref={inputRef as (el: HTMLInputElement | null) => void}
            id={`${id}-f`}
            className="visually-hidden"
            type="file"
            accept="image/*"
            disabled={disabled || busy}
            aria-labelledby={`${id}-l ${id}-c`}
            aria-describedby={shown ? `${id}-e` : undefined}
            aria-invalid={shown ? true : undefined}
            onChange={(e) => {
              const f = e.target.files?.[0];
              e.target.value = '';
              upload(f);
            }}
          />
          <label htmlFor={`${id}-f`} id={`${id}-c`} className="btn" aria-disabled={disabled || busy || undefined}>
            {busy ? <Spinner /> : <Icon name="photo" />}
            {busy ? (phase === 'up' ? `Uploading ${progress}%` : 'Getting ready…') : url ? 'Change photo' : 'Choose a photo'}
          </label>
          {url && !busy ? (
            <button type="button" className="btn btn--quiet" onClick={() => onChange('')} disabled={disabled}>
              Remove
            </button>
          ) : null}
        </div>
      </div>
      {phase === 'up' ? (
        <div className="progress" role="progressbar" aria-label={`Uploading ${field.label}`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={progress}>
          <div style={{ width: `${progress}%` }} />
        </div>
      ) : null}
      {shown ? (
        <p id={`${id}-e`} className="field__error">
          {shown}
        </p>
      ) : null}
    </div>
  );
}

function send(uploadURL: string, file: File, onProgress: (p: number) => void): Promise<string> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', uploadURL);
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && e.total) onProgress(Math.round((e.loaded / e.total) * 100));
    };
    xhr.onload = () => {
      let data: Record<string, unknown> = {};
      try {
        data = xhr.responseText ? JSON.parse(xhr.responseText) : {};
      } catch {
        data = {};
      }
      if (xhr.status >= 200 && xhr.status < 300 && typeof data.url === 'string') resolve(data.url);
      else reject(new Error(sentenceOf(data, xhr.status)));
    };
    xhr.onerror = () => reject(new Error(OFFLINE));
    const form = new FormData();
    form.append('file', file);
    xhr.send(form);
  });
}

// ── A value, as a page shows it.

export function Value({ field, value, labels }: { field: FieldDoc; value: unknown; labels?: Map<string, string> }) {
  if (value === null || value === undefined || value === '') return <span className="muted">—</span>;
  switch (field.type) {
    case 'photo':
      return <img src={String(value)} alt={field.label} loading="lazy" />;
    case 'bool':
      return <>{value ? 'Yes' : 'No'}</>;
    case 'phone':
      return <a href={`tel:${String(value)}`}>{phone(value)}</a>;
    case 'email':
      return <a href={`mailto:${String(value)}`}>{String(value)}</a>;
    case 'ref': {
      if (typeof value === 'object') {
        const r = value as Row;
        const name = (r.name || r.title || r.label || r.id) as string;
        return <>{String(name)}</>;
      }
      return <>{labels?.get(String(value)) || String(value)}</>;
    }
    default:
      return <>{plain(field, value)}</>;
  }
}
