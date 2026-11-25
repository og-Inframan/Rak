// A palette's colours, drawn. The colours are the planner's, checked by the api
// (#rrggbb); they are checked again here before they reach a style.

const HEX = /^#[0-9a-f]{6}$/i;

/** A colour safe to put in a style, or null. */
export function safeColor(value) {
  return typeof value === 'string' && HEX.test(value) ? value : null;
}

/** The six colours, in the order a palette is read. */
export const COLOR_ROLES = [
  ['background', 'Background'],
  ['surface', 'Surface'],
  ['text', 'Text'],
  ['muted', 'Muted text'],
  ['primary', 'Primary'],
  ['accent', 'Accent'],
];

/** A font named by the planner, with RAK's own as the fallback. */
export function fontStack(name, generic = 'var(--font)') {
  if (typeof name !== 'string' || !name.trim() || /["\\;{}]/.test(name)) return undefined;
  return `"${name.trim()}", ${generic}`;
}

/**
 * The six colours as a strip. With a `label` it is a list a screen reader
 * reads, each colour by its role and value; without one it is decoration
 * (inside a button that names the palette). `small` is the reply's and the
 * plan's.
 */
export function PaletteStrip({ colors, small = false, label }) {
  const listed = Boolean(label);
  return (
    <span
      className={`palette-strip${small ? ' is-small' : ''}`}
      role={listed ? 'list' : undefined}
      aria-label={label}
      aria-hidden={listed ? undefined : 'true'}
    >
      {COLOR_ROLES.map(([role, words]) => {
        const color = safeColor(colors?.[role]);
        return (
          <span
            key={role}
            role={listed ? 'listitem' : undefined}
            className={`palette-chip${color ? '' : ' is-missing'}`}
            style={color ? { background: color } : undefined}
            title={`${words} ${color ?? ''}`.trim()}
          >
            {listed ? (
              <span className="visually-hidden">
                {words} {color ?? 'not given'}
              </span>
            ) : null}
          </span>
        );
      })}
    </span>
  );
}
