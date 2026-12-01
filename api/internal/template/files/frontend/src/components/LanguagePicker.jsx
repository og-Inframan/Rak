import { useState } from 'react';
import { LANGUAGE_INFO } from '../i18n/words.js';
import { useLanguage, useWords, word } from '../i18n/language.jsx';
import Icon from './Icon.jsx';
import Sheet from './Sheet.jsx';
import { useToast } from './Toast.jsx';

// The language picker: a button in the header that opens a sheet of the
// app's languages, each named in its own words. It draws nothing where the
// app has one language. LanguageList is the same choice in a page of its
// own (the account screen's Language).

export function LanguageList({ onChosen }) {
  const toast = useToast();
  const { language, languages, choose } = useLanguage();

  async function pick(id) {
    onChosen?.();
    try {
      await choose(id);
    } catch {
      // Said in the language just chosen.
      toast(word('shell.languageNotSaved', undefined, id), { tone: 'error' });
    }
  }

  return (
    <ul className="choice-list" role="list">
      {languages.map((id) => {
        const on = id === language;
        return (
          <li key={id}>
            <button
              type="button"
              className={`choice${on ? ' choice--on' : ''}`}
              aria-pressed={on}
              lang={LANGUAGE_INFO[id]?.lang}
              onClick={() => pick(id)}
              data-autofocus={on ? '' : undefined}
            >
              <span>{LANGUAGE_INFO[id]?.name || id}</span>
              {on ? <Icon name="check" size={20} /> : null}
            </button>
          </li>
        );
      })}
    </ul>
  );
}

export default function LanguagePicker() {
  const t = useWords();
  const { language, languages } = useLanguage();
  const [open, setOpen] = useState(false);
  if (languages.length < 2) return null;
  return (
    <>
      <button type="button" className="lang-button" onClick={() => setOpen(true)} aria-haspopup="dialog">
        <Icon name="language" size={20} />
        <span className="visually-hidden">{t('shell.language')}: </span>
        <span lang={LANGUAGE_INFO[language]?.lang}>{LANGUAGE_INFO[language]?.name || language}</span>
      </button>
      <Sheet open={open} onClose={() => setOpen(false)} title={t('shell.chooseLanguage')}>
        <LanguageList onChosen={() => setOpen(false)} />
      </Sheet>
    </>
  );
}
