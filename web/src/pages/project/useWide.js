import { useEffect, useState } from 'react';

/**
 * From this width the project page is a desktop's: its sections in a side
 * bar and the chat docked beside them. Narrower, a phone's: a home screen of
 * tiles, each section a screen of its own, and the chat behind a button.
 * project-home.css breaks at the same width.
 */
export const WIDE_QUERY = '(min-width: 960px)';

function query() {
  try {
    return window.matchMedia?.(WIDE_QUERY) ?? null;
  } catch {
    return null;
  }
}

/** Whether the screen is a desktop's (WIDE_QUERY); a browser that can't say is taken for one. */
export default function useWide() {
  const [wide, setWide] = useState(() => query()?.matches ?? true);
  useEffect(() => {
    const m = query();
    if (!m) return undefined;
    const on = () => setWide(Boolean(m.matches));
    on();
    if (m.addEventListener) {
      m.addEventListener('change', on);
      return () => m.removeEventListener('change', on);
    }
    m.addListener?.(on);
    return () => m.removeListener?.(on);
  }, []);
  return wide;
}
