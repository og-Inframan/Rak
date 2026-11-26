import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { designURL } from '../../../api/rak.js';
import Dialog from '../../../components/Dialog.jsx';
import Icon from '../../../components/Icon.jsx';
import { Badge, Button, ButtonLink, ErrorNote } from '../../../components/ui.jsx';
import { PaletteStrip, safeColor } from './palette.jsx';

/** The sizes a design is drawn at: a phone's screen, and a computer's. */
export const PHONE = { width: 390, height: 844 };
export const DESKTOP = { width: 1280, height: 800 };

/**
 * A design's page in an iframe. The api serves it sandboxed (its own CSP),
 * and the frame is sandboxed too: no script, no same origin, no forms.
 */
function DesignFrame({ src, title, className = '', style, tabIndex }) {
  return (
    <iframe
      className={className}
      src={src}
      title={title}
      sandbox=""
      loading="lazy"
      referrerPolicy="same-origin"
      style={style}
      tabIndex={tabIndex}
    />
  );
}

/** How wide an element is, as it changes. */
function useWidth(ref) {
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return undefined;
    setWidth(el.clientWidth);
    if (typeof ResizeObserver === 'undefined') return undefined;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, [ref]);
  return width;
}

/** The design at a computer's width, shrunk to fit the dialog. */
function DesktopView({ src, title }) {
  const box = useRef(null);
  const width = useWidth(box);
  const scale = width > 0 ? Math.min(1, width / DESKTOP.width) : 1;
  return (
    <div ref={box} className="viewer-desktop" style={{ height: Math.round(DESKTOP.height * scale) }}>
      <DesignFrame
        src={src}
        title={title}
        className="viewer-frame"
        style={{ width: DESKTOP.width, height: DESKTOP.height, transform: `scale(${scale})` }}
      />
    </div>
  );
}

/**
 * A design, larger: at a phone's width, or a computer's. Build with this
 * design is here too, where it can be built, with `note` beside it (what the
 * plan says of building: its gallery). With `designs`, the ones drawn
 * beside it, Previous and Next move through them without closing it, at the
 * width chosen; `onMove` is told the design to show.
 */
export function DesignViewer({ projectId, item, designs = [], onMove, open, onClose, canBuild, busy, error, onBuild, note = null }) {
  const [width, setWidth] = useState('phone');
  const groupId = useId();
  useEffect(() => {
    if (open) setWidth('phone');
  }, [open]);
  if (!item) return null;
  const card = item.data ?? {};
  const name = card.name || 'Design';
  const src = designURL(projectId, item.id);
  const at = designs.findIndex((d) => d.id === item.id);
  const nav =
    at >= 0 && designs.length > 1 && onMove
      ? {
          position: `Design ${at + 1} of ${designs.length}`,
          previous: 'Previous design',
          next: 'Next design',
          onPrevious: () => onMove(designs[(at - 1 + designs.length) % designs.length]),
          onNext: () => onMove(designs[(at + 1) % designs.length]),
        }
      : undefined;

  return (
    <Dialog
      open={open}
      onClose={onClose}
      busy={busy}
      className="dialog-wide"
      title={name}
      description={card.idea}
      nav={nav}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            Close
          </Button>
          {canBuild ? (
            <Button variant="primary" icon="rocket" onClick={onBuild} busy={busy}>
              Build with this design
            </Button>
          ) : null}
        </>
      }
    >
      <div className="viewer-widths" role="group" aria-labelledby={groupId}>
        <span id={groupId} className="visually-hidden">
          Show it at
        </span>
        <button type="button" className="seg" aria-pressed={width === 'phone'} onClick={() => setWidth('phone')}>
          Phone
        </button>
        <button type="button" className="seg" aria-pressed={width === 'desktop'} onClick={() => setWidth('desktop')}>
          Computer
        </button>
      </div>
      <div className="viewer-stage">
        {width === 'phone' ? (
          <div className="viewer-phone">
            <DesignFrame src={src} title={`${name}, at a phone's width`} className="viewer-frame" />
          </div>
        ) : (
          <DesktopView src={src} title={`${name}, at a computer's width`} />
        )}
      </div>
      {canBuild && note ? <p className="locked-note viewer-note">{note}</p> : null}
      <ErrorNote error={error} compact />
    </Dialog>
  );
}

/**
 * One design of the home screen (a DesignCard): a phone-sized preview of its
 * page, its name and idea, View larger, and Build with this design. A design
 * made before the newest palette choice is shown as earlier; the one built
 * with as the customer's.
 */
export function DesignCard({ projectId, item, state, canBuild, busy, disabled, error, onBuild, onView }) {
  const card = item.data ?? {};
  const name = card.name || 'Design';
  const titleId = useId();
  return (
    <li className={`dcard is-${state}`} aria-labelledby={titleId}>
      <div className="dcard-phone">
        <DesignFrame
          className="dcard-frame"
          src={designURL(projectId, item.id)}
          title={`${name}: a preview of the home screen`}
          tabIndex={-1}
        />
      </div>
      <div className="dcard-words">
        <div className="dcard-name-row">
          <h3 id={titleId} className="dcard-name">
            {name}
          </h3>
          {state === 'chosen' ? <Badge tone="ok">Your design</Badge> : null}
          {state === 'earlier' ? <Badge>Earlier</Badge> : null}
        </div>
        {card.idea ? <p className="dcard-idea">{card.idea}</p> : null}
        {card.palette?.colors ? <PaletteStrip colors={card.palette.colors} small /> : null}
      </div>
      <div className="dcard-actions">
        <Button variant="secondary" size="sm" onClick={onView} aria-describedby={titleId}>
          View larger
        </Button>
        {canBuild ? (
          <Button
            variant="primary"
            size="sm"
            icon="rocket"
            onClick={onBuild}
            busy={busy}
            disabled={disabled}
            aria-describedby={titleId}
          >
            Build with this design
          </Button>
        ) : null}
      </div>
      <ErrorNote error={error} compact />
    </li>
  );
}

/**
 * A design the customer can't have on their plan, shown where it would be:
 * a phone in the palette's colours under a lock, and a Go Pro button to buy
 * it. Free draws one design; these two placeholders stand for the two more
 * Pro would draw in the same palette.
 */
export function LockedDesignCard({ palette = null }) {
  const colors = palette?.colors ?? {};
  const background = safeColor(colors.background);
  const text = safeColor(colors.text);
  const titleId = useId();
  return (
    <li className="dcard dcard-locked" aria-labelledby={titleId}>
      <div className="dcard-phone dcard-phone-locked" style={background ? { background } : undefined}>
        <span className="dcard-lock" style={text ? { color: text } : undefined}>
          <Icon name="lock" size={22} />
          <span>Locked</span>
        </span>
      </div>
      <div className="dcard-words">
        <div className="dcard-name-row">
          <h3 id={titleId} className="dcard-name">
            Pro design
          </h3>
          <Badge tone="accent">Pro</Badge>
        </div>
        <p className="dcard-idea">Another way your home screen could look.</p>
        <PaletteStrip colors={colors} small />
      </div>
      <div className="dcard-actions">
        <ButtonLink variant="secondary" size="sm" href="/pricing" aria-describedby={titleId}>
          Go Pro
        </ButtonLink>
      </div>
    </li>
  );
}

/** The designs the planner drew in one go, side by side (a scroll row on a phone). */
export function DesignRow({ children, label = 'Designs for your home screen' }) {
  return (
    <div className="drow">
      <ul className="drow-list" aria-label={label}>
        {children}
      </ul>
    </div>
  );
}
