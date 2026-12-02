import { useEffect, useSyncExternalStore } from 'react';
import { offline, post, readJSON, sentenceOf } from './http.js';

// Who is signed in, read once from GET /api/auth/me and shared by every
// component that asks: signing in (GoogleButton, PhoneSignIn) or out updates
// them all.
//
//   const { user, loading, signedIn, signOut } = useUser();
//   if (loading) return <Spinner />;
//   if (!signedIn) return <SignIn />;
//   return <p>Hello {user.name || user.phone}</p>;
//
// user is { id, name, email, phone, picture } (each "" where the sign-in gave
// none), or null. A Google sign-in reloads the page, so it is read afresh.

let state = { user: null, loading: true, error: null };
let asked = false;
let inflight = null;
const listeners = new Set();

function update(next) {
  state = { ...state, ...next };
  listeners.forEach((l) => l());
}

function subscribe(listener) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function snapshot() {
  return state;
}

/** Reads GET /api/auth/me again; resolves the user, or null. */
export function refreshUser() {
  asked = true;
  if (inflight) return inflight;
  update({ loading: true });
  inflight = (async () => {
    try {
      const res = await fetch('/api/auth/me', {
        credentials: 'same-origin',
        headers: { Accept: 'application/json' },
      });
      if (res.status === 401) {
        update({ user: null, loading: false, error: null });
      } else if (res.ok) {
        update({ user: await res.json(), loading: false, error: null });
      } else {
        update({ loading: false, error: sentenceOf(await readJSON(res), res.status) });
      }
    } catch {
      update({ loading: false, error: offline() });
    } finally {
      inflight = null;
    }
    return state.user;
  })();
  return inflight;
}

/** Sets who is signed in without asking the backend (after a sign-in that answered the user). */
export function setUser(user) {
  asked = true;
  update({ user: user || null, loading: false, error: null });
}

/** Signs out (POST /api/auth/logout). Rejects with the sentence to show where it did not work. */
export async function signOut() {
  let res;
  try {
    res = await post('/api/auth/logout');
  } catch {
    throw new Error(offline());
  }
  if (!res.ok) throw new Error(sentenceOf(res.data, res.status));
  update({ user: null, loading: false, error: null });
}

/**
 * { user, loading, error, signedIn, refresh, signOut }: error is a sentence
 * where /api/auth/me could not be read.
 */
export function useUser() {
  const s = useSyncExternalStore(subscribe, snapshot, snapshot);
  useEffect(() => {
    if (!asked) refreshUser();
  }, []);
  return {
    user: s.user,
    loading: s.loading,
    error: s.error,
    signedIn: Boolean(s.user),
    refresh: refreshUser,
    signOut,
  };
}
