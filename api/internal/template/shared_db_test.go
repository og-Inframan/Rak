package template

import (
	"strings"
	"testing"
)

func TestApplySharedDatabaseMovesTheAppsOwnDatabase(t *testing.T) {
	two := `version: v1
applications:
  shop:
    application: shop
    namespace: shop
    appstore:
      shop-db:
        app: postgres
    services:
      api:
        type: web
        connections:
          DATABASE_URL: postgres/shop-db # RAK's
      web:
        type: web
        connections:
          API_URL: service/shop/api
  shop-builder:
    application: shop-builder
    services:
      builder-shop:
        type: agent
        connections:
          DATABASE_URL: postgres/shop-db
`
	out, changed, err := ApplySharedDatabase([]byte(two), "shop", "rak-free-db")
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	want := strings.Replace(two, "DATABASE_URL: postgres/shop-db # RAK's", "DATABASE_URL: postgres/rak-free-db # RAK's", 1)
	if string(out) != want {
		t.Fatalf("got:\n%s", out)
	}
	// Moved, it is not moved again.
	if again, changed, err := ApplySharedDatabase(out, "shop", "rak-free-db"); err != nil || changed || string(again) != string(out) {
		t.Fatalf("again: %v %v", changed, err)
	}

	// A project made before: one application, the app and its builder.
	one := "version: v1\napplication: shop\nservices:\n  api:\n    connections: {DATABASE_URL: postgres/shop-db}\n"
	out, changed, err = ApplySharedDatabase([]byte(one), "shop", "rak-free-db")
	if err != nil || !changed || string(out) != strings.Replace(one, "postgres/shop-db", "postgres/rak-free-db", 1) {
		t.Fatalf("one application: %v %v\n%s", changed, err, out)
	}

	// The frontend alone has nothing to move.
	front := "version: v1\napplications:\n  shop:\n    services:\n      web: {type: web, path: frontend}\n"
	if _, changed, err := ApplySharedDatabase([]byte(front), "shop", "rak-free-db"); err != nil || changed {
		t.Fatalf("frontend alone: %v %v", changed, err)
	}
	if _, _, err := ApplySharedDatabase([]byte(two), "shop", "Bad Name"); err == nil {
		t.Fatal("a bad install name was taken")
	}
}
