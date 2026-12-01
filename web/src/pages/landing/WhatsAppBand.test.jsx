import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { json, mockFetch } from '../../test/helpers.jsx';
import { resetWhatsAppConfig } from '../../components/useWhatsAppConfig.js';
import WhatsAppStrip from '../../components/WhatsAppStrip.jsx';
import WhatsAppBand, { WhatsAppFooterLink, WhatsAppHeroLink } from './WhatsAppBand.jsx';

const ON = json({ available: true, number: '+919876543210', chat_url: 'https://wa.me/919876543210' });
const CHAT = 'https://wa.me/919876543210?text=Hi%20RAK!%20I%20would%20like%20an%20app%20for%20my%20business.';

function renderAll() {
  return render(
    <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <WhatsAppHeroLink />
      <WhatsAppBand />
      <WhatsAppFooterLink />
      <WhatsAppStrip />
    </MemoryRouter>,
  );
}

beforeEach(() => {
  resetWhatsAppConfig();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('build on WhatsApp', () => {
  it('opens a chat with RAK from the landing, the hero and the projects page, once RAK is on WhatsApp', async () => {
    const { calls } = mockFetch({ 'GET /api/whatsapp/config': ON });
    renderAll();
    const band = within(await screen.findByRole('region', { name: 'Build your app right from WhatsApp' }));
    expect(band.getByRole('link', { name: 'Message RAK on WhatsApp' })).toHaveAttribute('href', CHAT);
    expect(band.getByText('+919876543210')).toBeInTheDocument();
    expect(band.getAllByRole('listitem').map((li) => li.querySelector('strong').textContent)).toEqual([
      'Message RAK',
      'Tap Build it',
      'Hear when it is live',
    ]);
    expect(screen.getByRole('link', { name: 'Or build it on WhatsApp' })).toHaveAttribute('href', CHAT);
    expect(screen.getByRole('link', { name: 'Build on WhatsApp' })).toHaveAttribute('href', '#whatsapp');
    const strip = within(screen.getByRole('complementary', { name: 'Build your apps right from WhatsApp' }));
    expect(strip.getByRole('link', { name: 'Open WhatsApp' })).toHaveAttribute('href', CHAT);
    expect(strip.getByRole('link', { name: 'Connect your number' })).toHaveAttribute('href', '/account#whatsapp');
    // Every place asks once a page load.
    expect(calls.filter((c) => c.url === '/api/whatsapp/config')).toHaveLength(1);
    // Each link opens WhatsApp apart from RAK.
    for (const a of screen.getAllByRole('link').filter((l) => l.getAttribute('href') === CHAT)) {
      expect(a).toHaveAttribute('target', '_blank');
      expect(a).toHaveAttribute('rel', 'noopener noreferrer');
    }
  });

  it('says nothing of WhatsApp while RAK is not on it', async () => {
    const { calls } = mockFetch({ 'GET /api/whatsapp/config': json({ available: false }) });
    const { container } = renderAll();
    await waitFor(() => expect(calls).toHaveLength(1));
    await new Promise((r) => setTimeout(r, 0));
    expect(container).toBeEmptyDOMElement();
  });

  it('says nothing of WhatsApp where it could not be read', async () => {
    const { calls } = mockFetch({ 'GET /api/whatsapp/config': json({ error: 'down' }, { status: 503 }) });
    const { container } = renderAll();
    await waitFor(() => expect(calls.length).toBeGreaterThan(0));
    await new Promise((r) => setTimeout(r, 0));
    expect(container).toBeEmptyDOMElement();
  });
});
