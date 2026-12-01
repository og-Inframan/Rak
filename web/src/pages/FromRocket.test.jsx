import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { USER, accountBody, json, mockFetch, plansBody, renderApp } from '../test/helpers.jsx';
import { resetWhatsAppConfig } from '../components/useWhatsAppConfig.js';
import { DESCRIPTION, TITLE, WhatYouGet, WhoFor, costAnswer, moverFAQ } from './FromRocket.jsx';
import { CUSTOM_DOMAINS, OFFER } from './fromRocket.js';

afterEach(() => {
  vi.unstubAllGlobals();
  resetWhatsAppConfig();
});

const signedOut = () => json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 });

function routes(overrides = {}) {
  return {
    'GET /api/me': signedOut(),
    'GET /api/auth/config': json({ google: true, dev_login: false }),
    'GET /api/plans': json(plansBody()),
    'GET /api/whatsapp/config': json({ available: false }),
    ...overrides,
  };
}

describe('Moving from Rocket?', () => {
  it('says Rocket’s dates, how to move in three steps, and signs people in to start', async () => {
    mockFetch(routes());
    renderApp('/from-rocket');

    const hero = within(await screen.findByRole('region', { name: 'Rocket is closing. Keep your app online.' }));
    expect(hero.getByText('Moving from Rocket?')).toBeInTheDocument();
    expect(hero.getByText(/stops building after Saturday 5 December 2026 and closes on 31 December 2026/)).toBeInTheDocument();
    // Sign-up leads to the projects, where a project's chat attaches the app.
    const google = await hero.findByRole('link', { name: 'Continue with Google' });
    expect(google).toHaveAttribute('href', '/api/auth/google/start?next=%2Fprojects');
    expect(hero.getByText(/RAK isn’t connected with Rocket/)).toBeInTheDocument();

    // The dates, each with its day.
    const dates = within(screen.getByRole('region', { name: 'What Rocket’s closing means' }));
    const items = dates.getAllByRole('listitem');
    expect(items.map((li) => li.querySelector('h3').textContent)).toEqual(['Building stops', 'Apps go offline']);
    expect(items[0].querySelector('time')).toHaveAttribute('datetime', '2026-12-05');
    expect(items[0]).toHaveTextContent('Saturday 5 December 2026 is the last day you can make or change an app on Rocket.');
    expect(items[1].querySelector('time')).toHaveAttribute('datetime', '2026-12-31');
    expect(items[1]).toHaveTextContent(/The apps it hosts go offline, custom domains included/);
    expect(dates.getByRole('link', { name: 'as reported by TechCrunch' })).toHaveAttribute(
      'href',
      expect.stringContaining('techcrunch.com/2026/11/29/rocket-an-indian-rival-to-lovable-and-replit-is-shutting-down'),
    );

    // The three steps, and what Adapt reads, said as it is.
    const steps = within(screen.getByRole('list', { name: 'How moving works' }));
    expect(steps.getAllByRole('listitem').map((li) => li.querySelector('h3').textContent)).toEqual([
      'Download your app from Rocket',
      'Attach it in RAK',
      'RAK builds it, and keeps it live',
    ]);
    const how = within(screen.getByRole('region', { name: 'How moving works' }));
    expect(how.getByText(/React, Next.js, Vue, plain HTML and the like/)).toBeInTheDocument();
    expect(how.getByText(/20 MB at most/)).toBeInTheDocument();
    expect(how.getByRole('link', { name: 'Write to us first' })).toHaveAttribute('href', expect.stringMatching(/^mailto:/));

    // The questions it promised.
    const faq = within(screen.getByRole('region', { name: 'Questions' }));
    for (const q of ['Does my data come too?', 'What does it cost?', 'How long does it take?']) {
      expect(faq.getByText(q)).toBeInTheDocument();
    }
    // The plans' numbers, once read.
    expect(await faq.findByText(/Pro \(₹1,760 \+ GST a month\) holds up to three apps/)).toBeInTheDocument();

    // The close asks again.
    const closing = within(screen.getByRole('region', { name: 'Don’t wait for the 31st.' }));
    expect(await closing.findByRole('link', { name: 'Continue with Google' })).toHaveAttribute(
      'href',
      '/api/auth/google/start?next=%2Fprojects',
    );
  });

  it('promises no domain and no offer while their switches are off', async () => {
    expect(CUSTOM_DOMAINS).toBe(false);
    expect(OFFER).toBe('');
    mockFetch(routes());
    const { container } = renderApp('/from-rocket');
    await screen.findByRole('region', { name: 'Rocket is closing. Keep your app online.' });
    const gives = within(screen.getByRole('region', { name: 'What RAK gives your app' }));
    expect(gives.queryByText('Your own domain')).not.toBeInTheDocument();
    expect(gives.getByText('Hosting included')).toBeInTheDocument();
    expect(gives.getByText('An Android app')).toBeInTheDocument();
    expect(gives.queryByText('On WhatsApp too')).not.toBeInTheDocument();
    expect(container.querySelector('.mover-offer')).toBeNull();
    // Nothing on the page says the person owns or gets the code, or keeps a domain.
    const words = document.body.textContent;
    expect(words).not.toMatch(/own (the|your) code|get your code|keep your domain/i);
  });

  it('sets the page’s title and description, and gives back what was there as it closes', async () => {
    const meta = document.createElement('meta');
    meta.setAttribute('name', 'description');
    meta.setAttribute('content', 'The landing’s description.');
    document.head.appendChild(meta);
    mockFetch(routes());
    const { unmount } = renderApp('/from-rocket');
    await screen.findByRole('region', { name: 'Rocket is closing. Keep your app online.' });
    expect(document.title).toBe(TITLE);
    expect(TITLE).toMatch(/Rocket\.new is shutting down/);
    expect(DESCRIPTION).toMatch(/Rocket\.new alternative/);
    expect(meta).toHaveAttribute('content', DESCRIPTION);
    expect(document.head.querySelector('meta[property="og:title"]')).toHaveAttribute('content', TITLE);
    expect(document.head.querySelector('meta[property="og:url"]').getAttribute('content')).toMatch(/\/from-rocket$/);
    unmount();
    expect(meta).toHaveAttribute('content', 'The landing’s description.');
    expect(document.head.querySelector('meta[property="og:title"]')).toBeNull();
    meta.remove();
  });

  it('says WhatsApp where RAK is on it', async () => {
    mockFetch(routes({ 'GET /api/whatsapp/config': json({ available: true, number: '+91 90000 00000', chat_url: 'https://wa.me/919000000000' }) }));
    renderApp('/from-rocket');
    const gives = within(await screen.findByRole('region', { name: 'What RAK gives your app' }));
    expect(await gives.findByText('On WhatsApp too')).toBeInTheDocument();
    const who = within(screen.getByRole('region', { name: 'Live, half-built, or a client’s' }));
    expect(who.getByText(/in Hindi or English, or on WhatsApp\./)).toBeInTheDocument();
  });

  it('takes someone signed in to their projects', async () => {
    mockFetch(
      routes({
        'GET /api/me': json({ user: USER }),
        'GET /api/account': json(accountBody()),
      }),
    );
    renderApp('/from-rocket');
    const hero = within(await screen.findByRole('region', { name: 'Rocket is closing. Keep your app online.' }));
    expect(await hero.findByRole('link', { name: 'Start a project' })).toHaveAttribute('href', '/projects');
    expect(hero.queryByRole('link', { name: 'Continue with Google' })).not.toBeInTheDocument();
  });

  it('is at /moving-from-rocket too', async () => {
    mockFetch(routes());
    renderApp('/moving-from-rocket');
    await screen.findByRole('region', { name: 'Rocket is closing. Keep your app online.' });
    expect(screen.getByTestId('location')).toHaveTextContent('/from-rocket');
  });

  it('opens an answer under its question, and links the steps from the hero', async () => {
    mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/from-rocket');
    const faq = within(await screen.findByRole('region', { name: 'Questions' }));
    // An answer opens under its question.
    await user.click(faq.getByText('Does my data come too?'));
    expect(faq.getByText(/export it as CSV.*Bring your data.*code sent to their phone, or with Google/)).toBeVisible();
    // The steps link from the hero.
    expect(screen.getByRole('link', { name: /How moving works/ })).toHaveAttribute('href', '#how');
  });
});

