package conformance

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/og-inframan/rak/engine/api"
	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// appFile is the app under test.
const appFile = "../testdata/sidhpura.app.yaml"

// staff is ADMIN_STAFF: the owner signs in as owner@test.in.
var staff = []string{"owner@test.in"}

// ist is the app's time zone.
var ist = func() *time.Location {
	l, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		return time.FixedZone("IST", 5*3600+1800)
	}
	return l
}()

// clock is the engine's and the in-memory store's time. On mem it starts at
// a fixed instant (noon in Sidhpura, so "today" and the shops' hours never
// straddle midnight) and moves a millisecond each time it is read, so rows
// written one after the other (an order's history) are in order. On pg it
// is the real time, as the database's own now() is.
type clock struct {
	mu   sync.Mutex
	at   time.Time
	real bool
}

// memEpoch is where mem's clock starts: 2026-11-28 12:00 in Asia/Kolkata.
var memEpoch = time.Date(2026, 11, 28, 12, 0, 0, 0, ist).UTC()

func (c *clock) Now() time.Time {
	if c.real {
		return time.Now().UTC()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(time.Millisecond)
	return c.at
}

// today is the date in the app's zone, as an export's from and to are written.
func (c *clock) today() string {
	if c.real {
		return time.Now().In(ist).Format("2006-01-02")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at.In(ist).Format("2006-01-02")
}

// backend is a store the suite runs on.
type backend struct {
	name string
	// open is a new, empty database for one server; it skips the test
	// where the store cannot be had.
	open func(t *testing.T, c *clock) store.DB
	// realClock: the store keeps its own time (pg's now()), so the engine
	// must read the real time too.
	realClock bool
}

// openPG is the Postgres backend, set by pg_test.go once store/pg/pgtest has
// landed: a throwaway database for one server.
var openPG func(t *testing.T) store.DB

// backends are the stores to run on: mem always, pg with ENGINE_TEST_PG=1.
func backends() []backend {
	bs := []backend{{name: "mem", open: func(t *testing.T, c *clock) store.DB {
		db := mem.New()
		db.Clock = c.Now
		return db
	}}}
	if os.Getenv("ENGINE_TEST_PG") == "1" {
		bs = append(bs, backend{name: "pg", realClock: true, open: func(t *testing.T, c *clock) store.DB {
			if openPG == nil {
				skipBoot(t, "pg", "store/pg/pgtest has not landed in this tree")
			}
			return openPG(t)
		}})
	}
	return bs
}

// eachBackend runs fn once per backend, as a subtest named for it.
func eachBackend(t *testing.T, fn func(t *testing.T, b backend)) {
	for _, b := range backends() {
		b := b
		t.Run(b.name, func(t *testing.T) { fn(t, b) })
	}
}

// server is the engine running one app on one fresh database, listening on
// a loopback port.
type server struct {
	backend string
	url     string
	clock   *clock
	engine  *core.Engine
	http    *http.Client
}

// boot starts a server of Sidhpura's app on a new database of b. It skips
// the test, naming the part, where a part it needs is not built yet; it
// fails the test where a built part refuses to start.
func boot(t *testing.T, b backend) *server {
	t.Helper()
	return bootFile(t, b, appFile)
}

// bootFile is boot of the app.yaml at file (its staff the suite's).
func bootFile(t *testing.T, b backend, file string) *server {
	t.Helper()
	app, err := spec.Load(file)
	if err != nil {
		if part, ok := notBuilt(err, "spec"); ok {
			skipBoot(t, part, "spec.Load: "+err.Error())
		}
		t.Fatalf("boot: the app.yaml does not load (owner: spec, or testdata if the file is wrong): %v", err)
	}
	clk := &clock{at: memEpoch, real: b.realClock}
	db := b.open(t, clk)
	t.Cleanup(db.Close)

	logOut := io.Discard
	if os.Getenv("CONFORMANCE_LOG") == "1" {
		logOut = os.Stderr
	}
	e, err := core.New(app, db, core.Options{
		Staff: staff,
		Clock: clk.Now,
		Log:   slog.New(slog.NewTextHandler(logOut, nil)),
	})
	if err != nil {
		if part, ok := notBuilt(err, "crud"); ok {
			skipBoot(t, part, "core.New: "+err.Error())
		}
		t.Fatalf("boot: core.New refuses the app (owner: crud, or the part whose expression fails): %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := e.Boot(ctx); err != nil {
		if part, ok := notBuilt(err, "crud"); ok {
			skipBoot(t, part, "Engine.Boot: "+err.Error())
		}
		t.Fatalf("boot: Engine.Boot fails (owner: crud for seeds, %s for the migration): %v", b.name, err)
	}
	fapp, err := api.New(e, api.Options{TestAuth: true, TestTimers: true})
	if err != nil {
		if part, ok := notBuilt(err, "api"); ok {
			skipBoot(t, part, "api.New: "+err.Error())
		}
		t.Fatalf("boot: api.New fails (owner: api): %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("boot: listen: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		done <- fapp.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true})
	}()
	t.Cleanup(func() {
		_ = fapp.ShutdownWithTimeout(5 * time.Second)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})
	s := &server{
		backend: b.name,
		url:     "http://" + ln.Addr().String(),
		clock:   clk,
		engine:  e,
		http:    &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 64}},
	}
	waitUp(t, s)
	return s
}

// waitUp waits for the listener to answer anything.
func waitUp(t *testing.T, s *server) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := s.http.Get(s.url + "/api/me")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("boot: the server never answered: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// skipBoot skips a whole test whose server cannot start, naming the part,
// and records it once in the report.
func skipBoot(t *testing.T, part, detail string) {
	t.Helper()
	recordBoot(t.Name(), part, detail)
	t.Skipf("not built: %s (%s)", part, detail)
}

// notBuilt says whether err is a part's "not built yet", and which part: the
// skeleton's sentinels say "<part>: not built yet", core's stubs a 501
// not_built refusal (guess is the part the caller was asking).
func notBuilt(err error, guess string) (string, bool) {
	if err == nil {
		return "", false
	}
	msg := err.Error()
	for _, p := range []string{"spec", "expr", "pg", "api", "mem", "core"} {
		if strings.Contains(msg, p+": not built") {
			if p == "core" {
				return guess, true
			}
			return p, true
		}
	}
	var r *core.Refusal
	if errors.As(err, &r) && r.Code == "not_built" {
		return guess, true
	}
	if strings.Contains(msg, "not built") {
		return guess, true
	}
	return "", false
}
