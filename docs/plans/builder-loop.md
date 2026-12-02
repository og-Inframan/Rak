# The builder loop: step 1 on one agent, every later step in one run of another

Measured on Prod on 2026-11-25: the builder (Opus, effort high) built step 1
of a 4-step salon app in 50 turns, 22 minutes and $3.12 (78k output tokens,
$1.56; 4.37M tokens of context re-read, $0.88; 136k written to the cache,
$0.68). Every step was a fresh run: a new pod, a clone, the spec, the skills
and the code read again, the packages installed again. Four steps, about $12.

What the user decided ("option B"):

1. **Step 1** is its own run on the first builder, Opus at effort medium
   (Sonnet since 2026-11-27: Opus is for UI design alone,
   `opus-for-designs.md`).
2. **Every later step** is built by **one run** of a second agent, Sonnet at
   effort medium. It builds a step, publishes it as its own pull request,
   asks RAK what to do next, and goes on until RAK says done. RAK merges and
   releases each pull request as it appears.
3. Between tasks the builder asks RAK through a tool, **`rak_next_task`**,
   served by RAK's own MCP server: the next step, a change the customer asked
   for meanwhile, a fix of a release that failed, or done.
4. Step 1 writes **`.rak/design-notes.md`** (a few KB): the palette tokens,
   type and spacing, the components and patterns it set up, the craft rules
   it applied from frontend-design and Impeccable. Later runs read the notes,
   DESIGN.md and design/home.html instead of the skills, open a skill's
   reference only when a task needs it, and still run Impeccable's detector
   after UI changes.
5. A change asked for once the app is done is a run of the second agent;
   since 2026-11-30 a change plan of several steps is two, under the
   switch's conditions: its first step a run of its own, and every later
   step one run, as a new project's are (below, "A change's steps after its
   first").
6. A fix runs on the second agent, but a fix of step 1 while it is the only
   step built runs on the first.

## The two agents, in RAK's namespace

A new project's `inframan.yaml` (the template, `api/internal/template`) has
two sections: the app (`<slug>`: api, web, its Postgres) and the builders
(`<slug>-builder`), now with `namespace: rak`. Inframan lets an agent call a
`service/<application>/<service>` MCP target only in its own namespace
(`agentops.MCPAddressProblem`, the release's `refuseAgentMCP`); RAK's `mcp`
web service is in `rak`, so the builders' application deploys there.
Applications share a namespace on purpose; a deletion keeps a namespace
another application holds (`NamespaceReclaimableActivity`).

Service names are one application's in a namespace (`SERVICE_NAME_TAKEN`),
so each project's agents carry its slug:

| agent | does | model | effort | budget a run | timeout | turns |
|---|---|---|---|---|---|---|
| `builder-<slug>` | step 1, a fix of it | `anthropic/claude-sonnet-5-5` (Opus until 2026-11-27) | medium | $8 | 60 min | 200 |
| `steps-<slug>` | every later step, change and fix | `anthropic/claude-sonnet-5-5` | medium | $20 | 60 min | 400 |

Each has a month's budget of $40, today's egress list, and one MCP server:
`rak`, target `service/rak/mcp`, tool `next_task` alone (the model sees
`rak_next_task`), secret `rak-mcp-token`, `timeout_seconds: 600`. The models
are named through Prod's model connection, `anthropic` (Anthropic, by
workload identity federation; read with `get_agent_connections`), which
prices both.

The plan asked for a steps run of 150 minutes; Inframan's longest run is 60
(`agentops.MaxTimeoutMinutes`), so a run that ends with steps left is followed
by another (below).

Lengths: a slug is at most 36 characters (`store.MaxSlugBase` and its
suffix). An agent's versions are `<agent>-v<revision>`, its pods' label and
its container's name, at most 63 characters; `steps-<36>-v99999` is 49.
`template.Render` refuses a slug whose agents' versions would pass 63, and
one whose builder application (`<slug>-builder`) would pass a DNS label.

## `rak_next_task`

Served by `api/internal/mcpserver` (`next_task.go`) to a builder alone, its
answer the store's (`api/internal/buildtask`), so the orchestrator's first
task in a run's input and the server's later ones are said in the same words.

