// Package kit is RAK Kit: the services every app RAK builds may use, run by
// RAK at one public address (docs/plans/kit.md): Google sign-in through RAK's
// own Google client (auth.go), one-time codes by SMS through Fast2SMS
// (otp.go), and image and video uploads (media.go). An app is known by its key
// (apps.go), which RAK writes into its inframan.yaml; what each app may use
// is held to a quota a day (quota.go), and to its owner's plan, which also
// decides whether its codes are texted and charges them (billing.go). The kit keeps its tables (kit_*) in
// RAK's database, migrated at start (migrate.go).
package kit

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
)

// Config is the kit's settings, read once at start (cmd/kit).
type Config struct {
	// PublicURL is the kit's own address, https and no trailing slash: what
	// Google returns to and what an upload's URL begins with.
	PublicURL string
	// KeySecret is what app keys are made from (AppKey).
	KeySecret []byte
	// Google is RAK's OAuth client. Without an ID, sign-in with Google
	// answers 503 unavailable.
	GoogleClientID, GoogleClientSecret string
	// GoogleIssuer is Google's (auth.GoogleIssuer) but in tests.
	GoogleIssuer string
	// HTTPClient is what the kit calls Google with (an outside service of
	// another track's may use it too); one with a 15-second time-out where
	// nil.
	HTTPClient *http.Client
	// Fast2SMSKey is Fast2SMS's API key.
	Fast2SMSKey string
	// Quotas, per app and UTC day: one-time codes sent, sign-ins, bytes of
	// images and of videos uploaded. 0 is the default (DefaultQuotas).
	Quotas Quotas
	// Rates turn a code texted into the credits it is charged: its SMSPaise
	// (RAK_SMS_PAISE) at its PaisePerCredit. A rate of 0 is
	// plans.DefaultRates'.
	Rates plans.Rates
	// Now is the clock (time.Now where nil).
	Now func() time.Time
}

// Quotas are an app's allowances a day.
type Quotas struct {
	OTPs        int64
	SignIns     int64
	UploadBytes int64
	VideoBytes  int64
}

// DefaultQuotas are what an app may use a day unless the kit is told more.
var DefaultQuotas = Quotas{OTPs: 100, SignIns: 2000, UploadBytes: 200 << 20, VideoBytes: 500 << 20}

// ErrNotFound is a record a store does not have (or no longer has: what is
// taken is gone).
var ErrNotFound = errors.New("kit: not found")

// Server is the kit. Its stores are interfaces so each feature is tested
// without Postgres; cmd/kit gives it the Postgres ones.
type Server struct {
	cfg    Config
	log    *slog.Logger
	apps   AppDirectory
	quota  Quota
	auth   AuthStore
	otp    OTPStore
	sms    SMSSender
	media  MediaStore
	blobs  Blobs
	limits Limits
	// billing charges the codes a paid plan's apps text; testNumbers are
	// each app's test numbers.
	billing     Billing
	testNumbers TestNumbers
	// google is RAK's Google client, nil where the kit has none.
	google *auth.Provider
}

// Deps are the kit's stores and outside services. A feature whose stores
// are nil answers 503 unavailable (Handler); Apps and Quota nil are memory
// ones that know no app, for tests.
type Deps struct {
	Apps  AppDirectory
	Quota Quota
	Auth  AuthStore
	OTP   OTPStore
	SMS   SMSSender
	Media MediaStore
	Blobs Blobs
	// Limits keeps the rate limits' counts; nil is in memory, which holds
	// only while the kit runs one replica.
	Limits Limits
	// Billing is RAK's (store.Billing): what an app's owner has left, and
	// the charge for each code texted. Without it a paid plan's app texts no
	// code (503 unavailable); a test number needs none.
	Billing Billing
	// TestNumbers is each app's test numbers; nil is none.
	TestNumbers TestNumbers
	Log         *slog.Logger
}

