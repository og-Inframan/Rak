// Command shots is RAK's picture taker: it takes a design's HTML and answers
// a JPEG of its first screen at a phone's width, so RAK's WhatsApp bot can
// show a design as a picture (docs/plans/whatsapp.md, Designs as pictures).
//
// It runs one headless Chromium, each page in a browser context of its own,
// script off, every request it makes answered by a fetcher that reaches
// public addresses alone (guard.go): a design is HTML an AI wrote from a
// customer's words, and reaches nothing inside the cluster.
//
// Settings:
//
//	PORT                 where it listens (8080)
//	SHOTS_CHROME         Chromium's binary (headless-shell's, as the image has it)
//	SHOTS_MAX_RENDERS    pictures taken at once (2); one more is answered 429
//	SHOTS_TIMEOUT        the most a picture may take (20s)
//	SHOTS_BLOCK_CIDRS    more ranges refused, beyond the private ones, comma-separated
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})).With("service", "rak-shots")
	if err := run(log); err != nil {
		log.Error("shots: stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	port := envOr("PORT", "8080")
	maxRenders, err := positive("SHOTS_MAX_RENDERS", 2)
	if err != nil {
		return err
	}
	timeout := 20 * time.Second
	if v := os.Getenv("SHOTS_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second || d > 2*time.Minute {
			return fmt.Errorf("SHOTS_TIMEOUT is %q: a duration of 1s to 2m", v)
		}
		timeout = d
	}
	extra, err := ParsePrefixes(os.Getenv("SHOTS_BLOCK_CIDRS"))
	if err != nil {
		return fmt.Errorf("SHOTS_BLOCK_CIDRS: %w", err)
	}
	startTimeout := 2 * time.Minute
	if v := os.Getenv("SHOTS_START_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second || d > 10*time.Minute {
			return fmt.Errorf("SHOTS_START_TIMEOUT is %q: a duration of 1s to 10m", v)
		}
		startTimeout = d
	}
	guard := Guard{Extra: extra}
	r := &Renderer{ExecPath: os.Getenv("SHOTS_CHROME"), Fetcher: NewPublicFetcher(guard, nil), Timeout: timeout,
		StartTimeout: startTimeout, Logger: log}

	// The server listens first, and Chromium starts after: the pod is alive
	// (GET /livez) while Chromium starts, and ready (GET /healthz) once it
	// runs. Started the other way round, a node slow to start Chromium had
	// the pod stopped for not answering before Chromium was up.
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           NewServer(r, maxRenders, log).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      timeout + 15*time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errs := make(chan error, 1)
	go func() { errs <- srv.ListenAndServe() }()
	log.Info("shots: listening", "port", port)
	started := make(chan error, 1)
	go func() { started <- r.Start(ctx) }()
	select {
	case err := <-started:
		if err != nil {
			_ = srv.Close()
			return err
		}
	case err := <-errs:
		return err
	}
	defer r.Stop()
	log.Info("shots: Chromium is running", "renders_at_once", maxRenders, "timeout", timeout.String())
	select {
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), timeout+5*time.Second)
	defer cancel()
	return srv.Shutdown(shut)
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func positive(name string, def int) (int, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 || n > 16 {
		return 0, fmt.Errorf("%s is %q: a number of 1 to 16", name, v)
	}
	return n, nil
}
