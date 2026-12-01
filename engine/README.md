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
| `core/engine.go`, `me.go`, `crud.go`, `prepare.go`, `scope.go`, `helpers.go` (bodies), `users.go` | New, Boot, Me, CRUD, checks, the shared helpers, rows of the RAK Kit user | crud agent |
| `core/flows.go`, `actions.go`, `checkout.go`, `timers.go`, `creates.go` | flows, actions, checkout, timers, the rows a step makes | flows agent |
| `core/views.go`, `reports.go`, `exports.go`, `schemadoc.go`, `schematypes.go` | views, reports, exports, the schema doc and its value types | reads agent |
| `core/can.go` | a row's `_can` (what the person may do to it now) | crud and flows agents |
| `api/`, `cmd/rak-engine/`, `kit/` | HTTP, the binary, RAK Kit's sign-in and uploads | api agent |
| `admin/` | the auto-admin (a built React app, embedded) | admin agent |
| `payments/`, `core/payments.go`, `api/payments.go`, `client/pay.go` | online payment through Razorpay on the owner's account (FORMAT.md's Payments) | |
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
| `GET /healthz` | | `ok`, as text: the server is up (it never asks the database) |
| `GET /api/health` | | `{"status": "ok", "database": "ready\|starting\|failed", "app", "error"}`, 200 whether or not the engine has booted; `error`, with `failed`, is why the boot stopped for good |
| `GET /api/_schema` | `Schema(me)` | the app as this person may use it: what the admin and the client read (below) |
| `GET /api/me` | `Me` | `{"signed_in", "user": {"id", "name", "email", "phone"} \| null, "name", "roles", "scope", "profile", "pin", "staff"}`: `pin` the admin PIN opened the request, `staff` one of the person's roles is a staff role |
| `GET /api/c/:coll` | `List` | `?filter=&q=&sort=-created_at,name&limit=&after=` and `?<field>=<value>` (`?order=` is a field's value: `order_items?order=<id>`) |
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
| `GET /api/_payments` | `Payments` | how the app takes payment online: `{enabled, provider, mode, reason, collections}` |
| `POST /api/c/:coll/:id/pay` | `Pay` | Razorpay's order for the row's amount (worked out by the server), what Checkout is opened with |
| `POST /api/c/:coll/:id/pay/verify` | `VerifyPayment` | Checkout's answer, its signature checked and the payment read back: the row, paid |
| `POST /api/payments/razorpay/webhook` | `PaymentWebhook` | Razorpay's events, checked by `X-Razorpay-Signature` |
| `POST /api/_timers` | `RunTimers` | only with `ENGINE_TEST_TIMERS=1`: `{"advance_minutes": 31}` or `{"at": "<RFC 3339>"}`, answers `{"ran", "at"}` |
| `GET`/`POST /api/_local/signin` | RAK Kit | only with `ENGINE_LOCAL_SIGNIN=1`, on loopback: `?persona=customer` signs a test person in (below) |
| `/api/auth/*`, `/api/uploads/*` | RAK Kit | phone code and Google sign-in; photo uploads |
| `POST /api/admin/uploads/ticket` | RAK Kit | the upload ticket, where the template's admin pages ask for it (with the PIN in its header) |
| `/admin/*` | | the auto-admin |
| `/*` | | the app's built frontend (`ENGINE_FRONTEND_DIR`) |

Sign-in is RAK Kit's session cookie. With `ENGINE_TEST_AUTH=1` (tests only)
a request names its person in `X-Test-User: {"email": "…", "phone": "…",
"name": "…"}` instead. `X-Admin-PIN` with the app's admin PIN makes a
request the staff's.

**Test sign-in on a run's own machine** (`ENGINE_LOCAL_SIGNIN=1`, `api/local.go`;
the template's `.rak/engine.sh` sets it): real sign-in is a phone's code or
Google's, which a builder's or a checker's run cannot do, so an engine run
locally signs in named test people: `GET /api/_local/signin?persona=<p>`
(`customer`, `customer2`, `delivery`, `shopkeeper`, `owner`) makes a session of
RAK Kit's, as a phone's sign-in does, sets its cookie and answers
`{"persona", "name", "phone", "token", "cookie", "staff"}`; with `&next=/path`
it sends a browser on, signed in. The owner is the app's staff: ADMIN_STAFF is
its phone where it names no one. It is never an app people use: serve listens
on loopback alone with it (and with `ENGINE_TEST_AUTH`), refuses an
`ENGINE_HOST` that is not loopback and an app given `RAK_KIT_KEY` (a released
one), and the route is not there for a request that did not come from
loopback or came through a proxy.

### What a row says it may do: `_can`

Every row an answer carries (a list's, a get's, an expanded row, a view's
or a report's whole rows, the row a create, an update, a step or an action
answers) has `_can`: what this person may do to it now, as the engine would
decide each when asked (`core/can.go`).

```json
"_can": {"update": false, "delete": false, "transitions": ["status.ready", "status.cancel"], "actions": ["bill_sent"]}
```

`update` and `delete` are a write grant of theirs that holds for the row;
`transitions` are the `"<flow>.<step>"` they would be let take, given
nothing (the terms picked as a step picks them: the first of its roles
through which they see the row; its `from` holding and its `when` holding
with no input); `actions` the actions they may take on it, whose `when`
holds. A step that asks
for input is offered, and still checks it. `_can` is left out for someone
not signed in, and on a collection with no write, step or action for the
person. It reads nothing a row at a time: a list answers in the same reads
with it as without, and the refs its conditions read a field of are read
ahead, one read a ref field.

### What the schema says beside the collections

- `me.staff`: the person keeps the app. A staff role is one whose `from` is
  `staff` (ADMIN_STAFF), or a role with a create, update or delete grant on
  a collection that is neither a profile (`profile_of`) nor owned
  (`owner`): one that manages data not its own (a shopkeeper's shop and
  products). A role whose writes are all its own rows (a customer's
  profile, addresses, wishlist) is not, nor are the steps it takes on rows
  it sees (a customer cancelling their order). `/api/me` says it too.
- A collection's `own`: its rows are the person's own (owned, or the
  profile collection of one of their roles); `computed_types`: each
  computed value's type.
- An action's `sets`: the row's fields it sets; an action's and a
  transition's `creates`: the collections it makes a row in (`create`).
- A field of type `user` (the RAK Kit user who made the row, filled by the
  engine) is `readonly`, and never in a create's or an update's input. A
  collection owned by it (`owner: { field: user, is: me.id }`) is `own`
  for a person with a `from: signed_in` role.
- Value types, each `{"name", "type", "to"}`: a view include's `types`, a
  report's `value_types` and each list's `list_docs` (`from`, the
  collection its items are rows of, `key`, the item field naming that row,
  and its `fields`). A type is money, int, count, text, timestamp, bool or
  ref (`to` its collection): what the expression evaluates to over the
  schema's field types (`expr.TypeOf`).
- `auth`: `sign_in`, the ways the app turns on (`auth.sign_in`; both where
  it names none), and `pin`, whether an admin PIN is set (never the PIN).

The app.yaml's whole format, every key with its shapes and defaults, its
routes and its refusals, is [`FORMAT.md`](FORMAT.md): embedded in the binary
(`rak-engine format`, the tools' `GET /v1/format`), and held to the engine by
`format_test.go` (every yaml block in it is an app the check takes).

## The binary

| Command | |
|---|---|
| `rak-engine serve [app.yaml]` | the app's server (the image's command) |
| `rak-engine check [app.yaml]` | what is wrong with the file, one problem a line; exit 1 if any |
| `rak-engine client [app.yaml] [-o file]` | the typed TypeScript client for the app's frontend |
| `rak-engine tools` | check, client and the format over HTTP, on `PORT`, for RAK's planner and builder |
| `rak-engine format` | FORMAT.md |

The file is the argument, else `-app`, else `ENGINE_APP`, else
`backend/app.yaml`.

`serve` reads the environment a RAK app's Go server (the template's
`backend/`) was given, under the same names, and its own:

