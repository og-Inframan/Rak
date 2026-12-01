import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, json, message, mockFetch, project, renderApp } from '../../test/helpers.jsx';
import { momentOfNotice } from '../../lib/notify.js';
import { howWords, screensOf, WalkthroughScreens } from '../../components/Walkthrough.jsx';
import { noticeWords } from './Notice.jsx';

// The app's walkthrough on the project's page (api/internal/web/
// walkthrough.go): its Walkthrough card, and a live note's way to what
// changed, screen by screen, with its pictures.

afterEach(() => {
  vi.unstubAllGlobals();
});

const LIVE = 'https://web-rosies-bakery.prod-802407c6.inframan.live';
const IMG = '/api/projects/p1/walkthrough/images';

const WALKTHROUGH = {
  version: 2,
  commit_sha: 'abc123',
  created_at: '2026-11-30T09:00:00Z',
  screens: 3,
  sections: [
    {
      id: 'app',
      title: 'Shop',
      start: '/',
      screens: [
        { id: 'home', title: 'Home', say: 'What a customer sees first.', how: ['Open the app'], url_path: '/', image_url: `${IMG}/3`, thumb_url: `${IMG}/3?size=thumb` },
      ],
    },
    {
      id: 'admin',
      title: 'Admin',
      start: '/admin',
      screens: [
        { id: 'admin-home', title: 'Admin', say: 'Your admin: a tile a list.', how: ['Open /admin'], url_path: '/admin', image_url: `${IMG}/4`, thumb_url: `${IMG}/4?size=thumb` },
        { id: 'partners', title: 'Partner accounts', say: 'Every partner who signed up.', how: ['Open /admin', 'Tap Partner accounts'], url_path: '/admin/c/partner_accounts' },
      ],
    },
  ],
};

const GUIDE = '1. Admin: Open /admin. Your admin: a tile a list.\n2. Partner accounts: Tap Partner accounts. Every partner who signed up.';
const CHANGE_LIVE = `Your change is live: ${LIVE}. Where to find it: /admin → Partner accounts.\n\n${GUIDE}`;

function liveNote(id, text, data = {}) {
  return message(id, {
    kind: 'notice',
    text,
    data: { event: 'change_live', build_id: 'b2', build_kind: 'change', url: LIVE, sentence: text, ...data },
  });
}

function routes({ walkthrough = null, messages = [] } = {}) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': json({ project: project({ status: 'live', live_url: LIVE }), builds: [] }),
    'GET /api/projects/p1/messages': (call) => {
      const q = new URL(call.url, 'http://rak.test').searchParams;
      return q.has('after') || q.has('kind') ? json({ messages: [], more: false }) : json({ messages });
    },
    'GET /api/projects/p1/imports': json({ can_import: true, why: '', import: null }),
    'GET /api/projects/p1/walkthrough': json({ walkthrough }),
  };
}

const card = () => screen.findByRole('region', { name: 'Walkthrough' });

