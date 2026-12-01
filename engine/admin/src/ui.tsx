// The admin's small pieces: buttons' icons, badges, the states a screen that
// loads has (skeleton, empty, error), a dialog, and short notes (toasts).

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { humanize } from './format';

// Icons: a few strokes each, drawn at 24.
const PATHS: Record<string, string> = {
  menu: 'M4 7h16M4 12h16M4 17h16',
  back: 'M15 5l-7 7 7 7',
  plus: 'M12 5v14M5 12h14',
  search: 'M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM20 20l-4-4',
  home: 'M4 11l8-7 8 7v8a1 1 0 0 1-1 1h-4v-6h-6v6H5a1 1 0 0 1-1-1z',
  box: 'M4 8l8-4 8 4v8l-8 4-8-4zM4 8l8 4 8-4M12 12v8',
  list: 'M8 6h12M8 12h12M8 18h12M4 6h.01M4 12h.01M4 18h.01',
  chart: 'M4 20V10M10 20V4M16 20v-7M22 20H2',
  download: 'M12 4v11M7 10l5 5 5-5M5 20h14',
  user: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 20c1.5-3.5 4.5-5 8-5s6.5 1.5 8 5',
  out: 'M15 4h4v16h-4M10 8l-4 4 4 4M6 12h10',
  photo: 'M4 6h16v13H4zM8 11a2 2 0 1 0 0-.01M20 16l-5-5-8 8',
  edit: 'M4 20h4L19 9l-4-4L4 16zM14 6l4 4',
  trash: 'M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13',
  check: 'M5 12l5 5 9-10',
  x: 'M6 6l12 12M18 6L6 18',
  bag: 'M6 8h12l-1 12H7zM9 8a3 3 0 0 1 6 0',
  store: 'M4 9l2-5h12l2 5M4 9v11h16V9M4 9h16M9 20v-6h6v6',
  inbox: 'M4 13l3-8h10l3 8v6H4zM4 13h5a3 3 0 0 0 6 0h5',
  book: 'M5 4h11a3 3 0 0 1 3 3v13H8a3 3 0 0 1-3-3zM5 17a3 3 0 0 1 3-3h11',
  gear: 'M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM19 12l2-1-1-3-2 .2-1.3-1.5.4-2-3-1-1 1.8h-2L10 3.7 7 4.7l.4 2L6 8.2 4 8l-1 3 2 1v.2L3 13l1 3 2-.2 1.3 1.5-.4 2 3 1 1-1.8h2l1.1 1.8 3-1-.4-2 1.4-1.5 2 .2 1-3-2-1z',
  refresh: 'M20 11a8 8 0 1 0-2.3 5.7M20 5v6h-6',
  bell: 'M6 16V11a6 6 0 0 1 12 0v5l2 2H4zM10 20a2 2 0 0 0 4 0',
};

export function Icon({ name, className = '', label }: { name: string; className?: string; label?: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
      aria-hidden={label ? undefined : true}
      role={label ? 'img' : undefined}
      aria-label={label}
      focusable="false"
    >
      <path d={PATHS[name] || PATHS.box} />
    </svg>
  );
}

const TONES: [RegExp, string][] = [
  [/cancel|fail|reject|refund_due|declin|error|lost|expired|blocked|inactive|out_of_stock/, 'err'],
  [/deliver|paid|done|complet|success|refunded|active|approved|resolved|closed|open$/, 'ok'],
  [/pending|new|due|waiting|draft|claimed|hold|review/, 'warn'],
  [/confirm|pack|progress|out_for|ready|ship|dispatch|process|sent|transit|prepar/, 'info'],
];

/** A state's tone: what colour its badge is. */
export function toneOf(state: string): string {
  const s = state.toLowerCase();
  for (const [re, tone] of TONES) if (re.test(s)) return tone;
  return '';
}

export function Badge({ children, tone = '', plain = false }: { children: ReactNode; tone?: string; plain?: boolean }) {
  return <span className={`badge${tone ? ` badge--${tone}` : ''}${plain ? ' badge--plain' : ''}`}>{children}</span>;
}

export function StateBadge({ state, label }: { state: string; label?: string }) {
  if (state === '' || state === undefined || state === null) return null;
  return <Badge tone={toneOf(state)}>{label ? `${label}: ` : ''}{humanize(state)}</Badge>;
}

export function Spinner({ label }: { label?: string }) {
  return (
    <>
      <span className="spinner" aria-hidden="true" />
      {label ? <span className="visually-hidden">{label}</span> : null}
    </>
  );
}

export function Sk({ w = '100%', h = 16, r }: { w?: string | number; h?: number; r?: number }) {
  return <span className="sk" style={{ width: w, height: h, borderRadius: r }} />;
}

