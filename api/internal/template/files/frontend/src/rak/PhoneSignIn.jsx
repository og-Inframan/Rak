import { useEffect, useId, useRef, useState } from 'react';
import './rak.css';
import { useWords } from '../i18n/language.jsx';
import { offline, post, sentenceOf } from './http.js';
import { setUser } from './useUser.js';

// Sign in with an Indian mobile number: the number, then the 6-digit code
// sent to it by SMS. On the right code the person is signed in (useUser
// updates everywhere) and onSignedIn(user) is called:
//
//   <PhoneSignIn onSignedIn={() => navigate('/account')} />
//
// A person already signed in with Google who signs in by phone keeps the
// same account, now with the phone.

const RESEND_AFTER = 30;

/** The 10 digits of an Indian mobile number, or null. */
export function indianMobile(input) {
  let digits = String(input || '').replace(/[\s\-().]/g, '');
  if (digits.startsWith('+91')) digits = digits.slice(3);
  else if (digits.length === 12 && digits.startsWith('91')) digits = digits.slice(2);
  else if (digits.length === 11 && digits.startsWith('0')) digits = digits.slice(1);
  return /^[6-9]\d{9}$/.test(digits) ? digits : null;
}

function spaced(digits) {
  return `+91 ${digits.slice(0, 5)} ${digits.slice(5)}`;
}

export function PhoneSignIn({ onSignedIn, className = '' }) {
  const t = useWords();
  const id = useId();
  const [step, setStep] = useState('phone'); // 'phone', then 'code'
  const [phone, setPhone] = useState('');
  const [sentTo, setSentTo] = useState('');
  const [code, setCode] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [status, setStatus] = useState('');
  const [resendAt, setResendAt] = useState(0);
  const [now, setNow] = useState(() => Date.now());
  const codeRef = useRef(null);
  const phoneRef = useRef(null);

  const wait = Math.max(0, Math.ceil((resendAt - now) / 1000));
  useEffect(() => {
    if (resendAt <= Date.now()) return undefined;
    const t = setInterval(() => {
      setNow(Date.now());
      if (Date.now() >= resendAt) clearInterval(t);
    }, 1000);
    return () => clearInterval(t);
  }, [resendAt]);

  // Focus moves to a field only when the person moved the form on, never as
  // it first shows: no page jumps, and no phone keyboard opens unasked.
  const [focusOn, setFocusOn] = useState(null);
  useEffect(() => {
    if (focusOn?.field === 'code') codeRef.current?.focus();
    else if (focusOn?.field === 'phone') phoneRef.current?.focus();
  }, [focusOn]);
  const focus = (field) => setFocusOn({ field });

  async function send(digits) {
    setBusy(true);
    setError('');
    try {
      const res = await post('/api/auth/otp/send', { phone: digits });
      if (!res.ok) {
        setError(sentenceOf(res.data, res.status));
        if (res.status === 429 && Number(res.data.retry_after) > 0) {
          setResendAt(Date.now() + Number(res.data.retry_after) * 1000);
          setNow(Date.now());
        }
        return false;
      }
      const after = Number(res.data.resend_after) > 0 ? Number(res.data.resend_after) : RESEND_AFTER;
      setSentTo(digits);
      setResendAt(Date.now() + after * 1000);
      setNow(Date.now());
      setStatus(t('kit.phone.sent', { phone: spaced(digits) }));
      return true;
    } catch {
      setError(offline());
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function onSendCode(e) {
    e.preventDefault();
    const digits = indianMobile(phone);
    if (!digits) {
      setError(t('kit.phone.badNumber'));
      return;
    }
    if (await send(digits)) {
      setCode('');
      setStep('code');
      focus('code');
    }
  }

  async function onVerify(e) {
    e.preventDefault();
    const c = code.replace(/\D/g, '');
    if (c.length !== 6) {
      setError(t('kit.phone.badCode'));
      return;
    }
    setBusy(true);
    setError('');
    try {
      const res = await post('/api/auth/otp/verify', { phone: sentTo, code: c });
      if (!res.ok) {
        setError(sentenceOf(res.data, res.status));
        return;
      }
      if (res.data.verified && res.data.user) {
        setStatus('');
        setUser(res.data.user);
        onSignedIn?.(res.data.user);
        return;
      }
      setCode('');
      if (res.data.expired) {
        setError(t('kit.phone.expired'));
        setResendAt(0);
      } else if (res.data.attempts_left === 0) {
        setError(t('kit.phone.locked'));
        setResendAt(0);
      } else if (typeof res.data.attempts_left === 'number') {
        const n = res.data.attempts_left;
        setError(n === 1 ? t('kit.phone.wrongOne') : t('kit.phone.wrongMany', { count: n }));
      } else {
        setError(t('kit.phone.wrong'));
      }
      focus('code');
    } catch {
      setError(offline());
    } finally {
      setBusy(false);
    }
  }

  async function onResend() {
    setCode('');
    if (await send(sentTo)) focus('code');
  }

  function changeNumber() {
    setStep('phone');
    setError('');
    setStatus('');
    setCode('');
    focus('phone');
  }

  const errorId = `${id}-error`;
  const statusId = `${id}-status`;
  const described = [status ? statusId : '', error ? errorId : ''].filter(Boolean).join(' ') || undefined;

  return (
    <div className={`rak-phone ${className}`.trim()}>
      {step === 'phone' ? (
        <form className="rak-form" onSubmit={onSendCode} noValidate>
          <label className="rak-label" htmlFor={`${id}-phone`}>
            {t('kit.phone.label')}
          </label>
          <div className="rak-phone__number">
            <span className="rak-phone__prefix" aria-hidden="true">
              +91
            </span>
            <input
              ref={phoneRef}
              id={`${id}-phone`}
              className="rak-input"
              type="tel"
              inputMode="tel"
              autoComplete="tel-national"
              placeholder="98765 43210"
              value={phone}
              onChange={(e) => setPhone(e.target.value)}
              aria-invalid={error ? true : undefined}
              aria-describedby={described}
              disabled={busy}
              required
            />
          </div>
          <button className="rak-button" type="submit" disabled={busy}>
            {busy ? t('kit.phone.sending') : t('kit.phone.send')}
          </button>
        </form>
      ) : (
        <form className="rak-form" onSubmit={onVerify} noValidate>
          <label className="rak-label" htmlFor={`${id}-code`}>
            {t('kit.phone.codeSentTo', { phone: spaced(sentTo) })}
          </label>
          <input
            ref={codeRef}
            id={`${id}-code`}
            className="rak-input rak-input--code"
            type="text"
            inputMode="numeric"
            autoComplete="one-time-code"
            pattern="[0-9]*"
            maxLength={6}
            placeholder="123456"
            value={code}
            onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
            aria-invalid={error ? true : undefined}
            aria-describedby={described}
            disabled={busy}
            required
          />
          <button className="rak-button" type="submit" disabled={busy}>
            {busy ? t('kit.phone.checking') : t('kit.phone.signIn')}
          </button>
          <div className="rak-phone__actions">
            <button className="rak-button rak-button--quiet" type="button" onClick={onResend} disabled={busy || wait > 0}>
              {wait > 0 ? t('kit.phone.sendAgainIn', { seconds: wait }) : t('kit.phone.sendAgain')}
            </button>
            <button className="rak-button rak-button--quiet" type="button" onClick={changeNumber} disabled={busy}>
              {t('kit.phone.another')}
            </button>
          </div>
        </form>
      )}
      <p id={statusId} className="rak-message" role="status" aria-live="polite">
        {status}
      </p>
      {error && (
        <p id={errorId} className="rak-message rak-message--error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}
