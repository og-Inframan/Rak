import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { SHOWN_KEY, SHOW_MS, FADE_MS, STILL_MS, Splash, inkOn, mountSplash, splashApp, splashWanted } from './Splash.jsx';

// RAK's own tests of the splash, which RAK keeps.

vi.mock('./apps.json', () => ({
  default: { apps: [{ name: 'partner', title: 'Partner app', for: 'Shopkeepers.', url: 'https://partner-shop.example.live' }] },
}));

const ICONS = {
  main: { name: 'Apni Dukaan', short_name: 'Apni Dukaan', background: '#136c3a', logo: '/icons/main/logo.svg' },
  partner: { name: 'Apni Dukaan Partner', short_name: 'Partner', background: '#1f2a44', logo: '/icons/partner/logo.svg' },
};

function at(url) {
  const u = new URL(url);
  return { hostname: u.hostname, search: u.search };
}

// A window as a person's browser has it, at url.
function person(url = 'https://web-shop.example.live/', more = {}) {
  return {
    location: at(url),
    sessionStorage: window.sessionStorage,
    navigator: { userAgent: 'Mozilla/5.0 (Linux; Android 14) Chrome/131.0 Mobile Safari/537.36', webdriver: false },
    matchMedia: () => ({ matches: false }),
    ...more,
  };
}

beforeEach(() => window.sessionStorage.clear());
afterEach(() => {
  vi.useRealTimers();
  window.sessionStorage.clear();
  document.getElementById('rak-splash')?.remove();
});

test("each app's splash is its own: its logo, name and colour", () => {
  expect(splashApp(at('https://web-shop.example.live/'), ICONS)).toBe(ICONS.main);
  expect(splashApp(at('https://partner-shop.example.live/orders'), ICONS)).toBe(ICONS.partner);
  expect(splashApp(at('https://web-shop.example.live/?app=partner'), ICONS)).toBe(ICONS.partner);
  // An app whose icons are not made yet shows the main app's; none before icons.sh ran.
  expect(splashApp(at('https://web-shop.example.live/'), { main: { ...ICONS.main, background: 'green' } })).toBeNull();
  expect(splashApp(at('https://web-shop.example.live/'), null)).toBeNull();
});

test('it is wanted once a session, by a person, unless the address says off', () => {
  expect(splashWanted(person())).toBe(true);
  window.sessionStorage.setItem(SHOWN_KEY, '1');
  expect(splashWanted(person())).toBe(false);
  window.sessionStorage.clear();
  // RAK's checker and builders look through inframan-browser, a headless Chromium.
  expect(splashWanted(person(undefined, { navigator: { userAgent: 'Mozilla/5.0 HeadlessChrome/131.0', webdriver: false } }))).toBe(false);
  expect(splashWanted(person(undefined, { navigator: { userAgent: 'Mozilla/5.0 Chrome/131.0', webdriver: true } }))).toBe(false);
  expect(splashWanted(person('https://web-shop.example.live/?splash=off'))).toBe(false);
});

test('it shows the logo on its colour, then goes by itself', () => {
  vi.useFakeTimers();
  const done = vi.fn();
  render(<Splash app={ICONS.partner} onDone={done} />);
  const splash = screen.getByTestId('rak-splash');
  expect(splash).toHaveStyle({ background: '#1f2a44', color: '#ffffff' });
  expect(splash).toHaveTextContent('Apni Dukaan Partner');
  expect(splash.querySelector('img')).toHaveAttribute('src', '/icons/partner/logo.svg');
  expect(splash).toHaveAttribute('data-phase', 'in');
  act(() => vi.advanceTimersByTime(SHOW_MS));
  expect(splash).toHaveAttribute('data-phase', 'out');
  expect(done).not.toHaveBeenCalled();
  act(() => vi.advanceTimersByTime(FADE_MS));
  expect(done).toHaveBeenCalledTimes(1);
});

test('a tap or a key skips it', () => {
  vi.useFakeTimers();
  const done = vi.fn();
  const { unmount } = render(<Splash app={ICONS.main} onDone={done} />);
  fireEvent.click(screen.getByTestId('rak-splash'));
  expect(screen.getByTestId('rak-splash')).toHaveAttribute('data-phase', 'out');
  act(() => vi.advanceTimersByTime(FADE_MS));
  expect(done).toHaveBeenCalledTimes(1);
  unmount();

  const again = vi.fn();
  render(<Splash app={ICONS.main} onDone={again} />);
  fireEvent.keyDown(window, { key: 'Escape' });
  act(() => vi.advanceTimersByTime(FADE_MS));
  expect(again).toHaveBeenCalledTimes(1);
});

test('under reduced motion it stays still, and shows a moment alone', () => {
  vi.useFakeTimers();
  const done = vi.fn();
  render(<Splash app={ICONS.main} onDone={done} still />);
  expect(screen.getByTestId('rak-splash')).toHaveAttribute('data-still', 'true');
  act(() => vi.advanceTimersByTime(STILL_MS));
  act(() => vi.advanceTimersByTime(0));
  expect(done).toHaveBeenCalledTimes(1);
});

test('the name reads on its colour', () => {
  expect(inkOn('#1f2a44')).toBe('#ffffff');
  expect(inkOn('#fbf3e4')).toBe('#1c1917');
});

test('mounting shows it once a session, and it takes itself away', () => {
  vi.useFakeTimers();
  const win = person();
  // The main app's icons are the starter's own icons.json, which .rak/icons.sh writes.
  expect(splashApp(win.location)).toMatchObject({ logo: '/icons/main/logo.svg' });
  let shown = false;
  act(() => {
    shown = mountSplash(document, win);
  });
  expect(shown).toBe(true);
  expect(document.getElementById('rak-splash')).not.toBeNull();
  expect(window.sessionStorage.getItem(SHOWN_KEY)).toBe('1');
  expect(mountSplash(document, win)).toBe(false);
  act(() => vi.advanceTimersByTime(SHOW_MS));
  act(() => vi.advanceTimersByTime(FADE_MS));
  act(() => vi.advanceTimersByTime(1));
  expect(document.getElementById('rak-splash')).toBeNull();
});
