import { afterEach, describe, expect, it, vi } from 'vitest';
import { HEIC_UNREADABLE, imageFiles, imageKind, imageProblem, prepareImage } from './images.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

const file = (name, type, size = 100) => new File([new Uint8Array(size)], name, { type });

describe('what an image is', () => {
  it('reads its kind by its type, else its name', () => {
    expect(imageKind(file('a.jpg', 'image/jpeg'))).toBe('jpeg');
    expect(imageKind(file('a', 'image/png'))).toBe('png');
    expect(imageKind(file('a.webp', ''))).toBe('webp');
    expect(imageKind(file('IMG_1234.HEIC', ''))).toBe('heic');
    expect(imageKind(file('a', 'image/heif'))).toBe('heic');
    expect(imageKind(file('a.pdf', 'application/pdf'))).toBe('');
  });

  it('says why a file is not taken', () => {
    expect(imageProblem(file('a.jpg', 'image/jpeg'))).toBeNull();
    expect(imageProblem(file('a.pdf', 'application/pdf'))).toMatch(/a\.pdf isn’t a photo RAK can take/);
    expect(imageProblem(file('a.jpg', 'image/jpeg', 0))).toMatch(/is empty/);
    expect(imageProblem(file('big.jpg', 'image/jpeg', 10 * 1024 * 1024 + 1))).toMatch(/big\.jpg is larger than 10 MB/);
  });

  it('keeps only the images of a paste or a drop', () => {
    const list = [file('a.png', 'image/png'), file('b.txt', 'text/plain'), file('c.heic', '')];
    expect(imageFiles(list).map((f) => f.name)).toEqual(['a.png', 'c.heic']);
    expect(imageFiles(null)).toEqual([]);
  });
});

describe('an image made ready to upload', () => {
  it('sends a file the browser cannot draw as it is, but a HEIC it cannot read is refused', async () => {
    vi.stubGlobal('createImageBitmap', undefined);
    const jpeg = file('a.jpg', 'image/jpeg');
    expect(await prepareImage(jpeg)).toBe(jpeg);
    await expect(prepareImage(file('a.heic', 'image/heic'))).rejects.toThrow(HEIC_UNREADABLE);
  });

  it('draws a large photo smaller, as a JPEG', async () => {
    const close = vi.fn();
    vi.stubGlobal('createImageBitmap', vi.fn(async () => ({ width: 4032, height: 3024, close })));
    const drawn = [];
    const original = document.createElement.bind(document);
    vi.spyOn(document, 'createElement').mockImplementation((tag) => {
      if (tag !== 'canvas') return original(tag);
      const canvas = { width: 0, height: 0 };
      canvas.getContext = () => ({ drawImage: (_b, x, y, w, h) => drawn.push([w, h]) });
      canvas.toBlob = (resolve, type) => resolve(new Blob([new Uint8Array(50)], { type }));
      return canvas;
    });
    const out = await prepareImage(file('IMG_1.jpg', 'image/jpeg', 4 * 1024 * 1024));
    expect(drawn).toEqual([[1568, 1176]]);
    expect(out.type).toBe('image/jpeg');
    expect(out.name).toBe('IMG_1.jpg');
    expect(close).toHaveBeenCalled();
    vi.restoreAllMocks();
  });

  it('keeps a logo a PNG, where it may be transparent', async () => {
    vi.stubGlobal('createImageBitmap', vi.fn(async () => ({ width: 3000, height: 1000, close() {} })));
    const original = document.createElement.bind(document);
    vi.spyOn(document, 'createElement').mockImplementation((tag) => {
      if (tag !== 'canvas') return original(tag);
      return {
        width: 0,
        height: 0,
        getContext: () => ({ drawImage() {} }),
        toBlob: (resolve, type) => resolve(new Blob([new Uint8Array(10)], { type })),
      };
    });
    const out = await prepareImage(file('logo.webp', 'image/webp', 3 * 1024 * 1024));
    expect(out.type).toBe('image/png');
    expect(out.name).toBe('logo.png');
    vi.restoreAllMocks();
  });
});
