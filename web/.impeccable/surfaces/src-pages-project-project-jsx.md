---
version: 1
slug: "src-pages-project-project-jsx"
primary_target: "src/pages/project/Project.jsx"
related_targets: ["src/pages/project/Chat.jsx","src/pages/Projects.jsx","src/pages/SignIn.jsx","src/pages/project/BuildProgress.jsx","src/pages/project/StateCards.jsx"]
---

# Surface: RAK's app screens (sign-in, projects, a project's chat, plan, build and live)

Mode: **Operate.** The person is getting their app made: chatting, tapping answers,
choosing a palette and a design, watching the build, opening the live app.

Constraints: every component keeps its props, data flow, API calls and test IDs;
markup changes only where the design needs them, the rest in CSS. Another branch
changes `BuildProgress` (naming the step built within one run) and another adds staff
sign-in, so their markup stays as it is.

## Direction contract

THESIS: the chat is a lit stall where the app is made in front of you; the world lends
type, palette, density and one signature move, never the layout or the controls.

OWN-WORLD: the landing's night: #0B0B0D ground, #141416 and #18181B surfaces, #26252A
hairlines, cream text, amber for the one thing to do next and for light; Bodoni Moda for
titles only, Manrope for everything a person operates; standard controls (buttons,
radios as option cards, disclosures, dialogs) at 44px.

STORY: the person sees what the planner asks and taps answers that feel picked up; holds
up a palette and a design, the chosen one glowing; watches a calm timeline (done amber with
a check, the step being made with a pulsing ring, the rest hollow); gets a product drop when
the app goes live, with its address and Open your app; reads RAK's notices as part of the
conversation.

FIRST VIEWPORT: on a phone, the project's name and status, then the conversation with
the composer at the bottom; at desktop the conversation and the plan side by side.

FORM: night market stall, Operate register; seed: none (pinned) — "The chat: answers
settle in with weight. Option cards feel like things you pick up." "The build: a calm
timeline." "Going live: a 'product drop' reveal."

FINISH: unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance
