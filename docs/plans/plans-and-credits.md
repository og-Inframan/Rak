# Plans and credits

What the founder decided (2026-11-26):

- Every account is on a **plan**, and every piece of AI work spends **credits**.
- **A credit is ₹10 of RAK's real cost on every plan.**
- **Every account that exists today becomes Free.** It gets its credits, spends
  them, and is held to Free's limits.
- The site lists the plans, and its home page header reads **"Have an app
  idea, but don't know how to build one?"**
- Merge when everything is ready.

The money: RAK has ₹10,000 for AI. Hosting is taken as free.

## The plans

`internal/plans` holds every number below; nothing else repeats them.

| | Free | Go Live | Pro |
|---|---|---|---|
| Price | ₹0 | ₹499 + GST a month, or ₹4,999 + GST a year | ₹1,760 + GST a month |
| Credits a month | 8 | 30 | 100 |
| Projects | 1 | 1 | 3 |
| Agents | light: DeepSeek through Prod's OpenRouter connection, no effort | light | Sonnet planner and checker, Haiku builders, Opus designs |
| Designs per palette | 1 | 1 | 3 |
| Steps in a plan | 1 | 1 | up to 6 |
| Hosting | scales to zero: Knative, at most one copy | always on, one copy | always on |
| Phone sign-in codes | test numbers only, no SMS | real SMS codes | real SMS codes |
| Test phone numbers per app | 10 | 10 | 10 |
| In RAK's gallery, "Built with RAK" (live-build/R5.md) | yes, no opting out | no | no |

**Showcase** is RAK's own, given from the admin alone (Give a plan) and never
listed or sold (`plans.Plan.Internal`), for the apps RAK builds to show what it
builds: Pro's agents and three designs on Free's hosting, scaling to zero; 100
credits a month (the admin gives more), 30 projects, not bound by
`RAK_MAX_PROJECTS`, test phone numbers only, and every live app on the wall.

**Each app's own database, in Inframan's shared Postgres** (2026-12-09).
With `RAK_OWN_APP_DATABASES: "true"` (as on Prod), an app given its server
gets a database of its own declared in its inframan.yaml (`<slug>-db`, its app
alone, `api/internal/template/backend.go`). On Prod, a nonprod GKE
infrastructure, that is a database and a login of its own in the
infrastructure's shared Postgres, which Inframan runs as two instances, one on
an on-demand node: no pod, disk or backup bucket of its own. The plan sync
then moves no app to `RAK_FREE_DB_INSTALL`, since an app's own database is
where its data is. An app given its server on `rak-free-db` before is moved
off it, its data with it, by two pull requests the plan sync opens on its
repository and a person merges (`api/internal/orchestrator/own_database.go`,
`template.ApplyOwnDatabase`, `template.DropOldDatabase`): the first declares
`<slug>-db`, points DATABASE_URL at it and keeps the old connection as
`RAK_OLD_DATABASE_URL`; its release's pre-deploy step on Inframan (the `rak`
pipeline's `move-off-rak-free-db`, which reads both) makes the old database
read-only, copies it into the new one and checks every table's rows, before the
new version starts, once (the new database is marked copied). Once that release
has served, the second takes `RAK_OLD_DATABASE_URL` out, and nothing connects
to `rak-free-db`. A pull request closed without merging is not opened again,
and an inactive application is left. The paragraph below is how it was before.

