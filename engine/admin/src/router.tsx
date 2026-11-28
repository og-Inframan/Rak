// A small router over the History API, under the admin's base (/admin/).
// Paths here are the admin's own ("/c/orders"); the base is added and taken
// off at the edges.

import { useSyncExternalStore, type AnchorHTMLAttributes, type MouseEvent } from 'react';

const BASE = (import.meta.env.BASE_URL || '/').replace(/\/$/, '');

function current(): string {
  const { pathname, search } = window.location;
  let p = pathname.startsWith(BASE) ? pathname.slice(BASE.length) : pathname;
  if (!p.startsWith('/')) p = `/${p}`;
  return p + search;
}

let loc = current();
const listeners = new Set<() => void>();

function emit() {
  const next = current();
  if (next === loc) return;
  loc = next;
  listeners.forEach((l) => l());
}

if (typeof window !== 'undefined') window.addEventListener('popstate', emit);

/** The admin path with the base added: what an <a href> holds. */
export function href(to: string): string {
  return BASE + (to.startsWith('/') ? to : `/${to}`);
}

export function navigate(to: string, opts: { replace?: boolean } = {}) {
  const url = href(to);
  if (opts.replace) window.history.replaceState(null, '', url);
  else window.history.pushState(null, '', url);
  emit();
  if (!opts.replace) window.scrollTo?.(0, 0);
}

export interface Location {
  path: string;
  query: URLSearchParams;
  full: string;
}

function parse(full: string): Location {
  const i = full.indexOf('?');
  const path = (i >= 0 ? full.slice(0, i) : full).replace(/\/+$/, '') || '/';
  return { path, query: new URLSearchParams(i >= 0 ? full.slice(i + 1) : ''), full };
}

let cached = parse(loc);
function snapshot(): Location {
  if (cached.full !== loc) cached = parse(loc);
  return cached;
}

export function useLocation(): Location {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    snapshot,
    snapshot,
  );
}

/** Sets query values on the current path (undefined or '' takes one off). */
export function setQuery(values: Record<string, string | undefined>, opts: { replace?: boolean } = { replace: true }) {
  const { path, query } = snapshot();
  const q = new URLSearchParams(query);
  for (const [k, v] of Object.entries(values)) {
    if (v === undefined || v === '') q.delete(k);
    else q.set(k, v);
  }
  const s = q.toString();
  navigate(path + (s ? `?${s}` : ''), opts);
}

/** Matches path against a pattern of segments ("/c/:coll/:id"). */
export function match(pattern: string, path: string): Record<string, string> | null {
  const ps = pattern.split('/').filter(Boolean);
  const xs = path.split('/').filter(Boolean);
  if (ps.length !== xs.length) return null;
  const out: Record<string, string> = {};
  for (let i = 0; i < ps.length; i++) {
    if (ps[i].startsWith(':')) {
      try {
        out[ps[i].slice(1)] = decodeURIComponent(xs[i]);
      } catch {
        return null;
      }
    } else if (ps[i] !== xs[i]) return null;
  }
  return out;
}

type LinkProps = AnchorHTMLAttributes<HTMLAnchorElement> & { to: string };

export function Link({ to, onClick, ...rest }: LinkProps) {
  return (
    <a
      {...rest}
      href={href(to)}
      onClick={(e: MouseEvent<HTMLAnchorElement>) => {
        onClick?.(e);
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        if (rest.target && rest.target !== '_self') return;
        e.preventDefault();
        navigate(to);
      }}
    />
  );
}

/** For tests: re-reads the window's location. */
export function syncLocation() {
  emit();
}
