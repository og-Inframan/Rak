# Haiku builders, on Showcase first

A Showcase project (RAK's own apps, given from the admin) is planned by the
full planner (Sonnet) and designed by the designer (Opus), as Pro's are, and
built by Haiku: both its builders, `builder-<slug>` and `steps-<slug>`, run
`anthropic/claude-haiku-5-5` at effort medium, with the full builders'
budgets. Haiku costs about a twentieth of Sonnet a token.

## How

- `plans.AgentsHaiku` ("haiku") is a third kind of agents beside lite and
  full. Showcase's shape is `haiku/scale_to_zero`.
- The planner is the light one for lite alone (`relay.go`), so a Haiku plan
  keeps the full planner, its rounds of questions and its designs.
- `template.agentsFor` gives the Haiku kind `haikuFirst` and `haikuSteps`:
  the full builders with their model changed, nothing else. A shape changes
  the model, effort and budget lines alone, so the prompts are the same.
- The plan sync sees each Showcase project's applied shape
  (`full/scale_to_zero`) differ from its plan's and rewrites the builders'
  model in its inframan.yaml, as it does for any plan change, once no build
  of it is under way. New Showcase projects are written so from the start.
- A Haiku build needs a light build's credits (`MinToBuild`), and a step is
  estimated at 1 to 3 credits (`StepCredits`): a Haiku run costs a few cents.

## Why Showcase first

Measured on 2026-11-29 with RAK's own step-1 builder (its prompt word for
word, from the same starting code, design and task, a gym app from the
evals' brief) on Prod:

- Haiku built step 1 in 12 minutes and 70 model calls for $0.073. Its 88
  tests and its build pass, the design detector found nothing, and its
  pages follow the design: the home screen's layout and words, the
  timetable's seven days and filter, the class page with its form held
  until step 2. It missed small things of the design: rounded corners where
  the design has none, a one-colour wordmark, a button not in capitals, a
  header link.
- Sonnet built step 1 of Tāla the same morning for $0.49.

What is not known yet: how Haiku does on a step of the engine's backend
(data, rules and flows in app.yaml), on changes and on fixes. Showcase's
apps are RAK's own and watched, so they are where it is learnt.

## Not yet

- No fall back to Sonnet: a Haiku step whose release fails is fixed by
  Haiku, up to the two fix rounds every step has.
- No other plan builds on Haiku.
