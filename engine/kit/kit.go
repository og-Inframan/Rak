// Package kit is RAK Kit in the engine: Google sign-in, sign-in by a
// one-time code sent by SMS to an Indian mobile number, the app's sessions,
// and photo upload tickets. It is the template's internal/rakkit (every RAK
// app carries it today), with the same routes, cookies and security, its
// users and sessions behind a Store (Postgres in an app, memory in tests),
// and the staff and PIN settings of internal/admin.
//
// # The routes it serves
//
// The frontend calls them through RAK's components (GoogleButton,
// PhoneSignIn, ImageUpload, useUser), exactly as a RAK app's do:
//
//	GET  /api/auth/google/start?next=/path   sends the browser to Google
//	GET  /api/auth/google/callback           back from Google, then to next
//	POST /api/auth/otp/send    {"phone"}         sends a 6-digit code by SMS
//	POST /api/auth/otp/verify  {"phone", "code"} signs in on the right code
//	GET  /api/auth/me                        the signed-in user, or 401
//	POST /api/auth/logout                    ends the session (204)
//
// Handler serves those. The upload ticket (POST /api/uploads/ticket) is the
// engine's api: it decides who may upload from the app.yaml's uploads.by,
// then answers TicketHandler's ticket.
//
// Every error is {"error": a sentence a person can read, "code": a word}. A
// Google sign-in that did not finish comes back to next with
// ?signin_error=cancelled, expired, failed or unavailable.
//
// # Security
//
// The session cookie (SessionCookie) is __Host-, HttpOnly, Secure and
// SameSite=Lax; a session is kept by its token's SHA-256 alone and lasts 30
// days; a sign-in ends the session the browser had. The POST routes refuse a
// request a browser says came from another site (net/http's
// CrossOriginProtection, trusting APP_PUBLIC_URL where it is set). One
// visitor may have 10 codes sent an hour. A Google sign-in's state and PKCE
// verifier are kept in a 10-minute __Host- cookie, and its next is always a
// path of this app.
package kit

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Config is the kit's settings. ConfigFromEnv reads them from the
// environment RAK writes; the rest are optional.
type Config struct {
	// URL is RAK Kit's address, https and no trailing slash (RAK_KIT_URL).
	URL string
	// Key is the app's key at RAK Kit (RAK_KIT_KEY). It names the app; it is
	// sent to the kit as a bearer token and never logged.
	Key string
	// PublicURL is the app's own origin, https://host with no path
	// (APP_PUBLIC_URL). Empty, it is read from each request's
	// X-Forwarded-Proto and X-Forwarded-Host, which the proxies in front
	// pass on, else its Host.
	PublicURL string

	// Logger is where the kit logs (slog.Default where nil).
	Logger *slog.Logger
	// HTTPClient calls the kit (one with a 10-second timeout where nil).
	HTTPClient *http.Client
	// Now is the clock (time.Now where nil).
	Now func() time.Time
}

// ConfigFromEnv is the Config of RAK_KIT_URL, RAK_KIT_KEY and
// APP_PUBLIC_URL.
func ConfigFromEnv() Config {
	return Config{
		URL:       strings.TrimRight(strings.TrimSpace(os.Getenv("RAK_KIT_URL")), "/"),
		Key:       strings.TrimSpace(os.Getenv("RAK_KIT_KEY")),
		PublicURL: originOf(os.Getenv("APP_PUBLIC_URL")),
	}
}

// LogValue keeps the key out of a log that prints the Config.
func (c Config) LogValue() slog.Value {
	key := ""
	if c.Key != "" {
		key = "(set)"
	}
	return slog.GroupValue(slog.String("kit_url", c.URL), slog.String("key", key),
		slog.String("public_url", c.PublicURL))
}

// User is a person signed in to the app. ID is users.id, a uuid; the rest is
// "" where the way they signed in gave none. Email is lower-cased; Phone is
// +91XXXXXXXXXX.
type User struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Picture string `json:"picture"`
}

// Kit is the kit mounted for one app: its store and the kit's client.
type Kit struct {
	cfg    Config
	store  Store
	log    *slog.Logger
	client *client
	now    func() time.Time
	cop    *http.CrossOriginProtection
	sends  *limiter
	mux    *http.ServeMux

	schemaMu sync.Mutex
	schemaOK bool
}

// New is the kit over store.
func New(store Store, cfg Config) *Kit {
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	cfg.Key = strings.TrimSpace(cfg.Key)
	cfg.PublicURL = originOf(cfg.PublicURL)
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: kitTimeout}
	}
	k := &Kit{
		cfg:    cfg,
		store:  store,
		log:    cfg.Logger,
		client: &client{base: cfg.URL, key: cfg.Key, hc: cfg.HTTPClient},
		now:    cfg.Now,
		cop:    NewCrossOrigin(cfg.PublicURL),
		sends:  newLimiter(cfg.Now, visitorSendsAnHour, time.Hour),
	}
	k.mux = http.NewServeMux()
	k.mux.HandleFunc("GET /api/auth/google/start", k.googleStart)
	k.mux.HandleFunc("GET /api/auth/google/callback", k.googleCallback)
	k.mux.Handle("POST /api/auth/otp/send", k.cop.Handler(http.HandlerFunc(k.otpSend)))
	k.mux.Handle("POST /api/auth/otp/verify", k.cop.Handler(http.HandlerFunc(k.otpVerify)))
	k.mux.HandleFunc("GET /api/auth/me", k.me)
	k.mux.Handle("POST /api/auth/logout", k.cop.Handler(http.HandlerFunc(k.logout)))
	k.mux.HandleFunc("/api/auth/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "There is nothing at "+r.URL.Path+".")
	})
	return k
}

