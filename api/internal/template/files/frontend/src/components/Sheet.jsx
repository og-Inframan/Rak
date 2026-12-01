import { useEffect, useId, useRef } from 'react';
import { createPortal } from 'react-dom';
import { useWords } from '../i18n/language.jsx';
import Icon from './Icon.jsx';

// A bottom sheet: a panel that slides up from the bottom of a phone's screen
// over the page (a dialog in the middle of a computer's), for a choice, a
// short form or a confirmation. It is drawn in document.body (a portal),
// never inside the page: a page's transition or any transformed parent would
// otherwise hold it under the header and the tab bar.
//
//   const [open, setOpen] = useState(false);
//   <Sheet open={open} onClose={() => setOpen(false)} title={t('cart.title')}>
//     …
//     <div className="sheet__actions">
//       <button className="button" type="button" onClick={…}>{t('cart.checkout')}</button>
//     </div>
//   </Sheet>
//
// Escape, the backdrop and the close button call onClose; the page behind
// does not scroll while it is open; focus goes into it, stays there, and
// goes back to what opened it when it closes.

let openSheets = 0;

function lockScroll() {
  openSheets += 1;
  if (openSheets === 1) document.body.classList.add('is-locked');
}

function unlockScroll() {
  openSheets = Math.max(0, openSheets - 1);
  if (openSheets === 0) document.body.classList.remove('is-locked');
}

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

export function Portal({ children }) {
  if (typeof document === 'undefined') return null;
  return createPortal(children, document.body);
}

export default function Sheet({ open: isOpen, onClose, title, children, className = '' }) {
  const t = useWords();
  const id = useId();
  const panel = useRef(null);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;

  useEffect(() => {
    if (!isOpen) return undefined;
    const opener = document.activeElement;
    lockScroll();
    const node = panel.current;
    const first = node?.querySelector('[data-autofocus]') || node;
    first?.focus({ preventScroll: true });

    function onKey(e) {
      if (e.key === 'Escape') {
        e.stopPropagation();
        closeRef.current?.();
        return;
      }
      if (e.key !== 'Tab' || !node) return;
      const items = [...node.querySelectorAll(FOCUSABLE)];
      if (items.length === 0) {
        e.preventDefault();
        return;
      }
      const firstItem = items[0];
      const lastItem = items[items.length - 1];
      if (e.shiftKey && (document.activeElement === firstItem || document.activeElement === node)) {
        e.preventDefault();
        lastItem.focus();
      } else if (!e.shiftKey && document.activeElement === lastItem) {
        e.preventDefault();
        firstItem.focus();
      }
    }
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('keydown', onKey);
      unlockScroll();
      if (opener && typeof opener.focus === 'function') opener.focus({ preventScroll: true });
    };
  }, [isOpen]);

  if (!isOpen) return null;
  return (
    <Portal>
      <div className="sheet-layer">
        <div className="sheet-backdrop" onClick={() => onClose?.()} aria-hidden="true" />
        <div
          ref={panel}
          className={`sheet ${className}`.trim()}
          role="dialog"
          aria-modal="true"
          aria-labelledby={title ? `${id}-title` : undefined}
          tabIndex={-1}
        >
          <div className="sheet__grip" aria-hidden="true" />
          <div className="sheet__head">
            {title ? (
              <h2 id={`${id}-title`} className="sheet__title">
                {title}
              </h2>
            ) : (
              <span />
            )}
            <button type="button" className="icon-button" onClick={() => onClose?.()}>
              <Icon name="close" label={t('shell.close')} />
            </button>
          </div>
          <div className="sheet__body">{children}</div>
        </div>
      </div>
    </Portal>
  );
}
