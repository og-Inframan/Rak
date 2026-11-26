// The service worker (public/sw.js), run against a fake worker scope.
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it, vi } from 'vitest';

const source = readFileSync(resolve(dirname(fileURLToPath(import.meta.url)), '../../public/sw.js'), 'utf8');

function worker({ windows = [] } = {}) {
  const handlers = {};
  const shown = [];
  const opened = [];
  const self = {
    location: { origin: 'https://rak.example' },
    addEventListener: (name, fn) => {
      handlers[name] = fn;
    },
    skipWaiting: vi.fn(),
    registration: { showNotification: vi.fn(async (title, options) => shown.push({ title, options })) },
    clients: {
      claim: vi.fn(),
      matchAll: vi.fn(async () => windows),
      openWindow: vi.fn(async (url) => opened.push(url)),
    },
  };
  new Function('self', source)(self);
  const fire = async (name, event) => {
    let wait = Promise.resolve();
    handlers[name]({ ...event, waitUntil: (p) => (wait = p) });
    await wait;
  };
  return { fire, shown, opened, self };
}

const data = (value) => ({ json: () => value, text: () => JSON.stringify(value) });

describe('the service worker', () => {
  it('shows a ping, one a project in the tray', async () => {
    const w = worker();
    await w.fire('push', {
      data: data({ title: 'Step 2 of 4 is live ✨', body: 'The cart works now.', url: '/projects/p1', tag: 'rak-project-p1' }),
    });
    expect(w.shown).toEqual([
      {
        title: 'Step 2 of 4 is live ✨',
        options: {
          body: 'The cart works now.',
          icon: '/icons/icon-192.png',
          badge: '/icons/badge-96.png',
          data: { url: 'https://rak.example/projects/p1' },
          tag: 'rak-project-p1',
          renotify: true,
        },
      },
    ]);
  });

  it('a ping that points elsewhere opens RAK’s projects', async () => {
    const w = worker();
    await w.fire('push', { data: data({ title: 'x', url: 'https://evil.example/' }) });
    expect(w.shown[0].options.data.url).toBe('https://rak.example/projects');
  });

  it('a tap brings the project’s page forward, or opens it', async () => {
    const focus = vi.fn();
    const open = worker({ windows: [{ url: 'https://rak.example/projects/p1', focus }] });
    const close = vi.fn();
    await open.fire('notificationclick', { notification: { close, data: { url: 'https://rak.example/projects/p1' } } });
    expect(close).toHaveBeenCalled();
    expect(focus).toHaveBeenCalled();

    const none = worker();
    await none.fire('notificationclick', { notification: { close: vi.fn(), data: { url: 'https://rak.example/projects/p2' } } });
    expect(none.opened).toEqual(['https://rak.example/projects/p2']);
  });
});
