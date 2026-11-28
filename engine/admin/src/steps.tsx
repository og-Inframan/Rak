// Taking a flow's step or an action on a row: at once where it needs nothing
// and undoes nothing, through a dialog where it has input or is grave.

import { useEffect, useRef, useState } from 'react';
import { api, ApiError } from './api';
import { Field, fromForm, startValue, type FormValue } from './fields';
import { isGrave } from './model';
import type { ActionDoc, CollectionDoc, FieldDoc, FlowDoc, Row, TransitionDoc } from './schema';
import { Banner, Dialog, Spinner } from './ui';

export type Move =
  | { kind: 'step'; flow: FlowDoc; transition: TransitionDoc }
  | { kind: 'action'; action: ActionDoc };

export function moveLabel(m: Move): string {
  return m.kind === 'step' ? m.transition.label : m.action.label;
}

export function moveInput(m: Move): FieldDoc[] {
  return (m.kind === 'step' ? m.transition.input : m.action.input) || [];
}

export function moveIsGrave(m: Move): boolean {
  return m.kind === 'step' ? isGrave(m.transition.name, m.transition.label) : isGrave(m.action.name, m.action.label);
}

export function moveKey(m: Move): string {
  return m.kind === 'step' ? `${m.flow.name}.${m.transition.name}` : `action.${m.action.name}`;
}

/** Sends a move; resolves the row as it is after it. */
export function take(coll: CollectionDoc, id: string, m: Move, body: Record<string, unknown> = {}): Promise<Row> {
  return m.kind === 'step'
    ? api.transition(coll.name, id, m.flow.name, m.transition.name, body)
    : api.action(coll.name, id, m.action.name, body);
}

/** Whether a move is taken by a tap alone (nothing to ask, nothing grave). */
export function isDirect(m: Move): boolean {
  return !moveInput(m).length && !moveIsGrave(m);
}

/** The dialog of a move: its input, and the refusal at the field it is about. */
export function MoveDialog({
  coll,
  row,
  rowTitle,
  move,
  onClose,
  onDone,
}: {
  coll: CollectionDoc;
  row: Row;
  rowTitle: string;
  move: Move;
  onClose: () => void;
  onDone: (row: Row) => void;
}) {
  const inputs = moveInput(move);
  const [values, setValues] = useState<Record<string, FormValue>>(() =>
    Object.fromEntries(inputs.map((f) => [f.name, startValue(f)])),
  );
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const refs = useRef<Record<string, HTMLElement | null>>({});
  const grave = moveIsGrave(move);
  const label = moveLabel(move);
  // The refused field takes the focus once it can (it is disabled while the step is sent).
  const [focusOn, setFocusOn] = useState<{ name: string } | null>(null);
  useEffect(() => {
    if (focusOn) refs.current[focusOn.name]?.focus();
  }, [focusOn]);

  async function submit(e?: React.FormEvent) {
    e?.preventDefault();
    setBusy(true);
    setErrors({});
    setError('');
    const body: Record<string, unknown> = {};
    for (const f of inputs) {
      const v = fromForm(f, values[f.name]);
      if (v !== null && v !== '') body[f.name] = v;
    }
    try {
      const next = await take(coll, String(row.id), move, body);
      onDone(next);
    } catch (err) {
      const ae = err as ApiError;
      if (ae.field && inputs.some((f) => f.name === ae.field)) {
        setErrors({ [ae.field]: ae.message });
        setFocusOn({ name: ae.field });
      } else {
        setError(ae.message);
      }
      setBusy(false);
    }
  }

  return (
    <Dialog
      title={`${label}: ${rowTitle}`}
      onClose={onClose}
      busy={busy}
      footer={
        <>
          <button
            type="submit"
            form="move-form"
            className={`btn btn--big ${grave ? 'btn--danger btn--solid' : 'btn--primary'}`}
            disabled={busy}
          >
            {busy ? <Spinner /> : null}
            {label}
          </button>
          <button type="button" className="btn btn--big" onClick={onClose} disabled={busy} data-close>
            {grave ? 'Keep it' : 'Not now'}
          </button>
        </>
      }
    >
      <form id="move-form" className="form" onSubmit={submit} noValidate>
        {!inputs.length ? (
          <p className="muted">{grave ? `${label} ${rowTitle}? This can't be undone here.` : `${label} ${rowTitle}?`}</p>
        ) : null}
        {inputs.map((f) => (
          <Field
            key={f.name}
            field={f}
            value={values[f.name]}
            error={errors[f.name]}
            disabled={busy}
            inputRef={(el) => {
              refs.current[f.name] = el;
            }}
            onChange={(v) => setValues((s) => ({ ...s, [f.name]: v }))}
          />
        ))}
        {error ? <Banner tone="err">{error}</Banner> : null}
      </form>
    </Dialog>
  );
}
