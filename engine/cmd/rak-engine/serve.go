package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/engine/api"
	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/kit"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
	"github.com/og-inframan/rak/engine/store/pg"
)

// settings are serve's, read from the environment.
type settings struct {
	app         *spec.App
	appPath     string
	databaseURL string
	maxConns    int
	port        string
	frontend    string
	staff       []kit.Staff
	pin         string
	testAuth    bool
	testTimers  bool
	rakOrigin   string
	kit         kit.Config
}

// readSettings reads serve's settings, refusing what is wrong in a
// sentence that says which.
func readSettings(appPath string, getenv func(string) string) (settings, error) {
	s := settings{
		appPath:     appPath,
		databaseURL: strings.TrimSpace(getenv("DATABASE_URL")),
		port:        strings.TrimSpace(getenv("PORT")),
		frontend:    strings.TrimSpace(getenv("ENGINE_FRONTEND_DIR")),
		testAuth:    getenv("ENGINE_TEST_AUTH") == "1",
		testTimers:  getenv("ENGINE_TEST_TIMERS") == "1",
		rakOrigin:   strings.TrimSpace(getenv("RAK_ORIGIN")),
		maxConns:    8,
		kit: kit.Config{
			URL:       strings.TrimRight(strings.TrimSpace(getenv("RAK_KIT_URL")), "/"),
			Key:       strings.TrimSpace(getenv("RAK_KIT_KEY")),
			PublicURL: kit.OriginOf(getenv("APP_PUBLIC_URL")),
		},
	}
	if s.port == "" {
		s.port = "8080"
	}
	if v := strings.TrimSpace(getenv("ENGINE_DB_MAX_CONNS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return s, fmt.Errorf("ENGINE_DB_MAX_CONNS is %q: a number of connections, 1 or more", v)
		}
		s.maxConns = n
	}
	app, err := spec.Load(appPath)
	if err != nil {
		return s, fmt.Errorf("%s: %w", appPath, err)
	}
	s.app = app
	if v := getenv("ADMIN_STAFF"); strings.TrimSpace(v) != "" {
		list, err := kit.ParseStaff(v)
		if err != nil {
			return s, err
		}
		s.staff = list
	}
	if name := strings.TrimSpace(app.Auth.AdminPIN); name != "" {
		s.pin = strings.TrimSpace(getenv(name))
	}
	return s, nil
}

