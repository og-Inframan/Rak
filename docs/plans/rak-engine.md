# rak-engine: the backend as a template

Most apps RAK builds are a CRUD backend under a different UI. So the backend
should not be code the builder writes. It should be one engine every app
runs, given one file, `backend/app.yaml`, that says the app's data, who may
do what, its status flows and its rules. The planner (Opus 5.5) writes that
file, and the builder writes the UI. Custom code is written only where the
app needs something the engine cannot say. That code is a hook, and it is
the exception.

This document is the week-1 test of that idea on a real customer's app:
Apni Dukaan, built by RAK for Sidhpura, Kasganj
(`Rakthesoftwarebuilder/apni-dukaan-sidhpura-s-bpx7z` at `60c7c19`).

## Week 1: the result

**All of Sidhpura's backend fits in an app.yaml, with no hook.** All 44 API
routes and the background job fit, and so does every rule of the Go code. The
engine runs that file on PocketBase, and 87 scripted checks pass, each
against what the Go code does. They cover the same totals, fees, stock,
refusals (in the same sentences), statuses, scopes and dashboard numbers.

| | Lines | |
|---|---:|---|
| Sidhpura's backend, written by the builder | 3,181 | Go app code, no tests (plus 551 of tests) |
| Its app.yaml | 464 | 411 without comments; about 6,000 tokens |
| The engine | 1,212 | written once, knows no app |

- The app.yaml: [`rak-engine/sidhpura.app.yaml`](rak-engine/sidhpura.app.yaml).
- The engine on PocketBase and the checks:
  [`experiments/rak-engine/`](../../experiments/rak-engine/).
- The 2,347 lines of the backend's platform code (RAK Kit sign-in and
  uploads, the admin guard, the web server, the migrator) are not counted.
  Every app already carries them, and the engine keeps them as built-ins.

### Every route, and what says it now

