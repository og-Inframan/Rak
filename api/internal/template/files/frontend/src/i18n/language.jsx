import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { LANGUAGES } from '../app.js';
import { LANGUAGE_INFO, WORDS } from './words.js';

// The app's language: which of LANGUAGES a person reads it in, kept on their
// device, and every word of i18n/words.js said in it.
//
//   const t = useWords();
//   <h1>{t('orders.title')}</h1>
//   <p>{t('orders.count', { count: orders.length })}</p>
//
//   const { language, languages, choose } = useLanguage();
//
// main.jsx puts LanguageProvider around the app. word(id, vars) says a word
// outside a component (lib/api.js's sentences), in the language chosen.
//
// A word missing from the table, or a language missing from its row, is
// never shown in another language without a sound: in development and tests
// it throws, so the page and its test fail; in the built app the default
// language's word is shown and the miss is logged.
//
// Where the app has sign-in, the choice is kept on the person too, so it
// follows them to another phone: read it with the person, and
//
//   usePersonLanguage(person?.language, (id) => savePersonLanguage(id));
//
// in the component that has the person. Their saved language is taken as it
// arrives, and each choice after it is saved through the second argument.

const KEY = 'app-language';
const STRICT = import.meta.env.MODE !== 'production';

function readDevice() {
  try {
    return window.localStorage.getItem(KEY);
  } catch {
    return null; // storage refused: a private window, a sandboxed frame
  }
}

function writeDevice(id) {
  try {
    window.localStorage.setItem(KEY, id);
  } catch {
    // Not kept: the choice lasts this visit.
  }
}

/** The language a visit starts in: the one chosen on this device, else the app's default. */
export function initialLanguage(languages = LANGUAGES) {
  const saved = readDevice();
  return languages.includes(saved) ? saved : languages[0];
}

let current = initialLanguage();

function missing(problem, shown) {
  if (STRICT) {
    throw new Error(`i18n/words.js: ${problem}`);
  }
  console.error(`i18n/words.js: ${problem}`);
  return shown;
}

function fill(text, vars) {
  if (!vars) return text;
  return text.replace(/\{(\w+)\}/g, (all, name) => (name in vars ? String(vars[name]) : all));
}

/** Word id in language (the one chosen, unless given), its {names} filled from vars. */
export function word(id, vars, language = current) {
  const row = WORDS[id];
  if (!row) {
    return missing(`no row "${id}"`, id);
  }
  const text = row[language];
  if (typeof text !== 'string' || text === '') {
    return fill(missing(`the row "${id}" has no ${language}`, row[LANGUAGES[0]] ?? id), vars);
  }
  return fill(text, vars);
}

/** Whether the table has a row id: for an id made from data (a server's error code). */
export function hasWord(id) {
  return Object.prototype.hasOwnProperty.call(WORDS, id);
}

const fontsLoaded = new Set();

// Loads the Google Font of each language's script that the app's own fonts
// may lack. Its stylesheet names each subset's characters, so the browser
// downloads the font only where a page shows them.
function loadFonts(languages) {
  if (typeof document === 'undefined') return;
  for (const id of languages) {
    const family = LANGUAGE_INFO[id]?.font;
    if (!family || fontsLoaded.has(family)) continue;
    fontsLoaded.add(family);
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = `https://fonts.googleapis.com/css2?family=${family.replace(/ /g, '+')}:wght@400;500;600;700&display=swap`;
    link.dataset.font = family;
    document.head.appendChild(link);
  }
}

function saySet(language) {
  current = language;
  if (typeof document !== 'undefined') {
    document.documentElement.lang = LANGUAGE_INFO[language]?.lang || language;
  }
}

// Outside a provider (a component's own test), the language a visit starts in.
const LanguageContext = createContext({
  language: current,
  languages: LANGUAGES,
  choose: async () => {},
  adopt: () => {},
  saver: { current: null },
});

export function LanguageProvider({ children, languages = LANGUAGES }) {
  const [language, setLanguage] = useState(() => initialLanguage(languages));
  const saver = useRef(null);
  // Said before the page renders, so word() outside a component agrees.
  saySet(language);

  useEffect(() => {
    loadFonts(languages);
  }, [languages]);

  // A person's choice: kept on the device, and saved on the person where
  // the app knows who they are (usePersonLanguage). Resolves once saved;
  // rejects where it could not be saved on the person.
  const choose = useCallback(
    async (id) => {
      if (!languages.includes(id)) return;
      setLanguage(id);
      writeDevice(id);
      if (saver.current) {
        await saver.current(id);
      }
    },
    [languages],
  );

  // The language saved on the person, taken as it is read.
  const adopt = useCallback(
    (id) => {
      if (!languages.includes(id)) return;
      setLanguage(id);
      writeDevice(id);
    },
    [languages],
  );

  const value = useMemo(() => ({ language, languages, choose, adopt, saver }), [language, languages, choose, adopt]);
  return <LanguageContext.Provider value={value}>{children}</LanguageContext.Provider>;
}

/** { language, languages, choose }: the language chosen, the app's, and choose(id). */
export function useLanguage() {
  const { language, languages, choose } = useContext(LanguageContext);
  return { language, languages, choose };
}

/** t(id, vars): a word of i18n/words.js in the language chosen. */
export function useWords() {
  const { language } = useContext(LanguageContext);
  return useCallback((id, vars) => word(id, vars, language), [language]);
}

/**
 * Keeps the language on the signed-in person: saved is the language their
 * record holds (null before it is read, or for no one signed in), save(id)
 * stores a new choice on it and resolves once stored.
 */
export function usePersonLanguage(saved, save) {
  const { adopt, saver } = useContext(LanguageContext);
  useEffect(() => {
    if (saved) adopt(saved);
  }, [saved, adopt]);
  useEffect(() => {
    if (!save) return undefined;
    saver.current = save;
    return () => {
      if (saver.current === save) saver.current = null;
    };
  }, [save, saver]);
}
