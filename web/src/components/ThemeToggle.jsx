import { useState } from 'react';
import Icon from './Icon.jsx';

const KEY = 'rak-theme';
// RAK opens at night: the day market and the device's own choice are a person's to pick.
const ORDER = ['dark', 'light', 'system'];
const LABEL = { dark: 'Theme: night', light: 'Theme: day', system: 'Theme: match device' };
const NEXT_WORDS = { dark: 'night', light: 'day', system: 'match device' };
const ICON = { system: 'monitor', light: 'sun', dark: 'moon' };

function read() {
  try {
    const t = localStorage.getItem(KEY);
    return t === 'light' || t === 'system' ? t : 'dark';
  } catch {
    return 'dark';
  }
}

/** What a choice looks like now: "system" is the device's light or dark. */
function resolved(theme) {
  if (theme !== 'system') return theme;
  try {
    return window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  } catch {
    return 'dark';
  }
}

export function applyTheme(theme) {
  const root = document.documentElement;
  const look = resolved(theme);
  if (look === 'light') root.setAttribute('data-theme', 'light');
  else root.removeAttribute('data-theme');
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', look === 'light' ? '#f4efe6' : '#0b0b0d');
  try {
    if (theme === 'dark') localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, theme);
  } catch {
    /* storage refused: the choice lasts this page */
  }
}

/** Cycles night → day → match device. */
export default function ThemeToggle() {
  const [theme, setTheme] = useState(read);
  const next = ORDER[(ORDER.indexOf(theme) + 1) % ORDER.length];
  return (
    <button
      type="button"
      className="icon-btn"
      onClick={() => {
        applyTheme(next);
        setTheme(next);
      }}
      aria-label={`${LABEL[theme]}. Switch to ${NEXT_WORDS[next]}.`}
      title={LABEL[theme]}
    >
      <Icon name={ICON[theme]} size={18} />
    </button>
  );
}
