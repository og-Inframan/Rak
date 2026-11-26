// RAK's service worker (docs/plans/live-build/R4.md): it shows the pings RAK
// sends while no page of RAK is open, and opens the project on a tap. It
// caches nothing: every page is the network's, as before.
//
// A ping's data is {title, body, url, tag, kind}. Its tag is the project's,
// so a newer ping of a project replaces the older one in the tray.

const ICON = '/icons/icon-192.png';
const BADGE = '/icons/badge-96.png';

self.addEventListener('install', () => {
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(self.clients.claim());
});

/** A path of RAK's own: a ping never opens anywhere else. */
function ownURL(url) {
  try {
    const u = new URL(url || '/projects', self.location.origin);
    if (u.origin === self.location.origin) return u.href;
  } catch {
    /* not a URL */
  }
  return new URL('/projects', self.location.origin).href;
}

function readPing(event) {
  if (!event.data) return {};
  try {
    const data = event.data.json();
    return data && typeof data === 'object' ? data : {};
  } catch {
    return { body: event.data.text() };
  }
}

self.addEventListener('push', (event) => {
  const ping = readPing(event);
  const title = typeof ping.title === 'string' && ping.title ? ping.title : 'RAK';
  const options = {
    body: typeof ping.body === 'string' ? ping.body : '',
    icon: ICON,
    badge: BADGE,
    data: { url: ownURL(ping.url) },
  };
  if (typeof ping.tag === 'string' && ping.tag) {
    options.tag = ping.tag;
    options.renotify = true;
  }
  event.waitUntil(self.registration.showNotification(title, options));
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const url = ownURL(event.notification.data && event.notification.data.url);
  event.waitUntil(
    (async () => {
      const open = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
      // The project's page, open already: brought to the front.
      for (const client of open) {
        if (client.url === url && 'focus' in client) return client.focus();
      }
      // Another of RAK's pages: it goes to the project.
      for (const client of open) {
        if ('navigate' in client && 'focus' in client) {
          try {
            await client.navigate(url);
            return client.focus();
          } catch {
            /* a page it may not steer: a new window */
          }
        }
      }
      return self.clients.openWindow(url);
    })(),
  );
});

// A subscription the browser renewed is handed to RAK again, so pings keep
// coming. Best effort: the next time the account page is opened, it is too.
self.addEventListener('pushsubscriptionchange', (event) => {
  event.waitUntil(
    (async () => {
      const res = await fetch('/api/push/key', { credentials: 'same-origin' });
      const body = await res.json();
      if (!body || !body.available) return;
      const key = body.public_key;
      const padded = (key + '==='.slice((key.length + 3) % 4)).replace(/-/g, '+').replace(/_/g, '/');
      const bytes = Uint8Array.from(atob(padded), (c) => c.charCodeAt(0));
      const sub = await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes });
      await fetch('/api/push/subscriptions', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', 'X-RAK': '1' },
        body: JSON.stringify(sub.toJSON()),
      });
    })().catch(() => {}),
  );
});
