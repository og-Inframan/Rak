# Builders that read less and print less

What the user asked on 2026-11-29: cut what a builder run costs by making it
read less and print less. A step's cost is about a third output, a third cache
writes and a third cache reads, and the last two grow with everything the run
pulls into its context: long command output, whole files, skills, the spec and
the design files, and what it reads again after a compaction. On Sonnet 5.5 a
token that enters the context costs $2.50/M to write once and $0.10/M at every
call after it (25 to 1), so the lever is what enters, and how many calls carry
it.

This follows docs/plans/cheaper-runs.md (the code map, shorter prompts,
`compact_at`). Nothing here starts a run: every number below is measured on the
starter app with this machine's Node 22 and Go 1.26 and Impeccable's engine
0.1.30, or estimated from it.

## What OpenCode does with a command's output

Read in Inframan's notes on the pinned OpenCode 1.19.5 (`agents/internal/
opencode/version.go`, `agentops.ShellOutputLines`): a command's output past 300
lines (or 51,200 bytes) reaches the model as its last 300 lines alone, and the
whole of it goes to a file under OpenCode's own data directory, **which the
agent's tools are refused**. That is the step of the user's example: a `sed …;
cat …; cat …` of eight files went past 300 lines, lost its start, and the next
command read the same files again. A failing test run does the same: two
Testing Library failures came to 620 lines.

## The changes

### 1. `sh .rak/tc.sh check`: every gate in one command, a line each

`.rak/tc.sh check` runs the gates the prompt asked for one by one — `npm ci`
where frontend/node_modules is missing, `npm test`, `npm run build`, with a Go
backend `go vet`, `go build` and `go test`, then Impeccable's detector — each
into a log of its own under `.toolchain/logs/` (git ignores it, the agent can
read it), and prints a line for each that passes. `check frontend` leaves Go
out (as `setup frontend` does), and an engine app, with no backend/go.mod, has
no Go gate anyway. A gate that fails prints the lines that say what failed:

- **vitest**: from its "Failed Tests" section on, each failure once (vitest
  prints each twice), its header, the first 12 lines of its message, the test's
  own frames and code frame; Testing Library's DOM and role dumps past those 12
  lines and every `node_modules/` frame are left out, and the lines left out
  are named (`... lines 321-441 of the log left out`) for a `sed -n` of the log.
- **go test**: the failures and panics, without `ok`, `=== RUN`, `--- PASS`
  and a goroutine trace's frames past ten.
- **anything else** (vite, npm, go vet and build): its last lines, without
  `node_modules/` frames.

At most 60 lines a gate. The run's whole output stays well under 300 lines.

Measured on the starter:

| | Calls | Output |
|---|---|---|
| The six gates run one by one, all passing | 6 | 2,124 bytes (npm test 760, build 371, go test 167, detector 826) |
| `check`, all passing | 1 | 252 bytes |
| `npm test` with two failing Testing Library tests | 1 | 17,219 bytes, 620 lines: cut to its last 300, the first failure lost |
| the same in `check frontend` (with the build and the detector) | 1 | 3,231 bytes, 66 lines, nothing lost |

**Saving, estimated.** Each call carries the whole context: at the 60–90K
tokens a builder's calls carry, a call is $0.006–0.009 of cache reads before it
says anything. A gate round in one call instead of 3–6 (a builder ran them as
`npm test`, `npm run build`, `go vet && go test`, the detector) saves 2–5 calls
and 0.5–2K tokens of output each round: about $0.02–0.05 a round, and a step
has one to three rounds. A failing test run enters 0.5K tokens instead of 4.3K
(−90%), and is not run a second time to see its start: about $0.01–0.03 each.

### 2. `sh .rak/tc.sh quiet <command>`: a test while working

The same, for the targeted runs a builder makes while it works ("run only the
tests of what you changed"): a line where it passes (`ok (2s): Tests 5 passed
(5)`), what failed where it does not, at most 80 lines, exiting as the command
did. Its log is `.toolchain/logs/quiet.log`. Same savings per failing run as
above.

### 3. Testing Library's dumps without colours (`COLORS=false`)

Testing Library colours its DOM dumps whatever `NO_COLOR` says: it reads
`COLORS` (`@testing-library/dom`'s `shouldHighlight`), and in Node it colours
unless that is `false`. tc.sh now exports `COLORS=false` for every command,
`check`'s and `quiet`'s and a bare `sh .rak/tc.sh sh -c …` alike. Measured: the
two-failure run above, 17,219 → 12,126 bytes (−30%) with nothing else changed.
The logs are written without escape codes too.

### 4. `sh .rak/tc.sh detect`: each rule's fix said once

The detector says its rule's fix again under every finding of the rule, opens
with three lines on what it could not check (no browser here), and names files
by their absolute path. `detect` (and `check`'s last gate) prints its findings
with each rule's fix once, paths from /workspace, the three lines left out, and
exits as the detector does (0 nothing, 2 found something, else it could not
run, which `check` says and does not count as a failure). On a sample of six
findings of three rules and an advisory one: 2,279 → about 1,350 bytes; the
more findings of a rule, the more it saves. A builder runs it until it finds
nothing, so two or three times a step with UI changes.

### 5. The detector leaves RAK Kit out (`.impeccable/config.json`)

The starter's own frontend/src/rak/rak.css (RAK Kit's Google button) uses
Roboto, which the detector reports as an overused font: every new project's
first detector run found something the builder may not change. Two built
projects' repositories show the builders spending turns on it, each recording
an ignore of its own (`apni-dukaan-sidhpura`: "RAK Kit's Google sign-in
button"; the newest, `site-builder-test`: "RAK Kit's stylesheet, not the app's
own"). The template
now commits `.impeccable/config.json` with `ignoreFiles: ["frontend/src/rak/**"]`
(the format `impeccable ignores add-file` writes; a later `ignores add-value`
keeps it, tried). **Saving:** the 3–5 calls of finding, deciding and ignoring
it in each new project's step 1, about $0.02–0.04 once.

### 6. A command's output under 300 lines (both prompts' Reading)

The prompts said "keep command output short (`2>&1 | tail -30`)", which cut a
failing test's details and never said why. They now say "keep a command's
output under 300 lines: only its last 300 reach you". With "several in one
command" beside it, this is the rule the user's example broke. **Saving,
estimated:** each read it prevents from being cut saves the part read twice,
typically 5–10K tokens ($0.02–0.05 with the calls that carry it) and a call.

### 7. After a compaction, reread only what the next edit needs

"Read a file once: it is still in context unless the harness compacted it"
now goes on "(then reread only what your next edit needs)". A step that
compacted read the same files six to eight times; what it rereads to find its
way again (the map, SPEC.md, the notes, whole files) is what this stops, not
the range it is about to change. Not measurable without transcripts; a file of
200 lines read three times fewer is about 7.5K tokens, $0.02–0.04 a
compaction.

### 8. The first builder reads Impeccable's skill to its Commands

Its prompt said to read `.rak/skills/impeccable/SKILL.md` (13,287 bytes) and
`reference/craft-floor.md`. Past its `## Commands` (5,892 bytes) the skill is
its commands table, routing, pins, hooks, doctor and foundations, none of which
a build runs; and its Setup's step 2 sends a new build to its playbooks,
`reference/new-work.md` (34,555 bytes), and a build from an approved comp to
`new-work-comp.md` (14,540) and `new-work-world.md` (20,020), whose gates need a
browser and image tools the run does not have. The prompt now says to read it
"to its `## Commands` (no playbook: the brief, world and comp are chosen)", and
the steps builder's fallback (no design notes) the same. **Saving:** 5.9 KB
(1.5K tokens) for certain in a web app's step 1, and up to 69 KB (17K tokens)
where a run followed the playbooks: $0.01 to about $0.13 once, with the turns
the comp's gates would have taken. A test holds the skill's Setup, How to
design and Modes before its `## Commands`, under 8,000 bytes.

