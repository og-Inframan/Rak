package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

// get is an answer's status, headers and body.
func get(t *testing.T, u string) (int, http.Header, string) {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

// templateBuild is a frontend built as RAK's template builds it (Vite's
// dist: index.html, hashed files under assets/, its public files), for the
// template's routes.
func templateBuild(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"index.html":                  `<!doctype html><html><head><script type="module" src="/assets/index-D1x2y3.js"></script></head><body><div id="root"></div></body></html>`,
		"assets/index-D1x2y3.js":      "console.log('the app');",
		"assets/index-Q9r8s7.css":     "body{margin:0}",
		"favicon.svg":                 "<svg xmlns='http://www.w3.org/2000/svg'></svg>",
		"robots.txt":                  "User-agent: *",
		".well-known/assetlinks.json": "[]",
		".vite/manifest.json":         `{"secret": true}`,
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestServeHasTheTemplatesHealthPaths: the platform's checks of a RAK
// app's server (inframan.yaml's readiness and liveness probes, /healthz)
// and the app's own (/api/health) answer as the template's server answers
// them, before the engine has booted and after.
func TestServeHasTheTemplatesHealthPaths(t *testing.T) {
	base := serveFor(t, map[string]string{"ENGINE_FRONTEND_DIR": templateBuild(t)})
	code, h, body := get(t, base+"/healthz")
	if code != 200 || body != "ok" || h.Get("Cache-Control") != "no-store" || !strings.HasPrefix(h.Get("Content-Type"), "text/plain") {
		t.Fatalf("/healthz: %d %q %v", code, body, h)
	}
	code, _, body = get(t, base+"/api/health")
	if code != 200 || !strings.Contains(body, `"status":"ok"`) || !strings.Contains(body, `"database":"ready"`) {
		t.Fatalf("/api/health: %d %s", code, body)
	}
}

// TestServeWaitsForAStoppedPostgres: a Postgres that is not up when the
// engine starts is waited for; meanwhile the platform's check says the
// server is up, and the API says the app is starting.
func TestServeWaitsForAStoppedPostgres(t *testing.T) {
	real := pgtest.URL(t)
	u, err := url.Parse(real)
	if err != nil {
		t.Fatal(err)
	}
	target := u.Host
	// The database's address, where nothing listens yet.
	down := freePort(t)
	u.Host = "127.0.0.1:" + down
	port := freePort(t)
	s, err := readSettings(sidhpura, env(map[string]string{"DATABASE_URL": u.String(), "PORT": port}))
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
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("serve did not stop")
		}
	})
	base := "http://127.0.0.1:" + port
	waitFor(t, 10*time.Second, func() bool {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
		}
		return err == nil && resp.StatusCode == 200
	})
	if code, _, body := get(t, base+"/api/health"); code != 200 || !strings.Contains(body, `"database":"starting"`) {
		t.Fatalf("/api/health while the database is down: %d %s", code, body)
	}
	if code, _, body := get(t, base+"/api/c/products"); code != 503 || !strings.Contains(body, `"code":"starting"`) {
		t.Fatalf("the API while the database is down: %d %s", code, body)
	}
	waitFor(t, 10*time.Second, func() bool { return strings.Contains(logs.String(), "trying again") })

	// Postgres comes up at its address.
	ln, err := net.Listen("tcp", "127.0.0.1:"+down)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go forward(ln, target)
	waitFor(t, 45*time.Second, func() bool {
		_, _, body := get(t, base+"/api/health")
		return strings.Contains(body, `"database":"ready"`)
	})
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if code, err := getJSON(base+"/api/c/products?limit=200", nil, &page); err != nil || code != 200 || len(page.Items) != 12 {
		t.Fatalf("once Postgres is up: %d %v %d", code, err, len(page.Items))
	}
}

// TestTheAdminAndTheFrontendCoexist: /admin is the engine's admin, and a
// frontend built for the template's routes serves every path of its own
// as it did on the template's server.
func TestTheAdminAndTheFrontendCoexist(t *testing.T) {
	base := serveFor(t, map[string]string{"ENGINE_FRONTEND_DIR": templateBuild(t)})
	page := func(path string) string {
		t.Helper()
		code, h, body := get(t, base+path)
		if code != 200 {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		if strings.Contains(path, "assets/") {
			if h.Get("Cache-Control") != "public, max-age=31536000, immutable" {
				t.Fatalf("%s is not kept a year: %v", path, h)
			}
		} else if strings.HasPrefix(h.Get("Content-Type"), "text/html") && h.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s is cached: %v", path, h)
		}
		return body
	}
	app := `<div id="root"></div></body></html>`
	// The app's own paths: its page, for its router.
	for _, p := range []string{"/", "/index.html", "/orders/AD-1001", "/shop/tanya-agency?tab=drinks", "/account/addresses/new", "/administrator"} {
		if body := page(p); !strings.Contains(body, "/assets/index-D1x2y3.js") || !strings.HasSuffix(body, app) {
			t.Fatalf("%s is not the app's page: %s", p, body)
		}
	}
	if body := page("/assets/index-D1x2y3.js"); body != "console.log('the app');" {
		t.Fatalf("the app's script: %s", body)
	}
	if body := page("/favicon.svg"); !strings.Contains(body, "<svg") {
		t.Fatalf("the app's icon: %s", body)
	}
	if body := page("/robots.txt"); body != "User-agent: *" {
		t.Fatalf("a public file: %s", body)
	}
	if body := page("/.well-known/assetlinks.json"); body != "[]" {
		t.Fatalf(".well-known: %s", body)
	}
	if code, _, _ := get(t, base+"/assets/index-old.js"); code != 404 {
		t.Fatalf("a built file gone is a 404, never the page: %d", code)
	}
	if _, _, body := get(t, base+"/.vite/manifest.json"); strings.Contains(body, "secret") {
		t.Fatal("a hidden file was served")
	}
	// The engine's admin, beside it.
	for _, p := range []string{"/admin", "/admin/", "/admin/collections/orders", "/admin/orders/AD-1001"} {
		if body := page(p); !strings.Contains(body, "<title>Admin</title>") || !strings.Contains(body, "/admin/assets/") {
			t.Fatalf("%s is not the engine's admin: %.200s", p, body)
		}
	}
	_, _, admin := get(t, base+"/admin/")
	script := admin[strings.Index(admin, "/admin/assets/"):]
	script = script[:strings.Index(script, `"`)]
	if body := page(script); len(body) < 1000 {
		t.Fatalf("the admin's script %s: %d bytes", script, len(body))
	}
	// The API is the engine's: JSON, never the page.
	if code, h, body := get(t, base+"/api/c/categories"); code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "application/json") ||
		!strings.Contains(body, "beverages") {
		t.Fatalf("the API: %d %s", code, body)
	}
	for _, p := range []string{"/api/admin/check", "/api/catalog", "/api/nothing"} {
		if code, h, body := get(t, base+p); code != 404 || !strings.HasPrefix(h.Get("Content-Type"), "application/json") ||
			strings.Contains(body, "<html") {
			t.Fatalf("%s: %d %s", p, code, body)
		}
	}
}

// forward sends every connection to ln on to target.
func forward(ln net.Listener, target string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			up, err := net.Dial("tcp", target)
			if err != nil {
				return
			}
			defer up.Close()
			go func() { _, _ = io.Copy(up, c); _ = up.Close() }()
			_, _ = io.Copy(c, up)
		}()
	}
}

func waitFor(t *testing.T, d time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %v", d)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// syncBuffer is a buffer logs are written to from the server's goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
