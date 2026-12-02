import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch } from '../../test/helpers.jsx';
import Design, { REDESIGN_DRAFT } from './Design.jsx';

const PALETTE = {
  name: 'Harbour',
  mood: 'calm',
  colors: {
    background: '#ffffff',
    surface: '#f4f4f4',
    text: '#111111',
    muted: '#666666',
    primary: '#0b5fff',
    accent: '#ff7a00',
  },
  fonts: { heading: 'Fraunces', body: 'Inter' },
};

/** A design as GET /api/projects/{id}/design writes it. */
const design = (id, name) => ({ message_id: id, name, idea: `${name}'s idea`, palette: PALETTE });

/** What GET /api/projects/{id}/design answers. */
function answer(overrides = {}) {
  return {
    look: { palette: PALETTE, design: design(7, 'Quay') },
    redesigns: [],
    open: null,
    can_redesign: true,
    ...overrides,
  };
}

function routes(body, walkthrough = null) {
  return {
    'GET /api/projects/p1/design': json(body),
    'GET /api/projects/p1/walkthrough': json({ walkthrough }),
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('the Design section', () => {
  it('shows the look the app has now: its palette and its design', async () => {
    mockFetch(routes(answer()));
    render(<Design projectId="p1" />);
    const card = within(await screen.findByRole('region', { name: 'Your app’s look' }));
    expect(card.getByText('Harbour')).toBeTruthy();
    expect(card.getByRole('list', { name: 'Harbour’s colours' })).toBeTruthy();
    expect(card.getByRole('heading', { name: 'Quay' })).toBeTruthy();
    expect(card.getByText('Your design')).toBeTruthy();
  });

  it('puts the words that ask for a new look in the chat with Redesign', async () => {
    mockFetch(routes(answer()));
    const onRedesign = vi.fn();
    render(<Design projectId="p1" onRedesign={onRedesign} />);
    await userEvent.click(await screen.findByRole('button', { name: 'Redesign' }));
    expect(onRedesign).toHaveBeenCalledWith(REDESIGN_DRAFT);
  });

  it('offers no Redesign before the app is live', async () => {
    mockFetch(routes(answer({ can_redesign: false })));
    render(<Design projectId="p1" onRedesign={vi.fn()} />);
    await screen.findByRole('region', { name: 'Your app’s look' });
    expect(screen.queryByRole('button', { name: 'Redesign' })).toBeNull();
  });

  it('says an app built before designs has none, and Redesign gives it one', async () => {
    mockFetch(routes(answer({ look: { palette: null, design: null } })));
    render(<Design projectId="p1" />);
    expect(await screen.findByText(/built before designs were drawn/)).toBeTruthy();
  });

  it('says a redesign is open in the chat', async () => {
    const open = { id: 'r2', status: 'picked', created_at: '2026-12-01T10:00:00Z', updated_at: '2026-12-01T10:00:00Z' };
    mockFetch(routes(answer({ open, redesigns: [open] })));
    render(<Design projectId="p1" />);
    expect(await screen.findByText('A redesign is open in the chat: design chosen.')).toBeTruthy();
  });

  it('lists the redesigns before, each with the design picked in it', async () => {
    const redesigns = [
      {
        id: 'r2',
        status: 'building',
        design: design(9, 'Lantern'),
        created_at: '2026-12-01T10:00:00Z',
        updated_at: '2026-12-01T11:00:00Z',
      },
      {
        id: 'r1',
        status: 'done',
        design: design(7, 'Quay'),
        created_at: '2026-11-20T10:00:00Z',
        updated_at: '2026-11-20T11:00:00Z',
      },
      { id: 'r0', status: 'dropped', created_at: '2026-11-10T10:00:00Z', updated_at: '2026-11-10T10:00:00Z' },
    ];
    mockFetch(routes(answer({ redesigns })));
    render(<Design projectId="p1" />);
    const past = within(await screen.findByRole('region', { name: 'Redesigns' }));
    const items = past.getAllByRole('heading', { level: 3 }).map((h) => h.textContent);
    expect(items).toEqual(['Lantern', 'Quay']);
    expect(past.getByText('Being built')).toBeTruthy();
    expect(past.getByText('Live')).toBeTruthy();
    expect(past.queryByText('Set aside')).toBeNull();
  });

  it('says so when the design did not load, and loads it again', async () => {
    let calls = 0;
    mockFetch({
      'GET /api/projects/p1/design': () => {
        calls += 1;
        return calls === 1 ? json({ error: 'down', code: 'internal' }, { status: 500 }) : json(answer());
      },
      'GET /api/projects/p1/walkthrough': json({ walkthrough: null }),
    });
    render(<Design projectId="p1" />);
    expect(await screen.findByText('Your app’s design didn’t load.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: /try again/i }));
    expect(await screen.findByRole('region', { name: 'Your app’s look' })).toBeTruthy();
  });
});
