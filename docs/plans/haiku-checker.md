# A checker for the Haiku builders, and an investigator

## Acceptance tests for a multi-step build

With `RAK_ACCEPTANCE_FIRST` enabled, Pro and Showcase projects with a separate
builder application use the existing Sonnet checker before each step of
a multi-step spec or change. It writes a runnable suite against that step's
requirements and reports it to RAK. RAK saves the suite under `.rak/acceptance/` for the Haiku
builder, which runs it and fixes failures before publishing. A retry or a
repair of the same step uses the same suite. RAK checks its contents at the
pull request head and at the released commit.

After release, the same checker runs the suite in its local checkout and
does the usual live checks. A step with a suite requires a verified pass.
The three runs are sequential for each step. Test preparation and verification
use the project's existing checker service and credit accounting.

Pro and Showcase builders run on Haiku (docs/plans/haiku-builders.md): a step
costs a few cents, and a step that releases cleanly can still be wrong, a
page that lists nothing or a form that sends nothing. RAK now adds one more
agent to every project's builder application, `checker-<slug>`, on Sonnet,
which tries what was built and reports what is broken. It never changes
code: what it finds goes to the builder, which fixes it. The same agent has
a second mode, an investigation of a reported bug, which runs on every plan.

## Mode 1: a check of a step just released

Where it is in the loop: after a step's release is live and RAK's free
checks have passed (the server's health, the smoke test of `/` and
`/api/health`, the design detector), and before the build moves to the next
step (`orchestrator/check.go`, from `answered()`).

1. RAK makes sure the checker is in the builder application's inframan.yaml
   (`checkerReady`): it writes the service from the template
   (`template.ApplyChecker`), with the app's own addresses as its egress,
   commits it with the builders' tools ("RAK: the checker, and the
   builders' tools") and waits for the builder application's release. A
   project made before the checker gets it this way, at its next check.
2. It starts a run of the checker with the step, its part of SPEC.md, the
   commit that built it and the app's addresses. The checker reads what the
   commit changed, tries the live app with `inframan-browser` (a screenshot,
   the console, the DOM of each page the step adds or changes) and curl
   (`/api/health`, the engine's `/api/_schema`, the list and read routes the
   pages call), sends no writes but an anonymous visitor's, and, for what
   only a signed-in person sees, boots the app's engine in its own run as
   the test people (below). It calls `rak_report_check` once: a pass, or up
   to eight issues, each what is wrong, where, and how to reproduce it.
3. Issues go back to the Haiku builder as a fix: in a steps build as the
   run's next task (`rak_next_task` answers a fix carrying them), otherwise
   as a fix build. The fix's release is checked again. Two rounds of fixes
   at most (`store.MaxCheckRounds`); issues still found after them are said
   in the build's feed and the build moves on.
4. The feed says each check: "Checking step 2: RAK's checker tries it live.",
   what it found and the round, "Step 2 checked: …".

Its runs are charged in build credits as the builders' are ("Checking step
N" on the ledger). A customer short of credits for a check gets the step
unchecked, as a plan without a checker does.

Which plans: `plans.Plan.Checker`, on for Showcase (the Haiku builders) and Pro
(the full builders); off for Free and Go Live (the lite builders).

## Mode 2: an investigation of a reported bug

The checker, given what someone reports broken, clones the repository,
boots the app's engine in its run, signs in as test people, reproduces the
bug, finds the cause and calls `rak_report_investigation` once:
`reproduced`, the cause, the evidence (each request and what it answered,
what a page showed) and the exact task that fixes it. It changes no code and
opens no pull request. Its input also carries the app's addresses, its
server's recent log and what RAK knows of the app's backend.

Investigations are rows of `investigations` (migration 0036), run two at a
time by `RunInvestigations` beside the builds, each under a lease.

Triggers:

- **A customer's bug report.** When the planner proposes a change that fixes
  something the customer reported broken, it passes their words as
  `bug_report` in `rak_propose_change`. Once the change is accepted and its
  build reaches it, RAK investigates first and waits up to 30 minutes; the
  builder's task then carries what was found, or says the bug was not
  reproduced. Shown in the build's feed; charged to the customer, as the
  build is.
- **An operator, from the admin console.** A project's page has an
  Investigations card: **Investigate** asks what is broken (in the
  customer's words if you have them) and, optionally, why (kept in the audit
  log). The card lists each investigation with its state and, once reported,
  its report; it reads them again while one is under way. One operator
  investigation of a project at a time.
