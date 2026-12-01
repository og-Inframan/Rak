// Each app's icons, made from its logo. RAK keeps this file; run it through
// .rak/icons.sh, which gives it Node and the renderer:
//
//   sh .rak/icons.sh          # checks every logo, then writes every app's icons
//   sh .rak/icons.sh check    # says whether the icons are those the logos make, writing nothing
//
// The app's logos are frontend/logos/<app>.svg: main.svg for the main app,
// and one for each app frontend/src/rak/apps.json lists (partner.svg…). Each
// is a square: its whole square filled with the app's own colour, its mark
// drawn on it inside the middle 60%, shapes alone (no text, no picture),
// as .rak/guide.md's Icons says. For each app this writes, under
// frontend/public/icons/<app>/: logo.svg (the logo as drawn: the browser
// tab's icon), icon-192.png and icon-512.png (rounded), maskable-192.png and
// maskable-512.png (the logo in the safe zone of a square of its colour, for
// Android's round and squircle masks), apple-touch-icon.png (180 px,
// opaque, as iPhones want it) and manifest.webmanifest (the app's name, its
// colour and those icons). The main app's are also the site's own
// /favicon.svg, /apple-touch-icon.png and /manifest.webmanifest, and
// frontend/src/rak/icons.json says each app's name, colour and logo, for the
// splash (src/rak/Splash.jsx). The app's server serves each app's own at its
// own address.
//
// Before it writes anything it refuses a logo that is not one (broken, not
// square, with text, a picture or a link, see-through, not filled to its
// edges), one that draws nothing on its colour, a mark that reaches the
// edge, and two apps of one colour (so two icons never look the same).
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { deflateSync } from 'node:zlib';

const W = process.env.RAK_ICONS_WORKSPACE || path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const LOGOS = 'frontend/logos';
const PUBLIC = 'frontend/public';
const ICONS_JSON = 'frontend/src/rak/icons.json';
const APPS_JSON = 'frontend/src/rak/apps.json';
const APP_JS = 'frontend/src/app.js';

// The main app's key: its files are icons/main/, as ?app=main names it.
export const MAIN = 'main';
// The most a logo may be, in bytes: a browser tab loads it with every page.
export const MAX_LOGO = 32 * 1024;
// A logo's mark stays inside the middle 80% of its square at most (the
// middle 60% is asked for): Android cuts the edges off.
const EDGE = 0.1;
// The rounded icons' corner, as a share of their side (an iPhone's).
const RADIUS = 0.2237;
// The maskable icons: the logo at 80% of their side, inside the safe zone.
const MASKABLE = 0.8;

const SVG_NS = 'http://www.w3.org/2000/svg';
// The elements a logo is drawn with: shapes, paths, gradients and filters.
const ALLOWED = new Set(
  ('svg g defs title desc metadata style path rect circle ellipse line polyline polygon linearGradient ' +
    'radialGradient stop clipPath mask use symbol filter feGaussianBlur feOffset feFlood feComposite feMerge ' +
    'feMergeNode feBlend feColorMatrix feDropShadow').split(' '),
);
const WHY_NOT = {
  text: 'text, which every phone draws in its own font (or none): draw the letter or word as a path',
  tspan: 'text, which every phone draws in its own font (or none): draw the letter or word as a path',
  textPath: 'text, which every phone draws in its own font (or none): draw the letter or word as a path',
  image: 'a picture: a logo is shapes and paths, drawn, never a photo or a file',
  foreignObject: 'HTML inside the SVG, which no icon draws',
  script: 'a script',
  a: 'a link',
};

// ---- Reading a logo ----

/**
 * The problems of an SVG as a logo, before it is drawn: [] where it is one.
 * It reads the SVG as XML, strictly (every tag closed, attributes quoted,
 * entities XML's own), and holds it to what every renderer draws alike.
 */
