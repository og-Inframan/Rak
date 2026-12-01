# The app.yaml format

An app's whole backend is one file, `backend/app.yaml`. rak-engine reads it
and runs everything it says: the database tables, who may do what, the
status flows, the checkout, the reports and the CSV exports, sign-in with
RAK Kit, photo uploads, and an admin at `/admin` drawn from the same file.
Nothing of the backend is written in code.

The UI calls the server only through the typed client made from the file
(`src/rak/engine.ts`, from `rak_engine_client`). Check the file with
`rak_check_app_yaml` (or `rak-engine check backend/app.yaml`) after every
change: it answers each problem with where it is and a sentence saying
what to do, and the server refuses to start on a file it would refuse.

Contents: [the file](#the-file) · [the rules every value
follows](#the-rules-every-value-follows) · [roles](#roles) ·
[collections](#collections) · [fields](#fields) · [access](#access) ·
[actions](#actions) · [flows](#flows) · [rows a step
makes](#rows-a-step-makes) · [checkout](#checkout) · [payments](#payments) · [views](#views) ·
[reports](#reports) · [exports](#exports) · [lookups](#lookups) ·
[accounts: partners, riders, staff](#accounts-partners-riders-staff) ·
[the admin](#the-admin) ·
[expressions](#expressions) · [what the engine
answers](#what-the-engine-answers) · [how rows are
stored](#how-rows-are-stored) · [example: a shop](#example-a-shop) ·
[example: a booking app](#example-a-booking-app) · [common
mistakes](#common-mistakes)

## The file

```yaml
# The smallest app: one collection anyone may read and the owner keeps.
app: notice-board
timezone: Asia/Kolkata
currency: INR

roles:
  owner:
    from: staff

collections:
  notices:
    fields:
      title: { type: text, required: "Give the notice a title.", max: 80 }
      body: { type: text, max: 2000 }
      pinned: { type: bool, default: false }
    order: [-pinned, -created_at]
    access:
      list: anyone
      get: anyone
      create: owner
      update: owner
      delete: owner
```

| Key | What | |
|---|---|---|
| `app` | the app's name | required: lower-case letters, digits and hyphens, starting with a letter |
| `timezone` | the app's time zone, as the IANA database names it | `Asia/Kolkata`; UTC where unset. `now.day`, `date()`, a report's today and an export's days are in it |
| `currency` | three letters | `INR`; money is rupees with paise |
| `auth` | how people sign in | `sign_in: [phone_otp, google]` (both where unset); `admin_pin: ADMIN_PIN`, the environment variable holding a PIN that opens `/admin` as the staff (unset: `ADMIN_PIN`) |
| `roles` | who a person is | [roles](#roles) |
| `lookups` | constant tables | [lookups](#lookups) |
| `collections` | the data and its rules | [collections](#collections) |
| `views` | reads across collections in one request | [views](#views) |
| `reports` | counts, sums and lists | [reports](#reports) |
| `exports` | CSV downloads | [exports](#exports) |
| `uploads` | who may upload photos | `uploads: { by: [owner, shopkeeper] }`; a photo field holds the upload's URL |
| `payments` | online payment | `payments: { provider: razorpay }`, which RAK writes as the owner connects Razorpay: [payments](#payments) |
| `hooks` | custom code | not built: leave it out (or `hooks: {}`) and say everything in the file |

No other key is taken: a key the format does not have is a problem, named,
with the key it may have meant.

## The rules every value follows

**Names.** A collection, field, role, flow, transition, action, view,
report, export, filter, computed value or total is lower-case letters,
digits and `_`, starting with a letter, 63 characters at most:
`order_items`, `is_open`. The engine keeps `id`, `created_at`,
`updated_at`, `<flow>_since`, and a profile's `user` for itself, and
`users` is RAK Kit's sign-ins: none of them is a name of yours.

**The `=` rule.** In `default`, `initial` and `set` a value is a literal
unless it is a string that starts with `=`, which makes it an expression:

- `cancelled_by: shop` sets the word `shop`, even where the row has a field
  `shop`;
- `cancel_reason: "=input.reason"` sets the reason sent;
- `whatsapp_bill_sent_at: "=now"` sets the moment; `default: now` would be
  the word "now".

Everything else that holds an expression is always one, with no `=`:
`check`, `when`, `where`, `keep_when`, `snapshot`, `computed`, `filters`,
`totals`, a report's `values`, a projection, an export's `columns`.

**Messages.** A sentence a person reads (a field's `message`, `required`,
`unique` and `taken_message`, a flow's or an action's `refused`, a rule's or a check's `message`,
`empty_message`, a limit's, a checkout's and an export range's sentences)
may hold `{expression}` pieces, worked out when it is shown, over what it
is about: the row (as the request would make it; `refused` and a check's
the row as it is), `input`, `me`, `now`; an export range's `from`, `to`,
`max_days` and `input`: `"{shop.name} is closed right now. Orders open
again at {shop.opens_at}."`, `"This order is already {status} and cannot
be cancelled."`. `{{` and `}}` are a brace. The app.yaml's sentence is
always the one shown; where it gives none the engine's is.

**Refs by key.** A collection with a single-field `key` (categories by
`slug`) is named by that key everywhere: a ref to it holds the key, an
expression compares it with the key (`category == 'beverages'`), a request
sends the key, and a path may name the row by it. A ref to any other
collection holds the row's id. A request may also name a ref by its id, or
by the field the ref's `by` says (`area: { type: ref, to: delivery_areas,
by: name }` takes "Sidhpura — Main Bazaar").

**Empty values.** A field left empty is `""` (text), `0` (a number), `false`
(a bool), or empty (a ref, a timestamp, an `optional` number). In an
expression `x == null` and `x == ""` are one test, a field of an empty ref
is empty (`address.area.name` of an order with no address), and the copy of
an empty ref is empty. A `default` fills a field the request did not send.

**Roles in a list.** Wherever roles are given (`by`, an access value, a
report's `only`) they may be one role, a list, or `"owner, shopkeeper"`.

## Roles

```yaml
app: roles-example
timezone: Asia/Kolkata

roles:
  owner:
    from: staff                    # ADMIN_STAFF: the owner's people
  shopkeeper:
    from: shopkeepers              # a shopkeepers row whose phone or email is theirs
    match: [phone, email]
    scope: { shop: shop }          # me.scope.shop is that row's shop
  customer:
    from: signed_in                # anyone signed in
    profile: customers             # their customers row, made at first sign-in

collections:
  shops:
    key: slug
    fields:
      slug: { type: slug, from: name }
      name: { type: text, required: true }
    access: { list: anyone, get: anyone, create: owner }
  shopkeepers:
    fields:
      shop: { type: ref, to: shops, on_delete: cascade }
      name: text
      phone: { type: phone, unique: "That number is already a shopkeeper." }
      email: { type: email }
    access: { list: owner, create: owner, delete: owner }
  customers:
    profile_of: users
    fields:
      name: { type: text, max: 80 }
      phone: { type: phone }
      email: { type: email }
    access:
      get: { customer: { where: "id == me.profile" } }
      update: { customer: { where: "id == me.profile", fields: [name] } }
```

- `from: staff`: the people in the `ADMIN_STAFF` setting (Google emails and
  Indian mobile numbers, separated by commas: `"asha@gmail.com (owner), +91
  98765 43210"`). Takes no `match`, `scope` or `profile`.
- `from: signed_in`: anyone signed in. `profile: <collection>` names their
  profile, a collection with `profile_of: users`: one row a person, made
  at their first sign-in from the sign-in's `name`, `phone` and `email`
  (fields of those names, where the profile has them; a value its checks
  refuse is left empty). `me.profile` is that row's id.
- `from: <collection>`: a person is the role while a row of that
  collection's `match` fields holds their phone or email (phone and email
  fields), or their RAK Kit user (a field of type `user`: the person who
  made the row, whatever their phone; Google sign-in gives none), and the
  role's `where`, a condition on that row, holds: `where: "role ==
  'delivery' && status == 'approved'"`. `scope: { <key>: <field> }` makes
  `me.scope.<key>` that row's field: a field of the row (a ref, or a key
  such as a slug), or `id`, the row's own id, where a ref to the
  collection holds its id (it has no single-field key; else scope to the
  key). [Accounts](#accounts-partners-riders-staff) puts them together.
- `anyone` (no sign-in needed: every person, signed in or not) and `system`
  (the engine itself: timers and effects) are always there; never declare
  them. `nobody` and `all` are words of access, not roles.
- A person has every role they match, in the file's order, then `anyone`.
  Where a step names several roles they act through the first, in the
  step's order, through which they can see the row: a shopkeeper who is
  also a customer cancels an order as the shop.
- A staff role (`from: staff`), and any role that may create, update or
  delete rows that are not its own (a shopkeeper's products), keeps the
  app: `/api/me` says `staff: true`, and the admin opens for it.

## Collections

A collection is a table: its rows, their fields and their rules.

| Key | What |
|---|---|
| `fields` | the columns: [fields](#fields). At least one |
| `key` | the field (or fields) that name a row in the app's words: `key: slug`, `key: [customer, product]` |
| `singleton` | `true`: one row only (the business's details), seeded or made once |
| `profile_of` | `users`: each row is a person's profile, made at first sign-in; it has a hidden `user` field |
| `owner` | `{ field: <ref to the profile>, is: me.profile }`, or `{ field: <a user field>, is: me.id }`: each row is the person's who made it, filled by the engine |
| `computed` | `name: expression`, worked out on every read, never stored |
| `rules` | `- { check: <expression>, message: <sentence> }`, checked on every create and update, in order |
| `limits` | `per_owner: { max: 10, message: "…" }`: the most rows a person may own (needs `owner`) |
| `access` | who may list, get, create, update and delete which rows: [access](#access) |
| `actions` | changes to a row that are not a flow's step: [actions](#actions) |
| `flows` | state machines on the row: [flows](#flows) |
| `checkout` | a row made from a cart: [checkout](#checkout) |
| `pay` | how a row is paid for online: [payments](#payments) |
| `filters` | `name: condition`, a list's named filters (`?filter=new`) |
| `order` | a list's default order: a field, or a list; `-` first for the other way (`-created_at`); `id` is the order rows were made in |
| `timestamps` | `true`: an `updated_at` beside `created_at` |
| `seed` | rows put in once, when the collection is empty at start |
| `empty_message` | `true`, or the sentence: an update that sends nothing to change is refused with it (`Nothing to change.` for `true`), and it is the sentence of an action's `empty_message: true`; unset, such an update changes nothing and answers the row |

**Every row has** `id` (a uuid, text) and `created_at`; with `timestamps:
true`, `updated_at`; each flow's state, named as the flow, and
`<flow>_since`, when it entered it; a checkout's totals.

**`key`.** A single field: unique, a ref to the collection holds it, and a
path names the row by it (`/api/c/categories/beverages`). Several fields:
unique together. A create that names a key a row already has answers that
row where it is the person's own or they may see it (adding a product to a
wishlist twice is one row); anyone else's is `409 That stylist and starts at
are taken.`

**`owner`.** The engine fills the field with `me.profile`. A role with a
profile sees and writes only its own rows; a role without one (staff) is
held only by its grants. With `is: me.id` the field is a user field (type
`user`), the RAK Kit user who made the row, and every `from: signed_in`
role, with a profile or not, sees and writes only its own rows: an
applicant reads their own request, whatever its status, and never
another's; staff and the roles from a collection are held by their
grants. A ref to an owned collection may say `owned:
true`: the row named must be the person's own (`That address is not
yours.`). A bool field with `one_per_owner: true` is set on one of a
person's rows: their first row has it, setting it on another takes it off
the rest, and the oldest takes it over when that row goes (a default
address).

**`computed`.** Read-only values of the row, with the row's fields, its
refs (`shop.open_now`), `now` and `lookups`:
`open_now: "is_open && now.time >= opens_at && now.time < closes_at"`.
They are in every answer, and an expression may read them; a list's
`where` or a named filter that reads one is worked out row by row.

**`rules`.** A rule reads the row as it will be (its fields, refs,
computed values, `me`, `now`): `mrp == null || mrp >= price`. A failed rule
is `400` with its message.

**`filters`.** Each is a condition on the row, as [access](#access)'s
`where` is: `new: "status == 'pending'"`, asked for as `?filter=new`.

**`seed`.** A list of rows, one row, or a table:

```yaml
app: seed-example
collections:
  categories:
    key: slug
    fields:
      slug: { type: slug }
      name: text
      position: int
    seed:
      columns: [slug, name, position]
      rows:
        - [beverages, Beverages, 1]
        - [snacks, Snacks, 2]
  business:
    singleton: true
    fields:
      phone: { type: phone }
    seed: { phone: "+918171516616" }
  products:
    fields:
      name: text
      category: { type: ref, to: categories }
    seed:
      - { name: Thums Up, category: beverages }
      - { name: Kurkure, category: snacks }
```

Seeds go in only while the collection holds no row, at the server's start,
in file order, checked as a create is (by the engine, with no access): a
ref names its row by its key or its `by`, and a flow's state may be given.

## Fields

A field is its type alone (`position: int`) or a map:

| Key | For | What |
|---|---|---|
| `type` | every field | one of the types below |
| `required` | every field | `true`, or the sentence when it is missing. Missing defaults to `Enter the <field>.` (`Choose the <field>.` for an enum or a ref) |
| `message` | every field | the sentence for any wrong value (and for a missing one, where `required` gives none) |
| `default` | every field but a `user` | a literal, or `"=expression"`: fills the field when a create does not send it |
| `unique` | every field | `true`, or the sentence: `That <field> is taken.` by default |
| `readonly` | every field | set at create, never changed by an update |
| `keep_when` | every field | an expression: the value is kept only while it holds, else emptied (`custom_label` only when `label == 'Other'`) |
| `min`, `max`, `min_exclusive` | `int`, `money` | bounds; `max` is also a text's length in characters |
| `optional` | `int`, `money` | may be empty, not 0 (an MRP not given) |
| `pattern` | text types | a regular expression the value must match: `'^\d{6}$'` |
| `normalize` | text types | `[upper, no_spaces]`, applied before the checks |
| `lower` | text types | lower-cased |
| `cut` | text types | the text is cut to this many characters, never refused for its length |
| `values` | `enum` | its values; `""` may be one |
| `from` | `slug` | the field it is made from at create: `from: name` makes "tanya-agency", "-2" on a clash |
| `max_tries` | a `slug` made `from` | how many slugs are tried, 1 to 1000 (1000 unset): "tanya-agency", "tanya-agency-2", … |
| `taken_message` | a `slug` made `from` | the sentence when every try is taken: the create is `409`, about the field it is made from (`Choose a different <from>.` unset) |
| `country` | `phone` | `IN`, the one known: `+91` and ten digits from 6–9 |
| `to` | `ref` | the collection it points to (never `users`: point to the profile) |
| `by` | `ref` | a field of `to` a request may name it by, beside its id or key |
| `on_delete` | `ref` | what deleting the row it names does to this one: `cascade` (deleted too), `set_null` (emptied), `refuse` (the delete is refused; the default) |
| `owned` | `ref` | the row named must be the person's own |
| `one_per_owner` | `bool` | one of a person's rows is flagged (above) |
| `snapshot` | a field of a checkout's collection | an expression copied in at checkout |
| `prefix`, `start` | `sequence` | `prefix: "AD-", start: 1001` |
| `length` | `random_digits` | 1 to 18 digits, 4 unset |

The types, what is stored, and what a request may send:

| Type | Stored as | Takes |
|---|---|---|
| `text` | text | any text, trimmed |
| `slug` | small letters, digits and hyphens | a slug, lower-cased; or made `from` another field |
| `phone` | `+91XXXXXXXXXX` | ten digits from 6–9, with spaces, `+91`, `91` or `0` before them |
| `email` | lower-cased | an email |
| `upi_id` | as sent | `name@bank` |
| `time_of_day` | `"HH:MM"` | `"07:00"` (`"7:00"` is `"07:00"`) |
| `enum` | one of `values` | one of them |
| `int` | a whole number | a number or its text |
| `money` | rupees with paise, rounded to two places | a number |
| `bool` | true or false | true, false, or their text |
| `timestamp` | a moment, in UTC | RFC 3339 (`2026-11-28T09:30:00+05:30`); a time with no zone is UTC |
| `photo` | the upload's URL | RAK Kit's upload address |
| `ref` | the target's key, else its id | the target's id, key, or `by` field |
| `sequence` | `prefix` and a running number | nothing: the engine makes it (`AD-1001`, `AD-1002`, …) |
| `random_digits` | `length` digits | nothing: made at create (a delivery code); shown only to the person whose profile (or user field) the row names |
| `user` | the RAK Kit user's id, as text | nothing: the person who made the row (`me.id`), filled at create and never changed; empty for the engine and the admin PIN. A role may be matched by it (`match: [user]`), and a collection owned by it (`owner: { field: user, is: me.id }`) |

An unknown type is named with the one meant: `decimal` is `money`,
`datetime` is `timestamp`, `string` is `text`.

**A slug made `from` a field** is the first of "tanya-agency",
"tanya-agency-2", … that no row holds, trying `max_tries` of them; past
them the create is `409` with `taken_message`, its `field` the one it is
made from, so a form shows it under the name:

```yaml
app: slug-example
roles:
  owner: { from: staff }
collections:
  shops:
    fields:
      slug: { type: slug, from: name, unique: true, max_tries: 50, taken_message: "Choose a different name for the shop." }
      name: { type: text, required: "Enter the shop's name.", max: 80 }
    access: { list: anyone, get: anyone, create: owner }
```

## Access

Who may do what is the collection's `access`, one entry an operation:
`list`, `get`, `create`, `update`, `delete`. An operation not given is no
one's but the engine's.

```yaml
app: access-example
roles:
  owner: { from: staff }
  shopkeeper:
    from: shopkeepers
    match: [phone]
    scope: { shop: shop }
collections:
  shops:
    empty_message: "Change something about {name} first."   # an update that sends nothing it may change
    fields: { name: text, phone: phone, hours: text }
    access:
      list: anyone                           # a role alone: all its rows
      get: anyone
      create: owner
      update:
        owner: all                           # all its rows, every field
        shopkeeper:                          # the rows where holds, these fields
          where: "id == me.scope.shop"
          fields: [phone, hours]
      delete: nobody
  shopkeepers:
    fields:
      shop: { type: ref, to: shops }
      phone: { type: phone, required: true }
    access: { list: owner, create: owner, delete: owner }
  products:
    fields:
      shop: { type: ref, to: shops }
      name: text
      active: { type: bool, default: true }
    access:
      list:
        anyone: { where: active, order: name, limit: 100 }
        "owner, shopkeeper": all
      get: { anyone: { where: active } }
      create: { owner: all, shopkeeper: { where: "shop == me.scope.shop" } }
      update: { owner: all, shopkeeper: { where: "shop == me.scope.shop" } }
      delete: { owner: all, shopkeeper: { where: "shop == me.scope.shop" } }
```

An entry is `nobody`, a role, roles (`[owner, shopkeeper]` or `"owner,
shopkeeper"`), or a map of roles to their terms: `all` (or nothing), or a
map of

- `where`: a condition on the row: the rows the role may do it to. For
  `create` it is checked on the new row. For `list`, `get`, `update` and
  `delete`, write one the database works out: the row's own fields
  compared with constants (`me`, `now`, `input` and literals):
  `shop == me.scope.shop`, `customer == me.profile`, `status in ['new',
  'paid']`, `is_active`. One that reads a ref's fields (`shop.open_now`), a
  computed value or a list of rows is worked out row by row, reading every
  row of the collection: keep that off a collection that grows.
- `fields`: `update` only: the fields the role may change. The others it
  sends keep their values; they are not refused. An update that sends none
  of the fields the person may change answers the row as it is, unless the
  collection says `empty_message`: then it is a `400` with its sentence
  (`Nothing to change.` for `true`). A `null` sends one, emptying it (a
  number emptied is 0, refused where its bounds refuse 0).
- `order`, `limit` (1 to 200): `list` only: the role's order and page size.
- `by`: `get`, `update` and `delete`: a field the row may be named by in
  the path, beside its id (`by: order_code`: `/api/c/orders/AD-1001`).

A person holds an operation where any of their roles' terms hold. An update
must leave the row one its terms hold (a shopkeeper's product does not move
to another shop). A row the person may not see is `404 That was not found.`;
one they may see and not change is `403 You may not do that.`; someone not
signed in is `403 Sign in first.`.

Two more keys of `access`:

- `via: <ref field>`: the rows are read only with the row the ref points to,
  under that row's `get`, and written only by the engine: a checkout's
  lines, a flow's history. A `via` collection has no access of its own.
- `expand: [...]`: refs and collections that refer to this one, read into
  each row of a get's, a list's and a step's answer: an order with its
  `shop`, its `order_items` and its `order_events`, each under its own
  access.

## Actions

A change to a row that is not a flow's step: "bill sent", stock moved by a
step, a list's quick edit.

```yaml
app: actions-example
roles:
  owner: { from: staff }
collections:
  products:
    fields:
      name: text
      price: { type: money, min_exclusive: 0, message: "Enter a price above ₹0." }
      mrp: { type: money, optional: true }
      stock_count: { type: int, min: 0, default: 0 }
      photo_checked_at: { type: timestamp, optional: true }
    rules:
      - check: "mrp == null || mrp >= price"
        message: "The MRP cannot be less than the price."
    access: { list: anyone, get: anyone, create: owner, update: owner }
    actions:
      adjust_stock:
        by: owner
        input: { delta: { type: int, min: -1000, max: 1000, required: true } }
        set: { stock_count: "=math.greatest(0, stock_count + input.delta)" }
      photo_checked:
        by: owner
        set: { photo_checked_at: "=now" }
      quick_change:                            # the list's quick edit, in its own words
        by: owner
        input:
          price: { type: money, optional: true }
          stock_count: { type: int, optional: true, min: 0 }
        empty_message: "Nothing to change."    # sent neither: 400
        checks:
          - check: "input.price == null || input.price > 0"
            message: "Price 0 se zyada hona chahiye."
          - check: "input.price == null || mrp == null || input.price <= mrp"
            message: "Price MRP se zyada nahi ho sakta."
        set:
          price: "=input.price == null ? price : input.price"
          stock_count: "=input.stock_count == null ? stock_count : input.stock_count"
```

`by` is who may take it (on a row they can see); `input` is what it is
sent, checked as fields are (an input may take a collection field's
definition: `utr: { field: upi_reference, optional: true }`); `set` is what
it changes, by the `=` rule, an expression reading the row, `input`, `me`
and `now`. `POST /api/c/<collection>/<id>/actions/<action>` answers the
row. In order:

1. `when`, a condition on the row as it is (and `me`, `now`): where it does
   not hold the action is not possible now, `409` with `refused` (`That is
   not possible now.` unset; its `{pieces}` read the row), and a row's
   `_can.actions` does not offer it. The row is locked first, so of two
   people taking it at once the second reads what the first left.
2. `empty_message` (`true`, or the sentence): a request that sends none of
   the action's input (nothing, `null` or blank text for each) is `400`
   with the sentence, else the collection's `empty_message`, else
   `Nothing to change.`. An action without it is taken with what was sent,
   its input empty where nothing was.
3. The input, each field's own checks: `400` with its sentence and `field`.
4. `checks`: `{check, message}` in order, over the row as it is, `input`,
   `me` and `now`: the first that does not hold is `400` with its message.
   So an action says what the form says in other words (above: the quick
   edit's sentences, the form keeping `Enter a price above ₹0.` and the
   rule's).
5. `create`: the rows it makes in other collections ([rows a step
   makes](#rows-a-step-makes)).
6. `set`, then the row's rules, on the row as it will be.

`when` is what the row's state allows (`409`, as a flow's `from` and
`when`); `checks` are what was sent (`400`):

```yaml
app: when-example
roles:
  owner: { from: staff }
collections:
  tables:
    fields:
      name: { type: text, required: true }
      occupied: { type: bool, default: false }
      seated_at: { type: timestamp, optional: true }
    access: { list: anyone, get: anyone, create: owner, update: owner }
    actions:
      seat:
        by: owner
        when: "!occupied"
        refused: "{name} is taken."            # 409; _can offers seat only while it is free
        set: { occupied: true, seated_at: "=now" }
      free:
        by: owner
        when: "occupied"
        refused: "{name} is free already."
        set: { occupied: false }
```

## Flows

A flow is a state machine on a row. Its state is a column named as the
flow, and `<flow>_since` says when it entered it. Only a flow's steps move
it: never a `set`, a create or an update. The engine adds both columns, so
a collection declares no field of a flow's name: a `status` field beside a
`status` flow is refused, as the tables cannot hold both.

```yaml
app: flows-example
timezone: Asia/Kolkata
roles:
  owner: { from: staff }
  customer: { from: signed_in, profile: customers }
collections:
  customers:
    profile_of: users
    fields: { name: text }
  orders:
    owner: { field: customer, is: me.profile }
    fields:
      customer: { type: ref, to: customers }
      item: { type: text, required: true }
      payment_method: { type: enum, values: [cod, upi], required: true }
      cancelled_by: { type: enum, values: ["", customer, shop, system], default: "" }
      cancel_reason: { type: text, max: 200 }
      delivery_otp: { type: random_digits, length: 4 }   # the customer reads it, the shop asks for it
    access:
      list: [customer, owner]
      get: [customer, owner]
      create: customer
      expand: [order_events]
    flows:
      status:
        initial: pending
        history: order_events                    # a row a step
        refused: "This order cannot move to that status now."
        transitions:
          confirm: { from: pending, to: confirmed, by: owner }
          deliver:
            from: confirmed
            to: delivered
            by: owner
            input: { otp: { type: text, required: "Enter the customer's 4-digit OTP." } }
            checks:                              # what is sent: 400, apart from from and when (409)
              - check: "input.otp == delivery_otp"
                message: "Customer ka 4 ank ka OTP galat hai."
          cancel:
            to: cancelled
            by:
              customer:
                from: [pending, confirmed]
                refused: "This order is already {status} and can no longer be cancelled. Please call the shop."
                set: { cancelled_by: customer, cancel_reason: "Cancelled by customer" }
              owner:
                from: [pending, confirmed]
                input: { reason: { type: text, required: "Write a reason for cancelling.", cut: 200 } }
                set: { cancelled_by: shop, cancel_reason: "=input.reason" }
              system:
                from: pending
                after: 30m                       # in pending this long
                when: "payment_method == 'upi' && payment_status == 'upi_pending'"
                set: { cancelled_by: system, cancel_reason: "UPI payment not received in 30 minutes" }
        on_enter:
          cancelled:
            - transition: { flow: payment_status, to: refund_due, when: "payment_status == 'paid'" }
      payment_status:
        initial: "=payment_method == 'upi' ? 'upi_pending' : 'cod_due'"
        transitions:
          mark_paid: { from: upi_pending, to: paid, by: owner, when: "status != 'cancelled'" }
          refund_due: { from: paid, to: refund_due, by: system }
          refunded: { from: refund_due, to: refunded, by: owner }
  order_events:
    fields:
      order: { type: ref, to: orders, on_delete: cascade }
      status: { type: text }
      at: { type: timestamp, default: "=now" }
      by: { type: text }
    access: { via: order }
```

| Key | What |
|---|---|
| `initial` | the state a row starts in: a word, or `"=expression"` over the new row |
| `history` | a collection that gets a row each step (and at create): it has a ref to this collection, `status` (text) and `at` (a timestamp, `default: "=now"`); where it has them, also `flow`, `by` (the role), `by_user` and `by_name` |
| `refused` | the sentence when a step is not possible now (its `from` or `when` does not hold): `That is not possible now.` where none is given. Its `{pieces}` read the row as it is: `"This order is already {status}."` |
| `transitions` | the steps, by name |
| `on_enter` | `<state>: [effects]`: what entering a state does |

A transition: `to` (the state it goes to), `by` (who may take it), `from`
(the states it starts from; none is any), `when` (a condition on the row
and `input`), `refused` (its own sentence), `input` (fields it is sent),
`checks` (`{check, message}` over the row and `input`, as an action's),
`create` (rows it makes in other collections: [rows a step
makes](#rows-a-step-makes)), `set` (fields it changes, by the `=` rule) and
`after` (a timer, below). Where `by` is a map of roles to terms, each
role's terms take the transition's own `from`, `when`, `refused`, `input`,
`checks`, `create`, `set` and `after` where they give none (`checks: []`
and `create: {}` are none of the transition's),
and a person acts through the first role of the map (in its order) that
they have and through which they see the row.

- A step a person's roles do not hold is `403 You may not do that.`; one
  whose `from` or `when` does not hold is `409` with the `refused`
  sentence; an input that is wrong is `400` with its field's sentence;
  then `checks`, in order: the first that does not hold is `400` with its
  message (a wrong delivery code is a mistake in what was sent, not a step
  that is not possible). `_can` offers a step whose `from` and `when` hold;
  its checks are checked when it is taken. The system sends nothing, so its
  terms take no checks: a condition on the row is `when`.
- **Timers**: terms `by: system` with `after: 30m` (or `2h`, `1d`, `1d12h`)
  and `from`: the engine takes the step once a row has been in its `from`
  state that long (from `<flow>_since`) and `when` holds. Timers run every
  minute, once across the app's replicas. A timer is always `system`'s
  alone: give it terms of its own.
- **Effects** (`on_enter`): `release_stock` gives back the stock the
  checkout took; `transition: { flow, to, when }` moves another flow of the
  row to `to`, as the system, where `when` holds and that flow has a step by
  `system` to `to` from where it is.
- The states are the words the file names: the flow's `initial` and each
  step's `from` and `to`; a state no step goes to and the flow does not
  start in is a problem.
- `POST /api/c/<collection>/<id>/flows/<flow>/<transition>` with the input
  as its body answers the row. Each row's `_can.transitions` says which
  steps the person may take now (`"status.cancel"`).

## Rows a step makes

An action, a transition or a role's terms of one may make rows in other
collections as it is taken, in its transaction: approving a shopkeeper's
request makes their shop and links the request to it, or links the shop
they already keep.

```yaml
app: creates-example
timezone: Asia/Kolkata
roles:
  owner: { from: staff }
  applicant: { from: signed_in }
collections:
  shops:
    fields:
      slug: { type: slug, from: name, unique: true, taken_message: "Choose a different name for the shop." }
      name: { type: text, required: "Enter the shop's name.", max: 80 }
      is_open: { type: bool, default: true }
      opens_at: { type: time_of_day, default: "07:00" }
      closes_at: { type: time_of_day, default: "22:00" }
    access: { list: anyone, get: anyone, create: owner }
  shop_requests:
    owner: { field: user, is: me.id }
    fields:
      user: { type: user }
      shop: { type: ref, to: shops, optional: true }      # the shop they keep, where it is there
      shop_name: { type: text, max: 80 }                   # else the one to make
    rules:
      - check: "shop != null || shop_name != ''"
        message: "Name your shop, or choose the shop you keep."
    flows:
      status:
        initial: pending
        refused: "This request is already {status}."
        transitions:
          approve:
            from: pending
            to: approved
            by: owner
            input:
              shop: { type: ref, to: shops, optional: true }  # the owner links this one instead
            create:
              new_shop:                                    # made closed, 07:00–22:00, its slug from its name
                into: shops
                when: "input.shop == null && shop == null"
                set: { name: "=shop_name", is_open: false, opens_at: "07:00", closes_at: "22:00" }
            set:
              shop: "=input.shop != null ? input.shop : (created.new_shop != null ? created.new_shop : shop)"
    access: { list: [applicant, owner], get: [applicant, owner], create: applicant }
```

`create` is a map of names to `{into, when, set}`, made in order, after the
step's input and `checks` and before its `set`:

- `into` is the collection; `when`, a condition over the step's row as it
  is, `input`, `me`, `now` and the creates before it: where it does not
  hold that row is not made (none: always).
- `set` is the new row's fields, by the `=` rule, over the same. The row
  is made as any create makes one: each field checked and normalized as a
  request's (required, bounds, patterns, enums, a ref naming a row that is
  there), defaults, a slug made `from` a field (with its `max_tries` and
  `taken_message`), sequences and random digits, a user field and an owner
  field as the person taking the step, each flow's first state and its
  history, `keep_when`, its rules, uniques and limits; whatever the
  person's own access to `into`: the step is theirs, and what it makes is
  the step's.
- `created.<name>` is the row made: a ref to it (it compares by its key or
  id, and `created.new_shop.slug` reads its fields), empty where its `when`
  did not hold. The step's `set` reads it (`shop: "=created.new_shop"`
  links the row to it), and so do the creates after it.
- Linking a row that is there, or making one, is a condition each way: the
  create's `when`, and the `set`'s `?:` (above).
- A refusal of a row made is the step's: its field's sentence (`400`, its
  `field` the made row's), a rule's (`400`), a unique value or a slug past
  its tries (`409`); and nothing of the step is kept, as with any refusal
  after it.
- `set` never names a flow's state (the flow's `initial` is), a sequence,
  random digits, a user field, the owner field or a snapshot; it gives
  every required field that has no default (the check names one it
  lacks). A profile is made at sign-in, never by a step.
- The schema's action and transition say `creates`: the collections they
  make a row in.

## Checkout

A row made from a cart in one transaction, as a shop places an order: the
lines copied from products, stock checked and taken (given back by
`release_stock`), the totals, the checks, an order code.

```yaml
app: checkout-example
timezone: Asia/Kolkata
roles:
  customer: { from: signed_in, profile: customers }
collections:
  customers:
    profile_of: users
    fields: { name: text }
  products:
    fields:
      name: { type: text, required: true }
      price: { type: money, min_exclusive: 0 }
      stock_count: { type: int, min: 0, default: 0 }
      active: { type: bool, default: true }
    access: { list: anyone, get: anyone }
  orders:
    owner: { field: customer, is: me.profile }
    fields:
      order_code: { type: sequence, prefix: "OR-", start: 1001 }
      customer: { type: ref, to: customers }
      customer_name: { type: text, required: "Please tell us your name." }
      fulfilment: { type: enum, values: [delivery, pickup], required: true }
      promise_min: int
    checkout:
      by: customer
      lines:
        into: order_items                 # a row a line
        product: products
        merge_same: true                  # the same product twice is one line
        max_qty: 20
        snapshot: [name, price]           # copied onto the line
        unavailable: "An item in your cart is no longer available."
      stock:
        field: products.stock_count       # checked, locked and taken
        short: "Sorry, {list}. Please update your cart."
        short_item: "{qty_left == 0 ? name + ' is out of stock' : 'only ' + string(qty_left) + ' of ' + name + ' left'}"
      require:
        - check: "items.size() > 0"
          message: "Your cart is empty."
      totals:
        items_total: "lines.map(l, l.price * l.qty).sum()"
        delivery_fee: "fulfilment == 'pickup' || items_total >= 100 ? 0 : 20"
        grand_total: "items_total + delivery_fee"
      set:
        promise_min: "=fulfilment == 'pickup' ? 10 : 20"
      answer: [order_code, grand_total]
    flows:
      status:
        initial: pending
        transitions:
          cancel: { from: pending, to: cancelled, by: customer }
        on_enter:
          cancelled: [release_stock]
    access: { list: customer, get: customer, expand: [order_items] }
  order_items:
    fields:
      order: { type: ref, to: orders, on_delete: cascade }
      product: { type: ref, to: products, on_delete: set_null }
      name: text
      price: money
      quantity: { type: int, min: 1 }
    access: { via: order }
```

`POST /api/c/orders/checkout` is sent the order's own fields (those
nothing else sets: no flow, `set`, sequence, snapshot, random digits or
owner field) and `items: [{ product: <id or key>, qty: 2 }]`. It answers
`201` with the row's `id` and the `answer` fields. In order:

1. the order's fields, checked as a create's;
2. the lines, in the cart's order: the same product twice merged
   (`merge_same`), each at most `max_qty`, each product locked, there, seen
   by the person (its `get`) and, with `same_shop: shop`, of the order's
   shop, else the `unavailable` sentence (`invalid` for a line that is not
   `{product, qty}`);
3. `require`, in order (each `{check, message}`), with `items` and `lines`
   (each line's `product`, `qty`, the `snapshot` fields and `qty_left`, the
   stock before it);
4. the stock (`stock.field` is `<products>.<int field>`): every short line
   named (`short_item`, with `name`, `qty` and `qty_left`, joined into
   `short`'s `{list}`), else taken;
5. `totals` in order, each reading the ones before (each is a money column
   of the order); `set`; the snapshots (`snapshot:` fields of the order, an
   expression over it: `address_text`); the sequence and random digits;
   each flow's first state;
6. the order, its lines (`lines.into`: a ref to the order, a ref to the
   product, an int `quantity`, and each `snapshot` field) and each flow's
   first history row.

## Payments

An app takes payment online through Razorpay, on its owner's own Razorpay
account: a customer pays an order with UPI, a card, netbanking or a
wallet on Razorpay's own payment page (Checkout), and the order's flow
moves when the money comes. Nothing of it is written in code, and no key
is ever in the file: the owner connects their Razorpay account on RAK's
project page, and RAK then writes `payments:` and puts the keys in the
server's settings.

```yaml
# Online payments: orders paid through Razorpay, on the owner's own account.
app: payments-example
timezone: Asia/Kolkata
currency: INR

roles:
  owner: { from: staff }
  customer: { from: signed_in, profile: customers }

payments:
  provider: razorpay

collections:
  customers:
    profile_of: users
    fields: { name: text }
  products:
    fields:
      name: { type: text, required: true }
      price: { type: money, min_exclusive: 0 }
    access: { list: anyone, get: anyone, create: owner, update: owner }
  orders:
    owner: { field: customer, is: me.profile }
    fields:
      order_code: { type: sequence, prefix: "OR-", start: 1001 }
      customer: { type: ref, to: customers }
      payment_method: { type: enum, values: [online, cod], required: "Choose how you pay." }
    checkout:
      by: customer
      lines:
        into: order_items
        product: products
        snapshot: [name, price]
      require:
        - check: "items.size() > 0"
          message: "Your cart is empty."
      totals:
        grand_total: "lines.map(l, l.price * l.qty).sum()"
      answer: [order_code, grand_total]
    pay:
      by: customer
      amount: grand_total
      when: "payment_status == 'awaiting_payment' || payment_status == 'payment_failed'"
      refused: "Order {order_code} is {payment_status}: it is not paid online now."
      flow: payment_status
      paid: paid
      failed: payment_failed
      refund: refund
      description: "Order {order_code}"
    flows:
      payment_status:
        initial: "=payment_method == 'online' ? 'awaiting_payment' : 'cod_due'"
        transitions:
          online_paid: { from: [awaiting_payment, payment_failed], to: paid, by: system }
          online_failed: { from: awaiting_payment, to: payment_failed, by: system }
          cod_paid: { from: cod_due, to: paid, by: owner }
          refund: { from: paid, to: refunded, by: owner }
          refunded_elsewhere: { from: paid, to: refunded, by: system }
    access: { list: [customer, owner], get: [customer, owner], expand: [order_items] }
  order_items:
    fields:
      order: { type: ref, to: orders, on_delete: cascade }
      product: { type: ref, to: products, on_delete: set_null }
      name: text
      price: money
      quantity: { type: int, min: 1 }
    access: { via: order }
```

**`payments:`** (`provider: razorpay`, the one provider there is) turns
online payment on. RAK writes it, and takes it out, as the owner
connects or disconnects Razorpay: leave it as it is, and never write it
yourself. Without it, or without the keys, the app runs as it is and
offers no online payment: `GET /api/_payments` says `enabled: false`
and why (`reason`: `not_declared`, `not_connected`), so a page offers
cash or a UPI QR instead. Its `mode` is `test` (Razorpay's test keys,
no money moves) or `live`.

**A collection's `pay:`** says what is paid for online and what the money
moves:

| Key | What |
|---|---|
| `by` | who pays a row they can see (the checkout's `by` where unset); never `anyone` |
| `amount` | an expression over the row, in rupees: what is paid (`grand_total`). The server works it out at each payment; a person never sends it |
| `when` | a condition on the row: it may be paid now (else `409` with `refused`) |
| `refused` | the sentence where `when` does not hold, with `{pieces}` over the row |
| `flow` | the flow a payment moves (`payment_status`) |
| `paid` | the state the engine takes `flow` to, as the system, once the money came: the flow has a step to it `by: system` from where a row waits |
| `failed` | the state a failed try takes it to, likewise (optional); the row may be paid again where `when` still holds |
| `refund` | a step of `flow`, a person's (`by: owner`): taking it refunds the row's online payment in full first, then moves the row as any step does (optional) |
| `description` | what Razorpay's page says it is for, a template over the row (`Order {order_code}`) |

How a payment goes:

1. `POST /api/c/<collection>/<id>/pay` (a person of `by`, on a row they
   can see, where `when` holds) answers what Checkout is opened with:
   `{provider, mode, key_id, order_id, amount, currency, name,
   description, prefill}`, the amount in paise. A row with an order of
   that amount not paid yet is given the same order, so two tabs pay one.
2. Checkout is opened with it, and hands back `{razorpay_order_id,
   razorpay_payment_id, razorpay_signature}`.
3. `POST /api/c/<collection>/<id>/pay/verify` with that answer: the
   signature is checked, the payment read back from Razorpay (captured
   where it is only authorized), and the row's `flow` taken to `paid`. It
   answers the row.
4. Razorpay's webhook, `POST /api/payments/razorpay/webhook`, says the
   same where the page was closed before step 3 (`payment.captured`,
   `order.paid`), and `payment.failed` and `refund.processed`; the owner
   gives its address to Razorpay's dashboard (RAK's project page shows
   it). Each is checked by its `X-Razorpay-Signature`, and an event told
   twice changes nothing.

The typed client does all of it: `api.<collection>.pay.online(id)`
loads Razorpay's Checkout, opens it and answers the row once the server
has the payment (an `EngineError` of code `payment_cancelled` where the
person closed it, its message saying why a try failed);
`api.paymentsStatus()` is `GET /api/_payments`. Show a "Pay online"
button only where `enabled` is true and the row's state waits for
payment, and keep cash or a UPI QR beside it where the app had them.

Write no payment code: no Razorpay call, key, signature check or
webhook of your own. A refund made from Razorpay's dashboard moves the
row too, by a `by: system` step to the refund's state where the flow has
one (`refunded_elsewhere` above). The refund step refunds the whole
payment; a part refund is made from Razorpay's dashboard.

## Views

One read across collections, for the pages' first load.

```yaml
app: views-example
collections:
  categories:
    key: slug
    fields: { slug: slug, name: text, position: int }
  shops:
    fields: { slug: slug, name: text }
  products:
    fields:
      shop: { type: ref, to: shops }
      name: text
      category: { type: ref, to: categories }
      price: money
      active: { type: bool, default: true }
views:
  catalog:
    by: anyone
    include:
      categories: { order: position }
      shops: {}
      products:
        where: active
        order: name
        fields: [id, shop.slug as shop, name, category, price]
```

`by` is who may read it; `include` names each collection with its `where`,
`order` and `fields` (none: every field, computed value and `_can`). A
field is a path (`name`, `shop.slug`, named for its last part) or
`<expression> as <name>`, or `fields` is a map of names to expressions.
**A view's rows are its `where`'s, not the collection's own access**: it
answers every row its `where` holds to anyone in its `by`. `GET
/api/views/catalog` answers `{"categories": [...], "shops": [...],
"products": [...]}`.

## Reports

Counts, sums and lists, for a dashboard.

```yaml
app: reports-example
timezone: Asia/Kolkata
roles:
  owner: { from: staff }
  shopkeeper: { from: shopkeepers, match: [phone], scope: { shop: shop } }
collections:
  shops:
    fields: { name: text }
  shopkeepers:
    fields: { shop: { type: ref, to: shops }, phone: phone }
  products:
    fields:
      shop: { type: ref, to: shops }
      name: text
      stock_count: int
  orders:
    fields:
      shop: { type: ref, to: shops }
      total: money
    flows:
      status:
        initial: pending
        transitions:
          deliver: { from: pending, to: delivered, by: [owner, shopkeeper] }
reports:
  dashboard:
    by: [owner, shopkeeper]
    scope:
      shopkeeper: "shop == me.scope.shop"
      owner: "input.shop == null || shop == input.shop"
    values:
      today_orders: "orders.filter(o, o.created_at >= now.day).size()"
      month_sales: "orders.filter(o, o.created_at >= now.month && o.status == 'delivered').map(o, o.total).sum()"
    lists:
      low_stock:
        from: products
        where: "stock_count <= 5"
        order: [stock_count, name]
        limit: 50
        fields: [id, name, shop.name as shop, stock_count]
      shops:
        only: owner
        from: shops
        order: name
        fields:
          name: name
          orders_today: "orders.filter(o, o.shop == record.id && o.created_at >= now.day).size()"
```

- `values`: `name: expression` over the collections, each by its name (a
  list of its rows): `orders.filter(o, …).size()`, `….map(o, o.total).sum()`.
- `lists`: `from` a collection, with `where`, `order`, `limit`, `fields`
  (as a view's; a field's expression may read `record`, the row, and every
  collection by its name), and `only: <role>` for a list given to that role
  alone.
- `scope`: `<role>: condition`: the rows of every collection the report
  reads, for that role, where the collection has the columns it names
  (`shop == me.scope.shop` keeps a shopkeeper's orders and products, and
  reads `shops` whole). `input` is the query (`?shop=…`): `input.shop ==
  null` when it is not sent. **A report's rows are its scope's, not the
  collections' access.**
- `GET /api/reports/dashboard?shop=…` answers one object: each value and
  each list by its name.

## Exports

A CSV download.

```yaml
app: exports-example
timezone: Asia/Kolkata
roles:
  owner: { from: staff }
collections:
  orders:
    fields:
      order_code: { type: sequence, prefix: "AD-" }
      customer_name: text
      grand_total: money
    access: { list: owner }
  order_items:
    fields:
      order: { type: ref, to: orders }
      name: text
      quantity: int
exports:
  orders:
    from: orders
    by: owner
    range:
      field: created_at
      max_days: 366
      message: "Choose a from and a to date, the first not after the second."
      too_long: "Choose a range of one year or less, not {from} to {to}."
    format: csv
    file: "orders-{from}-to-{to}.csv"
    columns:
      Order ID: order_code
      Date: "date(created_at)"
      Time: "time(created_at)"
      Customer: customer_name
      Items: "order_items.map(i, string(i.quantity) + ' x ' + i.name).join('; ')"
      Total: grand_total
```

`GET /api/exports/orders?from=2026-11-01&to=2026-11-30` downloads the rows
whose `range.field` (a timestamp, `created_at` or `updated_at`) falls from
the start of `from` to the end of `to`, days in the app's zone. A day
missing or unreadable, or `from` after `to`, is refused with `message`
("Choose a from and a to date, the first not after the second." unset); a
range longer than `max_days` (366 unset) with `too_long` ("Choose a range
of 92 days or less.", or "of one year or less." at 365 and 366, unset),
each `400`, about `to` (or `from` where it is unreadable); their `{pieces}`
read `from` and `to` as sent, `max_days` and `input`. `columns` are `Header: expression`,
in order, over the row; `scope` is a report's; `file` may hold `{from}` and
`{to}`. Money is written with two decimals.

## Lookups

Constant tables an expression reads as `lookups.<name>`, kept in the
file's order.

```yaml
app: lookups-example
lookups:
  category_keywords:
    drinks: [cold drink, coke, juice, water]
    snacks: [biscuit, chips, namkeen]
  fees: { small_order: 20, free_above: 100 }
collections:
  products:
    fields:
      name: { type: text, required: true }
      category: { type: text, default: "=keyword_match(name, lookups.category_keywords, 'other')" }
      fee: { type: money, default: "=lookups.fees.small_order" }
```

`keyword_match(text, table, fallback)` is the first key of `table` one of
whose words (or runs of words) is a whole word of `text`, lower-cased:
`keyword_match('Coke 750 ml', lookups.category_keywords, 'other')` is
`drinks`.

## Accounts: partners, riders, staff

People who sign in, apply, and are given a role by a row of the app's
that names them: partners and riders, a shop's staff, applicants. One
example says each part; the whole portal Apni Dukaan's partner.go runs
(shopkeepers and delivery partners, an approval that makes or links a
shop, COD cash today, a delivery board) is `testdata/partners.app.yaml`.

```yaml
app: riders-example
timezone: Asia/Kolkata
currency: INR
roles:
  owner: { from: staff }
  rider:
    from: rider_accounts
    match: [user]                          # the RAK Kit user who applied: a Google sign-in has no phone
    where: "status == 'approved'"          # a pending or rejected applicant is no rider
    scope: { rider: id }                   # me.scope.rider: their own row's id
  member: { from: signed_in }              # anyone signed in, a rider or not
collections:
  rider_accounts:
    owner: { field: user, is: me.id }      # a member's rows are their own alone
    fields:
      user: { type: user, unique: "You have already applied." }
      name: { type: text, required: "Enter your name.", max: 80 }
      phone: { type: text, max: 20 }       # typed into the form: not how they sign in
      reject_reason: { type: text, max: 200 }
    flows:
      status:
        initial: pending
        refused: "This request is already {status}."
        transitions:
          approve: { from: pending, to: approved, by: owner }
          reject:
            from: pending
            to: rejected
            by: owner
            input: { reason: { type: text, required: "Write why it is turned down.", cut: 200 } }
            set: { reject_reason: "=input.reason" }
    access:
      list: [member, owner]                # a member's own request, whatever its status; the owner's every one
      get: [member, owner]
      create: member
  orders:
    fields:
      code: { type: sequence, prefix: "OR-", start: 1001 }
      total: money
      payment_method: { type: enum, values: [cod, upi], required: true }
      rider: { type: ref, to: rider_accounts, optional: true, on_delete: set_null }
      taken_at: { type: timestamp, optional: true }
      delivered_at: { type: timestamp, optional: true }
    flows:
      status:
        initial: packed
        transitions:
          deliver:
            from: packed
            to: delivered
            by: rider
            when: "rider == me.scope.rider"            # theirs alone
            refused: "This order is not yours."
            set: { delivered_at: "=now" }
    actions:
      take:                                        # first come: the first rider to take it has it
        by: rider
        when: "status == 'packed' && rider == null"
        refused: "Another rider has taken this order."
        set: { rider: "=me.scope.rider", taken_at: "=now" }
    access:
      list:
        owner: all
        rider: { where: "rider == me.scope.rider || (status == 'packed' && rider == null)" }
      get:
        owner: all
        rider: { where: "status == 'packed' || rider == me.scope.rider" }   # every packed one: the second rider is told, not 404
      create: owner
    filters:
      mine: "rider == me.scope.rider"
      today: "taken_at >= now.day"
reports:
  my_day:                                          # a rider's today; the owner's every rider's, or ?rider=
    by: [rider, owner]
    scope:
      rider: "rider == me.scope.rider"
      owner: "input.rider == null || rider == input.rider"
    values:
      delivered_today: "orders.filter(o, o.status == 'delivered' && o.delivered_at >= now.day).size()"
      cod_cash_today: "orders.filter(o, o.status == 'delivered' && o.payment_method == 'cod' && o.delivered_at >= now.day).map(o, o.total).sum()"
  who_am_i:                                        # new, pending, rejected, rider or owner
    by: member
    scope: { member: "user == me.id" }             # their own request, whatever its status
    values:
      state: "'owner' in me.roles ? 'owner' : 'rider' in me.roles ? 'rider' : rider_accounts.size() == 0 ? 'new' : rider_accounts[0].status"
    lists:
      account: { from: rider_accounts, fields: [id, name, status, reject_reason] }
```

- **The row names the person by their RAK Kit user.** A field of type
  `user` is who made the row, filled by the engine at create and never
  sent or changed. `match: [user]` makes them the role whatever their
  phone: a Google sign-in has none, and a phone typed into a form is
  text, not a sign-in. (Match a `phone` or `email` field where the owner
  types in who the member is, as a shop's shopkeepers.)
- **The role holds while its row says so.** `where` is a condition on the
  row (its fields and refs, `now`, `lookups`, and `me.id`, `me.phone`,
  `me.email`): the oldest row that matches and for which it holds makes
  the role, and its `scope`. A pending or rejected applicant is no rider.
- **The row's id.** `scope: { rider: id }` makes `me.scope.rider` the
  row's id, what a ref to it holds, in every expression: access `where`, a
  flow's and an action's `when`, `checks` and `set`, a view's `where`, a
  report's `scope`. `set: { rider: "=me.scope.rider" }` puts the person's
  own account into a ref; `rider == me.scope.rider` is "mine".
- **Their own rows, whatever their status.** `owner: { field: user, is:
  me.id }` and a `from: signed_in` role (with a profile or none): a
  signed-in person lists and gets their own rows of it alone, and the rows
  they make are theirs. So an applicant reads their pending or rejected
  request, which `/api/me` cannot say (it is no role yet), and a second
  application is the user field's `unique` sentence (`409`). The owner who
  signs in has such a role too, so the admin files the requests under
  their own account: [the admin](#the-admin) keeps them the owner's work.
- **First come.** An action's `when`, on the row locked for the step: the
  first to take it has it, each one after is `409` with `refused`. Give
  `get` the rows a second rider must still see to be told (here every
  packed order), and `list` what they are shown.
- **Their day.** A named filter (`?filter=today`, `taken_at >= now.day`),
  a list's `?rider=<id>` (the owner's tab of one rider), and a report whose
  `scope` is the rider's own rows, the owner's every rider's or the one
  `?rider=` names.
- **Who am I.** A report by the signed-in role, scoped to `user == me.id`,
  whose value reads `me.roles` and the rows it scoped: `GET
  /api/reports/who_am_i` is `{"state": "pending", "account": [{…}]}`, and
  the TypeScript client types `state` as the words it can be (`'owner' |
  'rider' | 'new' | RiderAccountStatus`). Write it as one choice of words
  and values, so each branch is typed. (Or read `/api/me`'s `roles` beside
  a list of their own rows.)
- **An approval that makes their shop**, or links the one they keep: [rows a
  step makes](#rows-a-step-makes).

## The admin

`/admin` and every path under it are the engine's. It serves its admin
there, made from this file, and answers each of those addresses itself, so
a page of the app's own at `/admin` or under it (`/admin/riders`) is never
what someone who opens its address sees. The UI links to the admin with a
plain `<a href="/admin">`, never the router's link, which would draw the
app's own page there instead. Who gets in is who keeps the app (`/api/me`'s
`staff`: [roles](#roles)), and the PIN `auth.admin_pin` names.

Make the admin show what the owner asks for, with the file. The file has no
label, group or menu of the admin's to write: a collection's name is its
label, what the person may do with it chooses its group, and the file's
order is the menu's.

| The admin shows | as the file says it |
|---|---|
| each collection by its name, in words (the menu and its page's title) | `rider_signups` is "Rider signups": name a collection for what the owner looks for |
| a collection under **Work** | it has a flow whose steps the person may take (approve, reject) |
| under **Manage** | the person may add, change or delete its rows, or take an action on them |
| under **Read only** | the person may only read it |
| under **Your own account**, folded away below the rest | the person's own profile and rows (`owner`) |
| the collections of a group in order | the file's order: put the one the owner works through first |
| a list's tabs, opened on the first | its `filters`, the first one first (`waiting: "status == 'pending'"`) |
| the first screen | the first report's values and lists, and a tile for each collection under Work and Manage (a flow's says its first filter: "Waiting first") |
| the reports and the downloads in the menu | `reports` and `exports`, in the file's order |
| a row's buttons | the flow's steps and the actions the person may take on it now (`_can`) |

**What the owner works through is not their own.** A collection with
`owner: { field: user, is: me.id }` is the own rows of every `from:
signed_in` role, and an owner who signs in holds one beside their staff
role: the admin files it under Your own account, where they do not look. A
collection the owner works through (sign-ups, applications, requests) keeps
a member to their own rows with its access instead (`member: { where:
"user == me.id" }`), and is the owner's work.

A page the owner asks for that the admin cannot be is the app's own, at a
path of its own (`/owner/riders`): shown only where `/api/me`'s `roles`
hold the owner's role, its data read through the typed client, which the
access rules here keep to the people they name.

Riders' sign-ups, first for the owner: a collection named for them, with a
status flow the owner moves each one through, first in the file, its list
opened on the ones waiting, and the first report counting those:

```yaml
app: riders-admin
timezone: Asia/Kolkata
roles:
  owner: { from: staff }
  member: { from: signed_in }
collections:
  rider_signups:                           # first: the first the owner sees under Work
    fields:
      user: { type: user, unique: "You have already signed up." }
      name: { type: text, required: "Enter your name.", max: 80 }
      phone: { type: text, max: 20 }
    flows:
      status:
        initial: pending
        transitions:
          approve: { from: pending, to: approved, by: owner }
          reject: { from: pending, to: rejected, by: owner }
    filters:
      waiting: "status == 'pending'"       # the list opens on this tab
      approved: "status == 'approved'"
    access:
      list:
        owner: all
        member: { where: "user == me.id" } # a member's own sign-up; no owner key, so the owner's work
      get:
        owner: all
        member: { where: "user == me.id" }
      create: member
  notices:
    fields:
      title: { type: text, required: "Give the notice a title.", max: 80 }
    access: { list: anyone, get: anyone, create: owner, update: owner, delete: owner }
reports:
  today:                                   # the first report: the first screen's numbers
    by: owner
    values:
      signups_waiting: "rider_signups.filter(r, r.status == 'pending').size()"
```

## Expressions

Every expression is [CEL](https://cel.dev). Conditions are always
expressions; a value is one where it starts with `=`; a message's `{…}`
pieces are.

**The names each place sees**

| Where | Names |
|---|---|
| `computed` | the row, `now`, `lookups` |
| `rules`, `default`, `keep_when`, access `where`, `filters`, an action's or a transition's `when`, `checks` and `set` | the row, `me`, `now`, `input`, `lookups` |
| a step's `set`, its creates' `when` and `set` | the above, and `created` (each row the step makes, by its name) |
| a role's `where` | its member row, `me` (`id`, `phone`, `email`), `now`, `lookups` |
| a checkout's `require`, `totals`, `set`, `snapshot` | the order, `me`, `now`, `input`, `lookups`, `items`, `lines` |
| `stock.short` / `short_item` | `list` / a line's `name`, `qty`, `qty_left` |
| a view's include | its collection's row, `me`, `now`, `input`, `lookups` |
| a report's `values` | `me`, `now`, `input`, `lookups`, and every collection by its name |
| a report list's `where` / `fields` | the list's row (and in `fields` `record`, and every collection) |
| an export's `scope`, `columns` | its row, `me`, `now`, `input`, `lookups`; `file`: `from`, `to`; `range`'s sentences: `from`, `to`, `max_days`, `input` |

- **The row**: its fields by name, `id`, `created_at`, `updated_at`, each
  flow and `<flow>_since`, the totals, its computed values, `record` (the
  row itself), and each collection with a ref to it by that collection's
  name (an order's `order_items`, a list of its rows).
- **A ref** compares (`==`, `in`) by its key (or id) and reads the row it
  points to on a field: `shop.open_now`, `address.area.kind`.
- **`me`**: `me.id` (the RAK Kit user), `me.name`, `me.email`,
  `me.phone`, `me.roles`, `me.scope.<key>` (a member row's field, or its
  `id`), `me.profile`, `me.signed_in`.
- **`now`**: the moment (`=now` copies it; `x < now` compares it), with
  `now.at` (the timestamp), `now.time` (`"HH:MM"`), `now.date`
  (`"YYYY-MM-DD"`), `now.day` and `now.month` (the start of today and of
  this month), `now.hour`, `now.minute`, all in the app's zone.
- **`input`**: what a step, an action, a report or an export was sent; a
  key not sent is empty (`input.shop == null`).
- **Numbers**: an int is whole, money is a decimal; `price * qty` mixes
  them, and comparisons work across them. Only `sum()` rounds (to paise);
  money is rounded where it is stored.

**Functions**, beside CEL's own (`size`, `contains`, `startsWith`,
`endsWith`, `matches`, `int`, `double`, `string`, `timestamp`, `duration`,
`has`, `in`, `?:`, the macros `filter`, `map`, `exists`, `exists_one`,
`all`):

| Function | |
|---|---|
| `list.sum()` | the sum (0 for none): an int of ints, money of any decimal |
| `list.join(sep)` | any values, each as `string()` writes it |
| `string(x)` | 40, 40.5 (never 40.000000); a ref its key; empty `""` |
| `date(ts)`, `time(ts)` | `"YYYY-MM-DD"`, `"HH:MM"` in the app's zone |
| `keyword_match(text, table, fallback)` | [lookups](#lookups) |
| `math.greatest(a, b)`, `math.least`, `math.round`, `math.floor`, `math.ceil`, `math.abs` | |
| `s.trim()`, `s.lowerAscii()`, `s.upperAscii()`, `s.replace(a, b)`, `s.split(sep)`, `s.substring(i, j)`, `s.indexOf(x)`, `s.charAt(i)`, `'%s: %.2f'.format([a, b])` | |
| `l.sort()`, `l.distinct()`, `l.flatten()`, `l.slice(i, j)`, `l.reverse()`, `lists.range(n)` | |
| `ts + duration('2h')`, `ts.getHours('Asia/Kolkata')`, `ts.getDayOfWeek('Asia/Kolkata')` | a timestamp's parts in a zone (UTC without one) |

Lists are CEL's macros: `orders.filter(o, o.status == 'pending').size()`,
`lines.map(l, l.price * l.qty).sum()`, `[a, b].filter(s, s != '').join(',
')`. There is no `sum(list, e)`, no `now()` and no `upper()`.

**On empty values** a condition reads empty as false: `a < b` with an
empty side is false, `!x` of an empty `x` is true, and `&&`, `||` and `?:`
read an empty value as false.

## What the engine answers

Every answer is JSON and never cached; the typed client calls each route.
A row is named in a path by its id, its single-field key, or a get grant's
`by`; a singleton by any word.

| Route | |
|---|---|
| `GET /api/c/<coll>` | a list: `{"items": [...], "next": "…"}`. `?filter=<name>`, `?q=<words>` (each in a text field), `?sort=-created_at,name`, `?limit=` (200 at most), `?after=<next>`, `?<field>=<value>` |
| `POST /api/c/<coll>` | a create: `201` and the row |
| `GET /api/c/<coll>/<id>` | a row |
| `PATCH /api/c/<coll>/<id>` | an update: the row (a `400` with the collection's `empty_message`, where it says one, when it sends no field the person may change) |
| `DELETE /api/c/<coll>/<id>` | `204` |
| `POST /api/c/<coll>/checkout` | a checkout: `201`, `{id, …answer}` |
| `POST /api/c/<coll>/<id>/flows/<flow>/<step>` | a step, its input as the body: the row |
| `POST /api/c/<coll>/<id>/actions/<action>` | an action, its input as the body: the row |
| `GET /api/views/<name>` | `{collection: [rows]}` |
| `GET /api/reports/<name>` | `{value or list: …}`; the query is its `input` |
| `GET /api/exports/<name>?from=&to=` | a CSV download |
| `GET /api/me` | `{signed_in, user: {id, name, email, phone} \| null, name, roles, scope, profile, staff, pin}` |
| `GET /api/_schema` | the app as this person may use it (what the admin and the client read) |
| `/api/auth/*` | RAK Kit's sign-in: `GET /api/auth/google/start`, `POST /api/auth/otp/send` `{phone}`, `POST /api/auth/otp/verify` `{phone, code}`, `GET /api/auth/me`, `POST /api/auth/logout` |
| `POST /api/uploads/ticket` | a photo upload's ticket, for the roles `uploads.by` names |
| `GET /healthz`, `GET /api/health` | the server is up (`ok`); `{status, database: "ready"\|"starting"\|"failed", error}`: `failed` is a boot the app's file refuses, `error` why |
| `/admin`, and every path under it | the admin, every collection, step, action, report and export the person may use ([the admin](#the-admin)) |
| anything else | the app's built pages (`index.html` for a path of its own) |

**A row's `_can`.** Every row an answer carries says what this person may
do to it now, as the engine would decide each:

```json
"_can": {"update": false, "delete": false, "transitions": ["status.ready", "status.cancel"], "actions": ["bill_sent"]}
```

Show a button only where `_can` says so; the server still decides: a step
is offered where its `from` and `when` hold, an action where its `when`
does. `_can` is left out for someone not signed in, and on a collection
with no write, step or action for the person.

**A refusal** is `{"error": "<the sentence>", "code": "<code>", "field":
"<field>"}`, the sentence the app.yaml's where it gives one: show it as it
is. `400 invalid` a value is wrong (`field` says which), `403 forbidden` not
allowed, `404 not_found` not there or not theirs, `409 conflict` not
possible now, `503 starting` the server is starting (try again).

## How rows are stored

What an `import.sql` writes, moving an app's rows from its old tables into
the engine's. The engine makes the tables from the file at start.

- Each collection is the table `app.<collection>` in the app's Postgres;
  RAK Kit's `users` and `sessions` stay in `public`.
- Columns: `id` (text: keep the old id, a uuid as text), one a field,
  `created_at`, `updated_at` (with `timestamps`), each flow (its state, a
  word) and `<flow>_since`, each checkout total, and a profile's `user`
  (the RAK Kit user's id, as text). `_seq` is the engine's: never write it.
- Types: text fields are `text`; `int` is `bigint`; `money` is
  `numeric(12,2)` rupees (an old price in paise is `/ 100.0`); `bool` is
  `boolean`; `timestamp`, `created_at`, `updated_at`, `<flow>_since` are
  `timestamptz`; `phone` is `+91XXXXXXXXXX`; `time_of_day` `HH:MM`.
- A ref holds the target's key where it has a single-field key (a
  category's slug), else its id. The database checks refs: insert the rows
  a ref names first.
- A user field holds the RAK Kit user's id, as text: the old row's
  `user_id::text`.
- A sequence's values are written as they were (`AD-1042`); once the import
  has run, the next row made takes the number after the largest.

The import runs once, after the tables are made and before seeds, in one
transaction: no `BEGIN`, `COMMIT` or `ROLLBACK` in the file. The old tables
stay where they are.

## Example: a shop

Apni Dukaan, Sidhpura's shops: its whole backend.

```yaml
# Apni Dukaan (Sidhpura) — its whole backend as one app.yaml (rak-engine v1).
#
# Written from Rakthesoftwarebuilder/apni-dukaan-sidhpura-s-bpx7z at 60c7c19
# (backend/: 44 routes, 12 tables, one background job). Every route and rule
# of that code is here; docs/plans/rak-engine.md maps each one.
#
# Conventions:
#   - Expressions are CEL (cel.dev/cel-go), lists with CEL's own macros:
#     orders.filter(o, o.status == 'pending').size(), lines.map(l, l.price *
#     l.qty).sum(). v0 (the PocketBase prototype) wrote sum(xs, e) instead.
#   - Expressions are CEL. `me` is the signed-in person, `me.scope.shop` a
#     shopkeeper's shop, `now` the time in the app's time zone, `input` what a
#     transition or action was sent, `record` the row (its fields are also in
#     scope by name).
#   - A rule's message is what the customer or seller reads, as the Go code
#     says it today.
#   - Access: `anyone` (no sign-in), a role, or a role with a row filter.
#   - In `set`, `default` and `initial` a value is a literal unless it starts
#     with `=`, which makes it an expression: `cancelled_by: shop` is the word
#     shop, `cancel_reason: "=input.reason"` the reason sent. Conditions
#     (`check`, `when`, `where`, `computed`, totals, report values) are always
#     expressions. A message may hold `{expression}`.

app: apni-dukaan
timezone: Asia/Kolkata
currency: INR

# ── Who is who ───────────────────────────────────────────────────────────────
auth:
  sign_in: [phone_otp, google]        # RAK Kit: /api/auth/*
  admin_pin: ADMIN_PIN                 # optional: a PIN opens /admin as owner

roles:
  owner:
    from: staff                        # ADMIN_STAFF: the phones/emails the owner set
  shopkeeper:
    from: shopkeepers                  # a shopkeepers row whose phone or email is me's
    match: [phone, email]
    scope: { shop: shop }              # me.scope.shop
  customer:
    from: signed_in                    # anyone signed in
    profile: customers                 # their customers row, made at first sign-in

lookups:
  # adminrules.go: the first category with a keyword in the name wins.
  category_keywords:
    beverages: [cold drink, coke, cola, pepsi, thums up, sprite, limca, fanta, maaza, frooti, slice, juice, real, water, bisleri, soda, red bull, sting, chai, tea, coffee, lassi, sharbat]
    groceries-staples: [atta, aata, rice, chawal, dal, daal, besan, maida, suji, sugar, cheeni, namak, salt, tel, oil, ghee, masala, haldi, jeera, poha, rajma, chana]
    dairy-bakery: [milk, doodh, dahi, curd, paneer, butter, makhan, cheese, bread, pav, bun, rusk, cake, egg, anda]
    snacks-biscuits: [biscuit, parle, good day, marie, namkeen, bhujia, kurkure, lays, chips, chocolate, toffee, maggi, noodles]
    personal-care: [soap, sabun, shampoo, toothpaste, colgate, brush, cream, face wash, hair oil, razor, pad, deo, powder]
    household-essentials: [surf, detergent, vim, harpic, lizol, phenyl, jhadu, agarbatti, machis, candle, all out, good knight, bulb, battery]
    fruits-vegetables: [aloo, pyaz, tamatar, potato, onion, tomato, sabzi, bhindi, lauki, mirchi, adrak, lahsun, nimbu, kela, seb, aam, apple, banana]

# ── Data ─────────────────────────────────────────────────────────────────────
collections:

  categories:
    key: slug
    fields:
      slug: { type: slug }
      name: { type: text, max: 60 }
      short: { type: text, max: 30 }
      name_hindi: { type: text, max: 60 }
      short_hindi: { type: text, max: 30 }
      position: { type: int }
    order: position
    access: { list: anyone, get: anyone }
    seed:
      columns: [slug, name, short, name_hindi, short_hindi, position]
      rows:
        - [beverages, Beverages, Beverages, पेय पदार्थ, पेय, 1]
        - [groceries-staples, Groceries & Staples, Groceries, किराना और राशन, किराना, 2]
        - [dairy-bakery, Dairy & Bakery, Dairy & Bakery, डेयरी और बेकरी, डेयरी, 3]
        - [snacks-biscuits, Snacks & Biscuits, Snacks, नमकीन और बिस्कुट, नमकीन, 4]
        - [personal-care, Personal Care, Personal Care, पर्सनल केयर, पर्सनल केयर, 5]
        - [household-essentials, Household Essentials, Household, घरेलू सामान, घरेलू, 6]
        - [fruits-vegetables, Fruits & Vegetables, Fruits & Veg, फल और सब्ज़ियाँ, फल-सब्ज़ी, 7]
        - [other, Other, Other, अन्य, अन्य, 8]

  shops:
    fields:
      slug: { type: slug, from: name, unique: true }      # "tanya-agency", "-2" on a clash
      name: { type: text, required: "Enter the shop's name.", max: 80 }
      photo: { type: photo }
      description: { type: text, max: 300 }
      address: { type: text, required: "Enter the shop's address.", max: 200 }
      area: { type: text, required: "Enter the shop's area.", max: 100 }
      phone: { type: phone, country: IN, message: "Enter a 10-digit mobile number for the phone and WhatsApp." }
      whatsapp: { type: phone, country: IN, message: "Enter a 10-digit mobile number for the phone and WhatsApp." }
      upi_id: { type: upi_id, message: "That UPI ID does not look right. It is like name@bank." }
      opens_at: { type: time_of_day, default: "07:00", message: "Enter the opening and closing time as hours and minutes, like 07:00." }
      closes_at: { type: time_of_day, default: "22:00", message: "Enter the opening and closing time as hours and minutes, like 07:00." }
      is_open: { type: bool, default: true }
      pickup_available: { type: bool, default: true }
      delivery_available: { type: bool, default: true }
    computed:
      open_now: "is_open && now.time >= opens_at && now.time < closes_at"
    rules:
      - check: "pickup_available || delivery_available"
        message: "Keep at least one of pickup and delivery on."
    access:
      list: anyone
      get: anyone
      create: owner
      update:
        owner: all
        shopkeeper:                    # the shop's other fields keep their values
          where: "id == me.scope.shop"
          fields: [photo, phone, whatsapp, upi_id, opens_at, closes_at, is_open, pickup_available, delivery_available]
      delete: nobody
    seed:
      - { name: Tanya Agency, description: "Cold drinks, juice, paani aur energy drinks — hamesha thande.",
          address: "Sidhpura — Main Bazaar, Kasganj 207246", area: "Sidhpura — Main Bazaar" }

  shopkeepers:
    fields:
      shop: { type: ref, to: shops, on_delete: cascade }
      name: { type: text, required: "Enter the shopkeeper's name.", max: 80 }
      phone: { type: phone, country: IN, required: "Enter the shopkeeper's 10-digit mobile number.",
               unique: "That mobile number is already a shopkeeper." }
      email: { type: email, lower: true, message: "That Google email does not look right." }
    access: { list: owner, get: owner, create: owner, delete: owner }

  products:
    fields:
      shop: { type: ref, to: shops, by: slug, on_delete: cascade }   # by: the seed names it by its slug
      name: { type: text, required: "Enter the product's name.", max: 80 }
      name_hindi: { type: text, max: 80 }
      category: { type: ref, to: categories, message: "Choose one of the categories.",
                  default: "=keyword_match(name, lookups.category_keywords, 'other')" }
      unit: { type: text, required: "Enter the unit, like 750 ml or 1 kg.", max: 30 }
      price: { type: money, min_exclusive: 0, max: 100000, message: "Enter a price above ₹0." }
      mrp: { type: money, optional: true }
      stock_count: { type: int, min: 0, max: 100000, default: 0, message: "Stock must be 0 or more." }
      is_active: { type: bool, default: true }
      photo: { type: photo }
      featured: { type: bool, default: false }
    computed:
      pack: "category == 'beverages' ? 'bottle' : 'carton'"
    rules:
      - check: "mrp == null || mrp >= price"
        message: "The MRP cannot be less than the price."
    access:
      list:
        anyone: { where: is_active }
        owner: all
        shopkeeper: { where: "shop == me.scope.shop" }
      get: { anyone: { where: is_active } }
      create:
        owner: all
        shopkeeper: { where: "shop == me.scope.shop" }
      update:
        owner: all
        shopkeeper: { where: "shop == me.scope.shop" }
      delete:
        owner: all
        shopkeeper: { where: "shop == me.scope.shop" }
    actions:
      # The list's quick change: stock moved by a step, never below 0.
      adjust_stock:
        by: [owner, shopkeeper]
        input: { delta: { type: int, min: -100000, max: 100000 } }
        set: { stock_count: "=math.greatest(0, stock_count + input.delta)" }
    seed:                                                # Tanya Agency's 12 drinks
      columns: [shop, name, name_hindi, category, unit, price, mrp, stock_count, featured]
      rows:
        - [tanya-agency, Thums Up, थम्स अप, beverages, 750 ml, 40, 40, 48, true]
        - [tanya-agency, Coca-Cola, कोका-कोला, beverages, 750 ml, 40, 40, 36, false]
        - [tanya-agency, Sprite, स्प्राइट, beverages, 750 ml, 40, 40, 36, true]
        - [tanya-agency, Limca, लिम्का, beverages, 750 ml, 40, 40, 24, false]
        - [tanya-agency, Pepsi, पेप्सी, beverages, 2.25 L, 95, 100, 12, false]
        - [tanya-agency, Maaza Mango, माज़ा मैंगो, beverages, 600 ml, 40, 42, 30, true]
        - [tanya-agency, Frooti, फ्रूटी, beverages, 600 ml, 38, 40, 30, false]
        - [tanya-agency, Real Mixed Fruit Juice, रियल मिक्स्ड फ्रूट जूस, beverages, 1 L, 115, 125, 10, true]
        - [tanya-agency, Bisleri Water, बिसलेरी पानी, beverages, 1 L, 20, 20, 60, true]
        - [tanya-agency, Sting Energy, स्टिंग एनर्जी, beverages, 250 ml, 20, 20, 40, true]
        - [tanya-agency, Red Bull, रेड बुल, beverages, 250 ml, 120, 125, 8, false]
        - [tanya-agency, Amul Kool Kesar, अमूल कूल केसर, beverages, 180 ml, 25, 25, 0, true]

  delivery_areas:
    fields:
      name: { type: text, required: "Enter the area's name.", max: 80, unique: true }
      kind: { type: enum, values: [town, village], message: "Choose town or village." }
      position: { type: int, default: 0 }
    order: [position, id]
    access: { list: anyone, get: anyone, create: owner, delete: owner }
    seed:
      - { name: Sidhpura (town), kind: town, position: 1 }
      - { name: Sidhpura — Main Bazaar, kind: town, position: 2 }
      - { name: Sidhpura — Station Road, kind: town, position: 3 }
      - { name: Nearby village (type name), kind: village, position: 4 }

  # One row: the owner's contact details, read by the footer and Contact page.
  business:
    singleton: true
    fields:
      phone: { type: phone, country: IN, message: "Enter a 10-digit mobile number for the phone and WhatsApp." }
      whatsapp: { type: phone, country: IN, message: "Enter a 10-digit mobile number for the phone and WhatsApp." }
      email: { type: email, message: "That email does not look right." }
      address: { type: text, max: 300 }
    access: { get: anyone, update: owner }
    seed: { phone: "+918171516616", whatsapp: "+918171516616" }

  customers:
    profile_of: users                    # made at first sign-in from the sign-in's name, phone, email
    fields:
      name: { type: text, required: "Please tell us your name.", max: 80 }
      phone: { type: phone, country: IN, message: "Enter a 10-digit Indian mobile number." }
      email: { type: email, readonly: true }
      language: { type: enum, values: [hinglish, hindi], default: hinglish, message: "Choose Hinglish or Hindi." }
    access:
      get: { customer: { where: "id == me.profile" } }
      update: { customer: { where: "id == me.profile", fields: [name, phone, language] } }

  addresses:
    owner: { field: customer, is: me.profile }   # rows are the signed-in customer's own
    fields:
      customer: { type: ref, to: customers, on_delete: cascade }
      label: { type: enum, values: [Home, Work, Other], message: "Choose Home, Work or Other as the label." }
      custom_label: { type: text, max: 30, keep_when: "label == 'Other'" }
      house_street: { type: text, required: "Please enter the house or street.", max: 200 }
      area: { type: ref, to: delivery_areas, by: name, required: true, message: "Choose an area from the list." }
      village: { type: text, max: 60 }
      landmark: { type: text, max: 120 }
      pincode: { type: text, pattern: '^\d{6}$', default: "207246", message: "The pincode must be 6 digits." }
      is_default: { type: bool, one_per_owner: true }    # first is default; the oldest takes over when the default goes
    rules:
      - check: "area.kind != 'village' || village != ''"
        message: "Please type the name of your village."
    limits:
      per_owner: { max: 10, message: "You can save up to 10 addresses. Delete one first." }
    access: { list: customer, get: customer, create: customer, update: customer, delete: customer }

  wishlist:
    owner: { field: customer, is: me.profile }
    key: [customer, product]
    fields:
      customer: { type: ref, to: customers, on_delete: cascade }
      product: { type: ref, to: products, on_delete: cascade, message: "That product was not found." }
    access: { list: customer, create: customer, delete: customer }

  orders:
    fields:
      order_code: { type: sequence, prefix: "AD-", start: 1001 }
      customer: { type: ref, to: customers }
      shop: { type: ref, to: shops, by: slug, message: "We could not find that shop." }
      customer_name: { type: text, required: "Please tell us your name.", max: 80 }
      customer_phone: { type: phone, country: IN, required: "Enter a 10-digit Indian mobile number." }
      fulfilment: { type: enum, values: [delivery, pickup], message: "Choose delivery or pickup." }
      address: { type: ref, to: addresses, owned: true, optional: true, message: "Choose one of your saved addresses." }
      address_text: { type: text, snapshot: "[address.house_street, address.landmark, address.village != '' ? address.village : address.area.name, address.pincode].filter(s, s != '').join(', ')" }
      note: { type: text, max: 200, message: "The note is too long (200 letters at most)." }
      payment_method: { type: enum, values: [cod, upi], message: "Choose how you will pay." }
      upi_reference: { type: text, pattern: '^[A-Z0-9]{6,30}$', normalize: [upper, no_spaces],
                       message: "The UTR is 6 to 30 letters and digits. Leave it empty if you do not have it." }
      cancelled_by: { type: enum, values: ["", customer, shop, system], default: "" }
      cancel_reason: { type: text, max: 200 }
      promise_min: { type: int }
      promise_max: { type: int }
      delivery_otp: { type: random_digits, length: 4 }
      whatsapp_bill_sent_at: { type: timestamp, optional: true }
    timestamps: true                     # created_at, updated_at

    # Placing an order is the built-in checkout: a cart of one shop's products.
    checkout:
      by: customer
      lines:
        into: order_items
        product: products
        merge_same: true                 # the same product twice is one line
        max_qty: 99
        snapshot: [name, unit, price]
        same_shop: shop                  # every product of the order's shop, and active
        unavailable: "An item in your cart is no longer available. Please check your cart."
      stock:
        field: products.stock_count      # checked and locked (in product order), taken when placed,
        short: "Sorry, {list}. Please update your cart."    # given back when cancelled
        short_item: "{qty_left == 0 ? name + ' is out of stock' : 'only ' + string(qty_left) + ' of ' + name + ' left'}"
      require:
        - check: "items.size() > 0"
          message: "Your cart is empty."
        - check: "shop.open_now"
          message: "{shop.name} is closed right now. Orders open again at {shop.opens_at}."
        - check: "fulfilment != 'pickup' || shop.pickup_available"
          message: "This shop does not offer pickup."
        - check: "fulfilment != 'delivery' || shop.delivery_available"
          message: "This shop does not offer delivery."
        - check: "fulfilment != 'delivery' || address != null"
          message: "Choose a delivery address."
        - check: "payment_method != 'upi' || shop.upi_id != ''"
          message: "This shop does not take UPI yet. Choose Cash on Delivery."
      totals:
        items_total: "lines.map(l, l.price * l.qty).sum()"
        delivery_fee: "fulfilment == 'pickup' || items_total >= 100 ? 0 : 20"
        grand_total: "items_total + delivery_fee"
      set:
        promise_min: "=fulfilment == 'pickup' ? 10 : (address.area.kind == 'village' ? 30 : 15)"
        promise_max: "=fulfilment == 'pickup' ? 15 : (address.area.kind == 'village' ? 45 : 20)"
      answer: [order_code]

    flows:
      status:
        initial: pending
        history: order_events              # one row a step: (order, status, at)
        transitions:
          confirm:  { from: pending, to: confirmed, by: [owner, shopkeeper] }
          pack:     { from: confirmed, to: packed, by: [owner, shopkeeper] }
          dispatch: { from: packed, to: out_for_delivery, by: [owner, shopkeeper], when: "fulfilment == 'delivery'" }
          ready:    { from: packed, to: ready_for_pickup, by: [owner, shopkeeper], when: "fulfilment == 'pickup'" }
          deliver:  { from: [out_for_delivery, ready_for_pickup], to: delivered, by: [owner, shopkeeper] }
          cancel:
            to: cancelled
            by:
              customer:
                from: [pending, confirmed]
                when: "status == 'pending' || (payment_method == 'upi' && payment_status in ['upi_pending', 'upi_claimed'])"
                refused: "This order can no longer be cancelled. Please call the shop."
                set: { cancelled_by: customer, cancel_reason: "Cancelled by customer" }
              owner, shopkeeper:
                from: [pending, confirmed, packed, out_for_delivery, ready_for_pickup]
                input: { reason: { type: text, required: "Write a reason for cancelling.", cut: 200 } }
                set: { cancelled_by: shop, cancel_reason: "=input.reason" }
              system:
                from: pending
                after: 30m                      # in pending this long (from when the order was placed)
                when: "payment_method == 'upi' && payment_status == 'upi_pending'"
                set: { cancelled_by: system, cancel_reason: "UPI payment not received in 30 minutes" }
        on_enter:
          cancelled:
            - release_stock                     # checkout's stock goes back
            - transition: { flow: payment_status, to: refund_due, when: "payment_status in ['paid', 'upi_claimed']" }
        refused: "This order cannot move to that status now."

      payment_status:
        initial: "=payment_method == 'upi' ? 'upi_pending' : 'cod_due'"
        transitions:
          claim:                                # "Maine pay kar diya"
            from: [upi_pending, upi_claimed]
            to: upi_claimed
            by: customer
            when: "status != 'cancelled'"
            input: { utr: { field: upi_reference, optional: true } }
            set: { upi_reference: "=input.utr" }
            refused: "This order cannot take a payment note now."
          mark_paid:
            from: [upi_pending, upi_claimed]
            to: paid
            by: [owner, shopkeeper]
            when: "payment_method == 'upi' && status != 'cancelled'"
            refused: "This order has no UPI payment to mark."
          refund_due: { from: [paid, upi_claimed], to: refund_due, by: system }
          refunded:
            from: refund_due
            to: refunded
            by: [owner, shopkeeper]
            refused: "No refund is due on this order."

    actions:
      bill_sent:
        by: [owner, shopkeeper]
        set: { whatsapp_bill_sent_at: "=now" }

    access:
      list:
        customer: { where: "customer == me.profile", order: -id, limit: 200 }
        owner: { order: -id, limit: 200 }
        shopkeeper: { where: "shop == me.scope.shop", order: -id, limit: 200 }
      get:
        customer: { where: "customer == me.profile", by: order_code }
        owner: all
        shopkeeper: { where: "shop == me.scope.shop" }
      expand: [shop, order_items, order_events]
    filters:                                     # the admin's tabs: ?tab=
      new: "status == 'pending'"
      progress: "status in ['confirmed', 'packed', 'out_for_delivery', 'ready_for_pickup']"
      done: "status == 'delivered'"
      cancelled: "status == 'cancelled'"

  order_items:
    fields:
      order: { type: ref, to: orders, on_delete: cascade }
      product: { type: ref, to: products, on_delete: set_null }
      name: { type: text }
      unit: { type: text }
      price: { type: money }
      quantity: { type: int, min: 1 }
    access: { via: order }                       # read with its order; written only by checkout

  order_events:
    fields:
      order: { type: ref, to: orders, on_delete: cascade }
      status: { type: text }
      at: { type: timestamp, default: "=now" }
    access: { via: order }                       # written only by the status flow

# ── Reads that are not one collection ────────────────────────────────────────
views:
  catalog:                                       # GET /api/catalog: the pages' one read
    by: anyone
    include:
      categories: { order: position }
      shops: { order: id }
      products: { where: is_active, order: id, fields: [id, shop.slug as shop, name, name_hindi, category, unit, price, mrp, stock_count, is_active, photo, pack, featured] }

reports:
  dashboard:                                     # GET /api/admin/dashboard?shop=
    by: [owner, shopkeeper]
    scope: { shopkeeper: "shop == me.scope.shop", owner: "input.shop == null || shop == input.shop" }
    values:
      today_orders: "orders.filter(o, o.created_at >= now.day && o.status != 'cancelled').size()"
      today_sales: "orders.filter(o, o.created_at >= now.day && o.status == 'delivered').map(o, o.grand_total).sum()"
      cod_to_collect: "orders.filter(o, o.created_at >= now.day && o.payment_method == 'cod' && !(o.status in ['delivered', 'cancelled'])).map(o, o.grand_total).sum()"
      upi_received: "orders.filter(o, o.created_at >= now.day && o.payment_status == 'paid').map(o, o.grand_total).sum()"
      new_orders: "orders.filter(o, o.status == 'pending').size()"
    lists:
      low_stock:
        from: products
        where: "is_active && stock_count <= 5"
        order: [stock_count, name]
        limit: 50
        fields: [id, name, unit, shop.name as shop, stock_count]
      shops:
        only: owner
        from: shops
        order: name
        fields:
          shop_id: id
          name: name
          today_orders: "orders.filter(o, o.shop == record.id && o.created_at >= now.day && o.status != 'cancelled').size()"
          today_sales: "orders.filter(o, o.shop == record.id && o.created_at >= now.day && o.status == 'delivered').map(o, o.grand_total).sum()"
          month_orders: "orders.filter(o, o.shop == record.id && o.created_at >= now.month && o.status != 'cancelled').size()"
          month_sales: "orders.filter(o, o.shop == record.id && o.created_at >= now.month && o.status == 'delivered').map(o, o.grand_total).sum()"

exports:
  orders:                                        # GET /api/admin/orders/export?from=&to=&shop=
    from: orders
    by: [owner, shopkeeper]
    scope: { shopkeeper: "shop == me.scope.shop", owner: "input.shop == null || shop == input.shop" }
    range: { field: created_at, max_days: 366,
             message: "Choose a from and a to date, the first not after the second." }
    format: csv
    file: "orders-{from}-to-{to}.csv"
    columns:
      Order ID: order_code
      Date: "date(created_at)"
      Time: "time(created_at)"
      Shop: shop.name
      Customer: customer_name
      Phone: customer_phone
      Type: fulfilment
      Address: address_text
      Items: "order_items.map(i, string(i.quantity) + ' x ' + i.name + ' (' + i.unit + ')').join('; ')"
      Items total: items_total
      Delivery fee: delivery_fee
      Total: grand_total
      Payment method: payment_method
      Payment status: payment_status
      UTR: upi_reference
      Status: status
      Cancelled by: cancelled_by
      Cancel reason: cancel_reason

uploads:
  by: [owner, shopkeeper]                        # RAK Kit: shop and product photos

hooks: {}                                        # none: see docs/plans/rak-engine.md
```

## Example: a booking app

Glow Studio, a salon: customers book a service with a stylist at a time.

```yaml
# Glow Studio: a salon's appointments. Customers book a service with a
# stylist at a time; the stylist confirms it, marks it done or a no-show,
# and the owner sees the day. A request nobody confirms in 4 hours lapses.

app: glow-studio
timezone: Asia/Kolkata
currency: INR

auth:
  sign_in: [phone_otp, google]
  admin_pin: ADMIN_PIN

roles:
  owner:
    from: staff                          # ADMIN_STAFF
  stylist:
    from: stylists                       # a stylists row whose phone or email is theirs
    match: [phone, email]
    scope: { stylist: slug }             # me.scope.stylist: their row's slug, its key
  customer:
    from: signed_in
    profile: customers                   # made at first sign-in

collections:

  studio:
    singleton: true
    fields:
      name: { type: text, required: "Enter the studio's name.", max: 80 }
      phone: { type: phone, country: IN }
      address: { type: text, max: 200 }
      opens_at: { type: time_of_day, default: "10:00" }
      closes_at: { type: time_of_day, default: "20:00" }
    access: { get: anyone, update: owner }
    seed: { name: Glow Studio, address: "12 MG Road, Agra" }

  services:
    key: slug
    fields:
      slug: { type: slug, from: name }
      name: { type: text, required: "Enter the service's name.", max: 60 }
      minutes: { type: int, min: 15, max: 480, default: 30, message: "A service takes 15 minutes to 8 hours." }
      price: { type: money, min: 0, message: "Enter a price of ₹0 or more." }
      active: { type: bool, default: true }
    order: name
    access:
      list: { anyone: { where: active }, owner: all }
      get: { anyone: { where: active }, owner: all }
      create: owner
      update: owner
      delete: owner
    seed:
      columns: [name, minutes, price]
      rows:
        - [Haircut, 30, 300]
        - [Hair colour, 90, 1500]
        - [Manicure, 45, 400]

  stylists:
    key: slug                            # a ref to a stylist holds their slug
    fields:
      slug: { type: slug, from: name }
      name: { type: text, required: "Enter the stylist's name.", max: 80 }
      phone: { type: phone, country: IN, required: "Enter the stylist's 10-digit mobile number.",
               unique: "That mobile number is already a stylist's." }
      email: { type: email, lower: true }
      photo: { type: photo }
      active: { type: bool, default: true }
    access:
      list: { anyone: { where: active }, owner: all }
      get: { anyone: { where: active }, owner: all }
      create: owner
      update:
        owner: all
        stylist: { where: "slug == me.scope.stylist", fields: [photo] }
      delete: owner

  customers:
    profile_of: users
    fields:
      name: { type: text, required: "Please tell us your name.", max: 80 }
      phone: { type: phone, country: IN }
      email: { type: email, readonly: true }
    access:
      get: { customer: { where: "id == me.profile" }, owner: all }
      update: { customer: { where: "id == me.profile", fields: [name, phone] } }

  appointments:
    owner: { field: customer, is: me.profile }    # a customer's rows are their own
    key: [stylist, starts_at]                     # one appointment a stylist a time
    fields:
      code: { type: sequence, prefix: "GS-", start: 101 }
      customer: { type: ref, to: customers }
      service: { type: ref, to: services, required: "Choose a service.", message: "That service was not found." }
      stylist: { type: ref, to: stylists, required: "Choose a stylist.", message: "That stylist was not found." }
      starts_at: { type: timestamp, required: "Choose a time." }
      note: { type: text, max: 200, message: "The note is too long (200 letters at most)." }
      price: { type: money, default: "=service.price" }
      cancel_reason: { type: text, max: 200 }
      reminder_sent_at: { type: timestamp, optional: true }
    computed:
      today: "date(starts_at) == now.date"
    rules:
      - check: "starts_at > now.at"
        message: "Choose a time that has not passed."
      - check: "service.active && stylist.active"
        message: "That service or stylist is not taking bookings."
    timestamps: true
    flows:
      status:
        initial: requested
        history: appointment_events
        transitions:
          confirm:  { from: requested, to: confirmed, by: [stylist, owner] }
          done:     { from: confirmed, to: done, by: [stylist, owner] }
          no_show:  { from: confirmed, to: no_show, by: [stylist, owner] }
          cancel:
            to: cancelled
            by:
              customer:
                from: [requested, confirmed]
                refused: "This appointment can no longer be cancelled. Please call the studio."
                set: { cancel_reason: "Cancelled by the customer" }
              stylist, owner:
                from: [requested, confirmed]
                input: { reason: { type: text, required: "Write a reason for cancelling.", cut: 200 } }
                set: { cancel_reason: "=input.reason" }
          lapse:
            to: cancelled
            by:
              system:
                from: requested
                after: 4h                 # in requested this long: nobody confirmed it
                set: { cancel_reason: "Not confirmed in time" }
        refused: "This appointment cannot move to that status now."
    actions:
      reminder_sent:
        by: [stylist, owner]
        set: { reminder_sent_at: "=now" }
    access:
      list:
        customer: { order: -starts_at, limit: 100 }
        stylist: { where: "stylist == me.scope.stylist", order: starts_at, limit: 200 }
        owner: { order: starts_at, limit: 200 }
      get:
        customer: { by: code }
        stylist: { where: "stylist == me.scope.stylist" }
        owner: all
      create: customer
      expand: [service, stylist, appointment_events]
    filters:
      upcoming: "status in ['requested', 'confirmed'] && starts_at >= now.day"
      past: "status in ['done', 'no_show', 'cancelled']"

  appointment_events:
    fields:
      appointment: { type: ref, to: appointments, on_delete: cascade }
      status: { type: text }
      at: { type: timestamp, default: "=now" }
    access: { via: appointment }

views:
  booking:                                 # the booking page's one read
    by: anyone
    include:
      services: { where: active, order: name, fields: [slug, name, minutes, price] }
      stylists: { where: active, order: name, fields: [slug, name, photo] }
      studio: {}

reports:
  today:
    by: [owner, stylist]
    scope: { stylist: "stylist == me.scope.stylist" }
    values:
      booked: "appointments.filter(a, a.starts_at >= now.day && a.status in ['requested', 'confirmed']).size()"
      to_confirm: "appointments.filter(a, a.status == 'requested').size()"
      takings_this_month: "appointments.filter(a, a.starts_at >= now.month && a.status == 'done').map(a, a.price).sum()"
    lists:
      next:
        from: appointments
        where: "status in ['requested', 'confirmed'] && starts_at >= now.day"
        order: starts_at
        limit: 20
        fields: [code, starts_at, status, service.name as service, stylist.name as stylist, customer.name as customer]

exports:
  appointments:
    from: appointments
    by: owner
    range: { field: starts_at, max_days: 92, message: "Choose the first and the last day to export." }
    format: csv
    file: "appointments-{from}-to-{to}.csv"
    columns:
      Code: code
      Date: "date(starts_at)"
      Time: "time(starts_at)"
      Service: service.name
      Stylist: stylist.name
      Customer: customer.name
      Price: price
      Status: status
      Cancel reason: cancel_reason

uploads:
  by: [owner, stylist]
```

## Common mistakes

What the check answers for each, and what to write instead. A problem's
path says where it is (`collections.orders.flows.status.transitions.cancel.by.customer.when`).

**Values and expressions**

- `set: { cancel_reason: input.reason }` sets the words "input.reason":
  the check cannot see it. A value that is worked out starts with `=`:
  `cancel_reason: "=input.reason"`.
- `at: { type: timestamp, default: now }` → `'now' is not a time: for the
  moment the row is made write "=now"`. Write `default: "=now"`.
- `check: "prise > 0"` → `undeclared reference to 'prise' (did you mean
  'price'?)`: every name an expression reads is checked where it stands.
- `check: "at < now()"` → `undeclared reference to 'now'`: `now` is a
  value, not a function: `at < now`, `at < now.at`.
- `"sum(orders, o.total)"` → `found no matching overload for 'sum'`: lists
  are CEL's macros: `orders.map(o, o.total).sum()`.
- `fields: ["name.upper()"]` in a view → `'name.upper()' needs a name in
  the answer` and `undeclared reference to 'upper' (did you mean
  'upperAscii'?)`: write `"name.upperAscii() as name_caps"`.
- `message: "Enter {name"` → `is never closed with }`.
- `kind: { type: enum, values: [a, b], default: c }` → `'c' is not one of
  the values of kind: 'a' and 'b'.`; `on: { type: bool, default: "yes" }` →
  `yes is not true or false, and on is a bool.`; `at: { type: time_of_day,
  default: 7 }` → `7 is not a time of day: write hours and minutes in
  quotes, like "07:00".`

**Types and fields**

- `price: { type: decimal }` → `'decimal' is not a type. Did you mean
  money?`; `datetime` is `timestamp`, `string` is `text`, `image` is
  `photo`.
- `id: text` → `id is the engine's own (every row has an id); call the
  field something else.`
- `who: { type: ref, to: users }` → `users is RAK Kit's sign-ins, not a
  collection: point the ref to the profile collection instead.`
- `n: { type: int, required: true, optional: true }` → `The field is both
  required and optional; it is one or the other.`
- `order: [-createdAt]` → `items has no 'createdAt'. Did you mean
  created_at?`

**Roles and access**

- `access: { list: admin }` → `'admin' is no role.`: declare every role
  under `roles` (only `anyone` and `system` are there by themselves).
- `access: { list: all }` → `all is a role's terms (owner: all), not a
  role.`
- `owner: "shop == me.scope.shop"` under an access → `A role's terms are
  all, or a map of where, fields, order, limit and by, not 'shop ==
  me.scope.shop'. For a row filter write where: shop == me.scope.shop.`
- `list: { owner: { fields: [name] } }` → `fields limits what an update may
  change; list takes none.`; `list: { owner: { by: code } }` → `by names a
  row in a path, for get, update and delete; list takes none.`
- `scope: { me: nme }` on a role → `members has no field 'nme'.`: a scope
  names a field of the member row, or `id`. `scope: { me: id }` where the
  collection is named by a key → `A ref to members holds its key slug,
  not its id: scope to the key (scope: { me: slug }), so me.scope.me
  compares with a ref to it.`
- `match: [phone]` where the row's phone is typed into a form: a Google
  sign-in has no phone, and a typed one is not the person's to prove.
  Give the row a user field (`user: { type: user }`, the person who made
  it) and `match: [user]`. `match: [name]` → `members.name is a text; a
  person is matched by a phone or an email field. A user field (type:
  user) matches the RAK Kit user who made the row, whatever their phone.`
- `where:` on a staff or signed_in role → `where is for a role from a
  collection (a condition on its member row); a signed_in role takes
  none.`
- `owner: { field: user, is: me.profile }` where `user` is a user field →
  `owner.is is me.profile for a ref to the person's profile; user is a
  user field (the RAK Kit user who made the row), so write is: me.id.`
- `user: { type: user, default: "=me.id" }` → `A user field is the person
  who made the row, filled by the engine; it takes no default.`; and
  `set: { user: "=me.id" }` → `user is the person who made the row, filled
  by the engine; nothing sets it`: keep who took a step in a ref to their
  account (`"=me.scope.rider"`) or a text set to `"=me.id"`.
- A collection with `profile_of: users` and no role naming it →
  `customers is a profile, but no role makes it: give a signed_in role
  profile: customers.`
- `limits: { per_owner: … }` on a collection with no `owner` → `per_owner
  limits the rows a person owns, but items has no owner.`
- `access: { via: order, list: anyone }` → `Rows read via order take its
  access, and only the engine writes them; give list no access of its
  own.`

**Flows**

- `set: { status: closed }` in a step of `status` → `status is a flow's
  state: a transition moves it, never a set.`
- `from: open` where nothing reaches `open` → `'open' is not a state of
  status: no transition goes there and the flow does not start there.`
- `by: owner, after: 30m` → `after is a timer: the engine takes the step,
  so it is by system alone`; and a timer with no `from` → `A timer waits in
  a state: say which with from.`
- `history: order_log` whose collection lacks `status` or `at` →
  `order_log keeps the steps of status, so it has a status field (type:
  text).`
- `transition: { flow: payment, to: refund_due }` in `on_enter` where no
  step of `payment` to `refund_due` is `system`'s → `payment has no
  transition to 'refund_due' that system may take; give it one (by:
  system).`
- `when: "input.otp == delivery_otp"` answers a wrong code `409` with the
  `refused` sentence, as a step not possible now. What was sent is a
  `checks` entry: `400` with its own message, `refused` kept for the row's
  state.
- `checks` on terms `by: system`, or a timer's terms that take the
  transition's → `The system takes this step sending nothing, and checks
  check what a person sends; give the system's terms no checks (checks:
  [], or a when for a condition on the row).`

**Actions and slugs**

- `refused` on an action with no `when` → `refused is the sentence when
  the action's when does not hold, but it has no when`; and a claim
  written as a check (`check: "rider == null"`) answers the second rider
  `400`, a mistake in what they sent: what the row's state allows is
  `when` (`409`, with `refused`).

- `empty_message: true` on an action with no `input` → `empty_message
  refuses a request that sends none of the action's input, but the action
  takes no input; leave it out (or give it an input).`
- A quick edit whose input takes the field's definition (`price: { field:
  price }`) is refused in the field's words before its `checks` run: give
  the input a bare type (`price: { type: money, optional: true }`) and let
  `checks` say the sentences.
- `max_tries: 50` on a text, or a slug with no `from` → `max_tries is for a
  slug made from another field (type: slug, from: <field>): how many slugs
  are tried, and the sentence when they are all taken.`

**Rows a step makes**

- `create: { s: { into: shops, set: { kind: chemist } } }` where shops
  requires a name → `shops.name is required, and this create gives it no
  value: set it (set: { name: … }).`
- `set: { shop: "=created.shp" }` → `created.shp is no row this step makes
  before this set. Did you mean shop? It makes shop.`; `created.shop` in a
  step with no `create` → `created.shop is a row this step makes, but it
  makes none before this set`.
- `created.shop.nme` → `shops has no field nme`: a created row has its
  collection's fields.
- `into:` a profile collection → `customers is a profile, made at a
  person's first sign-in; a step makes none.`

**Checkout, reports and the file**

- `lines.into` a collection with no `quantity` → `lines holds lines, so it
  has a quantity field (type: int, min: 1).`
- `"order.filter(o, …)"` in a report → `'order' is no collection. Did you
  mean orders?`: a report reads each collection by its name.
- `scope: { orders: "…" }` in a report → `orders is a collection, not a
  role.`: a scope is per role.
- `models:` (or any key the format does not have) → `'models' is not a key
  an app.yaml takes.`
- `hooks: { place_order: … }` → `Hooks are not built yet: say what
  place_order does in the app.yaml itself, and leave hooks empty.`
