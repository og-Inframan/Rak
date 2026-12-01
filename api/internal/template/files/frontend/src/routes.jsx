import Home from './pages/Home.jsx';
import NotFound from './pages/NotFound.jsx';

// Every screen of the app is a route here, at its path, in the order of the
// app's sections. App.jsx draws them in Layout, and routes.test.jsx opens
// each one, as it is, to see it draws.
//
// - tab: { word, icon } makes a route one of the app's sections: a tab of the
//   tab bar on a phone, a link of the header on a computer (2 to 5 tabs; with
//   fewer there is no tab bar). word is its label's id in i18n/words.js, icon
//   a name of components/Icon.jsx. A screen under a tab (/orders/:code under
//   /orders) has a back bar on a phone.
// - example: a real path of a route with :params ('/orders/:code' →
//   '/orders/A12'), which routes.test.jsx opens: every such route has one.
//
// None is at /admin or under it once the app's server is rak-engine
// (backend/app.yaml): the engine answers there with its admin, and a page for
// the owner alone goes under /owner/ (.rak/guide.md's The engine). A Go
// backend's admin is one route, its pages behind components/AdminGate.jsx:
//
//   { path: '/admin/*', element: <AdminGate><Admin /></AdminGate> },
//
// Keep the not-found route last.
export const ROUTES = [
  { path: '/', element: <Home />, tab: { word: 'tab.home', icon: 'home' } },
  { path: '*', element: <NotFound /> },
];

// The routes of each of the project's apps (rak/apps.js), by its name: main
// is the main app's, and an app with none here shows the main app's. An app
// for the shop's partners is { main: ROUTES, partner: PARTNER_ROUTES }.
export const ROUTES_OF = { main: ROUTES };