### The prompts' size

Both prompts stay under the 7,000 bytes a test holds them to: the first
builder's 6,972 → 6,990 bytes, the steps builder's 6,966 → 6,955 (slug
`sunrise-bakery`). The gate list moved out of the prompt into `check`, the
detector's long command into `detect`; `.rak/guide.md` stays under 8 KB.

## `compact_at`: checked, left as it is

Both agents compact later than Inframan's 64,000 (builder 96,000, steps
128,000). Sonnet 5.5 has no long-prompt price, so the trade is only calls that
carry more against compactions. A simple model — context growing by g tokens a
call from 30K after a compaction, a compaction costing its threshold in
uncached input ($2/M) plus the 30K and 10K of rereads written again — puts a
call's cost, at g = 1.5K, at $0.0148 compacting at 64K, $0.0129 at 96K and
$0.0134 at 128K; at g = 3K (heavy reading), 128K is 4% under 96K; at g = 1K,
7% over. With 20K more of rereads after each compaction the two are equal.
This change lowers g, which moves the best threshold down, but by a few per
cent at most: not worth changing before a transcript of a run after it says
how often each agent compacts.

## Projects built before

Before every build after the first, `refreshBuilders` brings a project's
builder instructions and tools to the template's (`template.ApplyInstructions`,
`template.BuilderFiles`; "Brought the builder's instructions and its code map
up to date." on the feed). So existing projects get, at their next build:

