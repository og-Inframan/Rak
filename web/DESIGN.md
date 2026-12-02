---
name: RAK
description: The app you need, built for you. A night market of lit stalls, where a conversation becomes a live app.
colors:
  night: "#0b0b0d"
  night-raised: "#0f0f12"
  stall: "#141416"
  stall-2: "#18181b"
  stall-3: "#1e1d21"
  seam: "#26252a"
  seam-strong: "#36333a"
  wire: "#3a3530"
  chalk: "#f4ede1"
  chalk-2: "#b8b0a3"
  chalk-3: "#988f83"
  lamp-amber: "#ffb547"
  lamp-amber-hover: "#ffc46b"
  lamp-amber-press: "#f2a634"
  lamp-ink: "#1a1206"
  ember-soft: "#261d10"
  ember-text: "#ffcf85"
  ember-line: "#5c4522"
  bulb-pale: "#ffd08a"
  bulb-off: "#2a2724"
  bubble: "#241d14"
  leaf: "#7fdca0"
  leaf-strong: "#5fd38d"
  brick: "#ff8a7a"
  dusk-blue: "#a9c7ff"
  day: "#f4efe6"
  day-stall: "#fffdf8"
  day-stall-2: "#faf5ec"
  day-stall-3: "#f0e8dc"
  day-seam: "#e3dacc"
  day-seam-strong: "#cfc3b1"
  day-wire: "#a89a86"
  day-ink: "#1d1710"
  day-ink-2: "#5a4f43"
  day-ink-3: "#6b5f51"
  day-amber-ink: "#8a4f00"
  day-display-amber: "#9a5a00"
  day-ember-soft: "#fff1da"
  day-ember-text: "#7a4500"
  day-ember-line: "#f0cf95"
typography:
  display:
    fontFamily: "Bodoni Moda Variable, Bodoni Moda, Bodoni 72, Didot, Georgia, serif"
    fontSize: "clamp(46px, 3.4vw + 34px, 88px)"
    fontWeight: 500
    lineHeight: 1
    letterSpacing: "-0.022em"
  headline:
    fontFamily: "Bodoni Moda Variable, Bodoni Moda, Bodoni 72, Didot, Georgia, serif"
    fontSize: "clamp(36px, 2.4vw + 26px, 60px)"
    fontWeight: 500
    lineHeight: 1.02
    letterSpacing: "-0.02em"
  title:
    fontFamily: "Bodoni Moda Variable, Bodoni Moda, Bodoni 72, Didot, Georgia, serif"
    fontSize: "24px"
    fontWeight: 500
    lineHeight: 1.1
    letterSpacing: "-0.01em"
  body:
    fontFamily: "Manrope Variable, Manrope, ui-sans-serif, system-ui, sans-serif"
    fontSize: "16px"
    fontWeight: 400
    lineHeight: 1.55
  lede:
    fontFamily: "Manrope Variable, Manrope, ui-sans-serif, system-ui, sans-serif"
    fontSize: "17px"
    fontWeight: 400
    lineHeight: 1.55
  label:
    fontFamily: "Manrope Variable, Manrope, ui-sans-serif, system-ui, sans-serif"
    fontSize: "13px"
    fontWeight: 650
    lineHeight: 1.3
  address:
    fontFamily: "ui-monospace, SFMono-Regular, SF Mono, Menlo, Consolas, monospace"
    fontSize: "13px"
    fontWeight: 500
    lineHeight: 1.4
rounded:
  sm: "10px"
  md: "14px"
  lg: "20px"
  xl: "26px"
  pill: "999px"
spacing:
  gutter: "20px"
  gutter-wide: "32px"
  band: "1240px"
  band-pad: "72px"
  stack: "12px"
  header: "64px"
