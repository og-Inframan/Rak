import { useEffect, useState } from 'react';

// A QR code of an address, made in the browser: uqr (the encoder alone, a few
// kilobytes) is loaded the first time a code is drawn, so no page carries it
// until one shows a code. Dark modules on white, with the quiet zone the
// standard asks for, so a phone's camera reads it by day or by night.

/** The codes made already, by what they hold. */
const made = new Map();

/**
 * The dark modules of a code (rows of booleans) as one SVG path in a grid of
 * one unit a module: each row's runs as rectangles, so the path stays short.
 */
export function qrPath(rows) {
  const size = rows.length;
  let d = '';
  for (let y = 0; y < size; y++) {
    const row = rows[y];
    for (let x = 0; x < size; ) {
      if (!row[x]) {
        x++;
        continue;
      }
      let end = x;
      while (end < size && row[end]) end++;
      d += `M${x} ${y}h${end - x}v1h${x - end}z`;
      x = end;
    }
  }
  return { size, d };
}

/** The code of value, made once: medium error correction, four modules of quiet zone. */
export async function makeQR(value) {
  if (made.has(value)) return made.get(value);
  const { encode } = await import('uqr');
  const qr = qrPath(encode(value, { ecc: 'M', border: 4 }).data);
  made.set(value, qr);
  return qr;
}

/**
 * A QR code of `value` (an address), `size` pixels square, an image named
 * `label`. A placeholder of its size while the encoder loads.
 */
export default function QRCode({ value, size = 160, label, className = '' }) {
  const [qr, setQR] = useState(() => made.get(value) ?? null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let live = true;
    setFailed(false);
    setQR(made.get(value) ?? null);
    if (value) {
      makeQR(value)
        .then((next) => live && setQR(next))
        .catch(() => live && setFailed(true));
    }
    return () => {
      live = false;
    };
  }, [value]);

  const style = { width: size, height: size };
  if (failed) {
    return (
      <span className={`qr qr-failed ${className}`.trim()} style={style} role="note">
        The QR code didn’t draw. Copy the link instead.
      </span>
    );
  }
  if (!qr) return <span className={`skeleton qr-loading ${className}`.trim()} style={style} aria-hidden="true" />;
  return (
    <svg
      className={`qr ${className}`.trim()}
      role="img"
      aria-label={label}
      width={size}
      height={size}
      viewBox={`0 0 ${qr.size} ${qr.size}`}
      shapeRendering="crispEdges"
    >
      <rect width={qr.size} height={qr.size} fill="#ffffff" />
      <path d={qr.d} fill="#14110c" />
    </svg>
  );
}
