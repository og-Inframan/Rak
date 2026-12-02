# The app's frame

What every screen of the app is drawn in and with: a phone app's shell, its
words in every language it offers, and the checks that keep a screen from
breaking. RAK keeps this file. An app made before the frame (no
frontend/src/i18n/) has none of it: keep to the app's own ways, and bring
the frame in only when the owner asks (the last section).

## Screens and the shell

- Every screen is a route of frontend/src/routes.jsx: its path and element,
  `tab` for one of the app's sections, `example` for a path with :params.
  Layout (components/Layout.jsx) draws it: a header with APP_NAME and the
  language picker; on a phone a tab bar of the routes with a `tab` (2 to 5:
  SPEC.md's main sections, home first, Account last where people sign in)
  and a back bar on a screen that is not a tab; on a computer the tabs are
  the header's links.
- A screen that is not a tab calls `useScreen({ title: t('…'), back:
  '/orders' })`: the back bar's title, the browser's, and where back goes
  when the screen was opened directly (a shared link).
- Use the frame's components, each said at its top, never one of your own
  for the same: Sheet (a choice, a short form, a confirmation of what cannot
  be undone; never window.confirm or alert), useToast (what just happened),
  ActionBar (a screen's main action, at the bottom of a phone), Loaded and
  the skeletons, Icon, LanguagePicker and LanguageList, and ProfileForm's
  useSaveForm, Field and SaveButton for every form that saves (Save off
  until something changes, Saving…, a toast once saved, Save off again,
  each error under its field).
- Nothing fixed to the screen (position: fixed) inside a page: the page's
  transition carries it. Draw it in document.body with Portal (Sheet.jsx),
  as Sheet, Toast and ActionBar are.
- Keep styles.css's base: no tap flash, no text selected or long-press menu
  on what is pressed, a press that answers, fields at 16px, the safe areas,
  nothing wider than a 360px screen (a long word wraps, a table scrolls in
  a box of its own). Tap targets are 44px at least. Motion is short, and
  stops for prefers-reduced-motion: add a new animation to that block.
- With sign-in, the account screen is a tab: ProfileForm with the person's
  details, their language and Log out (src/rak's signOut), which asks first.
- Step 1 writes the frame into .rak/design-notes.md: the tabs, the
  languages, and which of these components the screens use.

## Words, in every language

- app.js's LANGUAGES is SPEC.md's Language line, its default first, by the
  ids of i18n/words.js's LANGUAGE_INFO (en, hi, hinglish). A language it
  lacks gets a line there, its script's font in styles.css's
  --font-scripts. Set it in step 1; one language is an app with no picker.
- Every string a person reads is a row of i18n/words.js, in every language
  of LANGUAGES, shown with `t('id', vars)` of useWords() (word() outside a
  component): headings, buttons, labels, hints, placeholders, aria-labels,
  empty states, errors, toasts, page titles. Never text in JSX: `npm run
  lint` fails on it. Write each language for the people who read it: Hindi
  in Devanagari, Hinglish in Latin letters as people text it; a number, a
  price or a name stays as it is.
- `npm test` fails until every row has every language with the same
  {names}, and every t('id') of the code is a row. A word missing throws in
  development and in tests; the built app never shows another language in
  its place without logging it.
- Sample content and what the owner adds (products, prices, descriptions)
  are data, shown as written, unless SPEC.md gives them in each language:
  then a field per language (name_hi), shown by the language chosen.
- The choice is kept on the device. Where people sign in, keep it on the
  person too: a `language` field on their record, read with them and given
  to `usePersonLanguage(person?.language, (id) => saveIt(id))`.
- A sentence the server writes (an API's error, a rule of app.yaml) comes
  in the default language: where the app has more than one, say the error
  by its code, `hasWord(id) ? t(id) : error.message` with id
  `error.${code}`, each code's row written.

## Loading without breaking

- A screen reads what it loads through useLoad (useApi with the Go backend)
  and shows it with Loaded (components/States.jsx): the skeleton shaped
  like what comes ('list', 'grid', 'detail') while it loads, the error with
  Try again, the empty state, then children(data). Never read data outside
  Loaded's children: until it has loaded it is undefined.
- An action (a tap that saves) catches its own error and says it, in the
  form or a toast. ErrorBoundary catches only what fails as a screen draws:
  the screen shows "Something went wrong on this screen" with Try again,
  the header and the tabs still there; main.jsx's catches the whole app.
- Give every name its value before the line that reads it, and import what
  you use: lint finds what the build and the tests pass.

## The checks

- `sh .rak/tc.sh check` runs `npm run lint` first (frontend/eslint.config.js:
  no-undef, which finds a missing import, no-use-before-define, the rules of
  hooks, the browser's confusing names, words/in-the-table), then the tests
  and the build. Fix what it says; never turn a rule off for a file. A line
  that must break one says why: `// eslint-disable-next-line
  words/in-the-table -- the shop's own name`.
- routes.test.jsx opens every route of every app (ROUTES_OF), its page as
  it is, while its calls wait and once they fail: a screen that goes blank
  or shows its error fails, with what failed. Never stub a page or skip a
  route there: fix the screen.
- A screen's own actions are tested beside it, wrapped as main.jsx wraps
  the app (AppProviders of App.jsx) where it needs the providers.

## Bringing the frame into an app made before it

Only when the owner asks for what it gives (an app that feels like a phone
app, more languages). One change, its screens as they were:

1. Lint: add eslint, eslint-plugin-react-hooks and globals to frontend's
   devDependencies, `"lint": "eslint ."` to its scripts, and an
   eslint.config.js with the rules above (words/in-the-table a rule of your
   own on JSX text and on aria-label, title, placeholder, alt and label).
   `sh .rak/tc.sh check` runs it once the script is there.
2. Words: app.js's LANGUAGES; i18n/words.js and i18n/language.jsx
   (LanguageProvider, useWords, word, useLanguage, usePersonLanguage, kept
   in localStorage, html lang set, a script's Google Font loaded); its
   test; every string moved into the table, screen by screen.
3. The shell: Portal, Sheet, Toast, ActionBar, Skeleton, ErrorBoundary,
   Icon and LanguagePicker in components/; Layout with the back bar and the
   tab bar; routes.jsx and routes.test.jsx; main.jsx wrapped in
   ErrorBoundary, LanguageProvider and ToastProvider; styles.css's base as
   above; Loaded and useLoad in States.jsx, each screen's loading moved
   onto them.
