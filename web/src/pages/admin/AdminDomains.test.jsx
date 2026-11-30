import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { json, mockFetch } from '../../test/helpers.jsx';
import AdminDomains from './AdminDomains.jsx';

afterEach(() => vi.unstubAllGlobals());

const live = { id: 'd1', app: '', domain: 'rosiesbakery.in', state: 'live', url: 'https://rosiesbakery.in', created_at: '2026-11-30T08:00:00Z' };
const detached = {
  id: 'd2',
  app: 'partner',
  domain: 'partners.rosiesbakery.in',
  state: 'detached',
  url: 'https://partners.rosiesbakery.in',
  error: 'Out of the app. Inframan lets a person alone take a domain off it.',
  created_at: '2026-11-29T08:00:00Z',
};

describe("the admin's own domains", () => {
  it('shows every domain of the project, and forgets one taken off its app once Inframan has it no more', async () => {
    let forget = json({ error: 'Inframan still has partners.rosiesbakery.in: remove it in Inframan’s console first.', code: 'on_inframan' }, { status: 409 });
    const { calls } = mockFetch({
      'GET /api/admin/projects/p1/domains': json({ domains: { available: true }, all: [live, detached] }),
      'POST /api/admin/domains/d2/forget': () => forget,
    });
    const user = userEvent.setup();
    render(<AdminDomains projectId="p1" />);
    const card = within(await screen.findByRole('region', { name: 'Own domains' }));
    const list = within(await card.findByRole('list', { name: "The project's domains" }));
    expect(list.getByRole('link', { name: /rosiesbakery\.in/ })).toHaveAttribute('href', 'https://rosiesbakery.in/');
    expect(list.getByText('Live')).toBeInTheDocument();
    expect(list.getByText('Off the app, on Inframan')).toBeInTheDocument();
    expect(list.getByText(/The partner app/)).toBeInTheDocument();

    await user.click(list.getByRole('button', { name: 'Forget' }));
    expect(await card.findByRole('alert')).toHaveTextContent('Inframan still has partners.rosiesbakery.in');
    forget = json({ forgotten: true });
    await user.click(list.getByRole('button', { name: 'Forget' }));
    await waitFor(() => expect(card.queryByText('partners.rosiesbakery.in')).not.toBeInTheDocument());
    expect(calls.filter((c) => c.method === 'POST').length).toBe(2);
  });

  it('shows nothing for a project with no domain', async () => {
    mockFetch({ 'GET /api/admin/projects/p1/domains': json({ domains: {}, all: [] }) });
    const { container } = render(<AdminDomains projectId="p1" />);
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });
});
