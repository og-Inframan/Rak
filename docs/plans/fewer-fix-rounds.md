# Fewer fix rounds: a failed release says why, and the platform's failures are not the builder's

A release that fails starts a fix: a fix build (a new run of the builder),
or, in a steps run that goes on, a fix task. Each round costs about
$0.5 to $2 and 5 to 15 minutes, and a step gets two (`Config.Fixes`). The aim
is fewer of them: a builder told exactly what failed fixes it in one round,
and a release the app did not fail is not sent to the builder at all.

## What made releases fail (read on Prod, 2026-11-29)

Read from Prod's Inframan with read-only calls (the apps' runs, their
pipelines, the builders' runs and the apps' logs), for the apps RAK built
between 2026-11-25 and 2026-11-29. Most builds released first time: of the
eight apps still on Prod that were read, six had no failed release at all
(the projects deleted since could not be read). The failures there were:

1. **The platform's, sent to the builder as a fix.** Tala Dance and Yoga
   Studio (`tala-dance-and-yoga-studio-zxi9c`), step 2: its releases 2 and 3
   failed as the Postgres its inframan.yaml declares (RAK's, which the
   builder never changes) did not install: `postgres …-db did not install:
   timed out waiting for clusters/…-db to become Ready (… No instances are
   present in the cluster …). The next release tries it again.` RAK asked the
   builder to fix release 2 ($0.35, 6 minutes). Its summary: *"I never found
   what made the release fail. The failure message only said 'service web
   failed', and I had no deploy log."* It guessed, cutting the app's sample
   classes from twelve weeks to six, and the fix's release failed the same
   way. A person stopped the next one. (Prod's SSD quota had been full the
   week before, `3db4a9f`, which fails a Pro app's own Postgres so.)
2. **A failure RAK read as saying nothing.** Why the builder saw "service web
   failed": a release that fails before any of its steps run (the install of
   what inframan.yaml declares comes first) has no step marked failed, and
   `ReleaseFailure` read only the steps. The cause was in the run's own log
   (`list_application_deployments`' `logs`), which RAK did not read.
3. **A server that crashed as it started, said without its cause.** Apni
   Dukaan Sidhpura, releases 16 and 17: the run's failed step, Wait for
   ready, says `Knative service "web-v17" is crash-looping … in
   CrashLoopBackOff after 1 restart(s) (type: WORKLOAD_CRASHLOOP)`, and no
   more. The server's own log (`get_logs`) said why: `rak-engine: stopped …
   the import did not run, so the engine did not boot: /app/import.sql, line
   8: relation "public.categories" does not exist`. Those two were RAK's own
   plan-sync commits (fixed in #73), not a build's, but any start failure is
   handed to a builder this way: the engine refusing ADMIN_STAFF as it reads
   its settings (`readSettings`, before it listens), a seed row Boot refuses,
   a migration the rows already there break (`store.MigrateError`), a Go
   server's panic or a setting it refuses (ADMIN_PIN and ADMIN_STAFF both
   set, `admin.FromSettings`). None of these is caught
   before the release: `rak-engine check` (the builder's
   `rak_check_app_yaml`, `client.sh`, the image's build) compiles app.yaml
   but does not boot it, and ADMIN_STAFF is in inframan.yaml.

Also seen, and not a release failure: builders do not call
`rak_check_app_yaml` with the whole file once it is large ("I would have had
to paste the whole 50 KB file into it", "I shortened the class seed to one
row" for the check); they run `sh .rak/client.sh`, whose `engine_client`
refuses a file the check refuses, and the image's build runs the same check
again (`engineform/Dockerfile.tmpl`), its problems in the failed step's log.
A pull request of an app.yaml with problems would fail at its image's build
with those problems quoted, so a check RAK runs before merging would find
nothing more than the release says, a few minutes sooner.

## What changed

### A failed release says why (`inframan/sdk.go`, `inframan/start_logs.go`)

`ReleaseFailure` is the text a fix is given (the fix build's input, a steps
run's fix task):

- **A run that failed before any of its steps ran** is said by the run's own
  log, its tail: `Service web failed before any of its steps ran.
  Inframan's log of it:` and Inframan's lines, which say what did not
  install and why. So is a run whose steps cannot be read.
- **A run whose failed step is the server's start** (Wait for ready, or a
  log saying `WORKLOAD_CRASHLOOP`, `WORKLOAD_NOT_READY`, crash-looping,
  did not become ready) also says what that version printed as it started:
  `get_logs` of the application, the service and the run's version
  (`version_name`, web-v17), twenty minutes either side of when the step
  failed. Its errors and warnings where it printed any (by a JSON line's
  level, else by its words), else its newest lines; each line once, its
  time left out, so the line every restart printed again is said once;
  twelve lines at most, each 500 characters at most, oldest first. The
  step's own words keep 1,200 bytes; the rest of the service's room is the
  server's. A log that cannot be read, or holds nothing, leaves the failure
  as it was.

