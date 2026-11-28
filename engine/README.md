# rak-engine

One Go program that runs an app's whole backend from its `backend/app.yaml`:
its data, who may do what, its flows, its checkout, its reports, and an admin
generated from the same file. The builder writes the UI against it; the
backend is not written per app. Background and the week-1 test:
[`docs/plans/rak-engine.md`](../docs/plans/rak-engine.md).

Stack: Go 1.26, Fiber v3, cel.dev/cel-go, pgx v5 on Postgres, yaml.v3.

## Packages and who owns them

Each package (or file) has one owner while the engine is built in parallel.
Contracts (marked shared) change only additively, and the commit says so.

| Path | What | Owner |
|---|---|---|
| `spec/types.go` | the normalized model | shared |
| `spec/load.go`, `spec/validate.go` | the file's shapes into the model; what is wrong, in sentences | spec agent |
| `filter/` | a row filter as data (pg renders it to SQL, mem evaluates it) | shared |
| `expr/` | CEL: compile, eval, templates, `Filter` (an expression into `filter`) | expr agent |
| `store/store.go` | the store's interfaces | shared |
| `store/mem/` | an in-memory store for tests | done (fix bugs, keep behaviour) |
| `store/pg/` | Postgres: tables from the spec, filters as SQL, locks, sequences | pg agent |
| `store/storetest/` | one suite every store passes | pg agent |
| `core/core.go`, `core/schema.go`, `core/helpers.go` (signatures) | contracts | shared |
| `core/engine.go`, `me.go`, `crud.go`, `prepare.go`, `scope.go`, `helpers.go` (bodies) | New, Boot, Me, CRUD, checks, the shared helpers | crud agent |
| `core/flows.go`, `actions.go`, `checkout.go`, `timers.go` | flows, actions, checkout, timers | flows agent |
| `core/views.go`, `reports.go`, `exports.go`, `schemadoc.go` | views, reports, exports, the schema doc | reads agent |
| `api/`, `cmd/rak-engine/`, `kit/` | HTTP, the binary, RAK Kit's sign-in and uploads | api agent |
| `admin/` | the auto-admin (a built React app, embedded) | admin agent |
| `client/` | the typed TypeScript client generated from a spec | api agent |
| `conformance/` | the 87 Sidhpura checks, in Go, against the HTTP API | conformance agent |
| `testdata/sidhpura.app.yaml` | the first app | shared (fix only what the engine proves wrong) |

## The HTTP contract

Every answer is JSON. A refusal is `{"error": "<the sentence>", "code":
"invalid|forbidden|not_found|conflict|starting|not_built", "field": "<name>"}`
with status 400, 403, 404, 409, 503 or 501. A collection's name and a row's id
are path segments; a row may also be named by its key or a grant's `by`.

| Route | Core | |
|---|---|---|
| `GET /api/_schema` | `Schema(me)` | the app as this person may use it: what the admin and the client read |
| `GET /api/me` | `Me` | roles, scope, profile |
| `GET /api/c/:coll` | `List` | `?filter=&q=&order=&limit=&after=` and `?<field>=<value>` |
| `POST /api/c/:coll` | `Create` | |
| `GET /api/c/:coll/:id` | `Get` | |
| `PATCH /api/c/:coll/:id` | `Update` | |
| `DELETE /api/c/:coll/:id` | `Delete` | 204 |
| `POST /api/c/:coll/checkout` | `Checkout` | 201 |
| `POST /api/c/:coll/:id/flows/:flow/:transition` | `Transition` | |
| `POST /api/c/:coll/:id/actions/:action` | `Action` | |
| `GET /api/views/:name` | `View` | |
| `GET /api/reports/:name` | `Report` | query values as input (`?shop=`) |
| `GET /api/exports/:name` | `Export` | `?from=&to=`, a download |
| `POST /api/_timers` | `RunTimers` | only with `ENGINE_TEST_TIMERS=1`: `{"advance_minutes": 31}` |
| `/api/auth/*`, `/api/uploads/*` | RAK Kit | phone code and Google sign-in; photo uploads |
| `/admin/*` | | the auto-admin |
| `/*` | | the app's built frontend (`ENGINE_FRONTEND_DIR`) |