components:
  button-primary:
    backgroundColor: "{colors.lamp-amber}"
    textColor: "{colors.lamp-ink}"
    rounded: "{rounded.pill}"
    padding: "0 22px"
    height: "48px"
  button-primary-hover:
    backgroundColor: "{colors.lamp-amber-hover}"
  button-primary-active:
    backgroundColor: "{colors.lamp-amber-press}"
  button-secondary:
    backgroundColor: "{colors.stall-2}"
    textColor: "{colors.chalk}"
    rounded: "{rounded.pill}"
    padding: "0 22px"
    height: "48px"
  button-ghost:
    backgroundColor: "transparent"
    textColor: "{colors.chalk-2}"
    rounded: "{rounded.pill}"
    height: "44px"
  input:
    backgroundColor: "{colors.stall-2}"
    textColor: "{colors.chalk}"
    rounded: "{rounded.md}"
    padding: "0 16px"
    height: "50px"
  chip:
    backgroundColor: "{colors.stall-2}"
    textColor: "{colors.chalk}"
    rounded: "{rounded.pill}"
    padding: "8px 18px 8px 12px"
    height: "46px"
  chip-picked:
    backgroundColor: "{colors.ember-soft}"
    textColor: "{colors.ember-text}"
    rounded: "{rounded.pill}"
  card:
    backgroundColor: "{colors.stall}"
    textColor: "{colors.chalk}"
    rounded: "{rounded.xl}"
    padding: "20px"
  idea-card:
    backgroundColor: "{colors.stall-2}"
    textColor: "{colors.chalk}"
    rounded: "16px"
    padding: "12px 14px 13px 36px"
  idea-card-picked:
    backgroundColor: "{colors.ember-soft}"
    textColor: "{colors.ember-text}"
---

# Design System: RAK

## Overview

**Creative North Star: "The Night Market Stall"**

RAK is a lane of lit stalls after dark. The page is the night: near black, warm rather than blue, with chalk-coloured words on it. Every thing a person handles is a stall held up into the light, a surface a shade lighter than the night with a fine rim on its top edge, and the only colour that burns is lamp amber. Light means something here. A bulb is lit when a step is happening or done; a card glows when it has been chosen; a warm pool spreads under what is being held up for you. Nothing else glows.

