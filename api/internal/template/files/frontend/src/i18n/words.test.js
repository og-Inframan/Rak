import { LANGUAGES } from '../app.js';
import { readFileSync } from 'node:fs';
import { word } from './language.jsx';
import { LANGUAGE_INFO, WORDS } from './words.js';

// The words table is whole: every row in every language the app offers, with
// the same {names}, and every word the code asks for by its id is a row.

// npm test runs in frontend/.
const styles = readFileSync(`${process.cwd()}/src/styles.css`, 'utf8');

const names = (text) => [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();

test('every language the app offers is one the table knows how to write', () => {
  expect(LANGUAGES.length).toBeGreaterThan(0);
  expect(new Set(LANGUAGES).size).toBe(LANGUAGES.length);
  for (const id of LANGUAGES) {
    expect(LANGUAGE_INFO[id], `LANGUAGE_INFO has no ${id}`).toBeTruthy();
    const font = LANGUAGE_INFO[id].font;
    if (font) {
      const named = new RegExp(`--font-scripts:[^;]*["']${font}["']`);
      expect(styles, `styles.css's --font-scripts does not name ${font}, ${id}'s font`).toMatch(named);
    }
  }
});

test('every row has every language of the app, with the same {names}', () => {
  const problems = [];
  for (const [id, row] of Object.entries(WORDS)) {
    const want = names(row[LANGUAGES[0]] ?? '');
    for (const language of LANGUAGES) {
      const text = row[language];
      if (typeof text !== 'string' || text.trim() === '') {
        problems.push(`${id} has no ${language}`);
      } else if (names(text).join() !== want.join()) {
        problems.push(
          `${id}'s ${language} fills {${names(text).join(', ')}}, its ${LANGUAGES[0]} {${want.join(', ')}}`,
        );
      }
    }
  }
  expect(problems).toEqual([]);
});

// The code's own sources, as written: each t('id') and word('id') it asks for.
const sources = import.meta.glob(['../**/*.{js,jsx}', '!../**/*.test.{js,jsx}'], {
  query: '?raw',
  import: 'default',
  eager: true,
});

// t('id') and word('id') in the code, and a tab's { word: 'id' }; what its
// comments show is left out.
const ASKED = /\b(?:t|word)\(\s*['"]([\w.-]+)['"]|\bword:\s*['"]([\w.-]+)['"]/g;

test('every word the code asks for is a row of the table', () => {
  const asked = new Map();
  for (const [file, text] of Object.entries(sources)) {
    const code = text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');
    for (const m of code.matchAll(ASKED)) {
      const id = m[1] || m[2];
      if (!asked.has(id)) asked.set(id, file.replace(/^\.\.\//, 'src/').replace(/^\.\//, 'src/i18n/'));
    }
  }
  expect(asked.size).toBeGreaterThan(0);
  const missing = [...asked].filter(([id]) => !WORDS[id]).map(([id, file]) => `${id} (${file})`);
  expect(missing).toEqual([]);
});

test('a word not in the table is never shown in another language without a sound', () => {
  expect(() => word('no.such.word')).toThrow(/no row "no.such.word"/);
  const [first] = Object.keys(WORDS);
  expect(() => word(first, undefined, 'xx')).toThrow(/has no xx/);
});

test('a word fills its {names}', () => {
  const [id, row] = Object.entries(WORDS).find(([, r]) => names(r[LANGUAGES[0]] ?? '').length > 0) || [];
  if (!id) return;
  const vars = Object.fromEntries(names(row[LANGUAGES[0]]).map((n) => [n, `<${n}>`]));
  const said = word(id, vars, LANGUAGES[0]);
  for (const n of Object.keys(vars)) expect(said).toContain(`<${n}>`);
  expect(said).not.toMatch(/\{\w+\}/);
});
