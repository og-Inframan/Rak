import { Component, Suspense, lazy } from 'react';
import { Link, Navigate, Route, Routes, useLocation } from 'react-router-dom';
import { AccountProvider } from './account/AccountContext.jsx';
import { AuthProvider, RequireAuth, useAuth } from './auth/AuthContext.jsx';
import { Header, Page } from './components/Layout.jsx';
import { Button, ErrorNote, Skeleton } from './components/ui.jsx';
import Account from './pages/Account.jsx';
import BuiltWithRAK from './pages/BuiltWithRAK.jsx';
import { FROM_ROCKET_ALIAS, FROM_ROCKET_PATH } from './pages/fromRocket.js';
import Landing from './pages/Landing.jsx';
import Pricing from './pages/Pricing.jsx';
import Projects from './pages/Projects.jsx';
import SignIn from './pages/SignIn.jsx';
import WhatsAppSignIn, { WHATSAPP_SIGNIN_PATH } from './pages/WhatsAppSignIn.jsx';

// A project's page brings the Markdown renderer: it loads when first opened. A
// release replaces the built files, so a page left open across one may ask for
// a file that is gone: it reloads once, to the new release, rather than fail.
const RELOADED = 'rak-reloaded-for-release';
const ProjectPage = lazy(() =>
  import('./pages/project/Project.jsx').catch((err) => {
    let reloaded = false;
    try {
      reloaded = Date.now() - Number(sessionStorage.getItem(RELOADED) || 0) < 60000;
      if (!reloaded) sessionStorage.setItem(RELOADED, String(Date.now()));
    } catch {
      reloaded = true;
    }
    if (reloaded) throw err;
    window.location.reload();
    return new Promise(() => {});
  }),
);

// "Moving from Rocket?" (pages/fromRocket.js): a page few open, loaded when
// first opened.
const FromRocket = lazy(() => import('./pages/FromRocket.jsx'));

// The admin console is RAK's staff's alone: it loads when first opened, and
// no customer's page carries it.
const Admin = lazy(() => import('./pages/Admin.jsx'));

/** A page that throws while drawing says so in place, rather than going blank. */
class PageBoundary extends Component {
  constructor(props) {
    super(props);
    this.state = { error: null };
  }

  static getDerivedStateFromError(error) {
    return { error };
  }

  componentDidUpdate(prev) {
    if (prev.resetKey !== this.props.resetKey && this.state.error) this.setState({ error: null });
  }

  render() {
    if (!this.state.error) return this.props.children;
    return (
      <Page>
        <ErrorNote error="Something went wrong showing this page." title="This page couldn't be shown." />
        <p style={{ marginTop: 12 }}>
          <Button variant="secondary" onClick={() => window.location.reload()}>
            Reload
          </Button>
        </p>
      </Page>
    );
  }
}

function PageLoading() {
  return (
    <Page>
      <div className="stack" aria-busy="true" aria-label="Loading">
        <Skeleton width={220} height={28} />
        <Skeleton width="60%" height={14} />
        <Skeleton width="45%" height={14} />
      </div>
    </Page>
  );
}

function Home() {
  const auth = useAuth();
  if (auth.status === 'loading') return <PageLoading />;
  if (auth.status === 'signed_in') return <Navigate to="/projects" replace />;
  return <Landing />;
}

function NotFound() {
  return (
    <Page>
      <div className="empty card">
        <h1>Nothing here</h1>
        <p className="muted">This page doesn’t exist.</p>
        <Link to="/" className="btn btn-secondary btn-md">
          <span>Go home</span>
        </Link>
      </div>
    </Page>
  );
}

/** Who is signed in couldn't be read: say so, everywhere, with Try again. */
function Unreachable() {
  const auth = useAuth();
  return (
    <Page>
      <ErrorNote error={auth.error} title="RAK couldn't be reached." onRetry={auth.reload} />
    </Page>
  );
}

function Shell() {
  const auth = useAuth();
  const location = useLocation();
  return (
    <>
      <a href="#main" className="skip-link">
        Skip to content
      </a>
      <Header />
      <div id="main" className="shell-main">
        {auth.status === 'error' ? (
          <Unreachable />
        ) : (
          <PageBoundary resetKey={location.pathname}>
            <Routes>
              <Route path="/" element={<Home />} />
              <Route path="/signin" element={auth.status === 'loading' ? <PageLoading /> : <SignIn />} />
              <Route path={WHATSAPP_SIGNIN_PATH} element={<WhatsAppSignIn />} />
              <Route path="/pricing" element={<Pricing />} />
              <Route path="/built-with-rak" element={<BuiltWithRAK />} />
              <Route
                path={FROM_ROCKET_PATH}
                element={
                  <Suspense fallback={<PageLoading />}>
                    <FromRocket />
                  </Suspense>
                }
              />
              <Route path={FROM_ROCKET_ALIAS} element={<Navigate to={FROM_ROCKET_PATH} replace />} />
              <Route
                path="/account"
                element={
                  <RequireAuth fallback={<PageLoading />}>
                    <Account />
                  </RequireAuth>
                }
              />
              <Route
                path="/admin/*"
                element={
                  <RequireAuth fallback={<PageLoading />}>
                    <Suspense fallback={<PageLoading />}>
                      <Admin />
                    </Suspense>
                  </RequireAuth>
                }
              />
              <Route
                path="/projects"
                element={
                  <RequireAuth fallback={<PageLoading />}>
                    <Projects />
                  </RequireAuth>
                }
              />
              {/* A project's sections are screens of its page: /projects/:id/walkthrough and the rest. */}
              <Route
                path="/projects/:id/*"
                element={
                  <RequireAuth fallback={<PageLoading />}>
                    <Suspense fallback={<PageLoading />}>
                      <ProjectPage />
                    </Suspense>
                  </RequireAuth>
                }
              />
              <Route path="*" element={<NotFound />} />
            </Routes>
          </PageBoundary>
        )}
      </div>
    </>
  );
}

/** The app, inside a router (BrowserRouter in main.jsx, MemoryRouter in tests). */
export default function App() {
  return (
    <AuthProvider>
      <AccountProvider>
        <Shell />
      </AccountProvider>
    </AuthProvider>
  );
}
