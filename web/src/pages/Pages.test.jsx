import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, json, mockFetch, project, renderApp } from '../test/helpers.jsx';
import { DEMO_STAGE_MS } from './landing/WhatRakDoes.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const signedOut = () => json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 });

describe('the landing page', () => {
  it('says what RAK does in three steps, with Google sign-in', async () => {
    mockFetch({ 'GET /api/me': signedOut(), 'GET /api/auth/config': json({ google: true, dev_login: false }) });
    renderApp('/');
    const heading = await screen.findByRole('heading', { level: 1, name: 'Have an app idea, but don’t know how to build one?' });
    // Its question's second half is the lit one.
    expect(heading.querySelector('em')).toHaveTextContent('but don’t know how to build one?');
    const steps = within(screen.getByRole('list', { name: 'How it works' }));
    expect(steps.getAllByRole('listitem').map((li) => li.querySelector('h3').textContent)).toEqual([
      'Talk it through',
      'Pick a look',
      'Watch it go live',
    ]);
    // Google is the hero's one action, and the closing's again.
    const hero = within(screen.getByRole('region', { name: /don’t know how to build one/ }));
    const google = await hero.findByRole('link', { name: 'Continue with Google' });
    expect(google).toHaveAttribute('href', '/api/auth/google/start?next=%2Fprojects');
    for (const link of screen.getAllByRole('link', { name: 'Continue with Google' })) {
      expect(link).toHaveAttribute('href', '/api/auth/google/start?next=%2Fprojects');
    }
    expect(screen.queryByRole('form', { name: 'Development sign-in' })).not.toBeInTheDocument();
    // Someone who doesn't yet know what to build has a way in of their own.
    const ideas = within(screen.getByRole('region', { name: 'Don’t know what to build? Tell RAK what you have.' }));
    expect(ideas.getByRole('link', { name: 'Start from what you have' })).toHaveAttribute(
      'href',
      '/signin?next=%2Fprojects%3Fstart%3Dhave',
    );
  });

  it('says it builds every part of the app and runs it, beside the loop each step goes round', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    mockFetch({ 'GET /api/me': signedOut(), 'GET /api/auth/config': json({ google: true, dev_login: false }) });
    renderApp('/');
    const does = within(await screen.findByRole('region', { name: 'It builds the whole app, and runs it' }));
    expect(does.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Frontend', 'Backend', 'Database', 'Servers']);
    expect(does.getByText(/Nothing to host or set up/)).toBeInTheDocument();
    // The footer leads to it.
    expect(screen.getByRole('link', { name: 'What RAK does' })).toHaveAttribute('href', '#what-rak-does');

    // The loop, at Code, then round to the next stage and on.
    const loop = () => within(does.getByRole('list', { name: 'The loop RAK builds each step of your app in' }));
    const now = () => loop().getAllByRole('listitem').find((li) => li.getAttribute('aria-current') === 'step');
    expect(loop().getAllByRole('listitem')).toHaveLength(6);
    expect(now()).toHaveTextContent(/^Code/);
    expect(does.getByText('database')).toBeInTheDocument();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEMO_STAGE_MS);
    });
    expect(now()).toHaveTextContent(/^Test/);
    expect(does.getByText('✓ 48 tests pass')).toBeInTheDocument();
    // Round past Check live to Plan again.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(DEMO_STAGE_MS * 3);
    });
    expect(now()).toHaveTextContent(/^Plan/);
    vi.useRealTimers();
  });

  it('plays the planner’s ideas for what someone has, a business at a time', async () => {
    mockFetch({ 'GET /api/me': signedOut(), 'GET /api/auth/config': json({ google: true, dev_login: false }) });
    const user = userEvent.setup();
    renderApp('/');
    const ideas = within(await screen.findByRole('region', { name: 'Don’t know what to build? Tell RAK what you have.' }));
    const beats = within(ideas.getByRole('list', { name: 'What happens' }));
    expect(beats.getAllByRole('button').map((b) => b.textContent)).toEqual([
      '1Say what you have',
      '2RAK answers with apps, one problem each',
      '3It says which it would start with',
      '4You pick, and it plans and builds',
    ]);
    expect(ideas.getByText('A medical shop and clinic')).toBeInTheDocument();
    expect(ideas.getByText(/appointments and a live token board/)).toBeInTheDocument();

    // Each business can be shown; the step beside it says where it has got.
    const businesses = within(ideas.getByRole('group', { name: 'Show a business' }));
    await user.click(ideas.getByRole('button', { name: 'Pause the example' }));
    await user.click(businesses.getByRole('button', { name: 'Dairy' }));
    expect(businesses.getByRole('button', { name: 'Dairy' })).toHaveAttribute('aria-pressed', 'true');
    expect(ideas.getByText('A family dairy')).toBeInTheDocument();
    expect(ideas.getByText(/daily milk orders, placed on their phones/)).toBeInTheDocument();
    // Paused, a business is shown with its ideas in and the one to start with picked.
    expect(beats.getByRole('button', { name: /It says which it would start with/ })).toHaveAttribute('aria-pressed', 'true');
    expect(ideas.getByText('I’d start here')).toBeInTheDocument();
    await user.click(beats.getByRole('button', { name: /You pick, and it plans and builds/ }));
    expect(ideas.getByText(/Which would you like/)).toBeInTheDocument();
    expect(ideas.getByText('Daily orders')).toBeInTheDocument();
  });

  it('offers the development sign-in where the backend allows it, and signs in with it', async () => {
    const { calls } = mockFetch({
      'GET /api/me': signedOut(),
      'GET /api/auth/config': json({ google: false, dev_login: true }),
      'POST /api/auth/dev-login': json({ user: USER }),
      'GET /api/projects': json({ projects: [] }),
    });
    const user = userEvent.setup();
    renderApp('/');
    const hero = within(await screen.findByRole('region', { name: /don’t know how to build one/ }));
    const form = await hero.findByRole('form', { name: 'Development sign-in' });
    expect(screen.queryByRole('link', { name: 'Continue with Google' })).not.toBeInTheDocument();
    await user.type(within(form).getByLabelText('Email'), 'rosie@example.com');
    await user.type(within(form).getByLabelText('Name'), 'Rosie Baker');
    await user.click(within(form).getByRole('button', { name: 'Sign in' }));

    const post = calls.find((c) => c.method === 'POST');
    expect(post.url).toBe('/api/auth/dev-login');
    expect(post.body).toEqual({ email: 'rosie@example.com', name: 'Rosie Baker' });
    expect(post.headers.get('X-RAK')).toBe('1');
    expect(await screen.findByRole('heading', { name: 'Projects' })).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/projects');
  });

  it('sends a signed-in person to their projects', async () => {
    mockFetch({ 'GET /api/me': json({ user: USER }), 'GET /api/projects': json({ projects: [] }) });
    renderApp('/');
    expect(await screen.findByRole('heading', { name: 'Projects' })).toBeInTheDocument();
  });
});

