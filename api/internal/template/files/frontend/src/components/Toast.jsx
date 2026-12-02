import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { Portal } from './Sheet.jsx';
import Icon from './Icon.jsx';

// A toast: a short line at the bottom of the screen, above the tab bar, that
// says what just happened ("Saved", "Added to your bag") and goes by itself.
// It is drawn in document.body, never inside the page.
//
//   const toast = useToast();
//   toast(t('form.saved'));
//   toast(error.message, { tone: 'error' });
//
// main.jsx puts ToastProvider around the app. A toast is never the only
// place an error is said where a form has a field for it: say it there.

const TIMES = { info: 3500, success: 3500, error: 6000 };

const ToastContext = createContext(() => {});

export function ToastProvider({ children }) {
  const [toasts, setToasts] = useState([]);
  const timers = useRef(new Map());
  const next = useRef(0);

  const dismiss = useCallback((id) => {
    setToasts((all) => all.filter((x) => x.id !== id));
    clearTimeout(timers.current.get(id));
    timers.current.delete(id);
  }, []);

  const show = useCallback(
    (message, { tone = 'success' } = {}) => {
      next.current += 1;
      const id = next.current;
      // Two at most: the newest replaces the oldest.
      setToasts((all) => [...all.slice(-1), { id, message, tone }]);
      timers.current.set(
        id,
        setTimeout(() => dismiss(id), TIMES[tone] ?? TIMES.info),
      );
      return id;
    },
    [dismiss],
  );

  useEffect(() => {
    const all = timers.current;
    return () => all.forEach((timer) => clearTimeout(timer));
  }, []);

  const value = useMemo(() => show, [show]);
  return (
    <ToastContext.Provider value={value}>
      {children}
      <Portal>
        <div className="toasts" role="status" aria-live="polite">
          {toasts.map((x) => (
            <div key={x.id} className={`toast toast--${x.tone}`}>
              {x.tone === 'error' && <Icon name="alert" size={20} />}
              {x.tone === 'success' && <Icon name="check" size={20} />}
              <span>{x.message}</span>
            </div>
          ))}
        </div>
      </Portal>
    </ToastContext.Provider>
  );
}

/** toast(message, { tone: 'success' | 'info' | 'error' }). */
export function useToast() {
  return useContext(ToastContext);
}