export function svgProblems(text) {
  const problems = [];
  const bytes = Buffer.byteLength(text);
  if (bytes > MAX_LOGO) return [`is ${Math.ceil(bytes / 1024)} KB: a logo is ${MAX_LOGO / 1024} KB at most`];
  const s = text.replace(/^﻿/, '');
  if (!s.trim()) return ['is empty'];
  const stack = [];
  let root = null;
  let rootClosed = false;
  let i = 0;
  const say = (p) => {
    if (!problems.includes(p)) problems.push(p);
  };
  while (i < s.length) {
    const lt = s.indexOf('<', i);
    const chunk = s.slice(i, lt < 0 ? s.length : lt);
    if (chunk.trim()) {
      if (!stack.length) return [...problems, 'has text outside its <svg> element'];
      const bad = entityProblem(chunk);
      if (bad) return [...problems, bad];
      if (stack[stack.length - 1] === 'style') styleProblems(chunk).forEach(say);
    }
    if (lt < 0) break;
    if (s.startsWith('<!--', lt)) {
      const end = s.indexOf('-->', lt + 4);
      if (end < 0) return [...problems, 'has a comment that is never closed'];
      i = end + 3;
      continue;
    }
    if (s.startsWith('<![CDATA[', lt)) {
      const end = s.indexOf(']]>', lt);
      if (end < 0) return [...problems, 'has a CDATA section that is never closed'];
      if (stack[stack.length - 1] !== 'style') return [...problems, 'has a CDATA section outside <style>'];
      styleProblems(s.slice(lt + 9, end)).forEach(say);
      i = end + 3;
      continue;
    }
    if (s.startsWith('<?', lt)) {
      const end = s.indexOf('?>', lt);
      if (end < 0 || root || !/^<\?xml[\s?]/.test(s.slice(lt, lt + 6))) return [...problems, 'is not an SVG file (a stray <? … ?>)'];
      i = end + 2;
      continue;
    }
    if (s.startsWith('<!', lt)) return [...problems, 'has a DOCTYPE, which a logo does not need: take it out'];
    if (s[lt + 1] === '/') {
      const m = /^<\/([A-Za-z_][\w:.-]*)\s*>/.exec(s.slice(lt));
      if (!m) return [...problems, 'is not well-formed XML (a closing tag is broken)'];
      const top = stack.pop();
      if (top !== m[1]) return [...problems, `is not well-formed XML: </${m[1]}> closes <${top || 'nothing'}>`];
      if (!stack.length) rootClosed = true;
      i = lt + m[0].length;
      continue;
    }
    const tag = readTag(s, lt);
    if (typeof tag === 'string') return [...problems, tag];
    if (rootClosed) return [...problems, 'has more after its </svg>'];
    if (!root) {
      root = tag;
      if (tag.name !== 'svg') return [...problems, `is not an SVG: its first element is <${tag.name}>`];
      rootProblems(tag).forEach(say);
    } else if (tag.name === 'svg') {
      say('has an <svg> inside it: draw everything in the one <svg>');
    }
    elementProblems(tag).forEach(say);
    if (tag.selfClosing) {
      if (!stack.length) rootClosed = true;
    } else {
      stack.push(tag.name);
    }
    i = tag.end;
  }
  if (!root) return [...problems, 'has no <svg> element'];
  if (stack.length) return [...problems, `is not well-formed XML: <${stack[stack.length - 1]}> is never closed`];
  return problems;
}

// readTag reads the opening tag at s[lt]: {name, attrs, selfClosing, end},
// or why it is not one.
function readTag(s, lt) {
  const m = /^<([A-Za-z_][\w:.-]*)/.exec(s.slice(lt));
  if (!m) return 'is not well-formed XML (a "<" that starts no tag)';
  const tag = { name: m[1], attrs: {}, selfClosing: false, end: 0 };
  let i = lt + m[0].length;
  for (;;) {
    while (/\s/.test(s[i] || '')) i++;
    if (i >= s.length) return `is not well-formed XML: <${tag.name}> is never finished`;
    if (s.startsWith('/>', i)) {
      tag.selfClosing = true;
      tag.end = i + 2;
      return tag;
    }
    if (s[i] === '>') {
      tag.end = i + 1;
      return tag;
    }
    const a = /^([A-Za-z_][\w:.-]*)\s*=\s*("([^"<]*)"|'([^'<]*)')/.exec(s.slice(i));
    if (!a) return `is not well-formed XML: an attribute of <${tag.name}> is not name="value"`;
    if (Object.prototype.hasOwnProperty.call(tag.attrs, a[1])) return `is not well-formed XML: <${tag.name}> has ${a[1]} twice`;
    const value = a[3] !== undefined ? a[3] : a[4];
    const bad = entityProblem(value);
    if (bad) return bad;
    tag.attrs[a[1]] = value;
    i += a[0].length;
  }
}