- **An operator, through the API**, with an admin's session, as every admin
  route takes:

      POST /api/admin/projects/{projectId}/investigations
           {"complaint": "…", "reason": "…"}         → 202 {"investigation"}
      GET  /api/admin/projects/{projectId}/investigations → {"investigations"}, newest first
      GET  /api/admin/investigations/{investigationId}    → {"investigation"}

  Each investigation read carries `used_by` (below).

  Refusals: `no_complaint`, `complaint_too_long` (4,000 characters),
  `invalid_reason`, `not_found`, `no_investigator` (a project whose builders
  are not an application of their own), `investigation_open` (409).

An operator's investigation is RAK's to pay: its cost is kept on the
investigation in dollars and credits and charged to no one.

### Earlier findings

An investigation is part of the project's history, whoever asked for it
(migration 0041):

- **The planner reads them.** `rak_get_project` lists the newest five as
  `investigations`: when, who asked (the customer or RAK's operator), what
  was reported, its status (queued, running, reproduced, not_reproduced,
  reused, no_report, failed), its cause and fix, the earlier one it started
  from (`lead`), and `used_by`, the changes whose builder was given its
  finding (its own, reused, or as a lead). Before it proposes a bug fix the
  planner looks for one of the same problem: where there is one, it adds
  its cause and fix to `bug_report` and names it with `investigation_id` in
  `rak_propose_change` (only one of the project's that reported; only with
  a bug report).
- **The investigator starts from it.** When a change's bug report comes to
  be investigated, RAK looks for the latest finding of the same problem:
  the one the planner named, else the newest of the last three days that
  reported and that no change has used yet, which is only ever a lead.
  Every investigation keeps the main commit it ran on (`commit_sha`). Where
  the one named reproduced the bug and the app's code has not changed since
  (the files of main since its commit are RAK's records alone: `SPEC.md`,
  `CHANGES.md`, `DESIGN.md`, `PRODUCT.md`, `.rak/`, `design/`), nothing is
  investigated again: the change's investigation is kept as `reused`, its
  report the earlier one's, and costs nothing. Otherwise it is investigated
  with the earlier finding in its input, as a lead to check, not an answer.
- **The builder is given it.** The builder's task carries the change's own
  report and the earlier finding it started from, or the reused one, saying
  the app may have changed since; where the new investigation ends with no
  report, the earlier finding alone, as a lead to reproduce first.
- **The admin console says who used it.** The API's investigations carry
  `used_by` (the change, named, and how: `own`, `reused`, `lead`), and the
  card shows each one's changes, or that none has used it yet, the earlier
  one it started from, and a reused one as **Reused an earlier finding**.

## Cost

The checker runs on Sonnet (at list prices, $2 a million input tokens,
$10 a million output, cache reads $0.10), effort medium, at most 80 turns
and 20 minutes. Its run budget is $1.00, shared by the two modes, and $40 a
month.

- A check is about $0.15 to $0.40, about $0.22 typically: about 2 credits.
  A step is checked once, and again after each fix: three checks and two
  Haiku fix runs at most, so a step's checking costs $0.22 when it passes
  and about $1 at the worst, against a Haiku step's few cents and a Sonnet
  step's $0.50.
- An investigation is capped at $1.00, about 9 credits.

## Why `inframan: none`

The investigator reads the live app's logs through RAK, not Inframan: RAK
puts the app's server's recent log in its input. `inframan: read` would give
the agent a viewer's reach over the whole instance, every customer's
applications and logs included, and Inframan's tools' definitions, about
150 of them, with every model call. Neither is worth it for one app's log.

## The builder runs the app's engine too

The checker's local runs and the builders' use the same script,
`.rak/engine.sh`, which RAK writes into every repository:

- `sh .rak/engine.sh start [--memory] [--frontend]` fetches the engine
  binary RAK runs (through the run's tools: `rak_engine_binary`, in chunks,
  checked by its SHA-256 and kept outside the workspace), starts PostgreSQL
  with `inframan-postgres` (or keeps the data in memory), serves
  `backend/app.yaml` on 127.0.0.1, waits for `/api/health` and says its
  address; `restart`, `logs [n]`, `url`, `status`, `stop`.
- `sh .rak/engine.sh signin <persona>` prints a test person's session.

The builders are told to reproduce a fix or a reported bug there first, show
it passes after, and say so in the pull request; and that with
`backend/app.yaml` they can boot the app before it is published.

The gateway lets a builder call only the tools of RAK's MCP server its
inframan.yaml lists, and projects made before `rak_engine_binary` list
`next_task`, `check_app_yaml` and `engine_client` alone. RAK adds what a
builder's list lacks of the template's (`template.ApplyBuilderTools`, and
`ApplyChecker` with the checker), in place, nothing else of the file
touched: with the checker; before a builder's run starts; and before a
steps run is handed its next step, change or fix. The commit ("RAK: the
builders' tools") releases the builder application alone, and RAK waits for
it, as for the checker's: a run going on can call what the serving release
lists. Where nothing is missing it is one read of the file. A run that
still cannot fetch the engine (its file could not be edited, or the release
did not come) is told so in its input, as is a fix that names
`.rak/engine.sh` for an app whose server is not the engine.

## Test sign-in, only on loopback

The engine signs test people in at `/api/_local/signin?persona=<p>`:
`customer`, `customer2`, `delivery`, `shopkeeper`, and `owner`, who is the
app's staff (`ADMIN_STAFF` is set to the owner's number locally when it is
unset). It is impossible on a deployed app:

- it is off unless `ENGINE_LOCAL_SIGNIN=1`;
- with it on, the engine listens on 127.0.0.1 unless told otherwise, refuses
  to start on any other address, and refuses to start where `RAK_KIT_KEY` is
  set (a deployed app's);
- each request must come from loopback, with no `X-Forwarded-For` or
  `Forwarded` header (a proxy's).

`engine/cmd/rak-engine/local_signin_test.go` holds each refusal.

## Not in scope: signed-in testing of the live app

The checker tries the live app as an anonymous visitor, and what needs a
signed-in person only in its own run. Signing in on the live app would need
test accounts there: phone numbers whose codes RAK can read (the test
numbers a project keeps are the owner's own), rows the tests write cleaned
up afterwards, and a way to keep test people out of the owner's lists and
counts. None of that exists yet.

## The fixes this came with

- `rak-engine check` catches every problem the engine refuses at boot
  (`store.Tables`'s too, as a field and a flow both named `status`).
- A release whose server never becomes ready (`/api/health` still
  `starting` after a few minutes, or `failed` with the engine's boot error)
  is not live: it fails, and the builder is given a fix with the boot error,
  two rounds at most.
- `rak_next_task` names its task (`task_id`); a publish must name the task
  RAK is at, so a run that started over after a restart is told to ask for
  its current task first.

## When the tests, not the app, are wrong

The checker writes a step's acceptance tests before the builder starts, and
no builder may edit them. A test that is itself wrong therefore stopped a
step for good: the check failed, the fix's builder had nothing to change, a
fix had to be a pull request, and "Try again" ran the same test. Apni Dukaan
(a `jq` expression that could not read plain filter names, and tests written
for an earlier wording of a step) and Waggle (a grep for "uncaught", which the
clean console report says) both stopped so. Now:

- **The checker corrects them.** In a check, a script that fails because it
  is wrong (a command that errors on a correct app's output, a word that also
  appears in a clean report, a requirement the step no longer asks) is sent
  corrected as `rak_report_check`'s `acceptance_fix`, run, with what was
  wrong in the summary. RAK keeps it as the step's newest tests (a new
  passed acceptance check of the subject), puts it on the main branch, and
  says so on the build. Only the script's own mistakes are corrected; what
  the app gets wrong is still an issue. A pull request cut before the
  correction holds an earlier version, which RAK accepts as its own.
- **A correction is the script, not a stand-in for it.** It must keep at
  least half the lines of the script it corrects (its non-blank lines but
  the first, compared trimmed); a placeholder ("the same script with the jq
  line fixed") or a new script is refused, and the checker told to send the
  whole script with only its wrong lines changed. And a run keeps only its
  last correction: one it sent before is set aside (ended `no_verdict`), so
  a draft never stands as a version of the step's tests, which a builder's
  copy could match. Apni Dukaan's checker sent a placeholder first on
  2026-12-06; its second, real script was used, but the placeholder stayed a
  version of the tests.
- **A fix of the checker's issues may need no change.** Its builder reports
  `published.none` with why; RAK checks the step again (a round, as any fix
  is). A release's fix is still a pull request.
- **An edit of a change's plan drops the replaced steps' tests**, and their
  fix rounds (set aside, renamed `replaced:<id>:…`, kept for history): the
  new words get new tests.
- **"Try again" gives the step its fix rounds afresh** (set aside as
  `resumed:<id>:…`); its tests stay, for the checker to correct where wrong.
- **A first build that stopped at step 1 after releasing it can be tried
  again** (it could not before): as a fix of step 1 carrying what stopped it.
