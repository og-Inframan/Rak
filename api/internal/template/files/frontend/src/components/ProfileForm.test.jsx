import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError } from '../lib/api.js';
import ProfileForm from './ProfileForm.jsx';
import { ToastProvider } from './Toast.jsx';
import { word } from '../i18n/language.jsx';

// The account screen: Save only once something changed, Saving… while it
// saves, Saved, and Save off again after; what is wrong said under its
// field; Log out asked first.

const fields = [
  { name: 'name', label: 'Name', autoComplete: 'name', required: true },
  { name: 'phone', label: 'Mobile number', type: 'tel', readOnly: true },
];

function account(props) {
  return render(
    <ToastProvider>
      <ProfileForm fields={fields} initial={{ name: 'Asha', phone: '+91 98765 43210' }} onSave={vi.fn()} {...props} />
    </ToastProvider>,
  );
}

test('Save is off until something changes, and off again once saved', async () => {
  let finish;
  const onSave = vi.fn(() => new Promise((resolve) => (finish = resolve)));
  account({ onSave });
  const save = screen.getByRole('button', { name: word('form.save') });
  expect(save).toBeDisabled();
  await userEvent.clear(screen.getByLabelText('Name'));
  await userEvent.type(screen.getByLabelText('Name'), 'Asha Bakes');
  expect(save).toBeEnabled();
  await userEvent.click(save);
  expect(onSave).toHaveBeenCalledWith({ name: 'Asha Bakes', phone: '+91 98765 43210' });
  expect(screen.getByRole('button', { name: word('form.saving') })).toBeDisabled();
  finish({ name: 'Asha Bakes' });
  expect(await screen.findByText(word('form.saved'))).toBeInTheDocument();
  expect(screen.getByRole('button', { name: word('form.save') })).toBeDisabled();
});

test('putting a value back as it was turns Save off', async () => {
  account();
  const name = screen.getByLabelText('Name');
  await userEvent.type(name, 'x');
  expect(screen.getByRole('button', { name: word('form.save') })).toBeEnabled();
  await userEvent.type(name, '{Backspace}');
  expect(screen.getByRole('button', { name: word('form.save') })).toBeDisabled();
});

test('a field that must be filled is said under it, and nothing is sent', async () => {
  const onSave = vi.fn();
  account({ onSave });
  await userEvent.clear(screen.getByLabelText('Name'));
  await userEvent.click(screen.getByRole('button', { name: word('form.save') }));
  expect(onSave).not.toHaveBeenCalled();
  expect(screen.getByLabelText('Name')).toHaveAttribute('aria-invalid', 'true');
  expect(screen.getByLabelText('Name')).toHaveAccessibleDescription(word('form.required', { field: 'Name' }));
});

test("the server's refusal is said under its field, and Save stays on to try again", async () => {
  const onSave = vi
    .fn()
    .mockRejectedValue(
      new ApiError('Check the name.', 400, {
        error: 'Check the name.',
        fields: { name: 'A name is 2 letters at least.' },
      }),
    );
  account({ onSave });
  await userEvent.clear(screen.getByLabelText('Name'));
  await userEvent.type(screen.getByLabelText('Name'), 'A');
  await userEvent.click(screen.getByRole('button', { name: word('form.save') }));
  expect(await screen.findByText('A name is 2 letters at least.')).toBeInTheDocument();
  expect(screen.getByRole('alert')).toHaveTextContent(word('form.check'));
  expect(screen.getByRole('button', { name: word('form.save') })).toBeEnabled();
});

test('Log out asks first, and logs out once confirmed', async () => {
  const onSignOut = vi.fn().mockResolvedValue(undefined);
  account({ onSignOut });
  await userEvent.click(screen.getByRole('button', { name: word('account.signOut') }));
  const dialog = screen.getByRole('dialog', { name: word('account.signOutTitle') });
  expect(onSignOut).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole('button', { name: word('form.cancel') }));
  expect(screen.queryByRole('dialog')).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: word('account.signOut') }));
  const confirm = screen
    .getAllByRole('button', { name: word('account.signOut') })
    .find((b) => screen.getByRole('dialog').contains(b));
  await userEvent.click(confirm);
  expect(onSignOut).toHaveBeenCalledOnce();
  expect(dialog).not.toBeInTheDocument();
});
