// Command kit is RAK Kit (docs/plans/kit.md): Google sign-in, one-time codes
// by SMS and image uploads for every app RAK builds, at one public address.
// It is a service of RAK's application, from the api's image (/app/kit), and
// keeps its tables (kit_*) in RAK's database, migrating them as it starts.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/api/cmd/internal/serve"
	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/kit"
)

// sweepEvery is how often the kit deletes what has expired.
const sweepEvery = 10 * time.Minute

func main() {
	log := serve.Logger("rak-kit")
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	serve.Exit(log, run(ctx, os.Getenv, log))
}

func run(ctx context.Context, getenv config.Getenv, log *slog.Logger) error {
	cfg, err := config.LoadKit(getenv)
	if err != nil {
		return &serve.SettingsError{Err: err}
	}
	pool, err := openPool(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	// Uploads are kept where the settings say, and answer 503 until then.
	var (
		media kit.MediaStore
		blobs kit.Blobs
	)
	switch {
	case cfg.MediaBucket != "":
		media, blobs = kit.NewPostgresMediaStore(pool), kit.NewGCSBlobs(cfg.MediaBucket)
	case cfg.MediaDir != "":
		media, blobs = kit.NewPostgresMediaStore(pool), kit.NewDirBlobs(cfg.MediaDir)
	default:
		log.Warn("kit: uploads are not kept anywhere yet (KIT_MEDIA_BUCKET is not set), so they answer 503")
	}
	k := kit.New(kit.Config{
		PublicURL:          cfg.PublicURL,
		KeySecret:          cfg.KeySecret,
		GoogleClientID:     cfg.GoogleClientID,
		GoogleClientSecret: cfg.GoogleClientSecret,
		Fast2SMSKey:        cfg.Fast2SMSKey,
	}, kit.Deps{
		Apps:  kit.NewPostgresApps(pool),
		Quota: kit.NewPostgresQuota(pool),
		// Every replica counts the rate limits together.
		Limits: kit.NewPostgresLimits(pool),
		Auth:   kit.NewPostgresAuthStore(pool),
		OTP:    kit.NewPostgresOTPStore(pool),
		SMS:    kit.NewFast2SMS(cfg.Fast2SMSKey),
		Media:  media,
		Blobs:  blobs,
		Log:    log,
	})
	go k.SweepEvery(ctx, sweepEvery)
	return serve.Run(ctx, fmt.Sprintf(":%d", cfg.Port), k.Handler(), log, 15*time.Second)
}

// openPool connects to the database and migrates the kit's tables, trying
// again for two minutes while the database does not answer (it may be
// starting beside the kit).
func openPool(ctx context.Context, url string, log *slog.Logger) (*pgxpool.Pool, error) {
	pcfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, &serve.SettingsError{Err: fmt.Errorf("DATABASE_URL could not be read: %w", err)}
	}
	deadline := time.Now().Add(2 * time.Minute)
	var said time.Time
	for {
		pool, err := tryPool(ctx, pcfg)
		if err == nil {
			return pool, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the database could not be opened: %w", err)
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

func tryPool(ctx context.Context, pcfg *pgxpool.Config) (*pgxpool.Pool, error) {
	attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, pcfg.Copy())
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(attempt); err != nil {
		pool.Close()
		return nil, err
	}
	if err := kit.Migrate(attempt, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}
