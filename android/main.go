// Command android is RAK's Android service (docs/plans/android-app.md): it makes
// an app's upload key and packages a live web app as a Trusted Web Activity, an
// APK or an AAB, with Gradle, offline, from the project its image warmed.
//
//	android        serve the API on :8080 (PORT to change it)
//	android warm   build the project once, fetching what Gradle needs, then once
//	               offline to prove the cache holds it all: the image's build runs it
//
// Environment: ANDROID_HOME (the SDK), GRADLE (the gradle command, "gradle"),
// GRADLE_USER_HOME (Gradle's cache, warmed with the image), KEYTOOL ("keytool"),
// RSVG_CONVERT ("rsvg-convert"), RAK_ANDROID_WORK_DIR (where requests work, the
// system's temporary directory) and RAK_ANDROID_BUILD_TIMEOUT (4m).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/og-inframan/rak/android/internal/keystore"
	"github.com/og-inframan/rak/android/internal/service"
	"github.com/og-inframan/rak/android/internal/twa"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "warm":
			if err := warm(cfg); err != nil {
				log.Fatalf("warm: %v", err)
			}
			return
		default:
			log.Fatalf("unknown command %q: android [warm]", os.Args[1])
		}
	}
	if err := serve(cfg); err != nil {
		log.Fatal(err)
	}
}

type config struct {
	port         string
	workDir      string
	buildTimeout time.Duration
	keys         keystore.Tool
	builder      *twa.Builder
}

func loadConfig() (config, error) {
	cfg := config{
		port:         env("PORT", "8080"),
		workDir:      os.Getenv("RAK_ANDROID_WORK_DIR"),
		buildTimeout: service.DefaultBuildTimeout,
	}
	if v := os.Getenv("RAK_ANDROID_BUILD_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return cfg, fmt.Errorf("RAK_ANDROID_BUILD_TIMEOUT %q is not a duration", v)
		}
		cfg.buildTimeout = d
	}
	cfg.keys = keystore.Tool{Keytool: env("KEYTOOL", "keytool"), TempDir: cfg.workDir}
	cfg.builder = &twa.Builder{
		Gradle:      env("GRADLE", "gradle"),
		AndroidHome: os.Getenv("ANDROID_HOME"),
		Renderer:    twa.Renderer{Command: env("RSVG_CONVERT", "rsvg-convert")},
	}
	if cfg.builder.AndroidHome == "" {
		return cfg, errors.New("ANDROID_HOME is not set: it names the Android SDK")
	}
	return cfg, nil
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func serve(cfg config) error {
	service.RemoveLeftovers(cfg.workDir)
	srv := &service.Server{
		Keys:         cfg.keys,
		Builder:      cfg.builder,
		WorkDir:      cfg.workDir,
		BuildTimeout: cfg.buildTimeout,
	}
	httpServer := &http.Server{
		Addr:              ":" + cfg.port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	errs := make(chan error, 1)
	go func() { errs <- httpServer.ListenAndServe() }()
	log.Printf("android: listening on :%s (SDK %s)", cfg.port, cfg.builder.AndroidHome)

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	// A build under way may finish while the pod is given time to stop; past that,
	// it is stopped, its processes with it.
	log.Print("android: stopping")
	shutdown, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdown); err != nil {
		srv.Abort()
		_ = httpServer.Close()
	}
	return nil
}

const (
	warmTries = 10
	warmPause = 45 * time.Second
)

// warm builds a sample app the way a request does: an APK and an AAB online, so
// Gradle fetches every dependency into GRADLE_USER_HOME, then an APK offline, so
// the image is refused if a request's build would need the network.
func warm(cfg config) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	ks, err := cfg.keys.Generate(ctx, "RAK warm-up")
	if err != nil {
		return err
	}
	for _, step := range []struct {
		kind   string
		online bool
	}{{twa.KindAPK, true}, {twa.KindAAB, true}, {twa.KindAPK, false}, {twa.KindAAB, false}} {
		req := twa.SampleRequest(step.kind, ks.P12, ks.Password, ks.Alias)
		if err := req.Validate(); err != nil {
			return err
		}
		dir, err := os.MkdirTemp(cfg.workDir, service.WorkPrefix+"*")
		if err != nil {
			return err
		}
		b := *cfg.builder
		b.Online = step.online
		b.Output = os.Stdout
		start := time.Now()
		path, err := b.Build(ctx, dir, &req)
		// Online, Maven Central may refuse a burst of downloads (429): Gradle keeps
		// what it fetched, so the build is tried again, one download at a time.
		for try := 1; err != nil && step.online && try < warmTries; try++ {
			log.Printf("warm: %s online: try %d failed (%v); trying again in %s", step.kind, try, err, warmPause)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(warmPause):
			}
			os.RemoveAll(dir)
			if dir, err = os.MkdirTemp(cfg.workDir, service.WorkPrefix+"*"); err != nil {
				return err
			}
			b.MaxWorkers = 1
			path, err = b.Build(ctx, dir, &req)
		}
		if err != nil {
			var failed *twa.BuildError
			if errors.As(err, &failed) {
				fmt.Fprintln(os.Stderr, failed.Log)
			}
			os.RemoveAll(dir)
			return fmt.Errorf("%s (online %t): %w", step.kind, step.online, err)
		}
		fi, _ := os.Stat(path)
		log.Printf("warm: %s online=%t: %s, %d bytes, in %s", step.kind, step.online,
			filepath.Base(path), fi.Size(), time.Since(start).Round(100*time.Millisecond))
		os.RemoveAll(dir)
	}
	return nil
}
