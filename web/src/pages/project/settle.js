import { useEffect } from 'react';

// What arrives in the conversation is set down with weight: from a little
// below, out of a soft blur, slowly. Only what is new arrives so. The page
// draws the same words again in a few places (the answer written as it
// streams, then kept; a message shown while it is sent, then saved; a card
// made during an answer, then moved into the transcript); those are the same
// words, and do not arrive a second time. A whole transcript read at once is
// simply there.

const SETTLE = [
  { opacity: 0, transform: 'translateY(14px)', filter: 'blur(6px)' },
  { opacity: 1, transform: 'none', filter: 'blur(0)' },
];
const TIMING = { duration: 760, easing: 'cubic-bezier(0.16, 1, 0.3, 1)' };

/** What an item of the log says: the same for the item drawn again. */
function wordsOf(el) {
  const body = el.querySelector('.msg-bubble, .notice-text, .msg-body');
  return (body ?? el).textContent.trim();
}

function reduced() {
  try {
    return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
  } catch {
    return false;
  }
}

/** Settles each new item of the log `ref` holds as it arrives. */
export function useSettleIn(ref) {
  useEffect(() => {
    const log = ref.current;
    if (!log || typeof MutationObserver === 'undefined') return undefined;
    const seen = new Set();
    const remember = (el) => {
      const words = wordsOf(el);
      if (words) seen.add(words);
    };
    for (const el of log.children) remember(el);

    const observer = new MutationObserver((records) => {
      const added = [];
      for (const record of records) {
        // What goes is remembered as it was last drawn: its words come back in its place.
        record.removedNodes.forEach((node) => {
          if (node.nodeType === 1) remember(node);
        });
        record.addedNodes.forEach((node) => {
          if (node.nodeType === 1 && node.matches('.msg')) added.push(node);
        });
      }
      // The transcript read at once: there, not arriving.
      if (added.length > 3) {
        added.forEach(remember);
        return;
      }
      for (const el of added) {
        // The answer being written arrives once, and is remembered as it ends.
        const streaming = el.getAttribute('aria-busy') === 'true';
        const words = wordsOf(el);
        if (!streaming) {
          if (words && seen.has(words)) continue;
          if (words) seen.add(words);
        }
        if (reduced() || typeof el.animate !== 'function') continue;
        el.animate(SETTLE, TIMING);
      }
    });
    observer.observe(log, { childList: true });
    return () => observer.disconnect();
  }, [ref]);
}