**The database is the same on every plan** (2026-11-29). An app's server keeps
its data in a database of its own on the Postgres every app shares
(`RAK_FREE_DB_INSTALL`, `rak-free-db` on Prod), never in a Postgres of its own,
so an app needs no disk of its own; no plan decides otherwise. While no shared
install is set, no app is given a server. An app with a Postgres of its own,
from before, is moved to the shared one by the plan sync
(`MoveToSharedDatabase`), whatever its plan, and an app that never served has
its own database taken out of its file too: its release then waits for that
install's deletion to be approved on Inframan, where one was made. Its data is
not copied: the server makes its tables again on the shared database, and the
old database stays declared, with its data, until a person deletes it. An app
on rak-engine that moved onto the engine with an import (`backend/import.sql`,
which copies the Go app's tables) has the import turned off there
(`ENGINE_IMPORT_SQL: none` in its service's env, in the same commit, or in one
of its own where it moved before): those tables are only in its own database,
and the import would stop the engine from starting.

**A plan change reaches a change in progress at its next step.** The plan sync
passes a project over while a build of it is under way, and a change's steps
are builds one after another; so each build after the first gives the project
its owner's plan's shape where it was last written in another, in the commit
that brings its builders up to date (`refreshBuilders`), and its run waits for
the builder's release where the plan's agents changed. An account moved from
Free to Pro while a change is built gets Pro's builders from the change's next
step, not after its last.

**Done for you** is ₹4,999 + GST once: a month of Pro, and RAK's team builds the
app with the customer on a call. It's a product, not a plan.

**GST is 18%, added at checkout.** Prices are kept in paise before GST. Pro's
₹1,760 is $20 at ₹88.

Two rules for plans:
- **Credits don't carry over.** Each month's grant replaces the last.
- **Lowering a plan keeps the projects already made,** even past the new limit.
  No more can be made until the account is back under it.

## Credits

**Units.** RAK counts in milli-credits (`plans.MilliPerCredit` = 1000). The
customer sees one decimal, rounded down (`plans.Credits`: "6.4").

**Rates** (`plans.Rates`, `plans.DefaultRates`):

| Rate | Default | Setting |
|---|---|---|
| Paise to the dollar | ₹88 | `RAK_PAISE_PER_DOLLAR` |
| Paise per credit | ₹10 | `RAK_PAISE_PER_CREDIT` |
| Paise per SMS | 25 | `RAK_SMS_PAISE` |

Model costs come in dollar micros and are rounded up (`Rates.MilliOfMicros`),
so a charge is never nothing.

**Periods** (`store.CreditPeriod`):
- A period is a month from when it starts.
- At its start it is granted the plan the account is on then.
- `Billing.CurrentPeriod` makes a period the first time it is asked for. That
  is how today's accounts get their first 8 credits: the first time anything
  reads them after the release.
- A period missed while nobody asked is not made.

**Charges** (`store.Billing.Charge`):
- Each charge is made once per `(Ref, RefID)`.
- It goes into the period running when it is charged.
- The balance may go below zero by at most one piece of work, which its
  agent's budget bounds.

What is charged:

| Work | When | Ref | RefID | Note the customer reads |
|---|---|---|---|---|
| A planner's turn | when its `done` arrives, at the `cost_micros` it reports | `planner_turn` | `<conversation>/<message id>` | "Planning chat" |
| A builder's run | as it ends, at the run's cost | `build_run` | the run's ID | "Building step N", "Making a change", "Fixing the release" |
| An SMS code on a paid plan | as it is sent, at `RAK_SMS_PAISE` | `sms` | the kit's code row | "Sign-in code by SMS" |

A turn that ends with no `done` is not charged; its agent's budget bounds it.

**Gates:** work is refused before it starts when the balance is short.

| Work | Needs | Refused with |
|---|---|---|
| A message to the planner | `plans.MinToChat`: anything above zero | 402 `out_of_credits` |
| Build it, accepting a change, a queued step's run | `Plan.MinToBuild()`: 2 credits light, 10 full | 402 for a person; the orchestrator fails a queued build |

When the orchestrator fails a queued build for credits:
- the build's error reads `out_of_credits: <sentence>`;
- a notice says it waits for credits;
- nothing is retried by itself.

**RAK's own cap on Free.** Together, Free accounts may spend at most:
- `RAK_FREE_DAY_CAP_RUPEES` a day (₹500);
- `RAK_FREE_MONTH_CAP_RUPEES` a calendar month in IST (₹10,000).

Past either, Free work is refused with 503 `rak_busy` until the next day or
month (`web.freeCapReached`). Paid plans pay for their own work and are never
held by it.

## Store (track A writes the Postgres side)

These are already in place:

| Piece | Holds |
|---|---|
| `store/plans.go` | the types and the `Billing` interface, which `Store` embeds; every method's rules are in its comment |
| `migrations/0006_plans.sql` | `users.plan`, `users.plan_until`, `projects.applied_shape`, `conversations.planner`, `credit_periods`, `credit_entries`, `payments`, `project_test_numbers` |
| `orchestrator/storefake/billing.go` | `Billing` in memory, which the other tracks test against |
| `store/postgres_plans.go` | placeholders that refuse |

Track A writes:
- `Billing` on Postgres, one transaction wherever the contract says "and";
- `Project.AppliedShape` in `projectCols`, `scanProject` and `UpdateProject`;
- `Conversation.Planner` in `conversationCols` and `scanConversation`.

Notes:
- Period starts are unique per user. Two readers making the same period meet
  the constraint, and the loser reads the winner's.
- `Activate` and `MarkPaymentPaid` lock the user's row.

## Web API

Every error is `{"error": "<a sentence>", "code": "<a word>"}`. Credits in JSON
are numbers of credits (`plans.CreditsFloat`).

### Track A: `internal/web/account.go`, registered by `accountRoutes`

**`GET /api/plans`** is public, for the pricing page:

```json
{"plans": [Plan...],
 "products": [{"id","name","plan","months","one_time","price_paise","gst_paise","total_paise","price_words":"₹499"}],
 "gst_percent": 18, "payments_ready": false}
```

**`GET /api/account`** is the signed-in customer's:

```json
{"plan": Plan, "plan_until": "…|null", "shape": "lite/scale_to_zero",
 "period": {"starts_at","ends_at","granted","spent","balance","balance_words":"6.4"},
 "recent": [{"at","credits","note","project_id"}],
 "projects": {"count","max"},
 "payments": [{"product","amount_paise","status","created_at"}],
 "payments_ready": false, "admin": false}
```

`recent` is the newest 20 entries; `credits` is what an entry spent.

**Test numbers.** An app's test numbers belong to its project.
- `GET /api/projects/{id}/test-numbers` →
  `{"numbers":[{"phone","created_at"}],"max":10,"phone_codes":false}`.
- `POST /api/projects/{id}/test-numbers {"phone","code"?}` → 201
  `{"phone","code","created_at"}`.
  - The code is shown this once.
  - Without one, RAK picks six random digits.
  - Refused with 400 `weak_code`: all one digit, a run up or down (123456,
    654321), or a date (DDMMYY, YYMMDD, MMDDYY).
  - The phone is normalized as the kit reads it (`kit.NormalizePhone`).
  - The code is kept hashed (`kit.TestCodeHash` under `Config.KitKeySecret`,
    the slug, the phone and the code).
  - Past `plan.TestNumbers` it is refused with 403 `plan_limit`.
- `DELETE /api/projects/{id}/test-numbers/{phone}` → 204.

**Admin.** The account's email must be in `Config.AdminEmails`; otherwise 404.
- `GET /api/admin/accounts` →
  `{"accounts":[{"user":{"id","email","name"},"plan","plan_until","balance","granted","projects"}]}`.
- `POST /api/admin/accounts/{userId}/plan {"plan","days"}` gives the plan for
  `days` days (0 for Free) through `SetPlan`.
- `POST /api/admin/accounts/{userId}/credits {"credits","note"}` gives
  (positive) or takes (negative) credits. It is a `RefAdmin` entry whose
  `Milli` is minus the credits, with a fresh RefID.

### Track B: gates and charges in the routes that exist

- **`POST /api/projects`**: 403 `plan_limit` at `plan.MaxProjects`.
  `Config.MaxProjects` stays an upper bound over every plan.
- **`POST /api/projects/{id}/messages`**, before the planner is asked:
  - 503 `rak_busy` (Free only), then 402 `out_of_credits`.
  - Each turn's charge sends an SSE event `credits`:
    `{"balance","balance_words"}`.
- **`POST /api/projects/{id}/build`, `…/changes/{changeId}/accept`**: 503
  `rak_busy` (Free only), then 402 `out_of_credits` below `plan.MinToBuild()`.

### Track E: `internal/web/billing.go`, registered by `billingRoutes`

**`POST /api/billing/checkout {"product"}`** →
`{"order_id","key_id","amount_paise","currency":"INR","name":"RAK","description","prefill":{"email","name"}}`.
- The amount is `plans.WithGST(price)`.
- It makes the gateway's order and keeps it (`CreatePayment`).
- 503 `payments_not_ready` without `Config.Payments`.
- 400 `no_such_product` for an unknown product.

**`POST /api/billing/verify {"order_id","payment_id","signature"}`** →
`{"account": <GET /api/account>}`.
- It checks the signature, then `MarkPaymentPaid`.
- 400 `bad_signature` when the signature fails.
- 404 when the order is another customer's.

**`POST /api/billing/webhook`**, Razorpay's:
- It carries no X-RAK header (`withCSRF` lets it through); its signature over
  the raw body is checked.
- `payment.captured` and `order.paid` run `MarkPaymentPaid`.
- `payment.failed` runs `MarkPaymentFailed`.
- It answers 200 for a known event, and 400 for a bad signature.

## The planners (track C writes them, track B routes to them)

**`planner-lite`** is a second always-on agent in RAK's `inframan.yaml`:
- model `openrouter/deepseek/deepseek-v4.1-flash`, the light builders' own
  (until 2026-11-26 `openrouter/deepseek/deepseek-v4-pro-0813`), with no
  `effort` (an effort is an OpenCode variant, which DeepSeek does not have);
- its instructions are `planner/AGENT-lite.md`;
- it has the same RAK MCP tools, knowledge and limits;
- budgets: a conversation `$0.15`, a day `$5`, a month `$25`.

**The full planner's budgets come down** to a day `$30` and a month `$150`.

**The api connects to it** as `PLANNER_LITE_URL: service/rak/planner-lite`.

`AGENT-lite.md` is `AGENT.md` for the bare minimum:
- one round of at most four questions;
- a plan of exactly one step: the smallest app that solves the one problem;
- three palettes, then exactly one design;
- the same rules for words, ideas and cards;
- it states the limits, because the tools enforce them.

**Routing (track B).** `relay` asks `Config.LitePlanner` for a project whose
plan's agents are light, and the full planner otherwise.
- `SetConversationPlanner` records which planner a conversation is with.
- A project whose plan's planner differs from its current conversation's
  starts a fresh conversation, seeded as after a pause (`seeded`).

**The MCP server holds the limits (track B)**, reading the project's owner's
plan:
- `propose_spec` refuses more steps than `plan.MaxSteps`, with a sentence the
  planner can act on.
- `propose_design` refuses a design past `plan.Designs` since the newest
  palette choice.
- `get_project` says `plan: {id, name, designs, max_steps}`.

## Template (track C)

**`template.RenderShape(app, vars, shape)`** renders the repository in a shape.

Agents, in the `__APP__-builder` section:
- **light:** both agents (`builder-__APP__` and `steps-__APP__`) on
  `openrouter/deepseek/deepseek-v4.1-flash`, with no `effort` (the shape
  takes a file's `effort` line out), `budget: {run: "$0.60"}`. The prompts
  are unchanged. Until 2026-11-26 they were `anthropic/claude-haiku-5-5` at
  `effort: low`, as the light planner was.
- **full:** as today.

Hosting, for every web service of the `__APP__` section (api and web):
- **scale_to_zero:** `scaling: {type: concurrency, min_replicas: 0, max_replicas: 1}`;
- **always_on:** `scaling: {type: "off", min_replicas: 1}`, as today.

`Render` stays the full, always-on shape.

**`template.ApplyShape(file, app, shape)`** rewrites a repository's
`inframan.yaml` to a shape:
- It edits YAML nodes (gopkg.in/yaml.v3) and keeps every comment and line it
  does not change.
- It changes only the builder agents' `model`, `effort` and `budget`, and the
  `scaling` of every `type: web` service of the `__APP__` section, including
  services a builder added.
- It never adds or removes a service: an Inframan release refuses a file that
  drops one.
- A project made before the steps agent existed has one builder; that one is
  rewritten.

## Plan sync (track B)

The orchestrator keeps each project's repository in its owner's plan's shape.

**Its loop** looks every `RAK_PLAN_SYNC_EVERY` (5 minutes):
- It takes each project that has a repository and no active build, whose
  `AppliedShape` differs from `plan.ShapeOn(knative)`.
- It reads `inframan.yaml` from the default branch through RAK's GitHub App.
- It runs `ApplyShape` and commits the file to the default branch: "RAK: the
  <plan> plan's agents and hosting".
- It sets `AppliedShape`.
- The push releases both of the project's applications.
- At most 5 projects a loop. A failure is logged and tried at the next loop.

**A new project's repository** is rendered in its plan's shape (StageRepo) and
`AppliedShape` set then.

**`RAK_KNATIVE_READY`** stays "false" until Knative is installed on Prod. Until
then the scale-to-zero shape is given as always on (`Plan.ShapeOn`), so nothing
asks Prod for Knative before it has it.

**Today's accounts are Free,** so the first loops rewrite every existing
project:
- to the light agents now;
- to scale to zero once `RAK_KNATIVE_READY` is true.

## Kit (track D)

**The kit's `AppDirectory` returns each app's plan**: its project's owner's,
through `store.Billing.Account`. The kit keeps it a minute.

**Sending a code:**
- **To a test number**, on any plan: nothing is sent and nothing is charged.
  The answer is the one a sent code gets.
- **On a plan without phone codes, to any other number:** 403
  `phone_codes_not_on_plan`, "Phone codes are not on this app's plan. Sign in
  with Google." The app shows the sentence.
- **On a paid plan:** the code is sent as today, and charged to the owner
  (`RefSMS`). When the owner's balance is at or below zero: 403
  `owner_out_of_credits`, "Sign-in codes are paused until this app's owner has
  credits again."

**Verifying a code:**
- A test number's try is compared with its `TestCodeHash`.
- Five wrong tries lock the number for 15 minutes, under the kit's existing
  limits.

The daily quotas stay as they are.

## Payments (track E)

**`internal/billing`** is the Razorpay client, which `web.Payments` takes:
- `CreateOrder`: `POST https://api.razorpay.com/v1/orders`, basic auth with the
  key id and secret, `{amount, currency: "INR", receipt, notes}`.
- `VerifyPayment`: hex HMAC-SHA256 of `order_id|payment_id` under the key
  secret.
- `VerifyWebhook`: hex HMAC-SHA256 of the raw body under the webhook secret,
  from `X-Razorpay-Signature`.

**Settings:**
- `RAZORPAY_KEY_ID` (an env, not a secret);
- `RAZORPAY_KEY_SECRET` and `RAZORPAY_WEBHOOK_SECRET`, infrastructure secrets a
  person makes.

Without them `Config.Payments` is nil and the site says to write to RAK
instead.

**It is not in RAK's `inframan.yaml` until those secrets exist:** a release
naming a secret Prod lacks fails.

**Out of scope:** GST invoices.

## Web (track F)

- **The home page.**
  - The hero's heading: "Have an app idea, *but don't know how to build one?*"
  - A **Pricing** band (`#pricing`) of four cards (Free, Go Live, Pro, Done for
    you), from `GET /api/plans`, prices with "+ GST".
  - Each card lists only what is true today.
  - A **Pricing** link in the header.
- **`/pricing`:** the same cards, with a short FAQ:
  - what a credit is;
  - that credits don't carry over;
  - what Free's sleeping app means;
  - test numbers.
- **The header's credits chip** for a signed-in customer ("6.4 credits"). It
  opens `/account` and updates on the chat's `credits` event.
- **`/account`:**
  - the plan and when it renews or ends;
  - the credits bar, and the newest charges in words;
  - upgrade buttons, which open Razorpay's checkout (`checkout.js`) on
    `POST /api/billing/checkout` and finish with `/api/billing/verify`;
  - Done for you;
  - with payments not ready, "Write to us" instead.
  - The web's nginx Content-Security-Policy allows Razorpay's checkout.
- **Refusals,** in the chat and on Build:
  - `out_of_credits` says when credits return, with **Go Pro**;
  - `rak_busy` and `plan_limit` say their sentence;
  - New project at the plan's limit is disabled, saying why.
- **Locked features said where they would be:**
  - under the single design: "Free shows one design. Go Pro for three.";
  - on the plan card, its one step.
- **Test phone numbers:** a panel on the project page while the plan has no
  phone codes. It adds a number and shows its code once, and removes numbers.
- **`/admin`** for admins: every account with its plan and credits; give a
  plan for days; give or take credits.

## Rollout

1. **Merge** releases RAK on Prod with `planner-lite` and
   `RAK_KNATIVE_READY=false`.
   - Every account reads Free, with its 8 credits.
   - The plan sync moves every project's builders to the light agents.
2. **Install Knative on Prod** from the app store, then set
   `RAK_KNATIVE_READY=true` and release. The plan sync moves Free apps to scale
   to zero.
3. **Razorpay:** a person makes the account and its two secrets; RAK's
   `inframan.yaml` then names them.

## Not in this work

- Starter apps.
- Custom domains.
- A "Made with RAK" badge.
- Top-ups.
- GST invoices.

## Tracks and the files each owns

| Track | Owns |
|---|---|
| A | `internal/store` (`postgres_plans.go`, the project and conversation columns, tests); `internal/web/account.go` and its tests |
| B | `internal/web/relay.go`, `projects.go`, `cards.go`, `limits.go`; `internal/mcpserver`; `internal/orchestrator` (but `storefake`); `internal/config`; `cmd/api`, `cmd/mcp` |
| C | `internal/template` (`shape.go`, the template files, tests); `planner/AGENT-lite.md`; RAK's `inframan.yaml` |
| D | `internal/kit`; `cmd/kit`; `docs/plans/kit.md` |
| E | `internal/billing` (new); `internal/web/billing.go` and its tests |
| F | `web/` |

Shared files (`plans`, `store/plans.go`, `storefake/billing.go`,
`web/credits.go`, this document) change only by the integrator.
