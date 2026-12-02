// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { word } from '../i18n/language.jsx';

// useUser's state is the module's: each test imports it afresh.
let mod;
beforeEach(async () => {
  vi.resetModules();
  mod = await import('./useUser.js');
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function respond(status, body) {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const asha = { id: 'u1', name: 'Asha Rao', email: 'asha@example.com', phone: '', picture: '' };

function Who({ label = 'who' }) {
  const { user, loading, error, signedIn } = mod.useUser();
  if (loading) return <p data-testid={label}>loading</p>;
  if (error) return <p data-testid={label}>{error}</p>;
  return <p data-testid={label}>{signedIn ? user.name : 'signed out'}</p>;
}

describe('useUser', () => {
  it('reads /api/auth/me once for every component', async () => {
    const fetch = vi.fn(async () => respond(200, asha));
    vi.stubGlobal('fetch', fetch);
    render(
      <>
        <Who label="a" />
        <Who label="b" />
      </>,
    );
    expect(screen.getByTestId('a').textContent).toBe('loading');
    await waitFor(() => expect(screen.getByTestId('a').textContent).toBe('Asha Rao'));
    expect(screen.getByTestId('b').textContent).toBe('Asha Rao');
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch.mock.calls[0][0]).toBe('/api/auth/me');
    expect(fetch.mock.calls[0][1].credentials).toBe('same-origin');
  });

  it('is signed out on a 401', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => respond(401, { error: 'You are not signed in.', code: 'signed_out' })));
    render(<Who />);
    await waitFor(() => expect(screen.getByTestId('who').textContent).toBe('signed out'));
  });

  it('says why it could not tell', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => respond(503, { error: 'Sign-in is not available right now.', code: 'unavailable' })));
    render(<Who />);
    await waitFor(() => expect(screen.getByTestId('who').textContent).toBe('Sign-in is not available right now.'));

    vi.stubGlobal('fetch', vi.fn(async () => {
      throw new TypeError('Failed to fetch');
    }));
    await act(() => mod.refreshUser());
    expect(screen.getByTestId('who').textContent).toBe(word('kit.offline'));
  });

  it('signs out everywhere', async () => {
    const fetch = vi.fn(async (url) => (url === '/api/auth/me' ? respond(200, asha) : new Response(null, { status: 204 })));
    vi.stubGlobal('fetch', fetch);
    function SignOut() {
      const { signOut } = mod.useUser();
      return <button onClick={() => signOut()}>Sign out</button>;
    }
    render(
      <>
        <Who />
        <SignOut />
      </>,
    );
    await waitFor(() => expect(screen.getByTestId('who').textContent).toBe('Asha Rao'));
    await act(async () => screen.getByRole('button', { name: 'Sign out' }).click());
    await waitFor(() => expect(screen.getByTestId('who').textContent).toBe('signed out'));
    const [url, init] = fetch.mock.calls[1];
    expect(url).toBe('/api/auth/logout');
    expect(init.method).toBe('POST');
  });

  it('rejects a sign-out that did not work with its sentence', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => respond(503, { error: 'Signing out did not work.', code: 'unavailable' })));
    await expect(mod.signOut()).rejects.toThrow('Signing out did not work.');
  });

  it('takes a user a sign-in answered without asking again', async () => {
    const fetch = vi.fn(async () => respond(401, {}));
    vi.stubGlobal('fetch', fetch);
    mod.setUser(asha);
    render(<Who />);
    expect(screen.getByTestId('who').textContent).toBe('Asha Rao');
    expect(fetch).not.toHaveBeenCalled();
  });
});
