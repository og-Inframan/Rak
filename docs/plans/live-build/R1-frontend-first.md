# R1, part 2: the frontend first, the server when a step needs it

The owner's ask (docs/plans/live-build.md): the fastest working thing goes
live first. A new app starts as its frontend alone, its content in its own
files; the backend is declared, built and given a database only once a step
of its spec needs one. The app is always one service, `web`: first nginx
serving the frontend, then one binary serving its API and its pages.

## What changed

- **The template's app is the frontend alone** (`template/files/inframan.yaml.tmpl`).
  Its section has one service, `web`: `path: frontend`, nginx on 8080, its
  automatic address, `build: {method: docker, dockerfile: ./Dockerfile,
  watch_paths: [frontend]}`, no env, no connection, no appstore, no api and no
  `API_URL`. nginx needs no setting (`frontend/nginx.conf`, no envsubst):
  `/api/*` answers 404 `{"error":"This app has no server yet."}`, never a
  failed start. The content goes in `frontend/src/content.js`.
- **The backend's files are there, ready**: `backend/` as before, and a
  Dockerfile at the root that builds the app as one binary: the frontend's
  build (npm ci, test, build), Go with that build embedded
  (`backend/internal/web`, `embed.FS`: the pages with SPA fallback, gzip,
  ETags, immutable assets), distroless, `/api/*`, the pages and `/healthz` on
  8080. `backend/Dockerfile` is gone.
- **RAK frames the app**: both servers send `frame-ancestors <RAK's origin>`
  (`__RAK_ORIGIN__`, filled from `RAK_PUBLIC_URL`'s origin; `'none'` where
  unset) and no `X-Frame-Options`, so the live view's `frameAllowed` passes.
- **RAK declares the server before the step that needs it**
  (`orchestrator/server.go`, `declareServer`, the run stage's first act).
  A spec's step says whether it needs the server (`store.Step.Backend`).
  Before the builder builds the first that does, RAK commits to the app's
  inframan.yaml (`template.ApplyBackend`, yaml.v3 node edits, read back,
  idempotent, nothing removed): `web`'s `path: .`, its build from the root
  watching `[frontend, backend]`, RAK Kit's URL and key, larger resources
  where they were the frontend's, and `DATABASE_URL: postgres/<db>`. On a
  paid plan `<db>` is the app's own appstore Postgres (`<slug>-db`, inserted
  before `services:`); on Free it is `RAK_FREE_DB_INSTALL`, a database of its
  own on the Postgres every Free app shares, with no appstore entry. While
  `RAK_FREE_DB_INSTALL` is empty (as on Prod now) Free gets no server: such a
  step is built as the pages alone, said once on the build's events. The
  commit is a push of its own, so the database installs before the step's
  release needs it. A steps build (one run) ends before such a step, and a
  new build commits before its run.
- **Planners plan the whole app, frontend first** (`planner/AGENT.md`,
  `AGENT-lite.md`, `mcpserver`): one to six steps on every plan,
  `steps[].backend` in `propose_spec`, step 1 the frontend alone wherever the
  plan builds more than one (refused otherwise). The light planner says the
  later steps in a few words. A plan's `MaxSteps` is how many are built:
  Free and Go Live build step 1 (which may need the server where the minimum
  version must save something) and stop, the notice saying the rest wait for
  Pro; Pro builds six.
- **The builder is told what each step is** (`buildtask`): a step that needs
  the server is told it has one; a frontend-only step is told to leave
  `backend/` alone and never build or test it (`.rak/tc.sh setup frontend`
  installs no Go); one whose server is withheld is told to build the pages
  alone. Both builder prompts say the app is one service and never to add one.
- **Smoke** asks `/api/health` only of an app with a server.
- **A project made before** keeps its `api` and `web`: nothing is declared,
  its steps are not told they are the frontend alone, and its releases are
  as before.

## How a build goes

Setup releases the builder alone (part 1). Step 1 (frontend alone): the
builder writes `frontend/`, the merge releases `web` as nginx, smoke asks
`/`. The first step with `backend: true`: RAK commits the server's
declaration, then the builder's run fills `backend/`; its merge releases
`web` as the one binary, smoke asks `/` and `/api/health`.

## Tests

`cd api && GOWORK=off go test ./...` (store and web against `rak_r1`) and
`cd evals && GOWORK=off go test ./...`: all pass, after rebasing onto
origin/main at #22.

- `template/backend_test.go`: the frontend-alone file; the server's
  declaration line for line, declared once; Free's shared database with no
  appstore; the plans' shapes keep it; a builder's own lines kept; projects
  made before unchanged; refusals.
- `template/images_test.go` (`RAK_TEST_DOCKER=1`, `RAK_TEST_DOCKER_CA` for a
  re-signing proxy): both images built and served: `/`, an SPA path,
  `/healthz`, `/api/health` (404 frontend, 200 server), framed by RAK alone.
- `web/live_frame_template_test.go`: the live view's `frameAllowed` passes
  RAK's origin, and no other, for nginx's policy and the one server's, as its
  own code makes it.
- `orchestrator/server_test.go`: declared before the first backend step,
  once; Free with the shared database; Free with none built as pages alone;
  Free stops at step 1 with its notice; a steps run ends before a server
  step; projects made before; smoke.
- `mcpserver`, `buildtask`, `config`, `plans`, `template` (prompts carry the
  frontend-only rule), `evals`.
- The three forms of the file (frontend alone, own database, shared database
  with the light shape) pass Inframan's `ParseManifest`/`ValidateManifest`
  (checked by hand against the monorepo's `shared/inframan_yaml`).

## Still open

- A change has no backend flag: a change that must save something on a
  frontend-only app gets no server.
- Free to Pro does not queue the later steps by itself, and a Free app given
  the shared database keeps it after the upgrade.
- The planner does not know `RAK_FREE_DB_INSTALL` is empty: a Free spec that
  saves something is built as pages alone, said on the events.
- A spec proposed before this release has no flags: on a new template its
  steps never get a server.
- The server's commit releases the live app once more before its step.
- RAK reached at another origin than `RAK_PUBLIC_URL` (its automatic
  address) cannot frame the app.
- Nothing of it has run on Prod.
