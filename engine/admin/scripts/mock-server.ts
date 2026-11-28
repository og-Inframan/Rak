// Runs the admin without an engine: the built admin (dist/) at /admin/ and a
// stand-in for the engine's /api over Sidhpura's rows (src/test/mockEngine.ts).
//
//   npm run build && npm run mock        # http://localhost:8090/admin/?as=owner
//
// ?as=owner|shopkeeper|customer|out on any /admin/ address picks who is signed
// in (a cookie keeps it). The phone sign-in's code is 123456.

import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { extname, join, normalize } from 'node:path';
import { fileURLToPath } from 'node:url';
import { MockEngine } from '../src/test/mockEngine.ts';
import type { Who } from '../src/test/fixtures.ts';

const port = Number(process.env.PORT || 8090);
// Apni Dukaan's DESIGN.md: the palette its owner chose, Mandi Green & Haldi.
const SIDHPURA_BRAND = {
  background: '#fbf8f1',
  surface: '#f3eedf',
  text: '#1d1a14',
  muted: '#615a4b',
  primary: '#136c3a',
  accent: '#e8a317',
  'on-primary': '#ffffff',
  'font-heading': '"Baloo 2", system-ui, sans-serif',
  'font-body': '"Hind", system-ui, sans-serif',
};
const dist = fileURLToPath(new URL('../dist/', import.meta.url));
const engines = new Map<string, MockEngine>();
const TYPES: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript',
  '.css': 'text/css',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.json': 'application/json',
};

function cookie(h: string | undefined, name: string): string {
  const m = new RegExp(`(?:^|; )${name}=([^;]*)`).exec(h || '');
  return m ? decodeURIComponent(m[1]) : '';
}

createServer(async (req, res) => {
  const url = new URL(req.url || '/', 'http://localhost');
  const as = url.searchParams.get('as');
  let session = cookie(req.headers.cookie, 'mock_session');
  const set: string[] = [];
  if (!session || !engines.has(session)) {
    session = Math.random().toString(36).slice(2);
    engines.set(session, new MockEngine('owner'));
    set.push(`mock_session=${session}; Path=/`);
  }
  const engine = engines.get(session)!;
  if (as) engine.who = as === 'out' ? null : (as as Who);
  // ?brand=sidhpura: the schema carries Sidhpura's DESIGN colours and fonts; ?brand=rak: none.
  const brand = url.searchParams.get('brand');
  if (brand) engine.brand = brand === 'sidhpura' ? SIDHPURA_BRAND : undefined;
  if (set.length) res.setHeader('Set-Cookie', set);

  if (url.pathname.startsWith('/api/uploads/put/') && req.method === 'POST') {
    const chunks: Buffer[] = [];
    for await (const c of req) chunks.push(c as Buffer);
    const id = url.pathname.split('/').pop()!;
    const raw = Buffer.concat(chunks);
    // The multipart body's file, crudely: between the first blank line and the last boundary.
    const start = raw.indexOf('\r\n\r\n') + 4;
    const end = raw.lastIndexOf(Buffer.from('\r\n--'));
    const type = /Content-Type: ([^\r\n]+)/.exec(raw.subarray(0, start).toString())?.[1] || 'image/png';
    const href = engine.keep(id, type, new Uint8Array(raw.subarray(start, end)));
    res.writeHead(201, { 'Content-Type': 'application/json' });
    return res.end(JSON.stringify({ url: href, width: 800, height: 600 }));
  }
  if (url.pathname.startsWith('/api/uploads/files/')) {
    const f = engine.file(url.pathname.split('/').pop()!);
    if (!f) return res.writeHead(404).end();
    res.writeHead(200, { 'Content-Type': f.type });
    return res.end(Buffer.from(f.data));
  }
  if (url.pathname === '/api/auth/google/start') {
    engine.who = 'owner';
    res.writeHead(302, { Location: url.searchParams.get('next') || '/admin/' });
    return res.end();
  }
  if (url.pathname.startsWith('/api/')) {
    let body: unknown;
    if (req.method !== 'GET' && req.method !== 'HEAD') {
      const chunks: Buffer[] = [];
      for await (const c of req) chunks.push(c as Buffer);
      const text = Buffer.concat(chunks).toString();
      if (text) {
        try {
          body = JSON.parse(text);
        } catch {
          body = undefined;
        }
      }
    }
    const pin = req.headers['x-admin-pin'];
    const a = engine.handle(req.method || 'GET', url.pathname + url.search, body, typeof pin === 'string' ? { 'X-Admin-PIN': pin } : {});
    const text = typeof a.body === 'string' ? a.body : JSON.stringify(a.body);
    res.writeHead(a.status, { 'Content-Type': 'application/json', ...(a.headers || {}) });
    return res.end(a.status === 204 ? undefined : text);
  }
  if (url.pathname === '/' ) {
    res.writeHead(302, { Location: '/admin/' });
    return res.end();
  }
  if (url.pathname.startsWith('/admin')) {
    let rel = normalize(url.pathname.slice('/admin'.length)).replace(/^\/+/, '');
    let file = join(dist, rel);
    let data: Buffer;
    try {
      if (!rel || !extname(rel)) throw new Error('page');
      data = await readFile(file);
    } catch {
      file = join(dist, 'index.html');
      rel = 'index.html';
      data = await readFile(file);
    }
    res.writeHead(200, { 'Content-Type': TYPES[extname(file)] || 'application/octet-stream' });
    return res.end(data);
  }
  res.writeHead(404).end('Not here.');
}).listen(port, () => console.log(`The admin, on a mock engine: http://localhost:${port}/admin/?as=owner`));
