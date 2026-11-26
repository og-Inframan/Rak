# RAK's evals

Sixteen briefs, and a runner that builds each one the way RAK does once a
customer presses **Build it**, against the real Inframan and GitHub, and
records what each came to.

**Every run spends money.** A brief cost $2.92 by hand (site-builder-test: a
bakery, 19 minutes), so the sixteen cost about $48, and one whose release
fails costs more: the builder's runs may spend up to $15 each, and each
eval's builder up to $60 in a month. A run needs a person's approval first,
given on the command line as `--approve-spend`.

## The briefs

`briefs/<name>/SPEC.md` is a spec as RAK's planner proposes it, in the
structure `rak/planner/AGENT.md` defines (Overview, Users, Pages, Data,
Admin, Look and feel, Sample content, Out of scope): a bakery, a salon's
bookings, a gym's classes, a clinic's appointments, a restaurant's menu and
orders (in Portuguese), a tutor's sessions, a real-estate agent's listings, a
florist, a car wash, a yoga studio (in German), a print shop, a cleaning
service, a food truck (in Spanish), a dentist, a pet groomer, and a
photographer's landing page. A brief is a web app unless its folder's
`KIND` says `landing_page`, the planner's other kind, which RAK designs with
the landing-page-design skill.

Check them, calling nothing:

```sh
GOWORK=off go run . --dry-run
```

The tests (`GOWORK=off go test ./...`) hold every brief to the planner's
structure and limits (`brief.go`), and hold the planner's instructions and the
builder's prompt to the same sections.

## How a run works

The runner is RAK's own code, not a copy of it. It drives RAK's orchestrator
(`rak/api/internal/orchestrator`) directly, with RAK's Inframan client
(`internal/inframan`, over the inframan-go SDK) and RAK's GitHub App
(`internal/githubapp`). For each brief it does what RAK's web API does when the
customer presses **Build it** — a project, the spec proposed and accepted, an
initial build queued — and the orchestrator takes it from there: the
repository with the template and `SPEC.md`, the two Inframan applications on
Prod (the app, and the builder's own), the builder's run, its pull request, the merge, the release, the smoke test,
and any fix builds a failed release starts.

Two choices, and why:

- **The store is in memory** (`memstore.go`, the `store.Store` interface kept
  with its rules). A run needs no database and touches none of RAK's
  customers' rows, and RAK's own orchestrator, if it runs meanwhile, never
  sees an eval's build.
- **The module's path is `github.com/og-inframan/rak/api/evals`**, though its
  folder is `rak/evals`. Go lets only code whose import path is under
  `github.com/og-inframan/rak/api` import the api's `internal` packages, and
  the orchestrator, the store and the clients are all internal. A module named
  `github.com/og-inframan/rak/evals` could not import them, so it would have
  to copy the orchestrator, and the evals would test the copy. The `replace`
  lines in `go.mod` point the api and the SDK at this repository.

The runner needs the orchestrator, RAK's Inframan client and its GitHub App
built (they are other tracks of `docs/plans/rak-platform.md`); until they are,
a run stops at its first step with their "not built yet".

## Running it

Once a person has approved the spend:

```sh
export INFRAMAN_URL=https://inframan-802407c6.console.inframan.cloud/api
export INFRAMAN_INSTANCE_ID=802407c6-4d4e-4d03-8f5f-14eff3c4b2cd
export RAK_INFRASTRUCTURE_ID=f498af8b-46c1-4a34-9c5e-c75546d1f819   # Prod
export INFRAMAN_TOKEN=$(inframan auth get-token)   # or leave it unset to sign in as the service account
export RAK_GITHUB_ORG=… RAK_GITHUB_APP_ID=… RAK_GITHUB_INSTALLATION_ID=…
export RAK_GITHUB_APP_PRIVATE_KEY_FILE=path/to/rak-app.pem
export RAK_SESSION_SECRET=…   # rak-session-secret: each eval's app's RAK Kit key is made from it

GOWORK=off go run . --approve-spend                      # all sixteen, one at a time
GOWORK=off go run . --approve-spend --only bakery,salon  # some
```

| Flag | |
|---|---|
| `--dry-run` | Check the briefs and stop. |
| `--approve-spend` | Run for real. Without it (or `--dry-run`) the runner refuses. |
| `--only a,b` | The briefs to run. |
| `--parallel N` | How many build at once (1). Each is its own two applications on Prod. |
| `--timeout D` | How long one brief may take, fix builds included (3h). |
| `--keep` | Leave each eval's applications running; both are deactivated otherwise. |
| `--out FILE` | The results file (`results/<time>.json`). |

Each eval is a project made as `eval <brief> <MMDD-HHMM>` and named, as RAK
names every project before its repository is made, from its plan: the
brief's title, its slug the title's words and five random characters
(`sunrise-bakery-k3m9q`, the results' `slug`). That slug is a repository in
RAK's GitHub organization, and on Prod an application of that name and its
builder's, `<slug>-builder`. The repositories stay. A deactivated
application keeps its PostgreSQL, which is deleted from the console.

## Results

`results/<time>.json` holds one entry a brief:

| Field | |
|---|---|
| `pr_opened`, `pr_url` | Whether a build's run opened a pull request, and the last one. |
| `release`, `revision` | `succeeded`, `failed` or `not_reached`, and the last release's revision. |
| `smoke`, `live_url` | `passed`, `failed` or `not_reached`, and the app's address. |
| `status` | The project's at the end: `live`, `failed`, or where it was when the run gave up (`error` says why). |
| `builds`, `fix_builds` | How many builds it took, and how many of them fixed a failed release. |
| `cost_usd` | What its builds' runs cost. |
| `minutes` | From **Build it** to its end. |

Beside it, `results/<time>/<brief>.log` is each brief's build events as they
came, and the runner prints a table at the end.
