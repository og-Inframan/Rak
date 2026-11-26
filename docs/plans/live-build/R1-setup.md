# R1, part 1: setup releases the builder alone

The owner's ask (docs/plans/live-build.md): release the user's app only when
its first version is ready. On setup, release the builder's application
alone; the app's application is made, and so first released, once the first
pull request has merged.

## What changed

- **The app stage makes the builder's application alone** (`work.go`, `app`).
  A new project's setup is its repository, the template committed, and the
  builder's application (`<slug>-builder`, in RAK's namespace), whose first
  release builds nothing and is out in a minute. Nothing of the app's own
  application is made then, so no release of the starter app runs, and the
  background build (begun as a palette is chosen) gets the repository and
  the builder ready and nothing more (`get_build_status` says "its repository
  and its builder").
- **The app's application is made at the release stage, after the first
  merge** (`work.go`, `makeApp`). A build that reaches the release stage with
  no `AppID` makes it first, under the stage's first event, "Making the app on
  Inframan: its first release puts the merged pull request live."
  (`appMadeEntry`), and records it. Making it releases the branch as it
  stands, which is the merge: the app's first version.
- **The release stage finds that first release.** Inframan's release of an
  application it has just made names no commit (its trigger is "Initial
  deploy", read on alpha's own projects on 2026-11-26), so the merge's commit
  does not find it. Where the build made the application (the stage's event
  says so), the release with no commit, the lowest of them, is the merge's
  (`firstRelease`); every other release is found by its commit, as before,
  the superseded rule included. The fix of a first version that failed, and
  every later step and change, are found by their commits.
- **Resumable.** A build stopped between the merge and the application (or
  before it recorded it) makes it on its next claim: the stage's event is
  written once, and `CreateApplication` returns the application already made
  by name.
- **A first build again** commits no template wherever either application
  is made (`repoFiles`): the builder's application is made right after the
  template, so the builder may have built on it.
- **A project made before is built as it was**: one whose app's application
  was made at setup (alone, beside the builder's, or holding the builder)
  keeps its applications, and its releases are found by their commits.
- The smoke stage and `done` read the app's application as before; it exists
  by then.

## Tests

`cd api && GOWORK=off go test ./...` (store and web against `rak_r1`), and
`cd evals && GOWORK=off go test ./...`: all pass.

- `two_apps_test.go`: setup makes the builder's application alone and
  nothing of the app's before the run; the app's application is made after
  the merge, its first release (revision 1, no commit) is the build's, and
  the events come in that order; the stage waits for that first release; a
  failed first version is fixed and the fix's release found by its commit,
  the app made once; a build stopped before making the app makes it on its
  next claim, once; `firstRelease` and `releaseOf` on a list of releases; a
  project with one application (`madeWithOneApplication`, now made as a
  project made before) and one with its app's application made at setup are
  built as before.
- The fake platform makes an application after a merge as Inframan does: its
  first release names no commit and is of the newest merge, and each merge
  after it is a push.
- Release numbers in the other tests are one lower: no starter release runs
  before the first version.

## Still open

- A push that lands between the merge and the application's making (none of
  RAK's own: the plan sync's rewrite is the one that could) is part of the
  first release, which is still taken as the merge's.
- The web's step labels group the `app` stage with the builder ("Getting the
  builder ready"): right as it is now.
