// Saving a file the page fetched (an Android app's APK or AAB): a blob: link
// with the file's name, pressed once. The browser saves it as any download.

/** How long the blob: address is kept after the click, for a slow save to read it. */
export const REVOKE_AFTER_MS = 60_000;

/**
 * Saves `blob` as `filename`. Returns the blob: address it made, which is let
 * go of a minute later.
 */
export function saveBlob(blob, filename) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.rel = 'noopener';
  a.hidden = true;
  document.body.appendChild(a);
  try {
    a.click();
  } finally {
    a.remove();
    setTimeout(() => URL.revokeObjectURL?.(url), REVOKE_AFTER_MS);
  }
  return url;
}
