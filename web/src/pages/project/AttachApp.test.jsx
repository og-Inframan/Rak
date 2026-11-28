import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, event, json, mockFetch, project, renderApp, sse } from '../../test/helpers.jsx';
import { githubLink, repoOfURL, sizeWords, tokenURL, uploadNameOf, uploadProblem, validToken } from './cards/AttachApp.jsx';

const TOKEN = `github_pat_${'A'.repeat(22)}_${'b'.repeat(59)}`;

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
              'RAK can’t see a repository at github.com/acme/secret. Check the address. If the repository is private, give RAK a read-only token for it.',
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
    expect(await within(panel).findByText(/give RAK a read-only token for it/)).toBeInTheDocument();
    expect(within(panel).getByLabelText('Its GitHub address')).toHaveValue('github.com/acme/secret');
    expect(within(screen.getByRole('log')).queryByText('acme/secret')).not.toBeInTheDocument();
    // RAK could not see it: the private part is open, for its token.
    expect(within(panel).getByLabelText('It’s a private repository')).toBeChecked();
    expect(within(panel).getByLabelText('Token')).toHaveValue('');
  });

  it('reads a private repository with a token, which goes to the api alone', async () => {
    const stream = sse([
      event('message', { message: { ...reference, data: { ...reference.data, private: true, license: '' } } }),
      event('done', { message: { id: 4, project_id: 'p1', role: 'assistant', text: 'Your old app has a booking page.' } }),
    ]);
    const { calls } = mockFetch(routes({ 'POST /api/projects/p1/messages': () => stream.response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');

    await user.click(await screen.findByRole('button', { name: 'Attach an app to adapt' }));
    const panel = screen.getByRole('form', { name: 'Adapt an app you like' });
    await user.type(within(panel).getByLabelText('Its GitHub address'), 'https://github.com/acme/cafe');
    await user.click(within(panel).getByLabelText('It’s a private repository'));

    // GitHub's page, filled in for reading this repository.
    const make = within(panel).getByRole('link', { name: 'Make a token on GitHub' });
    const href = new URL(make.getAttribute('href'));
    expect(href.origin + href.pathname).toBe('https://github.com/settings/personal-access-tokens/new');
    expect(href.searchParams.get('target_name')).toBe('acme');
    expect(href.searchParams.get('contents')).toBe('read');
    expect(href.searchParams.get('expires_in')).toBe('1');
    expect(make).toHaveAttribute('rel', 'noopener noreferrer');
    expect(within(panel).getByText('cafe')).toBeInTheDocument();
    const field = within(panel).getByLabelText('Token');
    expect(field).toHaveAttribute('type', 'password');
    expect(field).toHaveAttribute('autocomplete', 'off');

    // Nothing pasted, or something that is not a token: nothing is sent.
    await user.click(within(panel).getByRole('button', { name: 'Attach and ask the planner' }));
    expect(screen.getByRole('alert')).toHaveTextContent('Paste the token you made for it');
    await user.type(field, 'hunter2');
    await user.click(within(panel).getByRole('button', { name: 'Attach and ask the planner' }));
    expect(screen.getByRole('alert')).toHaveTextContent('That isn’t a GitHub token');
    expect(calls.some((c) => c.method === 'POST')).toBe(false);

    await user.clear(field);
    await user.type(field, TOKEN);
    await user.click(within(panel).getByRole('button', { name: 'Attach and ask the planner' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.body).toEqual({ reference: { url: 'https://github.com/acme/cafe', note: '', token: TOKEN } });
    const log = screen.getByRole('log');
    expect(await within(log).findByText('Read at 0123456 · private')).toBeInTheDocument();
    expect(log.textContent).not.toContain(TOKEN);
    expect(document.body.textContent).not.toContain(TOKEN);
    for (const store of [window.localStorage, window.sessionStorage]) {
      for (let i = 0; i < store.length; i += 1) expect(store.getItem(store.key(i))).not.toContain(TOKEN);
    }
  });

  it('sends no token for a public repository, and unticking private forgets it', async () => {
    const { calls } = mockFetch(routes({ 'POST /api/projects/p1/messages': () => sse([event('message', { message: reference })]).response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');
    await user.click(await screen.findByRole('button', { name: 'Attach an app to adapt' }));
    const panel = screen.getByRole('form', { name: 'Adapt an app you like' });
    await user.type(within(panel).getByLabelText('Its GitHub address'), 'github.com/acme/cafe');
    await user.click(within(panel).getByLabelText('It’s a private repository'));
    await user.type(within(panel).getByLabelText('Token'), TOKEN);
    await user.click(within(panel).getByLabelText('It’s a private repository'));
    expect(within(panel).queryByLabelText('Token')).not.toBeInTheDocument();
    await user.click(within(panel).getByRole('button', { name: 'Attach and ask the planner' }));
    const post = calls.find((c) => c.method === 'POST');
    expect(post.body).toEqual({ reference: { url: 'github.com/acme/cafe', note: '' } });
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

  it('makes a token page for it, and knows a token', () => {
    const u = new URL(tokenURL('acme/cafe'));
    expect(u.searchParams.get('name')).toBe('RAK reads cafe');
    expect(u.searchParams.get('target_name')).toBe('acme');
    expect(new URL(tokenURL('')).searchParams.has('target_name')).toBe(false);
    expect(u.searchParams.get('name').length).toBeLessThanOrEqual(40);
    expect(new URL(tokenURL(`acme/${'x'.repeat(80)}`)).searchParams.get('name')).toHaveLength(40);
    expect(validToken(TOKEN)).toBe(true);
    expect(validToken(`ghp_${'a1'.repeat(18)}`)).toBe(true);
    expect(validToken('hunter2')).toBe(false);
    expect(validToken(`token ${TOKEN}`)).toBe(false);
  });

  it('is linked only as GitHub’s', () => {
    expect(githubLink('https://github.com/Acme/cafe')).toBe('https://github.com/Acme/cafe');
    expect(githubLink('javascript:alert(1)')).toBe('');
    expect(githubLink('https://github.com.evil.example/a/b')).toBe('');
    expect(githubLink('http://github.com/a/b')).toBe('');
  });
});

const uploaded = {
  ...reference,
  text: "I'd like my app to do what this one does: shop-main, its code, which I uploaded as shop-main.zip. Read it with rak_get_reference…",
  data: {
    reference_id: 2,
    source: 'upload',
    repo: 'shop-main',
    file_name: 'shop-main.zip',
    url: '',
    branch: '',
    commit: 'ab12cd34ef56ab12cd34ef56ab12cd34ef56ab12cd34ef56ab12cd34ef56ab12',
    note: 'How people order ahead.',
  },
};

function zipFile(name = 'shop-main.zip', size = 1500) {
  return new File([new Uint8Array(size)], name, { type: 'application/zip' });
}

describe('uploading an app’s code as a .zip', () => {
  it('sends the .zip and the note as a form, shows the app as it is read, and links nothing', async () => {
    const stream = sse(
      [
        event('message', { message: uploaded }),
        event('done', { message: { id: 4, project_id: 'p1', role: 'assistant', text: 'Their app lets people order ahead.' } }),
      ],
      { gated: true },
    );
    const { calls } = mockFetch(routes({ 'POST /api/projects/p1/messages': () => stream.response }));
    const user = userEvent.setup();
    renderApp('/projects/p1');

    await user.click(await screen.findByRole('button', { name: 'Attach an app to adapt' }));
    const panel = screen.getByRole('form', { name: 'Adapt an app you like' });
    await user.click(within(panel).getByLabelText('A .zip on my computer'));
    expect(within(panel).queryByLabelText('Its GitHub address')).not.toBeInTheDocument();
    expect(within(panel).queryByLabelText('It’s a private repository')).not.toBeInTheDocument();
    const send = within(panel).getByRole('button', { name: 'Upload and ask the planner' });
    expect(send).toBeDisabled();

    const file = zipFile();
    await user.upload(within(panel).getByLabelText('The app’s code, as a .zip'), file);
    expect(within(panel).getByText('shop-main.zip · 1 KB')).toBeInTheDocument();
    await user.type(within(panel).getByLabelText('What do you like about it? (optional)'), ' How people order ahead. ');
    await user.click(send);

    expect(screen.queryByRole('form', { name: 'Adapt an app you like' })).not.toBeInTheDocument();
    const log = screen.getByRole('log');
    expect(within(log).getByText('Reading the code…')).toBeInTheDocument();
    expect(within(log).getByText('shop-main')).toBeInTheDocument();
    const post = calls.find((c) => c.method === 'POST');
    expect(post.body).toBeInstanceOf(FormData);
    expect(post.body.get('file')).toMatchObject({ name: 'shop-main.zip', size: file.size });
    expect(post.body.get('note')).toBe('How people order ahead.');
    // The browser writes a form's own Content-Type, boundary and all.
    expect(post.headers.get('Content-Type')).toBeNull();
    expect(post.headers.get('X-RAK')).toBe('1');

    await act(async () => stream.gate());
    await waitFor(() => expect(within(log).queryByText('Reading the code…')).not.toBeInTheDocument());
    expect(within(log).getByText('shop-main')).toBeInTheDocument();
    expect(within(log).getByText('Uploaded as shop-main.zip')).toBeInTheDocument();
    expect(within(log).queryByRole('link', { name: 'shop-main' })).not.toBeInTheDocument();
    await act(async () => stream.gate());
    expect(await within(log).findByText('Their app lets people order ahead.')).toBeInTheDocument();
  });

  it('brings a refusal back to the panel, with the .zip still chosen', async () => {
    mockFetch(
      routes({
        'POST /api/projects/p1/messages': json(
          {
            error: 'RAK can’t read that file as a .zip. Zip the app’s folder again and upload that.',
            code: 'invalid_reference',
          },
          { status: 400 },
        ),
      }),
    );
    const user = userEvent.setup();
    renderApp('/projects/p1');

    await user.click(await screen.findByRole('button', { name: 'Attach an app to adapt' }));
    await user.click(screen.getByLabelText('A .zip on my computer'));
    await user.upload(screen.getByLabelText('The app’s code, as a .zip'), zipFile());
    await user.click(screen.getByRole('button', { name: 'Upload and ask the planner' }));

    const panel = await screen.findByRole('form', { name: 'Adapt an app you like' });
    expect(await within(panel).findByText(/can’t read that file as a .zip/)).toBeInTheDocument();
    expect(within(panel).getByLabelText('A .zip on my computer')).toBeChecked();
    expect(within(panel).getByText('shop-main.zip · 1 KB')).toBeInTheDocument();
    expect(within(panel).getByRole('button', { name: 'Upload and ask the planner' })).toBeEnabled();
  });

  it('sends nothing for a file that is not a .zip, or is too large', async () => {
    const { calls } = mockFetch(routes());
    const user = userEvent.setup({ applyAccept: false });
    renderApp('/projects/p1');

    await user.click(await screen.findByRole('button', { name: 'Attach an app to adapt' }));
    const panel = screen.getByRole('form', { name: 'Adapt an app you like' });
    await user.click(within(panel).getByLabelText('A .zip on my computer'));
    const field = within(panel).getByLabelText('The app’s code, as a .zip');
    await user.upload(field, zipFile('shop.tar.gz'));
    await user.click(within(panel).getByRole('button', { name: 'Upload and ask the planner' }));
    expect(within(panel).getByRole('alert')).toHaveTextContent('Choose a .zip file');

    const big = zipFile();
    Object.defineProperty(big, 'size', { value: 25 * 1024 * 1024 });
    await user.upload(field, big);
    await user.click(within(panel).getByRole('button', { name: 'Upload and ask the planner' }));
    expect(within(panel).getByRole('alert')).toHaveTextContent('That .zip is 25.0 MB: RAK reads 20 MB at most');
    expect(calls.some((c) => c.method === 'POST')).toBe(false);
  });
});

describe('an uploaded .zip', () => {
  it('names its app, says its size, and says what is wrong with it', () => {
    expect(uploadNameOf('shop-main.zip')).toBe('shop-main');
    expect(uploadNameOf('C:\\Users\\me\\My Bakery.ZIP')).toBe('My Bakery');
    expect(uploadNameOf('')).toBe('');
    expect(sizeWords(1500)).toBe('1 KB');
    expect(sizeWords(3 * 1024 * 1024)).toBe('3.0 MB');
    expect(uploadProblem(null)).toMatch(/Choose the .zip/);
    expect(uploadProblem(zipFile('a.zip'))).toBe('');
    expect(uploadProblem(zipFile('a.zip', 0))).toMatch(/empty/);
    expect(uploadProblem(zipFile('a.rar'))).toMatch(/Choose a .zip file/);
  });
});