describe('signing in', () => {
  it('a signed-out visit to a project goes to sign-in, which keeps where it was going', async () => {
    mockFetch({ 'GET /api/me': signedOut(), 'GET /api/auth/config': json({ google: true, dev_login: false }) });
    renderApp('/projects/p1');
    expect(await screen.findByRole('heading', { name: 'Sign in to RAK' })).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/signin?next=%2Fprojects%2Fp1');
    expect(await screen.findByRole('link', { name: 'Continue with Google' })).toHaveAttribute(
      'href',
      '/api/auth/google/start?next=%2Fprojects%2Fp1',
    );
  });

  it('a 401 from the api sends the person to sign in', async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects': json({ error: 'Your session ended.', code: 'unauthenticated' }, { status: 401 }),
      'GET /api/auth/config': json({ google: true, dev_login: false }),
    });
    renderApp('/projects');
    expect(await screen.findByRole('heading', { name: 'Sign in to RAK' })).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/signin?next=%2Fprojects');
  });

  it('never sends a person to another site after signing in', async () => {
    mockFetch({ 'GET /api/me': signedOut(), 'GET /api/auth/config': json({ google: true, dev_login: false }) });
    renderApp('/signin?next=//evil.example.com');
    expect(await screen.findByRole('link', { name: 'Continue with Google' })).toHaveAttribute(
      'href',
      '/api/auth/google/start?next=%2Fprojects',
    );
  });
});

