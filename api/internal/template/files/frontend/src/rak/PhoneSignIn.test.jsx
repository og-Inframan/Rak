// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { word } from '../i18n/language.jsx';

let PhoneSignIn;
let useUser;
let indianMobile;
beforeEach(async () => {
  vi.resetModules(); // a sign-in in one test is not the next one's
  ({ PhoneSignIn, indianMobile } = await import('./PhoneSignIn.jsx'));
  ({ useUser } = await import('./useUser.js'));
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function respond(status, body) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

const user = { id: 'u1', name: '', email: '', phone: '+919876543210', picture: '' };

/** A backend whose answers are given by path, each a list taken in turn. */
function backend(answers) {
  const calls = [];
  const fetch = vi.fn(async (url, init = {}) => {
    calls.push({ url, body: init.body ? JSON.parse(init.body) : undefined, init });
    const list = answers[url];
    if (!list || list.length === 0) throw new Error(`nothing for ${url}`);
    const next = list.length > 1 ? list.shift() : list[0];
    if (next instanceof Error) throw next;
    return respond(next[0], next[1]);
  });
  vi.stubGlobal('fetch', fetch);
  return calls;
}

function typeNumber(value) {
  fireEvent.change(screen.getByLabelText(word('kit.phone.label')), { target: { value } });
}

async function sendCode(value = '98765 43210') {
  typeNumber(value);
  await act(async () => fireEvent.click(screen.getByRole('button', { name: word('kit.phone.send') })));
}

async function enterCode(code) {
  fireEvent.change(document.querySelector('.rak-input--code'), { target: { value: code } });
  await act(async () => fireEvent.click(screen.getByRole('button', { name: word('kit.phone.signIn') })));
}

describe('PhoneSignIn', () => {
  it('sends a code, then signs in with it', async () => {
    const calls = backend({
      '/api/auth/me': [[401, { error: 'You are not signed in.', code: 'signed_out' }]],
      '/api/auth/otp/send': [[200, { sent: true, expires_in: 300, resend_after: 30 }]],
      '/api/auth/otp/verify': [
        [200, { verified: false, attempts_left: 4 }],
        [200, { verified: true, user }],
      ],
    });
    const onSignedIn = vi.fn();
    function Page() {
      const { user: u } = useUser();
      return (
        <>
          <p data-testid="who">{u ? u.phone : 'nobody'}</p>
          <PhoneSignIn onSignedIn={onSignedIn} />
        </>
      );
    }
    render(<Page />);
    await waitFor(() => expect(screen.getByTestId('who').textContent).toBe('nobody'));
    calls.length = 0; // useUser's question

    await sendCode('+91 98765 43210');
    expect(calls[0]).toMatchObject({ url: '/api/auth/otp/send', body: { phone: '9876543210' } });
    expect(calls[0].init.credentials).toBe('same-origin');
    expect(screen.getByRole('status').textContent).toBe(word('kit.phone.sent', { phone: '+91 98765 43210' }));
    const code = screen.getByLabelText(word('kit.phone.codeSentTo', { phone: '+91 98765 43210' }));
    expect(code.getAttribute('autocomplete')).toBe('one-time-code');
    expect(code.getAttribute('inputmode')).toBe('numeric');
    expect(document.activeElement).toBe(code);

    await enterCode('111111');
    expect(screen.getByRole('alert').textContent).toBe(word('kit.phone.wrongMany', { count: 4 }));
    expect(onSignedIn).not.toHaveBeenCalled();

    await enterCode('12 34 56');
    expect(calls[2].body).toEqual({ phone: '9876543210', code: '123456' });
    expect(onSignedIn).toHaveBeenCalledWith(user);
    expect(screen.getByTestId('who').textContent).toBe('+919876543210');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('checks the number before sending it', async () => {
    const calls = backend({});
    render(<PhoneSignIn />);
    // Nothing is focused as the form first shows.
    expect(document.activeElement).toBe(document.body);
    await sendCode('12345');
    expect(screen.getByRole('alert').textContent).toBe(word('kit.phone.badNumber'));
    expect(screen.getByLabelText(word('kit.phone.label')).getAttribute('aria-invalid')).toBe('true');
    expect(calls).toHaveLength(0);
  });

  it("shows the backend's sentence for a refusal", async () => {
    backend({
      '/api/auth/otp/send': [[429, { error: 'Wait 25 seconds before asking for another code.', code: 'too_many', retry_after: 25 }]],
    });
    render(<PhoneSignIn />);
    await sendCode();
    expect(screen.getByRole('alert').textContent).toBe('Wait 25 seconds before asking for another code.');
    expect(screen.getByLabelText(word('kit.phone.label'))).toBeTruthy(); // still on the number
  });

  it('says so when the app cannot be reached', async () => {
    backend({ '/api/auth/otp/send': [new TypeError('Failed to fetch')] });
    render(<PhoneSignIn />);
    await sendCode();
    expect(screen.getByRole('alert').textContent).toBe(word('kit.offline'));
  });

  it('offers to send again after 30 seconds', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
    const calls = backend({
      '/api/auth/otp/send': [[200, { sent: true, expires_in: 300, resend_after: 30 }]],
    });
    render(<PhoneSignIn />);
    await sendCode();
    // The resend button, whatever its words say of the wait.
    const again = () => document.querySelector('.rak-phone__actions button');
    expect(again().textContent).toBe(word('kit.phone.sendAgainIn', { seconds: 30 }));
    expect(again().disabled).toBe(true);
    await act(async () => vi.advanceTimersByTimeAsync(12_000));
    expect(again().textContent).toBe(word('kit.phone.sendAgainIn', { seconds: 18 }));
    await act(async () => vi.advanceTimersByTimeAsync(18_000));
    expect(again().textContent).toBe(word('kit.phone.sendAgain'));
    expect(again().disabled).toBe(false);
    await act(async () => fireEvent.click(again()));
    expect(calls).toHaveLength(2);
    expect(calls[1].body).toEqual({ phone: '9876543210' });
    expect(again().textContent).toBe(word('kit.phone.sendAgainIn', { seconds: 30 }));
  });

  it('tells an expired code from a wrong one, and lets the person start over', async () => {
    backend({
      '/api/auth/otp/send': [[200, { sent: true, expires_in: 300, resend_after: 30 }]],
      '/api/auth/otp/verify': [
        [200, { verified: false, expired: true }],
        [200, { verified: false, attempts_left: 0 }],
      ],
    });
    render(<PhoneSignIn />);
    await sendCode();
    await enterCode('123456');
    expect(screen.getByRole('alert').textContent).toBe(word('kit.phone.expired'));
    expect(screen.getByRole('button', { name: word('kit.phone.sendAgain') }).disabled).toBe(false);
    await enterCode('123456');
    expect(screen.getByRole('alert').textContent).toBe(word('kit.phone.locked'));
    await enterCode('12');
    expect(screen.getByRole('alert').textContent).toBe(word('kit.phone.badCode'));

    fireEvent.click(screen.getByRole('button', { name: word('kit.phone.another') }));
    expect(document.activeElement).toBe(screen.getByLabelText(word('kit.phone.label')));
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

describe('indianMobile', () => {
  it.each([
    ['9876543210', '9876543210'],
    ['+91 98765 43210', '9876543210'],
    ['919876543210', '9876543210'],
    ['09876543210', '9876543210'],
    ['98765-43210', '9876543210'],
    ['5876543210', null],
    ['987654321', null],
    ['', null],
  ])('%s is %s', (input, want) => {
    expect(indianMobile(input)).toBe(want);
  });
});
