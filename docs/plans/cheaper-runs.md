# Cheaper runs: a code map, briefs that say where to start, shorter instructions

What the user asked on 2026-11-28: make RAK's app builds cheaper. A builder
run's cost is mostly the context it reads again with every call: its
instructions, SPEC.md, and the files it opened to find its way. These fixes
cut what it reads before it starts, and how often its context is compacted.

## The code map (`.rak/map.sh`)

The template commits `.rak/map.sh` beside `.rak/tc.sh`. `sh .rak/map.sh`
prints the app in a few KB, as `name:line` with line ranges, so a builder
reads only what it needs, by range (`sed -n A,Bp FILE`):

- **Docs:** the line counts of DESIGN.md, PRODUCT.md, .rak/design-notes.md
  and design/home.html.
- **SPEC.md and CHANGES.md:** every `##` and `###` heading with its lines,
  fences skipped.
- **Backend:** each Go file's functions, its types and each route where it
  is registered (`[POST /orders]`, `[GET]` alone for the path before), `/api`
  left out. A file of internal/ lists its exported names alone; a file of 100
  lines or fewer with no route is listed by name (`small:`). `+t` marks a
  file with its test beside it.
- **Frontend:** each component and export, and the `<Route path>` it serves.
- **Styles:** each CSS file's sections (its column-0 comments) and the class
  prefixes each defines.
- **Tests** not beside a listed file.

It is POSIX sh and awk alone, as the runtime has them (Alpine's busybox), and
reads `git ls-files` (or `find`), never node_modules, .toolchain, the vendored
skills or a build's output. It runs in about 0.2 s.

Its size, measured on the read-only clones of two of Prod's apps:

| App | Map |
|---|---|
| The starter app | 1,484 characters |
| Apni Dukaan Sidhpura at step 3 (`630d22b`) | 3,900 |
| Shuddh Dairy (milk subscription) | 3,921 |
| Apni Dukaan Sidhpura, five steps and two changes on (55 routes) | 7,265 |

The finished Sidhpura is over the 6 KB asked for: its routes are most of it,
and they are what a builder looks for. Still under 2,000 tokens.

## A task says where to start (`buildtask/start.go`)

- **A step** (`StepStart`, in its run's input and in `rak_next_task`'s
  answer): run the map; of SPEC.md read only its Overview, its Rules for the
  whole app and this step's sections, named where the step's words name them
  (`StepSections`: a page by its path or name, an entity by its name or its
  plural, Admin by `/admin` or the word); read the code by its ranges, never
  a whole file it does not change; what the run read already is still in
  context unless the harness compacted it.
- **A spec built whole** (`SpecStart`), **a change** (`ChangeStart`) and **a
  fix** (`FixStart`) start from the map too.

## Shorter instructions (`inframan.yaml.tmpl`, `.rak/guide.md`)

The builders' prompts are cut to under 7 KB each, and what only some tasks
need moves to `.rak/guide.md`, which a prompt names section by section with
when to read it: The backend, Admin, inframan.yaml, Design, Design notes.

| Prompt | Before | After |
|---|---|---|
| builder (step 1) | 13,211 bytes | 6,993 |
| steps (every later task) | 13,374 bytes | 6,990 |
| `.rak/guide.md` (read when needed) | — | 5,608 |

Measured with the slug `sunrise-bakery`. `TestTheGuideHoldsWhatThePromptsLeaveToIt`
holds every section a prompt names to the guide, with the facts it must keep.

## Compacting later: `limits.compact_at: 96000`

Both builder agents compact their context at 96,000 tokens, where Inframan's
default is 64,000 (`limits.compact_at`, inframan-monorepo #592; 40,000 to
200,000). A builder re-reads what a compaction took (the spec, the code it was
working on), so on its long runs a later compaction costs less than an early
one. The planner keeps Inframan's default.

It is safe to ship before every instance has #592: a backend from before
ignores the key, since its parse of inframan.yaml is not strict.

## Sharper step briefs (`planner/AGENT.md`, `AGENT-lite.md`)

The planners write each step's description to name its pages and routes and
the data it adds (its tables and fields), in a sentence or two, so
`StepSections` finds them and the builder reads only those.

## Projects built before (`template/instructions.go`, `orchestrator/instructions.go`)

Before every build after the first, the builder stage brings the project's
builders to the template's (`refreshBuilders`):

- `template.ApplyInstructions` edits inframan.yaml's `builder-<app>` and
  `steps-<app>` in place: their `prompt`, and their `limits.compact_at`,
  added after `max_turns` with its comment where they have no limits, other
  limits kept. Every other line is left; the result is read back. A file it
  cannot rewrite in place (a prompt not one block of text, limits written
  flow) is left as it is, logged.
- `template.BuilderFiles` are `.rak/tc.sh`, `.rak/map.sh`, `.rak/guide.md`
  and `.rak/platform.md` as the template has them. The vendored skills and
  the first builder's `.rak/design-notes.md` are left.
- What differs is one commit on the default branch, "RAK: the builders'
  instructions and tools". With inframan.yaml in it, it releases the
  builder's application, and the run waits for that release (BuilderWait, 20
  minutes at most); a release that fails or does not end is said, and the
  builder builds with the instructions it had. Tools alone are committed with
  `[skip ci]`.
- Nothing of it fails a build. The builder's ready wait is measured from its
  own entry, after the refresh.

### Not done

- A project of the one `builder` agent from before the steps agent keeps its
  instructions.
- If the process stops between the commit and its release's end, the next
  process finds nothing to commit and does not wait for that release: the
  builder stage's ready wait is all.
- A project whose web service names no `watch_paths` (from before they were
  written) is released by the commit as well.

## Tests

- `template/map_test.go`: the map of a fixture app, in a repository and not;
  plain shell.
- `template/template_test.go`: both prompts under 7,000 bytes, compacting at
  96,000; the facts the prompts keep.
- `template/instructions_test.go`: a file from before (`testdata/before-run-fixes.yaml`)
  brought up to date in its builder lines alone, its owner's limit kept,
  written again unchanged, and shaped by the plan sync after; the template's
  own file in every shape unchanged; the one builder of before left.
- `buildtask/start_test.go`: each step's sections found from its words.
- `orchestrator/instructions_test.go`: a project from before committed and
  its release waited for before the run; tools alone with `[skip ci]` and no
  release read; a release pending or failed passed over; a file RAK cannot
  rewrite left, its tools still committed.