describe('its switches', () => {
  it('lists a domain once CUSTOM_DOMAINS is on, and answers yes', () => {
    render(<WhatYouGet customDomains />);
    expect(screen.getByText('Your own domain')).toBeInTheDocument();
    expect(moverFAQ({ customDomains: true }).find((f) => f.q === 'Can I keep my own domain?').a).toMatch(/^Yes\./);
    expect(moverFAQ({ customDomains: false }).find((f) => f.q === 'Can I keep my own domain?').a).toMatch(/^Not yet\./);
  });

  it('shows an offer once OFFER is set', async () => {
    mockFetch(routes());
    const { default: FromRocket } = await import('./FromRocket.jsx');
    const { AuthProvider } = await import('../auth/AuthContext.jsx');
    render(
      <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
        <AuthProvider>
          <FromRocket offer="A month of Go Live on us when you move." />
        </AuthProvider>
      </MemoryRouter>,
    );
    expect(await screen.findByText('A month of Go Live on us when you move.')).toBeInTheDocument();
  });

  it('says how many apps Pro holds only from the plans', () => {
    render(<WhoFor plans={null} />);
    expect(screen.getByText(/One account on Pro holds more than one app/)).toBeInTheDocument();
    expect(costAnswer(null)).not.toMatch(/₹/);
    expect(costAnswer(plansBody())).toMatch(/Go Live \(₹499 \+ GST a month\) keeps one app always on/);
  });
});
