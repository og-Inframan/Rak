package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	"github.com/og-inframan/rak/engine/payments"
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
	maxConns    int // the engine's pool; 0 is pg's default
	port        string
	frontend    string
	staff       []kit.Staff
	pin         string
	testAuth    bool
	testTimers  bool
	// localSignIn is ENGINE_LOCAL_SIGNIN=1: the named test people sign in
	// (api's local.go), and host loopback alone.
	localSignIn bool
	// host is the address serve listens on (ENGINE_HOST): every address
	// where "", loopback alone with a test sign-in on.
	host      string
	rakOrigin string
	kit       kit.Config

	// Razorpay under the owner's keys (RAZORPAY_KEY_ID, RAZORPAY_KEY_SECRET,
	// RAZORPAY_WEBHOOK_SECRET), nil where none is set; paymentsErr is why
	// keys set were not taken, which is logged and serves the app without
	// online payment.
	payments    *payments.Razorpay
	paymentsErr error

	// The import (ENGINE_IMPORT_SQL): its path, its SQL where the file is
	// there, and whether it is not (nothing to import).
	importPath    string
	importSQL     []byte
	importMissing bool
}

// defaultPINVariable is the variable that holds the admin PIN where the
// app's auth.admin_pin names none: the one RAK's template reads.
const defaultPINVariable = "ADMIN_PIN"

