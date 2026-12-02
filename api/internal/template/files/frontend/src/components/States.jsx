import { useCallback, useEffect, useRef, useState } from 'react';
import { useWords } from '../i18n/language.jsx';
import { SKELETONS } from './Skeleton.jsx';

// The states every screen that loads something has (loading, nothing yet,
// and an error with a way to try again), and the one way a screen reads what
// it loads: useLoad and Loaded, which show the data only once it is there,
// so no screen reads data before it has loaded and goes blank.
//
//   const orders = useLoad((signal) => api('/orders', { signal }), []);
//   return (
//     <Loaded state={orders} skeleton="list" empty={<Empty title={t('orders.none')} />}>
//       {(list) => <OrderList orders={list} />}
//     </Loaded>
//   );
//
// useLoad(load, deps) calls load(signal) as the screen shows, and again when
// a dep changes or on reload(); load is any function that returns a promise
// (the Go backend's api() through lib/useApi.js's useApi(path), the engine's
// client: (signal) => api.orders.list({ signal })), or null to load nothing.
// It answers { status, data, error, reload, reloading }: status is 'loading'
// (before the first answer), 'error' or 'ready' ('idle' for null). data is
// what loaded, kept while it loads again (reloading).

export function useLoad(load, deps) {
  const [state, setState] = useState(() => ({
    status: load ? 'loading' : 'idle',
    data: undefined,
    error: null,
    reloading: false,
  }));
  const [round, setRound] = useState(0);
  const reload = useCallback(() => setRound((n) => n + 1), []);
  const latest = useRef(load);
  latest.current = load;

  useEffect(() => {
    const run = latest.current;
    if (!run) {
      setState({ status: 'idle', data: undefined, error: null, reloading: false });
      return undefined;
    }
    const ctrl = new AbortController();
    setState((s) => (s.status === 'ready' ? { ...s, reloading: true } : { ...s, status: 'loading', error: null }));
    let pending;
    try {
      pending = Promise.resolve(run(ctrl.signal));
    } catch (error) {
      pending = Promise.reject(error);
    }
    pending.then(
      (data) => {
        if (!ctrl.signal.aborted) setState({ status: 'ready', data, error: null, reloading: false });
      },
      (error) => {
        if (ctrl.signal.aborted || error?.name === 'AbortError') return;
        setState((s) => ({ status: 'error', data: s.data, error, reloading: false }));
      },
    );
    return () => ctrl.abort();
    // The caller's deps say when to load again.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...(deps || []), round, Boolean(load)]);

  return { ...state, loading: state.status === 'loading', reload };
}

function isEmptyData(data) {
  return data == null || (Array.isArray(data) && data.length === 0);
}

// Shows the state of what useLoad (or useApi) loaded: a skeleton shaped like
// what comes ('list', 'grid', 'detail', 'text', or an element of your own)
// while it loads, the error with Try again, empty where there is nothing (an
// empty list, or isEmpty(data)), else children(data).
export function Loaded({ state, skeleton = 'list', empty = null, isEmpty = isEmptyData, label, children }) {
  if (state.status === 'idle') return null;
  if (state.status === 'loading') return <Loading label={label} shape={skeleton} />;
  if (state.status === 'error') return <ErrorState error={state.error} onRetry={state.reload} />;
  if (empty && isEmpty(state.data)) return empty;
  return children(state.data);
}

export function Loading({ label, shape = 'list' }) {
  const t = useWords();
  const Shape = typeof shape === 'string' ? SKELETONS[shape] || SKELETONS.list : null;
  return (
    <div className="state state--loading" role="status" aria-live="polite" data-loading="">
      <span className="visually-hidden">{label || t('state.loading')}</span>
      {Shape ? <Shape /> : shape}
    </div>
  );
}

export function Empty({ title, children, action }) {
  return (
    <div className="state">
      <p className="state__title">{title}</p>
      {children ? <p className="muted">{children}</p> : null}
      {action}
    </div>
  );
}

export function ErrorState({ error, onRetry, title }) {
  const t = useWords();
  const message = error?.message || t('state.errorText');
  return (
    <div className="state state--error" role="alert">
      <p className="state__title">{title || t('state.errorTitle')}</p>
      <p className="muted">{message}</p>
      {onRetry ? (
        <button type="button" className="button button--quiet" onClick={onRetry}>
          {t('state.retry')}
        </button>
      ) : null}
    </div>
  );
}
