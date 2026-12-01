// Package serve is what RAK's binaries share: a logger, the store opened
// while the database comes up, an HTTP server shut down gracefully, and the
// mcp server itself, which the api binary also runs where RAK_ROLE=mcp.
package serve

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/mcpserver"
	"github.com/og-inframan/rak/api/internal/store"
)

// RoleEnv names the role the api binary takes: "api" (the default) or "mcp",
// the mcp server. RAK's manifest starts the mcp service as `exec /app/mcp`;
// RAK_ROLE=mcp is the same server from the image's default command, for a
// runner that cannot set one.
const RoleEnv = "RAK_ROLE"

// Logger is a JSON logger to standard output, naming the program.
func Logger(program string) *slog.Logger {
	level := slog.LevelInfo
	if os.Getenv("RAK_LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})).With("program", program)
}

// OpenWait is how long a process tries to open its database before it gives
// up and exits. It waits behind its readiness check (Start), so its liveness
// check never kills it meanwhile: a database whose connections are all taken,
// as while a release's pods overlap, frees them as the old pods' idle ones
// close (PoolIdle).
const OpenWait = 10 * time.Minute

// OpenStore opens and migrates the store, trying again for OpenWait while
// the database does not answer (it may be starting beside RAK, or have every
// connection taken).
func OpenStore(ctx context.Context, url string, log *slog.Logger) (*store.Postgres, error) {
	deadline := time.Now().Add(OpenWait)
	var said time.Time
	for {
		attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
		st, err := store.OpenPostgres(attempt, url)
		cancel()
		if err == nil {
			return st, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		if time.Since(said) > 10*time.Second {
			log.Warn("the database does not answer yet; trying again", "error", err.Error())
			said = time.Now()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// PoolIdle is how long a pool keeps a connection no one uses: RAK's database
// has few connections (20 on its smallest tier, 3 of them the superuser's),
// and a release runs two versions of every service at once.
const PoolIdle = time.Minute

// Pool is a database URL whose pool keeps n connections at most and closes a
// connection idle for PoolIdle, each unless the URL names its own. A URL
// (postgres://…) takes them as parameters, a list of keywords (host=… dbname=…)
// as more keywords. A URL that cannot be read is returned as it is, for the
// opening of it to say what is wrong.
func Pool(dbURL string, n int) string {
	if _, err := pgxpool.ParseConfig(dbURL); err != nil {
		return dbURL
	}
	params := []struct{ key, value string }{
		{"pool_max_conns", strconv.Itoa(n)},
		{"pool_max_conn_idle_time", PoolIdle.String()},
	}
	if u, err := url.Parse(dbURL); err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") {
		q := u.Query()
		for _, p := range params {
			if !q.Has(p.key) {
				q.Set(p.key, p.value)
			}
		}
		u.RawQuery = q.Encode()
		return u.String()
	}
	out := strings.TrimSpace(dbURL)
	for _, p := range params {
		if !strings.Contains(out, p.key+"=") {
			out += " " + p.key + "=" + p.value
		}
	}
	return out
}

// Server is an HTTP server listening from a process's first moment, before
// what it serves is ready: /healthz answers ok at once (the liveness check:
// the process is up), /readyz 503 until Ready (the readiness check), and
// every other request 503, asking to come back, until Ready gives it its
// handler. So a process that waits for its database is held out of its
// Service, never killed for it.
type Server struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	err    error
	gate   gate
}

// Start serves at addr until ctx ends or Fail, as Run does.
func Start(ctx context.Context, addr string, log *slog.Logger, grace time.Duration) *Server {
	sctx, cancel := context.WithCancel(ctx)
	s := &Server{ctx: sctx, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		s.err = Run(sctx, addr, &s.gate, log, grace)
		cancel()
	}()
	return s
}

// Context ends when the server stops: ctx ended, Fail, or it could not
// listen. What the process waits for as it starts waits on it.
func (s *Server) Context() context.Context { return s.ctx }

// Ready serves h from now on, and /readyz answers ok.
func (s *Server) Ready(h http.Handler) { s.gate.h.Store(&h) }

// Wait waits for the server to stop and returns why it stopped: nil once ctx
// has ended.
func (s *Server) Wait() error {
	<-s.done
	return s.err
}

// Fail stops the server for err, a step of the start that failed, and
// returns why the process stops: the server's own error where it stopped
// first (it could not listen), else err.
func (s *Server) Fail(err error) error {
	s.cancel()
	<-s.done
	if s.err != nil {
		return s.err
	}
	return err
}

type gate struct{ h atomic.Pointer[http.Handler] }

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := g.h.Load()
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		switch r.URL.Path {
		case "/healthz":
			writeStatus(w, http.StatusOK, "ok")
			return
		case "/readyz":
			if h == nil {
				writeStatus(w, http.StatusServiceUnavailable, "starting")
			} else {
				writeStatus(w, http.StatusOK, "ok")
			}
			return
		}
	}
	if h == nil {
		w.Header().Set("Retry-After", "5")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"RAK is starting; try again in a few seconds.","code":"starting"}` + "\n"))
		return
	}
	(*h).ServeHTTP(w, r)
}

func writeStatus(w http.ResponseWriter, code int, status string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{"status":"` + status + `"}` + "\n"))
}

