# Switching RAK to rak-engine

RAK's apps stop getting a Go backend written per app. An app that needs a
server runs rak-engine with its `backend/app.yaml`, and the builder writes
the UI against the typed client made from that file. Apps live today move
over by a migration build, one at a time, and keep their data.

Three parts, built at once on branches from `claude/rak-engine-switch`;
this file is their contract. A name here changes only by a commit to this
file on the integration branch.

## The engine image (part E: `engine/`)

- `engine/Dockerfile`: context `engine/`, builds `cmd/rak-engine` with the
  committed admin `dist`, CGO off, distroless static, non-root, entrypoint
  `/rak-engine`, default command `serve`. The binary is at `/rak-engine` in
  the image, so an app's Dockerfile can `COPY --from=` it.
- An app's image is `FROM <engine image>` with:
  - `/app/app.yaml`: the app's `backend/app.yaml` (`ENGINE_APP` defaults to it).
  - `/app/site/`: the frontend's build (`ENGINE_FRONTEND_DIR` defaults to it).
  - `/app/import.sql`, only while an app moves over (below).
- The env a RAK app's server is given today, read under the same names:
  `DATABASE_URL`, `PORT` (8080), `ADMIN_STAFF`, `ADMIN_PIN`,
  `RAK_KIT_URL`, `RAK_KIT_KEY`, `PUBLIC_URL`. Read the template's
  `backend/internal/rakkit` and `inframan.yaml.tmpl` (ApplyBackend) for
  the exact list, and keep every one.
- `rak-engine tools`, a small HTTP server on `PORT`:
  - `POST /v1/check {"app_yaml": "..."}` → `{"problems": [{"path", "message"}]}`
    (what `rak-engine check` says, an empty list when the file is good)
  - `POST /v1/client {"app_yaml": "..."}` → `{"client": "<typescript>"}`, or
    `{"problems": [...]}` with status 422
  - `GET /v1/format` → `{"markdown": "..."}`: the whole file format
  - `GET /healthz`
  - Bodies at most 1 MiB, never logged.
