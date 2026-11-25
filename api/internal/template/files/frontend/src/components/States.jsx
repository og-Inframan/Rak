// The states every screen that loads something has: loading, nothing yet, and
// an error with a way to try again.

export function Loading({ label = 'Loading…' }) {
  return (
    <div className="state" role="status" aria-live="polite">
      <span className="spinner" aria-hidden="true" />
      <span className="muted">{label}</span>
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

export function ErrorState({ error, onRetry, title = 'Something went wrong.' }) {
  const message = error?.message || 'Please try again.';
  return (
    <div className="state state--error" role="alert">
      <p className="state__title">{title}</p>
      <p className="muted">{message}</p>
      {onRetry ? (
        <button type="button" className="button button--quiet" onClick={onRetry}>
          Try again
        </button>
      ) : null}
    </div>
  );
}