// NewCrossOrigin is the cross-site check of the kit's POST routes, trusting
// publicURL where it is set; a refusal is 403 {"error", "code":
// "cross_origin"}. The engine's api checks its own writes the same way.
func NewCrossOrigin(publicURL string) *http.CrossOriginProtection {
	cop := http.NewCrossOriginProtection()
	if o := originOf(publicURL); o != "" {
		_ = cop.AddTrustedOrigin(o)
	}
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusForbidden, "cross_origin", "This request came from another site, so it was refused.")
	}))
	return cop
}

// Handler serves the kit's sign-in routes, every path under /api/auth/.
func (k *Kit) Handler() http.Handler { return k.mux }

// TicketHandler answers RAK Kit's upload ticket to anyone it is served to,
// signed in or not (a request from another site refused): serve it only
// once the app has decided the person may upload. Its answer is the kit's
// {"ticket", "upload_url", "expires_at", "max_bytes"}; the browser posts
// the image to upload_url as multipart field "file" (ImageUpload does).
func (k *Kit) TicketHandler() http.Handler {
	return k.cop.Handler(http.HandlerFunc(k.answerTicket))
}

// Configured is whether the kit's address and the app's key are set.
func (k *Kit) Configured() bool { return k.configured() }

// configured is whether the kit's address and the app's key are set.
func (k *Kit) configured() bool { return k.cfg.URL != "" && k.cfg.Key != "" }

// PublicURL is the app's own origin, where it is set.
func (k *Kit) PublicURL() string { return k.cfg.PublicURL }

// URL is RAK Kit's address (for the pages' Content-Security-Policy).
func (k *Kit) URL() string { return k.cfg.URL }

// Migrate makes the kit's tables (users and sessions) where they are not
// there, once a process. An app whose own tables refer to users(id) calls it
// before its own migrations.
func (k *Kit) Migrate(ctx context.Context) error { return k.ensureSchema(ctx) }

// MakeTablesInBackground makes the kit's tables, trying again (1 s, 2 s, …
// every 30 s, for about ten minutes) while the database does not answer;
// the first sign-in makes them at the latest.
func (k *Kit) MakeTablesInBackground() {
	go func() {
		wait := time.Second
		for try := 1; ; try++ {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := k.ensureSchema(ctx)
			cancel()
			if err == nil {
				return
			}
			if try == 1 {
				k.log.Warn("kit: the users and sessions tables are not made yet; trying again until the database answers", "error", err)
			}
			if try == 25 {
				k.log.Warn("kit: the users and sessions tables are still not made; the first sign-in will make them", "error", err)
				return
			}
			time.Sleep(wait)
			wait = min(wait*2, 30*time.Second)
		}
	}()
}

// ensureSchema makes the tables once a process.
func (k *Kit) ensureSchema(ctx context.Context) error {
	k.schemaMu.Lock()
	defer k.schemaMu.Unlock()
	if k.schemaOK {
		return nil
	}
	if err := k.store.Migrate(ctx); err != nil {
		return err
	}
	k.schemaOK = true
	return nil
}

// UserOfToken is the user of a session cookie's token, while the session
// lasts; false for none (an empty or malformed token is none).
func (k *Kit) UserOfToken(ctx context.Context, token string) (User, bool, error) {
	if !ValidToken(token) {
		return User{}, false, nil
	}
	if err := k.ensureSchema(ctx); err != nil {
		return User{}, false, err
	}
	return k.store.UserOfSession(ctx, tokenHash(token), k.now())
}

// CurrentUser is the user r's session cookie names, false for a visitor
// who is not signed in (or whose session has ended).
func (k *Kit) CurrentUser(r *http.Request) (User, bool, error) {
	return k.sessionUser(r)
}

// TestUser is the user with email (else phone), made where there is none:
// the person a test names (ENGINE_TEST_AUTH), as a real row of users, so
// the app's own rows may refer to them. Never served to a request but a
// test's.
func (k *Kit) TestUser(ctx context.Context, name, email, phone string) (User, error) {
	if err := k.ensureSchema(ctx); err != nil {
		return User{}, err
	}
	return k.store.TestUser(ctx, strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(email)), strings.TrimSpace(phone))
}

// ImportUser is the user an import brings in (Store.ImportUser): found by
// email (lower-cased), else by phone (+91XXXXXXXXXX), made with no password
// where there is none. made says it was made now.
func (k *Kit) ImportUser(ctx context.Context, name, email, phone string) (User, bool, error) {
	if err := k.ensureSchema(ctx); err != nil {
		return User{}, false, err
	}
	return k.store.ImportUser(ctx, strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(email)), strings.TrimSpace(phone))
}

// originOf is s's scheme://host, lower-cased, or "" where s is no http(s)
// URL with a host.
func originOf(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// OriginOf is s's scheme://host, lower-cased, or "" where s is no http(s)
// URL with a host.
func OriginOf(s string) string { return originOf(s) }
