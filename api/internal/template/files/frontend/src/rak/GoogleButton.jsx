import { useEffect, useState } from 'react';
import { useWords, word } from '../i18n/language.jsx';
import './rak.css';

// "Continue with Google", in Google's own button style (keep its look: Google
// asks that its button not be restyled). It is a link to the backend, which
// sends the person to Google and back to `next`, signed in:
//
//   <GoogleButton />                  back to this page
//   <GoogleButton next="/orders" />   back to /orders
//
// A sign-in that did not finish comes back with ?signin_error=…, which the
// button shows under itself (with RAK Kit's own words, where it gave any).
// theme is "light" (the default), "dark" (on a dark background) or "neutral".

function message(code) {
  switch (code) {
    case 'cancelled':
      return word('kit.google.cancelled');
    case 'expired':
      return word('kit.google.expired');
    case 'unavailable':
      return word('kit.google.unavailable');
    default:
      return word('kit.google.failed');
  }
}

/** The page the person is on, without a sign-in's error. */
function here() {
  if (typeof window === 'undefined') return '/';
  const { pathname, search, hash } = window.location;
  const params = new URLSearchParams(search);
  params.delete('signin_error');
  const q = params.toString();
  return pathname + (q ? `?${q}` : '') + hash;
}

function startURL(next) {
  return `/api/auth/google/start?next=${encodeURIComponent(next || '/')}`;
}

// The backend keeps the kit's words for a failed sign-in in this cookie for
// a minute (never in the URL, which anyone can write).
const WORDS_COOKIE = '__Host-rak_signin_error';

function kitWords() {
  if (typeof document === 'undefined') return '';
  const pair = document.cookie.split('; ').find((c) => c.startsWith(`${WORDS_COOKIE}=`));
  if (!pair) return '';
  try {
    return decodeURIComponent(pair.slice(WORDS_COOKIE.length + 1).replace(/\+/g, ' ')).trim();
  } catch {
    return '';
  }
}

/** What to say for the ?signin_error the page has, or null. */
function signInError(words) {
  if (typeof window === 'undefined') return null;
  const code = new URLSearchParams(window.location.search).get('signin_error');
  if (!code) return null;
  if (code === 'failed' && words) {
    const said = /[.!?]$/.test(words) ? words : `${words}.`;
    return /try again/i.test(said) ? said : `${said} ${word('kit.tryAgain')}`;
  }
  return message(code);
}

export function GoogleButton({
  next,
  label,
  theme = 'light',
  fullWidth = false,
  showError = true,
  className = '',
}) {
  const t = useWords();
  // The kit's words are read once, and their cookie let go of at once.
  const [words] = useState(kitWords);
  useEffect(() => {
    if (words) document.cookie = `${WORDS_COOKIE}=; Max-Age=0; Path=/; Secure; SameSite=Lax`;
  }, [words]);
  const error = showError ? signInError(words) : null;
  const classes = [
    'rak-google-button',
    `rak-google-button--${theme}`,
    fullWidth ? 'rak-google-button--full' : '',
    className,
  ]
    .filter(Boolean)
    .join(' ');
  return (
    <div className={`rak-google${fullWidth ? ' rak-google--full' : ''}`}>
      <a
        className={classes}
        href={startURL(next ?? here())}
        onClick={(e) => {
          // The page may have moved on since this rendered.
          if (next == null) e.currentTarget.href = startURL(here());
        }}
      >
        <span className="rak-google-button__logo" aria-hidden="true">
          <GoogleLogo />
        </span>
        <span className="rak-google-button__label">{label || t('kit.google.continue')}</span>
      </a>
      {error && (
        <p className="rak-message rak-message--error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

// Google's "G", as Google gives it for sign-in buttons.
function GoogleLogo() {
  return (
    <svg viewBox="0 0 48 48" width="20" height="20" focusable="false">
      <path
        fill="#EA4335"
        d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z"
      />
      <path
        fill="#4285F4"
        d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z"
      />
      <path
        fill="#FBBC05"
        d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z"
      />
      <path
        fill="#34A853"
        d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z"
      />
      <path fill="none" d="M0 0h48v48H0z" />
    </svg>
  );
}
