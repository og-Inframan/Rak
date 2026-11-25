import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { Navigate, useLocation, useNavigate } from 'react-router-dom';
import { setUnauthorizedHandler } from '../api/client.js';
import { getMe, logout } from '../api/rak.js';
import { safeNext } from '../lib/format.js';

const AuthContext = createContext(null);

/** The sign-in page's address, keeping where the person was going. */
export function signInPath(next) {
  const target = safeNext(next, '');
  return target ? `/signin?next=${encodeURIComponent(target)}` : '/signin';
}

/**
 * Who is signed in. It reads /api/me once, and any 401 from then on (a session
 * that ended) signs the page out and sends the person to sign in, keeping the
 * page they were on as `next`.
 */
export function AuthProvider({ children }) {
  const [state, setState] = useState({ status: 'loading', user: null, error: null });
  const navigate = useNavigate();
  const location = useLocation();
  const here = useRef('');
  here.current = location.pathname + location.search;

  const load = useCallback(async () => {
    setState((s) => ({ ...s, status: 'loading', error: null }));
    try {
      const user = await getMe();
      setState({ status: user ? 'signed_in' : 'signed_out', user, error: null });
    } catch (error) {
      setState({ status: 'error', user: null, error });
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  useEffect(
    () =>
      setUnauthorizedHandler(() => {
        setState({ status: 'signed_out', user: null, error: null });
        if (!here.current.startsWith('/signin')) navigate(signInPath(here.current), { replace: true });
      }),
    [navigate],
  );

  const signedIn = useCallback((user) => setState({ status: 'signed_in', user, error: null }), []);

  const signOut = useCallback(async () => {
    try {
      await logout();
    } finally {
      setState({ status: 'signed_out', user: null, error: null });
      navigate('/', { replace: true });
    }
  }, [navigate]);

  const value = useMemo(() => ({ ...state, reload: load, signedIn, signOut }), [state, load, signedIn, signOut]);
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth() {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth outside AuthProvider');
  return ctx;
}

/** A page for signed-in people: the rest are sent to sign in. */
export function RequireAuth({ children, fallback = null }) {
  const auth = useAuth();
  const location = useLocation();
  if (auth.status === 'loading') return fallback;
  if (auth.status !== 'signed_in') return <Navigate to={signInPath(location.pathname + location.search)} replace />;
  return children;
}
