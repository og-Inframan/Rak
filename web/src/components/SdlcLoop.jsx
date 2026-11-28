import { useEffect, useRef, useState } from 'react';
import { LOOP } from '../lib/loop.js';
import Icon from './Icon.jsx';
import '../styles/sdlc-loop.css';

/**
 * An ellipse's shape in its own units: tall around a phone, wide where there
 * is room. The app (the children) sits in the middle, and the loop's stages
 * sit on the ellipse, the first at the top, clockwise.
 */
const SHAPES = {
  vertical: { w: 100, h: 155, rx: 44, ry: 71 },
  horizontal: { w: 160, h: 100, rx: 72, ry: 42 },
};

/** A point of the ellipse at angle t (radians, 0 at the top, clockwise). */
function pointAt(shape, t) {
  return { x: shape.w / 2 + shape.rx * Math.sin(t), y: shape.h / 2 - shape.ry * Math.cos(t) };
}

/**
 * Where each of n stages sits, and how far round the ellipse it is (0 at the
 * top, 1 all the way round), measured along the line so the arc drawn to a
 * stage ends on it.
 */
export function loopGeometry(shape, n) {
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
    const i = Math.round((k / n) * samples);
    return { ...pointAt(shape, (k / n) * 2 * Math.PI), along: lengths[i] / total };
  });
}

/** The ellipse as a path from its top, clockwise, so its length starts there. */
function ellipsePath({ w, h, rx, ry }) {
  const top = h / 2 - ry;
  const bottom = h / 2 + ry;
  return `M ${w / 2} ${top} A ${rx} ${ry} 0 1 1 ${w / 2} ${bottom} A ${rx} ${ry} 0 1 1 ${w / 2} ${top}`;
}

/** The room (px) from which an `auto` loop is drawn wide. */
export const WIDE_FROM = 560;

const STATE_WORDS = { done: 'done', active: 'now', failed: 'stopped', upcoming: 'next' };

/**
 * The loop RAK builds in, as an ellipse around what it builds: its stages
 * on the line, the ones done lit and joined, the one being done pulsing,
 * and the line itself running round. `orientation` is vertical (tall, around
 * a phone), horizontal, or auto: horizontal where the loop has room for it.
 * The width it has is given to what it holds as --loop-w (unitless pixels),
 * so a phone in the middle can be sized to it; `auto` reads the width of the
 * room it is in.
 */
export default function SdlcLoop({ states, orientation = 'vertical', label = 'How RAK builds each step', className = '', children }) {
  const box = useRef(null);
  const [width, setWidth] = useState(0);
  const [room, setRoom] = useState(0);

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
  // The lit arc runs from the top to the stage being done, or all the way round.
  const lit = allDone ? 1 : at >= 0 ? nodes[at].along : Math.max(0, ...nodes.filter((_, i) => states[i] === 'done').map((n) => n.along));

  return (
    <div
      ref={box}
      className={`sdlc-loop ${wide ? 'is-wide' : 'is-tall'}${className ? ` ${className}` : ''}`}
      style={width ? { '--loop-w': width } : undefined}
    >
      <svg className="sdlc-track" viewBox={`0 0 ${shape.w} ${shape.h}`} aria-hidden="true" focusable="false">
        <path className="sdlc-line" d={d} pathLength="1000" />
        <path className="sdlc-flow" d={d} pathLength="1000" />
        <path className="sdlc-lit" d={d} pathLength="1000" strokeDasharray={`${lit * 1000} 1000`} />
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
