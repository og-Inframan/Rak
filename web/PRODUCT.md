# Product

<!-- impeccable:product-schema 1 -->

> Written by an agent working from the coordinator's brief and this repository, with no
> question tool to confirm it with the user. Every fact below comes from the brief, from
> `planner/AGENT.md`, or from RAK's own code; anything inferred is marked _(inferred)_.

## Platform

web

## Users

- **Primary:** owners and organisers in India who need an app and are usually not
  technical: a bakery, a salon, a clinic, a shop, a club, a school, a team, a community,
  or someone with an idea of their own (brief; `planner/AGENT.md`).
- **Situation:** they open RAK on a phone first, sign in with Google, and talk with
  RAK's planner the way they would talk to a helpful person at a shop counter
  _(phone-first is from the brief; "shop counter" is the planner's own voice)_.
- **Job:** get a working app for their business, live at its own address, without
  writing code or setting up hosting; later, change and grow it by asking.

## Product Purpose

RAK turns a conversation into a live web app:

1. The person signs in (Google; a development sign-in exists on development servers).
2. They chat with RAK's planner, which asks questions as options to tap, writes a plan
   in steps, offers three palettes, then three designs of the home screen.
   Someone who knows what they have but not what to build ("I own a medical shop and a
   clinic, what can we solve there?") says so; the planner answers with three to five
   apps, each for a problem in their place, says which it would start with, and asks which
   to build (`planner/AGENT.md`, "When they don't know what to build").
3. They press **Build with this design**. RAK's builder makes the app in steps; each step
   goes live at the app's own address, and RAK posts a notice in the chat as each one does.

Success: the person's app is live, they understand what was built, and they come back to
ask for changes.

## Positioning

Nobody chooses a template or drags blocks: the planner asks, the person taps, and a real
app with its own database is written and run for them, step by step, each step live as
soon as it is made. The person watches it happen in the chat.

## Operating Context

- Mostly on a phone, often in a shop or at home after closing _(inferred)_.
- The planner answers in the language the person writes in (`planner/AGENT.md`).
- Live addresses look like `https://web-<app>.prod-<id>.inframan.live` (RAK's api).

## Capabilities and Constraints

What the apps RAK builds can have (`planner/AGENT.md`, "What the builder can make"):
pages of any kind; things kept for good (orders, bookings, members, stock, entries);
forms that check what is entered and bookings that never double-book; people's accounts
through RAK Kit ("Continue with Google", or an Indian mobile number, +91, with a 6-digit
code by text message; no passwords); an admin page for the staff behind a PIN or behind
signing in, with roles; photo uploads; live updates; scheduled work; receipts, QR codes,
a UPI payment QR for an order's amount, calendar files, spreadsheet exports; public
information that needs no key. Every app works on phones and computers and can be added
to a phone's home screen.

What they can't do yet (the planner's can't-yet table): card payments or online checkout;
sending email, or text messages other than sign-in codes; passwords; uploads other than
photos; Facebook or Apple sign-in; phone sign-in outside India; anything needing the
person's own account with another service; App Store or Google Play; an AI assistant
inside the app.

RAK's own sign-in is Google (and the development form). Phone sign-in is a feature of the
apps RAK builds, not of RAK itself.

## Brand Commitments

- The name is **RAK**.
- Voice: warm, plain and brief; sentence case; the planner never uses technical words
  (database, API, hosting, framework) with the customer.
- Visual direction chosen by the user: **"Night Market"** (direction B of three), a market
  lit up at night and the premium Indian consumer apps people already love; matte
  near-black, one warm amber glow, cream text, a big display serif. Dark is the identity;
  a light theme of the same system stays available.

## Evidence on Hand

- No customers, testimonials, ratings, usage counts, press or logos exist. None may be
  invented. RAK's price is not decided here; it must not be shown.
- Example apps (a bakery, a salon, a clinic, a club, a school, a shop) may be shown as
  labelled examples of what RAK can make. Their names and content are illustrative.
- No Privacy Policy or Terms pages exist in this app.

## Product Principles

1. Show the app being made, don't describe it: the person sees questions, choices and
   steps as they happen.
2. Say yes to the idea and plainly name only what can't be done yet.
3. Every claim is true of RAK today; examples say they are examples.
4. Phone first, and nothing a person must read is smaller or dimmer than it needs to be.

## Accessibility & Inclusion

- WCAG 2.1 AA: text contrast 4.5:1, targets of 44px or more, keyboard focus visible,
  reduced motion respected _(the brief's craft floor)_.
- Many visitors write in Hindi or another Indian language; text must survive scripts the
  display faces do not cover _(inferred)_.
