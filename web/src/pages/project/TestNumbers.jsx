import { useCallback, useEffect, useId, useState } from 'react';
import { Link } from 'react-router-dom';
import { addTestNumber, listTestNumbers, removeTestNumber } from '../../api/rak.js';
import Icon from '../../components/Icon.jsx';
import { Button, Card, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { numberWord } from '../../lib/plans.js';

/** A code the customer types: six digits, or none for RAK to pick. */
export function codeProblem(code) {
  if (!code) return null;
  if (!/^\d{6}$/.test(code)) return 'A code is six digits.';
  return null;
}

/**
 * The project's test phone numbers, while its plan sends no sign-in codes by
 * SMS (docs/plans/plans-and-credits.md): a number added here signs in to the
 * app with its own code, and nothing is sent. The code is shown once, as it is
 * added; RAK keeps only a hash of it. A plan that sends codes after all
 * shows `nothing`.
 */
export default function TestNumbers({ projectId, planName = 'Your plan', nothing = null }) {
  const phoneId = useId();
  const codeId = useId();
  const codeHint = useId();
  const [state, setState] = useState(null); // {numbers, max, phone_codes}
  const [loadError, setLoadError] = useState(null);
  const [phone, setPhone] = useState('');
  const [code, setCode] = useState('');
  const [adding, setAdding] = useState(false);
  const [addError, setAddError] = useState(null);
  const [codeError, setCodeError] = useState(null);
  const [phoneError, setPhoneError] = useState(null);
  const phoneHint = useId();
  const [added, setAdded] = useState(null); // {phone, code}: shown this once
  const [removing, setRemoving] = useState(null);
  const [removeError, setRemoveError] = useState(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      setState(await listTestNumbers(projectId));
    } catch (err) {
      if (err?.status === 401) return;
      setLoadError(err);
    }
  }, [projectId]);

  useEffect(() => {
    setState(null);
    load();
  }, [load]);

  // The plan sends real codes after all (read since the page opened): nothing to show.
  if (state?.phone_codes) return nothing;

  const numbers = state?.numbers ?? [];
  const full = state ? numbers.length >= state.max : false;

  const submit = async (e) => {
    e.preventDefault();
    const typed = code.trim();
    const problem = codeProblem(typed);
    setCodeError(problem);
    setPhoneError(null);
    setAddError(null);
    if (problem || !phone.trim()) return;
    setAdding(true);
    try {
      const answer = await addTestNumber(projectId, phone.trim(), typed || undefined);
      setAdded({ phone: answer?.phone ?? phone.trim(), code: answer?.code ?? typed });
      setPhone('');
      setCode('');
      setState((s) =>
        s ? { ...s, numbers: [...s.numbers.filter((n) => n.phone !== answer?.phone), { phone: answer?.phone, created_at: answer?.created_at }] } : s,
      );
    } catch (err) {
      // A refusal of the number or its code is said under its field.
      if (err?.code === 'weak_code' || err?.code === 'invalid_code') setCodeError(err.message);
      else if (err?.code === 'invalid_phone') setPhoneError(err.message);
      else setAddError(err);
    } finally {
      setAdding(false);
    }
  };

  const remove = async (number) => {
    setRemoving(number);
    setRemoveError(null);
    try {
      await removeTestNumber(projectId, number);
      setState((s) => (s ? { ...s, numbers: s.numbers.filter((n) => n.phone !== number) } : s));
      if (added?.phone === number) setAdded(null);
    } catch (err) {
      setRemoveError(err);
    } finally {
      setRemoving(null);
    }
  };

  return (
    <Card className="test-numbers" aria-labelledby={`${phoneId}-title`}>
      <div className="card-head">
        <span className="card-kicker">
          <Icon name="person" size={14} />
          Phone sign-in
        </span>
      </div>
      <h2 id={`${phoneId}-title`} className="card-title">
        Test phone numbers
      </h2>
      <p className="muted small">
        {planName} doesn’t send sign-in codes by text message. To try phone sign-in in your app, add a number here with its
        code: signing in with it takes that code, and nothing is sent.{' '}
        <Link to="/pricing">Go Live sends real codes by SMS.</Link>
      </p>

      {loadError ? (
        <ErrorNote error={loadError} title="Your test numbers didn't load." onRetry={load} compact />
      ) : !state ? (
        <div className="stack" aria-label="Loading your test numbers">
          <Skeleton width="60%" height={14} />
          <Skeleton width="45%" height={14} />
        </div>
      ) : (
        <>
          {added ? (
            <div className="test-code" role="status">
              <p>
                The code for <span className="test-phone">{added.phone}</span> is
              </p>
              <p className="test-code-digits">{added.code}</p>
              <p className="muted small">Write it down: it is shown only this once.</p>
              <Button variant="ghost" size="sm" onClick={() => setAdded(null)}>
                Done
              </Button>
            </div>
          ) : null}

          {numbers.length ? (
            <ul className="test-list" aria-label="Your test numbers">
              {numbers.map((n) => (
                <li key={n.phone} className="test-row">
                  <span className="test-phone">{n.phone}</span>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => remove(n.phone)}
                    busy={removing === n.phone}
                    disabled={removing != null && removing !== n.phone}
                    aria-label={`Remove ${n.phone}`}
                  >
                    Remove
                  </Button>
                </li>
              ))}
            </ul>
          ) : (
            <p className="muted small">No test numbers yet.</p>
          )}
          <ErrorNote error={removeError} compact />

          {full ? (
            <p className="note note-info">
              You have all {numberWord(state.max)} test numbers. Remove one to add another.
            </p>
          ) : (
            <form className="test-form" onSubmit={submit} aria-label="Add a test number">
              <div className="field">
                <label className="field-label" htmlFor={phoneId}>
                  Phone number
                </label>
                <input
                  id={phoneId}
                  className="input"
                  type="tel"
                  inputMode="tel"
                  autoComplete="off"
                  placeholder="98765 43210"
                  value={phone}
                  onChange={(e) => {
                    setPhone(e.target.value);
                    setPhoneError(null);
                  }}
                  aria-describedby={phoneError ? phoneHint : undefined}
                  aria-invalid={phoneError ? true : undefined}
                  required
                />
                {phoneError ? (
                  <span id={phoneHint} className="field-hint is-error">
                    {phoneError}
                  </span>
                ) : null}
              </div>
              <div className="field">
                <label className="field-label" htmlFor={codeId}>
                  Its code (optional)
                </label>
                <input
                  id={codeId}
                  className="input"
                  type="text"
                  inputMode="numeric"
                  autoComplete="off"
                  maxLength={6}
                  placeholder="Six digits"
                  value={code}
                  onChange={(e) => {
                    setCode(e.target.value.replace(/\D/g, ''));
                    setCodeError(null);
                  }}
                  aria-describedby={codeHint}
                  aria-invalid={codeError ? true : undefined}
                />
                <span id={codeHint} className={`field-hint${codeError ? ' is-error' : ''}`}>
                  {codeError || 'Leave it empty and RAK picks one. Not all one digit, a run like 123456, or a date.'}
                </span>
              </div>
              <ErrorNote error={addError} compact />
              <Button type="submit" variant="secondary" icon="plus" busy={adding} disabled={!phone.trim()}>
                Add number
              </Button>
            </form>
          )}
        </>
      )}
    </Card>
  );
}
