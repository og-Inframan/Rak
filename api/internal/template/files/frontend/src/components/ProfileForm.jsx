import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { useLanguage, useWords } from '../i18n/language.jsx';
import { LanguageList } from './LanguagePicker.jsx';
import Sheet from './Sheet.jsx';
import { useToast } from './Toast.jsx';

// The account screen, and the way every form that saves works.
//
// useSaveForm(initial, save) is a form's state: Save is offered only once a
// value differs from what is saved, says Saving… while it saves, and once
// saved the values are what is saved, so Save is off again; a field the
// person must fill, left empty, is said under it; the server's refusal is
// said under its field ({"error": "…", "fields": {"name": "…"}}) or above
// Save; and a toast says Saved.
//
//   const form = useSaveForm({ name: shop.name }, (values) => api('/shop', { method: 'PATCH', body: values }));
//   <form onSubmit={form.submit}>…<SaveButton form={form} /></form>
//
// ProfileForm is the account screen built with it: the person's details,
// their language (where the app has more than one), and Log out, which asks
// first.
//
//   <ProfileForm
//     fields={[
//       { name: 'name', label: t('account.name'), autoComplete: 'name', required: true },
//       { name: 'phone', label: t('account.phone'), type: 'tel', readOnly: true },
//     ]}
//     initial={{ name: person.name, phone: person.phone }}
//     onSave={(values) => api('/me', { method: 'PATCH', body: values })}
//     onSignOut={signOut}
//   />

function same(a, b) {
  const keys = new Set([...Object.keys(a || {}), ...Object.keys(b || {})]);
  for (const k of keys) {
    if ((a?.[k] ?? '') !== (b?.[k] ?? '')) return false;
  }
  return true;
}

export function useSaveForm(initial, save, { required = [], labels = {} } = {}) {
  const t = useWords();
  const toast = useToast();
  const [saved, setSaved] = useState(initial);
  const [values, setValues] = useState(initial);
  const [errors, setErrors] = useState({});
  const [saving, setSaving] = useState(false);
  const dirty = !same(values, saved);

  // What is saved, read again (the person's record arrived, or changed): a
  // form nobody has touched takes it.
  const touched = useRef(false);
  const initialKey = JSON.stringify(initial ?? {});
  useEffect(() => {
    const next = JSON.parse(initialKey);
    setSaved(next);
    if (!touched.current) setValues(next);
  }, [initialKey]);

  const set = useCallback((name, value) => {
    touched.current = true;
    setValues((v) => ({ ...v, [name]: value }));
    setErrors((e) => (e[name] || e._form ? { ...e, [name]: undefined, _form: undefined } : e));
  }, []);

  async function submit(event) {
    event?.preventDefault();
    if (!dirty || saving) return false;
    const found = {};
    for (const name of required) {
      if (String(values[name] ?? '').trim() === '') found[name] = t('form.required', { field: labels[name] || name });
    }
    if (Object.keys(found).length > 0) {
      setErrors({ ...found, _form: t('form.check') });
      return false;
    }
    setSaving(true);
    setErrors({});
    try {
      const answer = await save(values);
      const next =
        answer && typeof answer === 'object' && !Array.isArray(answer)
          ? { ...values, ...pick(answer, values) }
          : values;
      setSaved(next);
      setValues(next);
      touched.current = false;
      toast(t('form.saved'));
      return true;
    } catch (err) {
      const fields = err?.body?.fields && typeof err.body.fields === 'object' ? err.body.fields : {};
      setErrors({
        ...fields,
        _form: Object.keys(fields).length > 0 ? t('form.check') : err?.message || t('state.errorText'),
      });
      return false;
    } finally {
      setSaving(false);
    }
  }

  function reset() {
    touched.current = false;
    setValues(saved);
    setErrors({});
  }

  return { values, set, dirty, saving, errors, submit, reset };
}

// The answer's own values of the form's fields (a name the server tidied).
function pick(answer, values) {
  const out = {};
  for (const k of Object.keys(values)) {
    if (
      k in answer &&
      (typeof answer[k] === 'string' || typeof answer[k] === 'number' || typeof answer[k] === 'boolean')
    ) {
      out[k] = answer[k];
    }
  }
  return out;
}