// serve is the app's server: it listens at once, boots the engine behind
// it (503 "starting" until then), runs the timers every minute, and stops
// gracefully on SIGTERM.
func serve(args []string, stderr io.Writer) int {
	f := newFlags("serve", stderr)
	path, err := f.parse(args)
	if err != nil {
		return 2
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	s, err := readSettings(path, os.Getenv)
	if err != nil {
		log.Error("rak-engine: cannot serve", "error", err.Error())
		return 1
	}
	// An app the engine would refuse is refused before anything listens,
	// with check's sentences.
	if problems := checkFile(path); len(problems) > 0 {
		log.Error("rak-engine: the app.yaml is not valid", "app", path, "problems", problems)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := serveUntil(ctx, s, log); err != nil {
		log.Error("rak-engine: stopped", "error", err.Error())
		return 1
	}
	return 0
}

// serveUntil serves s until ctx ends or a fatal error.
func serveUntil(ctx context.Context, s settings, log *slog.Logger) error {
	// RAK Kit's users and sessions: in the app's Postgres (a small pool of
	// its own, in schema public), or in memory with no DATABASE_URL.
	var kstore kit.Store
	var kpool *pgxpool.Pool
	if s.databaseURL != "" {
		cfg, err := pgxpool.ParseConfig(s.databaseURL)
		if err != nil {
			return errors.New("DATABASE_URL is not a Postgres connection string")
		}
		cfg.MaxConns = 2
		kpool, err = pgxpool.NewWithConfig(ctx, cfg) // connects as it is used
		if err != nil {
			return fmt.Errorf("RAK Kit's pool: %w", err)
		}
		defer kpool.Close()
		kstore = kit.NewPGStore(kpool)
	} else {
		log.Warn("rak-engine: no DATABASE_URL: the app's data and sign-ins are kept in memory and lost when it stops")
		kstore = kit.NewMemStore()
	}
	kcfg := s.kit
	kcfg.Logger = log
	k := kit.New(kstore, kcfg)
	if !k.Configured() {
		log.Warn("rak-engine: RAK_KIT_URL or RAK_KIT_KEY is not set: sign-in and uploads answer that they are not set up")
	}
	var pin *kit.PIN
	if s.pin != "" {
		pin = kit.NewPIN(s.pin, nil)
	}
	if s.testAuth {
		log.Warn("rak-engine: ENGINE_TEST_AUTH=1: X-Test-User signs any request in; never in an app people use")
	}

	// The engine once it has booted, and its store.
	type up struct {
		e  *core.Engine
		db store.DB
	}
	var ready atomic.Pointer[up]
	engine := func() *core.Engine {
		if u := ready.Load(); u != nil {
			return u.e
		}
		return nil
	}
	srv, err := api.New(nil, api.Options{
		FrontendDir: s.frontend,
		TestAuth:    s.testAuth,
		TestTimers:  s.testTimers,
		Engine:      engine,
		Kit:         k,
		PIN:         pin,
		AdminFS:     adminFS(),
		RAKOrigin:   s.rakOrigin,
		Log:         log,
	})
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", ":"+s.port)
	if err != nil {
		return err
	}
	served := make(chan error, 1)
	go func() { served <- srv.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	log.Info("rak-engine: listening", "addr", ln.Addr().String(), "app", s.app.Name, "kit", kcfg)

	booted := make(chan error, 1)
	go func() {
		e, db, err := boot(ctx, s, k, log)
		if err != nil {
			booted <- err
			return
		}
		ready.Store(&up{e: e, db: db})
		log.Info("rak-engine: ready", "app", s.app.Name)
		go timers(ctx, e, log)
		booted <- nil
	}()

	var failed error
	select {
	case <-ctx.Done():
	case err := <-served:
		failed = fmt.Errorf("the server stopped: %w", err)
	case err := <-booted:
		if err != nil {
			failed = err
			break
		}
		select {
		case <-ctx.Done():
		case err := <-served:
			failed = fmt.Errorf("the server stopped: %w", err)
		}
	}
	// Requests under way finish; a new release's pod takes the next ones.
	if err := srv.ShutdownWithTimeout(20 * time.Second); err != nil {
		log.Warn("rak-engine: shutting down", "error", err)
	}
	if u := ready.Load(); u != nil {
		u.db.Close()
	}
	return failed
}

// boot opens the store and boots the engine on it, trying again (1 s, 2 s,
// … every 30 s) while the database does not answer, and giving up after
// about ten minutes, so the platform starts the pod again with what it
// logged. A store that is not built, or an app the engine refuses, is not
// tried again.
func boot(ctx context.Context, s settings, k *kit.Kit, log *slog.Logger) (*core.Engine, store.DB, error) {
	opts := core.Options{Staff: kit.StaffWho(s.staff), Log: log}
	var memDB store.DB
	wait := time.Second
	for try := 1; ; try++ {
		var db store.DB
		var err error
		if s.databaseURL == "" {
			if memDB == nil {
				memDB = mem.New()
			}
			db = memDB
		} else {
			// The kit's users first: an app's profile rows refer to them.
			if err = k.Migrate(ctx); err == nil {
				db, err = pg.Open(ctx, s.databaseURL, s.maxConns)
			}
			if errors.Is(err, pg.ErrNotBuilt) {
				return nil, nil, errors.New("this engine was built without its Postgres store; run it with no DATABASE_URL to keep the data in memory")
			}
		}
		var e *core.Engine
		if err == nil {
			e, err = core.New(s.app, db, opts)
			if err != nil {
				db.Close()
				return nil, nil, err
			}
			err = e.Boot(ctx)
			if err == nil {
				return e, db, nil
			}
			if s.databaseURL != "" {
				db.Close()
			}
		}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if try == 1 || try%5 == 0 {
			log.Warn("rak-engine: the engine has not booted yet; trying again until the database answers", "try", try, "error", err.Error())
		}
		if try == 25 {
			return nil, nil, fmt.Errorf("the engine did not boot in %d tries: %w", try, err)
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(wait*2, 30*time.Second)
	}
}

// timers takes every system transition whose time has come, every minute,
// until ctx ends.
func timers(ctx context.Context, e *core.Engine, log *slog.Logger) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	quietNotBuilt := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		at := time.Now()
		if e.Clock != nil {
			at = e.Clock()
		}
		tctx, cancel := context.WithTimeout(ctx, 50*time.Second)
		n, err := e.RunTimers(tctx, at)
		cancel()
		var r *core.Refusal
		switch {
		case errors.As(err, &r) && r.Code == "not_built":
			if !quietNotBuilt {
				log.Warn("rak-engine: the timers are not built into this engine yet")
				quietNotBuilt = true
			}
		case err != nil:
			log.Error("rak-engine: the timers failed", "error", err.Error())
		case n > 0:
			log.Info("rak-engine: timers ran", "steps", n)
		}
	}
}
