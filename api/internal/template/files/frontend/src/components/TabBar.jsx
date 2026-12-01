import { NavLink } from 'react-router-dom';
import { useWords } from '../i18n/language.jsx';
import Icon from './Icon.jsx';

// The app's sections: a bar of tabs at the bottom of a phone's screen, and
// the same links in the header on a computer (Layout). The tabs are the
// routes of routes.jsx with a `tab`, in their order, 2 to 5 of them; a tab
// stays lit on the screens under it (/orders on /orders/12).

export function TabLinks({ tabs, className }) {
  const t = useWords();
  return tabs.map((tab) => (
    <NavLink key={tab.path} to={tab.path} end={tab.path === '/'} className={className}>
      <Icon name={tab.tab.icon} />
      <span>{t(tab.tab.word)}</span>
    </NavLink>
  ));
}

export default function TabBar({ tabs }) {
  const t = useWords();
  return (
    <nav className="tabbar" aria-label={t('shell.sections')}>
      <TabLinks tabs={tabs} className="tabbar__link" />
    </nav>
  );
}