The voice is a helpful person at a shop counter, and the type says so: a high-contrast Bodoni for the sign over the stall (titles, the hero, a project's name), and a friendly, sturdy Manrope for everything read and tapped. Motion has weight. Things are set down, from a little below and out of a soft blur, slowly; bulbs come on one by one; a chosen card lifts. Under reduced motion every moving scene is a still of its last frame, and nothing is lost.

By day the same market is a sunlit one: paper and cream stalls on a warm ground, amber turned into a deep ink for words, the bulbs rimmed so they read against the light. It is the same system, not a second one.

**Key Characteristics:**
- Warm near-black night, one amber flame, chalk text.
- Light is earned: bulbs for progress, glow for choice, a pool under what is held up.
- Bodoni as the sign, Manrope as the ledger, monospace only for an app's address.
- Lifted stalls: rimmed surfaces with deep ambient shadows, never flat panes.
- Weighted motion on an expo-out curve; reduced motion is a complete still.
- Phone first (390px), at home up to 1440px; every target at least 44px.

## Colors

One flame on a warm night: amber is the only accent, the neutrals are warm-tinted, and green, red and blue appear only to say how something stands.

### Primary
- **Lamp Amber** (lamp-amber): the light. Primary buttons, a lit bulb, a picked chip's tick, a done step's dot, the wire a light has run down. It hovers lighter (lamp-amber-hover) and presses deeper (lamp-amber-press); text on it is Lamp Ink, never white.
- **Ember** (ember-soft, ember-text, ember-line): amber at rest, for what has been chosen: a picked chip's fill and words, a chosen card's fill, the border of a card the planner made for you.
- **Pale Bulb** (bulb-pale): the hot centre of a bulb and the light that travels down a wire; also the focus ring.

### Neutral
- **Night** (night, night-raised): the page.
- **Stall** (stall, stall-2, stall-3): surfaces in three steps of lift; cards on stall, inputs and chips on stall-2, a hollow or pressed thing on stall-3.
- **Seam** (seam, seam-strong): borders and dividers; strong for controls that must read as tappable.
- **Wire** (wire): the strings the bulbs hang on, an unlit step's line, an unlit ring.
- **Chalk** (chalk, chalk-2, chalk-3): words, in three strengths; chalk-3 still meets 4.5:1 on the night.
- **Bubble** (bubble): the person's own messages, a warm brown so their words read as theirs.

### Status
- **Leaf** (leaf, leaf-strong): live. **Brick** (brick): something failed. **Dusk Blue** (dusk-blue): a neutral notice. Each has a soft fill and a line for its banner.

### Day
- **Day** (day, day-stall…day-stall-3, day-seam…, day-wire): the same roles on a sunlit ground.
- **Day Amber Ink** (day-amber-ink, day-display-amber): amber words by day, deep enough for 4.5:1; the amber fill itself stays Lamp Amber.

### Named Rules
**The Lamp Rule.** Glow belongs only to a light, to what was chosen, or to a pool beneath what is held up. A card, a heading or an avatar that is none of these does not glow.

**The One Flame Rule.** Amber is the only accent. Status colours say how a thing stands and nothing else; no second decorative hue.

## Typography

**Display Font:** Bodoni Moda Variable (with Bodoni 72, Didot, Georgia)
**Body Font:** Manrope Variable (with system-ui)
**Label/Mono Font:** the system monospace, for an app's web address only

**Character:** a market sign over a market ledger: Bodoni's hairlines and sharp contrast give the titles ceremony, and Manrope keeps every answer, button and hint plain and sturdy at phone sizes. Both are self-hosted (Fontsource), Bodoni with its optical-size axis on.

### Hierarchy
- **Display** (500, clamp(46px → 88px), 1.0, -0.022em): the landing hero alone; its last phrase in amber italic.
- **Headline** (500, clamp(36px → 60px), 1.02): each landing band's title; a band may light its second line in amber, upright.
- **Title** (500, 19–28px, 1.1): a project's name, a build's "Made in 3 steps", the stage tops.
- **Body** (400, 16px, 1.55): answers, plans, descriptions; ledes at 17px in chalk-2, no wider than 52ch.
- **Label** (650–700, 12.5–14.5px): chips, buttons, badges, step names.
- **Address** (mono 500, 13px): an app's web address, wherever it is shown, so it can be read and typed.

### Named Rules
**The Sign and Ledger Rule.** Bodoni is for names and titles; anything a person reads to act on is Manrope. Bodoni never sets a button, a chip or a paragraph.

## Layout

Phone first. Content sits in a gutter of 20px, 32px from 720px; the landing's bands are 1240px wide with 72px above and below. On a phone every band is one column and the hero's demo follows its words; from 960px the hero and the ideas section set words beside their stage, and the examples run three across. A project before its first build is its chat, edge to edge on a phone. Once it has an app, a phone opens it on a home screen: the app's state on top (its build, what went wrong, or its live apps, every one alike with its address, Open, Copy, WhatsApp and its QR code, and the admin's address under them), then round tiles in a four-column grid under short headings, each opening its part as a screen of its own with a back arrow; the chat waits behind a round button at the bottom right and opens over the whole screen. From 960px the parts are a side bar (a rail of icons to 1180px), the chosen one in the middle and the chat docked on the right, closed to the same button if the person wants. The Apps part is a card per app, none above another: its web app (the address on its plate, its QR code beside Open, Copy and WhatsApp, the three stacked on a phone), the admin in the card of the app that serves it, and that app's Android app with its Google Play details folded. A QR code is always dark on white, whatever the theme, so a camera reads it. Rhythm comes from a 12px stack inside cards and 34–44px between groups. The header is 64px, transparent over the landing's lights and solid elsewhere.

## Elevation & Depth

