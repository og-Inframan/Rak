import { useId, useLayoutEffect, useRef, useState } from 'react';

// A string of warm bulbs, strung between poles across whatever width it is
// given: one swag on a phone, more across a wide screen. The bulbs are worked
// out from the measured width, so they keep their size and spacing at every
// width instead of being stretched.

const POLE_Y = 8;
const SPACING = 42;

/** A number from 0 to 1 that is the same for a bulb every time it is drawn. */
function steady(i, salt = 0) {
  const x = Math.sin((i + 1) * 12.9898 + salt * 78.233) * 43758.5453;
  return x - Math.floor(x);
}

/** The wire's swags and the bulbs along them, for a width. */
export function stringOf(width, { sag = 1, salt = 0 } = {}) {
  const w = Math.max(240, width);
  const swags = Math.max(1, Math.round(w / 640));
  const span = (w + 24) / swags;
  const depth = Math.min(52, 18 + span * 0.06) * sag;
  const parts = [];
  const bulbs = [];
  for (let s = 0; s < swags; s++) {
    const x0 = -12 + s * span;
    const x1 = x0 + span;
    // Each pole a little higher or lower, as a string hung by hand is.
    const y0 = POLE_Y + (s === 0 ? 0 : steady(s, salt + 3) * 10);
    const y1 = POLE_Y + steady(s + 1, salt + 3) * 10;
    const cx = (x0 + x1) / 2;
    // A quadratic's lowest point is half its control's height plus a quarter of each end's.
    const cy = (y0 + y1) / 2 + depth * 2;
    parts.push(`${s === 0 ? `M ${x0.toFixed(1)} ${y0.toFixed(1)} ` : ''}Q ${cx.toFixed(1)} ${cy.toFixed(1)} ${x1.toFixed(1)} ${y1.toFixed(1)}`);
    const count = Math.max(3, Math.round(span / SPACING));
    for (let k = 0; k < count; k++) {
      const t = (k + 0.5) / count;
      const x = (1 - t) ** 2 * x0 + 2 * (1 - t) * t * cx + t ** 2 * x1;
      const y = (1 - t) ** 2 * y0 + 2 * (1 - t) * t * cy + t ** 2 * y1;
      if (x < 6 || x > w - 6) continue;
      bulbs.push({ x, y });
    }
  }
  const height = Math.ceil(Math.max(...bulbs.map((b) => b.y), POLE_Y + depth) + 22);
  return { width: w, height, path: parts.join(' '), bulbs };
}

/**
 * The garland. Its bulbs come on one after another as it first shows, then
 * twinkle, slowly, each in its own time; with reduced motion they are simply
 * on. It is decoration: a screen reader is not told of it.
 */
export default function Lights({ className = '', sag = 1, salt = 0 }) {
  const box = useRef(null);
  const [width, setWidth] = useState(390);
  const gid = `bulb-halo-${useId().replace(/[^a-zA-Z0-9_-]/g, '')}`;

  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return undefined;
    const measure = () => {
      if (el.clientWidth > 0) setWidth(el.clientWidth);
    };
    measure();
    if (typeof ResizeObserver === 'undefined') return undefined;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const { height, path, bulbs } = stringOf(width, { sag, salt });

  return (
    <div ref={box} className={`lights ${className}`.trim()} aria-hidden="true">
      <svg width="100%" height={height} viewBox={`0 0 ${width} ${height}`} focusable="false">
        <defs>
          <radialGradient id={gid}>
            <stop className="bulb-stop" offset="0" stopOpacity="0.62" />
            <stop className="bulb-stop" offset="0.45" stopOpacity="0.2" />
            <stop className="bulb-stop" offset="1" stopOpacity="0" />
          </radialGradient>
        </defs>
        <path className="lights-wire" d={path} />
        {bulbs.map((b, i) => (
          <g
            key={i}
            className={`bulb${i % 3 === 1 ? ' is-pale' : ''}`}
            transform={`translate(${b.x.toFixed(1)} ${(b.y + 1).toFixed(1)})`}
            style={{
              '--on': `${(120 + i * 70).toFixed(0)}ms`,
              '--tw': `${(3.6 + steady(i, salt) * 2.8).toFixed(2)}s`,
              '--td': `${(steady(i, salt + 1) * 3).toFixed(2)}s`,
            }}
          >
            <circle className="bulb-halo" cy="7" r="15" fill={`url(#${gid})`} />
            <rect className="bulb-cap" x="-2.2" y="-0.5" width="4.4" height="3.4" rx="0.9" />
            <circle className="bulb-glass" cy="7" r="4.6" />
            <circle className="bulb-shine" cx="-1.5" cy="5.4" r="1.2" />
          </g>
        ))}
      </svg>
    </div>
  );
}
