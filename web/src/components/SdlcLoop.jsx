import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { LOOP } from '../lib/loop.js';
import Icon from './Icon.jsx';
import '../styles/sdlc-loop.css';

/**
 * An ellipse's shape in its own units: tall around a phone, wide where there
 * is room. The app (the children) sits in the middle, and the loop's stages
 * sit on the ellipse, the first at the top, clockwise.
 */
export const SHAPES = {
  // Tall, its side stages in pairs at the middle of each side, so the app and
  // what the builder is doing have the top and bottom of the middle to
  // themselves.
  vertical: { w: 100, h: 150, rx: 45, ry: 69, angles: [0, 72, 106, 180, 254, 288] },
  horizontal: { w: 160, h: 100, rx: 72, ry: 42 },
};

/** A point of the ellipse at angle t (radians, 0 at the top, clockwise). */
function pointAt(shape, t) {
  return { x: shape.w / 2 + shape.rx * Math.sin(t), y: shape.h / 2 - shape.ry * Math.cos(t) };
}

/**
 * Where each of n stages sits, and how far round the ellipse it is (0 at the
 * top, 1 all the way round), measured along the line so the arc drawn to a
 * stage ends on it. A shape's own angles (degrees from the top, clockwise)
 * place its stages; else they are spaced evenly round it.
 */
export function loopGeometry(shape, n) {
  const angleOf = (k) => (shape.angles?.length === n ? (shape.angles[k] / 360) * 2 * Math.PI : (k / n) * 2 * Math.PI);
  const samples = 720;
  const lengths = [0];
  let prev = pointAt(shape, 0);
  for (let i = 1; i <= samples; i++) {
    const p = pointAt(shape, (i / samples) * 2 * Math.PI);
    lengths.push(lengths[i - 1] + Math.hypot(p.x - prev.x, p.y - prev.y));
    prev = p;
  }
  const total = lengths[samples];
  return Array.from({ length: n }, (_, k) => {
    const t = angleOf(k);
    const i = Math.round((t / (2 * Math.PI)) * samples);
    return { ...pointAt(shape, t), along: lengths[i] / total };
  });
}

/** The ellipse as a path from its top, clockwise, so its length starts there. */
function ellipsePath({ w, h, rx, ry }) {
  const top = h / 2 - ry;
  const bottom = h / 2 + ry;
  return `M ${w / 2} ${top} A ${rx} ${ry} 0 1 1 ${w / 2} ${bottom} A ${rx} ${ry} 0 1 1 ${w / 2} ${top}`;
}

/** Room (px) kept under a loop fitted to the screen: its last stage's half, and a margin. */
export const FIT_BELOW = 22;

/**
 * For a loop fitted to the screen: how far down the page it starts, and the
 * room it keeps under it, so its CSS can make it no taller than the rest of
 * the screen (--loop-above). Read again whenever what is above it may have
 * moved it, and as the window changes size.
 */
function useAbove(box, on) {
  const [above, setAbove] = useState(0);
  useLayoutEffect(() => {
    if (!on || !box.current) return;
    const top = Math.round(box.current.getBoundingClientRect().top + window.scrollY);
    const next = top + FIT_BELOW;
    if (next !== above) setAbove(next);
  });
  useEffect(() => {
    if (!on) return undefined;
    const again = () => {
      if (!box.current) return;
      setAbove(Math.round(box.current.getBoundingClientRect().top + window.scrollY) + FIT_BELOW);
    };
    window.addEventListener('resize', again);
    return () => window.removeEventListener('resize', again);
  }, [box, on]);
  return on ? above : 0;
}

/** The room (px) from which an `auto` loop is drawn wide. */
export const WIDE_FROM = 560;

const STATE_WORDS = { done: 'done', active: 'now', failed: 'stopped', upcoming: 'next' };

/**
 * The loop RAK builds in, as a neon tube around what it builds: its stages
 * on the tube, the ones done lit and joined, the one being done pulsing, and
 * a spark running round it all the while. `orientation` is vertical (tall,
 * around a phone), horizontal, or auto: horizontal where the loop has room
 * for it. The width it has is given to what it holds as --loop-w (unitless
 * pixels), so a phone in the middle can be sized to it; `auto` reads the
 * width of the room it is in. `fitScreen` keeps it within the screen: its
 * CSS reads --loop-above, how far down the page it starts.
 */
