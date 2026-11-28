# Conformance: status

Whether rak-engine runs Sidhpura's backend as its Go code did: the
prototype's 87 checks and the checks it never had, run over HTTP against
the merged parts. Who must fix each failure is named with its smallest
reproduction.

Run it: `cd engine && CONFORMANCE_REPORT=/tmp/r.md go test ./conformance/`
(the table below is that report); on Postgres add
`PGBIN=/usr/lib/postgresql/16/bin ENGINE_TEST_PG=1`.

## Last run

2026-11-28, on `claude/rak-engine-conformance`, which merges
the parts at: spec `e2bebc6`, expr `dd98ecb`, crud `446861c`, flows
`1c44fd1`, reads `6eed4a1`, api `8baf194`. Not landed: **pg** (no commits;
`store/pg/pgtest` is not there, so nothing ran on Postgres), admin.

<!-- report -->
| Test | Store | Pass | Skip | Fail |
|---|---|---:|---:|---:|
| TestSidhpura | mem | 85 | 0 | 2 |
| TestShopkeeperIsolation | mem | 17 | 0 | 0 |
| TestCustomerIsolation | mem | 14 | 0 | 0 |
| TestCheckoutRace | mem | 0 | 1 | 0 |
| TestRefusalShape | mem | 13 | 0 | 0 |
| TestUnknownIs404 | mem | 21 | 0 | 0 |
| **all** | mem | 150 | 1 | 2 |

### Failing (2)

| Store | Test | Check | Why |
|---|---|---|---|
| mem | TestSidhpura | checkout/47. delivery with no address is refused | the status: want the Go code's 400 (the prototype expected 409): POST /api/c/orders/checkout → 409 {"error":"Choose a delivery address.","code":"conflict"} |
| mem | TestSidhpura | checkout/48. someone else's address is refused | the status: want the Go code's 409 (the prototype expected 400): POST /api/c/orders/checkout → 400 {"error":"Choose one of your saved addresses.","code":"invalid","field":"address"} |

### Skipped (1)

| Store | Test | Check | Why |
|---|---|---|---|
| mem | TestCheckoutRace | race/(pg only) | pg only: store/mem runs one transaction at a time, so checkouts cannot race on it |
<!-- /report -->

## Failures, their owners and reproductions

**47 and 48: statuses only (owner: a decision, then spec/testdata or flows).**
The sentences are right; the statuses are the prototype's, not the Go code's.
The task makes the Go code the truth for statuses, so the suite expects its.

- 47 — as a customer, `POST /api/c/orders/checkout`
  `{"shop":"tanya-agency","customer_name":"Ramesh","customer_phone":"9811111111","fulfilment":"delivery","payment_method":"cod","items":[{"product":"<Sprite's id>","qty":1}]}`
  answers 409 `conflict`. The Go code answers 400 (`orderrules.go`, `clean`:
  a request missing its address is a wrong request, checked before the shop is
  even read). The app.yaml says it as a checkout `require`, which the engine
  answers 409.
- 48 — the same with `"address":"<another customer's address id>"` answers
  400 `invalid`, field `address`. The Go code answers 409 (`orders.go`,
  `create`: a `shortError`). The app.yaml says it as `owned: true` on the
  ref, which the engine answers 400.

Neither the format nor the engine has a way to give a `require` or an owned
ref another status, and Sidhpura's frontend shows the sentence whatever the
status (`frontend/src/rak/http.js`, `sentenceOf`). Either the format gains it
(spec, then testdata), or the prototype's statuses are accepted and these two
checks go back to them.

## Failing outside conformance, in the merged tree

`go test ./...` on this branch: these are the parts' own tests, failing only
once the parts are merged (each passes on its own branch). Not fixed here.

| Package | Test | Owner | What |
|---|---|---|---|
| core | TestSchemaGolden (4) | reads | the goldens predate `by: slug` on products.shop: `-update` rewrites them |
| core | TestADashboardReadsOnlyTheOrdersItsValuesKeep | reads | read 5 orders, want 6 (Mohan's missing) |
| core | TestKeyedRefsAndScope, TestSidhpuraOrders | crud | an order's `shop` is now answered expanded (the shop's row), where the tests want its id |
| core | TestSidhpuraRoles | crud | "one profile each: 3" |
| spec | TestLoadSidhpuraCustomers | spec | `addresses.area` is now `required: true` in the app.yaml (crud's yaml fix); the exact model wants it not |
| spec | TestValidateRefuses/owned_without_an_owner | spec | the test's surgery string `shop: { type: ref, to: shops, by: slug,` is now in the file twice |

## The app.yaml

Conformance's one change, the same as crud's (756a38c, which this branch now
carries): **`products.shop` gets `by: slug`**. The products' seed names each
one's shop by its slug, as the Go code seeds them (`(SELECT id FROM shops
WHERE slug = 'tanya-agency')`, `internal/db/migrations.go`), and a ref to a
collection with no key is named by its id, so Boot refused the seed.

## Contract notes (not failures)

- **`?order=` is the sort, so a field named `order` cannot be filtered.**
  `GET /api/c/order_items?order=<id>` answers 400 "A list of order items
  cannot be sorted by <id>". The README's `?<field>=<value>` and its
  `?filter=&q=&order=&limit=&after=` collide for order_items and
  order_events. The isolation checks read any refusal as nothing seen; the
  lines are read in the order's own answer. Owner: api (README).
- **`POST /api/_timers` answers `{"done": n}`**, as the prototype did; the
  README says only "how many". The suite reads `done`.
- **A create answers 201** here; the README names no status. The suite takes
  200 or 201.
- **A delivery code is the customer's alone**, as the Go code has it ("no
  admin query reads it"): crud's `Answer` already hides a random_digits field
  from all but the order's customer, and a check holds it.

## Translations from the prototype

Noted at each check; these are all of them.

- PocketBase's records API is `/api/c/<coll>[/<id>]`; `/api/engine/…` loses
  `/engine`; a filter `slug='x'` is `?slug=x`.
- People sign in with `X-Test-User`, the phone as RAK Kit gives it (+91…);
  the owner is `ADMIN_STAFF`'s owner@test.in; the prototype's superuser (who
  ran the timers) is the owner.
- A refusal's sentence is its `error` (PocketBase's `message`).
- A create succeeds with 200 or 201 (PocketBase 200, the Go code 201).
- An order's lines and history are read from the order's own answer (its
  `expand`), not by listing `order_items` and `order_events`.
- "Only the owner adds shops" and the other `code != 200` checks: any 4xx.
- **Changed meaning:** 47 and 48 expect the Go code's statuses (above).
