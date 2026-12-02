import { useEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { word } from '../i18n/language.jsx';
import { currentApp } from './apps.js';
import './Splash.css';

// The app's splash: its logo on its own colour as it opens, once a session,
// for the app the page is in (each of a project's apps has its own logo and
// colour, as frontend/src/rak/icons.json says: .rak/icons.sh writes it from
// frontend/logos/). index.html starts it (showSplash.jsx), before the app's
// own pages; RAK keeps these files.
//
// A tap, a click or any key skips it. Under prefers-reduced-motion nothing in
// it moves, and it shows for a moment alone. It never shows to a browser a
// program drives (navigator.webdriver, or a headless Chromium: RAK's checker
// and builders look at the app through one, and must see its page), nor where
// the address says ?splash=off.

const files = import.meta.glob('./icons.json', { eager: true, import: 'default' });

/** Each app's name, colour and logo, as .rak/icons.sh wrote them; null before it has. */
export const ICONS = Object.values(files)[0]?.apps || null;

// The tab's note that the splash was shown.
export const SHOWN_KEY = 'rak-splash';

// How long it shows: in full, then fading out; under reduced motion, still.
export const SHOW_MS = 1200;
export const FADE_MS = 300;
export const STILL_MS = 600;

/** The splash of the app the page is in, from icons: {name, short_name, background, logo}, or null. */
export function splashApp(location = window.location, icons = ICONS) {
  if (!icons || typeof icons !== 'object') return null;
  const key = currentApp(location)?.name || 'main';
  const app = icons[key] || icons.main;
  return app && typeof app.logo === 'string' && /^#[0-9a-f]{6}$/i.test(app.background || '') ? app : null;
}

/** Whether the splash is wanted now: not shown in this tab yet, and a person's browser. */
export function splashWanted(win = window) {
  try {
    if (win.sessionStorage.getItem(SHOWN_KEY) === '1') return false;
  } catch {
    // No storage (a sandboxed frame): it shows, as a first visit.
  }
  const nav = win.navigator || {};
  if (nav.webdriver) return false;
  if (/HeadlessChrome|\bHeadless\b/i.test(nav.userAgent || '')) return false;
  const asked = new URLSearchParams(win.location?.search || '');
  return asked.get('splash') !== 'off';
}

/** Whether the person asked for less motion. */
export function reducedMotion(win = window) {
  try {
    return Boolean(win.matchMedia?.('(prefers-reduced-motion: reduce)').matches);
  } catch {
    return false;
  }
}

/** The ink that reads on a colour: white, or near-black on a light one. */
export function inkOn(background) {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(background.slice(i, i + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  const lum = 0.2126 * r + 0.7152 * g + 0.0722 * b;
  // #1c1917's own luminance is 0.0101.
  return (lum + 0.05) / 0.0601 > 1.05 / (lum + 0.05) ? '#1c1917' : '#ffffff';
}

/** The splash itself: app is splashApp's; onDone is called once it has gone. */
export function Splash({ app, onDone, still = false }) {
  const [phase, setPhase] = useState('in');
  const done = useRef(false);

  useEffect(() => {
    const finish = () => {
      if (done.current) return;
      done.current = true;
      onDone?.();
    };
    if (phase === 'out') {
      const t = setTimeout(finish, still ? 0 : FADE_MS);
      return () => clearTimeout(t);
    }
    const t = setTimeout(() => setPhase('out'), still ? STILL_MS : SHOW_MS);
    const skip = () => setPhase('out');
    window.addEventListener('keydown', skip);
    return () => {
      clearTimeout(t);
      window.removeEventListener('keydown', skip);
    };
  }, [phase, still, onDone]);

  const ink = inkOn(app.background);
  return (
    <div
      className="rak-splash"
      data-phase={phase}
      data-still={still ? 'true' : undefined}
      style={{ background: app.background, color: ink }}
      onClick={() => setPhase('out')}
      aria-hidden="true"
      data-testid="rak-splash"
    >
      <img className="rak-splash-logo" src={app.logo} alt="" width="112" height="112" />
      <p className="rak-splash-name">{app.name}</p>
      <span className="rak-splash-skip">{word('splash.skip')}</span>
    </div>
  );
}

/**
 * Shows the splash over the page, where it is wanted and the app has its
 * icons; it takes itself away once done. Answers whether it showed.
 */
export function mountSplash(doc = document, win = window) {
  const app = splashApp(win.location);
  if (!app || !splashWanted(win) || !doc.body) return false;
  try {
    win.sessionStorage.setItem(SHOWN_KEY, '1');
  } catch {
    // Not kept: it may show again on the next page load.
  }
  const host = doc.createElement('div');
  host.id = 'rak-splash';
  doc.body.appendChild(host);
  const root = createRoot(host);
  const gone = () =>
    setTimeout(() => {
      root.unmount();
      host.remove();
    }, 0);
  flushSync(() => root.render(<Splash app={app} onDone={gone} still={reducedMotion(win)} />));
  return true;
}