| What the Go code does | Routes | In app.yaml |
|---|---:|---|
| Health, the admin page's check, the upload ticket | 3 | built-ins (RAK Kit) |
| Shops, shopkeepers, products, delivery areas, contact details: list, create, update, delete, scoped by role | 16 | `collections` with `access` (row filters, a shopkeeper's 9 fields) |
| The catalog in one read | 1 | `views.catalog` |
| Profile, addresses, wishlist | 9 | `collections` owned by the customer, `limits`, `one_per_owner` |
| The customer's orders, one order, the admin's tabs | 4 | `access` per role, `filters` |
| Place an order (stock, fees, promise, shop hours, UPI, address) | 1 | `checkout`, a built-in |
| Status steps, mark paid, mark refunded, cancel (customer, shop), "Maine pay kar diya" | 6 | two `flows` on the order |
| Bill sent on WhatsApp, stock moved by a step | 2 | `actions` |
| The 30-minute UPI expiry (a goroutine each minute) | job | a timer in the flow: `after: 30m` |
| Dashboard (today's and the month's totals, low stock) | 1 | `reports.dashboard` |
| CSV export | 1 | `exports.orders` |
| **Hooks** | **0** | |

Placing an order is the one that needs a hook under plain CRUD: about 130
lines of Go (`orders.go`, `create`). It does not need one under a
`checkout` built-in, because every commerce app RAK builds places orders the
same way: lines copied from products, stock checked and taken in one order
and given back on cancel, fee rules, a human order code.

### What the engine must have, beyond CRUD

What Sidhpura needed that a plain CRUD generator (or PocketBase alone) does
not give. This is the engine's feature list.

1. **Roles from data, with a scope.** A shopkeeper is a `shopkeepers` row
   whose phone or email is theirs, and `me.scope.shop` is that row's shop.
   The owner comes from `ADMIN_STAFF`.
2. **What a role may write, field by field.** A shopkeeper changes their
   shop's hours, phone and UPI ID, never its name or address. The other
   fields keep their values, as `forShopkeeper` does.
3. **A profile made at first sign-in** (`customers` from the sign-in's name,
   phone and email).
4. **Rows a person owns**, with a limit (10 addresses) and one flagged row
   (the default address, the oldest taking over when it goes).
5. **Rules across fields** (MRP ≥ price; a village needs its name; pickup or
   delivery), as CEL, each with the sentence the person reads.
6. **Refs by key or name**: a product's category by its slug, an address's
   area by its name, an order's shop by its slug.
7. **Flows**: two on one order (`status`, `payment_status`). Each
   transition names who may take it, from where and when, and what it is
   given and sets. A history row is kept a step, entering a state can move
   the other flow (cancel turns a paid order to refund due), and a timer
   moves one by itself.
8. **Checkout**, as above.
9. **Views, reports, exports**: a read across collections, counts and sums
   in the app's time zone (today, this month), a CSV.
10. **Computed values** (`open_now` from the shop's hours, in Asia/Kolkata;
    `pack` from the category).

### What the test taught the format

Running the file found what reading it did not:

- **A person with two roles acts through the one that sees the record.**
  A shopkeeper is also a signed-in customer, and cancelling an order
  matched the customer's terms first. Now the engine picks the first role
  of the transition through which the person can see that order, so a
  shopkeeper cancels as the shop. This is the rule the planner must know.
- **A literal and an expression must look different.** In
  `set: { cancelled_by: customer }` the word `customer` is also a field of
  the order. In `set`, `default` and `initial`, a value is a literal unless
  it starts with `=`. Conditions (`check`, `when`, `where`, totals) are
  always expressions.
- **A ref to a keyed collection compares by its key**
  (`category == 'beverages'`, not by a record ID).
- **A copy of an empty ref is empty**: a pickup order's `address_text`.
- **A default fills a field the request did not send**, not only an empty
  one: a bool sent nowhere is not `false`.

### PocketBase: the verdict

PocketBase did what it was there for. It proved the model in days, and it
gave CRUD routes, sign-in and row rules for free. Its rules even kept a
shopkeeper to their own shop across a join, the check that mattered most
(`@collection.shopkeepers:m.email ?= … && @collection.shopkeepers:m.shop ?= shop`).

But it is not what to ship:

- **What matters is ours anyway.** Flows, checkout, roles from data,
  field-level writes, reports and timers are the 1,212 lines of
  `engine/lib.js`, on top of PocketBase, not in it.
- **Its rules are not CEL.** The prototype compiles three `where` shapes into
  PocketBase filters. Anything else would be a translator we own.
- **It is SQLite.** Every RAK app runs on Inframan's Postgres today: Free
  apps share one database, and backups, migrations and scale to zero are
  built around it. A PocketBase app is a pod with a disk, and only one
  replica.
- **Small mismatches**: PocketBase has no empty number (an MRP left out is 0),
  record IDs are random strings, and hooks run in a pool of JS runtimes
  that share nothing.

**Recommendation: build rak-engine in Go on Postgres**, keeping RAK Kit's
sign-in and uploads as they are. Use `cel-go` for the expressions, compiled
to SQL where they filter rows. Use the prototype's file format and its 87
checks as the engine's first test suite. PocketBase stays the reference for
the API's shape: CRUD routes per collection, rules as filters, realtime.

### Not covered by week 1

- **The frontend.** Sidhpura's pages call the Go routes, whose shapes differ
  from the engine's (`/api/catalog` versus `/api/engine/views/catalog`, a
  cart's `product_id` versus `product`). A new app's UI is written against
  the engine's typed client. An existing app needs its API client redone,
  or route aliases in the app.yaml.
- **Sign-in.** The test signs in by email and password; the engine keeps
  RAK Kit's phone code and Google. `ADMIN_PIN` is not in it.
- **Photos.** Uploads stay RAK Kit's, untested here.
- **Scale.** Reports and exports read rows into the engine. The Go engine
  compiles them to SQL, and stock is locked with `FOR UPDATE` in product
  order, as the Go code does.
- **Changing a live app's data.** An app.yaml that renames a field or
  changes a type needs a migration of rows already there. The prototype
  makes collections only once.
- **Live updates.** Sidhpura polls (order page, seller's list, every 30 s),
  which works unchanged. Pushing changes is later.

## Next

1. **The Go engine**: collections and access compiled to Postgres tables and
   SQL filters, CEL for expressions, flows, checkout, actions, views,
   reports, exports and timers, on RAK Kit. Its first suite is these 87
   checks, run against Sidhpura's app.yaml.
2. **A planner tool that checks an app.yaml** (`check_app_yaml`): the
   planner writes the file and the tool answers what is wrong, in sentences,
   before anything is built.
3. **A typed client** made from the app.yaml for the builder's UI.
4. **The second app, Shuddh Dairy**: its subscriptions and daily deliveries
   will say whether `checkout` and the timers are general, or Sidhpura's
   shape. Its hooks, if any, say where the escape hatch is needed.
5. **Hooks**: a function the app.yaml names (`hooks: { place_order: … }`),
   in TypeScript, run in a sandbox with the record and the engine's API.
   They come only once an app needs one: Sidhpura does not.
