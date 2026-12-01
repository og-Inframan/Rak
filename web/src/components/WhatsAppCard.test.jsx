import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch } from '../test/helpers.jsx';
import WhatsAppCard, { LINK_POLL_MS } from './WhatsAppCard.jsx';

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const status = (over = {}) => json({ available: true, number: '+919000000001', linked: null, whatsapp_only: false, ...over });
const linked = { number: '+91 ••••• •3210', updates: true, linked_at: '2026-11-28T10:00:00Z' };

describe('the account page’s WhatsApp', () => {
  it('connects with a link that opens a chat with the code typed in, and sees the number arrive', async () => {
    let n = 0;
    const { calls } = mockFetch({
      'GET /api/whatsapp': () => (n++ < 2 ? status() : status({ linked })),
      'POST /api/whatsapp/link': json(
        {
          code: 'RAK-ABCDE23456',
          url: 'https://wa.me/919000000001?text=Connect%20my%20RAK%20account%3A%20RAK-ABCDE23456',
          number: '+919000000001',
          expires_at: new Date(Date.now() + 10 * 60e3).toISOString(),
        },
        { status: 201 },
      ),
    });
    const user = userEvent.setup();
    render(<WhatsAppCard />);
    const card = within(await screen.findByRole('region', { name: 'Chat with RAK on WhatsApp' }));
    await user.click(card.getByRole('button', { name: 'Connect WhatsApp' }));
    const open = await card.findByRole('link', { name: 'Open WhatsApp' });
    expect(open).toHaveAttribute('href', expect.stringContaining('https://wa.me/919000000001?text='));
    expect(open).toHaveAttribute('target', '_blank');
    expect(card.getByText('RAK-ABCDE23456')).toBeInTheDocument();
    const post = calls.find((c) => c.method === 'POST');
    expect(post.headers.get('X-RAK')).toBe('1');

    // The page looks again until the number has arrived.
    expect(await screen.findByRole('region', { name: 'You chat with RAK on WhatsApp' }, { timeout: LINK_POLL_MS * 3 })).toBeInTheDocument();
    expect(screen.getByText('+91 ••••• •3210')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open the chat' })).toHaveAttribute('href', 'https://wa.me/919000000001');
  }, 15000);

  it('disconnects after asking, and keeps an account made on WhatsApp connected', async () => {
    let gone = false;
    const { calls } = mockFetch({
      'GET /api/whatsapp': () => (gone ? status() : status({ linked })),
      'DELETE /api/whatsapp/link': () => {
        gone = true;
        return new Response(null, { status: 204 });
      },
    });
    const user = userEvent.setup();
    const { unmount } = render(<WhatsAppCard />);
    await user.click(await screen.findByRole('button', { name: 'Disconnect' }));
    const dialog = within(screen.getByRole('dialog', { name: 'Disconnect WhatsApp?' }));
    await user.click(dialog.getByRole('button', { name: 'Disconnect' }));
    expect(await screen.findByRole('button', { name: 'Connect WhatsApp' })).toBeInTheDocument();
    expect(calls.some((c) => c.method === 'DELETE')).toBe(true);
    unmount();

    mockFetch({ 'GET /api/whatsapp': status({ linked, whatsapp_only: true }) });
    render(<WhatsAppCard />);
    expect(await screen.findByText(/its number stays connected/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Disconnect' })).toBeNull();
  });

  it('says the updates are paused, and shows nothing where RAK is not on WhatsApp', async () => {
    mockFetch({ 'GET /api/whatsapp': status({ linked: { ...linked, updates: false } }) });
    const { unmount } = render(<WhatsAppCard />);
    expect(await screen.findByText(/You paused the updates there/)).toBeInTheDocument();
    unmount();

    mockFetch({ 'GET /api/whatsapp': status({ available: false }) });
    const { container } = render(<WhatsAppCard />);
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });

  it('a card that does not load says so, with Try again', async () => {
    let n = 0;
    mockFetch({
      'GET /api/whatsapp': () => (n++ < 1 ? json({ error: 'RAK is restarting.' }, { status: 503 }) : status()),
    });
    const user = userEvent.setup();
    render(<WhatsAppCard />);
    expect(await screen.findByRole('alert')).toHaveTextContent('RAK is restarting.');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('button', { name: 'Connect WhatsApp' })).toBeInTheDocument();
  });

  it('a link that has run out offers a new one', async () => {
    mockFetch({
      'GET /api/whatsapp': status(),
      'POST /api/whatsapp/link': json(
        { code: 'RAK-ABCDE23456', url: 'https://wa.me/919000000001', number: '+919000000001', expires_at: new Date(Date.now() - 1000).toISOString() },
        { status: 201 },
      ),
    });
    const user = userEvent.setup();
    render(<WhatsAppCard />);
    await user.click(await screen.findByRole('button', { name: 'Connect WhatsApp' }));
    expect(await screen.findByRole('button', { name: 'Make a new link' }, { timeout: LINK_POLL_MS * 2 })).toBeInTheDocument();
  }, 10000);
});
