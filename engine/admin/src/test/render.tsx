import { render } from '@testing-library/react';
import { vi } from 'vitest';
import App from '../App';
import { forget } from '../refs';
import { syncLocation } from '../router';
import type { Who } from './fixtures';
import { MockEngine } from './mockEngine';

/** The admin at path (under /admin), on a mock engine signed in as who. */
export function renderAdmin(path: string, who: Who | null = 'owner', engine = new MockEngine(who)) {
  window.history.replaceState(null, '', `/admin${path}`);
  syncLocation();
  forget();
  vi.stubGlobal('fetch', vi.fn(engine.fetch));
  const utils = render(<App />);
  return { ...utils, engine };
}

/** The calls the admin made, as "METHOD /path?query". */
export function callsOf(engine: MockEngine): string[] {
  return engine.calls.map((c) => `${c.method} ${c.path}`);
}