Lifted, not flat. Surfaces are rimmed on their top edge (a 1px inset white at 5%) and cast deep, soft ambient shadows into the night; what is held up (the hero's demo, the ideas stage, a design) also has a warm pool of light under it. A chosen thing rises a few pixels with a pool beneath; nothing else moves on the z-axis. By day the same shadows are lighter and warmer.

### Shadow Vocabulary
- **Rim** (`box-shadow: inset 0 1px 0 rgba(255,255,255,0.05)`): every stall's top edge.
- **Small** (`0 2px 6px -2px rgba(0,0,0,0.55)`): cards and buttons at rest.
- **Medium** (`0 16px 32px -18px rgba(0,0,0,0.8), 0 2px 6px -2px rgba(0,0,0,0.45)`): dialogs and raised panels.
- **Large** (`0 34px 70px -28px rgba(0,0,0,0.9), 0 4px 12px -4px rgba(0,0,0,0.5)`): stages held up.
- **Lit** (`0 26px 40px -22px rgba(255,181,71,0.4)`): the pool under a chosen item.

### Named Rules
**The Held-Up Rule.** Only what is being shown to you is tilted and pooled with light: the landing's stages and a design held up. Working surfaces sit level.

## Shapes

Soft, friendly corners, rounder as things get bigger: 10px for small controls, 14px for inputs, 20px for inner cards, 26px for the cards that hold a screen, 30px for a stage. Anything pressed with a finger that is not a field is a pill. Bulbs and dots are circles; a done step's dot carries a drawn tick. Borders are 1px seams; a picked thing's border turns amber rather than thicker.

## Components

### Buttons
- **Shape:** pills (999px), 48px tall, 56px large, 44px at the least.
- **Primary:** Lamp Amber with Lamp Ink words, a white inner top highlight and a small shadow; lighter on hover, deeper on press, sinking 1px and to 98.5% when pressed. One per view where it can be.
- **Secondary:** a stall with a strong seam and the rim.
- **Ghost:** no fill, chalk-2 words, for Cancel and quiet actions.
- **Focus:** a 2px Pale Bulb outline 3px off the edge, on every control.

### Chips
- **Style:** the planner's options, 46px pills on stall-2 with a strong seam and a hollow square box.
- **State:** picked is Ember: amber border, ember fill and words, a filled box with a tick, lifted 2px with a dark shadow beneath.

### Cards / Containers
- **Corner Style:** 26px for cards that hold a screen; 18–20px for cards inside the chat.
- **Background:** stall; inner cards stall-2.
- **Shadow Strategy:** Rim plus Small at rest; see Elevation.
- **Border:** a 1px seam; ember-line for a card the planner made.
- **Internal Padding:** 20px, 14–16px inside the chat.

### Inputs / Fields
- **Style:** 50px tall, stall-2, strong seam, 14px corners, 16px text (so phones never zoom).
- **Focus:** the border turns amber with a faint amber ring.
- **Error:** brick words under the field; the field keeps its shape.

### Navigation
- **Style:** a 64px header with the lit RAK mark, Projects and Pricing, the credits left (a small lit bulb and "6.4 credits", which opens the account; its bulb is off at none), the theme toggle and the person's initials; transparent over the landing's garland, solid on the night elsewhere. On a phone, signed in, it keeps the mark, the credits, the toggle and the initials, and Projects and Pricing move into the initials' menu.

### Plans and credits
- **Plan cards:** stalls side by side (one column on a phone, two from 640px, four from 1100px): the plan's name in Bodoni, its price large with "+ GST a month" small beside it, its credits a month in an Ember pill, then only what it gives, each after the first under "Everything in Free, and:". The customer's own plan is the chosen one: Ember border and a pool beneath, and a "Your plan" badge.
- **Credits bar:** what is left, lit amber on the wire-coloured track, with the number in Bodoni beside "credits left".
- **Locked features:** said where they would be, in chalk-2 with an amber link: under Free's one design, on the plan card's one step.

### The Idea Card (signature)
A problem in the person's place wired to the app that solves it: a hollow ring by the problem (chalk-2, 13px), a lit bulb by the app (chalk, 15px, 700), and a wire between them. On the landing a light runs down the wire and the bulb comes on as the card arrives; the one the planner would start with turns Ember, lifts 5px with a pool under it and wears an "I'd start here" tag.

### The Build Timeline (signature)
Steps on a wire: done is an amber dot with a tick and an amber wire to the next; being made is a hollow amber ring that pulses; next is a hollow wire-coloured ring. Each step says Live, Being made now or Next under its name.

### The Garland
Bulbs on a sagging wire across the top of the landing and its closing band: each bulb a glass, a cap and a halo, coming on in turn and twinkling at its own pace (3.6–6.4s). It is the brand's one ornament.

## Do's and Don'ts

### Do:
- **Do** keep Lamp Amber for the light: the primary action, a lit bulb, what is picked or done.
- **Do** set things down with weight: expo-out (cubic-bezier(0.16, 1, 0.3, 1)), 520–860ms, from 12–18px below and out of a 5–6px blur.
- **Do** make every moving scene's resting style its last frame, so reduced motion and a pause show it whole.
- **Do** keep 44px targets and 16px fields at every size.
- **Do** write the app's address in the monospace, whole, so it can be read aloud and typed.
- **Do** label every example as an example; show only apps RAK makes.

### Don't:
- **Don't** give a glow to anything that is not a light, a choice, or a pool beneath what is held up.
- **Don't** add a second accent hue; status colours are for status.
- **Don't** set a button, chip or paragraph in Bodoni.
- **Don't** tilt or pool a working surface; only what is held up to be looked at.
- **Don't** use white text on amber; it is always Lamp Ink.
