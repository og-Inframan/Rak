import { useCallback, useEffect, useState } from 'react';
import { api } from './api.js';

// useApi loads path from the API as the component shows, and again on
// reload(): { data, error, loading, reload }. A path of null loads nothing.
export function useApi(path, options) {
  const [state, setState] = useState({ data: null, error: null, loading: path != null });
  const [round, setRound] = useState(0);
  const reload = useCallback(() => setRound((n) => n + 1), []);
  const admin = options?.admin ?? false;

  useEffect(() => {
    if (path == null) {
      setState({ data: null, error: null, loading: false });
      return undefined;
    }
    const ctrl = new AbortController();
    setState((s) => ({ ...s, error: null, loading: true }));
    api(path, { admin, signal: ctrl.signal })
      .then((data) => setState({ data, error: null, loading: false }))
      .catch((error) => {
        if (error?.name !== 'AbortError') {
          setState({ data: null, error, loading: false });
        }
      });
    return () => ctrl.abort();
  }, [path, admin, round]);

  return { ...state, reload };
}
