import { renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { json, mockFetch } from '../test/helpers.jsx';
import { resetPresenceForTests, usePresence } from './presence.js';

const on = { push: { available: true, devices: 0 }, email: { available: false, on: false } };

beforeEach(() => {
  resetPresenceForTests();
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
});

describe('the project page’s presence', () => {
  it('beats while the page is in front, and says when it goes', async () => {
    const { calls } = mockFetch({
      'GET /api/notifications': () => json(on),
      'POST /api/projects/p1/presence': () => new Response(null, { status: 204 }),
    });
    const { unmount } = renderHook(() => usePresence('p1'));
    await waitFor(() => expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1));
    const beat = calls.find((c) => c.method === 'POST');
    expect(beat.body).toEqual({ visible: true });
    expect(beat.init.keepalive).toBe(true);
    // The window behind another: not looking, so RAK may ping.
    window.dispatchEvent(new Event('blur'));
    await waitFor(() => expect(calls.filter((c) => c.method === 'POST')).toHaveLength(2));
    expect(calls.filter((c) => c.method === 'POST')[1].body).toEqual({ visible: false });
    window.dispatchEvent(new Event('focus'));
    await waitFor(() => expect(calls.filter((c) => c.method === 'POST')).toHaveLength(3));
    unmount();
    await waitFor(() => expect(calls.filter((c) => c.method === 'POST')).toHaveLength(4));
    expect(calls.filter((c) => c.method === 'POST')[3].body).toEqual({ visible: false });
    vi.restoreAllMocks();
  });

  it('beats not at all where RAK sends nothing', async () => {
    const { calls } = mockFetch({
      'GET /api/notifications': () => json({ push: { available: false }, email: { available: false } }),
    });
    const { unmount } = renderHook(() => usePresence('p1'));
    await new Promise((r) => setTimeout(r, 20));
    unmount();
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0);
  });
});
