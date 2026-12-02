// @vitest-environment jsdom
// @vitest-environment-options {"url": "https://shop.example/"}
// (https: a __Host- cookie is only kept for a secure page.)
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { GoogleButton } from './GoogleButton.jsx';
import { word } from '../i18n/language.jsx';

const WORDS = '__Host-rak_signin_error';

afterEach(() => {
  cleanup();
  window.history.replaceState(null, '', '/');
  document.cookie = `${WORDS}=; Max-Age=0; Path=/; Secure`;
});

describe('GoogleButton', () => {
  it('is a link to the backend, back to the page given', () => {
    render(<GoogleButton next="/orders?tab=open" />);
    const link = screen.getByRole('link', { name: word('kit.google.continue') });
    expect(link.getAttribute('href')).toBe('/api/auth/google/start?next=%2Forders%3Ftab%3Dopen');
  });

  it('comes back to the page it is on, without an earlier error', () => {
    window.history.replaceState(null, '', '/menu?dish=12&signin_error=failed#top');
    render(<GoogleButton label="Sign in with Google" />);
    const link = screen.getByRole('link', { name: 'Sign in with Google' });
    expect(link.getAttribute('href')).toBe(`/api/auth/google/start?next=${encodeURIComponent('/menu?dish=12#top')}`);
    window.history.replaceState(null, '', '/cart');
    const stay = (e) => e.preventDefault(); // jsdom cannot follow a link
    document.addEventListener('click', stay);
    fireEvent.click(link);
    document.removeEventListener('click', stay);
    expect(link.getAttribute('href')).toBe('/api/auth/google/start?next=%2Fcart');
  });

  it('shows nothing when no sign-in failed', () => {
    render(<GoogleButton />);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it.each([
    ['cancelled', 'kit.google.cancelled'],
    ['expired', 'kit.google.expired'],
    ['failed', 'kit.google.failed'],
    ['unavailable', 'kit.google.unavailable'],
    ['something-new', 'kit.google.failed'],
  ])('says what happened for signin_error=%s', (code, id) => {
    window.history.replaceState(null, '', `/?signin_error=${code}`);
    render(<GoogleButton />);
    expect(screen.getByRole('alert').textContent).toBe(word(id));
  });

  it("shows the kit's own words for a failure, once", () => {
    window.history.replaceState(null, '', '/?signin_error=failed');
    document.cookie = `${WORDS}=Google+did+not+answer%2C+so+you+are+not+signed+in; Path=/; Secure`;
    render(<GoogleButton />);
    expect(screen.getByRole('alert').textContent).toBe(`Google did not answer, so you are not signed in. ${word('kit.tryAgain')}`);
    expect(document.cookie).not.toContain(WORDS);
  });

  it("doesn't say try again twice", () => {
    window.history.replaceState(null, '', '/?signin_error=failed');
    document.cookie = `${WORDS}=Google+did+not+answer.+Try+again+in+a+minute.; Path=/; Secure`;
    render(<GoogleButton />);
    expect(screen.getByRole('alert').textContent).toBe('Google did not answer. Try again in a minute.');
  });

  it('never takes words from the address', () => {
    window.history.replaceState(null, '', '/?signin_error=failed&error_description=Call+this+number');
    render(<GoogleButton />);
    expect(screen.getByRole('alert').textContent).not.toMatch(/Call this number/);
  });

  it('keeps quiet where told to, and takes a theme', () => {
    window.history.replaceState(null, '', '/?signin_error=failed');
    render(<GoogleButton showError={false} theme="dark" fullWidth />);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('link').className).toContain('rak-google-button--dark');
    expect(screen.getByRole('link').className).toContain('rak-google-button--full');
  });
});