What it prevents: a fix of a start failure made blind, and the second round
that follows a wrong guess. A builder given `relation "public.categories"
does not exist`, `ADMIN_STAFF: "Asha <…>" is not an entry` or `core:
seeding products: row 1: shop: That shop was not found` fixes that line.

### The platform's failures are released again, not fixed (`orchestrator/platform_faults.go`, `inframan/faults.go`)

`inframan.PlatformFault` reads a release's failure for Inframan's own line
that an item of the app store inframan.yaml declares did not install
(`[04:14:57] postgres …-db did not install: …`), and words it for a person:
`postgres bakery-db did not install: timed out waiting for clusters/bakery-db
to become Ready`. Such a release is the platform's: nothing in the app's
code made it fail, and the next release tries the install again.

- RAK releases the same commit again (Inframan's `replay_release`, the
  SDK's Platform as `ReleaseReplayer`), with no builder run, once a merge
  (`maxReplays`), and says so on the build: "Release 3 failed on Inframan's
  side, not in the app: … RAK releases commit abc1234 again, with no change to
  the app." The release stage then waits for a release of the merge newer
  than the one that failed (the failed one is the merge's newest until
  Inframan lists the replay's), for the whole `ReleaseWait` from the replay.
  A steps run waits through it, as for any release; its fixes are not
  counted.
- A replay that fails so again ends the build, with no fix: "The app's
  release 4 failed on Inframan's side, not in the app, and again when RAK
  released it once more: … Nothing in the app made it fail, so RAK did not
  ask the builder to change it." A step that fails so leaves the app live
  with the steps before it, as any step that fails for good does.
- Where it cannot release again (a platform without replays, a release that
  names no commit, as the one that made the application does, or a replay
  Inframan refuses, such as while another release of the app runs), the
  release is fixed as before.

What it prevents: in Tala's case, both fix rounds, and the change the first
one made to the app for nothing; and where the platform's failure passes (a
Postgres slow to come up), the release goes live with no builder run.

## Tests

- `inframan/release_failure_test.go`: a crash at start said by the server's
  own log, its refusal once though each restart printed it, and the query
  get_logs is asked; a log that cannot be read, or holds nothing, leaves the
  step alone; a run that failed before its steps said by its own log, and
  its steps unreadable; `PlatformFault` on Prod's words and on failures that
  are the app's (a line of the app's own log that says the words among
  them); `plainLine`, `alarming`; `ReplayRelease`'s call.
- `orchestrator/platform_faults_test.go`: a step's release the platform
  failed released again and live with no fix build and no run, the failed
  release not taken for the replay's while it is not listed; the replay's
  release given the whole wait; a replay that fails again ending the build
  with no fix; a steps run waiting through a replay with no fix task; a
  replay refused, and a platform with none, fixed as before; the app's own
  failure never released again.

## What is left

- **Nothing checks a start before the release.** The builder cannot run the
  engine or boot app.yaml in its run, and the starts that fail are only seen
  in the cluster. Next: the engine's tools (`/v1/check`, which client.sh's
  `engine_client` uses) could boot the file on an empty in-memory store, so
  a seed row the engine refuses is said with its row and field before the
  pull request; and the MCP server could check an ADMIN_STAFF value the
  builder is about to write (kit.ParseStaff). Both catch the same failures
  this change makes precise, a round sooner.
- **The engine retries what waiting cannot mend.** `boot` tries a seed
  refusal or a `MigrateError` 25 times, about ten minutes, logging "trying
  again until the database answers", before it exits: a release that fails
  so takes ten minutes longer, and its first lines mislead. Only an import's
  refusal stops it at once now.
- **Other platform faults.** Only a declared item's install is recognised.
  A release refused for a full quota, a node that never came or an image
  the registry would not give are still sent to the builder; each needs
  Inframan's words for it, read on a real failure, before it is added to
  `PlatformFault`.
- **RAK's account must be let replay.** `replay_release` asks
  `application:deploy`; a refusal is logged and the release fixed as before.
- **A pull request is not checked before it is merged.** A check RAK runs
  then could send a steps run back on the same open pull request, but saves
  only the image's build: the build runs the same check and quotes its
  problems. Worth it only once a check finds what the release would not say.