// entityProblem is why text has an & that is not one of XML's own entities.
function entityProblem(text) {
  const re = /&([^;\s&]*);?/g;
  let m;
  while ((m = re.exec(text))) {
    if (!m[0].endsWith(';') || !/^(amp|lt|gt|quot|apos|#\d+|#x[0-9a-fA-F]+)$/.test(m[1])) {
      return `is not well-formed XML: "${m[0].slice(0, 12)}" is not an entity (write & as &amp;)`;
    }
  }
  return '';
}

function rootProblems(tag) {
  const out = [];
  if (tag.attrs.xmlns !== SVG_NS) out.push(`its <svg> has no xmlns="${SVG_NS}"`);
  const vb = (tag.attrs.viewBox || '').trim().split(/[\s,]+/).map(Number);
  if (vb.length !== 4 || vb.some((n) => !Number.isFinite(n)) || vb[2] <= 0 || vb[3] <= 0) {
    out.push('its <svg> has no viewBox of four numbers (viewBox="0 0 512 512")');
  } else if (Math.abs(vb[2] - vb[3]) > vb[2] * 1e-6) {
    out.push(`is not square: its viewBox is ${vb[2]}×${vb[3]}`);
  }
  const w = tag.attrs.width;
  const h = tag.attrs.height;
  if ((w !== undefined || h !== undefined) && w !== h) out.push('its width and height differ: take them out, the viewBox is its size');
  return out;
}

function elementProblems(tag) {
  const out = [];
  if (!ALLOWED.has(tag.name)) {
    out.push(`has <${tag.name}>: ${WHY_NOT[tag.name] || 'a logo is drawn with shapes and paths alone (path, rect, circle, polygon, gradients)'}`);
  }
  for (const [name, value] of Object.entries(tag.attrs)) {
    if (/^on/i.test(name)) out.push(`has an event handler (${name}), which runs a script`);
    if ((name === 'href' || name === 'xlink:href') && !value.startsWith('#')) {
      out.push(`links to ${JSON.stringify(value.slice(0, 40))}: a logo loads nothing; link only to its own parts (href="#id")`);
    }
    if (/url\(/i.test(value) && /url\(\s*['"]?\s*[^#\s'")]/i.test(value)) {
      out.push(`loads ${JSON.stringify(value.slice(0, 40))}: a logo loads nothing; url(#id) alone`);
    }
  }
  return out;
}

function styleProblems(css) {
  const out = [];
  if (/@import/i.test(css)) out.push('its <style> imports a stylesheet: a logo loads nothing');
  if (/url\(\s*['"]?\s*[^#\s'")]/i.test(css)) out.push('its <style> loads a file (url(…)): a logo loads nothing');
  if (/@font-face|font-family/i.test(css)) out.push('its <style> names a font: a logo has no text');
  return out;
}

// ---- Drawing ----

/** An RGBA image: width × height, 4 bytes a pixel, straight alpha. */
function image(size) {
  return { width: size, height: size, data: new Uint8Array(size * size * 4) };
}

// render draws an SVG at size × size.
function render(Resvg, svg, size) {
  const r = new Resvg(svg, { fitTo: { mode: 'width', value: size }, font: { loadSystemFonts: false } });
  try {
    const img = r.render();
    try {
      if (img.width !== size || img.height !== size) throw new Error(`it drew ${img.width}×${img.height}, not ${size}×${size}`);
      return { width: size, height: size, data: new Uint8Array(img.pixels) };
    } finally {
      img.free();
    }
  } finally {
    r.free();
  }
}

const px = (img, x, y) => {
  const o = (y * img.width + x) * 4;
  return [img.data[o], img.data[o + 1], img.data[o + 2], img.data[o + 3]];
};
const far = (a, b, by) => Math.max(Math.abs(a[0] - b[0]), Math.abs(a[1] - b[1]), Math.abs(a[2] - b[2])) > by;
const hex = (c) => '#' + c.slice(0, 3).map((n) => n.toString(16).padStart(2, '0')).join('');
const rgb = (h) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16));

/**
 * What a logo drawn at 512 px is: its colour (the square's, read at its
 * corners), and the problems of it as an app's icon.
 */
export function inspect(img) {
  const n = img.width;
  const corners = [px(img, 1, 1), px(img, n - 2, 1), px(img, 1, n - 2), px(img, n - 2, n - 2)];
  const problems = [];
  if (corners.some((c) => c[3] < 250) || corners.some((c) => far(c, corners[0], 6))) {
    problems.push(
      'is not filled with one colour to its edges: draw its first shape as <rect width="100%" height="100%" fill="#…"/>, square-cornered (phones round the corners themselves)',
    );
    return { background: '', problems };
  }
  const bg = corners[0];
  let clear = 0;
  let mark = 0;
  let x0 = n;
  let y0 = n;
  let x1 = -1;
  let y1 = -1;
  for (let y = 0; y < n; y++) {
    for (let x = 0; x < n; x++) {
      const c = px(img, x, y);
      if (c[3] < 250) clear++;
      if (c[3] >= 128 && far(c, bg, 40)) {
        mark++;
        if (x < x0) x0 = x;
        if (x > x1) x1 = x;
        if (y < y0) y0 = y;
        if (y > y1) y1 = y;
      }
    }
  }
  const area = n * n;
  if (clear > area * 0.002) problems.push('is see-through in places: fill it, as a home screen shows what is under a hole');
  if (mark < area * 0.01) {
    problems.push(`draws nothing on its colour (${hex(bg)}): its mark is missing, or drawn in that same colour`);
  } else {
    const lo = Math.floor(n * EDGE);
    const hi = Math.ceil(n * (1 - EDGE)) - 1;
    if (x0 < lo || y0 < lo || x1 > hi || y1 > hi) {
      problems.push('has a mark that reaches the edge: keep it inside the middle 60% of the square, as phones cut the edges off');
    }
  }
  return { background: hex(bg), problems };
}

/** How much two images of one size differ: the share of their pixels unlike each other. */
export function difference(a, b) {
  let unlike = 0;
  for (let y = 0; y < a.height; y++) {
    for (let x = 0; x < a.width; x++) {
      if (far(px(a, x, y), px(b, x, y), 32)) unlike++;
    }
  }
  return unlike / (a.width * a.height);
}

// rounded is img with its corners rounded off, smoothly.
function rounded(img) {
  const out = { width: img.width, height: img.height, data: Uint8Array.from(img.data) };
  const n = img.width;
  const r = n * RADIUS;
  for (let y = 0; y < n; y++) {
    for (let x = 0; x < n; x++) {
      const cx = x + 0.5 < r ? r : x + 0.5 > n - r ? n - r : x + 0.5;
      const cy = y + 0.5 < r ? r : y + 0.5 > n - r ? n - r : y + 0.5;
      const d = Math.hypot(x + 0.5 - cx, y + 0.5 - cy);
      const cover = Math.min(1, Math.max(0, r - d + 0.5));
      if (cover < 1) out.data[(y * n + x) * 4 + 3] = Math.round(out.data[(y * n + x) * 4 + 3] * cover);
    }
  }
  return out;
}

// maskable is the logo drawn at 80% in the middle of a square of its colour.
function maskable(Resvg, svg, size, background) {
  const out = image(size);
  const [r, g, b] = rgb(background);
  for (let i = 0; i < size * size; i++) out.data.set([r, g, b, 255], i * 4);
  const inner = Math.round(size * MASKABLE);
  const logo = render(Resvg, svg, inner);
  const at = Math.floor((size - inner) / 2);
  for (let y = 0; y < inner; y++) {
    for (let x = 0; x < inner; x++) {
      const s = (y * inner + x) * 4;
      const d = ((y + at) * size + x + at) * 4;
      const a = logo.data[s + 3] / 255;
      for (let k = 0; k < 3; k++) out.data[d + k] = Math.round(logo.data[s + k] * a + out.data[d + k] * (1 - a));
    }
  }
  return out;
}

function opaque(img) {
  const out = { width: img.width, height: img.height, data: Uint8Array.from(img.data) };
  for (let i = 3; i < out.data.length; i += 4) out.data[i] = 255;
  return out;
}

// ---- PNG ----

const CRC = (() => {
  const t = new Int32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    t[n] = c;
  }
  return t;
})();

function crc32(buf) {
  let c = -1;
  for (const b of buf) c = CRC[(c ^ b) & 0xff] ^ (c >>> 8);
  return (c ^ -1) >>> 0;
}

function chunk(type, data) {
  const head = Buffer.alloc(8);
  head.writeUInt32BE(data.length, 0);
  head.write(type, 4, 'ascii');
  const tail = Buffer.alloc(4);
  tail.writeUInt32BE(crc32(Buffer.concat([head.subarray(4), data])), 0);
  return Buffer.concat([head, data, tail]);
}

/** A PNG of an RGBA image: 8 bits a channel, no interlacing, the same bytes for the same pixels. */
export function png(img) {
  const { width, height, data } = img;
  const raw = Buffer.alloc((width * 4 + 1) * height);
  for (let y = 0; y < height; y++) {
    raw[y * (width * 4 + 1)] = 0;
    Buffer.from(data.buffer, data.byteOffset + y * width * 4, width * 4).copy(raw, y * (width * 4 + 1) + 1);
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr.set([8, 6, 0, 0, 0], 8);
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', ihdr),
    chunk('IDAT', deflateSync(raw, { level: 9 })),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}

// ---- The apps ----

const read = (rel) => readFileSync(path.join(W, rel), 'utf8');
const has = (rel) => existsSync(path.join(W, rel));

/** The project's apps: the main app, then apps.json's, each {key, name, short}. */
export function appsOf(appName, list) {
  const main = { key: MAIN, name: appName, short: appName };
  const others = list.map((a) => {
    const title = String(a.title || a.name).trim();
    const name = title.toLowerCase().includes(appName.toLowerCase()) ? title : `${appName} ${title}`;
    return { key: a.name, name, short: title };
  });
  return [main, ...others];
}

function appName() {
  if (!has(APP_JS)) return '';
  const m = /export\s+const\s+APP_NAME\s*=\s*(['"`])((?:\\.|(?!\1).)*)\1/.exec(read(APP_JS));
  return m ? m[2].replace(/\\(.)/g, '$1').trim() : '';
}

function listedApps() {
  if (!has(APPS_JSON)) return [];
  const list = JSON.parse(read(APPS_JSON)).apps;
  return Array.isArray(list) ? list.filter((a) => a && /^[a-z][a-z0-9]*$/.test(a.name)) : [];
}

/** An app's manifest: its name, its colour, its icons. */
export function manifestOf(app, background) {
  const at = `/icons/${app.key}/`;
  const icon = (file, size, purpose) => ({ src: at + file, sizes: `${size}x${size}`, type: 'image/png', purpose });
  return (
    JSON.stringify(
      {
        id: '/',
        name: app.name,
        short_name: app.short,
        start_url: '/',
        scope: '/',
        display: 'standalone',
        background_color: background,
        theme_color: background,
        icons: [
          icon('icon-192.png', 192, 'any'),
          icon('icon-512.png', 512, 'any'),
          icon('maskable-192.png', 192, 'maskable'),
          icon('maskable-512.png', 512, 'maskable'),
          { src: at + 'logo.svg', sizes: 'any', type: 'image/svg+xml', purpose: 'any' },
        ],
      },
      null,
      2,
    ) + '\n'
  );
}

async function renderer() {
  const dir = process.env.RAK_ICONS_RESVG;
  if (!dir || !existsSync(path.join(dir, 'index_bg.wasm'))) {
    throw new Error('the renderer is not there: run this through sh .rak/icons.sh');
  }
  const mod = await import(path.join(dir, 'index.mjs'));
  await mod.initWasm(readFileSync(path.join(dir, 'index_bg.wasm')));
  return mod.Resvg;
}

async function main(argv) {
  const check = argv[0] === 'check';
  if (argv.length > 1 || (argv.length === 1 && !check)) {
    console.error('usage: sh .rak/icons.sh [check]');
    return 2;
  }
  const name = appName();
  if (!name) {
    console.log(`FAIL  ${APP_JS} has no APP_NAME = '…': the icons are named for the app`);
    return 1;
  }
  const apps = appsOf(name, listedApps());
  const problems = [];
  const logos = {};
  for (const app of apps) {
    const rel = `${LOGOS}/${app.key}.svg`;
    if (!has(rel)) {
      problems.push(`${rel} is missing: ${app.key === MAIN ? 'the main app' : app.short} needs a logo of its own (.rak/guide.md's Icons)`);
      continue;
    }
    logos[app.key] = read(rel);
    for (const p of svgProblems(logos[app.key])) problems.push(`${rel} ${p}`);
  }
  if (problems.length) return fail(problems);

  const Resvg = await renderer();
  const drawn = {};
  for (const app of apps) {
    const rel = `${LOGOS}/${app.key}.svg`;
    let big;
    try {
      big = render(Resvg, logos[app.key], 512);
    } catch (err) {
      problems.push(`${rel} could not be drawn: ${String(err.message || err).split('\n')[0]}`);
      continue;
    }
    const seen = inspect(big);
    for (const p of seen.problems) problems.push(`${rel} ${p}`);
    drawn[app.key] = { big, background: seen.background, small: render(Resvg, logos[app.key], 64) };
  }
  for (let i = 0; i < apps.length; i++) {
    for (let j = i + 1; j < apps.length; j++) {
      const a = drawn[apps[i].key];
      const b = drawn[apps[j].key];
      if (!a?.background || !b?.background || far(rgb(a.background), rgb(b.background), 40)) continue;
      // One colour: two icons a person tells apart only by a small mark.
      const alike = difference(a.small, b.small) < 0.05;
      problems.push(
        `${apps[i].key} and ${apps[j].key} ${alike ? 'look the same' : 'have one colour'} (${a.background} and ${b.background}): ` +
          `give each app a colour of its own${alike ? ' and a mark of its own' : ''}, as DESIGN.md's Logos says`,
      );
    }
  }
  if (problems.length) return fail(problems);

  const files = {};
  const splash = {};
  for (const app of apps) {
    const svg = logos[app.key];
    const { big, background } = drawn[app.key];
    const dir = `${PUBLIC}/icons/${app.key}`;
    const plain192 = render(Resvg, svg, 192);
    files[`${dir}/logo.svg`] = Buffer.from(svg);
    files[`${dir}/icon-192.png`] = png(rounded(plain192));
    files[`${dir}/icon-512.png`] = png(rounded(big));
    files[`${dir}/maskable-192.png`] = png(maskable(Resvg, svg, 192, background));
    files[`${dir}/maskable-512.png`] = png(maskable(Resvg, svg, 512, background));
    files[`${dir}/apple-touch-icon.png`] = png(opaque(render(Resvg, svg, 180)));
    files[`${dir}/manifest.webmanifest`] = Buffer.from(manifestOf(app, background));
    for (const size of ['192', '512']) {
      if (files[`${dir}/icon-${size}.png`].equals(files[`${dir}/maskable-${size}.png`])) {
        problems.push(`${app.key}'s maskable icon came out as its plain one`);
      }
    }
    splash[app.key] = { name: app.name, short_name: app.short, background, logo: `/icons/${app.key}/logo.svg` };
  }
  if (problems.length) return fail(problems);
  const dir = `${PUBLIC}/icons/${MAIN}`;
  files[`${PUBLIC}/favicon.svg`] = files[`${dir}/logo.svg`];
  files[`${PUBLIC}/apple-touch-icon.png`] = files[`${dir}/apple-touch-icon.png`];
  files[`${PUBLIC}/manifest.webmanifest`] = files[`${dir}/manifest.webmanifest`];
  files[ICONS_JSON] = Buffer.from(JSON.stringify({ apps: splash }, null, 2) + '\n');

  const stale = Object.keys(files).filter((rel) => !has(rel) || !readFileSync(path.join(W, rel)).equals(files[rel]));
  if (check) {
    if (!stale.length) {
      console.log(`ok    the icons of ${apps.map((a) => a.key).join(', ')} are those their logos make`);
      return 0;
    }
    console.log(`FAIL  ${stale.length} icon files are not those the logos make: run sh .rak/icons.sh, and commit what it writes`);
    for (const rel of stale.slice(0, 10)) console.log(`      ${rel}`);
    return 1;
  }
  for (const rel of stale) {
    mkdirSync(path.dirname(path.join(W, rel)), { recursive: true });
    writeFileSync(path.join(W, rel), files[rel]);
  }
  for (const app of apps) {
    console.log(`ok    ${app.key}: "${app.name}", its colour ${drawn[app.key].background}, ${PUBLIC}/icons/${app.key}/`);
  }
  console.log(stale.length ? `Wrote ${stale.length} files: commit them.` : 'Every icon was up to date already.');
  return 0;
}

function fail(problems) {
  for (const p of problems) console.log(`FAIL  ${p}`);
  console.log('Fix each, then run sh .rak/icons.sh again: no icon was written.');
  return 1;
}

/** The sha256 of bytes, for tests. */
export const sha256 = (b) => createHash('sha256').update(b).digest('hex');

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).then(
    (code) => process.exit(code),
    (err) => {
      console.log(`FAIL  ${String(err?.message || err).split('\n')[0]}`);
      process.exit(1);
    },
  );
}
