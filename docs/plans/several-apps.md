# Several apps in one project

A business asks for more than one app: Sidhpura's customers order from one,
its shopkeepers and delivery riders work in another, and its owner runs
everything from a third. Each is an **entry point** into the same project: one
backend, one database, one sign-in service (RAK Kit), but its own address, its
own pages, and its own Android app.

## What a project is

- A project is one app, its **main app**, until its spec or a change gives it
  more. The main app keeps everything a project has now: its name, its address
  (`projects.live_url`, the web service's own `web-<slug>…` address), and its
  Android app.
- The others are the project's **apps** (`store.App`, `projects.apps`): a name,
  a title, who it is for, and its address once a release gives it one. At most
  `store.MaxApps` (4). An app is never taken away by a spec or a change: its
  address may be in people's hands.
- An app's **name** is its word in addresses and code: lower-case letters and
  digits, a letter first, 2 to 12 characters (`store.AppNameProblem`). `web`,
  `www`, `api`, `rak`, `main` and `app` are RAK's.

## Addresses (Inframan's `auto_domain_names`)

Inframan gives a web service more automatic addresses under the same wildcard
certificate (Finding #24 of Inframan's CLAUDE.md, "More addresses for one
service"): `auto_domain_names: [partner, admin]` on the service serves it at
`https://partner-<slug>.<infra>-<id8>.<domain>` too. Every address reaches the
same pods, which tell the app apart by the address they were asked at. Inframan
reports them on the service as `auto_domain_hosts` (name → host).

RAK keeps the web service's `auto_domain_names` equal to the project's apps'
names (`template.ApplyAppNames`), and records each app's address from
`auto_domain_hosts` after every release (`store.SetProjectAppURLs`).

The first word of an address's first label is the app's name up to its first
hyphen, which is why a name has no hyphen. The main app's first word is `web`.

## Data (groundwork, done)

- `store.App{Name, Title, For, URL}`; `AppsProblem`, `MergeApps`, `AppNames`,
  `AppNamed` (`api/internal/store/apps.go`).
- Migration `0028_several_apps.sql`: `specs.apps`, `changes.apps`,
  `projects.apps` (jsonb lists), and `android_apps.app` and
  `android_builds.app` (`''` is the main app; `android_apps`' primary key is
  now `(project_id, app)`).
- `Spec.Apps`: the apps a spec gives the project (`Store.SetSpecApps`, on the
  newest spec while it is proposed). `ChangeRequest.Apps` and `ChangePlan.Apps`:
  the apps a change adds or renames. Accepting either (`AcceptSpec`,
  `QueueSpecBuild`, `QueueDesignBuild`, `AcceptChange`, an amendment's accept)
  merges them into the project's (`MergeApps`) in the same transaction.
- `Project.Apps` is never written by `UpdateProject`: accepting a spec or a
  change writes the list, and `SetProjectAppURLs` writes the addresses.

## The frontend's contract

RAK writes two files to the app's repository whenever its apps change; the
builder reads them and never edits them:

- `frontend/src/rak/apps.json`: `{"apps": [{"name", "title", "for", "url"}]}`,
  the project's apps besides the main one, `url` `""` before its first release.
- `frontend/src/rak/apps.js`:
  - `APPS`, the list from apps.json.
  - `currentApp(location = window.location)`: the app the page is in, or
    `null` for the main app. The query `?app=<name>` wins, and is kept for the
    tab (sessionStorage `rak-app`); `?app=main` (or empty) goes back to the main
    app. Otherwise the hostname's first label up to its first hyphen, where it
    is one of `APPS`' names.
  - `appURL(name)`: an app's address from apps.json, `null` where it has none
    yet.

The builder builds each app's pages behind its own component, picked in
`App.jsx` from `currentApp()`:

```jsx
const app = currentApp();
if (app?.name === 'partner') return <PartnerApp />;
return <MainApp />; // the main app, and an app not built yet
```

Every app calls the same backend at `/api/` on its own address, so its data,
rules and sign-in are the project's. Each address is its own origin: a person
signs in to each app on its own.

## Build and release

- Before a build's builder runs, the orchestrator writes inframan.yaml's
  `auto_domain_names`, `apps.json` and `apps.js` where they differ from the
  project's apps, in the commit that brings the builders' instructions up to
  date (`refreshBuilders`). The first build renders them with the template.
- The task names the project's apps, their addresses and the contract above
  (`buildtask`). A step or change that builds an app's pages says which app.
- After a release, the orchestrator reads the web service's
  `auto_domain_hosts` and records each app's address. RAK Kit allows sign-in
  from every app's address (`kit.PostgresApps`).

## Planner

- `propose_spec` and `propose_change` take `apps`: `[{name, title, for}]`, held
  to `AppsProblem` (a change's, merged with the project's). `get_project` and
  the build tools show the project's apps with their addresses.
- The planner proposes an app where a different group of people does a
  different job (a shop's customers, its partners, its riders, its staff),
  never for a page or a section: those are routes of the app they belong to.
  The main app is the one most people use. Each app gets its own address and
  its own Android app, and all of them share the backend, database and
  sign-in. A step that builds an app's pages names the app.

## Android

- One Android app per app: `android_apps` keyed by `(project_id, app)`, the
  main app `''`. An app's package is the main app's with `.<name>` after it,
  its name the project's with the app's title, and its host the app's
  address. An app without an address yet has no Android app.
- `assetlinks.json` (served by every address, from the same frontend) lists
  every Android app of the project, each with its fingerprints.
- The Android card and the admin's list each app, and the API takes
  `?app=<name>` on every Android route.

## Who builds what

The groundwork is on `claude/multi-app`. Three parts, each in a worktree of its
own, merged into it:

1. **Planner** — `api/internal/mcpserver` (but `next_task.go`), `planner/`,
   `web/src/pages/project/SpecCard.jsx`, `ChangePlans.jsx`.
2. **Builds** — `api/internal/template`, `api/internal/orchestrator`,
   `api/internal/buildtask`, `api/internal/inframan`, `api/internal/kit`,
   `api/internal/mcpserver/next_task.go`.
3. **Android and the project page** — `api/internal/store/android*.go`,
   `api/internal/web/android*.go`, `api/internal/android`,
   `web/src/pages/project/AndroidApp.jsx`, `Project.jsx`,
   `web/src/pages/admin/`.

RAK's side is merged only once alpha runs an Inframan backend that knows
`auto_domain_names` (Inframan #594): an older one refuses the file.
