package kit

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// An app key is "rkp_<slug>_<mac>", the mac the first 24 bytes of
// HMAC-SHA256(KeySecret, "rak-kit-app-key:" + slug), base64url (32
// characters, which may hold "_" and "-" themselves). It is publishable, like
// a Firebase API key: it names the app and is held to the app's quotas, and
// nothing it opens is worth more than that (a sign-in's code goes only to the
// app's own domain, an upload needs a ticket the app's backend asks for with
// it). It is derived, so RAK keeps no copy to lose.
const keyPrefix = "rkp_"

// macLen is the length of a key's mac: 24 bytes, base64url without padding.
const macLen = 32

// maxKeyLen is the longest key read: a slug is far shorter.
const maxKeyLen = 256

// AppKey is the slug's key.
func AppKey(secret []byte, slug string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("rak-kit-app-key:" + slug))
	return keyPrefix + slug + "_" + base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:24])
}

// SlugOfKey is the app a key names, ok false for a key RAK did not make.
func SlugOfKey(secret []byte, key string) (slug string, ok bool) {
	if len(key) > maxKeyLen {
		return "", false
	}
	rest, found := strings.CutPrefix(key, keyPrefix)
	// The mac is the last 32 characters, after an underscore; the slug is
	// what is before.
	if !found || len(rest) < macLen+2 || rest[len(rest)-macLen-1] != '_' {
		return "", false
	}
	slug = rest[:len(rest)-macLen-1]
	if !hmac.Equal([]byte(AppKey(secret, slug)), []byte(key)) {
		return "", false
	}
	return slug, true
}

// App is an app the kit serves: its slug and the origins (scheme://host)
// its pages are served from, which a sign-in may return to and an upload may
// come from. An app not live yet has no origins.
type App struct {
	Slug    string
	Origins []string
}

// AppDirectory says where an app is served. The Postgres one reads the
// project's live address from RAK's own database (projects.live_url).
type AppDirectory interface {
	App(ctx context.Context, slug string) (App, error)
}

// ErrUnknownApp is an app RAK has no project for.
var ErrUnknownApp = errors.New("kit: no such app")

// errBadKey is a key RAK did not make.
var errBadKey = errors.New("kit: the key is not RAK's")

// appOf is the app a key names: errBadKey for a key RAK did not make,
// ErrUnknownApp for one of an app RAK has no project for, and any other
// error for a directory that could not be read.
func (s *Server) appOf(ctx context.Context, key string) (App, error) {
	slug, ok := SlugOfKey(s.cfg.KeySecret, strings.TrimSpace(key))
	if !ok {
		return App{}, errBadKey
	}
	app, err := s.apps.App(ctx, slug)
	if err != nil {
		return App{}, err
	}
	return app, nil
}

// badKey says whether appOf's error is the key's, not the directory's.
func badKey(err error) bool { return errors.Is(err, errBadKey) || errors.Is(err, ErrUnknownApp) }

// appOfRequest is the app whose key the request carries as its bearer
// token; ok false once the answer is written.
func (s *Server) appOfRequest(w http.ResponseWriter, r *http.Request) (App, bool) {
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		key = ""
	}
	return s.appOfKey(w, r, key)
}

func (s *Server) appOfKey(w http.ResponseWriter, r *http.Request, key string) (App, bool) {
	app, err := s.appOf(r.Context(), key)
	switch {
	case badKey(err):
		writeError(w, http.StatusUnauthorized, "bad_key", "This app's RAK key is missing or wrong.")
		return App{}, false
	case err != nil:
		s.log.Error("kit: an app could not be read", "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not read the app just now. Try again in a moment.")
		return App{}, false
	}
	return app, true
}

// Allows says whether u (a URL or an origin) is served from one of the app's
// origins: the same scheme and host, https alone, and no user before the
// host.
func (a App) Allows(u string) bool {
	if strings.ContainsAny(u, "\\ \t\r\n") {
		return false // a browser and Go may read such a URL's host apart
	}
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.Host == "" || p.User != nil || p.Opaque != "" {
		return false
	}
	origin := "https://" + strings.ToLower(p.Host)
	for _, o := range a.Origins {
		if strings.EqualFold(o, origin) {
			return true
		}
	}
	return false
}

// originOf is a URL's origin (scheme://host, the host in lower case), ""
// for one with no host.
func originOf(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || p.Scheme == "" || p.Host == "" {
		return ""
	}
	return strings.ToLower(p.Scheme) + "://" + strings.ToLower(p.Host)
}

// MemoryApps is an AppDirectory in memory, for tests.
type MemoryApps struct {
	mu   sync.Mutex
	apps map[string]App
}

// NewMemoryApps is a directory of the apps given.
func NewMemoryApps(apps ...App) *MemoryApps {
	m := &MemoryApps{apps: map[string]App{}}
	for _, a := range apps {
		m.Set(a)
	}
	return m
}

// Set adds an app, or changes its origins.
func (m *MemoryApps) Set(a App) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.apps == nil {
		m.apps = map[string]App{}
	}
	a.Origins = append([]string(nil), a.Origins...)
	m.apps[a.Slug] = a
}

func (m *MemoryApps) App(_ context.Context, slug string) (App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.apps[slug]
	if !ok {
		return App{}, ErrUnknownApp
	}
	a.Origins = append([]string(nil), a.Origins...)
	return a, nil
}

// PostgresApps is the AppDirectory of RAK's own database: an app is a
// project, found by its slug, and its origin is its live address
// (projects.live_url), which it has once it is live.
type PostgresApps struct {
	pool *pgxpool.Pool
}

// NewPostgresApps reads the projects of the database pool is of.
func NewPostgresApps(pool *pgxpool.Pool) *PostgresApps { return &PostgresApps{pool: pool} }

func (p *PostgresApps) App(ctx context.Context, slug string) (App, error) {
	var liveURL string
	err := p.pool.QueryRow(ctx, "SELECT live_url FROM projects WHERE slug = $1", slug).Scan(&liveURL)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, ErrUnknownApp
	}
	if err != nil {
		return App{}, fmt.Errorf("kit: the project %q could not be read: %w", slug, err)
	}
	app := App{Slug: slug}
	if o := originOf(liveURL); o != "" {
		app.Origins = []string{o}
	}
	return app, nil
}
