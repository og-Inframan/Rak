import { useEffect } from 'react';
import { APP_NAME } from '../app.js';
import { useWords } from '../i18n/language.jsx';

// The page the app shows until its first screens are built.
export default function Home() {
  const t = useWords();
  useEffect(() => {
    document.title = t('home.title', { app: APP_NAME });
  }, [t]);
  return (
    <section className="coming" aria-labelledby="coming-title">
      <span className="coming__mark" aria-hidden="true" />
      <h1 id="coming-title">{t('home.heading')}</h1>
      <p className="muted">{t('home.text')}</p>
    </section>
  );
}
