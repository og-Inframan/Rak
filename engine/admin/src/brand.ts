// The app's own look, from the SchemaDoc's brand: its DESIGN's colours
// (background, surface, text, muted, primary, accent, on-primary) and fonts
// (font-heading, font-body). Where it gives none, RAK's own tokens stay
// (styles.css).

import { humanize } from './format';

type Brand = Record<string, string>;

function pick(b: Brand, ...names: string[]): string | undefined {
  for (const n of names) {
    for (const k of [n, n.replace(/-/g, '_'), `color-${n}`, `color_${n.replace(/-/g, '_')}`, `colors.${n}`]) {
      const v = b[k];
      if (typeof v === 'string' && v.trim()) return v.trim();
    }
  }
  return undefined;
}

/** "Apni dukaan" → "Apni Dukaan". */
function titleCase(s: string): string {
  return s.replace(/(^|\s)([a-z])/g, (_, a: string, b: string) => a + b.toUpperCase());
}

function hex(c: string): [number, number, number] | null {
  const m = /^#?([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(c.trim());
  if (!m) return null;
  let s = m[1];
  if (s.length === 3) s = s.split('').map((x) => x + x).join('');
  return [parseInt(s.slice(0, 2), 16), parseInt(s.slice(2, 4), 16), parseInt(s.slice(4, 6), 16)];
}

/** Relative luminance (WCAG), or null for a colour that is not #rgb. */
export function luminance(c: string): number | null {
  const rgb = hex(c);
  if (!rgb) return null;
  const [r, g, b] = rgb.map((v) => {
    const x = v / 255;
    return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

export function contrast(a: string, b: string): number | null {
  const la = luminance(a);
  const lb = luminance(b);
  if (la === null || lb === null) return null;
  const [hi, lo] = la > lb ? [la, lb] : [lb, la];
  return (hi + 0.05) / (lo + 0.05);
}

/** The text colour that reads on c. */
function inkOn(c: string): string {
  const l = luminance(c);
  return l !== null && l > 0.4 ? '#14110c' : '#ffffff';
}

function firstFamily(stack: string): string {
  return stack.split(',')[0].trim().replace(/^["']|["']$/g, '');
}

const GENERIC = /^(system-ui|ui-sans-serif|ui-serif|sans-serif|serif|monospace|-apple-system|inherit)$/i;

/** Sets the brand's tokens on the page, and answers the app's name. */
export function applyBrand(brand: Brand | undefined, app: string, doc: Document = document): string {
  const root = doc.documentElement;
  const name = (brand && (brand.name || brand.title)) || titleCase(humanize(app)) || 'Admin';
  if (!brand || !Object.keys(brand).length) {
    root.removeAttribute('data-brand');
    return name;
  }
  const set = (k: string, v: string | undefined) => {
    if (v) root.style.setProperty(k, v);
  };
  const primary = pick(brand, 'primary', 'accent');
  const bg = pick(brand, 'background', 'bg');
  const surface = pick(brand, 'surface');
  const text = pick(brand, 'text', 'ink');
  const muted = pick(brand, 'muted', 'text-2');
  const onPrimary = pick(brand, 'on-primary');

  if (bg) {
    root.setAttribute('data-brand', '');
    const dark = (luminance(bg) ?? 0) < 0.25;
    root.style.setProperty('color-scheme', dark ? 'dark' : 'light');
    set('--bg', bg);
    set('--surface', surface || `color-mix(in srgb, ${bg} 60%, ${dark ? '#ffffff' : '#ffffff'} 40%)`);
    set('--surface-2', `color-mix(in srgb, ${surface || bg} 80%, ${dark ? '#ffffff' : '#000000'} 4%)`);
    set('--surface-3', `color-mix(in srgb, ${surface || bg} 88%, ${dark ? '#ffffff' : '#000000'} 9%)`);
    set('--skeleton', `color-mix(in srgb, ${surface || bg} 85%, ${text || (dark ? '#ffffff' : '#000000')} 12%)`);
    if (text) {
      set('--text', text);
      set('--border', `color-mix(in srgb, ${text} 14%, ${bg})`);
      set('--border-strong', `color-mix(in srgb, ${text} 24%, ${bg})`);
    }
    if (muted) {
      set('--text-2', muted);
      set('--text-3', muted);
    }
    if (!dark) {
      // The day tokens for states and focus.
      const day: Record<string, string> = {
        '--ok': '#1f7a45',
        '--ok-soft': '#e4f5ea',
        '--ok-line': '#b9e2c7',
        '--err': '#b3261e',
        '--err-soft': '#fdeceb',
        '--err-line': '#f2c2bd',
        '--info': '#24508f',
        '--info-soft': '#e8f0fb',
        '--info-line': '#c3d5f0',
        '--warn': '#7a4500',
        '--warn-soft': '#fff1da',
        '--warn-line': '#f0cf95',
        '--backdrop': 'rgba(20, 16, 10, 0.42)',
        '--shadow': '0 12px 28px -18px rgba(40, 30, 10, 0.3), 0 2px 6px -3px rgba(40, 30, 10, 0.16)',
        '--rim': 'inset 0 1px 0 rgba(255, 255, 255, 0.6)',
      };
      for (const [k, v] of Object.entries(day)) set(k, v);
    }
  }
  if (primary) {
    set('--accent', primary);
    set('--accent-hover', `color-mix(in srgb, ${primary} 88%, ${bg && (luminance(bg) ?? 1) < 0.25 ? '#ffffff' : '#000000'})`);
    set('--accent-text', onPrimary || inkOn(primary));
    // Words in the brand colour must read on the page; otherwise they take the text colour.
    const readable = bg ? (contrast(primary, bg) ?? 0) >= 4.5 : true;
    set('--accent-ink', readable ? primary : text || 'currentColor');
    set('--accent-soft', `color-mix(in srgb, ${primary} 14%, ${bg || 'var(--bg)'})`);
    set('--accent-line', `color-mix(in srgb, ${primary} 40%, ${bg || 'var(--bg)'})`);
    set('--accent-soft-text', readable ? primary : text || 'var(--text)');
    set('--focus', primary);
  }
  const body = pick(brand, 'font-body', 'body-font', 'font');
  const head = pick(brand, 'font-heading', 'heading-font');
  if (body) set('--font', `${body}, var(--font-sys, system-ui), sans-serif`);
  if (head) set('--font-head', `${head}, system-ui, sans-serif`);
  loadFonts([body, head].filter(Boolean) as string[], brand['font-url'] || brand.font_url, doc);

  const meta = doc.querySelector('meta[name="theme-color"]');
  if (meta && bg) meta.setAttribute('content', bg);
  return name;
}

// A brand's fonts are Google Fonts' (the DESIGN says so), loaded once, each on
// its own and at its regular weight: a weight a family lacks fails the whole
// stylesheet.
function loadFonts(stacks: string[], url: string | undefined, doc: Document) {
  if (doc.getElementById('brand-fonts')) return;
  const hrefs = url
    ? [url]
    : [...new Set(stacks.map(firstFamily).filter((f) => f && !GENERIC.test(f)))].map(
        (f) => `https://fonts.googleapis.com/css2?family=${encodeURIComponent(f).replace(/%20/g, '+')}&display=swap`,
      );
  hrefs.forEach((h, i) => {
    const link = doc.createElement('link');
    link.id = i === 0 ? 'brand-fonts' : `brand-fonts-${i}`;
    link.rel = 'stylesheet';
    link.href = h;
    doc.head.appendChild(link);
  });
}
