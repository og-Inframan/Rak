# RAK's design flow and stepped builds

The customer of 2026-11-25 asked for four things on top of RAK's first cut:

1. The planner asks its questions as **options to pick from**, like a person
   at a counter would ("Who comes to the app? ▢ People in town ▢ Shopkeepers
   ▢ Both"), and asks properly about how the app should look and work.
2. Before anything is built the customer picks **one of three colour
   palettes** (swatches only, no UI), then **one of three UI/UX designs** in
   that palette. Choosing the design starts the build.
3. The builder (and the planner's designs) always follow **Impeccable**
   (pbakaus/impeccable, Apache-2.0) for UX and Anthropic's **frontend-design**
   skill for UI.
4. The app is built **in small steps**, and the customer gets **the first
   live version fast**: "your app, live in about ten minutes".

This document is the contract three tracks build against at once:
**A** (api: store, migration, MCP server, web API), **B** (api: orchestrator,
template, scaffold, skills), **C** (web). The planner's instructions and
`inframan.yaml` are integration's.

## The flow, as the customer sees it

1. **Questions.** The planner writes a line or two, then calls
   `rak_ask_questions`: 1–4 questions, each with 2–6 options, single or
   multiple choice, optionally "something else" as free text. The chat shows
   them as chips. The customer taps and presses **Send** (or types freely,
   as today). Two or three rounds, one of them about the look: the mood,
   what the first screen must do, phone or computer first, the words.
2. **The plan.** The planner calls `rak_propose_spec` with the spec as
   today, and **steps**: 2–6 of them, step 1 being the smallest version
   worth putting live (the main page or two, with the sample content), each
   later step a slice the customer can see (a form, the admin page, …). The
   plan card shows the steps. There is no Build it button on it any more.
3. **Palettes.** In the same turn the planner calls `rak_propose_palettes`
   with exactly three palettes: a name, a mood line, six colours and two
   fonts. The chat shows three swatch cards. The customer taps one.
4. **Getting ready.** The moment a palette is chosen, RAK starts the build's
   first stages in the background (repository, Inframan app, database, the
   builder and a starter app), so they are done by the time a design is
   chosen. The customer sees one quiet line: "Getting your app's home
   ready…".
5. **Designs.** The palette choice is sent to the planner as the
   customer's message, and the planner calls `rak_propose_design` three
   times, one design a call: a name, the idea in a sentence ("Search first:
   one big box that finds any shop or item"), and the home screen as one
   self-contained HTML page at phone width, in the chosen palette. Each card
   appears as it arrives: a phone-sized preview, tap to see it larger.
6. **Build with this design.** Tapping it accepts the spec with the design
   and the palette, and the build goes on from where the background work
   got to: RAK commits the spec, the design and the plan, the builder builds
   **step 1**, RAK merges and Inframan releases it, and the app is live.
7. **More steps.** Each later step is a build of its own: the builder's
   pull request, the merge, the release, the smoke test. The app stays live
   throughout; the page shows "Step 2 of 4: List your shop".
8. **Changes.** A change the customer accepts while a step is building waits
   and runs next, before the remaining steps.

At any point before Build with this design the customer can keep chatting;
a new spec supersedes the old, a new palette choice supersedes the designs
shown before it.

## Store (track A implements, B and C read)

`api/internal/store/store.go` holds the types and the interface; the new
ones are there, commented. In short:

- **Messages carry cards.** `Message.Kind` (`text`, the default; `questions`,
  `palettes`, `design` — the planner's cards; `answers`, `choice` — the
  customer's replies to them) and `Message.Data` (the card's JSON:
  `QuestionsCard`, `PalettesCard`, `DesignCard` (its HTML left out of every
  list read: `Data.HTML` is "" and `HasHTML` true), `AnswersCard`,
  `ChoiceCard`). A card's message has role `assistant`, a reply's `user`; its
  `Text` is the words the planner is sent and a transcript shows (a
  reply's) or a one-line summary (a card's).
- **Specs carry steps and the choices.** `Spec.Steps` (2–6), `Spec.Palette`
  (set when one is chosen; nil before), `Spec.Design` (set at Build: the
  chosen design, its HTML included).
- **Builds carry a step and can wait.** `Build.Step` (1-based; 0 for a build
  of a change), `BuildStep` kind (a step after the first), `BuildCancelled`
  status, `StageGo` between `builder` and `run`, and `Build.NotBefore` (a
  queued build is not claimed before it).
- **New methods:** `ProposeSpec` takes steps; `AddCard`; `MessageByID`;
  `DesignHTML`; `ChooseSpecPalette`; `PrewarmBuild`; `QueueDesignBuild`;
  `NextAcceptedChange`; `ProjectBuildDone` as below. `ClaimBuild` skips a
  build whose `NotBefore` is ahead; `UpdateBuild` writes `NotBefore` and lets
  the holder hand a build back as `queued`.
- **Migration `0002_design_flow.sql`**: `messages.kind`, `messages.data`
  (jsonb), `specs.steps`, `specs.palette`, `specs.design` (jsonb),
  `builds.step`, `builds.not_before`, the `cancelled` status and the `step`
  kind in their checks, `go` in the stage check. Every column has a default,
  so rows from before read as text messages, specs with no steps (one step:
  "Build everything SPEC.md describes"), builds of step 1 (`initial`) or 0.

## MCP tools (track A)

The planner's tools are `rak_<name>`. All refuse with a sentence the
planner can act on; none builds anything.

| Tool | Arguments | Rules |
|---|---|---|
| `get_project` | — | As today, plus the spec's steps, the chosen palette's name, and the build's step ("step 2 of 4"). |
| `get_build_status` | — | As today, plus step. |
| `ask_questions` | `intro` (≤ 300, optional), `questions`: 1–4 of `{id` (a-z0-9_, ≤ 32, unique), `text` (≤ 200), `multiple` (bool), `options`: 2–6 of `{label` (≤ 60), `hint` (≤ 120, optional)`}`, `other` (bool: a free-text "Something else")`}` | Any status but `building`. Stored as a `questions` card. Answer: "The questions are shown to the customer as options to tap. End your turn now; their answer comes as their next message." |
| `propose_spec` | `title`, `summary`, `markdown` (as today), `steps`: 2–6 of `{title` (≤ 80), `description` (≤ 600)`}` | As today. Answer: "…Now call propose_palettes with three palettes." |
| `propose_palettes` | `palettes`: exactly 3 of `{name` (≤ 40), `mood` (≤ 160), `colors {background, surface, text, muted, primary, accent}` (each `#rrggbb`), `fonts {heading, body}` (each a Google Fonts family name, ≤ 40)`}` | Needs a proposed spec. Refuses a palette whose text on background, or text on surface, is below 4.5:1 contrast, or white or text on primary below 3:1, naming which. Stored as a `palettes` card. Answer tells it to end its turn. |
| `propose_design` | `name` (≤ 40), `idea` (≤ 300), `html` (≤ 30,000) | Needs a proposed spec with a chosen palette; at most 3 designs after the latest palette choice (a fourth is refused). The HTML must be one document (`<!doctype html>` … `</html>`), no `<script>`, no `on…=` handlers, no `javascript:` URLs, no `<iframe>`, `<object>`, `<embed>`, `<form action=…>` off-page; external URLs only `https://fonts.googleapis.com` / `https://fonts.gstatic.com` (stylesheet/fonts) and `https://images.unsplash.com` (photos). Stored as a `design` card with the palette it was made in. Answer says how many of the three are shown. |
| `propose_change` | as today | As today, and also while a step build runs (the change waits and runs next). |

## Web API (track A implements, C calls)

- **`GET /api/projects/:id/messages`** returns cards with `kind` and `data`
  (design HTML left out).
- **`POST /api/projects/:id/messages`** takes exactly one of:
  - `{"text": "…"}` as today;
  - `{"answers": {"message_id": 12, "answers": [{"question_id": "who", "choices": ["Both"], "other": ""}]}}` —
    the answers to a `questions` card, validated against it (a choice is one
    of its options' labels; `other` only where the question allows it;
    every question answered or skipped — a skipped one is sent as "No
    preference"). RAK writes the message text ("**Who uses the app?** Both")
    and keeps an `answers` reply;
  - `{"choose": {"message_id": 14, "index": 1}}` — a palette of a
    `palettes` card that belongs to the project's newest proposed spec (409
    `not_current` otherwise). RAK sets the spec's palette, starts the
    background build (`PrewarmBuild`; one already queued or running is
    kept), keeps a `choice` reply whose text gives the planner the palette
    in full and asks for three designs in it, and relays it.

  All three answer as server-sent events, as today, with one new event,
  **`card`** `{"message": Message}`, sent as each card the planner makes is
  kept (designs without their HTML: the web fetches it). A palette choice
  also sends **`build`** `{"build": Build}` when the background build is
  started.
- **`GET /api/projects/:id/designs/:messageId`** is the design's HTML, for an
  iframe: `Content-Type: text/html`, `Content-Security-Policy: sandbox;
  default-src 'none'; style-src 'unsafe-inline' https://fonts.googleapis.com;
  font-src https://fonts.gstatic.com; img-src data: https://images.unsplash.com;
  frame-ancestors 'self'`, `X-Frame-Options: SAMEORIGIN`, `Cache-Control:
  private, max-age=3600`. 404 for another project's.
- **`POST /api/projects/:id/build`** takes `{"spec_id": "…", "design_id": 15}`
  (a `design` card made in the spec's chosen palette, after its latest
  palette choice). It accepts the spec with the design (`QueueDesignBuild`):
  the background build, if there is one, is given the spec and goes on past
  `go`; with none (it failed, or the customer never chose a palette before),
  a new build is queued and finds what earlier ones made. 409 `no_design`
  for a spec with no design given; the old body `{spec_id}` alone is
  refused that way.
- **`POST /api/projects/:id/changes/:changeId/accept`** while a build runs:
  accepted, no build made (`202 {"change": …, "waits_for": Build}`); the
  orchestrator runs it next.
- `GET /api/projects/:id` gives `spec` with `steps`, `palette`, `design`
  (its HTML left out), and the build's `step`; the background build is
  `build` like any other, with `spec_id` "" until Build.

## Orchestrator (track B)

Stages, in order: `repo` → `app` → `builder` → **`go`** → `run` →
`pull_request` → `merge` → `release` → `smoke` → `done`.

- **A project is named from its plan.** It is made with the customer's
  first words as its name ("a website for a jewellery store"), and its slug
  names everything made for it: the repository, the applications, the RAK
  Kit key in the template and the address (`web-<slug>…`). So `repo`, while
  the project has no repository, first renames it from its plan's title
  (`RenameProjectSlug`): the build's spec, or the background build's newest
  proposed spec; the name becomes the title, the slug the title's
  `SlugBase` and a random suffix, as at creation. With no spec, or a title
  it is named already, nothing changes; once the repository exists the
  store refuses a rename, so a retry or an older project keeps its name.
- **The background build** is an `initial` build with `SpecID` "". `repo`
  makes the repository from the template **with the starter app** (below)
  and no SPEC.md; `app` makes the project's **two** Inframan applications
  from the two sections of its `inframan.yaml`: the app (`<slug>`: api, web,
  `<slug>-db`; `Project.AppID`) first, then the builder alone
  (`<slug>-builder`; `Project.BuilderAppID`), each with RAK's pipeline and
  GitHub App. `builder` waits for the builder's own application's first
  release alone, which builds nothing and is out in about a minute; the
  app's first release (the database installed, the starter's images built,
  5–6 minutes on Prod) runs meanwhile and nothing waits for it before `run`.
  The builder writes code while it runs; `release` waits for the app's
  release of the merge (Inframan queues it behind the starter's), and
  `smoke` asks the app's web service. A project made before has one
  application holding both (`BuilderAppID` ""): `app` takes the builder from
  it, and the build goes as it always did.
- **`go`** waits for the customer: while the build's `SpecID` is "" it
  hands the build back (`queued`, `NotBefore` now + 5 s) without holding a
  worker, and cancels it after 24 hours (`cancelled`, an event saying so;
  the project stays as it is). Once there is a spec, it commits in one
  commit with `[skip ci]` in its message (so the commit releases nothing):
  `SPEC.md` (the spec's Markdown, then `## Kind`, a landing page or a web
  app, then `## Steps`, numbered), `DESIGN.md` (the palette as tokens, the
  fonts, the design's name and idea, the Impeccable surface mode, Persuade
  for a landing page and Operate for a web app, the skills it is designed
  with, landing-page-design or Impeccable, and "the home screen follows
  design/home.html"),
  `PRODUCT.md` (Impeccable's product brief, from the spec's Overview and
  Users), `design/home.html` (the chosen design's HTML) and
  `frontend/src/theme.css` (the palette and fonts as CSS custom properties).
  An initial build queued straight at Build (no background build) runs
  `repo` → `app` → `builder` → `go` in one go.
- **`run`** starts the builder with the step: "Build step 1 of 4: Browse
  shops. <description>. Later steps are for later runs: don't build them
  now, but don't make them harder." A change's input is the change, a fix's
  the failure (as today, and the step it was).
- **After a build succeeds** (`done`), the next work is queued in the same
  transaction that finishes it (`FinishBuildAndQueue`): the oldest accepted
  change not done (`NextAcceptedChange`), else the next step (kind `step`,
  `Step` n+1), else nothing. Project status: `building` until step 1 is
  live, `changing` while a later build runs, `live` between.
- **A failed release** sends a fix as today; a fix carries its build's step.
  A step that fails for good stops the steps: the app stays live with the
  steps before it, and the project's error says which step did not make it.
- `smoke` runs after every build that released.

## Template, starter app and skills (track B)

`api/internal/template/files/` (embedded with `//go:embed all:files`, so
dot-files and `.rak/` are in it) is what a repository starts with:

- `inframan.yaml`: two applications under `applications:` — the app
  (`<app>`: `api`, `web` and `<app>-db`, declared as the builder's prompt
  describes them, so its first release puts the starter app and the database
  up) and the builder alone (`<app>-builder`, namespace of its own), which
  the builder never changes. A push releases each only where its section, or
  a file its services build from, changed: a merge of the builder's releases
  the app and leaves the builder as it is. Images: `node:22-alpine` to build,
  `nginxinc/nginx-unprivileged:1.30.6-alpine` (pinned by digest) with `apk
  upgrade` from Alpine's index and `USER 101` to serve, `golang:1.26.11-alpine`
  to build the api, distroless to run it — RAK's own images' pattern.
- `frontend/`: a Vite + React app that builds and runs as it is: routing,
  an API helper, a layout, loading/empty/error states, `theme.css` with a
  neutral palette (replaced at `go`), `package-lock.json`, the nginx template
  and Dockerfile. Its home page says the app is being built.
- `backend/`: Go 1.26, `net/http` and pgx: `/api/health`, the database pool,
  idempotent migrations at start, an admin-PIN middleware (constant-time,
  429 after 10 wrong in 15 minutes), JSON helpers, `go.sum`, the Dockerfile.
- `.rak/skills/impeccable/`: Impeccable 4.11.0's skill as rendered for an
  agent with no skill system of its own (SKILL.md, the references a web app
  uses, its launcher and engine checksums, LICENSE, NOTICE), its
  `{{scripts_path}}` pointing at `.rak/skills/impeccable/scripts`.
- `.rak/skills/frontend-design/`: Anthropic's frontend-design skill
  (SKILL.md, LICENSE.txt).
- The builder's prompt: the stack is already there, change it rather than
  start over; read `.rak/skills/frontend-design/SKILL.md` and Impeccable's
  SKILL.md, `reference/craft-floor.md` before any UI edit, and DESIGN.md,
  PRODUCT.md and `design/home.html` before the first; run Impeccable's
  detector (`.rak/skills/impeccable/scripts/impeccable detect frontend/src`)
  after the UI changes and fix what it finds; build only the step named.
  Its egress adds `github.com` and the release-asset hosts the Impeccable
  engine downloads from.

The planner reads the same skills as knowledge (integration: `tools: [read,
grep, glob]`, `knowledge: api/internal/template/files/.rak/skills`).

## Web (track C)

- **Question cards**: each question with its options as chips (single:
  radio-like; multiple: toggles), "Something else" opening a text field,
  one **Send answers** for the card. Only the newest card with no reply
  after it can be answered; an answered one shows what was picked.
- **Palette cards**: three swatch cards (the six colours as a strip and a
  large background-and-primary sample, the fonts named — no UI); tap to
  choose, which posts `choose` and streams the answer. The chosen one stays
  marked; one chosen earlier is shown as earlier.
- **Design cards**: each a phone-frame iframe (`sandbox`, `src` the design
  endpoint, lazy) with its name and idea, **View larger** (a dialog, phone
  and desktop widths) and **Build with this design**, which posts `build`.
  Designs from before the latest palette choice are shown as earlier and
  not buildable.
- In a planner turn (everything after one customer message, before the
  next) the planner's words come first and its cards under them, live and
  on reload alike.
- **The plan card** shows the steps; its Build it button goes.
- **Build progress** names the step ("Step 1 of 4: Browse shops"), and the
  background build before Build is one line ("Getting your app's home
  ready…"), not the progress card. The live card says which steps are live
  and which is building. Its timeline is Setting up your project, Getting the
  builder ready (`app`, `builder`), Writing your app (`go`, `run`), Checking
  it, Putting it live (`release`: the only wait for the app's hosting) and
  Testing it live; no "Setting up hosting" before the code is written.
- nginx: the design endpoint is framed by RAK's own page, so `/api/` sends
  `X-Frame-Options: SAMEORIGIN` and the page's CSP gets `frame-src 'self'`.

## Notices

The customer is told in the chat, by RAK itself, when their build moves on,
without asking the planner. A **notice** is a message of kind `notice`
(role `assistant`, `Data` a `NoticeCard`: the event, the build and its
kind, the step and how many, its title, the live URL, what comes next, and
the sentence, which is the message's `Text`). The orchestrator writes one as
a build ends, in the transaction that ends it and queues the next
(`FinishBuildAndNotify`), kept once by the build's key (`end:<build>`, the
unique `messages.notice_key` of migration 0004), so a stage tried again or a
crash tells it once:

- step N of M live: "Step 1 of 4, See our work and book a cut, is live:
  <url>." and, where the same transaction queued the next step or a change
  that waited, "Now building step 2 of 4: Full gallery of our work." or "Now
  making your change: …";
- the last step: "All 4 steps are live: <url>." (an app built in one: "Your
  app is live: <url>.");
- a change: "Your change is live: <url>.", with what comes next as above
  ("your next change" after a change);
- a build that failed for good: what went wrong in plain words (the
  project's error up to its detail), and where the app is: "Step 2 of 4, …,
  did not go live: …. Your app stays live with the steps before it: <url>.",
  "Your change did not go live: …. Your app stays live as it was: <url>.",
  or, for the first build, "Your app did not go live: …. Nothing is live
  yet; tell the planner, and it can help you try again."

A fix that is queued is the same work going on, and the background build
says nothing. `GET /api/projects/:id/messages?after=<id>&kind=notice` gives
the notices after a message; the web reads them every 10 s while a build
runs and as one ends, and shows each once, in time order, as a status line
with **Open your app**. A conversation started again is seeded with them as
"RAK told the customer: …", never as the customer's words.

## Pro previews

On Free the design step shows one design. Once a Free project's first
version is live, RAK offers its customer a look at what Pro would make of
it: two designs of the app's home screen by the Pro planner (the designer,
on Opus, since 2026-11-27: `opus-for-designs.md`), in the palette and spec
it was built with, shown **locked** in "What Go Pro builds next".
They are made only when the customer asks. The design step itself is as it
was.

- **The trigger: the customer asks.** "What Go Pro builds next" shows **See
  what Pro would design for your app** where `GET
  /api/projects/:id/pro-preview` says `can_make`: the project has no
  preview, its owner is on Free, it is live (`live` or `changing`, with its
  address), it was built from an accepted spec with a palette, and RAK's
  cap has room (`ProPreviewCount`). The tap is `POST
  /api/projects/:id/pro-preview`: the runner (`internal/previews`,
  `Runner.Make`) checks the same again, claims the project's preview and
  makes it in the background, answering it `making`; the web app shows a
  placeholder for each design and reads it again every 6 seconds until it
  is made. A project that has its preview is answered it as it is. One
  that cannot have one is refused 409: `not_on_free`, `not_live`,
  `no_palette` or `pro_previews_full`. Going live makes none: until
  2026-11-26 every Free project's first version going live made one, and
  most were never seen.
- **Once a project, 100 projects in all.** `store.ClaimProPreview` is one
  transaction under one advisory lock: a project with a preview keeps it;
  else, while fewer than `RAK_PRO_PREVIEW_PROJECTS` projects (100) have one,
  one is made (`pro_previews`, migration 0013, a row a project); else none.
  Two customers asking at once never both take the last place. `0` makes
  none and offers none: the kill switch. A preview already made is still
  shown.
- **A conversation of RAK's own.** The runner starts a conversation with the
  designer (`DESIGNER_URL`; the Pro planner, `PLANNER_URL`, where it is
  unset), records it as the preview's
  (`SetProPreviewConversation`) before sending it anything, and sends "RAK
  preview request…" with the palette in full. The MCP server, finding the
  conversation is no customer's (`ProjectOfConversation`), finds it the
  preview's (`ProPreviewOfConversation`): `get_project` answers `preview`
  (how many designs are left, the palette, the ones kept, the design built
  with) and the spec in full; `propose_design` keeps each design as the
  preview's (`AddProPreviewDesign`, `DesignCard.Preview` `pro`), two at
  most; every other tool is refused. Nothing of it is a message of the
  customer's: their planner never counts it, reads it or is seeded with it.
- **One guide, named.** The request names the one design guide to read, by
  its path in the planner's knowledge (`previews.Guide`): Impeccable's
  `reference/craft-floor.md` for a web app, the landing-page-design
  `SKILL.md` for a landing page. It says to read it once, after
  `rak_get_project`, and to glob, grep and list nothing; `planner/AGENT.md`'s
  preview section says the same. The first preview, before this, searched
  its knowledge six times and read two files on the way.
- **15,000 characters a design.** A preview's design is at most 15,000
  characters of HTML (`store.MaxPreviewDesignHTML`), half a customer's
  (`mcpserver.MaxDesignHTML`, 30,000): it is shown, never built from.
  `propose_design` in a preview's conversation refuses a longer one, saying
  how long it was and to make it shorter; the request, `get_project`'s note
  and `AGENT.md` say the limit.
- **Cost.** The conversation's `done` cost is logged and kept on the preview
  (`cost_micros`): RAK's, never the customer's credits. The first, on
  2026-11-26, cost $0.50 in nine requests (`get_project`, six searches and
  two reads of its knowledge, two designs); with the guide named and the
  limit, it is to be `get_project`, one read and two designs.
- **Lost conversations.** One that ends short, or makes nothing for
  `store.PreviewStale` (20 minutes: its process stopped), is asked once more
  for the designs it lacks (`RetryProPreview`, every 5 minutes), while its
  project is on Free; meanwhile it is shown with what it has.
- **Web API.** `GET /api/projects/:id/pro-preview` is `{"preview": null,
  "can_make": …}` or `{"preview": {status, wanted, palette, designs:
  [{index, name, idea, palette, preview: "pro", locked: true, has_html}]},
  "can_make": false}`, and makes nothing; `POST` the same path makes it, as
  above; `GET /api/projects/:id/pro-preview/designs/:n` is a design's page,
  served as a design card's is. `POST /api/projects/:id/build` refuses a
  design card marked `preview` (403 `pro_preview`): a preview is never
  built with.
- **Web.** "What Go Pro builds next" shows the preview's designs whole, in a
  phone frame that takes no pointer and no focus, each with a Pro badge and
  **Unlock with Pro** (to `/account`, where plans are bought), and **View
  larger** (the design at full height, still taking nothing); while they are
  made, two placeholders. A project with no preview shows the button where
  one can be made, and otherwise the card as it was; a refusal is said in
  place of the button.

## Redesign

A live app's customer can ask for a new look ("make it look more premium",
"like this app"), and choose it as they chose the first: references, three
palettes or the one they have, the designs, then a change that builds the
one they pick. The planner sees the app as it is first.

- **Store.** `redesigns` (migration 0052, `store/redesigns.go`): a row a
  redesign, with the palette and the design card chosen in it and the
  change that builds it. Its status is read from those and the change's:
  `open`, `picked`, `proposed`, `building` (the change accepted), `done`,
  `failed`, or `dropped` (a newer one started before it was built). A
  project has one open at most: `StartRedesign` drops the one being chosen
  in. `LookOf` is the look an app has now: its newest redesign done, else
  the palette and design its spec was built with.
- **MCP tools.** `start_redesign` (live or changing apps; `keep_palette`
  keeps the app's palette and skips the palettes; refused while a redesign
  is being built) starts one and answers
  its `redesign_id`, the app's screens and a note: look at the screens the
  request is about, ask once for references, then palettes or designs.
  `view_screen` lists the screens of the walkthrough RAK keeps of each
  release, and with `screen_id` answers one's picture, so the planner sees a
  screen before it answers about its look. On a live app `propose_palettes`
  and `propose_design` make the open redesign's cards (refused where none
  is open), as many designs as the plan shows. `propose_change` with
  `redesign_id` (its design chosen) builds it, and links the change.
- **Web API.** `GET /api/projects/:id/design` is the Design section: the
  look now, the open redesign, the past ones with their designs, and
  `can_redesign`. A palette chosen on a live app is the open redesign's;
  `POST /api/projects/:id/redesign/design` with `design_id` picks one of the
  designs made in its palette since it started, and the web app then asks
  the planner, in the customer's words, for the change that builds it.
- **Orchestrator.** A change that builds a redesign commits, with its first
  step's CHANGES.md, the chosen design as the first build commits its own:
  `DESIGN.md`, `frontend/src/theme.css` and `design/home.html`
  (`orchestrator/redesign.go`). The builder gives the app its look from
  them; the customer accepts the change as any other.
- **Web.** The project has a **Design** section: the palette and design
  the app has now, its screens, the redesigns before, and **Redesign**,
  which opens the chat with "I'd like a new look for my app." for the
  customer to finish, with pictures if they like. The chat shows the
  redesign's palettes and designs as the first build's, its **Build with
  this design** picking the design.
- **Planners.** `planner/AGENT.md` ("A new look") and `AGENT-lite.md` say
  when to start a redesign, and to look at a screen before answering about
  how it looks.

## What is measured before the pitch is made

Each stage's start and end is already a build event. Once the flow is
live, ten builds' times from Build with this design to the smoke test
passing, the median and the slowest, decide what the marketing says.
