# Live builds: the frontend first, the backend when needed, and a build worth watching

What the owner asked on 2026-11-26:

- **Give the user a working thing much faster.** Build the frontend first, with its content in the frontend's own files, and go to the backend later, only when a step needs it.
- **No backend for an app that needs none.** A landing page is a web service and nothing else: no api, no database.
- **Release the user's app only when its first version is ready.** On setup, release the builder's application alone. The app's application is made, and so first released, once the first pull request has merged.
- **A live view of the app being built,** worth watching.
- **Notifications that keep the user engaged.** It should be fun.
- **On the Free plan, after the build,** show what the paid plans would build for them and how it would be better.

## Shared, in place before the tracks start

`store.Step.Backend` (JSON `backend`): the step needs the app's API or database. A spec's steps are kept as JSON, so no migration.

## Tracks

Three tracks run side by side in worktrees of this repository. Each commits on its own branch and never pushes. Files are owned as listed; a track touches another's file only by adding.

### R1: build order (`api/internal/template/**`, `api/internal/orchestrator/work.go` and `steps.go`, `api/internal/mcpserver/**`, `planner/**`)

- **The template's app section is the frontend alone.**
  - `web` with no `API_URL` connection, and no `api`, no `appstore` database.
  - The frontend's nginx serves the app with no `/api/` proxy while it has no `API_URL`, and proxies `/api/` once it has one. It never fails to start for want of it.
  - The backend's files stay in the repository, ready.
- **The backend comes in when its step does.**
  - The first build of a step with `backend: true`, in an app whose inframan.yaml has no api, has RAK commit the backend's declaration before the builder runs: the `api` service, the `appstore` database and `web`'s `API_URL` connection, by yaml.v3 node edits as `template.ApplyShape` makes them, and read back.
  - A file can add, never delete, so nothing is ever taken back out.
- **Setup releases the builder alone.**
  - At the app stage, RAK makes the builder's application only.
  - The app's application is made after the first pull request merges, before the release stage. Making it releases the merged branch: the first version.
  - The release and smoke stages work for both that first release and every later one.
  - A project made before keeps its applications as they are.
- **The planners plan the whole app, frontend first.**
  - On every plan, a spec has one to six steps.
  - Step 1 is the frontend alone (`backend: false`), with its sample content in the frontend: the fastest working thing.
  - Steps that need the server come after, `backend: true`.
  - A plan's `MaxSteps` limits how many steps are *built*, not planned. A Free project builds step 1, and its later steps wait for a paid plan.
  - propose_spec's schema and limits, the full planner's and the light planner's instructions (`planner/AGENT.md`, `planner/AGENT-lite.md`) and the builders' instructions in the template all say so.
  - Changing the light planner's instructions must not make it cost more: it plans steps in a few words each.

### R2: the live view (`api/internal/orchestrator/run.go`'s progress, the build events and their API, `web/src/pages/project/BuildProgress.jsx` and new components it uses, `web/src/lib/words.js` additions)

- **What the builder does now, in the customer's words, as it does it:**
  - "Designing the Menu page", "Adding the cart", "Checking it on a phone", "Running the tests ✓".
  - Each tool call is read from the run's transcript, a line for each meaningful one, a second or two apart at most.
  - The reads are kept cheap: one transcript read serves every viewer.
- **A phone-framed preview beside the feed:**
  - before the first version, the design being built;
  - once a version is live, the live app, reloaded as each step goes live, with a moment that says so.
- **Progress through the steps, and how long is left,** from what the step took on average.
- **The loop RAK builds each step in** (`web/src/components/SdlcLoop.jsx`, `web/src/lib/loop.js`, added later): plan, design, code, test, release and check live, drawn as an ellipse with the phone in its middle, the build's stage lit (the build's stages read as code until its pull request, then test, release and check live). Tall around the phone, a neon tube with a spark running round it, what the builder is doing under the phone in its middle; on a phone the build comes above the chat while it runs, and the loop is never taller than the rest of the screen (`fitScreen`), so all of it is seen at once. The landing page shows the same loop beside what RAK makes: the frontend, the backend, the database and the servers.

### R3: notifications and the Free plan's next steps (new `web/src/lib/notify.js`, new components, `web/src/pages/project/Project.jsx` wiring, `web/src/lib/plans.js` additions)

- **In-app moments.**
  - A toast and a short celebration when a step goes live or the build is done.
  - The tab's title says so while the tab is in the background ("✨ Your app is live").
- **Browser notifications, asked for at the right moment** (as the build starts: "Want a ping when it's ready?"):
  - when a step goes live, when the build is done, when it needs the customer;
  - remembered per browser, and never asked again once declined.
- **After a Free build: "What Go Pro builds next".**
  - The spec's later steps, each in a line, locked.
  - What the paid plans make better: the best builders, three designs to choose from, every step built, always on, real phone codes.
  - The prices as `web/src/lib/plans.js` has them, and a Go Pro button.
  - Go Live is offered too, for an app the owner wants always on with real phone sign-in.
- **Fun, but never noisy.** One notification a moment, and nothing while the customer is looking at the page.

## Rules for every track

- **Tests.**
  - `cd api && GOWORK=off go test ./...`, against a database of your own on the shared server: `createdb -h localhost -p 55432 -U postgres rak_<track>` and `RAK_TEST_DATABASE_URL=postgres://postgres@localhost:55432/rak_<track>?sslmode=disable`.
  - `cd web && npm test` and `npm run build`.
  - `cd evals && GOWORK=off go test ./...` where you change the planners.
- **Words** are the customer's: plain, short, no jargon.
- **Write what you did in `docs/plans/live-build/<track>.md`:** what changed and where, the tests, and what is still open.
- **Commits** end with the session's attribution lines. Never a model's name in a commit, a comment or a doc.
