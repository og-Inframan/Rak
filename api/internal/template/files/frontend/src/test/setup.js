import '@testing-library/jest-dom/vitest';

// jsdom lays nothing out: a new screen's scroll to its top is a no-op here.
window.scrollTo = () => {};

// Tests read the app in English where it offers English (app.js's
// LANGUAGES), whatever its default: a test finds a word of the table by
// word('id') (i18n/language.jsx), right in any language, and a test of a
// language gives LanguageProvider its languages.
function inEnglish() {
  try {
    window.localStorage.setItem('app-language', 'en');
  } catch {
    // No storage: the app's default.
  }
}
inEnglish();
beforeEach(inEnglish);
