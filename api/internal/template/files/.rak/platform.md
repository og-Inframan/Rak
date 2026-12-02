# What the app runs on

Facts about where this app runs that its code cannot see, and the patterns
that follow from them. RAK keeps this file.

The app is one service, `web`. While it is the frontend alone, nginx serves
its pages and there is nothing of this file's to allow for but the page's
policy, below. Once a step needs the server, `web` is one server: the
backend, with the frontend's build in it (backend/internal/web), serving
`/api/` and the pages on one port. The rest of this file is about that
server. Where it is rak-engine (backend/app.yaml), the engine keeps all of
it itself: its timers run once, and its pages' policy is its own.

## More than one server at once

Every release starts the new server beside the one serving, and the server
may run two replicas, so two or more of its processes serve at the same
time, each request reaching any of them.

- Keep nothing that must be the same for everyone in a process's memory:
  counters, queues, limits, caches that must agree. Postgres holds them.
- Scheduled work runs once across them: each run takes a Postgres advisory
  lock of its own (`pg_try_advisory_xact_lock` in the run's transaction, or
  `pg_try_advisory_lock` on one connection held from the pool for the run)
  and skips where another process holds it. Give each job its own key;
  7352001 is the migrations'. Make a run safe to repeat: a release can stop
  one part-way.
- Live updates reach the visitors of every process: the change is saved in
  Postgres, and every process hears of it there (`NOTIFY`, with each process
  `LISTEN`ing on a connection of its own, or each asking every few seconds)
  and passes it on to the browsers connected to it.

## Streams to the browser

A response that stays open (server-sent events) goes through the platform's
proxies and the server, which close or hold it otherwise:

- the handler clears its write deadline
  (`http.NewResponseController(w).SetWriteDeadline(time.Time{})`): the
  server's WriteTimeout is 60 seconds;
- it sets `X-Accel-Buffering: no`, so no proxy holds the events back;
- it writes something (a comment line) at least every 30 seconds: a proxy
  closes a response that is quiet for long;
- a release ends every stream: the page connects again and reloads what it
  shows (EventSource connects again by itself).

## The database

One small Postgres (basic-256mb), or on the Free plan a database of the
app's own on a small Postgres shared with other apps: few connections in all,
a few kept for itself, shared by every server process, including the old and
the new during a release. The pool is 4 a process (internal/db): keep it so,
and hold a connection only for a query or a transaction (a LISTEN's own
aside). DATABASE_URL is the app's database: use it and nothing else.

## The page and the outside

- The page's Content-Security-Policy (frontend/nginx.conf while the app is
  the frontend alone, backend/internal/web once it is one server) lets the
  browser call only the app itself and RAK Kit: public data (the weather,
  exchange rates) is fetched by the server, which can reach the internet,
  and passed on. An embed (a map, a video) needs its site added to the
  policy, as `frame-src`, in both.
- The servers' clocks are UTC: show times in SPEC.md's time zone.
- A process keeps nothing on disk across a release or a restart: what lasts
  is in Postgres, and photos are RAK Kit's.

## Online payments

Customers pay in the app through Razorpay (UPI, cards, netbanking, wallets),
into the owner's own Razorpay account, which they connect on RAK's project
page. It is rak-engine's alone (an app with backend/app.yaml): a Go
backend takes none, which its pull request says.

- backend/app.yaml: give what is paid for a `pay:` as .rak/engine.md's
  Payments says (its amount, worked out from the row and never sent by the
  page; when it may be paid; its flow's `paid` and `failed` states, each
  reached by a `by: system` step; the staff's refund step), and check it.
- The top-level `payments:` of app.yaml, and web's `secrets:` in
  inframan.yaml (the owner's keys, by the names the platform keeps them
  under), are RAK's: written as the owner connects Razorpay. Never write,
  change or take out either, and write no key, Razorpay call, signature
  check, Checkout script or webhook route: the engine and its client do it.
- The UI: where `api.paymentsStatus()` says `enabled`, a row waiting for
  payment has a "Pay online" button calling `api.<collection>.pay.online(id,
  { color })`, which opens Razorpay's page and answers the row once paid.
  An EngineError of code `payment_cancelled` is a payment not finished: show
  its message, and leave the button to try again. Where not enabled, offer
  the other ways the spec gives (cash, a UPI QR), never an error. The
  engine's own pages already allow Razorpay's page in their policy.
- Test with a fake of the client's `pay.online` and `paymentsStatus`; never
  call Razorpay.

## Several apps

A project may be more than one app: its main app and, as its spec or a change
gives them, others for other people (a shop's partners, its riders, its
staff). Each is served at an address of its own, `https://<name>-…`, the
first word of the address its name; every address reaches these same pages
and this same server. An app may also be served at its owner's own domains
(shop.example.com), which the owner adds on RAK. RAK writes which apps there
are, and their addresses, in frontend/src/rak/apps.json, each own domain and
its app in frontend/src/rak/domains.json (where there is one), and web's
`auto_domain_names` and `domains` in inframan.yaml: never edit any of them,
nor frontend/src/rak/apps.js.

- `currentApp()` of frontend/src/rak/apps.js is the app a page is in, from
  its address, or null for the main app; `?app=<name>` picks one on any
  address (the main app's too, before an app has its own), kept for the
  tab, and `?app=main` goes back. `appURL(name)` is an app's address, null
  before it has one.
- Each app's pages are its own, picked in App.jsx from `currentApp()`: its
  routes under its name in routes.jsx's ROUTES_OF where the app has
  routes.jsx, else a component of their own. The main app's stay as they
  are, and an app not built yet shows the main app. A page or a section is
  a route of the app it belongs to, never an app.
- Every app calls the same backend, at `/api/` on its own address: the same
  data, rules and database. What an app may do is the server's to check
  (who is signed in, and what they may see), never the address's.
- Each address is its own origin: a person signs in to each app on its own,
  RAK Kit's sign-in allows every app's address, and the page's policy is the
  same on all of them. Leave web's APP_PUBLIC_URL unset: the server reads
  each request's own address, so each app signs in at its own.
- Each app has a logo, icons, a manifest, a colour and a splash of its own,
  and an Android app made from them: none is the main app's lent to another
  (.rak/guide.md's Icons). rak-engine serves each app its own
  /manifest.webmanifest, /favicon.svg and /apple-touch-icon.png, and its own
  title and theme-color in the page, at its own address; a Go server and the
  frontend alone serve the main app's at every address, and each app's are
  at /icons/<app>/ on all of them.
