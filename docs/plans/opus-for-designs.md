# Opus for UI design alone

What the user decided (2026-11-27): Opus is used only for UI design. RAK's Pro
planner and every Pro builder run on Sonnet, which is exactly half of Opus's
price for every kind of token (input, cache reads and writes, output). A
design of an app's home screen is where Opus's work shows; questions, plans,
palettes and code are as good on Sonnet for half the price.

## The agents

| Agent | Does | Model |
|---|---|---|
| `planner` | a Pro project's chat: questions, the plan, the palettes, edits asked in words | Sonnet, effort medium |
| `designer` (new) | the design turn: the customer's palette choice, and the Pro previews | Opus, effort medium |
| `planner-lite` | a Free or Go Live project's chat | DeepSeek's flash model |
| `builder-<slug>` | step 1 of a Pro project, and a fix of it | Sonnet, effort medium (was Opus) |
| `steps-<slug>` | every later step, change and fix of a Pro project | Sonnet, effort medium |

The designer is the planner's instructions (`planner/AGENT.md`), knowledge,
tools, MCP server and limits on Opus, with a budget of its own: `$3` a
conversation (three designs of a home screen are about 10,000 output tokens,
$0.50 to $1.50 with the design guide read first), and the planner's old day
and month caps, `$30` and `$150`, which held every design when the planner was
Opus. It runs one replica, as the planner does. The api reaches it as
`DESIGNER_URL: service/rak/designer`.

## Routing a design turn (`web.designPlanner`)

An Inframan agent has one model, so a design turn goes to another agent, as a
light plan's design turn already went to the full planner
(`RAK_FULL_DESIGNS_FOR_LITE`):

- A **Pro** project's palette choice (a message of kind `choice`) goes to the
  designer where one is set (`Config.Designer`, from `DESIGNER_URL`).
- A **Free or Go Live** project's goes to the designer only where
  `RAK_FULL_DESIGNS_FOR_LITE` is on; where it is off the light planner keeps
  it. With it on and no designer, the full planner makes it, as before.
- Every other turn is the plan's planner's.
- The design turn's conversation is the designer's, started fresh and seeded
  with what was said, and recorded as `design` (`store.PlannerDesign`,
  migration 0015 widens the `conversations.planner` check). The next message
  finds the conversation another planner's and starts a fresh, seeded one
  with the plan's planner.
- A light plan's design turn is still charged at most
  `web.LiteDesignChargeMicros` ($0.03), RAK paying the rest. A Pro customer
  is charged what the designer's turn cost.
- With no designer set, every turn is routed exactly as before.

The Pro previews (`internal/previews`) are made by the designer where RAK has
one, else by the full planner (`previewPlanner`, `cmd/api`).

Edits a customer asks of a design in words go to the planner, on Sonnet: only
the palette choice's turn is the designer's.

## Existing projects (the plan sync)

The plan sync knows a repository's shape by its name, `full/always_on`,
which says nothing of its builders' models, so it would never rewrite a Pro
repository whose first builder is Opus. Migration 0015 clears the applied
shape of every project last written in the full shape (`full/%` to `''`, as a
project made before plans reads), so the plan sync's next look
(`RAK_PLAN_SYNC_EVERY`, 5 minutes) writes its `inframan.yaml` again with
`template.ApplyShape`: its first builder goes onto Sonnet, and nothing else of
the file changes. A project whose build is under way is rewritten once the
build is done; a run already going finishes on the model it started on. A
release that changes a shape's agents again needs the same.

## Not changed

RAK's own `builder` agent (the one a person runs from Inframan's console to
change this repository) stays Opus at effort high: it is no customer's.
