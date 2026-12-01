import { forwardRef } from 'react';
import { Link } from 'react-router-dom';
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
 * Where a refusal of the plan or its credits points (docs/plans/
 * plans-and-credits.md, Web API): out of credits says Go Pro, unless the
 * customer is on Pro already; the plan's limits, RAK's own cap on Free and
 * a thing the plan doesn't have (an Android app's 402 plan) point to the
 * plans. Null for any other error.
 * @returns {{ to: string, label: string } | null}
 */
export function refusalLink(error) {
  if (!error || typeof error !== 'object') return null;
  if (error.code === 'out_of_credits') return error.data?.plan === 'pro' ? null : { to: '/account', label: 'Go Pro' };
  if (error.code === 'plan_limit' || error.code === 'rak_busy' || error.code === 'plan') return { to: '/pricing', label: 'See the plans' };
  return null;
}

/**
 * An error, said in place. `error` is an ApiError or a sentence; `onRetry`
 * adds Try again. A refusal of the plan or its credits says its own sentence
 * and where to go for more.
 */
export function ErrorNote({ error, onRetry, retryLabel = 'Try again', title, compact = false }) {
  if (!error) return null;
  const message = typeof error === 'string' ? error : error.message;
  const wait = typeof error === 'object' && error?.retryAfter ? ` Try again in ${waitWords(error.retryAfter)}.` : '';
  const go = refusalLink(error);
  return (
    <div className={`note note-err${compact ? ' note-compact' : ''}`} role="alert">
      <Icon name="alert" size={16} className="note-icon" />
      <div className="note-body">
        {title ? <strong className="note-title">{title}</strong> : null}
        <span>
          {message}
          {wait}
        </span>
        {go ? (
          <Link to={go.to} className="note-link">
            {go.label}
            <Icon name="arrowRight" size={14} />
          </Link>
        ) : null}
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
