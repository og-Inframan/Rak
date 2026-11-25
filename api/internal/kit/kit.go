// Package kit is RAK Kit: the services every app RAK builds may use, run by
// RAK at one public address (docs/plans/kit.md): Google sign-in through RAK's
// own Google client (auth.go), one-time codes by SMS through Fast2SMS
// (otp.go), and image uploads (media.go). An app is known by its key
// (apps.go), which RAK writes into its inframan.yaml; what each app may use
// is held to a quota a day (quota.go).
package kit

import (
	"log/slog"
	"net/http"
	"time"
)

// Config is the kit's settings, read once at start (cmd/kit).
type Config struct {
	// PublicURL is the kit's own address, https and no trailing slash: what
	// Google returns to and what an upload's URL begins with.
	PublicURL string
	// KeySecret is what app keys are made from (AppKey).
	KeySecret []byte
	// Google is RAK's OAuth client.
	GoogleClientID, GoogleClientSecret string
	// Fast2SMSKey is Fast2SMS's API key.
	Fast2SMSKey string
	// Quotas, per app and UTC day: one-time codes sent, sign-ins, upload
	// bytes. 0 is the default (DefaultQuotas).
	Quotas Quotas
	// Now is the clock (time.Now where nil).
	Now func() time.Time
}

// Quotas are an app's allowances a day.
type Quotas struct {
	OTPs        int64
	SignIns     int64
	UploadBytes int64
}

// DefaultQuotas are what an app may use a day unless the kit is told more.
var DefaultQuotas = Quotas{OTPs: 100, SignIns: 2000, UploadBytes: 200 << 20}

// Server is the kit. Its stores are interfaces so each feature is tested
// without Postgres; cmd/kit gives it the Postgres ones.
type Server struct {
	cfg     Config
	log     *slog.Logger
	apps    AppDirectory
	quota   Quota
	auth    AuthStore
	otp     OTPStore
	sms     SMSSender
	media   MediaStore
	blobs   Blobs
	limiter *limiter
}

// Deps are the kit's stores and outside services.
type Deps struct {
	Apps  AppDirectory
	Quota Quota
	Auth  AuthStore
	OTP   OTPStore
	SMS   SMSSender
	Media MediaStore
	Blobs Blobs
	Log   *slog.Logger
}

// New is the kit, its defaults filled in.
func New(cfg Config, d Deps) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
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
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Server{cfg: cfg, log: d.Log, apps: d.Apps, quota: d.Quota, auth: d.Auth, otp: d.OTP,
		sms: d.SMS, media: d.Media, blobs: d.Blobs, limiter: newLimiter(cfg.Now)}
}

// Handler is the kit's routes. Each feature mounts its own (auth.go,
// otp.go, media.go), all under /v1 but the media files themselves.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	s.mountAuth(mux)
	s.mountOTP(mux)
	s.mountMedia(mux)
	return mux
}