- the new prompts (changes 6, 7 and 8, and the prompts' use of `check`,
  `quiet` and `detect`): inframan.yaml's builder section, which releases the
  builder's application, and the run waits for it;
- `.rak/tc.sh` (changes 1–4) and `.rak/guide.md`.

`.impeccable/config.json` (change 5) reaches new projects only: it is the
project's own, which builders add their ignores to, so RAK does not write it
again. Projects built before have already dealt with the finding (an ignore of
their own, or a finding named in the pull request).

The live feed (`orchestrator/feed.go`) reads `tc.sh check` as "Running the
tests and the build" and `tc.sh detect` as "Checking the design"; a command run
through `quiet` is read as the command it runs. `check` and `quiet` print `ok`
and `FAIL` lines, which `inframan.judgeOutput` reads as passed and failed.

## Not done

- **Reading DESIGN.md and design/home.html in every steps run** (about 3.5K
  tokens a run): the design notes stand for the skills, not for the owner's
  page, and leaving it out could make later screens drift from it.
- **PRODUCT.md read twice in step 1** (`impeccable context` prints it whole,
  then the prompt reads it): about 500 tokens once; not worth the prompt's
  bytes.
- **A notes file for after a compaction**: OpenCode's compaction summary is
  that, written by the model itself; 1.19.5 has no `todoread`, so the todo list
  cannot stand in for it.
- **Measured on real runs.** Every saving above is from the starter's numbers
  and the rates; a run's transcript after this change says how many gate
  rounds, failing runs, cut reads and compactions a step has.

## Tests

- `template/toolchain_test.go`: `check` in a repository of the starter with
  stand-ins for npm, go and the detector that print what the real ones print —
  a line a gate when all pass, Go left out for `check frontend`, `npm ci` where
  node_modules is missing, the tests' environment (`COLORS=false`); a failing
  vitest, go test (a panic) and detector said in under 150 lines, no DOM dump
  past its 12 lines, no `node_modules/` frame, no colour, each rule's fix once,
  the lines left out named and in the log; a detector that cannot run; `quiet`
  passing, failing long (its last 80 lines) and with no command; the detector's
  config; the script is plain sh (sh, dash and busybox `-n` where present).
- `template/template_test.go`: the prompts' new sentences and that they no
  longer say `tail -30` or the detector's long command; Impeccable's SKILL.md
  before its `## Commands`; `.impeccable/config.json` committed; tc.sh's
  strings.
- `template/map_test.go`: the guide's Design and The engine.
- `orchestrator/feed_test.go`: `check`, `check frontend`, `detect` and `quiet`
  on the feed.
