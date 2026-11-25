import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { getAccount } from '../api/rak.js';
import { useAuth } from '../auth/AuthContext.jsx';

const AccountContext = createContext(null);

const NONE = {
  status: 'idle',
  account: null,
  error: null,
  reload: async () => null,
  setAccount: () => {},
  setCredits: () => {},
};

/**
 * The signed-in customer's plan and credits (GET /api/account), read once
 * they are signed in and kept for every page: the header's credits, the
 * limits said where they would be, the account page. A read that fails keeps
 * what was read before; pages that need it say so themselves.
 */
export function AccountProvider({ children }) {
  const auth = useAuth();
  const signedIn = auth.status === 'signed_in';
  const userID = auth.user?.id ?? null;
  const [state, setState] = useState({ status: 'idle', account: null, error: null });
  const seq = useRef(0);

  const reload = useCallback(async () => {
    const mine = ++seq.current;
    setState((s) => ({ ...s, status: s.account ? 'ready' : 'loading', error: null }));
    try {
      const account = await getAccount();
      if (mine === seq.current) setState({ status: 'ready', account, error: null });
      return account;
    } catch (error) {
      if (mine === seq.current) setState((s) => ({ status: s.account ? 'ready' : 'error', account: s.account, error }));
      return null;
    }
  }, []);

  useEffect(() => {
    if (!signedIn) {
      seq.current += 1;
      setState({ status: 'idle', account: null, error: null });
      return;
    }
    reload();
  }, [signedIn, userID, reload]);

  /** An account read elsewhere (a payment's answer, an admin's own change). */
  const setAccount = useCallback((account) => {
    if (!account) return;
    seq.current += 1;
    setState({ status: 'ready', account, error: null });
  }, []);

  /** What is left once a turn is charged: the chat's `credits` event. */
  const setCredits = useCallback(({ balance, balance_words: words } = {}) => {
    setState((s) => {
      if (!s.account) return s;
      const period = { ...(s.account.period ?? {}) };
      if (Number.isFinite(Number(balance))) {
        period.balance = Number(balance);
        if (Number.isFinite(Number(period.granted))) period.spent = Number(period.granted) - Number(balance);
      }
      if (typeof words === 'string' && words) period.balance_words = words;
      return { ...s, account: { ...s.account, period } };
    });
  }, []);

  const value = useMemo(() => ({ ...state, reload, setAccount, setCredits }), [state, reload, setAccount, setCredits]);
  return <AccountContext.Provider value={value}>{children}</AccountContext.Provider>;
}

/** The account's state; outside a provider (a component tested alone), nothing is known. */
export function useAccount() {
  return useContext(AccountContext) ?? NONE;
}

/** The signed-in customer's plan, or null while it isn't known. */
export function usePlan() {
  return useAccount().account?.plan ?? null;
}
