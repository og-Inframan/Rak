// Command kit is RAK Kit (docs/plans/kit.md): Google sign-in, one-time codes
// by SMS and image uploads for every app RAK builds, at one public address.
// It is a service of RAK's application, from the api's image (/app/kit), and
// keeps its tables (kit_*) in RAK's database, migrating them as it starts.
// It reads each app's plan, and charges a paid plan's codes, through RAK's
// own store (docs/plans/plans-and-credits.md, Kit), which it opens as the
// mcp server does, migrating RAK's tables too.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/api/cmd/internal/serve"
	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/plans"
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
	cfg, cfgErr := config.LoadKit(getenv)
	rates, ratesErr := ratesFrom(getenv)
	if err := errors.Join(cfgErr, ratesErr); err != nil {
		return &serve.SettingsError{Err: err}
	}
	pool, err := openPool(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	// RAK's own store, for its billing: each app's plan is its owner's, and
	// a paid plan's codes are charged to them. It is opened as the mcp
	// server opens it, on a pool of its own (store.Postgres is made from a
	// URL alone), kept small: the kit asks it for a plan a minute an owner,
	// and a charge a code.
	st, err := serve.OpenStore(ctx, withPoolMax(cfg.DatabaseURL, billingConns), log)
	if err != nil {
		return fmt.Errorf("RAK's store could not be opened: %w", err)
	}
	defer st.Close()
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
		Rates:              rates,
	}, kit.Deps{
		Apps:        kit.NewPostgresApps(pool, st, nil),
		Billing:     st,
		TestNumbers: kit.NewPostgresTestNumbers(pool),
		Quota:       kit.NewPostgresQuota(pool),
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

// billingConns is the most connections RAK's store keeps open for the kit's
// billing.
const billingConns = 2

// ratesFrom reads what a code texted costs in credits: RAK_SMS_PAISE,
// RAK_PAISE_PER_DOLLAR and RAK_PAISE_PER_CREDIT, as the api reads them, each
// plans.DefaultRates' where it is not set.
func ratesFrom(getenv config.Getenv) (plans.Rates, error) {
	rates := plans.DefaultRates
	var problems []error
	for _, r := range []struct {
		name string
		to   *int64
	}{
		{"RAK_SMS_PAISE", &rates.SMSPaise},
		{"RAK_PAISE_PER_DOLLAR", &rates.PaisePerDollar},
		{"RAK_PAISE_PER_CREDIT", &rates.PaisePerCredit},
	} {
		v := strings.TrimSpace(getenv(r.name))
		if v == "" {
			continue
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			problems = append(problems, fmt.Errorf("%s is %q: it must be a whole number of paise, 1 or more", r.name, v))
			continue
		}
		*r.to = n
	}
	return rates, errors.Join(problems...)
}

// withPoolMax is a database URL whose pool keeps n connections at most,
// unless it names its own most already. A URL (postgres://…) takes it as a
// parameter, a list of keywords (host=… dbname=…) as one more.
func withPoolMax(dbURL string, n int) string {
	if strings.Contains(dbURL, "pool_max_conns") {
		return dbURL
	}
	if u, err := url.Parse(dbURL); err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") {
		q := u.Query()
		q.Set("pool_max_conns", strconv.Itoa(n))
		u.RawQuery = q.Encode()
		return u.String()
	}
	return strings.TrimSpace(dbURL) + " pool_max_conns=" + strconv.Itoa(n)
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