/** Save, off until something changed, Saving… while it saves. */
export function SaveButton({ form, label }) {
  const t = useWords();
  return (
    <button
      className="button button--block"
      type="submit"
      disabled={!form.dirty || form.saving}
      aria-busy={form.saving || undefined}
    >
      {form.saving ? t('form.saving') : label || t('form.save')}
    </button>
  );
}

/** A labelled input of a useSaveForm form, its error said under it. */
export function Field({ form, name, label, type = 'text', hint, ...input }) {
  const id = useId();
  const error = form.errors[name];
  const describedBy = [hint ? `${id}-hint` : null, error ? `${id}-error` : null].filter(Boolean).join(' ') || undefined;
  return (
    <div className="field">
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      <input
        id={id}
        className="input"
        type={type}
        value={form.values[name] ?? ''}
        onChange={(e) => form.set(name, e.target.value)}
        aria-invalid={error ? true : undefined}
        aria-describedby={describedBy}
        {...input}
      />
      {hint ? (
        <p id={`${id}-hint`} className="field__hint">
          {hint}
        </p>
      ) : null}
      {error ? (
        <p id={`${id}-error`} className="field__error">
          {error}
        </p>
      ) : null}
    </div>
  );
}

export default function ProfileForm({ fields, initial, onSave, onSignOut, title }) {
  const t = useWords();
  const id = useId();
  const { languages } = useLanguage();
  const required = fields.filter((f) => f.required).map((f) => f.name);
  const labels = Object.fromEntries(fields.map((f) => [f.name, f.label]));
  const form = useSaveForm(initial, onSave, { required, labels });
  const [leaving, setLeaving] = useState(false);
  const [signingOut, setSigningOut] = useState(false);
  const [signOutError, setSignOutError] = useState('');

  async function signOut() {
    setSigningOut(true);
    setSignOutError('');
    try {
      await onSignOut();
      setLeaving(false);
    } catch (err) {
      setSignOutError(err?.message || t('state.errorText'));
    } finally {
      setSigningOut(false);
    }
  }

  return (
    <div className="account">
      <section className="surface account__card" aria-labelledby={`${id}-details`}>
        <h2 id={`${id}-details`} className="account__heading">
          {title || t('account.details')}
        </h2>
        <form className="form" onSubmit={form.submit} noValidate>
          {fields.map(({ name, label, required: needed, ...input }) => (
            <Field key={name} form={form} name={name} label={label} aria-required={needed || undefined} {...input} />
          ))}
          {form.errors._form ? (
            <p className="form__error" role="alert">
              {form.errors._form}
            </p>
          ) : null}
          <SaveButton form={form} />
        </form>
      </section>

      {languages.length > 1 ? (
        <section className="surface account__card" aria-labelledby={`${id}-language`}>
          <h2 id={`${id}-language`} className="account__heading">
            {t('shell.language')}
          </h2>
          <LanguageList />
        </section>
      ) : null}

      {onSignOut ? (
        <>
          <button type="button" className="button button--quiet button--block" onClick={() => setLeaving(true)}>
            {t('account.signOut')}
          </button>
          <Sheet open={leaving} onClose={() => !signingOut && setLeaving(false)} title={t('account.signOutTitle')}>
            <p className="muted">{t('account.signOutText')}</p>
            {signOutError ? (
              <p className="form__error" role="alert">
                {signOutError}
              </p>
            ) : null}
            <div className="sheet__actions">
              <button
                type="button"
                className="button button--block"
                onClick={signOut}
                disabled={signingOut}
                data-autofocus=""
              >
                {signingOut ? t('account.signingOut') : t('account.signOut')}
              </button>
              <button
                type="button"
                className="button button--quiet button--block"
                onClick={() => setLeaving(false)}
                disabled={signingOut}
              >
                {t('form.cancel')}
              </button>
            </div>
          </Sheet>
        </>
      ) : null}
    </div>
  );
}
