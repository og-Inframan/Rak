package template

import (
	"strings"
	"testing"
)

// An engine app moved onto the shared database has its import turned off
// in its own service's env, where it connects there; nothing else of the
// file changes, and a file with it off already is left as it is.
func TestApplyNoEngineImportTurnsTheImportOffOnTheSharedDatabase(t *testing.T) {
	moved := `version: v1
applications:
  shop:
    application: shop
    namespace: shop
    appstore:
      shop-db:
        app: postgres
    services:
      # The app, at its public HTTPS address.
      web:
        type: web
        path: frontend
        port: 8080
        auto_domain: true
        connections:
          DATABASE_URL: postgres/rak-free-db
      api:
        type: web
        env:
          LOG_LEVEL: info # kept
        connections:
          DATABASE_URL: postgres/rak-free-db
      other:
        type: web
        connections:
          DATABASE_URL: postgres/shop-db
  shop-builder:
    application: shop-builder
    services:
      builder-shop:
        type: agent
        connections:
          DATABASE_URL: postgres/rak-free-db
`
	out, changed, err := ApplyNoEngineImport([]byte(moved), "shop", "rak-free-db")
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	want := strings.Replace(moved, "        auto_domain: true\n", "        auto_domain: true\n        env:\n          ENGINE_IMPORT_SQL: none\n", 1)
	want = strings.Replace(want, "          LOG_LEVEL: info # kept\n", "          LOG_LEVEL: info # kept\n          ENGINE_IMPORT_SQL: none\n", 1)
	if string(out) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	// Off, it is not written again.
	if again, changed, err := ApplyNoEngineImport(out, "shop", "rak-free-db"); err != nil || changed || string(again) != string(out) {
		t.Fatalf("again: %v %v", changed, err)
	}
	// An app on its own database runs its import as before.
	own := strings.ReplaceAll(moved, "postgres/rak-free-db", "postgres/shop-db")
	if _, changed, err := ApplyNoEngineImport([]byte(own), "shop", "rak-free-db"); err != nil || changed {
		t.Fatalf("on its own database: %v %v", changed, err)
	}
	// A project of one application.
	one := "version: v1\napplication: shop\nappstore:\n  shop-db: {app: postgres}\nservices:\n  web:\n    type: web\n    connections: {DATABASE_URL: postgres/rak-free-db}\n"
	out, changed, err = ApplyNoEngineImport([]byte(one), "shop", "rak-free-db")
	if err != nil || !changed || !strings.Contains(string(out), "    env:\n      ENGINE_IMPORT_SQL: none\n") {
		t.Fatalf("one application: %v %v\n%s", changed, err, out)
	}
	// What RAK cannot add to is refused, saying so.
	for name, f := range map[string]string{
		"a service on one line": "version: v1\napplication: shop\nservices:\n  web: {type: web, connections: {DATABASE_URL: postgres/rak-free-db}}\n",
		"env on one line":       "version: v1\napplication: shop\nservices:\n  web:\n    type: web\n    env: {A: b}\n    connections: {DATABASE_URL: postgres/rak-free-db}\n",
	} {
		if _, _, err := ApplyNoEngineImport([]byte(f), "shop", "rak-free-db"); err == nil || !strings.Contains(err.Error(), "cannot turn the engine's import off") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := ApplyNoEngineImport([]byte(moved), "shop", "Bad Name"); err == nil {
		t.Fatal("a bad install name was taken")
	}
}

func TestDeclaresOwnDatabase(t *testing.T) {
	for f, want := range map[string]bool{
		"version: v1\napplications:\n  shop:\n    appstore:\n      shop-db: {app: postgres}\n    services: {}\n": true,
		"version: v1\napplication: shop\nappstore:\n  shop-db: {app: postgres}\nservices: {}\n":                  true,
		"version: v1\napplications:\n  shop:\n    services: {}\n":                                                false,
		"version: v1\napplications:\n  shop:\n    appstore:\n      other-db: {app: postgres}\n":                  false,
		"version: v1\napplications:\n  other:\n    appstore:\n      shop-db: {app: postgres}\n":                  false,
		"not: [yaml": false,
	} {
		if got := DeclaresOwnDatabase([]byte(f), "shop"); got != want {
			t.Errorf("%q: %v", f, got)
		}
	}
}