// New is the kit, its defaults filled in.
func New(cfg Config, d Deps) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	cfg.PublicURL = strings.TrimSuffix(cfg.PublicURL, "/")
	if cfg.GoogleIssuer == "" {
		cfg.GoogleIssuer = auth.GoogleIssuer
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if cfg.Quotas.OTPs == 0 {
		cfg.Quotas.OTPs = DefaultQuotas.OTPs
	}
	if cfg.Quotas.SignIns == 0 {
		cfg.Quotas.SignIns = DefaultQuotas.SignIns
	}
	if cfg.Quotas.UploadBytes == 0 {
		cfg.Quotas.UploadBytes = DefaultQuotas.UploadBytes
	}
	if cfg.Quotas.VideoBytes == 0 {
		cfg.Quotas.VideoBytes = DefaultQuotas.VideoBytes
	}
	if cfg.Rates.PaisePerDollar == 0 {
		cfg.Rates.PaisePerDollar = plans.DefaultRates.PaisePerDollar
	}
	if cfg.Rates.PaisePerCredit == 0 {
		cfg.Rates.PaisePerCredit = plans.DefaultRates.PaisePerCredit
	}
	if cfg.Rates.SMSPaise == 0 {
		cfg.Rates.SMSPaise = plans.DefaultRates.SMSPaise
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Apps == nil {
		d.Apps = NewMemoryApps()
	}
	if d.Quota == nil {
		d.Quota = &MemoryQuota{}
	}
	if d.Limits == nil {
		d.Limits = NewMemoryLimits(cfg.Now)
	}
	s := &Server{cfg: cfg, log: d.Log, apps: d.Apps, quota: d.Quota, auth: d.Auth, otp: d.OTP,
		sms: d.SMS, media: d.Media, blobs: d.Blobs, limits: d.Limits,
		billing: d.Billing, testNumbers: d.TestNumbers}
	if cfg.GoogleClientID != "" {
		s.google = auth.NewProvider(cfg.GoogleIssuer, cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.HTTPClient, cfg.Now)
	}
	return s
}

// Handler is the kit's routes. Each feature mounts its own (auth.go,
// otp.go, media.go), all under /v1 but the media files themselves; one whose
// stores the kit was not given answers 503 unavailable on its paths instead.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	if s.auth != nil && s.google != nil {
		s.mountAuth(mux)
	} else {
		s.mountUnavailable(mux, "Sign-in with Google", "/v1/auth/google/")
	}
	if s.otp != nil && s.sms != nil {
		s.mountOTP(mux)
	} else {
		s.mountUnavailable(mux, "One-time codes by SMS", "/v1/otp/")
	}
	s.mountImports(mux)
	if s.media != nil && s.blobs != nil {
		s.mountMedia(mux)
	} else {
		s.mountUnavailable(mux, "Image uploads", "/v1/media", "/v1/media/", "/media/")
	}
	return withHeaders(mux)
}

// mountUnavailable answers every request under paths 503 unavailable: what
// the feature is, and that this kit does not offer it yet.
func (s *Server) mountUnavailable(mux *http.ServeMux, what string, paths ...string) {
	words := what + " is not set up on this RAK Kit yet."
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
			writePage(w, http.StatusServiceUnavailable, page{Code: "unavailable", Title: what + " is not available", Words: words})
			return
		}
		writeError(w, http.StatusServiceUnavailable, "unavailable", words)
	})
	for _, p := range paths {
		mux.Handle(p, h)
	}
}

// withHeaders is next with what every answer of the kit's carries: no
// sniffing a type it does not name, and no address of the kit's (which may
// carry a key or a code) sent on to another site.
func withHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// sweepAfter is how long a record is kept past its expiry before Sweep
// deletes it: long enough for a late callback to be told it took too long.
const sweepAfter = time.Hour

// sweeper is a store with records that expire: Sweep deletes those that
// expired before.
type sweeper interface {
	Sweep(ctx context.Context, before time.Time) error
}

// Sweep asks every store that keeps records that expire (each with a
// Sweep(ctx, before) of its own) to delete those that expired an hour ago or
// more.
func (s *Server) Sweep(ctx context.Context) error {
	before := s.cfg.Now().Add(-sweepAfter)
	var errs []error
	for _, st := range []any{s.auth, s.otp, s.media, s.limits} {
		if sw, ok := st.(sweeper); ok {
			if err := sw.Sweep(ctx, before); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// SweepEvery sweeps every interval until ctx ends.
func (s *Server) SweepEvery(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("kit: what has expired could not all be deleted", "error", err.Error())
			}
		}
	}
}
