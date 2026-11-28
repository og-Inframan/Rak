// Package conformance is rak-engine's acceptance suite: whether the engine
// runs Sidhpura's backend (testdata/sidhpura.app.yaml) as its Go code did.
//
// The suite is in this package's tests. It boots the engine in-process
// (api.New over core.New over a store: store/mem always, store/pg with
// ENGINE_TEST_PG=1) and talks to it over HTTP, as the app's frontend would,
// through the routes engine/README.md names. People are signed in with
// X-Test-User (ENGINE_TEST_AUTH), and timers are run with POST /api/_timers
// (ENGINE_TEST_TIMERS).
//
//   - TestSidhpura: the prototype's 87 checks
//     (testdata/test_sidhpura_v0.py), in its order, each named
//     "<area>/<number>. <what it checks>" so a failure names its area.
//   - TestShopkeeperIsolation, TestCustomerIsolation: a shopkeeper never
//     reads or writes another shop's rows, a customer never another
//     customer's, by any route.
//   - TestCheckoutRace: checkouts racing for the last units (pg only).
//   - TestRefusalShape, TestUnknownIs404: the HTTP contract's refusals.
//   - TestRowCan: each row's _can (the steps and writes the engine would
//     let the person take on it now), and the schema's staff, own
//     collections, what an action sets, value types and report lists:
//     what the auto-admin reads instead of guessing.
//
// A check whose part of the engine is not built yet (a route answering 501
// not_built, or a part that does not boot) is skipped, naming the part, so
// `go test ./...` passes while the engine is being built.
//
//	go test ./conformance/
//	CONFORMANCE_REPORT=/tmp/report.md go test ./conformance/   # a table of every check's outcome
//	PGBIN=/usr/lib/postgresql/16/bin ENGINE_TEST_PG=1 go test ./conformance/
//
// STATUS.md is the suite's last run over the merged parts: what passes,
// skips and fails, and who must fix each failure.
package conformance
