# Change plans: a change is a plan of steps, built like the first build

## Why

Today a change to a live app is one build: one run, one pull request, one
release. A big ask (adapting an attached app or a zip, a portal, several
journeys) is cut by the planner to "the most useful part, the rest come
next", and nothing builds the rest: the customer has to ask again, part by
part. The first build does not work so: its plan has steps, and RAK builds
them one after another through the loop (build, test, pull request, release,
live check, next step) until the plan is done.

## What

1. **A change is a plan of 1 to 6 steps.** The planner proposes a change as
   a title, an overview and numbered steps, each a slice of the app that
   can be released on its own, written for the builder as a change's
   description is now. A small ask is a plan of one step. An ask bigger than
   six steps is two plans: the second proposed once the first is done.
2. **One acceptance builds the whole plan.** The change card shows the
   title, the overview and each step, and what the plan is likely to cost in
   credits. The customer presses once.
3. **Each step goes through the first build's loop.** A step is a build of
   kind `change` with its `change_step` (1-based): run, pull request, merge,
   release, live check. When it is done, the next step's build is queued, as
   the first build queues its next step. The app stays live throughout, and
   the customer is told as each step goes live, and when the plan is done.
   Where the steps after the first are built in one run (builder-loop.md),
   the steps after a plan's first are one run too (a change's steps run),
   each still its own pull request, released and told live in turn.
4. **Credits are the only limit, on every plan.** A change plan's steps are
   built as far as the account's credits pay, on Free, Go Live and Pro alike.
   A plan's `MaxSteps` governs only the first build's spec. A step that
   cannot start for credits waits ("waiting for credits", as a build does
   now) and starts once credits come (the next period, a top-up, a higher
   plan).
5. **A step that fails is fixed once, then pauses.** A failed release goes
   back to the builder once (the fix build, as now). A step that still fails
   stops the plan there: the change is `failed`, its step says why, the
   steps after it wait, and the customer can try again from that step
   (`POST /api/projects/:id/changes/:cid/resume`), or ask the planner to
   change the steps left.
6. **The steps left can be changed.** While a plan is in progress the
   planner may propose new steps for what is not built yet (`amends`: the
   plan's id). Accepted, the amendment replaces the steps not started; the
   step being built and those built stay.
7. **One plan at a time.** A change asked while a plan is in progress
   waits until it is done (or is an amendment of it).
8. **What is built is shown.** The project's plan view shows the first
   build's steps, then each change plan with its steps, each step's state
   (pending, building, waiting for credits, live, failed) and when it went
   live, newest plan first.

## Store (migration 0023)

- `changes.title text NOT NULL DEFAULT ''`.
- `changes.steps jsonb NOT NULL DEFAULT '[]'`: `[{title, description}]`, 1 to
  6. A change kept before has none, and is read as one step whose title is
  "" and description is the change's description.
- `changes.amends uuid NULL REFERENCES changes(id)`: the plan whose steps
  not yet started this change replaces.
- `changes.status` gains `failed` (a step failed past its fix; the plan
  waits for a resume or an amendment).
- `builds.change_step int NOT NULL DEFAULT 0`: the change step a `change`
  build (and its `fix`) builds, and the step a change's steps run (a `steps`
  build with a `change_id`, builder-loop.md) is at; 0 for every other build
  and for a change build made before plans (read as step 1).

`store.ChangeRequest` gains `Title`, `Steps []ChangeStep`, `Amends`, and,
read with it, `Progress []ChangeStepState` (one per step: `state`, `live_at`,
`pr_url`, `error`). `store.Build` gains `ChangeStep int`.

Limits: title at most 80 characters, each step's title 80 and description
2,000, the overview 4,000, at most 6 steps.

## Planner (MCP)

`rak_propose_change`: `title`, `description` (the overview), `steps`
(`[{title, description}]`, 1 to 6), `amends` (optional). The old shape,
`description` alone, is one step. `get_project`'s `project_now` and
`rak_get_build_status` give each change plan with its steps and states, so
the planner can say what is built and what is left.

The planner's instructions (AGENT.md, AGENT-lite.md): every change is a
plan; an attached app's or zip's missing journeys are all proposed as one
plan of up to six steps, most useful first, each step releasable on its own;
past six, the rest as the next plan once this one is done; a small ask is
one step; while a plan is in progress, wait for it, or amend the steps left.

## API

- The change JSON (`change` on the project, the relay's `change` event, the
  accept answer): `{id, title, description, steps: [{title, description}],
  status, amends, created_at, progress: [{state, live_at, pr_url, error}],
  step_now, estimate: {credits_low, credits_high}}`. `state` is one of
  `pending`, `building`, `waiting_credits`, `live`, `failed`.
- `GET /api/projects/:id/changes`: the project's change plans, newest
  first, with their progress (the plan view's history).
- `POST /api/projects/:id/changes/:cid/resume`: a failed plan builds its
  failed step again (refused while another build runs).

## Web

- The change card shows the title, the overview and the numbered steps, the
  estimate, and one button. An amendment says it replaces the steps left.
- While a plan builds, the build view and the chat name the plan and the
  step ("Seller portal: step 2 of 4"), and each step's going live is a
  notice; the plan's end is a notice.
- A failed plan offers "Try again from step k".
- The plan view lists the first build's steps, then each change plan, its
  steps and their states, with when each went live.
