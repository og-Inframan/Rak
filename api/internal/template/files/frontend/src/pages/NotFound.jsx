import { Link } from 'react-router-dom';
import { useScreen } from '../components/Layout.jsx';
import { useWords } from '../i18n/language.jsx';

export default function NotFound() {
  const t = useWords();
  useScreen({ title: t('notFound.title') });
  return (
    <section className="state" aria-labelledby="not-found-title">
      <h1 id="not-found-title">{t('notFound.title')}</h1>
      <p className="muted">{t('notFound.text')}</p>
      <Link to="/" className="button">
        {t('notFound.home')}
      </Link>
    </section>
  );
}