| Variable | Where it goes |
|---|---|
| `DATABASE_URL` | the Postgres store (`store/pg`); unset, the data is kept in memory and RAK Kit's users with it |
| `PORT` | the listener, `8080` unset |
| `ADMIN_STAFF` | the staff roles' people (`core.Options.Staff`): phones and emails, comma-separated |
| `ADMIN_PIN` | the admin PIN, unless `auth.admin_pin` names another variable |
| `RAK_KIT_URL`, `RAK_KIT_KEY` | RAK Kit's sign-in and uploads (`kit/`) |
| `APP_PUBLIC_URL` | the app's address, which RAK Kit's sign-in returns to (`PUBLIC_URL` where it is unset) |
| `ENGINE_APP` | the app.yaml (`/app/app.yaml` in the image) |
| `ENGINE_FRONTEND_DIR` | the built frontend served at `/` (`/app/site` in the image) |
| `ENGINE_IMPORT_SQL` | SQL run once, below (`/app/import.sql` in the image; a file not there is nothing to import) |
| `ENGINE_DB_MAX_CONNS` | the engine's pool, Postgres's default unset |
| `RAK_ORIGIN` | the origin that may frame the pages (RAK's live view). The template baked it into its server; here it is a variable the app's image or inframan.yaml sets |
| `RAZORPAY_KEY_ID`, `RAZORPAY_KEY_SECRET`, `RAZORPAY_WEBHOOK_SECRET` | the owner's Razorpay keys, which RAK puts in web's secrets as they connect Razorpay (`payments/`; FORMAT.md's Payments). Unset, the app takes no payment online; set wrong, it is logged and the app runs without it |
| `ENGINE_HOST` | the address to listen on, every one unset (loopback, `127.0.0.1`, with a test sign-in on) |
| `ENGINE_TEST_AUTH`, `ENGINE_TEST_TIMERS` | tests only: `X-Test-User`, and `POST /api/_timers` |
| `ENGINE_LOCAL_SIGNIN` | a run's own machine only: the test people's sign-in, above; refused beyond loopback |

It listens at once and answers `GET /healthz` (`ok`) and `GET /api/health`
(`"database": "starting"`) while it waits for Postgres, trying again from
one second, doubling to thirty, for about ten minutes before it exits for
the platform to start it again; the rest of the API answers 503 `starting`
until the engine has booted. A boot the app's own file refuses on this
database (its tables cannot be made to match the app: a field's type
changed under rows that hold it, an enum's rows hold a value it no longer
lists; or a seed row is refused) is never tried again: the server serves
on, and `/api/health` answers `"database": "failed"` with the boot's
`error`, which RAK reads to fail the release and give its builder the error.

**Import once.** `ENGINE_IMPORT_SQL` names an SQL file that moves an app's
old rows into the engine's tables (`app.<collection>`, FORMAT.md's "How rows
are stored"). Boot runs it after the tables are made and before the seeds,
in one transaction under the migration lock, once per file: its sha256 is
kept in `engine.migrations.import_sha256`, so the next boot and every other
replica skip it, and another file runs once again. Then each sequence field
is advanced past the largest number its imported rows hold (`AD-1042`
makes the next order `AD-1043`). The file may not hold `BEGIN`, `COMMIT` or
`ROLLBACK`. A statement that fails rolls back all of it and stops the boot,
never retried: `import.sql, line 11: relation "public.orderz" does not exist`.

**The image** (`Dockerfile`): distroless, non-root, `/rak-engine` with
`serve` as its command. An app's image is the engine's with its files:

```dockerfile
FROM <registry>/rak-engine:<tag>
COPY backend/app.yaml /app/app.yaml
COPY --from=web /web/dist /app/site
# while it moves from the template's server:
COPY backend/import.sql /app/import.sql
```

**`rak-engine tools`** answers `POST /v1/check` and `POST /v1/client` with
`{"app_yaml": "<the file>"}` (1 MiB at most): `{"problems": [{"path",
"message"}]}`, the same as `rak-engine check`, empty for a good file; and
`{"client": "<TypeScript>"}`, or 422 with the problems. `GET /v1/format`
is `{"markdown": "<FORMAT.md>"}`, `GET /healthz` `ok`. `GET /v1/binary` is
the tools' own `rak-engine`, gzipped (Range taken, `X-Engine-Sha256` the
gzip's): what a builder's or a checker's run boots its app on, through RAK's
`rak_engine_binary` and the template's `.rak/engine.sh`.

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
  exports filter in the store (`expr.Filter` into `filter`, rendered to SQL),
  and a row's `_can` reads nothing a row at a time.
- Values in a store: string, int64, float64, bool, time.Time, nil. Money is
  float64 rupees with paise, rounded to two places on write.
- A refusal's sentence is the app.yaml's where it gives one, its `{…}`
  pieces filled over what it is about (`core/checks.go`).

## Building it

```sh
go build ./... && go vet ./... && go test ./...
# Postgres tests: a throwaway server
PGBIN=/usr/lib/postgresql/16/bin ENGINE_TEST_PG=1 go test ./store/... ./conformance/ ./cmd/... ./core/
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
