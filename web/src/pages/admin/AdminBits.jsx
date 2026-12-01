import { createContext, useCallback, useContext, useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { isAbort } from '../../api/client.js';
import { Button, ErrorNote, Skeleton } from '../../components/ui.jsx';
import { PERIODS } from './adminWords.js';

/**
 * Whether the console is an admin's: a page whose read answers 404 says so,
 * and the layout shows nothing is there.
 */
export const AdminGate = createContext({ refuse: () => {} });

/** What an admin route answers anyone but an admin. */
export const NOT_AN_ADMIN = 'There is no such API route.';

/**
 * Reads what a page shows with load(signal), again whenever deps change and
 * on reload(). A 404 is the console not being this person's (AdminGate); a
 * 401 is the sign-in page's to handle.
 * @returns {{ data: any, error: any, loading: boolean, reload: () => Promise<void>, setData: Function }}
 */
export function useAdminRead(load, deps) {
  const { refuse } = useContext(AdminGate);
  const [data, setData] = useState(null);
  const [error, setError] = useState(null);
  const [loading, setLoading] = useState(true);
  const seq = useRef(0);
  const run = useCallback(async () => {
    const mine = ++seq.current;
    const ctrl = new AbortController();
    setLoading(true);
    setError(null);
    try {
      const got = await load(ctrl.signal);
      if (mine === seq.current) setData(got);
    } catch (err) {
      if (isAbort(err) || mine !== seq.current) return;
      // An admin route answers anyone else as a route that is not there.
      if (err?.status === 404 && err?.message === NOT_AN_ADMIN) refuse();
      else if (err?.status !== 401) setError(err);
    } finally {
      if (mine === seq.current) setLoading(false);
    }
    // load is read anew each time deps change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
  useEffect(() => {
    run();
    return () => {
      seq.current += 1;
    };
  }, [run]);
  return { data, error, loading, reload: run, setData };
}

/** A page's head: its title, a line of what it is, and its controls. */
export function AdminHead({ title, lede, children }) {
  return (
    <div className="admin-head">
      <div>
        <h1>{title}</h1>
        {lede ? <p className="muted">{lede}</p> : null}
      </div>
      {children ? <div className="admin-head-tools">{children}</div> : null}
    </div>
  );
}

/** Which period the numbers are of: a row of choices, one picked. */
export function PeriodPicker({ value, onChange, label = 'Period', options = PERIODS }) {
  const name = useId();
  return (
    <fieldset className="admin-periods">
      <legend className="visually-hidden">{label}</legend>
      {options.map((p) => (
        <label key={p.id} className={`admin-period${value === p.id ? ' is-picked' : ''}`}>
          <input type="radio" name={name} value={p.id} checked={value === p.id} onChange={() => onChange(p.id)} />
          <span>{p.label}</span>
        </label>
      ))}
    </fieldset>
  );
}

/** A select of a list's filters, its label above it. */
export function FilterSelect({ label, value, onChange, options }) {
  const id = useId();
  return (
    <label className="field admin-filter" htmlFor={id}>
      <span className="field-label">{label}</span>
      <select id={id} className="input" value={value} onChange={(e) => onChange(e.target.value)}>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    </label>
  );
}

/** A search a list is found by: it applies as it is sent. */
export function SearchForm({ label, placeholder, value, onSearch }) {
  const id = useId();
  const [text, setText] = useState(value ?? '');
  useEffect(() => setText(value ?? ''), [value]);
  return (
    <form
      className="admin-search-form"
      role="search"
      onSubmit={(e) => {
        e.preventDefault();
        onSearch(text.trim());
      }}
    >
      <label className="field admin-filter admin-filter-wide" htmlFor={id}>
        <span className="field-label">{label}</span>
        <input id={id} className="input" type="search" placeholder={placeholder} value={text} onChange={(e) => setText(e.target.value)} />
      </label>
      <Button type="submit" variant="secondary" className="admin-search-go">
        Search
      </Button>
    </form>
  );
}

/** Where a list is, and the way to the page before and after. */
export function Pager({ page, limit, total, hasMore, onPage, label = 'Pages' }) {
  if (page <= 1 && !hasMore) return null;
  const first = (page - 1) * limit + 1;
  const last = total != null ? Math.min(page * limit, total) : null;
  return (
    <nav className="admin-pager" aria-label={label}>
      <Button variant="ghost" size="sm" icon="arrowLeft" disabled={page <= 1} onClick={() => onPage(page - 1)}>
        Newer
      </Button>
      <span className="admin-pager-where">
        {total != null ? `${first}–${last} of ${total.toLocaleString('en-IN')}` : `Page ${page}`}
      </span>
      <Button variant="ghost" size="sm" iconAfter="arrowRight" disabled={!hasMore} onClick={() => onPage(page + 1)}>
        Older
      </Button>
    </nav>
  );
}

/** Rows that are loading, in the shape of the rows to come. */
export function ListSkeleton({ rows = 3, label = 'Loading' }) {
  return (
    <ul className="admin-list" aria-label={label} aria-busy="true">
      {Array.from({ length: rows }, (_, i) => (
        <li key={i} className="admin-row card">
          <Skeleton width="45%" height={16} />
          <Skeleton width="70%" height={12} />
        </li>
      ))}
    </ul>
  );
}

/** Nothing to list: why, and what to do next. */
export function AdminEmpty({ title, children, action }) {
  return (
    <div className="admin-empty card">
      <span className="empty-icon" aria-hidden="true" />
      <h2>{title}</h2>
      {children ? <p className="muted">{children}</p> : null}
      {action ?? null}
    </div>
  );
}

/** A read that failed, said with Try again. */
export function AdminError({ error, title, onRetry }) {
  return <ErrorNote error={error} title={title} onRetry={onRetry} />;
}

/**
 * How wide a stat's number is, in characters, for its size (admin.css's
 * --chars): a digit or a sign is one, a separator (",", ".") 0.4, as the
 * display face draws them at about a third of a digit.
 */
export function statChars(text) {
  let n = 0;
  for (const ch of String(text ?? '')) n += ch === ',' || ch === '.' ? 0.4 : 1;
  return Math.max(1, Math.round(n * 10) / 10);
}

/**
 * A number the overview counts, opening the list it counts. The number never
 * wraps: its size follows its length (--chars) to fit the tile's width
 * (admin.css). exact is the amount a rounded value stands for ("₹8,585.68"
 * under "₹8,586"): the value's title, and what a screen reader reads.
 */
export function Stat({ label, value, exact, to, hint, tone }) {
  const text = String(value ?? '');
  const body = (
    <>
      <span className="admin-stat-label">{label}</span>
      <span
        className={`admin-stat-value${tone ? ` is-${tone}` : ''}`}
        style={{ '--chars': statChars(text) }}
        title={exact || undefined}
      >
        {exact ? (
          <>
            <span aria-hidden="true">{text}</span>
            <span className="visually-hidden">{exact}</span>
          </>
        ) : (
          text
        )}
      </span>
      {hint ? <span className="admin-stat-hint">{hint}</span> : null}
    </>
  );
  if (!to) return <div className="admin-stat">{body}</div>;
  return (
    <Link to={to} className="admin-stat admin-stat-link">
      {body}
    </Link>
  );
}

/** A link to a list with a filter cleared: "✕ rosa@example.com". */
export function FilterChip({ children, onClear, clearLabel }) {
  return (
    <span className="admin-chip">
      <span>{children}</span>
      <button type="button" className="admin-chip-clear" onClick={onClear} aria-label={clearLabel}>
        ×
      </button>
    </span>
  );
}
