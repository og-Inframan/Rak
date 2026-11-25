package rakkit

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Config is rakkit's settings. ConfigFromEnv reads them from the
// environment RAK writes; the rest are optional.
type Config struct {
	// KitURL is RAK Kit's address, https and no trailing slash
	// (RAK_KIT_URL).
	KitURL string
	// Key is the app's key at RAK Kit (RAK_KIT_KEY). It names the app; it is
	// sent to the kit as a bearer token and never logged.
	Key string
	// PublicURL is the app's own origin, https://host with no path
	// (APP_PUBLIC_URL). Empty, it is read from each request's
	// X-Forwarded-Proto and X-Forwarded-Host, which the frontend's nginx
	// passes on.
	PublicURL string

	// CanUpload, where set, says whether a signed-in user may have an upload
	// ticket from POST /api/uploads/ticket; one it refuses is answered 403.
	// Unset, every signed-in user may.
	CanUpload func(r *http.Request, u User) bool
	// Logger is where rakkit logs (slog.Default where nil).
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
		KitURL:    strings.TrimRight(strings.TrimSpace(os.Getenv("RAK_KIT_URL")), "/"),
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
	return slog.GroupValue(slog.String("kit_url", c.KitURL), slog.String("key", key),
		slog.String("public_url", c.PublicURL))
}

// User is a person signed in to the app. ID is users.id, a uuid; the rest is
// "" where the way they signed in gave none.
type User struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Picture string `json:"picture"`
}

// kit is a mounted rakkit: the app's database and the kit's client.
type kit struct {
	cfg    Config
	pool   *pgxpool.Pool
	log    *slog.Logger
	client *client
	now    func() time.Time
	cop    *http.CrossOriginProtection
	sends  *limiter

	schemaMu sync.Mutex
	schemaOK bool
}

// mounted is the kit Mount made, which CurrentUser, RequireUser and
// TicketHandler use.
var mounted atomic.Pointer[kit]

// Mount serves rakkit's routes on mux, keeping users and sessions in pool's
// database. It creates its tables at once where the database answers, and
// again at the first sign-in where it did not, so an app whose database is
// still starting starts all the same. Call it once, before the app's own
// routes.
func Mount(mux *http.ServeMux, pool *pgxpool.Pool, cfg Config) {
	k := newKit(pool, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := k.ensureSchema(ctx); err != nil {
		k.log.Warn("rakkit: the users and sessions tables are not made yet; they will be at the first sign-in", "error", err)
	}
	cancel()
	k.routes(mux)
	mounted.Store(k)
}

// Migrate creates rakkit's tables (users and sessions) where they are not
// there. Mount does it too; call Migrate first only where the app's own
// migrations, run before Mount, refer to users.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return migrate(ctx, pool)
}

func newKit(pool *pgxpool.Pool, cfg Config) *kit {
	cfg.KitURL = strings.TrimRight(strings.TrimSpace(cfg.KitURL), "/")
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
	k := &kit{
		cfg:    cfg,
		pool:   pool,
		log:    cfg.Logger,
		client: &client{base: cfg.KitURL, key: cfg.Key, hc: cfg.HTTPClient},
		now:    cfg.Now,
		cop:    http.NewCrossOriginProtection(),
		sends:  newLimiter(cfg.Now, visitorSendsAnHour, time.Hour),
	}
	if cfg.PublicURL != "" {
		_ = k.cop.AddTrustedOrigin(cfg.PublicURL)
	}
	k.cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusForbidden, "cross_origin", "This request came from another site, so it was refused.")
	}))
	return k
}

func (k *kit) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/google/start", k.googleStart)
	mux.HandleFunc("GET /api/auth/google/callback", k.googleCallback)
	mux.Handle("POST /api/auth/otp/send", k.cop.Handler(http.HandlerFunc(k.otpSend)))
	mux.Handle("POST /api/auth/otp/verify", k.cop.Handler(http.HandlerFunc(k.otpVerify)))
	mux.HandleFunc("GET /api/auth/me", k.me)
	mux.Handle("POST /api/auth/logout", k.cop.Handler(http.HandlerFunc(k.logout)))
	mux.Handle("POST /api/uploads/ticket", k.cop.Handler(http.HandlerFunc(k.uploadTicket)))
}

// configured is whether the kit's address and the app's key are set.
func (k *kit) configured() bool { return k.cfg.KitURL != "" && k.cfg.Key != "" }

// CurrentUser is the user r's session cookie names, and false for a visitor
// who is not signed in (or whose session has ended).
func CurrentUser(r *http.Request) (User, bool) {
	if u, ok := r.Context().Value(userKey{}).(User); ok {
		return u, true
	}
	k := mounted.Load()
	if k == nil {
		return User{}, false
	}
	u, ok, err := k.sessionUser(r)
	if err != nil {
		k.log.Warn("rakkit: could not read the session", "error", err)
		return User{}, false
	}
	return u, ok
}

type userKey struct{}

// RequireUser serves next only for a signed-in user, whom CurrentUser then
// gives at once; anyone else is answered 401 {"error", "code":
// "signed_out"}.
func RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := CurrentUser(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "signed_out", "Sign in first.")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	})
}

// RequireUserFunc is RequireUser for a handler function.
func RequireUserFunc(next http.HandlerFunc) http.Handler { return RequireUser(next) }

// TicketHandler answers RAK Kit's upload ticket to anyone it is served to,
// signed in or not: mount it only behind a check of the app's own (the admin
// PIN, say). POST /api/uploads/ticket is the same for signed-in users.
func TicketHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := mounted.Load()
		if k == nil {
			writeError(w, http.StatusServiceUnavailable, "not_mounted", "Uploads are not set up: rakkit.Mount was not called.")
			return
		}
		k.cop.Handler(http.HandlerFunc(k.answerTicket)).ServeHTTP(w, r)
	})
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
