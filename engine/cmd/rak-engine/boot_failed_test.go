package main

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

// serveFile runs serve on the app.yaml at path with vars until the test
// ends, and is its address and its log.
func serveFile(t *testing.T, path string, vars map[string]string) (string, *syncBuffer) {
	t.Helper()
	port := freePort(t)
	vars["PORT"] = port
	s, err := readSettings(path, env(vars))
	if err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveUntil(ctx, s, slog.New(slog.NewTextHandler(&logs, nil))) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve stopped with %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("serve did not stop")
		}
	})
	base := "http://127.0.0.1:" + port
	waitFor(t, 10*time.Second, func() bool {
		var h map[string]any
		code, err := getJSON(base+"/api/health", nil, &h)
		return err == nil && code == 200
	})
	return base, &logs
}

// health is /api/health's answer.
func health(t *testing.T, base string) map[string]any {
	t.Helper()
	var h map[string]any
	if code, err := getJSON(base+"/api/health", nil, &h); err != nil || code != 200 {
		t.Fatalf("/api/health: %d %v", code, err)
	}
	return h
}

// A boot the app's own file refuses is never tried again: the server
// serves on, /api/health says "failed" with the boot's error (what RAK
// fails the release with and hands its builder), and the API says it is not
// there. Here a seed row its rule refuses, which rak-engine check passes:
// the rule is run as the row is made.
func TestABootTheFileRefusesIsSaidFailed(t *testing.T) {
	app := write(t, `app: seeds
timezone: Asia/Kolkata
collections:
  dishes:
    fields:
      name: { type: text, required: true }
      price: { type: int }
    rules:
      - check: "price > 0"
        message: "A dish has a price."
    access:
      list: anyone
    seed:
      - { name: Dal, price: 0 }
`)
	if problems := checkFile(app); len(problems) != 0 {
		t.Fatalf("the check refuses the file already: %v", problems)
	}
	base, logs := serveFile(t, app, map[string]string{})
	waitFor(t, 10*time.Second, func() bool { return health(t, base)["database"] == "failed" })
	h := health(t, base)
	why, _ := h["error"].(string)
	if !strings.Contains(why, "seeding dishes") || !strings.Contains(why, "A dish has a price") {
		t.Fatalf("the failed boot's error: %v", h)
	}
	if code, _, body := get(t, base+"/api/c/dishes"); code != 503 || !strings.Contains(body, `"code":"starting"`) {
		t.Fatalf("the API once the boot failed: %d %s", code, body)
	}
	if strings.Contains(logs.String(), "trying again") || !strings.Contains(logs.String(), "will not try again") {
		t.Fatalf("a refused boot was tried again, or not said: %s", logs.String())
	}
}

// A field whose type changed under rows that hold it is refused by every
// boot on that database: the release's server says so as a failed boot
// rather than "starting" for ten minutes and a restart.
func TestAMigrationTheRowsRefuseIsSaidFailed(t *testing.T) {
	url := pgtest.URL(t)
	before := write(t, `app: tiffin
timezone: Asia/Kolkata
collections:
  meals:
    fields:
      name: { type: text, required: true }
      size: { type: text }
    access:
      list: anyone
    seed:
      - { name: Thali, size: large }
`)
	base, _ := serveFile(t, before, map[string]string{"DATABASE_URL": url})
	waitFor(t, 30*time.Second, func() bool { return health(t, base)["database"] == "ready" })

	after := write(t, `app: tiffin
timezone: Asia/Kolkata
collections:
  meals:
    fields:
      name: { type: text, required: true }
      size: { type: int }
    access:
      list: anyone
`)
	base, _ = serveFile(t, after, map[string]string{"DATABASE_URL": url})
	waitFor(t, 30*time.Second, func() bool { return health(t, base)["database"] == "failed" })
	why, _ := health(t, base)["error"].(string)
	if !strings.Contains(why, "collections.meals.fields.size: the column holds text and the field is now a whole number") {
		t.Fatalf("the failed boot's error: %q", why)
	}
}
