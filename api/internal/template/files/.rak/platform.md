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
