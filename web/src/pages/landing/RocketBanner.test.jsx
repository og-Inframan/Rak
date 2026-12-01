import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { json, mockFetch, renderApp } from '../../test/helpers.jsx';
import RocketBanner, { DISMISSED_KEY, rocketBannerShows } from './RocketBanner.jsx';

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

const signedOut = () => json({ error: 'Sign in.', code: 'unauthenticated' }, { status: 401 });

function renderBanner(now) {
  return render(
    <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <RocketBanner now={now} />
    </MemoryRouter>,
  );
}

describe('the landing’s Rocket banner', () => {
  it('shows on the landing in December and leads to the page', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-02T10:00:00+05:30'));
    mockFetch({ 'GET /api/me': signedOut(), 'GET /api/auth/config': json({ google: true, dev_login: false }) });
    const user = userEvent.setup();
    renderApp('/');
    const banner = await screen.findByRole('complementary', { name: 'Rocket is shutting down' });
    const link = screen.getByRole('link', { name: 'Rocket shutting down? Move your app to RAK' });
    expect(banner).toContainElement(link);
    expect(link).toHaveAttribute('href', '/from-rocket');
    await user.click(link);
    expect(await screen.findByRole('heading', { level: 1, name: 'Rocket is closing. Keep your app online.' })).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent('/from-rocket');
  });

  it('shows until 2027 starts in India, and not after', () => {
    expect(rocketBannerShows(new Date('2026-12-31T23:59:59+05:30'))).toBe(true);
    expect(rocketBannerShows(new Date('2027-01-01T00:00:00+05:30'))).toBe(false);
    expect(rocketBannerShows(new Date('2027-03-01T12:00:00Z'))).toBe(false);

    renderBanner(new Date('2027-01-01T00:00:00+05:30'));
    expect(screen.queryByRole('complementary', { name: 'Rocket is shutting down' })).not.toBeInTheDocument();
  });

  it('goes when dismissed, and stays gone', async () => {
    const user = userEvent.setup();
    const { unmount } = renderBanner(new Date('2026-12-02T10:00:00+05:30'));
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByRole('complementary', { name: 'Rocket is shutting down' })).not.toBeInTheDocument();
    expect(localStorage.getItem(DISMISSED_KEY)).toBe('1');
    unmount();

    renderBanner(new Date('2026-12-03T10:00:00+05:30'));
    expect(screen.queryByRole('complementary', { name: 'Rocket is shutting down' })).not.toBeInTheDocument();
    expect(rocketBannerShows(new Date('2026-12-03T10:00:00+05:30'), true)).toBe(false);
  });

  it('still goes for this visit where the browser keeps nothing', async () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    const user = userEvent.setup();
    renderBanner(new Date('2026-12-02T10:00:00+05:30'));
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByRole('complementary', { name: 'Rocket is shutting down' })).not.toBeInTheDocument();
    vi.restoreAllMocks();
  });
});