- `engine/FORMAT.md`: the complete app.yaml reference a builder writes from.
  Every key, with its shapes, defaults, the `=` rule, refs by key, flows and
  terms, checkout, views, reports, exports, what each refusal looks like,
  and two whole examples (Sidhpura's file, and a small booking app). A test
  holds every yaml block in it to `spec.CheckFile` with no problems.
- **Import once (moving an app over).** With `ENGINE_IMPORT_SQL` set (the
  image's `/app/import.sql` where present), Boot runs the file once:
  - after Migrate and before seeds, in one transaction;
  - recorded by its sha256 in `engine.migrations`;
  - then every sequence is advanced past the largest number its field holds.

  A failure stops the boot, saying the file's error. The same file a
  second time is a no-op. The SQL reads the old tables, which stay where
  they are, and inserts into `app.<collection>`.

## RAK (part T: `api/`, `web/` where needed, `inframan.yaml`, the template)

- **RAK's `inframan.yaml`:** a web service `engine`.
  - `path: engine`, `build: {method: docker, dockerfile: ./Dockerfile}`.
  - Start command `exec /rak-engine tools`, scaling off with 1 replica,
    small resources, no domain.
  - The `mcp` service connects to it (`ENGINE_TOOLS_URL: service/rak/engine`).
- **`api/internal/engine`:**
  - The tools client: check, client, format.
  - `Image(ctx)`: the engine image apps build from, read through the
    Inframan SDK. That is the `engine` service's serving deployment's
    `image_url`, pinned by digest, cached a few minutes.
- **The store:** `projects.backend` text: `''` (no server yet), `go` (a Go
  backend, every app with a server today), `engine`. Migration `0021`,
  which sets `go` on every project whose app has a server.
- **New projects get the engine.** Where a step first needs the server,
  `declareServer` gives the app the engine form instead of the Go backend:
  - `template.ApplyEngineBackend` commits a root `Dockerfile` that builds
    the frontend (with the client made from `backend/app.yaml`) and makes
    the image `FROM` `engine.Image`;
  - plus a starting `backend/app.yaml` and `.rak/engine.md` (= `engine/FORMAT.md`; a test holds the
    two equal).

  It also sets `projects.backend = engine`. A project that already has a Go
  backend keeps it until it moves over.
- **The builder's MCP tools:**
  - `rak_check_app_yaml {app_yaml}` (the tools' check)
  - `rak_engine_client {app_yaml}` (the client; the builder writes it to
    `frontend/src/rak/engine.ts`)
- **Builder instructions (engine apps):**
  - The backend is `backend/app.yaml` and nothing else. Check it with
    `rak_check_app_yaml` before every commit.
  - The UI calls the server only through `src/rak/engine.ts`, made from it.
  - Admin screens are the engine's at `/admin`: never build an admin.
  - The steps prompt says which form the app is.
- **The planner's instructions:** the spec still describes the data and its
  rules in words. Nothing changes there, except that "Admin" in a spec now
  means the engine's admin plus whatever the owner asked beyond it.

## Moving apps over (part M: `api/` migration, `web/` admin)

- **A build kind, `move_to_engine`,** on a project whose `backend` is `go`.
  Its brief tells the builder to:
  1. Write `backend/app.yaml` saying everything `backend/` does: every
     route, rule and refusal sentence. Check it with `rak_check_app_yaml`.
     Where the engine cannot say something, stop with a report naming what,
     and change nothing.
  2. Write `backend/import.sql` copying every row of the old tables into
     the engine's (`app.<collection>`), keeping ids, refs, timestamps and
     the order codes' numbers. RAK Kit's users and sessions are not touched.
  3. Rewrite the frontend's calls to the server through
     `src/rak/engine.ts`, page by page, keeping every page's behaviour.
     Drop the hand-written admin pages for the engine's `/admin`, with a
     link where the old admin was.
  4. Swap the root Dockerfile for the engine form (with `import.sql`),
     delete `backend/*.go` and the Go module, and open its pull request.
- **Release.** RAK merges it like any change. Once the app is live, it
  checks:
  - `/healthz` answers;
  - `/api/_schema` reads;
  - the row counts of the old tables equal the new.

  Then it sets `projects.backend = engine`. A failed release leaves the
  old revision serving; the old tables are never dropped.
- **Admin console:**
  - Each project shows its backend.
  - A Go project has **Move to the engine**: a confirmed dialog with a
    reason, audited.
  - `POST /api/admin/migrations/engine {project_ids?}` moves several, one
    at a time, the next only once the one before is live or failed.
  - A Migrations page lists each with its state and report.
- **Credits:** a move is RAK's, never charged to the owner.
- **Notice:** the owner is told once their app has moved.

## What integration settled

- **The engine service runs its tools by its image's command.** Inframan
  runs a start command through `/bin/sh`, and the engine's image is
  distroless, so the service builds `engine/Dockerfile.tools`, which is the
  engine's Dockerfile with `CMD ["tools"]`. A test holds the two files
  alike. Each app's Dockerfile says `serve` itself.
- **One backend type.** `projects.backend` is `store.Backend`, read from
  the project's own field everywhere. The moves read it through
  `EngineMigrations.ProjectBackend`, and it is written by
  `Store.SetProjectBackend`, or by a move that ends live.
- **The api calls the engine's tools too.** RAK's api has
  `ENGINE_TOOLS_URL: service/rak/engine`, as the mcp server does. A move
  reads the format from it and checks the app.yaml it is given. Without
  it, a move fails at once and changes nothing. The move is made with
  `cmd/api`'s `moveEngine`: the image from `engine.Images`, the check and
  format from `engine.Tools`, and the Dockerfile from
  `template.EngineDockerfileImporting`.
- **A moving app's builders get the engine's tools.** The MCP server
  lists `rak_check_app_yaml` and `rak_engine_client` to an engine app's
  builders, and to a Go app's builders while it has a move queued or
  running.
- **Only the current form moves.** A move is made only where web is the
  app's one server, built from the repository's root
  (`template.MoveEngineEnv`). An app of the older form, with an `api`
  service of its own or a file of one application, fails at once, saying
  so, and writes nothing. Moving it would take a service out, which a
  release refuses without an approved deletion.
- **The engine's env reaches a moved app.** The move's first commit
  (`[skip ci]`) also gives web `RAK_ORIGIN` and `ENGINE_DB_MAX_CONNS` in
  inframan.yaml, beside its kit settings. RAK's live view may then frame
  the moved app, and the merge releases it with the engine's pool. A Go
  server ignores both.
