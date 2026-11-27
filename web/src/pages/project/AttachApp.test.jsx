import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, event, json, mockFetch, project, renderApp, sse } from '../../test/helpers.jsx';
import { githubLink, repoOfURL } from './cards/AttachApp.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const reference = {
  id: 3,
  project_id: 'p1',
  role: 'user',
  kind: 'reference',
  text: "I'd like my app to do what this one does: github.com/Acme/cafe. Read it with rak_get_reference…",
  data: {
    reference_id: 1,
    repo: 'Acme/cafe',
    url: 'https://github.com/Acme/cafe',
    branch: 'main',
    commit: '0123456789abcdef',
    license: 'MIT',
    note: 'The way it takes table bookings.',
  },
  created_at: '2026-11-27T08:00:00Z',
};

function routes(extra = {}, messages = []) {
  return {
    'GET /api/me': json({ user: USER }),
    'GET /api/projects/p1': json({ project: project(), builds: [] }),
    'GET /api/projects/p1/messages': json({ messages }),
    ...extra,
  };
}

describe('attaching an app to adapt', () => {
  it('reads the address and the note, shows the app as it is read, and streams the planner’s answer', async () => {
    const stream = sse(
      [
        event('message', { message: reference }),
        event('tool', { tool: 'rak_get_reference', summary: 'Read the app you attached' }),
        event('text', { delta: 'Their app has a menu and table bookings.' }),
        event('done', { message: { id: 4, project_id: 'p1', role: 'assistant', text: 'Their app has a menu and table bookings.' } }),
      ],
      { gated: true },
    );
    const { calls } = mockFetch(routes({ 'POST /api/projects/p1/messages': () => stream.response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');

    await user.click(await screen.findByRole('button', { name: 'Attach an app to adapt' }));
    const panel = screen.getByRole('form', { name: 'Adapt an app you like' });
    await user.type(within(panel).getByLabelText('Its GitHub address'), 'https://github.com/acme/cafe');
    await user.type(within(panel).getByLabelText('What do you like about it? (optional)'), 'The way it takes table bookings.');
    await user.click(within(panel).getByRole('button', { name: 'Attach and ask the planner' }));

    // The panel closes, and the app shows as being read.
    expect(screen.queryByRole('form', { name: 'Adapt an app you like' })).not.toBeInTheDocument();
    const log = screen.getByRole('log');
    expect(within(log).getByText('Reading the app…')).toBeInTheDocument();
    expect(within(log).getByText('acme/cafe')).toBeInTheDocument();
    const post = calls.find((c) => c.method === 'POST');
    expect(post.body).toEqual({ reference: { url: 'https://github.com/acme/cafe', note: 'The way it takes table bookings.' } });

    // As RAK kept it: linked, with its note, its commit and licence.
    await act(async () => stream.gate());
    await waitFor(() => expect(within(log).queryByText('Reading the app…')).not.toBeInTheDocument());
    const link = within(log).getByRole('link', { name: 'Acme/cafe' });
    expect(link).toHaveAttribute('href', 'https://github.com/Acme/cafe');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    expect(within(log).getByText('The way it takes table bookings.')).toBeInTheDocument();
    expect(within(log).getByText('Read at 0123456 · MIT')).toBeInTheDocument();

    await act(async () => stream.gate());
    await act(async () => stream.gate());
    await act(async () => stream.gate());
    expect(await within(log).findByText('Their app has a menu and table bookings.')).toBeInTheDocument();
  });

  it('brings a refusal back to the panel, with what was typed', async () => {
    mockFetch(
      routes({
        'POST /api/projects/p1/messages': json(
          {
            error:
              'RAK can’t find a public repository at github.com/acme/secret. Check the address, and that the repository is public: RAK reads public repositories only.',
            code: 'reference_not_found',
          },
          { status: 404 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');

    await user.click(await screen.findByRole('button', { name: 'Attach an app to adapt' }));
    await user.type(screen.getByLabelText('Its GitHub address'), 'github.com/acme/secret');
    await user.click(screen.getByRole('button', { name: 'Attach and ask the planner' }));

    const panel = await screen.findByRole('form', { name: 'Adapt an app you like' });
    expect(await within(panel).findByText(/public repositories only/)).toBeInTheDocument();
    expect(within(panel).getByLabelText('Its GitHub address')).toHaveValue('github.com/acme/secret');
    expect(within(screen.getByRole('log')).queryByText('acme/secret')).not.toBeInTheDocument();
  });

  it('says what an address that is not GitHub’s should be, and sends nothing', async () => {
    const { calls } = mockFetch(routes());
    const user = userEvent.setup();
    renderApp('/projects/p1');

    // The empty chat offers it too.
    await user.click(await screen.findByRole('button', { name: 'Attach its GitHub repository' }));
    await user.type(screen.getByLabelText('Its GitHub address'), 'https://gitlab.com/acme/cafe');
    await user.click(screen.getByRole('button', { name: 'Attach and ask the planner' }));
    expect(screen.getByRole('alert')).toHaveTextContent('Paste the address of a GitHub repository');
    expect(calls.some((c) => c.method === 'POST')).toBe(false);

    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('form', { name: 'Adapt an app you like' })).not.toBeInTheDocument();
  });

  it('shows an app attached before as the customer’s message', async () => {
    const other = { ...reference, id: 5, data: { ...reference.data, url: 'javascript:alert(1)', note: '' } };
    mockFetch(routes({}, [reference, other]));
    renderApp('/projects/p1');
    const log = await screen.findByRole('log');
    expect(await within(log).findByRole('link', { name: 'Acme/cafe' })).toBeInTheDocument();
    // An address that is not GitHub's is never a link.
    expect(within(log).getAllByText('Acme/cafe')).toHaveLength(2);
    expect(within(log).getAllByRole('link')).toHaveLength(1);
  });
});

describe('a GitHub address', () => {
  it('names its repository', () => {
    expect(repoOfURL('https://github.com/acme/cafe')).toBe('acme/cafe');
    expect(repoOfURL(' github.com/acme/the.cafe.git ')).toBe('acme/the.cafe');
    expect(repoOfURL('https://www.github.com/acme/cafe/tree/main')).toBe('acme/cafe');
    expect(repoOfURL('https://gitlab.com/acme/cafe')).toBe('');
    expect(repoOfURL('https://github.com/acme')).toBe('');
    expect(repoOfURL('https://github.com/acme/..')).toBe('');
  });

  it('is linked only as GitHub’s', () => {
    expect(githubLink('https://github.com/Acme/cafe')).toBe('https://github.com/Acme/cafe');
    expect(githubLink('javascript:alert(1)')).toBe('');
    expect(githubLink('https://github.com.evil.example/a/b')).toBe('');
    expect(githubLink('http://github.com/a/b')).toBe('');
  });
});
