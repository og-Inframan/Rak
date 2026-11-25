import { useState } from 'react';
import Icon from './Icon.jsx';

const KEY = 'rak-theme';
const ORDER = ['system', 'light', 'dark'];
const LABEL = { system: 'Theme: match device', light: 'Theme: light', dark: 'Theme: dark' };
const ICON = { system: 'monitor', light: 'sun', dark: 'moon' };

function read() {
  try {
    const t = localStorage.getItem(KEY);
    return t === 'light' || t === 'dark' ? t : 'system';
  } catch {
    return 'system';
  }
}

export function applyTheme(theme) {
  const root = document.documentElement;
  if (theme === 'light' || theme === 'dark') root.setAttribute('data-theme', theme);
  else root.removeAttribute('data-theme');
  try {
    if (theme === 'system') localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, theme);
  } catch {
    /* storage refused: the choice lasts this page */
  }
}

/** Cycles device → light → dark. */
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
      aria-label={`${LABEL[theme]}. Switch to ${next === 'system' ? 'match device' : next}.`}
      title={LABEL[theme]}
    >
      <Icon name={ICON[theme]} size={18} />
    </button>
  );
}