**Who may call it.** The gateway names the caller in `X-Inframan-Agent`
(`<application>/<service>`, from the pod's identity) and its run in
`X-Inframan-Run`. `rak_next_task` is served only where the agent is
`<slug>-builder/builder-<slug>` or `<slug>-builder/steps-<slug>`
(`template.AgentOf`); the planner, and any other agent, is refused it, and a
builder is refused the planner's tools. `tools/list` lists a builder its one
tool. The build is the run's: `store.BuildOfRun` finds the build whose
`run_id` is the run (the orchestrator keeps `run_agent`'s answer on the
build), waiting up to 30 s for a run whose first call comes before its ID is
kept; a run of another project's build, or of none, is refused.

**Input.**

```json
{"published": {"pr": 12, "summary": "The booking page, tested."}}
```

`published` is the pull request the builder has just opened for its task;
`{}` (or nothing) asks for the task without publishing, as a first call or
after a `wait`. The server keeps it on the build (`PublishTask`: the pull
request, for the build's task by its number, `task_seq`), as the builder's
word of it; the orchestrator also reads the run's pull requests on Inframan.
`{"published": {}}`, or a `task_id` alone, publishes nothing: it is asked
as `{}` is, and nothing is kept.

**A report is checked before it is kept.** The MCP server has no way to
Inframan of its own, so the orchestrator keeps each run's pull requests as
it reads them (`store.RunPRStore`, migration 0053's `run_pull_requests`),
and the server checks a reported `pr` against them before `PublishTask`
(`checkReported`): it must be one of the run's, open, not a draft or a
partial publish, and after `last_pr`. One closed, merged, a draft or an
earlier task's is refused with why, and nothing changes. One not among the
run's (another run's, or one Inframan has not listed yet) is waited for, 4
minutes at most; then the builder is told to wait, check it is the run's
own and open, and report it again (`buildtask.Recheck`), with nothing kept.
Where the run's pull requests cannot be read, a report is never taken on
trust: the same answer. A report made again of what is kept already (the
build's `pr_number`, or its `published_pr` for the task) is answered as the
first was, and checked no more, so a retry never writes twice. While the
run goes on, the orchestrator takes for the task only the pull request
reported (`taskPullRequest`), never another of the run's that is open.

**A release that never starts.** Where a steps build's report is kept but
RAK has not started on the pull request (`pr_number` is still 0) by the end
of the call's wait, the answer is no plain `wait`: the builder is told to
check that pull request and report it again (`notStarted`), so a run is
never left waiting on a pull request RAK will not take. A release RAK has
started is waited on as before, and merged once.

**Answer.** Each carries `what_to_do`, the task in a sentence or two, and the
pull request title it asks for.

```json
{"task": "step", "step": 3, "of": 4, "title": "Book a cut", "description": "…",
 "what_to_do": "Build step 3 of 4: Book a cut. … Open its pull request titled \"Step 3: …\", then call rak_next_task with it."}
{"task": "change", "change": "Show prices in rupees.", "what_to_do": "Make this change … \"Change: …\" …"}
{"task": "fix", "step": 2, "of": 4, "title": "…", "error": "<the release's failure, 6000 characters at most>",
 "what_to_do": "The release of step 2 of 4, …, failed: find what made it fail … \"Fix step 2: …\" …"}
{"task": "wait", "what_to_do": "Pull request #12 is merged and its release is running. Call rak_next_task again, with {}."}
{"task": "done", "what_to_do": "Every step is live, and nothing else waits. End the run with a short summary: …"}
```

A fix of a change has no step (`"Fix: …"`). A run of a build of one task (a
step's own run, step 1's, a change's, a fix's) is answered its task, and
`done` once it has published.

**A run that changes nothing.** A task the app on main does already (a pull
request before built it) is reported, not built:

```json
{"published": {"none": "Step 3 is live already: PR #4 built steps 3 to 5."}}
```

Every step and change task says so (`buildtask.NoneLine`); a fix never may,
as a release failed and only a pull request releases it again, and `none`
with `pr` is refused. The server keeps the word on the build
(`PublishNone`, migration 0014's `published_none`) for the task it is of
(`Build.ReportSeq`: a steps build's `task_seq`, any other build's
`attempt`, each attempt being a run of its own). RAK counts it as the task
done, the app as it was:

- a **build of one task** whose run ends with no pull request but a `none`
  succeeds (`runStage`): the change is marked done, the project stays
  `live`, the event says why ("The builder opened no pull request for the
  change, as it needed no change: …"), and the build's end tells only what
  is queued next. A run with neither still fails, as before.
- a **steps build** moves its task on at once (`taskUnchanged`): a step is
  counted live, a change done, and the run is given its next task with no
  notice, as nothing new went live.

**Never the same task twice.** A run that has reported on its task (a pull
request, or `none`) is never answered that task again: a build of one task
answers `done` once its `published_seq` is its attempt, and a steps build
waits until the orchestrator has moved its task on.

**A pull request of several steps.** A builder that builds several steps of
SPEC.md in one pull request titles it for them: "Steps 3-5: …" (or "Steps 3
to 5", "Steps 3, 4 and 5"), as a step's own is "Step 3: …". When a change
build's pull request so titled merges, its `live_through` is the last of
them (`titleSteps` in `work.go`), and those steps are live everywhere
(`store.LiveSteps`, `store.ChangedLive`): the steps RAK builds next start
after them, `rak_get_project` and `get_build_status` count them in
`live_steps`, and the web app's steps progress and state panel show them
live. A change made before the spec's first build was of other steps and
counts for none. `propose_change` refuses a change that asks only for a
step already live ("Build step 3", or the step's title) and says why, in
words the planner passes on to the customer.

**Order.** The orchestrator moves a steps build's task on as the task before
it goes live (`taskLive`), or fails to:

1. a **fix** of the task whose release failed comes first: the release's
   failure becomes the run's next task at once (`stepsReleaseFailed`), at
   most `Fixes` (2) in a row;
2. then a **change** the customer accepted meanwhile (`NextAcceptedChange`,
   the oldest first);
3. then the **next step** not live;
4. then **done**.

**Pacing: it waits, bounded.** Once the builder has published its task's
pull request, `rak_next_task` does not answer the next task until RAK has put
that one live: checked, merged, released and the app found answering. It
waits up to 4 minutes a call (polling the build every 2 s), then answers
`wait`, and the builder calls again; the builders' `timeout_seconds` is 600.
So the run is never more than its one published task ahead of what is live.
Why it waits rather than answering at once:

- **Inframan opens a run's next pull request only after the one before was
  merged**; called while it is open, `open_pull_request` adds a commit to
  it. A builder given its next task at once could publish it into the pull
  request RAK is releasing.
- **A failed release is fixed on what failed**: the fix is the next task, on
  a workspace holding nothing built after it, and no step is built on a
  release that did not go live.
- **It costs little**: a release is minutes against a step's twenty, and a
  wait is a turn or two of a conversation already cached. The run's
  workspace, packages and reading are kept, which is where the saving is.

**RAK's server restarts.** A release of RAK replaces the MCP server
(`rollout_strategy: recreate`: the old pod stops before the new starts, about
a minute), and a run spends most of its time in `rak_next_task`. A server that
stops answers a waiting call `wait` at once with `seconds: 30` ("Wait 30
seconds (`sleep 30`), then call rak_next_task again"; `restartWait` in
`next_task.go`), and the steps agent's prompt says to `sleep 30` and call
again after a call that fails, ending the run only after four failures in a
row: a call made at once would find no server, and two quick failures used to
end the run (followed by a new run, so nothing was lost but the saving).

## The build: kind `steps`

`store.Build` gains (migration 0005, every column defaulted, so the rows of
before read as they did):

- `kind` `steps`: steps `first_step` to the last, in one run of the steps
  agent. `step` is the step it is at (the lowest not live, the last once all
  are), `live_through` the last it put live, `tasks_live` how many of its
  tasks went live.
- `task` (`step`, `change`, `fix`, or none once nothing is left),
  `task_change_id` (the change a change task makes, or a fix of one mends),
  `task_error` (the failure a fix task mends), `task_seq` (the task's
  number in the build; a new run given the task again gets a new one).
- `last_pr`, the last of the run's pull requests handled to its end, and
  `run_fixes`, the fixes in a row of the task it is at.
- `published_pr`, `published_seq`: what the builder said it published,
  written by the MCP server alone; `published_none` (migration 0014), its
  word that the task needed no change.
- `projects.steps_service_id`, the steps agent; "" for a project from
  before.

**Following the run** (`orchestrator/steps_run.go`). The build passes
through the stages after the run once a task: at `run` it watches the run
until it opens a pull request after `last_pr` (the run's `pull_requests`,
oldest new first; `pull_request` where the platform lists none), then
`pull_request`, `merge`, `release` (the app's release of the merge commit)
and `smoke`; there `taskLive` records the task live, tells the customer, and
gives the run its next task in one write, and the build is back at `run`.
Each pull request is tied to its task: while the run goes on, it is the
one the builder said it published for the task the build is at
(`published_seq` is `task_seq`, the number `published_pr`), open and after
`last_pr`; once the run has ended, the run's oldest after `last_pr`. A pull request
the run left open as it was given its next task is not merged as that task's
before the task is built into it. The project reads `changing`
while the run has a task, `live` once it has none.

**Notices.** Each task gone live is its own notice, kept as it happens, once
by its key (`task:<build>:<seq>`), through `taskLiveNotice` in
`orchestrator/notices.go` — the point where "step N went live": "Step 2 of 4,
…, is live: <url>. Now building step 3 of 4: …." ("Now making your change:
…"; "All 4 steps are live: <url>." at the last). A fix being made is the
same work going on and tells nothing. A steps build that fails for good
tells it as any build does ("Step 3 of 4, …, did not go live: …. Your app
stays live with the steps before it: <url>."). Its end tells only what is
queued that no task's notice said.

**Failures and ends.**

- A release that fails **while the run goes on** is its next task, a fix;
  its fixes spent, the build fails for good, its run is stopped, and the
  steps stop there.
- A release that fails **after the run ended** queues a fix build on the
  steps agent, as for any build; so does a run that ended with a fix it had
  not published.
- A run that ends **with steps left** (its time, its budget) ends the build
  as far as it went, and a new steps build goes on from the next step not
  live, in a new run (a change it was making first, as a change build).
- A run that ends with **nothing live** is run once more, then fails.
- A change the build **failed at** is its, as a failed change build holds its
  change: it is not made again, and the steps after it go on.
- A run **stopped** as its build fails for good (`stopRun`) is waited for, up
  to two minutes, to say what it cost, and charged then (`chargeStopped`): it
  had built tasks before it was stopped, some of them live, and nothing else
  follows it once the build has ended.

**Unfinished work is never merged.** Inframan's runtime has a run near one of
its limits (its time, its budget or its turns) publish what its workspace
holds of its task with `partial: true`, and publishes it itself at a hard end
or a stop: Inframan opens it as a GitHub draft titled "[Unfinished] …", and
`get_agent_run` says `partial` and `draft` of it (`inframan.PullRequest.Partial`,
`Draft`, `Unfinished()`). A steps run's limits often fall inside a task (an
hour holds only a few), so `watchRun` never takes an unfinished pull
request for its task's, whether the run ended or the builder told
`rak_next_task` it published it: merging it would put half a task live, and
GitHub refuses a draft, which would fail the build for good. A later publish
that is not partial (the run finishing the same pull request) is taken. A run
that ends with its task unfinished ends as one that published nothing: a new
run builds the task again (`endWithWorkLeft`, or the run once more where
nothing is live yet, or a fix build), and the build's events say which pull
request holds the unfinished work. It is left open.

**Credits.** A run is started only while its owner has what their plan's
builders need (`creditsToRun`), and each run is charged once, as it ends: one
line for a steps run, "Building steps 2 to 4", the steps it put live. Inframan
says what a run cost only as it ends, so the owner's balance says nothing of a
steps run's tasks while it goes on; a run is given its next task (a step, a
change, or a fix of a release that failed) only while the balance covers
another, its tasks and fixes so far counted at what a run needs to start
(`Plan.MinToBuild`: 10 credits on the full builders, more than a Sonnet step
usually costs; 2 on the Haiku builders): `creditsForNextTask`. Short of it, the run is given no task
(the event says "Step 4 of 5, …, waits for credits: …"), ends with its
summary and is charged, and the next build (a steps build, a change build or a
fix build) waits for the credits as any later build does (`waitForCredits`),
then goes on in a run of its own.

**CHANGES.md.** A change the run makes as one of its tasks has no change build
of its own, so nothing writes it to CHANGES.md as it goes live; the next
change build lists it with the rest, in the order they were asked for
(`changesSoFar` reads the project's done changes too).

**Which agent.** `work.agentService`: the first builder for the first build
and a fix of step 1; the steps agent for everything else; a project from
before has one builder for everything.

## A change's steps after its first, in one run

Until 2026-11-30 each step of a change plan (docs/plans/change-plans.md) was
a change build and a run of its own on the steps agent: a 4-step change on
Sidhpura's app made run "Change step 1: …", then a new run for step 2, each
reading the code map and the same files again (about $0.05 to $0.10 a run on
the Sonnet steps agent).

**When.** Under the switch's conditions (on, the project has a steps agent,
not on the light builders, a platform that lists a run's pull requests:
`stepsInOneRun`), a plan's steps after its first are one build of kind
`steps` with the change's `change_id`: a change's steps run
(`store.Build.ChangeRun`). `planStep` queues it as the plan's step before
goes live (a change build's end, its fix build's, a resumed step's), in the
same write; otherwise each step is a change build of its own, as before. A
project on the light builders builds each step of a change in a run of its
own, for the budget reason above (a light run is held to about one step's
work).

**Why the first step is its own run.** Decided from the code. A plan's first
build is the store's to make: `QueueChangeBuild` as the customer accepts the
plan, `ResumeChange` as they resume it, `FinishBuildAndQueue` as a build ends
with it waiting, each a change build of the plan's step, and the store cannot
know whether the steps are built in one run (the switch, the owner's plan and
the platform, which the orchestrator reads from runs). A build's kind never
changes once made (`UpdateBuild` writes no kind, and refuses a task on any
build but a steps build), so the orchestrator cannot turn that build into a
run of several steps. That build also writes the plan to CHANGES.md before
its run. So step 1 is a run of its own, as a new project's step 1 is, and
steps 2 on are one run: a 4-step change is two runs where it was four.

**The build.** `change_id` the plan; `change_step` the plan's step its task
is at (`UpdateBuild` writes it for a change's steps run alone, every other
build keeping the step it was made with), and once it has no task the last
step it put live; `task` `change` (`task_change_id` the plan) or `fix`;
`spec_id`, `step`, `first_step` and `live_through` empty, as it builds no step
of the spec, so nothing that counts the spec's steps (`LiveSteps`,
`nextBuild`, the web's progress) reads it as one. `ChangeRunLive` (the last
step of the plan it put live, with those before its first) and
`ChangeRunFirst` (that less `tasks_live`, plus one) are read from them;
`ChangeProgress` counts the plan's steps through `ChangeRunLive` live,
whatever the run's end, and the step it is at building while it has a task
(waiting for credits or failed, as a change build's step reads). No
migration: every column is there (`change_step` since 0023), and the rows of
before read as they did.

**The run.** Its input: "This run builds steps 2 to 4 of a change the owner
asked for, "Seller portal", one task at a time, …", then its first step in
the words `rak_next_task` gives every later one (`buildtask.ChangeRunStep`):
the plan, each step marked built and live, this step, or later; this step's
description; build only it, the later steps the run's next tasks; reuse what
the app has (`ReuseLine`, which a change build's step is told too: "Where the
app already has a page or feature this step names (a route, a component),
reuse it as it is: route to it or import it, and never write it again."); its
pull request titled "Change step N: …", then call rak_next_task with it. A
step goes live through the stages a spec step's does (`planTaskLive`), and
is told as a change build's step is ("Seller portal: step 2 of 4, …, is
live: <url>. Now building step 3 of 4: …"; "Seller portal is done: all 4
steps are live: <url>." at the last, which marks the change done).
CHANGES.md is written again before the run moves on (every step's build
wrote it before its run; an amendment since is listed, and the same file is
no commit). The run is given the plan's next step only while the credits
cover it (`creditsForNextTask`); a step the builder says needs no change is
counted live (`planTaskUnchanged`). After the plan's last step it is given
none and ends: what comes after the change (another change, the spec's next
step) is a build of its own, as after a change build, so a change accepted
meanwhile is written to CHANGES.md by its own build.

**Failures and ends**, as a spec's steps run: a release that fails while the
run goes on is its next task, a fix (`buildtask.ChangeStepFix`, "Fix: …"),
and its fixes spent the build fails for good, the plan failed at that step
(resumable, as a change build's step is) and the run stopped; a release that
fails after the run ended, or a run that ends before its fix, queues a fix
build of the step on the steps agent, and the steps after it go on as it
goes live; a run that ends with a step left (its time, its budget, its step
left unfinished as a draft, never merged) with a step live is followed by a
new change's steps run from that step (`endWithWorkLeft` through
`planNext`), and with none live is run once more, then fails. Short of
credits for its next step it ends and is charged, and that step's build (a
new change's steps run) waits for them.

**Try again from step N.** A first build that stopped part-way (a step live,
a later step of the spec failed for good, nothing queued) is tried again from
its first step not live (`store.FirstBuildResume`): by its owner's **Try
again from step N** on the project page (`POST /api/projects/{id}/build/resume`),
or by RAK's support from the admin project page on the owner's behalf
(`POST /api/admin/projects/{id}/build/resume`, audited), the owner's plan and
credits checked as for any build. The queued build is the stopped one's
kind (a steps build, or a step build) and runs as any step's. The project's
read, `rak_get_project` and `rak_get_build_status` carry
`first_build_resume` only where the button is there, and the failure notice
says so; the planners tell of the button only then, else that RAK's team
will restart the build.

**Amendments** are taken while a change's steps run builds: the run reads the
plan as each of its steps begins, so the step it is at stays and the steps
it moves on to are the amendment's (`ChangeProgress` counts the run building
them, though it was made before the amendment). Only a spec's steps run
holding a change of one step refuses one (`heldByARun`).

**Built as queued.** A step queued as a change build of its own before this
release (or with the switch off) is built as it was queued; as it goes live,
the steps after it are one run, from the step after the last live: no step
is built twice, or lost.

## The switch, and the platform

`RAK_STEPS_IN_ONE_RUN` (the api's environment; off unless `true`; **on** in
RAK's `inframan.yaml` since 2026-11-29):

- **Off**: every later step is a build of kind `step`, its own run on the
  steps agent, with medium effort and the design notes, asked its one task in
  the run's input; its `rak_next_task` answers that task, then `done`.
- **On**: the steps after the first are one `steps` build, where the
  platform lets a run publish several pull requests and the project is on the
  **full or Haiku builders** (Pro; Showcase, `haiku-builders.md`), whose steps
  agent has $20 a run. A project on the light builders (Free, Go Live) builds
  each later step in a run of its own, as with the switch off: a light run is held to $0.60 (the template's light shape), about one
  step's work (a light step's run costs about $0.45), so one run of several
  steps would reach its budget partway through its second, and that step
  would be built again from the start (`stepsInOneRun`). A plan that cannot be
  read is planned a run a step too. On the same terms a change plan's steps
  after its first are one change's steps run (above).

**Detection.** A platform that does lists a run's pull requests: its
`get_agent_run` answer has `pull_requests` (`[]` for none) beside
`pull_request`; one from before has no such key (`inframan.Run.SeveralPRs`).
The orchestrator reads it of the build that ends as the next is planned
(any run this process has read that listed them counts), and plans a `steps`
build only where it says so. With the switch on and a platform from before,
each later step is its own run, as with the switch off.

It was turned on by setting `RAK_STEPS_IN_ONE_RUN: "true"` in the env of the
`api` service in RAK's `inframan.yaml` and merging it: the push releases RAK.
It reaches the next build of a later step planned once the new api runs; a
project whose next step is queued already builds it as it was queued. To turn
it off, set it back to `"false"`: a steps build running goes on to its end,
and the next later step planned is a run of its own.

**Not yet.**

- A run that ends with its task unfinished leaves its draft open, and the next
  run builds the task from main. Inframan's `run_agent` takes `resume_from`
  (the next run clones the draft's branch and finishes it), which would keep
  that work; RAK does not pass it yet, nor close the draft.
- A change of one step made as a task of a spec's steps run is in
  CHANGES.md only once a change build writes it, not as it goes live. (A
  change plan's steps run writes its plan, as its steps' builds did.)
- A steps build holds one of the api's build slots (`Config.Builds`, 4 a
  process, one api replica) for its whole run, an hour or more, where a step
  build gave its slot back between steps: the same work, but other projects'
  builds wait longer for a slot while several steps runs go on.
- The credits a steps run's tasks are counted at are an estimate: a balance
  that covers fewer tasks than counted ends a run early (the next run is
  started on the real balance), and one run's real cost can still take a
  balance below zero by at most its budget, as any run's can.

## Projects made before

A project made before (one application holding `builder`, or a builder's
application holding `builder` alone) has no steps agent
(`steps_service_id` ""). It is built exactly as before, a fresh run of its
one builder each step, whatever the switch; a build of it running as RAK is
released goes on as it was. Its builder declares no MCP server, and its
step and fix builds' tasks are what they were.

## What RAK says of it

`get_project` and `get_build_status` (MCP) say a steps build's step as the
task its run is at and how many are live ("step 3 of 4: Book a cut (one run
builds steps 2 to 4, and steps 1 to 2 are live)", "a change the customer
accepted, before …", "fixing the release of …"), with `live_steps`; a
change's steps run as its plan's step ("step 2 of 3 of the change Seller
portal: List your products (one run builds its steps from step 2)"), with its
plan's progress in `change`. The web names a change's steps run as a change
build of the step it is at ("Seller portal: step 2 of 3", `isChangeRun`), and
counts none of the spec's steps from it. The web
API returns the build's fields; the web's progress names the step, change or
fix the run is at, says how many steps are live, and shows each step live as
the run puts it live.
