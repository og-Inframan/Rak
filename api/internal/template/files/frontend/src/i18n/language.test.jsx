import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import LanguagePicker from '../components/LanguagePicker.jsx';
import { ToastProvider } from '../components/Toast.jsx';
import { LanguageProvider, usePersonLanguage, useWords, word } from './language.jsx';

// The language a person reads the app in: chosen in the picker, kept on the
// device, said on the page's <html lang>, and kept on the person where the
// app has sign-in.

const THREE = ['hi', 'en', 'hinglish'];

function Back() {
  const t = useWords();
  return <p>{t('shell.back')}</p>;
}

function app(languages = THREE, extra = null) {
  return render(
    <LanguageProvider languages={languages}>
      <ToastProvider>
        <LanguagePicker />
        <Back />
        {extra}
      </ToastProvider>
    </LanguageProvider>,
  );
}

// Each test starts with nothing chosen on the device.
beforeEach(() => {
  window.localStorage.clear();
});

test('an app of one language has no picker', () => {
  app(['en']);
  expect(screen.queryByRole('button', { name: /language/i })).toBeNull();
  expect(screen.getByText('Back')).toBeInTheDocument();
});

test('the app starts in its default language, and a choice is kept on the device', async () => {
  app();
  expect(screen.getByText('वापस')).toBeInTheDocument();
  expect(document.documentElement.lang).toBe('hi');
  await userEvent.click(screen.getByRole('button', { name: /भाषा/ }));
  expect(screen.getByRole('dialog', { name: 'अपनी भाषा चुनें' })).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Hinglish' }));
  expect(screen.getByText('Wapas')).toBeInTheDocument();
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(document.documentElement.lang).toBe('hi-Latn');
  expect(window.localStorage.getItem('app-language')).toBe('hinglish');
  // Outside a component, word() says the same.
  expect(word('shell.back')).toBe('Wapas');
});

test('a visit starts in the language chosen on the device before', () => {
  window.localStorage.setItem('app-language', 'en');
  app();
  expect(screen.getByText('Back')).toBeInTheDocument();
});

test('a language the app does not offer is passed over', () => {
  window.localStorage.setItem('app-language', 'fr');
  app();
  expect(screen.getByText('वापस')).toBeInTheDocument();
});

test('Hindi loads a Devanagari font', () => {
  app();
  expect(document.head.querySelector('link[data-font="Noto Sans Devanagari"]')).not.toBeNull();
});

function Person({ saved, save }) {
  usePersonLanguage(saved, save);
  return null;
}

test("the person's saved language is taken as it is read, and a choice is saved on them", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const { rerender } = app(THREE, <Person saved={null} save={save} />);
  expect(screen.getByText('वापस')).toBeInTheDocument();
  const again = (saved) => (
    <LanguageProvider languages={THREE}>
      <ToastProvider>
        <LanguagePicker />
        <Back />
        <Person saved={saved} save={save} />
      </ToastProvider>
    </LanguageProvider>
  );
  rerender(again('en'));
  expect(screen.getByText('Back')).toBeInTheDocument();
  expect(save).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole('button', { name: /Language/ }));
  await userEvent.click(screen.getByRole('button', { name: 'हिन्दी' }));
  expect(save).toHaveBeenCalledWith('hi');
  expect(screen.getByText('वापस')).toBeInTheDocument();
});

test('a choice that could not be saved on the person says so, and is kept on the device', async () => {
  const save = vi.fn().mockRejectedValue(new Error('offline'));
  app(THREE, <Person saved={null} save={save} />);
  await userEvent.click(screen.getByRole('button', { name: /भाषा/ }));
  await userEvent.click(screen.getByRole('button', { name: 'English' }));
  expect(await screen.findByText(/could not be saved to your account/)).toBeInTheDocument();
  expect(window.localStorage.getItem('app-language')).toBe('en');
});
