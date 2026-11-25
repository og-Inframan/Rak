import { useEffect, useId, useRef } from 'react';
import { createPortal } from 'react-dom';
import Icon from './Icon.jsx';

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), textarea:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])';

/** Keys that type into a field, where the arrow keys move the caret, not the dialog. */
function typesText(el) {
  return el?.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el?.tagName);
}

/**
 * Previous and next, for a dialog that shows one of several things larger:
 * `nav` is { position: "Design 2 of 3", previous: "Previous design",
 * next: "Next design", onPrevious, onNext }. It goes round, so a button never
 * turns off under the person's finger (or their focus).
 */
function DialogNav({ nav }) {
  return (
    <div className="dialog-nav">
      <button type="button" className="pager-btn" aria-label={nav.previous} onClick={nav.onPrevious}>
        <Icon name="arrowLeft" size={18} />
      </button>
      <span className="dialog-nav-position" aria-live="polite">
        {nav.position}
      </span>
      <button type="button" className="pager-btn" aria-label={nav.next} onClick={nav.onNext}>
        <Icon name="arrowRight" size={18} />
      </button>
    </div>
  );
}

/**
 * A modal dialog: focus moves into it and stays there, Escape and the backdrop
 * close it (unless it is busy), and focus goes back where it was. With `nav`,
 * it shows one of several things and moves between them: its buttons, and the
 * left and right arrow keys.
 */
export default function Dialog({ open, title, description, onClose, busy = false, children, footer, initialFocus, className = '', nav }) {
  const titleId = useId();
  const descId = useId();
  const panel = useRef(null);
  const returnTo = useRef(null);

  // Opening is what moves focus, so this runs as the dialog opens and closes,
  // not at every render.
  useEffect(() => {
    if (!open) return undefined;
    returnTo.current = document.activeElement;
    const el = panel.current;
    const first = initialFocus?.current || el?.querySelector(FOCUSABLE) || el;
    first?.focus();
    const { overflow } = document.body.style;
    document.body.style.overflow = 'hidden';
    return () => {
      document.body.style.overflow = overflow;
      const back = returnTo.current;
      if (back && typeof back.focus === 'function') back.focus();
    };
  }, [open]);

  if (!open) return null;

  const onKeyDown = (e) => {
    if (e.key === 'Escape') {
      e.stopPropagation();
      if (!busy) onClose?.();
      return;
    }
    if (nav && !busy && (e.key === 'ArrowLeft' || e.key === 'ArrowRight') && !typesText(e.target)) {
      e.preventDefault();
      if (e.key === 'ArrowLeft') nav.onPrevious();
      else nav.onNext();
      return;
    }
    if (e.key !== 'Tab') return;
    const nodes = Array.from(panel.current?.querySelectorAll(FOCUSABLE) ?? []);
    if (nodes.length === 0) {
      e.preventDefault();
      return;
    }
    const first = nodes[0];
    const last = nodes[nodes.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  };

  return createPortal(
    <div
      className="dialog-backdrop"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busy) onClose?.();
      }}
    >
      <div
        ref={panel}
        className={`dialog ${className}`.trim()}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={description ? descId : undefined}
        tabIndex={-1}
        onKeyDown={onKeyDown}
      >
        <h2 id={titleId} className="dialog-title">
          {title}
        </h2>
        {description ? (
          <p id={descId} className="dialog-description">
            {description}
          </p>
        ) : null}
        {nav ? <DialogNav nav={nav} /> : null}
        {children}
        {footer ? <div className="dialog-footer">{footer}</div> : null}
      </div>
    </div>,
    document.body,
  );
}
