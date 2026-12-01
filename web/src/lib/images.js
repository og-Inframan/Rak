// Images a customer attaches in the chat: what is taken, and each made ready
// in the browser before it is uploaded. A phone's photo is several megabytes
// and many megapixels: where the browser can read it, it is drawn smaller
// (IMAGE_MAX_SIDE on its longest side, which is all RAK keeps) and sent as a
// JPEG, or a PNG where it may have transparency, so the upload is quick on a
// phone's connection. A HEIC (an iPhone's photo) is turned into a JPEG where
// the browser reads it. Drawing it on a canvas also leaves its EXIF behind;
// RAK writes every image again either way, so nothing of a file but its
// pixels is ever kept.

import { MAX_IMAGE_BYTES } from '../api/rak.js';

/** The longest side RAK keeps an image at (web.ImageMaxSide). */
export const IMAGE_MAX_SIDE = 1568;

/** What the file picker offers: any image, so a phone offers its camera and its gallery. */
export const IMAGE_ACCEPT = 'image/*';

/** A file small enough is sent as it is, where it needs no smaller drawing. */
const SEND_AS_IS_BYTES = 1.5 * 1024 * 1024;

/** The kind of image a file is, by its type or else its name: jpeg, png, webp, gif or heic; '' for none RAK takes. */
export function imageKind(file) {
  const type = String(file?.type || '').toLowerCase();
  const name = String(file?.name || '').toLowerCase();
  if (type === 'image/jpeg' || type === 'image/jpg' || type === 'image/pjpeg' || /\.(jpe?g|jfif)$/.test(name)) return 'jpeg';
  if (type === 'image/png' || /\.png$/.test(name)) return 'png';
  if (type === 'image/webp' || /\.webp$/.test(name)) return 'webp';
  if (type === 'image/gif' || /\.gif$/.test(name)) return 'gif';
  if (type === 'image/heic' || type === 'image/heif' || /\.(heic|heif)$/.test(name)) return 'heic';
  return '';
}

const megabytes = (n) => `${Math.round(n / (1024 * 1024))} MB`;

/** Why a file is not taken, in a sentence; null where it is. */
export function imageProblem(file) {
  if (!file) return 'No file was chosen.';
  const name = file.name || 'That file';
  if (!imageKind(file)) return `${name} isn’t a photo RAK can take. Choose a JPEG, PNG, WebP or HEIC.`;
  if (!file.size) return `${name} is empty. Choose it again.`;
  if (file.size > MAX_IMAGE_BYTES) return `${name} is larger than ${megabytes(MAX_IMAGE_BYTES)}. Choose a smaller one, or a screenshot of it.`;
  return null;
}

/** The browser could not read a HEIC: what the customer is told. */
export const HEIC_UNREADABLE =
  'This browser can’t read HEIC photos. Choose the photo as a JPEG, or take a screenshot of it and attach that.';

/** A file's name with the extension of type. */
function renamed(name, type) {
  const base = String(name || 'photo').replace(/\.[^.]*$/, '') || 'photo';
  return `${base}.${type === 'image/png' ? 'png' : 'jpg'}`;
}

/** The file decoded, upright as its EXIF says; null where the browser cannot. */
async function decode(file) {
  if (typeof createImageBitmap !== 'function') return null;
  try {
    return await createImageBitmap(file, { imageOrientation: 'from-image' });
  } catch {
    try {
      return await createImageBitmap(file);
    } catch {
      return null;
    }
  }
}

/**
 * The file as it is uploaded: drawn smaller where it is larger than RAK
 * keeps, or is a HEIC, or heavy; else the file itself. A HEIC the browser
 * cannot read is refused (HEIC_UNREADABLE); any other file the browser
 * cannot draw is sent as it is, for RAK to read.
 * @param {File} file
 * @returns {Promise<File>}
 */
export async function prepareImage(file, { maxSide = IMAGE_MAX_SIDE } = {}) {
  const kind = imageKind(file);
  const bitmap = await decode(file);
  const refuse = () => {
    throw new Error(HEIC_UNREADABLE);
  };
  if (!bitmap) return kind === 'heic' ? refuse() : file;
  try {
    const { width, height } = bitmap;
    if (!width || !height) return kind === 'heic' ? refuse() : file;
    const scale = Math.min(1, maxSide / Math.max(width, height));
    if (scale === 1 && kind !== 'heic' && file.size <= SEND_AS_IS_BYTES) return file;
    const canvas = document.createElement('canvas');
    canvas.width = Math.max(1, Math.round(width * scale));
    canvas.height = Math.max(1, Math.round(height * scale));
    const ctx = canvas.getContext?.('2d');
    if (!ctx) return kind === 'heic' ? refuse() : file;
    ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    // A PNG, a WebP or a GIF may have transparency (a logo): kept as a PNG.
    const type = kind === 'jpeg' || kind === 'heic' ? 'image/jpeg' : 'image/png';
    const blob = await new Promise((resolve) => {
      try {
        canvas.toBlob(resolve, type, 0.85);
      } catch {
        resolve(null);
      }
    });
    if (!blob) return kind === 'heic' ? refuse() : file;
    if (kind !== 'heic' && blob.size >= file.size && scale === 1) return file;
    return new File([blob], renamed(file.name, type), { type });
  } finally {
    bitmap.close?.();
  }
}

/** Images among a paste's or a drop's files. */
export function imageFiles(list) {
  return Array.from(list ?? []).filter((f) => f && (String(f.type).startsWith('image/') || imageKind(f)));
}
