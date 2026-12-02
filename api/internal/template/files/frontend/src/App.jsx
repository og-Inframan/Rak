import { Route, Routes } from 'react-router-dom';
import ErrorBoundary from './components/ErrorBoundary.jsx';
import Layout from './components/Layout.jsx';
import { ToastProvider } from './components/Toast.jsx';
import { LanguageProvider } from './i18n/language.jsx';
import { currentApp } from './rak/apps.js';
import { ROUTES_OF } from './routes.jsx';

// The app: the routes of routes.jsx, each screen drawn in Layout (the
// header, the back bar, the tabs). A project of several apps serves each at
// an address of its own from these same pages (rak/apps.js, which RAK
// writes): each app's routes are its own, in routes.jsx's ROUTES_OF, picked
// here from the app the address is:
//
//   const app = currentApp();
//   ROUTES_OF[app?.name], the partner app's routes; the main app's otherwise.

function toRoute({ path, element, children }) {
  return (
    <Route key={path} path={path} element={element}>
      {children?.map(toRoute)}
    </Route>
  );
}

export default function App() {
  const app = currentApp();
  const routes = ROUTES_OF[app?.name] || ROUTES_OF.main;
  return (
    <Routes>
      <Route element={<Layout routes={routes} />}>{routes.map(toRoute)}</Route>
    </Routes>
  );
}

// What the app runs inside (main.jsx, and the tests that open the app whole):
// a screen that fails shows its error rather than a blank page, every word is
// in the language chosen, and toasts are drawn above it all. Put a provider
// every screen needs here.
export function AppProviders({ children }) {
  return (
    <ErrorBoundary whole>
      <LanguageProvider>
        <ToastProvider>{children}</ToastProvider>
      </LanguageProvider>
    </ErrorBoundary>
  );
}
