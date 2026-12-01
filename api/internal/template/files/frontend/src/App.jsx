import { Route, Routes } from 'react-router-dom';
import Layout from './components/Layout.jsx';
import Home from './pages/Home.jsx';
import NotFound from './pages/NotFound.jsx';

// Every page of the app is a route here, at its path, and none at /admin or
// under it: once the app's server is rak-engine (backend/app.yaml), the
// engine answers there with its admin, and a page for the owner alone goes
// under /owner/ (.rak/guide.md's The engine). A Go backend's admin page is
// inside components/AdminGate.jsx, which says how.
//
// A project of several apps serves each at an address of its own from these
// same pages (rak/apps.js, which RAK writes): build each app's pages behind
// a component of its own and pick it here, keeping the main app's as they
// are:
//
//   const app = currentApp();
//   if (app?.name === 'partner') return <PartnerApp />;
//   return <MainApp />; // the main app, and an app not built yet
export default function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<Home />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  );
}
