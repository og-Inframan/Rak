import { act, cleanup, render } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import App, { AppProviders } from './App.jsx';
import { ROUTER_FUTURE } from './app.js';
import { ROUTES_OF } from './routes.jsx';

// Every screen of every app opens and draws, its page as it is, nothing of it
// stubbed: a screen that would go blank, or show "Something went wrong on
// this screen", fails here, with what failed. Each is opened twice, as a
// person meets it: while what it loads is on its way, and once the app could
// not be reached (every call fails). A route with :params opens its example.

function openings(routes, base = '') {
  const out = [];
  for (const route of routes) {
    const path = route.path.startsWith('/') ? route.path : `${base.replace(/\/$/, '')}/${route.path}`;
    if (route.path === '*') {
      out.push({ path: '*', url: `${base.replace(/\/$/, '')}/no-such-page-anywhere` });
    } else if (route.example) {
      out.push({ path, url: route.example });
    } else if (path.includes(':')) {
      out.push({ path, problem: `routes.jsx: the route ${path} has :params and no example path to open` });
    } else {
      out.push({ path, url: path.replace(/\/\*$/, '') || '/' });
    }
    if (route.children) out.push(...openings(route.children, path));
  }
  return out;
}

const calls = {
  // Every call waits: the screen as it loads.
  waiting: () => new Promise(() => {}),
  // Every call fails, as with no connection: the screen's error state.
  failing: () => Promise.reject(new TypeError('Failed to fetch')),
};

async function open(app, url, how) {
  const errors = [];
  vi.spyOn(console, 'error').mockImplementation((...args) => errors.push(args.map(String).join(' ')));
  vi.stubGlobal('fetch', vi.fn(calls[how]));
  window.history.replaceState(null, '', app === 'main' ? '/' : `/?app=${app}`);
  render(
    <AppProviders>
      <MemoryRouter initialEntries={[url]} future={ROUTER_FUTURE}>
        <App />
      </MemoryRouter>
    </AppProviders>,
  );
  // What it loads settles; a page loaded lazily arrives.
  for (let i = 0; i < 5; i++) {
    await act(() => new Promise((resolve) => setTimeout(resolve, 10)));
  }
  const main = document.querySelector('main');
  const crashed = document.querySelector('[data-crashed]');
  const said = (main?.textContent || '').trim();
  vi.unstubAllGlobals();
  return { crashed, errors, said, main };
}

afterEach(() => {
  cleanup();
  window.history.replaceState(null, '', '/');
  try {
    window.sessionStorage.clear();
  } catch {
    // Nothing kept.
  }
});

for (const [app, routes] of Object.entries(ROUTES_OF)) {
  for (const { path, url, problem } of openings(routes)) {
    for (const how of Object.keys(calls)) {
      test(`${app}: ${path} draws while its calls are ${how}`, async () => {
        if (problem) throw new Error(problem);
        const { crashed, errors, said, main } = await open(app, url, how);
        // What failed, in a few lines: each error's own words, no stack.
        const lines = errors.flatMap((e) => e.split('\n')).filter((l) => l.trim() && !/^\s*at /.test(l));
        const why = [...new Set(lines.map((l) => l.trim().slice(0, 200)))].slice(0, 6).join('\n');
        expect(crashed, `${url} showed "Something went wrong on this screen":\n${why}`).toBeNull();
        expect(errors, `${url} logged errors as it drew:\n${why}`).toEqual([]);
        expect(main, `${url} drew no <main>`).not.toBeNull();
        expect(said, `${url} drew a blank screen`).not.toBe('');
      });
    }
  }
}