// Run serves h at addr until ctx ends, then stops taking requests and lets
// those under way finish, for grace at most.
func Run(ctx context.Context, addr string, h http.Handler, log *slog.Logger, grace time.Duration) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No write time-out: a planner's answer streams for minutes; each of
		// its writes has a deadline of its own.
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", addr)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down", "grace", grace.String())
	stop, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := srv.Shutdown(stop); err != nil {
		log.Warn("requests still under way at the end of the grace period were cut off", "error", err.Error())
		_ = srv.Close()
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// MCP runs the MCP server the planner and the builders call, until ctx ends.
func MCP(ctx context.Context, getenv config.Getenv, log *slog.Logger) error {
	cfg, err := config.LoadMCP(getenv)
	if err != nil {
		return &SettingsError{err}
	}
	// An engine app's builders check its app.yaml and make its client
	// through RAK's engine service's tools (docs/plans/engine-switch.md).
	opts := mcpserver.Options{Done: ctx.Done()}
	if cfg.EngineToolsURL != "" {
		tools, err := engine.NewTools(cfg.EngineToolsURL, nil)
		if err != nil {
			return &SettingsError{err}
		}
		opts.EngineTools = tools
	} else {
		log.Warn("ENGINE_TOOLS_URL is not set: engine apps' builders are not given rak_check_app_yaml and rak_engine_client")
	}
	srv := Start(ctx, fmt.Sprintf(":%d", cfg.Port), log, 15*time.Second)
	st, err := OpenStore(srv.Context(), Pool(cfg.DatabaseURL, MCPConns), log)
	if err != nil {
		return srv.Fail(fmt.Errorf("the database could not be opened: %w", err))
	}
	defer st.Close()
	mux := http.NewServeMux()
	// A builder's rak_next_task can wait minutes: one under way as the
	// server stops is answered wait at once, and asked again elsewhere.
	mux.Handle("/mcp", mcpserver.NewWith(st, cfg.MCPToken, opts))
	srv.Ready(mux)
	return srv.Wait()
}

// The most connections each process keeps open, a pool each. Two replicas
// of the api, the mcp server and the kit come to 16 at most, and a release
// starts their next versions beside them: a pod that finds none free waits
// behind its readiness check until the old pods' idle ones close.
const (
	APIConns        = 3
	MCPConns        = 2
	KitConns        = 2
	KitBillingConns = 1
)

// SettingsError is settings that are wrong: the process exits 2.
type SettingsError struct{ Err error }

func (e *SettingsError) Error() string { return e.Err.Error() }
func (e *SettingsError) Unwrap() error { return e.Err }

// Exit logs why a binary stops and exits: 0 for nothing wrong, 2 for its
// settings, 1 for anything else.
func Exit(log *slog.Logger, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		os.Exit(0)
	}
	var settings *SettingsError
	if errors.As(err, &settings) {
		log.Error("RAK's settings are wrong", "error", err.Error())
		os.Exit(2)
	}
	log.Error("stopped", "error", err.Error())
	os.Exit(1)
}
