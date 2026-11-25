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
	"os"
	"time"

	"github.com/og-inframan/rak/api/internal/config"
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

// OpenStore opens and migrates the store, trying again for two minutes while
// the database does not answer (it may be starting beside RAK).
func OpenStore(ctx context.Context, url string, log *slog.Logger) (*store.Postgres, error) {
	deadline := time.Now().Add(2 * time.Minute)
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
	st, err := OpenStore(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return fmt.Errorf("the database could not be opened: %w", err)
	}
	defer st.Close()
	mux := http.NewServeMux()
	// A builder's rak_next_task can wait minutes: one under way as the
	// server stops is answered wait at once, and asked again elsewhere.
	mux.Handle("/mcp", mcpserver.NewWith(st, cfg.MCPToken, mcpserver.Options{Done: ctx.Done()}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}` + "\n"))
	})
	return Run(ctx, fmt.Sprintf(":%d", cfg.Port), mux, log, 15*time.Second)
}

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
