import { useEffect, useState } from 'react';
import { getWhatsAppConfig } from '../api/whatsapp.js';

// One read a page load: every place that says "build on WhatsApp" asks the
// same question.
let pending = null;

/** Forgets the read (tests). */
export function resetWhatsAppConfig() {
  pending = null;
}

/**
 * RAK's WhatsApp, for anyone: {number, chatURL} once RAK is on WhatsApp,
 * null while it is read, where it is not, or where it could not be read
 * (nothing is said of WhatsApp then).
 */
export default function useWhatsAppConfig() {
  const [config, setConfig] = useState(null);
  useEffect(() => {
    let live = true;
    if (!pending) {
      pending = getWhatsAppConfig().catch(() => {
        pending = null;
        return { available: false };
      });
    }
    pending.then((c) => {
      if (live && c.available && c.chatURL) setConfig(c);
    });
    return () => {
      live = false;
    };
  }, []);
  return config;
}
