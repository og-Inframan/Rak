import { forwardRef } from 'react';
import Icon, { Spinner } from './Icon.jsx';
import { waitWords } from '../lib/format.js';

/**
 * A button. `variant` is primary, secondary, ghost or danger; `busy` shows a
 * spinner and keeps the button from being pressed twice.
 */
export const Button = forwardRef(function Button(
  {
    variant = 'secondary',
    size = 'md',
    busy = false,
    icon,
    iconAfter,
    children,
    className = '',
    disabled,
    type = 'button',
    ...rest
  },
  ref,
) {
  return (
    <button
      ref={ref}
      type={type}
      className={`btn btn-${variant} btn-${size} ${className}`}
      disabled={disabled || busy}
      aria-busy={busy || undefined}
      {...rest}
    >
      {busy ? <Spinner size={14} /> : icon ? <Icon name={icon} size={size === 'lg' ? 18 : 16} /> : null}
      {children ? <span>{children}</span> : null}
      {iconAfter && !busy ? <Icon name={iconAfter} size={size === 'lg' ? 18 : 16} /> : null}
    </button>
  );
});

/** The same look as Button, for a link. */
export function ButtonLink({ variant = 'secondary', size = 'md', icon, iconAfter, children, className = '', ...rest }) {
  return (
    <a className={`btn btn-${variant} btn-${size} ${className}`} {...rest}>
      {icon ? <Icon name={icon} size={size === 'lg' ? 18 : 16} /> : null}
      <span>{children}</span>
      {iconAfter ? <Icon name={iconAfter} size={size === 'lg' ? 18 : 16} /> : null}
    </a>
  );
}

export function Badge({ tone = 'neutral', children, pulse = false }) {
  return (
    <span className={`badge badge-${tone}`}>
      <span className={`badge-dot${pulse ? ' pulse' : ''}`} aria-hidden="true" />
      {children}
    </span>
  );
}

/** A placeholder in the shape of what is loading. */
export function Skeleton({ width = '100%', height = 14, radius, className = '' }) {
  return <span className={`skeleton ${className}`} style={{ width, height, borderRadius: radius }} aria-hidden="true" />;
}

/**
 * An error, said in place. `error` is an ApiError or a sentence; `onRetry`
 * adds Try again.
 */
export function ErrorNote({ error, onRetry, retryLabel = 'Try again', title, compact = false }) {
  if (!error) return null;
  const message = typeof error === 'string' ? error : error.message;
  const wait = typeof error === 'object' && error?.retryAfter ? ` Try again in ${waitWords(error.retryAfter)}.` : '';
  return (
    <div className={`note note-err${compact ? ' note-compact' : ''}`} role="alert">
      <Icon name="alert" size={16} className="note-icon" />
      <div className="note-body">
        {title ? <strong className="note-title">{title}</strong> : null}
        <span>
          {message}
          {wait}
        </span>
      </div>
      {onRetry ? (
        <Button variant="ghost" size="sm" onClick={onRetry} className="note-action">
          {retryLabel}
        </Button>
      ) : null}
    </div>
  );
}

export function Card({ as: Tag = 'section', className = '', children, ...rest }) {
  return (
    <Tag className={`card ${className}`} {...rest}>
      {children}
    </Tag>
  );
}
