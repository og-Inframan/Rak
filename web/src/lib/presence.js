// The project's page says when it is in front of the customer
// (docs/plans/live-build/R4.md): a beat every 30 seconds while they are
// looking at it (the tab visible and its window focused, as R3's moments
// read it), and a word as it goes to the background or closes. A moment the
// customer sees on the page is not pinged or emailed too; one they miss is,
// and the page then leaves its own ping to RAK's push (lib/push.js).

import { useEffect } from 'react';
import { getNotifications, sayPresence } from '../api/notifications.js';

export const BEAT_MS = 30000;

let wanted = null;

/**
 * Whether RAK sends anything the beats are for (pings or emails): asked once
 * a page, and no beat where it can't be read.
 */
function beatsWanted() {
  if (!wanted) {
    wanted = getNotifications()
      .then((n) => n.push.available || n.email.available)
      .catch(() => {
        wanted = null;
        return false;
      });
  }
  return wanted;
}

/** For tests: asked again. */
export function resetPresenceForTests() {
  wanted = null;
}

/** Beats for the project while the page shows it. */
export function usePresence(projectId) {
  useEffect(() => {
    if (!projectId || typeof document === 'undefined') return undefined;
    let timer = null;
    const say = (visible) => {
      sayPresence(projectId, visible).catch(() => {});
    };
    const start = () => {
      if (timer) return;
      say(true);
      timer = setInterval(() => say(true), BEAT_MS);
    };
    const stop = (tell) => {
      if (timer) clearInterval(timer);
      timer = null;
      if (tell) say(false);
    };
    const looking = () =>
      document.visibilityState !== 'hidden' && (typeof document.hasFocus !== 'function' || document.hasFocus());
    const onVisibility = () => (looking() ? start() : stop(true));
    const onHide = () => stop(true);
    let on = false;
    let gone = false;
    beatsWanted().then((yes) => {
      if (!yes || gone) return;
      on = true;
      if (looking()) start();
      document.addEventListener('visibilitychange', onVisibility);
      window.addEventListener('focus', onVisibility);
      window.addEventListener('blur', onHide);
      window.addEventListener('pagehide', onHide);
    });
    return () => {
      gone = true;
      if (!on) return;
      document.removeEventListener('visibilitychange', onVisibility);
      window.removeEventListener('focus', onVisibility);
      window.removeEventListener('blur', onHide);
      window.removeEventListener('pagehide', onHide);
      stop(true);
    };
  }, [projectId]);
}
