# Conformance: status

Whether rak-engine runs Sidhpura's backend as its Go code did: the
prototype's 87 checks and the checks it never had, run over HTTP against
the merged parts. Who must fix each failure is named with its smallest
reproduction.

Run it: `cd engine && CONFORMANCE_REPORT=/tmp/r.md go test ./conformance/`
(the table below is that report); on Postgres add
`PGBIN=/usr/lib/postgresql/16/bin ENGINE_TEST_PG=1`.

## Last run

2026-11-28, on mem and on pg, on `claude/rak-engine-partners` (main with
what a moved Go app's partner portal needs: a role matched by the RAK Kit
user who made its row and a `where` on that row, the row's id in
`me.scope`, rows owned by the RAK Kit user, an action's `when` and
`refused`, and rows a step makes in other collections).

**Every check passes on both stores: Sidhpura's 87 of 87, and the 91 the
prototype never had** (isolation, refusals, the race, TestRowCan's 8: what
the admin reads instead of guessing, TestMovedAppRefusals' 6: a moved Go
app's refusals in its own words, on `testdata/refusals.app.yaml`, and
TestPartnerPortal's 7: a partner portal, on `testdata/partners.app.yaml`).
The race checks run on pg alone, so mem passes 86 of them and skips the
checkout race (and runs no partners' race). `go test -race ./core/
./conformance/` passes on both.

<!-- report -->
| Test | Store | Pass | Skip | Fail |
|---|---|---:|---:|---:|
| TestRowCan | mem | 8 | 0 | 0 |
| TestPartnerPortal | mem | 6 | 0 | 0 |
| TestMovedAppRefusals | mem | 6 | 0 | 0 |
| TestSidhpura | mem | 87 | 0 | 0 |
| TestShopkeeperIsolation | mem | 18 | 0 | 0 |
| TestCustomerIsolation | mem | 14 | 0 | 0 |
| TestCheckoutRace | mem | 0 | 1 | 0 |
| TestRefusalShape | mem | 13 | 0 | 0 |
| TestUnknownIs404 | mem | 21 | 0 | 0 |
| TestRowCan | pg | 8 | 0 | 0 |
| TestPartnerPortal | pg | 7 | 0 | 0 |
| TestMovedAppRefusals | pg | 6 | 0 | 0 |
| TestSidhpura | pg | 87 | 0 | 0 |
| TestShopkeeperIsolation | pg | 18 | 0 | 0 |
| TestCustomerIsolation | pg | 14 | 0 | 0 |
| TestCheckoutRace | pg | 4 | 0 | 0 |
| TestRefusalShape | pg | 13 | 0 | 0 |
| TestUnknownIs404 | pg | 21 | 0 | 0 |
| **all** | mem | 173 | 1 | 0 |
| **all** | pg | 178 | 0 | 0 |

### Skipped (1)

| Store | Test | Check | Why |
|---|---|---|---|
| mem | TestCheckoutRace | race/(pg only) | pg only: store/mem runs one transaction at a time, so checkouts cannot race on it |
<!-- /report -->

## Failures, their owners and reproductions

None. 47 and 48 pass since flows' 7f0f889: a checkout `require` that reads
only what the request sent is a 400 (no address for a delivery), and a ref
the request names that is not the person's is a 409 (someone else's
address), as the Go code's statuses are.

`go test ./...` passes on this branch, with and without
`ENGINE_TEST_PG=1`; the failures earlier runs noted outside conformance
(cmd/rak-engine's build, core's TestOrdersExport) are fixed.

## The app.yaml

This branch carries `claude/rak-engine-sidhpura-yaml` (756a38c, through
crud): `addresses.area` is `required: true`, as the Go code refuses an address
with no area (`validate.go`, `clean`: "Choose an area from the list.", 400),
which TestRefusalShape now holds; and **`products.shop` gets `by: slug`**,
the same as conformance's own fix, which it replaced. The products' seed names each
one's shop by its slug, as the Go code seeds them (`(SELECT id FROM shops
WHERE slug = 'tanya-agency')`, `internal/db/migrations.go`), and a ref to a
collection with no key is named by its id, so Boot refused the seed.

## Contract notes (not failures)

- **A list's sort is `?sort=`**, so a field named `order` is filtered by
  `?order=<id>` (`order_items?order=<id>`), as the README's `?<field>=<value>`
  says. The isolation checks still read the lines in the order's own answer.
- **`POST /api/_timers` answers `{"ran": n, "at": "<RFC 3339>"}`**; the suite
  reads `ran` (or the prototype's `done`).
- **A create answers 201** (the Go code's); the suite takes 200 or 201.
- **A delivery code is the customer's alone**, as the Go code has it ("no
  admin query reads it"): crud's `Answer` hides a random_digits field from all
  but the order's customer, and a check holds it.
- **A row's `_can` is the engine's own judgment of each step**: TestRowCan
  takes the step `_can` leaves out and is refused it (a pickup order's
  Dispatch, 409).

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
- **Changed meaning:** 47 and 48 expect the Go code's statuses (400 and
  409), not the prototype's (409 and 400).
