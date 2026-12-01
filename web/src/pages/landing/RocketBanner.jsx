import { useState } from 'react';
import { Link } from 'react-router-dom';
import Icon from '../../components/Icon.jsx';
import { BANNER_UNTIL, FROM_ROCKET_PATH } from '../fromRocket.js';
import '../../styles/from-rocket.css';

/** Where a dismissed banner is remembered, in this browser. */
export const DISMISSED_KEY = 'rak-rocket-banner-dismissed';

/** Whether the banner shows: before BANNER_UNTIL, and not dismissed. */
export function rocketBannerShows(now = new Date(), dismissed = false) {
  if (dismissed) return false;
  const t = now instanceof Date ? now.getTime() : new Date(now).getTime();
  return Number.isFinite(t) && t < new Date(BANNER_UNTIL).getTime();
}

function readDismissed() {
  try {
    return localStorage.getItem(DISMISSED_KEY) === '1';
  } catch {
    return false;
  }
}

/**
 * The landing's December line: Rocket is closing, and here is how to move an
 * app from it. It shows until 2027 starts, and goes for good once dismissed.
 */
export default function RocketBanner({ now }) {
  const [dismissed, setDismissed] = useState(readDismissed);
  if (!rocketBannerShows(now ?? new Date(), dismissed)) return null;

  const dismiss = () => {
    setDismissed(true);
    try {
      localStorage.setItem(DISMISSED_KEY, '1');
    } catch {
      // Not remembered in this browser: it is gone for this visit.
    }
  };

  return (
    <aside className="rocket-banner" aria-label="Rocket is shutting down">
      <Link to={FROM_ROCKET_PATH} className="rocket-banner-link">
        <span className="rocket-banner-q">Rocket shutting down?</span>{' '}
        <span className="rocket-banner-go">
          Move your app to RAK
          <Icon name="arrowRight" size={16} />
        </span>
      </Link>
      <button type="button" className="rocket-banner-close" aria-label="Dismiss" onClick={dismiss}>
        <Icon name="x" size={16} />
      </button>
    </aside>
  );
}