describe('the projects page', () => {
  it('lists each project with its status and live link', async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects': json({
        projects: [
          project({ id: 'p1', name: "Rosie's Bakery", status: 'live', live_url: 'https://web-rosies-bakery.example.live' }),
          project({ id: 'p2', name: 'Salon bookings', status: 'building' }),
          project({ id: 'p3', name: 'Stock', status: 'chatting' }),
        ],
      }),
    });
    renderApp('/projects');
    const bakery = (await screen.findByRole('link', { name: "Rosie's Bakery" })).closest('li');
    expect(within(bakery).getByText('Live')).toBeInTheDocument();
    expect(within(bakery).getByRole('link', { name: /web-rosies-bakery\.example\.live/ })).toHaveAttribute(
      'href',
      'https://web-rosies-bakery.example.live/',
    );
    const salon = screen.getByRole('link', { name: 'Salon bookings' }).closest('li');
    expect(within(salon).getByText('Building')).toBeInTheDocument();
    expect(within(salon).getByText('Not live yet')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Stock' })).toHaveAttribute('href', '/projects/p3');
  });

  it('New project asks a name, creates it and opens it', async () => {
    const { calls } = mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects': json({ projects: [] }),
      'POST /api/projects': json({ project: project({ id: 'p9', name: 'Cake orders' }) }, { status: 201 }),
      'GET /api/projects/p9': json({ project: project({ id: 'p9', name: 'Cake orders' }), builds: [] }),
      'GET /api/projects/p9/messages': json({ messages: [] }),
    });
    const user = userEvent.setup();
    renderApp('/projects');
    await screen.findByText('No projects yet');
    await user.click(screen.getAllByRole('button', { name: 'New project' })[0]);
    const dialog = screen.getByRole('dialog', { name: 'New project' });
    await user.type(within(dialog).getByLabelText('Project name'), 'Cake orders');
    await user.click(within(dialog).getByRole('button', { name: 'Create project' }));

    const post = calls.find((c) => c.method === 'POST');
    expect(post.body).toEqual({ name: 'Cake orders' });
    expect(post.headers.get('X-RAK')).toBe('1');
    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent('/projects/p9'));
    expect(await screen.findByRole('heading', { level: 1, name: 'Cake orders' })).toBeInTheDocument();
  });

  it('a new project can start from what the person has, its chat begun with those words', async () => {
    const { calls } = mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects': json({ projects: [] }),
      'POST /api/projects': json({ project: project({ id: 'p9', name: 'Dairy' }) }, { status: 201 }),
      'GET /api/projects/p9': json({ project: project({ id: 'p9', name: 'Dairy' }), builds: [] }),
      'GET /api/projects/p9/messages': json({ messages: [] }),
    });
    const user = userEvent.setup();
    renderApp('/projects');
    await screen.findByText('No projects yet');
    await user.click(screen.getAllByRole('button', { name: 'New project' })[0]);
    const dialog = screen.getByRole('dialog', { name: 'New project' });
    await user.type(within(dialog).getByLabelText('Project name'), 'Dairy');
    await user.click(within(dialog).getByRole('radio', { name: /Ideas for what I have/ }));
    await user.click(within(dialog).getByRole('button', { name: 'dairy' }));
    expect(within(dialog).getByText('Your chat begins “I have a dairy.” Add your own words before you send it.')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Create project' }));

    // Only the project is made: the words wait in the chat's box, unsent.
    expect(calls.filter((c) => c.method === 'POST').map((c) => c.body)).toEqual([{ name: 'Dairy' }]);
    expect(await screen.findByLabelText('Message the planner')).toHaveValue('I have a dairy.');
  });

  it('opens the new-project box on "what you have" when the landing sent the person there', async () => {
    mockFetch({ 'GET /api/me': json({ user: USER }), 'GET /api/projects': json({ projects: [] }) });
    renderApp('/projects?start=have');
    const dialog = await screen.findByRole('dialog', { name: 'New project' });
    expect(within(dialog).getByRole('radio', { name: /Ideas for what I have/ })).toBeChecked();
    await waitFor(() => expect(screen.getByTestId('location')).toHaveTextContent(/^\/projects$/));
  });

  it('shows a refusal to make another project in the dialog', async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects': json({ projects: [] }),
      'POST /api/projects': json({ error: 'You can have 5 projects.', code: 'too_many_projects' }, { status: 409 }),
    });
    const user = userEvent.setup();
    renderApp('/projects');
    await screen.findByText('No projects yet');
    await user.click(screen.getAllByRole('button', { name: 'New project' })[0]);
    const dialog = screen.getByRole('dialog');
    await user.type(within(dialog).getByLabelText('Project name'), 'Sixth');
    await user.click(within(dialog).getByRole('button', { name: 'Create project' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('You can have 5 projects.');
  });

  it('says so when the projects do not load, with Try again', async () => {
    let n = 0;
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects': () =>
        n++ === 0 ? json({ error: 'RAK is restarting.', code: 'unavailable' }, { status: 503 }) : json({ projects: [] }),
    });
    const user = userEvent.setup();
    renderApp('/projects');
    expect(await screen.findByRole('alert')).toHaveTextContent('RAK is restarting.');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('No projects yet')).toBeInTheDocument();
  });
});
