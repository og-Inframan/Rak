import { createContext, Suspense, useContext, useEffect, useState } from 'react';
import { Link, Outlet, useLocation, useNavigate, useNavigationType } from 'react-router-dom';
import { APP_NAME } from '../app.js';
import { useWords } from '../i18n/language.jsx';
import ErrorBoundary from './ErrorBoundary.jsx';
import Icon from './Icon.jsx';
import LanguagePicker from './LanguagePicker.jsx';
import { Loading } from './States.jsx';
import TabBar, { TabLinks } from './TabBar.jsx';

// The frame of every screen, an app's on a phone and a site's on a computer:
//
// - a header: the app's name and the language picker; on a computer the
//   tabs as links beside them;
// - on a phone, a screen that is not a tab (an order, a product, checkout)
//   has a back bar in place of the name: back one step, or home where the
//   screen was opened directly (a shared link); its title is useScreen's;
// - the screen, which comes in with a short transition (none where the
//   person asked for less motion), and which fails on its own: a screen
//   that breaks shows its error with Try again (ErrorBoundary), the header
//   and the tabs still there;
// - on a phone, the tab bar at the bottom (routes.jsx's tabs, 2 or more);
//   on a computer, a footer.
//
// A screen tells the frame its title, and where its back goes when there is
// no step to go back to:
//
//   useScreen({ title: t('order.title', { code }), back: '/orders' });
//
// Nothing fixed to the screen is drawn inside a page: the page moves as it
// comes in, which would carry it along. Sheet, Toast and ActionBar are drawn
// in document.body for that.

const ScreenContext = createContext(null);

/** Says the screen's title (the back bar's and the browser's) and its back's place. */
export function useScreen({ title, back } = {}) {
  const set = useContext(ScreenContext);
  useEffect(() => {
    if (title) document.title = `${title} · ${APP_NAME}`;
    set?.({ title, back });
    return () => set?.(null);
  }, [title, back, set]);
}

/** The routes of routes.jsx that are tabs, in their order. */
export function tabsOf(routes) {
  return routes.filter((r) => r.tab);
}

function trimmed(path) {
  return path.length > 1 ? path.replace(/\/+$/, '') : path;
}

function BackButton({ screen }) {
  const t = useWords();
  const navigate = useNavigate();
  const location = useLocation();
  function back() {
    // The first screen of a visit has the key 'default': nothing of this app
    // to go back to.
    if (location.key !== 'default') navigate(-1);
    else navigate(screen?.back || '/', { replace: true });
  }
  return (
    <div className="app-header__back">
      <button type="button" className="icon-button" onClick={back}>
        <Icon name="back" label={t('shell.back')} />
      </button>
      {screen?.title ? <span className="app-header__title">{screen.title}</span> : null}
    </div>
  );
}

export default function Layout({ routes = [] }) {
  const t = useWords();
  const location = useLocation();
  const navigation = useNavigationType();
  const [screen, setScreen] = useState(null);
  const tabs = tabsOf(routes);
  const withTabs = tabs.length >= 2;
  const here = trimmed(location.pathname);
  const onTab = here === '/' || tabs.some((tab) => trimmed(tab.path) === here);

  // A new screen opens at its top; back keeps where the person was.
  useEffect(() => {
    if (navigation === 'PUSH') window.scrollTo(0, 0);
  }, [here, navigation]);

  // What is drawn in document.body (a toast) sits above the tab bar.
  useEffect(() => {
    document.body.classList.toggle('has-tabbar', withTabs);
    return () => document.body.classList.remove('has-tabbar');
  }, [withTabs]);

  return (
    <ScreenContext.Provider value={setScreen}>
      <div className={`app${withTabs ? ' app--tabs' : ''}`}>
        <a className="skip-link" href="#main">
          {t('shell.skip')}
        </a>
        <header className={`app-header${onTab ? '' : ' app-header--inner'}`}>
          <div className="app-header__inner">
            {onTab ? null : <BackButton screen={screen} />}
            <Link to="/" className="app-brand">
              {APP_NAME}
            </Link>
            {withTabs ? (
              <nav className="app-nav" aria-label={t('shell.sections')}>
                <TabLinks tabs={tabs} className="app-nav__link" />
              </nav>
            ) : null}
            <div className="app-header__end">
              <LanguagePicker />
            </div>
          </div>
        </header>
        <main id="main" className="app-main" tabIndex={-1}>
          <div className="page" key={here}>
            <ErrorBoundary>
              <Suspense fallback={<Loading />}>
                <Outlet />
              </Suspense>
            </ErrorBoundary>
          </div>
        </main>
        <footer className="app-footer">
          <div className="app-footer__inner">
            © {new Date().getFullYear()} {APP_NAME}
          </div>
        </footer>
        {withTabs ? <TabBar tabs={tabs} /> : null}
      </div>
    </ScreenContext.Provider>
  );
}
