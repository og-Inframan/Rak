# RAK

Someone tells RAK the app they want, in a chat. RAK's planner writes
what to build, its designer draws the home screen, the customer presses
**Build it**, and a builder agent on Inframan writes the app — a React
frontend, a Go API and a Postgres database — into a repository of its own.
RAK merges the builder's pull request, Inframan releases it, and the app is
live at its own HTTPS address.

A customer can also attach an existing app's GitHub repository: a public one,
or a private one with a read-only token they make for it, which RAK uses once
and keeps nowhere. RAK reads it into a digest, and the planner adapts its features: at the start as
the plan, once the app is live as a change listing the journeys it is missing
(`docs/plans/adapt-existing-app.md`).

A customer can also do all of it on WhatsApp: chat with the planner there, tap
**Build it**, and hear there as each step goes live (`docs/plans/whatsapp.md`).

RAK is an application on Inframan, and calls Inframan through the open-source
[inframan-go](https://github.com/inframan-tech/inframan-go) SDK, signed in as
a service account with its cloud identity and no stored key.

## Layout

| Path | What |
|---|---|
| `inframan.yaml` | RAK on Inframan: `web`, `api`, `mcp`, `kit`, `shots`, the `planner`, `planner-lite` and `designer` agents, the `builder` agent and Postgres |
| `web/` | the web app (React and Vite, served by nginx, which proxies `/api/` to the api) |
| `api/` | the backend (Go): sign-in, projects, the chat relay to the planner, and the orchestrator that turns an accepted spec into a running app; `cmd/mcp` is the MCP server the planner calls; `internal/reference` reads a repository a customer attaches to adapt; `internal/whatsapp` is RAK on WhatsApp, through Fast2SMS |
| `shots/` | RAK's picture taker (Go, its own module): a design's HTML in, a JPEG of its first screen at a phone's width out, from headless Chromium whose pages reach public addresses alone; the WhatsApp bot sends each design as one |
| `api/internal/template/files/` | what every customer repository starts with: an `inframan.yaml` of two applications (the app, and the builder agent alone, released without waiting for the app), the starter app the builder extends (a Vite and React frontend, a Go and Postgres backend, RAK Kit's client) and the design skills it follows (`.rak/skills/`: Impeccable and frontend-design) |
| `planner/AGENT.md` | the planner's instructions, and the designer's: the planner on Opus, which answers the design turns (`docs/plans/opus-for-designs.md`) |
| `evals/` | 16 briefs and a runner that builds each one for real (about $3 a brief: approve before running) |
| `builder/` | RAK's own builder: an agent of `inframan.yaml`, run by hand from Inframan's console, that changes this repository and opens a pull request (`AGENT.md`, and `tc.sh`, its Node and Go) |

```
customer ─▶ web ─/api─▶ api ─▶ planner (agent) ─MCP─▶ mcp
                         │
                         ├─▶ Inframan (inframan-go, as the rak-api service account)
                         ├─▶ GitHub (RAK's GitHub App): repositories, merges
                         └─▶ GitHub (repositories a customer attaches, read into a digest)
```

## Develop

```sh
cd api && go test ./...            # with RAK_TEST_DATABASE_URL for the store and web tests
cd shots && GOWORK=off go test ./...   # its picture tests run where a Chromium is found (SHOTS_TEST_CHROME)
cd web && npm ci && npm test && npm run build
cd evals && go run . --dry-run      # checks the briefs; spends nothing
```

## Before it goes live

1. A GitHub organization for customer repositories, with Inframan's GitHub App
   installed on all its repositories, and RAK's own GitHub App (repository
   create, contents, pull requests, merge) installed there.
2. A Google OAuth client for RAK's sign-in.
3. On Inframan's Prod: a pipeline named `rak` with no steps, for customer apps.
4. The api's cloud identity (its Settings → Identity on Inframan), then that
   account added as a service account in Inframan's Settings → Members, and
   verified.
5. The settings `inframan.yaml` leaves empty, and the secrets it names.
6. A spend limit on the Anthropic workspace.

The design and its contracts: Inframan's `docs/plans/rak-platform.md`.
