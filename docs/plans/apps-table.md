# Apps are rows; a plan counts apps

A project groups its apps, as an Inframan application groups its services
(several-apps.md says what an app is). Until now a project's extra apps were
a jsonb list on its row and a plan's limit counted projects, so one project
of five apps took one of Pro's three. Now every app is a row of `apps`, and
a plan's limit counts apps across the account's projects.

## The table (migration 0029)

- `apps`: `id`, `project_id` (deleted with the project), `name` (`""` for
  the main app, else its word in its address), `title`, `for_whom`, `url`,
  `position` (the main app 0, the others from 1, in the order they were
  accepted), `created_at`; one row a project and name.
- Every project has its main app's row: the migration made one for each,
  and a trigger on `projects` makes one for every project inserted, so a
  project made by the release before this one, while both serve, has it too.
  The main app's address stays `projects.live_url`, its title the project's
  name.
- The apps in `projects.apps` became rows, with their addresses, and so did
  the app of any Android app a project listed nowhere else. `android_apps`
  now references `apps (project_id, name)`: an Android app is one of the
  project's apps, and goes with it.
- `projects.apps` is no longer read or written. It stays while a release
  from before may serve beside this one, and a later migration drops it.

The store reads a project's apps from the table (`projectAppsCol`), so
`Project.Apps` is what it was: the apps besides the main one, in their
order. Accepting a spec or a change writes them (`mergeProjectApps`: a new
one after the others, one of a name the project has renamed in its place;
none is ever taken away), and a release their addresses
(`SetProjectAppURLs`).

## The limit

- `plans.Plan.MaxApps` (`max_apps`): Free 1, Go Live 1, Pro 3, Showcase 30.
  RAK's own bound over every plan but an internal one is `RAK_MAX_APPS` (5;
  `RAK_MAX_PROJECTS` is read where it is unset).
- A new project is one more app: creating one past the limit is refused
  (`plan_limit`, or `app_limit` where RAK's bound is the one), counted in
  the transaction that makes it.
- Build with this design and accepting a change are refused where the apps
  they add would pass the limit (`refuseApps`): "This adds 1 app, and your
  account has 3 apps of the 3 it has room for. Your Pro plan has room for
  3 apps, across your projects…". An app of a name the project has renames
  it and takes no room.
- The planner is told the room (`get_project`'s `plan.max_apps` and
  `plan.apps`), and `propose_spec` and `propose_change` refuse apps the
  customer could not accept, saying how many fit and that a bigger plan has
  room for more.
- A plan lowered keeps the apps made before; no more are made until the
  account is under its limit.
- `GET /api/account` says `apps: {count, max}` and `projects`, the count of
  projects; the site's "Up to three apps" and the account's "Apps: 2 of 3"
  read them.
