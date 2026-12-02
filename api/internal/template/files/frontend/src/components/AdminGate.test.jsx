// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { word } from '../i18n/language.jsx';

let AdminGate;
let useAdmin;
let getAdminPIN;
beforeEach(async () => {
  vi.resetModules(); // who is signed in, in one test, is not the next one's
  sessionStorage.clear();
  ({ AdminGate, useAdmin } = await import('./AdminGate.jsx'));
  ({ getAdminPIN } = await import('../lib/api.js'));
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function respond(status, body) {
  if (status === 204) return new Response(null, { status });
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

/** A backend whose answers are given by path, each a list taken in turn (the last kept). */
function backend(answers) {
  const calls = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url, init = {}) => {
      calls.push({ url, init, body: init.body ? JSON.parse(init.body) : undefined });
      const list = answers[url];
      if (!list || list.length === 0) throw new Error(`nothing for ${url}`);
      const next = list.length > 1 ? list.shift() : list[0];
      if (next instanceof Error) throw next;
      return respond(next[0], next[1]);
    }),
  );
  return calls;
}

const pinNeeded = [401, { error: 'The admin PIN is needed.', code: 'pin_needed', access: 'pin' }];
const wrongPIN = [401, { error: 'That PIN is not right.', code: 'wrong_pin', access: 'pin' }];
const signedOut = [401, { error: 'Sign in to open the admin page.', code: 'signed_out', access: 'sign-in' }];
const stranger = { id: 'u9', name: '', email: 'stranger@gmail.com', phone: '', picture: '' };
const notStaff = [
  403,
  {
    error: 'You are signed in as stranger@gmail.com, who is not on this app’s staff.',
    code: 'not_staff',
    access: 'sign-in',
    user: stranger,
  },
];
const ravi = { id: 'u2', name: '', email: '', phone: '+919876543210', picture: '' };

/** What the admin page shows: who is in. */
function Who() {
  const { access, owner, user, leave } = useAdmin();
  return (
    <>
      <p data-testid="who">
        {access} {owner ? 'owner' : 'staff'} {user ? user.phone || user.email : 'no user'}
      </p>
      <button type="button" onClick={() => leave()}>
        Leave
      </button>
    </>
  );
}

function renderGate() {
  return render(
    <AdminGate>
      <Who />
    </AdminGate>,
  );
}

const checks = (calls) => calls.filter((c) => c.url === '/api/admin/check');

async function enterPIN(pin) {
  fireEvent.change(screen.getByLabelText(word('admin.pin')), { target: { value: pin } });
  await act(async () => fireEvent.click(screen.getByRole('button', { name: word('admin.open') })));
}

describe('AdminGate with a PIN', () => {
  it('asks for the PIN, says a wrong one is wrong, and opens on the right one', async () => {
    const calls = backend({ '/api/admin/check': [pinNeeded, wrongPIN, [204]] });
    renderGate();
    await screen.findByLabelText(word('admin.pin'));
    expect(screen.queryByRole('alert')).toBeNull();

    await enterPIN('111111');
    expect(checks(calls)[1].init.headers['X-Admin-PIN']).toBe('111111');
    expect(await screen.findByRole('alert')).toHaveTextContent('That PIN is not right.');
    expect(getAdminPIN()).toBe(''); // a wrong PIN is not kept

    await enterPIN(' 246810 ');
    expect(checks(calls)[2].init.headers['X-Admin-PIN']).toBe('246810');
    expect(await screen.findByTestId('who')).toHaveTextContent('pin owner no user');
    expect(getAdminPIN()).toBe('246810'); // kept for the tab, for api(path, { admin: true })
  });

  it('opens at once with a PIN the tab kept, and leaving forgets it', async () => {
    sessionStorage.setItem('admin-pin', '246810');
    const calls = backend({ '/api/admin/check': [[204]] });
    renderGate();
    expect(await screen.findByTestId('who')).toHaveTextContent('pin owner');
    expect(checks(calls)[0].init.headers['X-Admin-PIN']).toBe('246810');

    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Leave' })));
    expect(await screen.findByLabelText(word('admin.pin'))).toBeInTheDocument();
    expect(getAdminPIN()).toBe('');
  });

  it('says so when the app has no PIN set', async () => {
    backend({ '/api/admin/check': [[401, { error: 'This app has no admin PIN set.', code: 'no_pin', access: 'pin' }]] });
    renderGate();
    expect(await screen.findByRole('alert')).toHaveTextContent('This app has no admin PIN set.');
    expect(screen.queryByLabelText(word('admin.pin'))).toBeNull();
  });
});

