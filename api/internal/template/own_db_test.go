package template

import (
	"strings"
	"testing"
)

// onFree is an app's section as the Free apps' Postgres left it: web the
// app's one server, on rak-free-db, an engine app's import off.
const onFree = `version: v1

applications:
  # The app itself.
  shop:
    application: shop   # immutable — managed by Inframan, do not edit
    namespace: shop     # immutable — managed by Inframan, do not edit

    services:
      web:
        type: web
        path: .
        port: 8080
        env:
          ENGINE_IMPORT_SQL: none
        connections:
          DATABASE_URL: postgres/rak-free-db
        build: {method: docker, dockerfile: ./Dockerfile, watch_paths: [frontend, backend]}

  shop-builder:
    application: shop-builder
    namespace: rak
    services:
      builder-shop:
        type: agent
`

func TestAnAppIsMovedToADatabaseOfItsOwnAndBack(t *testing.T) {
	st, err := FreeDatabaseOf([]byte(onFree), "shop", "rak-free-db")
	if err != nil || len(st.On) != 1 || st.On[0] != "web" || len(st.Moving) != 0 {
		t.Fatalf("on the free database: %+v %v", st, err)
	}
	out, changed, err := ApplyOwnDatabase([]byte(onFree), "shop", "rak-free-db")
	if err != nil || !changed {
		t.Fatalf("move: %v %v", changed, err)
	}
	want := strings.Replace(onFree, `    services:
      web:`, `    # The app's database: a database of its own in the infrastructure's
    # shared Postgres, moved there from the Postgres the Free apps shared.
    appstore:
      shop-db:
        app: postgres

    services:
      web:`, 1)
	want = strings.Replace(want, `          DATABASE_URL: postgres/rak-free-db
`, `          DATABASE_URL: postgres/shop-db
          RAK_OLD_DATABASE_URL: postgres/rak-free-db  # RAK: copied from once, by the release; taken out after
`, 1)
	if string(out) != want {
		t.Fatalf("moved:\n%s\nwant:\n%s", out, want)
	}
	st, err = FreeDatabaseOf(out, "shop", "rak-free-db")
	if err != nil || len(st.On) != 0 || len(st.Moving) != 1 || st.Moving[0] != "web" {
		t.Fatalf("moving: %+v %v", st, err)
	}
	// Moved, nothing more to move.
	if again, changed, err := ApplyOwnDatabase(out, "shop", "rak-free-db"); err != nil || changed || string(again) != string(out) {
		t.Fatalf("moved twice: %v %v", changed, err)
	}

	done, changed, err := DropOldDatabase(out, "shop", "rak-free-db")
	if err != nil || !changed {
		t.Fatalf("drop: %v %v", changed, err)
	}
	if want := strings.Replace(want, "          RAK_OLD_DATABASE_URL: postgres/rak-free-db  # RAK: copied from once, by the release; taken out after\n", "", 1); string(done) != want {
		t.Fatalf("dropped:\n%s\nwant:\n%s", done, want)
	}
	st, err = FreeDatabaseOf(done, "shop", "rak-free-db")
	if err != nil || len(st.On) != 0 || len(st.Moving) != 0 {
		t.Fatalf("done: %+v %v", st, err)
	}
	if again, changed, err := DropOldDatabase(done, "shop", "rak-free-db"); err != nil || changed || string(again) != string(done) {
		t.Fatalf("dropped twice: %v %v", changed, err)
	}
}

// twoServices is an app made before one server: api the backend on
// rak-free-db, web its pages, and an appstore of something else.
const twoServices = `version: v1
application: barber
namespace: barber
appstore:
  cache:
    app: redis
services:
  api:
    type: web
    connections:
      REDIS_URL: redis/cache
      DATABASE_URL: "postgres/rak-free-db"
    env:
      PORT: "8080"
  web:
    type: web
    connections:
      API_URL: service/barber/api
  builder:
    type: agent
`

func TestAnAppOfTwoServicesMovesTheOneOnTheFreeDatabase(t *testing.T) {
	out, changed, err := ApplyOwnDatabase([]byte(twoServices), "barber", "rak-free-db")
	if err != nil || !changed {
		t.Fatalf("move: %v %v", changed, err)
	}
	want := strings.Replace(twoServices, `    app: redis
`, `    app: redis
  barber-db:
    app: postgres
`, 1)
	want = strings.Replace(want, `      DATABASE_URL: "postgres/rak-free-db"
`, `      DATABASE_URL: "postgres/barber-db"
      RAK_OLD_DATABASE_URL: postgres/rak-free-db  # RAK: copied from once, by the release; taken out after
`, 1)
	if string(out) != want {
		t.Fatalf("moved:\n%s\nwant:\n%s", out, want)
	}
	st, _ := FreeDatabaseOf(out, "barber", "rak-free-db")
	if len(st.Moving) != 1 || st.Moving[0] != "api" {
		t.Fatalf("moving %+v", st)
	}
	done, changed, err := DropOldDatabase(out, "barber", "rak-free-db")
	if err != nil || !changed || !strings.Contains(string(done), `      DATABASE_URL: "postgres/barber-db"
    env:`) {
		t.Fatalf("dropped: %v %v\n%s", changed, err, done)
	}
}

func TestAnAppNotOnTheFreeDatabaseIsLeft(t *testing.T) {
	own := strings.Replace(onFree, "postgres/rak-free-db", "postgres/shop-db", 1)
	for _, f := range []string{own, strings.Replace(onFree, "        connections:\n          DATABASE_URL: postgres/rak-free-db\n", "", 1)} {
		out, changed, err := ApplyOwnDatabase([]byte(f), "shop", "rak-free-db")
		if err != nil || changed || string(out) != f {
			t.Fatalf("changed %v, %v:\n%s", changed, err, out)
		}
	}
}

func TestWhatAMoveRefuses(t *testing.T) {
	for name, f := range map[string]string{
		"flow connections": strings.Replace(onFree, "        connections:\n          DATABASE_URL: postgres/rak-free-db\n", "        connections: {DATABASE_URL: postgres/rak-free-db}\n", 1),
		"own db declared":  strings.Replace(onFree, "    services:\n      web:", "    appstore:\n      shop-db: {app: postgres}\n    services:\n      web:", 1),
		"old one there":    strings.Replace(onFree, "          DATABASE_URL: postgres/rak-free-db\n", "          DATABASE_URL: postgres/rak-free-db\n          RAK_OLD_DATABASE_URL: postgres/x\n", 1),
		"no section":       strings.Replace(onFree, "  shop:\n", "  store:\n", 1),
		"not yaml":         "a: [",
	} {
		if _, _, err := ApplyOwnDatabase([]byte(f), "shop", "rak-free-db"); err == nil {
			t.Errorf("%s: moved", name)
		}
	}
	if _, _, err := ApplyOwnDatabase([]byte(onFree), "Shop", "rak-free-db"); err == nil {
		t.Error("a slug that is none was moved")
	}
}
