// Signing in, through RAK Kit (/api/auth/*): Continue with Google, or a code
// sent to an Indian mobile number, and the admin PIN: each only where the app
// turns it on (the schema's auth). The calls are the template's rakkit
// frontend's (PhoneSignIn, GoogleButton).

import { useEffect, useId, useRef, useState } from 'react';
import { api, ApiError, kitPost, OFFLINE, sentenceOf, setPIN } from '../api';
import { href } from '../router';
import type { AuthDoc } from '../schema';
import { Spinner } from '../ui';

/** The ways to sign in the app offers: its auth.sign_in and a PIN where one is set (every way, from an engine that does not say). */
export function signInWays(auth?: AuthDoc): { google: boolean; phone: boolean; pin: boolean } {
  if (!auth) return { google: true, phone: true, pin: true };
  return { google: auth.sign_in.includes('google'), phone: auth.sign_in.includes('phone_otp'), pin: auth.pin };
}

const RESEND_AFTER = 30;

/** The 10 digits of an Indian mobile number, or null. */
export function indianMobile(input: string): string | null {
  let d = String(input || '').replace(/[\s\-().]/g, '');
  if (d.startsWith('+91')) d = d.slice(3);
  else if (d.length === 12 && d.startsWith('91')) d = d.slice(2);
  else if (d.length === 11 && d.startsWith('0')) d = d.slice(1);
  return /^[6-9]\d{9}$/.test(d) ? d : null;
}

const spaced = (d: string) => `+91 ${d.slice(0, 5)} ${d.slice(5)}`;

const GOOGLE_ERRORS: Record<string, string> = {
  cancelled: "You didn't finish signing in with Google. Try again when you're ready.",
  expired: 'Signing in took too long. Try again.',
  failed: "Signing in with Google didn't work. Try again.",
  unavailable: "Signing in with Google isn't available right now. Try again later.",
};

export function SignIn({ name, onSignedIn, note, auth }: { name: string; onSignedIn: () => void; note?: string; auth?: AuthDoc }) {
  const id = useId();
  const googleError = new URLSearchParams(window.location.search).get('signin_error');
  const next = href('/');
  const ways = signInWays(auth);
  return (
    <div className="gate">
      <section className="card gate__card" aria-labelledby={`${id}-t`}>
        <div className="gate__brand">
          <span className="mark" aria-hidden="true">
            {name.charAt(0).toUpperCase()}
          </span>
          <div>
            <h1 id={`${id}-t`}>Sign in</h1>
            <p className="muted">to keep {name}</p>
          </div>
        </div>
        {note ? <p className="muted">{note}</p> : null}
        {ways.google ? (
          <a className="google" href={`/api/auth/google/start?next=${encodeURIComponent(next)}`}>
            <GoogleLogo />
            Continue with Google
          </a>
        ) : null}
        {ways.google && googleError ? (
          <p className="field__error" role="alert">
            {GOOGLE_ERRORS[googleError] || GOOGLE_ERRORS.failed}
          </p>
        ) : null}
        {ways.google && ways.phone ? <p className="or">or with your mobile number</p> : null}
        {ways.phone ? <PhoneSignIn onSignedIn={onSignedIn} /> : null}
        {ways.pin ? <PINSignIn onIn={onSignedIn} open={!ways.google && !ways.phone} /> : null}
        {!ways.google && !ways.phone && !ways.pin ? (
          <p className="muted" role="status">
            {name} has no way to sign in set up yet.
          </p>
        ) : null}
      </section>
    </div>
  );
}