describe("the project's Walkthrough", () => {
  it('says when it comes, before the app has one', async () => {
    mockFetch(routes());
    renderApp('/projects/p1/walkthrough');
    const c = within(await card());
    expect(await c.findByText(/It appears here when your app’s next change goes live/)).toBeInTheDocument();
    expect(c.queryByRole('button')).not.toBeInTheDocument();
  });

  it('shows every screen by its part of the app, and one larger with the way to it', async () => {
    mockFetch(routes({ walkthrough: WALKTHROUGH }));
    const user = userEvent.setup();
    renderApp('/projects/p1/walkthrough');
    const c = within(await card());
    const admin = within(await c.findByRole('region', { name: 'Admin' }));
    expect(within(c.getByRole('region', { name: 'Shop' })).getByText('Home')).toBeInTheDocument();
    const partners = admin.getByRole('button', { name: /Partner accounts/ });
    expect(partners).toHaveTextContent('Open /admin → Tap Partner accounts');
    expect(admin.getByRole('button', { name: /^Admin/ }).querySelector('img')).toHaveAttribute('src', `${IMG}/4?size=thumb`);

    await user.click(admin.getByRole('button', { name: /^Admin/ }));
    const dialog = within(screen.getByRole('dialog', { name: 'Admin' }));
    expect(dialog.getByRole('img', { name: 'Admin, as it looks' })).toHaveAttribute('src', `${IMG}/4`);
    expect(dialog.getByText('Your admin: a tile a list.')).toBeInTheDocument();
    expect(dialog.getByText('Screen 2 of 3')).toBeInTheDocument();
    await user.click(dialog.getByRole('button', { name: 'Next screen' }));
    const next = within(screen.getByRole('dialog', { name: 'Partner accounts' }));
    expect(next.getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Open /admin', 'Tap Partner accounts']);
    expect(next.getByText('No picture of this screen yet.')).toBeInTheDocument();
    expect(next.getByText('/admin/c/partner_accounts')).toBeInTheDocument();
  });

  it('says it did not load, and tries again', async () => {
    let fail = true;
    mockFetch({
      ...routes(),
      'GET /api/projects/p1/walkthrough': () => (fail ? json({ error: 'down', code: 'internal' }, { status: 500 }) : json({ walkthrough: WALKTHROUGH })),
    });
    const user = userEvent.setup();
    renderApp('/projects/p1/walkthrough');
    const c = within(await card());
    expect(await c.findByText("The walkthrough didn't load.")).toBeInTheDocument();
    fail = false;
    await user.click(c.getByRole('button', { name: 'Try again' }));
    expect(await c.findByRole('region', { name: 'Admin' })).toBeInTheDocument();
  });
});

describe('a live note that shows the way to what changed', () => {
  it('says where, then each step with its picture', async () => {
    const note = liveNote(3, CHANGE_LIVE, {
      where: '/admin → Partner accounts',
      guide: GUIDE,
      walkthrough: 2,
      screens: [
        { id: 'admin-home', title: 'Admin', how: ['Open /admin'], say: 'Your admin: a tile a list.', image_id: 4 },
        { id: 'partners', title: 'Partner accounts', how: ['Tap Partner accounts'], say: 'Every partner who signed up.' },
      ],
    });
    mockFetch(routes({ walkthrough: WALKTHROUGH, messages: [message(1, { role: 'user', text: 'Partners please' }), note] }));
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    const line = within(await within(log).findByRole('article', { name: 'From RAK' }));
    expect(line.getByText(/Where to find it: \/admin → Partner accounts\./)).toBeInTheDocument();
    // The steps are shown once, as the list, not again in the words.
    expect(line.queryByText(/1\. Admin: Open \/admin/)).not.toBeInTheDocument();
    const steps = within(line.getByRole('list', { name: 'How to get there' })).getAllByRole('listitem');
    expect(steps).toHaveLength(2);
    expect(steps[0]).toHaveTextContent('Admin: Open /admin.Your admin: a tile a list.');
    const shot = within(steps[0]).getByRole('link', { name: 'Admin: the screen, larger' });
    expect(shot).toHaveAttribute('href', `${IMG}/4`);
    expect(shot.querySelector('img')).toHaveAttribute('src', `${IMG}/4?size=thumb`);
    expect(within(steps[1]).queryByRole('link')).not.toBeInTheDocument();
    // Every screen of the app is a tap away, in the Walkthrough's own screen.
    const user = userEvent.setup();
    const all = line.getByRole('link', { name: /Every screen of your app/ });
    expect(all).toHaveAttribute('href', '/projects/p1/walkthrough');
    await user.click(all);
    expect(screen.getByTestId('location')).toHaveTextContent('/projects/p1/walkthrough');
    expect(await within(await card()).findByRole('region', { name: 'Admin' })).toBeInTheDocument();
  });

  it('a link to #walkthrough from before opens the Walkthrough', async () => {
    mockFetch(routes({ walkthrough: WALKTHROUGH }));
    renderApp('/projects/p1#walkthrough');
    expect(await card()).toBeInTheDocument();
    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent('/projects/p1/walkthrough'));
  });

  it('is as it was where it says no way', async () => {
    const plain = `Your change is live: ${LIVE}.`;
    mockFetch(routes({ messages: [message(1, { role: 'user', text: 'hi' }), liveNote(3, plain)] }));
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    const line = await within(log).findByRole('article', { name: 'From RAK' });
    expect(line).toHaveTextContent(`Your change is live: ${LIVE.replace('https://', '')}.`);
    expect(within(line).queryByRole('list')).not.toBeInTheDocument();
    expect(within(line).queryByText(/Walkthrough/)).not.toBeInTheDocument();
  });
});

describe("the walkthrough's words", () => {
  it('takes the guide off a note’s words only where its steps are shown', () => {
    expect(noticeWords(CHANGE_LIVE, { guide: GUIDE, screens: [{ id: 'a' }] })).toBe(
      `Your change is live: ${LIVE}. Where to find it: /admin → Partner accounts.`,
    );
    expect(noticeWords(CHANGE_LIVE, { guide: GUIDE })).toBe(CHANGE_LIVE);
    expect(noticeWords('Live.', {})).toBe('Live.');
  });

  it('keeps the guide out of a moment', () => {
    const m = momentOfNotice({ id: 9, text: CHANGE_LIVE, data: { event: 'change_live', url: LIVE, guide: GUIDE, screens: [{ id: 'a' }] } });
    expect(m.sentence).toBe(`Your change is live: ${LIVE}. Where to find it: /admin → Partner accounts.`);
  });

  it('joins a way, and lists the screens in order', () => {
    expect(howWords(['Open /admin', '', 'Tap Partners'])).toBe('Open /admin → Tap Partners');
    expect(howWords(undefined)).toBe('');
    expect(screensOf(WALKTHROUGH).map((s) => s.screen.id)).toEqual(['home', 'admin-home', 'partners']);
  });

  it('shows a walkthrough with no pictures', () => {
    render(<WalkthroughScreens walkthrough={{ sections: [{ id: 'app', title: 'App', screens: [{ id: 'a', title: 'Home', how: [] }] }] }} />);
    expect(screen.getByRole('button', { name: 'Home' })).toBeInTheDocument();
  });
});