Sign-in is RAK Kit's session cookie. With `ENGINE_TEST_AUTH=1` (tests only)
a request names its person in `X-Test-User: {"email": "…", "phone": "…",
"name": "…"}` instead.

`rak-engine serve` reads `ENGINE_APP` (the app.yaml), `DATABASE_URL`,
`ADMIN_STAFF`, `PORT`. `rak-engine check app.yaml` prints what is wrong, one
line each, and exits 1 (the planner's check tool). `rak-engine client
app.yaml` prints the typed client.

## Rules every part keeps

- Expressions are CEL. In `set`, `default` and `initial` a value is a literal
  unless it starts with `=`; conditions are always expressions; a message's
  `{…}` pieces are expressions.
- A ref to a collection with a single-field key compares, and is sent, by
  that key; any other ref by id. An empty ref copies as empty.
- A default fills a field the request did not send.
- A person with two roles acts through the first role, of those the step
  names, through which they can see the row (`SeeAs`).
- Nothing is read per row that one query can read: lists, views, reports and
  exports filter in the store (`expr.Filter` into `filter`, rendered to SQL).
- Values in a store: string, int64, float64, bool, time.Time, nil. Money is
  float64 rupees with paise, rounded to two places on write.
- A refusal's sentence is the app.yaml's where it gives one.

## Building it

```sh
go build ./... && go vet ./... && go test ./...
# Postgres tests: a throwaway server
PGBIN=/usr/lib/postgresql/16/bin ENGINE_TEST_PG=1 go test ./store/... ./conformance/
```

The Postgres tests are skipped unless `ENGINE_TEST_PG=1`. A test asks
`pgtest.URL(t)` (`store/pg/pgtest`) for a fresh, empty database of its own,
dropped when it ends. The server behind it is started once per test binary,
the first of these that is there:

- `ENGINE_TEST_PG_URL`: a server already running, as a role that may create
  databases (`postgres://postgres@127.0.0.1:5432/postgres`);
- Postgres's binaries in `PGBIN` (`/usr/lib/postgresql/16/bin` by default, else
  `initdb` on the `PATH`): a cluster made in a temporary directory and run on
  127.0.0.1 with fsync off. Under root it runs as the `postgres` user (or
  `nobody`), since initdb refuses root;
- Docker's `postgres:16`, where the daemon answers.

Call `pgtest.Main(m)` from the package's `TestMain` so the server stops after
the tests. Without it, the server stops when the test binary exits, and the
next run removes its directory.

`store/storetest` is the suite every store passes (`storetest.Run`); `store/mem`
and `store/pg` run it, `store/pg` with Postgres only.

The auto-admin (`admin/`) is a React app whose build, `admin/dist/`, is
committed and embedded (`admin/embed.go`), so the Go build needs no Node.
After changing `admin/src/`, build it again and commit `dist/` with the change
(Node 22, npm 10):

```sh
cd admin
npm ci
npm test            # vitest, on Sidhpura's schema (src/test/fixtures.ts)
npm run build       # typecheck, then dist/
npm run mock        # dist/ on a stand-in engine: http://localhost:8090/admin/?as=owner
```

`admin/scripts/phone-check.mjs` holds the built admin to a phone's width (no
sideways scroll, 44px targets, axe), and `admin/scripts/real-check.mjs`
drives it against a running engine with `ENGINE_TEST_AUTH=1`.

Each agent works on `claude/rak-engine-<part>` from the skeleton, merges the
other parts' branches (`git merge claude/rak-engine-<other>`) as it needs
them, keeps `go build ./... && go vet ./... && go test ./...` passing, and
leaves the rest of the tree as it found it.