export default function SdlcLoop({
  states,
  orientation = 'vertical',
  label = 'How RAK builds each step',
  fitScreen = false,
  className = '',
  children,
}) {
  const box = useRef(null);
  const [width, setWidth] = useState(0);
  const [room, setRoom] = useState(0);
  const above = useAbove(box, fitScreen);
  const id = useId().replace(/[^a-zA-Z0-9_-]/g, '');

  // Its own width sizes what it holds; the room it sits in (its parent's
  // width) chooses its shape, since a tall loop is never wider than 340 px.
  useEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === 'undefined') return undefined;
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const w = Math.round(entry.contentRect.width);
        if (entry.target === el) setWidth(w);
        else setRoom(w);
      }
    });
    ro.observe(el);
    if (el.parentElement) ro.observe(el.parentElement);
    return () => ro.disconnect();
  }, []);

  const wide = orientation === 'horizontal' || (orientation === 'auto' && room >= WIDE_FROM);
  const shape = wide ? SHAPES.horizontal : SHAPES.vertical;
  const nodes = loopGeometry(shape, LOOP.length);
  const d = ellipsePath(shape);
  const at = states.findIndex((s) => s === 'active' || s === 'failed');
  const allDone = states.every((s) => s === 'done');
  const failed = states.includes('failed');
  // The lit arc runs from the top to the stage being done, or all the way round.
  const lit = allDone ? 1 : at >= 0 ? nodes[at].along : Math.max(0, ...nodes.filter((_, i) => states[i] === 'done').map((n) => n.along));
  const dash = `${lit * 1000} 1000`;
  const glow = `sdlc-glow-${id}`;
  const haze = `sdlc-haze-${id}`;

  return (
    <div
      ref={box}
      className={`sdlc-loop ${wide ? 'is-wide' : 'is-tall'}${failed ? ' is-failed' : ''}${className ? ` ${className}` : ''}`}
      style={{ ...(width ? { '--loop-w': width } : null), ...(above ? { '--loop-above': `${above}px` } : null) }}
    >
      <svg className="sdlc-track" viewBox={`0 0 ${shape.w} ${shape.h}`} aria-hidden="true" focusable="false">
        <defs>
          {/* A neon tube's glow: the line blurred under itself. */}
          <filter id={glow} x="-20%" y="-20%" width="140%" height="140%">
            <feGaussianBlur in="SourceGraphic" stdDeviation="0.9" result="blur" />
            <feMerge>
              <feMergeNode in="blur" />
              <feMergeNode in="blur" />
              <feMergeNode in="SourceGraphic" />
            </feMerge>
          </filter>
          <filter id={haze} x="-30%" y="-30%" width="160%" height="160%">
            <feGaussianBlur in="SourceGraphic" stdDeviation="2.6" />
          </filter>
        </defs>
        {/* The tube, unlit: a faint glass line all the way round. */}
        <path className="sdlc-tube" d={d} pathLength="1000" />
        <path className="sdlc-tube-core" d={d} pathLength="1000" />
        {/* What this step has been through, lit: a haze, the tube, its hot core. */}
        <path className="sdlc-haze" d={d} pathLength="1000" strokeDasharray={dash} filter={`url(#${haze})`} />
        <path className="sdlc-lit" d={d} pathLength="1000" strokeDasharray={dash} filter={`url(#${glow})`} />
        <path className="sdlc-core" d={d} pathLength="1000" strokeDasharray={dash} />
        {/* A spark running round the loop, its tail behind it. */}
        <path className="sdlc-spark-tail" d={d} pathLength="1000" filter={`url(#${glow})`} />
        <path className="sdlc-spark" d={d} pathLength="1000" filter={`url(#${glow})`} />
      </svg>

      <ol className="sdlc-stages" aria-label={label}>
        {LOOP.map((stage, i) => (
          <li
            key={stage.key}
            className={`sdlc-stage is-${states[i]}`}
            style={{ left: `${(nodes[i].x / shape.w) * 100}%`, top: `${(nodes[i].y / shape.h) * 100}%` }}
            aria-current={states[i] === 'active' ? 'step' : undefined}
          >
            <span className="sdlc-dot" aria-hidden="true">
              {states[i] === 'done' ? <Icon name="check" size={10} /> : states[i] === 'failed' ? <Icon name="x" size={10} /> : null}
            </span>
            <span className="sdlc-name">{stage.label}</span>
            <span className="visually-hidden">
              : {stage.words}, {STATE_WORDS[states[i]]}
            </span>
          </li>
        ))}
      </ol>

      {children ? <div className="sdlc-center">{children}</div> : null}
    </div>
  );
}
