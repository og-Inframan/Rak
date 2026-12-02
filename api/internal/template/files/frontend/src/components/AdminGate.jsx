import { createContext, useCallback, useContext, useEffect, useId, useState } from 'react';
import { api, clearAdminPIN, setAdminPIN } from '../lib/api.js';
import { useWords } from '../i18n/language.jsx';
import { GoogleButton, PhoneSignIn, signOut } from '../rak';
import { ErrorState, Loading } from './States.jsx';

// The admin page's door. Put /admin's content inside it:
//
//   <Route path="/admin/*" element={<AdminGate><Admin /></AdminGate>} />
//
// It asks GET /api/admin/check how the admin page is entered, which the server's
// settings choose (backend/internal/admin says how), and shows its content
// only to someone who is in:
//
// - With a PIN (ADMIN_PIN), it asks for the PIN and keeps it for the browser
//   tab (setAdminPIN); api(path, { admin: true }) sends it with every admin
//   call.
// - With the staff's sign-in (ADMIN_STAFF), it shows Continue with Google and
//   the phone sign-in, then checks again. Someone signed in who is not on the
//   staff is told so, with a way to sign out and use another account. The
//   session cookie goes with every call by itself.
//
// Inside it, useAdmin() is who is in:
//
//   const { access, owner, user, recheck, leave } = useAdmin();
//
// access is "pin" or "sign-in"; owner whether they may do what only an owner
// may (the routes behind a.Admin.RequireOwner; always true with a PIN); user
// the staff member signed in ({ id, name, email, phone, picture }, null with
// a PIN); recheck() asks again (after an admin call answered 401 or 403, say);
// leave() locks the admin page again (forgets the PIN, or signs out), and
// rejects with the sentence to show where signing out did not work.
//
// Its words are i18n/words.js's admin.* rows.

const AdminContext = createContext(null);

/** Who is in the admin page; only inside AdminGate. */
export function useAdmin() {
  const admin = useContext(AdminContext);
  if (!admin) throw new Error('useAdmin is only for what AdminGate shows');
  return admin;
}

/** The gate's state for an answer of GET /api/admin/check, or for its refusal. */
export function gateOf(answer, refusal) {
  if (!refusal) {
    if (answer && answer.access === 'sign-in') {
      return { phase: 'in', access: 'sign-in', owner: Boolean(answer.owner), user: answer.user || null };
    }
    return { phase: 'in', access: 'pin', owner: true, user: null };
  }
  const body = refusal.body || {};
  if (body.access === 'pin') {
    if (body.code === 'no_pin') return { phase: 'closed', message: refusal.message };
    // A wrong PIN kept would be sent again: it is forgotten.
    if (body.code !== 'pin_needed') clearAdminPIN();
    return { phase: 'pin', error: body.code === 'pin_needed' ? '' : refusal.message };
  }
  if (body.access === 'sign-in' && body.code === 'signed_out') return { phase: 'sign-in' };
  if (body.access === 'sign-in' && body.code === 'not_staff') {
    return { phase: 'not-staff', message: refusal.message, user: body.user || null };
  }
  return { phase: 'error', error: refusal };
}

export function AdminGate({ children }) {
  const t = useWords();
  const [gate, setGate] = useState({ phase: 'checking' });

  const recheck = useCallback(async () => {
    try {
      setGate(gateOf(await api('/admin/check', { admin: true })));
    } catch (err) {
      setGate(gateOf(null, err));
    }
  }, []);

  useEffect(() => {
    recheck();
  }, [recheck]);

  const leave = useCallback(async () => {
    if (gate.access === 'pin') {
      clearAdminPIN();
      setGate({ phase: 'pin', error: '' });
      return;
    }
    await signOut();
    await recheck();
  }, [gate.access, recheck]);

  switch (gate.phase) {
    case 'checking':
      return <Loading label={t('admin.opening')} shape="text" />;
    case 'in':
      return (
        <AdminContext.Provider
          value={{ access: gate.access, owner: gate.owner, user: gate.user, recheck, leave }}
        >
          {children}
        </AdminContext.Provider>
      );
    case 'pin':
      return <PINForm error={gate.error} onPIN={recheck} />;
    case 'sign-in':
      return <SignIn onSignedIn={recheck} />;
    case 'not-staff':
      return <NotStaff message={gate.message} onSignedOut={recheck} />;
    case 'closed':
      return <ErrorState title={t('admin.closed')} error={{ message: gate.message }} />;
    default:
      return <ErrorState title={t('admin.failed')} error={gate.error} onRetry={recheck} />;
  }
}

export default AdminGate;

function PINForm({ error, onPIN }) {
  const t = useWords();
  const id = useId();
  const [pin, setPin] = useState('');
  const [busy, setBusy] = useState(false);

  async function onSubmit(e) {
    e.preventDefault();
    setBusy(true);
    setAdminPIN(pin.trim());
    await onPIN();
    setBusy(false);
    setPin('');
  }

  return (
    <section className="admin-gate surface" aria-labelledby={`${id}-title`}>
      <h1 id={`${id}-title`} className="admin-gate__title">
        {t('admin.title')}
      </h1>
      <form className="rak-form" onSubmit={onSubmit} noValidate>
        <label className="rak-label" htmlFor={`${id}-pin`}>
          {t('admin.pin')}
        </label>
        <input
          id={`${id}-pin`}
          className="rak-input"
          type="password"
          inputMode="numeric"
          autoComplete="current-password"
          value={pin}
          onChange={(e) => setPin(e.target.value)}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? `${id}-error` : undefined}
          disabled={busy}
          required
        />
        <button className="button" type="submit" disabled={busy || pin.trim() === ''}>
          {busy ? t('admin.checking') : t('admin.open')}
        </button>
        {error && (
          <p id={`${id}-error`} className="rak-message rak-message--error" role="alert">
            {error}
          </p>
        )}
      </form>
    </section>
  );
}

function SignIn({ onSignedIn }) {
  const t = useWords();
  const id = useId();
  return (
    <section className="admin-gate surface" aria-labelledby={`${id}-title`}>
      <h1 id={`${id}-title`} className="admin-gate__title">
        {t('admin.signInTitle')}
      </h1>
      <p className="muted">{t('admin.signInText')}</p>
      <GoogleButton fullWidth />
      <p className="admin-gate__or muted">{t('admin.orPhone')}</p>
      <PhoneSignIn onSignedIn={onSignedIn} />
    </section>
  );
}

function NotStaff({ message, onSignedOut }) {
  const t = useWords();
  const id = useId();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function onSignOut() {
    setBusy(true);
    setError('');
    try {
      await signOut();
      await onSignedOut();
    } catch (err) {
      setError(err.message);
      setBusy(false);
    }
  }

  return (
    <section className="admin-gate surface" aria-labelledby={`${id}-title`}>
      <h1 id={`${id}-title`} className="admin-gate__title">
        {t('admin.notStaff')}
      </h1>
      <p>{message}</p>
      <button className="button" type="button" onClick={onSignOut} disabled={busy}>
        {busy ? t('admin.signingOut') : t('admin.signOut')}
      </button>
      {error && (
        <p className="rak-message rak-message--error" role="alert">
          {error}
        </p>
      )}
    </section>
  );
}
