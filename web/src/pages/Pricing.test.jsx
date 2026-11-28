import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { USER, accountBody, json, mockFetch, plansBody, renderApp } from '../test/helpers.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
});

const signedOut = () => json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 });

/** A plan's card, by its name. */
const card = (plans, name) => within(plans.getByRole('heading', { level: 3, name }).closest('li'));
const lines = (c) => c.getAllByRole('listitem').map((li) => li.textContent);

describe('the pricing band on the home page', () => {
  it('shows the four cards from the api, prices before GST and credits a month', async () => {
    const { calls } = mockFetch({
      'GET /api/me': signedOut(),
      'GET /api/auth/config': json({ google: true, dev_login: false }),
      'GET /api/plans': json(plansBody()),
    });
    renderApp('/');
    const band = within(await screen.findByRole('region', { name: 'Pricing' }));
    expect(band.getByRole('heading', { level: 2, name: 'Pricing' }).closest('section')).toHaveAttribute('id', 'pricing');
    const plans = within(await band.findByRole('list', { name: 'Plans' }));
    expect(plans.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Free', 'Go Live', 'Pro', 'Done for you']);

    const free = card(plans, 'Free');
    expect(free.getByText('₹0')).toBeInTheDocument();
    expect(free.getByText('8 credits a month')).toBeInTheDocument();
    expect(lines(free)).toEqual([
      'A first working version, made with lighter AI',
      'Every step of your plan built, as far as your credits go',
      'One app',
      'Sleeps when nobody visits, and wakes on the next visit',
      'Google sign-in for your customers',
      'Phone sign-in with test numbers you set',
    ]);
    expect(free.getByRole('link', { name: 'Start free' })).toHaveAttribute('href', '/signin?next=%2Fprojects');

    const goLive = card(plans, 'Go Live');
    expect(goLive.getByText((_, el) => el?.className === 'plan-price' && el.textContent === '₹499 + GST a month')).toBeInTheDocument();
    expect(goLive.getByText('or ₹4,999 + GST a year')).toBeInTheDocument();
    expect(goLive.getByText('30 credits a month')).toBeInTheDocument();
    expect(goLive.getByText('Everything in Free, and:')).toBeInTheDocument();
    expect(lines(goLive)).toEqual(['Always on', 'Phone sign-in codes by SMS']);
    // Plans are bought on the account, once signed in.
    expect(goLive.getByRole('link', { name: 'Choose Go Live' })).toHaveAttribute('href', '/signin?next=%2Faccount');

    const pro = card(plans, 'Pro');
    expect(pro.getByText((_, el) => el?.className === 'plan-price' && el.textContent === '₹1,760 + GST a month')).toBeInTheDocument();
    expect(pro.getByText('100 credits a month')).toBeInTheDocument();
    expect(lines(pro)).toEqual(['The best AI, to plan and build it', 'Three designs to pick from', 'Up to three apps']);
    // No plan builds more steps than another: credits alone limit what is built.
    expect(plans.queryByText(/step by step|one step/i)).not.toBeInTheDocument();

    const done = card(plans, 'Done for you');
    expect(done.getByText((_, el) => el?.className === 'plan-price' && el.textContent === '₹4,999 + GST, once')).toBeInTheDocument();
    expect(lines(done)).toEqual(['We build it with you, on a call', 'Includes a month of Pro']);

    expect(band.getByText('Prices are before GST, which is 18% and added when you pay.')).toBeInTheDocument();
    expect(band.getByRole('link', { name: /What credits are/ })).toHaveAttribute('href', '/pricing');
    expect(calls.find((c) => c.url === '/api/plans').headers.get('X-RAK')).toBeNull();

    // The header and the footer point to it.
    expect(screen.getByRole('navigation', { name: 'Main' })).toContainElement(screen.getAllByRole('link', { name: 'Pricing' })[0]);
    expect(within(screen.getByRole('navigation', { name: 'On this page' })).getByRole('link', { name: 'Pricing' })).toHaveAttribute(
      'href',
      '#pricing',
    );
  });

  it('says so when the plans do not load, with Try again', async () => {
    let n = 0;
    mockFetch({
      'GET /api/me': signedOut(),
      'GET /api/auth/config': json({ google: true, dev_login: false }),
      'GET /api/plans': () =>
        n++ === 0 ? json({ error: 'RAK is restarting.', code: 'unavailable' }, { status: 503 }) : json(plansBody()),
    });
    const user = userEvent.setup();
    renderApp('/');
    const band = within(await screen.findByRole('region', { name: 'Pricing' }));
    expect(await band.findByRole('alert')).toHaveTextContent('RAK is restarting.');
    await user.click(band.getByRole('button', { name: 'Try again' }));
    expect(await band.findByRole('heading', { level: 3, name: 'Go Live' })).toBeInTheDocument();
  });
});

describe('the pricing page', () => {
  it('shows the same cards and the questions people ask, signed out', async () => {
    mockFetch({ 'GET /api/me': signedOut(), 'GET /api/plans': json(plansBody()) });
    const user = userEvent.setup();
    renderApp('/pricing');
    expect(await screen.findByRole('heading', { level: 1, name: 'Pricing' })).toBeInTheDocument();
    const plans = within(await screen.findByRole('list', { name: 'Plans' }));
    expect(plans.getAllByRole('heading', { level: 3 })).toHaveLength(4);
    expect(screen.getByRole('link', { name: 'Pricing' })).toHaveAttribute('aria-current', 'page');

    const faq = within(screen.getByRole('region', { name: 'Questions' }));
    expect(faq.getAllByText(/\?$/).map((q) => q.textContent)).toEqual([
      'What is a credit?',
      'How much of my app gets built?',
      'Do unused credits carry over?',
      'What does it mean that a Free app sleeps?',
      'What are test phone numbers?',
      'Will other people see my app?',
    ]);
    await user.click(faq.getByText('How much of my app gets built?'));
    expect(faq.getByText(/All of it, on every plan\. .* as far as your credits go\. A step that needs more credits than are left waits/)).toBeVisible();
    await user.click(faq.getByText('Will other people see my app?'));
    expect(faq.getByText(/Every live Free app appears in RAK’s gallery/)).toBeVisible();
    await user.click(faq.getByText('Do unused credits carry over?'));
    expect(faq.getByText(/Each month your plan gives its credits again/)).toBeVisible();
    await user.click(faq.getByText('What are test phone numbers?'));
    expect(faq.getByText(/add up to 10 test numbers on your project’s page/)).toBeVisible();
  });

  it('marks the plan a signed-in customer is on, and sends the rest to their account', async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/plans': json(plansBody()),
      'GET /api/account': json(accountBody()),
    });
    renderApp('/pricing');
    const plans = within(await screen.findByRole('list', { name: 'Plans' }));
    const free = card(plans, 'Free');
    expect(await free.findByText('Your plan')).toBeInTheDocument();
    expect(free.getByRole('link', { name: 'See your plan' })).toHaveAttribute('href', '/account');
    expect(card(plans, 'Pro').getByRole('link', { name: 'Go Pro' })).toHaveAttribute('href', '/account');
    expect(card(plans, 'Go Live').queryByText('Your plan')).not.toBeInTheDocument();
  });
});

describe("the header's credits", () => {
  it('shows what is left for a signed-in customer, and opens their account', async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects': json({ projects: [] }),
      'GET /api/account': json(accountBody()),
    });
    renderApp('/projects');
    const chip = await screen.findByRole('link', { name: /6\.4 credits/ });
    expect(chip).toHaveTextContent('6.4 credits');
    expect(chip).toHaveAttribute('href', '/account');
  });

  it('shows nothing where the account could not be read', async () => {
    mockFetch({
      'GET /api/me': json({ user: USER }),
      'GET /api/projects': json({ projects: [] }),
      'GET /api/account': json({ error: 'RAK is restarting.', code: 'unavailable' }, { status: 503 }),
    });
    renderApp('/projects');
    await screen.findByText('No projects yet');
    await waitFor(() => expect(screen.queryByText(/credits$/)).not.toBeInTheDocument());
    // The page's own state is all that is said.
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });
});