/** A list's skeleton: cards in the shape of what is coming. */
export function ListSkeleton({ rows = 4, label = 'Loading…' }: { rows?: number; label?: string }) {
  return (
    <div role="status" aria-live="polite" aria-busy="true">
      <span className="visually-hidden">{label}</span>
      <ul className="rows" aria-hidden="true">
        {Array.from({ length: rows }, (_, i) => (
          <li key={i} className="rowcard">
            <div className="rowcard__top">
              <div className="rowcard__main">
                <Sk w="45%" h={18} />
                <Sk w="75%" h={14} />
              </div>
              <Sk w={56} h={18} />
            </div>
            <div style={{ display: 'flex', gap: 8 }}>
              <Sk w={84} h={26} r={999} />
              <Sk w={70} h={26} r={999} />
            </div>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function PageSkeleton({ label = 'Loading…' }: { label?: string }) {
  return (
    <div role="status" aria-live="polite" aria-busy="true" style={{ display: 'grid', gap: 14 }}>
      <span className="visually-hidden">{label}</span>
      <Sk w="40%" h={28} />
      <Sk w="60%" h={16} />
      <div className="card section" style={{ display: 'grid', gap: 12 }} aria-hidden="true">
        {Array.from({ length: 5 }, (_, i) => (
          <div key={i} style={{ display: 'flex', gap: 12 }}>
            <Sk w="30%" h={14} />
            <Sk w="50%" h={14} />
          </div>
        ))}
      </div>
    </div>
  );
}

export function Empty({ title, children, action, icon = 'inbox' }: { title: string; children?: ReactNode; action?: ReactNode; icon?: string }) {
  return (
    <div className="state">
      <span className="state__art">
        <Icon name={icon} />
      </span>
      <p className="state__title">{title}</p>
      {children ? <p className="muted">{children}</p> : null}
      {action}
    </div>
  );
}

export function ErrorBox({ error, onRetry, title = "This didn't load." }: { error: unknown; onRetry?: () => void; title?: string }) {
  const message = (error as Error)?.message || 'Try again in a minute.';
  return (
    <div className="state" role="alert">
      <span className="state__art" style={{ color: 'var(--err)' }}>
        <Icon name="x" />
      </span>
      <p className="state__title">{title}</p>
      <p className="muted">{message}</p>
      {onRetry ? (
        <button type="button" className="btn" onClick={onRetry}>
          <Icon name="refresh" /> Try again
        </button>
      ) : null}
    </div>
  );
}

export function Banner({ tone = '', children, live = false }: { tone?: '' | 'err' | 'ok'; children: ReactNode; live?: boolean }) {
  return (
    <div className={`banner${tone ? ` banner--${tone}` : ''}`} role={tone === 'err' ? 'alert' : live ? 'status' : undefined}>
      <div>{children}</div>
    </div>
  );
}

// ── A dialog: a sheet from below on a phone, a box in the middle otherwise.

export function Dialog({
  title,
  children,
  onClose,
  footer,
  busy = false,
  describedBy,
}: {
  title: string;
  children?: ReactNode;
  onClose: () => void;
  footer?: ReactNode;
  busy?: boolean;
  describedBy?: string;
}) {
  const id = useId();
  const panel = useRef<HTMLDivElement>(null);
  const opener = useRef<Element | null>(null);

  useEffect(() => {
    opener.current = document.activeElement;
    const el = panel.current;
    const first = el?.querySelector<HTMLElement>('input, select, textarea, button:not([data-close])');
    (first || el)?.focus();
    const prev = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.body.style.overflow = prev;
      (opener.current as HTMLElement | null)?.focus?.();
    };
  }, []);

  function onKey(e: React.KeyboardEvent) {
    if (e.key === 'Escape' && !busy) {
      e.stopPropagation();
      onClose();
    }
    if (e.key !== 'Tab' || !panel.current) return;
    const focusable = panel.current.querySelectorAll<HTMLElement>(
      'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
    );
    if (!focusable.length) return;
    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  }

  return (
    <div className="sheet" onKeyDown={onKey}>
      <div className="sheet__backdrop" onClick={() => !busy && onClose()} aria-hidden="true" />
      <div
        ref={panel}
        className="sheet__panel"
        role="dialog"
        aria-modal="true"
        aria-labelledby={`${id}-t`}
        aria-describedby={describedBy}
        tabIndex={-1}
      >
        <h2 id={`${id}-t`}>{title}</h2>
        {children}
        {footer ? <div className="sheet__btns">{footer}</div> : null}
      </div>
    </div>
  );
}

/** Asks before something that cannot be taken back. */
export function Confirm({
  title,
  body,
  yes,
  grave = false,
  onYes,
  onClose,
}: {
  title: string;
  body?: ReactNode;
  yes: string;
  grave?: boolean;
  onYes: () => Promise<void> | void;
  onClose: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  return (
    <Dialog
      title={title}
      onClose={onClose}
      busy={busy}
      footer={
        <>
          <button
            type="button"
            className={`btn btn--big ${grave ? 'btn--danger btn--solid' : 'btn--primary'}`}
            disabled={busy}
            onClick={async () => {
              setBusy(true);
              setError('');
              try {
                await onYes();
              } catch (e) {
                setError((e as Error).message);
                setBusy(false);
              }
            }}
          >
            {busy ? <Spinner /> : null}
            {yes}
          </button>
          <button type="button" className="btn btn--big" onClick={onClose} disabled={busy} data-close>
            Keep it
          </button>
        </>
      }
    >
      {body ? <div className="muted">{body}</div> : null}
      {error ? <Banner tone="err">{error}</Banner> : null}
    </Dialog>
  );
}

// ── Toasts: one line that says what happened, read out politely.

interface Toast {
  id: number;
  text: string;
  err?: boolean;
}
const ToastCtx = createContext<(text: string, err?: boolean) => void>(() => {});

export function useToast() {
  return useContext(ToastCtx);
}

export function Toasts({ children }: { children: ReactNode }) {
  const [list, setList] = useState<Toast[]>([]);
  const seq = useRef(0);
  const say = useCallback((text: string, err = false) => {
    const id = ++seq.current;
    setList((l) => [...l.slice(-2), { id, text, err }]);
    setTimeout(() => setList((l) => l.filter((t) => t.id !== id)), err ? 6000 : 3200);
  }, []);
  return (
    <ToastCtx.Provider value={say}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {list.map((t) => (
          <div key={t.id} className={`toast${t.err ? ' toast--err' : ''}`}>
            {t.text}
          </div>
        ))}
      </div>
    </ToastCtx.Provider>
  );
}
