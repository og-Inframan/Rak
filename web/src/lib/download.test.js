import { afterEach, describe, expect, it, vi } from 'vitest';
import { REVOKE_AFTER_MS, saveBlob } from './download.js';

const original = { create: URL.createObjectURL, revoke: URL.revokeObjectURL };

afterEach(() => {
  Object.defineProperty(URL, 'createObjectURL', { configurable: true, writable: true, value: original.create });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, writable: true, value: original.revoke });
});

describe('saving a fetched file', () => {
  it('presses a blob: link with the file name once, and lets the address go later', () => {
    vi.useFakeTimers();
    const create = vi.fn(() => 'blob:http://localhost/1');
    const revoke = vi.fn();
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, writable: true, value: create });
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, writable: true, value: revoke });
    const clicks = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click() {
      clicks.push({ href: this.href, download: this.download, rel: this.rel });
    });
    const blob = new Blob(['apk']);

    expect(saveBlob(blob, 'rosies-bakery-1.0.0.apk')).toBe('blob:http://localhost/1');
    expect(create).toHaveBeenCalledWith(blob);
    expect(clicks).toEqual([{ href: 'blob:http://localhost/1', download: 'rosies-bakery-1.0.0.apk', rel: 'noopener' }]);
    expect(document.querySelector('a[download]')).toBeNull();
    expect(revoke).not.toHaveBeenCalled();
    vi.advanceTimersByTime(REVOKE_AFTER_MS);
    expect(revoke).toHaveBeenCalledWith('blob:http://localhost/1');
  });
});
