import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import { USER, accountBody, json, mockFetch, plansBody, renderApp } from '../test/helpers.jsx';

afterEach(() => vi.unstubAllGlobals());

const TOKEN = 'abcDEF_123-xyz';

describe('a sign-in link from the WhatsApp chat', () => {
  it('signs in once, takes the token off the address, and opens where the chat pointed', async () => {
    let signedIn = false;
    const { calls } = mockFetch({
      'GET /api/me': () => (signedIn ? json({ user: USER }) : json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 })),
      'POST /api/whatsapp/signin': () => {
        signedIn = true;
        return json({ next: '/account', user: USER });
      },
      'GET /api/account': json(accountBody()),
      'GET /api/plans': json(plansBody()),
      'GET /api/projects': json({ projects: [] }),
    });
    renderApp(`/signin/whatsapp?token=${TOKEN}`);
    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent(/^\/account$/));
    const posts = calls.filter((c) => c.method === 'POST' && c.url === '/api/whatsapp/signin');
    expect(posts).toHaveLength(1);
    expect(posts[0].body).toEqual({ token: TOKEN });
    expect(posts[0].headers.get('X-RAK')).toBe('1');
    // The sign-in was asked after who is signed in was read.
    expect(calls.findIndex((c) => c.url === '/api/me')).toBeLessThan(calls.indexOf(posts[0]));
    expect(await screen.findByRole('heading', { level: 1, name: 'Your plan and credits' })).toBeInTheDocument();
  });

  it('a link that ran out says how to get a new one', async () => {
    mockFetch({
      'GET /api/me': json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 }),
      'POST /api/whatsapp/signin': json(
        { error: 'This link has run out or was used already. Send web to RAK on WhatsApp for a new one.', code: 'link_expired' },
        { status: 410 },
      ),
    });
    renderApp(`/signin/whatsapp?token=${TOKEN}`);
    expect(await screen.findByRole('heading', { level: 1, name: 'This link didn’t sign you in' })).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('This link has run out or was used already.');
    expect(screen.getByTestId('location')).toHaveTextContent(/^\/signin\/whatsapp$/);
    expect(screen.getByRole('link', { name: 'Sign in another way' })).toHaveAttribute('href', '/signin');
  });

  it('a link with no token says so, and asks nothing', async () => {
    const { calls } = mockFetch({ 'GET /api/me': json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 }) });
    renderApp('/signin/whatsapp');
    expect(await screen.findByRole('alert')).toHaveTextContent('missing its code');
    expect(calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('the sign-in page says how to sign in from WhatsApp, where RAK is there', async () => {
    mockFetch({
      'GET /api/me': json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 }),
      'GET /api/whatsapp/config': json({ available: true, number: '+919000000001', chat_url: 'https://wa.me/919000000001' }),
    });
    renderApp('/signin');
    expect(await screen.findByText(/Made your account on WhatsApp\?/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'on WhatsApp' })).toHaveAttribute('href', 'https://wa.me/919000000001');
  });
});
