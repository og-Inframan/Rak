# What the app runs on

Facts about where this app runs that its code cannot see, and the patterns
that follow from them. RAK keeps this file.

## More than one api at once

Every release starts the new api beside the one serving, and the api may run
two replicas, so two or more api processes serve at the same time, each
request reaching any of them.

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

A response that stays open (server-sent events) goes through the frontend's
nginx and the api's server, which close or hold it otherwise:

- the handler clears its write deadline
  (`http.NewResponseController(w).SetWriteDeadline(time.Time{})`): the
  server's WriteTimeout is 60 seconds;
- it sets `X-Accel-Buffering: no`, or nginx holds the events back;
- it writes something (a comment line) at least every 30 seconds: nginx
  closes a proxied response quiet for 60;
- a release ends every stream: the page connects again and reloads what it
  shows (EventSource connects again by itself).

## The database

One small Postgres (basic-256mb): 20 connections in all, a few kept for
itself, shared by every api process, including the old and the new during a
release. The pool is 4 a process (internal/db): keep it so, and hold a
connection only for a query or a transaction (a LISTEN's own aside).

## The page and the outside

- The page's Content-Security-Policy (frontend/nginx.conf.template) lets the
  browser call only the app itself and RAK Kit: public data (the weather,
  exchange rates) is fetched by the api, which can reach the internet, and
  passed on. An embed (a map, a video) needs its site added to the policy, as
  `frame-src`.
- The servers' clocks are UTC: show times in SPEC.md's time zone.
- A process keeps nothing on disk across a release or a restart: what lasts
  is in Postgres, and photos are RAK Kit's.