export function PhoneSignIn({ onSignedIn }: { onSignedIn: () => void }) {
  const id = useId();
  const [step, setStep] = useState<'phone' | 'code'>('phone');
  const [phoneIn, setPhoneIn] = useState('');
  const [sentTo, setSentTo] = useState('');
  const [code, setCode] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [status, setStatus] = useState('');
  const [resendAt, setResendAt] = useState(0);
  const [now, setNow] = useState(() => Date.now());
  const codeRef = useRef<HTMLInputElement>(null);
  const wait = Math.max(0, Math.ceil((resendAt - now) / 1000));

  useEffect(() => {
    if (resendAt <= Date.now()) return undefined;
    const t = setInterval(() => {
      setNow(Date.now());
      if (Date.now() >= resendAt) clearInterval(t);
    }, 1000);
    return () => clearInterval(t);
  }, [resendAt]);

  async function send(digits: string): Promise<boolean> {
    setBusy(true);
    setError('');
    try {
      const res = await kitPost('/api/auth/otp/send', { phone: digits });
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
      setStatus(`We sent a 6-digit code to ${spaced(digits)}.`);
      return true;
    } catch {
      setError(OFFLINE);
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function onSend(e: React.FormEvent) {
    e.preventDefault();
    const digits = indianMobile(phoneIn);
    if (!digits) return setError('Enter a 10-digit Indian mobile number, like 98765 43210.');
    if (await send(digits)) {
      setCode('');
      setStep('code');
      setTimeout(() => codeRef.current?.focus(), 0);
    }
  }

  async function onVerify(e: React.FormEvent) {
    e.preventDefault();
    const c = code.replace(/\D/g, '');
    if (c.length !== 6) return setError('Enter the 6-digit code from the text message.');
    setBusy(true);
    setError('');
    try {
      const res = await kitPost('/api/auth/otp/verify', { phone: sentTo, code: c });
      if (!res.ok) return setError(sentenceOf(res.data, res.status));
      if (res.data.verified && res.data.user) {
        setStatus('Signed in.');
        onSignedIn();
        return;
      }
      setCode('');
      const left = res.data.attempts_left;
      if (res.data.expired) {
        setError('That code has expired. Send a new one.');
        setResendAt(0);
      } else if (left === 0) {
        setError("That code isn't right, and it can't be tried again. Send a new one.");
        setResendAt(0);
      } else if (typeof left === 'number') {
        setError(`That code isn't right. ${left} ${left === 1 ? 'try' : 'tries'} left.`);
      } else {
        setError("That code isn't right. Check the text message and try again.");
      }
      codeRef.current?.focus();
    } catch {
      setError(OFFLINE);
    } finally {
      setBusy(false);
    }
  }

  const described = [status ? `${id}-s` : '', error ? `${id}-e` : ''].filter(Boolean).join(' ') || undefined;

  return (
    <div style={{ display: 'grid', gap: 12 }}>
      {step === 'phone' ? (
        <form className="form" onSubmit={onSend} noValidate style={{ gap: 12 }}>
          <div className="field">
            <label className="field__label" htmlFor={`${id}-p`}>
              Mobile number
            </label>
            <div className="phonebox">
              <span className="phonebox__pre" aria-hidden="true">
                +91
              </span>
              <input
                id={`${id}-p`}
                className="input"
                type="tel"
                inputMode="tel"
                autoComplete="tel-national"
                placeholder="98765 43210"
                value={phoneIn}
                onChange={(e) => setPhoneIn(e.target.value)}
                aria-invalid={error ? true : undefined}
                aria-describedby={described}
                disabled={busy}
              />
            </div>
          </div>
          <button className="btn btn--primary btn--big btn--block" type="submit" disabled={busy}>
            {busy ? <Spinner /> : null}
            {busy ? 'Sending…' : 'Send code'}
          </button>
        </form>
      ) : (
        <form className="form" onSubmit={onVerify} noValidate style={{ gap: 12 }}>
          <div className="field">
            <label className="field__label" htmlFor={`${id}-c`}>
              Code sent to {spaced(sentTo)}
            </label>
            <input
              ref={codeRef}
              id={`${id}-c`}
              className="input code"
              type="text"
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={6}
              placeholder="123456"
              value={code}
              onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
              aria-invalid={error ? true : undefined}
              aria-describedby={described}
              disabled={busy}
            />
          </div>
          <button className="btn btn--primary btn--big btn--block" type="submit" disabled={busy}>
            {busy ? <Spinner /> : null}
            {busy ? 'Checking…' : 'Sign in'}
          </button>
          <div className="linkbtns">
            <button
              type="button"
              className="btn btn--quiet"
              disabled={busy || wait > 0}
              onClick={async () => {
                setCode('');
                if (await send(sentTo)) codeRef.current?.focus();
              }}
            >
              {wait > 0 ? `Send again in ${wait}s` : 'Send again'}
            </button>
            <button
              type="button"
              className="btn btn--quiet"
              disabled={busy}
              onClick={() => {
                setStep('phone');
                setError('');
                setStatus('');
              }}
            >
              Use another number
            </button>
          </div>
        </form>
      )}
      <p id={`${id}-s`} className="muted small" role="status" aria-live="polite">
        {status}
      </p>
      {error ? (
        <p id={`${id}-e`} className="field__error" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}

// The admin PIN (the app's auth.admin_pin), where the app has one: it opens
// the admin as its staff, kept for this browser tab.
function PINSignIn({ onIn, open: openAtFirst = false }: { onIn: () => void; open?: boolean }) {
  const id = useId();
  const [open, setOpen] = useState(openAtFirst);
  const [pin, setPin] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  if (!open) {
    return (
      <button type="button" className="btn btn--quiet" onClick={() => setOpen(true)}>
        Use the admin PIN instead
      </button>
    );
  }
  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!pin.trim()) return setError('Enter the PIN.');
    setBusy(true);
    setError('');
    setPIN(pin.trim());
    try {
      const me = await api.me();
      if (!me.pin && !me.roles?.some((r) => r !== 'anyone')) throw new ApiError(401, 'That PIN did not open the admin.');
      onIn();
    } catch (err) {
      setPIN('');
      setError((err as Error).message);
      setBusy(false);
    }
  }
  return (
    <form className="form" onSubmit={onSubmit} noValidate style={{ gap: 12 }}>
      <div className="field">
        <label className="field__label" htmlFor={`${id}-pin`}>
          Admin PIN
        </label>
        <input
          id={`${id}-pin`}
          className="input"
          type="password"
          inputMode="numeric"
          autoComplete="current-password"
          value={pin}
          onChange={(e) => setPin(e.target.value)}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? `${id}-e` : undefined}
          disabled={busy}
          autoFocus
        />
        {error ? (
          <p id={`${id}-e`} className="field__error" role="alert">
            {error}
          </p>
        ) : null}
      </div>
      <button className="btn btn--big btn--block" type="submit" disabled={busy}>
        {busy ? <Spinner /> : null}
        {busy ? 'Checking…' : 'Open with the PIN'}
      </button>
    </form>
  );
}

function GoogleLogo() {
  return (
    <svg viewBox="0 0 48 48" aria-hidden="true" focusable="false">
      <path fill="#EA4335" d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z" />
      <path fill="#4285F4" d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z" />
      <path fill="#FBBC05" d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z" />
      <path fill="#34A853" d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z" />
    </svg>
  );
}