// readSettings reads serve's settings, refusing what is wrong in a
// sentence that says which.
//
// The environment a RAK app's Go server is given is read under the same
// names, so the engine runs in its place with nothing changed: DATABASE_URL,
// PORT, ADMIN_STAFF, ADMIN_PIN (where auth.admin_pin names no other
// variable), RAK_KIT_URL, RAK_KIT_KEY and APP_PUBLIC_URL (PUBLIC_URL where
// that is unset).
func readSettings(appPath string, getenv func(string) string) (settings, error) {
	s := settings{
		appPath:     appPath,
		databaseURL: strings.TrimSpace(getenv("DATABASE_URL")),
		port:        strings.TrimSpace(getenv("PORT")),
		frontend:    strings.TrimSpace(getenv("ENGINE_FRONTEND_DIR")),
		testAuth:    getenv("ENGINE_TEST_AUTH") == "1",
		testTimers:  getenv("ENGINE_TEST_TIMERS") == "1",
		localSignIn: getenv("ENGINE_LOCAL_SIGNIN") == "1",
		host:        strings.TrimSpace(getenv("ENGINE_HOST")),
		rakOrigin:   strings.TrimSpace(getenv("RAK_ORIGIN")),
		kit: kit.Config{
			URL:       strings.TrimRight(strings.TrimSpace(getenv("RAK_KIT_URL")), "/"),
			Key:       strings.TrimSpace(getenv("RAK_KIT_KEY")),
			PublicURL: kit.OriginOf(firstSet(getenv("APP_PUBLIC_URL"), getenv("PUBLIC_URL"))),
		},
	}
	if s.port == "" {
		s.port = "8080"
	}
	s.payments, s.paymentsErr = payments.FromEnv(getenv)
	if err := s.holdTestSignInToLoopback(); err != nil {
		return s, err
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
	staff := getenv("ADMIN_STAFF")
	if s.localSignIn && strings.TrimSpace(staff) == "" {
		// The test owner is the app's staff, as its owner is in ADMIN_STAFF.
		staff = api.OwnerStaff()
	}
	if v := staff; strings.TrimSpace(v) != "" {
		list, err := kit.ParseStaff(v)
		if err != nil {
			return s, err
		}
		s.staff = list
	}
	name := strings.TrimSpace(app.Auth.AdminPIN)
	if name == "" {
		name = defaultPINVariable
	}
	s.pin = strings.TrimSpace(getenv(name))
	if p := strings.TrimSpace(getenv("ENGINE_IMPORT_SQL")); p != "" {
		s.importPath = p
		b, err := os.ReadFile(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			s.importMissing = true // the image names /app/import.sql, there only while an app moves over
		case err != nil:
			return s, fmt.Errorf("ENGINE_IMPORT_SQL is %s, which cannot be read: %w", p, err)
		case s.databaseURL == "":
			return s, fmt.Errorf("ENGINE_IMPORT_SQL is %s, but there is no DATABASE_URL: an import moves rows inside the app's Postgres", p)
		default:
			s.importSQL = b
		}
	}
	return s, nil
}

// holdTestSignInToLoopback keeps a test sign-in (ENGINE_LOCAL_SIGNIN=1, or
// a test's ENGINE_TEST_AUTH=1) to an engine nothing but this machine can
// reach: it listens on loopback alone (ENGINE_HOST is 127.0.0.1 where
// unset), and a host that is not loopback is refused, as is the local
// sign-in of an app given RAK Kit's key, which only a released app has. A
// released app given the flag by mistake does not start, rather than sign
// anyone in.
func (s *settings) holdTestSignInToLoopback() error {
	if !s.testAuth && !s.localSignIn {
		return nil
	}
	flag := "ENGINE_TEST_AUTH=1"
	if s.localSignIn {
		flag = "ENGINE_LOCAL_SIGNIN=1"
	}
	switch {
	case s.host == "":
		s.host = "127.0.0.1"
	case !api.LoopbackHost(s.host):
		return fmt.Errorf("%s signs people in as test people, so it is served on loopback alone: ENGINE_HOST is %q, "+
			"which is not 127.0.0.1, ::1 or localhost", flag, s.host)
	}
	if s.localSignIn && s.kit.Key != "" {
		return errors.New("ENGINE_LOCAL_SIGNIN=1 is for an engine run on its own machine, and RAK_KIT_KEY is set, as only a " +
			"released app's is: a released app never signs test people in")
	}
	return nil
}

// firstSet is the first of vs that is set.
func firstSet(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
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
	switch {
	case s.paymentsErr != nil:
		log.Error("rak-engine: the Razorpay keys are not right, so no payment is taken online", "error", s.paymentsErr.Error())
	case s.payments != nil && !s.payments.HasWebhookSecret():
		log.Warn("rak-engine: RAZORPAY_WEBHOOK_SECRET is not set: Razorpay's webhooks are refused, and a payment is known only from Checkout's answer")
	}
	var pin *kit.PIN
	if s.pin != "" {
		pin = kit.NewPIN(s.pin, nil)
	}
	if s.testAuth {
		log.Warn("rak-engine: ENGINE_TEST_AUTH=1: X-Test-User signs any request in; never in an app people use")
	}
	if s.localSignIn {
		log.Warn("rak-engine: ENGINE_LOCAL_SIGNIN=1: /api/_local/signin signs the test people in, on loopback alone; never in an app people use")
	}
	if s.importMissing {
		log.Info("rak-engine: no import: ENGINE_IMPORT_SQL names a file that is not there", "file", s.importPath)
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
	// A boot that has stopped for good, which /api/health says.
	var stopped atomic.Pointer[api.BootState]
	srv, err := api.New(nil, api.Options{
		FrontendDir: s.frontend,
		TestAuth:    s.testAuth,
		TestTimers:  s.testTimers,
		LocalSignIn: s.localSignIn,
		Engine:      engine,
		Boot: func() api.BootState {
			if b := stopped.Load(); b != nil {
				return *b
			}
			return api.BootState{}
		},
		Kit:       k,
		PIN:       pin,
		AdminFS:   adminFS(),
		RAKOrigin: s.rakOrigin,
		Payments:  s.payments != nil,
		Log:       log,
	})
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(s.host, s.port))
	if err != nil {
		return err
	}
	if s.testAuth || s.localSignIn {
		// Never a test sign-in where anything but this machine can reach it.
		if a, ok := ln.Addr().(*net.TCPAddr); !ok || !a.IP.IsLoopback() {
			ln.Close()
			return fmt.Errorf("a test sign-in is served on loopback alone, and %s is not", ln.Addr())
		}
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
		var never *bootRefused
		switch {
		case errors.As(err, &never):
			// The app cannot boot on this database, and trying again will
			// not change it: the server goes on serving its pages, and
			// /api/health says the boot failed and why, so a release that
			// put it there is found failed (RAK reads it) rather than
			// starting for good.
			stopped.Store(&api.BootState{Failed: true, Error: never.Error()})
			log.Error("rak-engine: the engine cannot boot, and will not try again until a new release", "error", never.Error())
		case err != nil:
			failed = err
		}
		if failed != nil {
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

// bootRefused is a boot the app's own file refuses on this database, every
// time it is tried: its tables cannot be made to match the app
// (store.MigrateError: a column two names share, a field's type changed
// under rows that hold it), or a seed row of it is refused (core.SeedError).
// It is not tried again, and the server serves on, saying so.
type bootRefused struct{ err error }

func (b *bootRefused) Error() string { return b.err.Error() }
func (b *bootRefused) Unwrap() error { return b.err }

// refusedForGood says err is a boot the app's file refuses every time.
func refusedForGood(err error) bool {
	var me *store.MigrateError
	var se *core.SeedError
	return errors.As(err, &me) || errors.As(err, &se)
}

// boot opens the store and boots the engine on it, trying again (1 s, 2 s,
// … every 30 s) while the database does not answer, and giving up after
// about ten minutes, so the platform starts the pod again with what it
// logged. A store that is not built, an app the engine refuses, or an
// import the database refuses, is not tried again; nor is a boot the app's
// file refuses (bootRefused), which the server goes on serving.
func boot(ctx context.Context, s settings, k *kit.Kit, log *slog.Logger) (*core.Engine, store.DB, error) {
	opts := core.Options{Staff: kit.StaffWho(s.staff), Log: log}
	if s.payments != nil {
		// Never a typed nil: core reads a nil Gateway as no payments.
		opts.Payments = s.payments
	}
	if s.importSQL != nil {
		opts.Import = &store.Import{Name: s.importPath, SQL: s.importSQL}
	}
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
			// The kit's users first: an app's profile rows refer to them. Open
			// waits for the database until it answers or ctx ends.
			if err = k.Migrate(ctx); err == nil {
				db, err = pg.Open(ctx, s.databaseURL, s.maxConns)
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
			if refusedForGood(err) {
				return nil, nil, &bootRefused{err}
			}
			// An import the database refused is the file's to fix: the boot
			// stops, saying its error, and is not tried again.
			var ie *store.ImportError
			if errors.As(err, &ie) {
				return nil, nil, fmt.Errorf("the import did not run, so the engine did not boot: %w", ie)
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
