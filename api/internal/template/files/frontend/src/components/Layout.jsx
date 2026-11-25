import { Link, Outlet } from 'react-router-dom';
import { APP_NAME } from '../app.js';

// The frame of every page: a header with the app's name, the page, a footer.
export default function Layout() {
  return (
    <div className="app">
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <header className="app-header">
        <div className="app-header__inner">
          <Link to="/" className="app-brand">
            {APP_NAME}
          </Link>
        </div>
      </header>
      <main id="main" className="app-main" tabIndex={-1}>
        <Outlet />
      </main>
      <footer className="app-footer">
        <div className="app-footer__inner">© {new Date().getFullYear()} {APP_NAME}</div>
      </footer>
    </div>
  );
}