describe('AdminGate with the staff’s sign-in', () => {
  it('shows Google and the phone sign-in, then opens for a member of the staff', async () => {
    const calls = backend({
      '/api/admin/check': [signedOut, [200, { access: 'sign-in', owner: false, user: ravi }]],
      '/api/auth/otp/send': [[200, { sent: true, expires_in: 300, resend_after: 30 }]],
      '/api/auth/otp/verify': [[200, { verified: true, user: ravi }]],
    });
    renderGate();
    expect(await screen.findByRole('heading', { name: word('admin.signInTitle') })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: word('kit.google.continue') }).getAttribute('href')).toMatch(
      /^\/api\/auth\/google\/start\?next=/,
    );
    expect(screen.queryByLabelText(word('admin.pin'))).toBeNull();

    fireEvent.change(screen.getByLabelText(word('kit.phone.label')), { target: { value: '98765 43210' } });
    await act(async () => fireEvent.click(screen.getByRole('button', { name: word('kit.phone.send') })));
    fireEvent.change(document.querySelector('.rak-input--code'), { target: { value: '123456' } });
    await act(async () => fireEvent.click(screen.getByRole('button', { name: word('kit.phone.signIn') })));

    expect(await screen.findByTestId('who')).toHaveTextContent('sign-in staff +919876543210');
    expect(checks(calls)).toHaveLength(2);
  });

  it('opens for the owner, who may do more', async () => {
    const asha = { id: 'u1', name: 'Asha', email: 'asha.bakes@gmail.com', phone: '', picture: '' };
    backend({ '/api/admin/check': [[200, { access: 'sign-in', owner: true, user: asha }]] });
    renderGate();
    expect(await screen.findByTestId('who')).toHaveTextContent('sign-in owner asha.bakes@gmail.com');
  });

  it('tells someone who is not on the staff, and lets them sign out and try another account', async () => {
    const calls = backend({
      '/api/admin/check': [notStaff, signedOut],
      '/api/auth/logout': [[204]],
    });
    renderGate();
    expect(await screen.findByRole('heading', { name: word('admin.notStaff') })).toBeInTheDocument();
    expect(screen.getByText(/signed in as stranger@gmail\.com/)).toBeInTheDocument();
    expect(screen.queryByTestId('who')).toBeNull();

    await act(async () =>
      fireEvent.click(screen.getByRole('button', { name: word('admin.signOut') })),
    );
    expect(calls.some((c) => c.url === '/api/auth/logout' && c.init.method === 'POST')).toBe(true);
    expect(await screen.findByRole('heading', { name: word('admin.signInTitle') })).toBeInTheDocument();
  });

  it('leaving signs out', async () => {
    const calls = backend({
      '/api/admin/check': [[200, { access: 'sign-in', owner: false, user: ravi }], signedOut],
      '/api/auth/logout': [[204]],
    });
    renderGate();
    await screen.findByTestId('who');
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Leave' })));
    expect(calls.some((c) => c.url === '/api/auth/logout')).toBe(true);
    expect(await screen.findByRole('heading', { name: word('admin.signInTitle') })).toBeInTheDocument();
  });
});

it('says when the app cannot be reached, and tries again', async () => {
  backend({ '/api/admin/check': [new TypeError('offline'), [204]] });
  renderGate();
  expect(await screen.findByText(word('api.offline'))).toBeInTheDocument();
  await act(async () => fireEvent.click(screen.getByRole('button', { name: word('state.retry') })));
  await waitFor(() => expect(screen.getByTestId('who')).toHaveTextContent('pin owner'));
});

it('useAdmin is only for what AdminGate shows', () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  expect(() => render(<Who />)).toThrow(/only for what AdminGate shows/);
});
