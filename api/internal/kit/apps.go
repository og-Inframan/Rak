package kit

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/api/internal/plans"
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
	// ProjectID is RAK's project the app is, and Owner the project's owner
	// (users.id), who pays for the codes the app texts.
	ProjectID string
	Owner     string
	// Plan is the owner's plan, which the app is on: what it says of phone
	// codes is what the kit does with them. The zero Plan gives none, as Free
	// gives none.
	Plan plans.Plan
	// PlanError is why the plan could not be read, nil when it was. The app
	// is still served what asks nothing of its plan (sign-in with Google,
	// uploads, its test numbers); a code to any other number waits for it.
	PlanError error
}

// AppDirectory says where an app is served, and on which plan. The Postgres
// one reads the project's live addresses and owner from RAK's own database
// (projects.live_url and projects.apps, projects.user_id), and the owner's
// plan through RAK's billing, kept a minute.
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

// Set adds an app, or changes its origins, owner or plan.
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

// OutsideApps is an AppDirectory of apps RAK did not build, each served from
// the one origin its operator named (KIT_APPS), in front of another. It is
// asked only of a slug the other has no project for, so it never answers for
// an app of RAK's. Such an app has no owner to charge and the zero Plan:
// Google sign-in, and no codes by SMS.
type OutsideApps struct {
	Next    AppDirectory
	Origins map[string]string // by slug
}

func (o OutsideApps) App(ctx context.Context, slug string) (App, error) {
	app, err := o.Next.App(ctx, slug)
	if origin, ok := o.Origins[slug]; ok && errors.Is(err, ErrUnknownApp) {
		return App{Slug: slug, Origins: []string{origin}}, nil
	}
	return app, err
}

// PostgresApps is the AppDirectory of RAK's own database: an app is a
// project, found by its slug, and its origins are its live address
// (projects.live_url), which it has once it is live, and the address of each
// of its apps besides its main one (projects.apps' url,
// docs/plans/several-apps.md), once a release gave it one: every app of the
// project signs in with the kit. Its plan is its owner's
// (Accounts), kept a minute; the project itself is read each time, so an app
// that has just gone live is served from its address at once. A plan that
// cannot be read is the app's PlanError, not the directory's: it holds back
// only what the plan decides.
type PostgresApps struct {
	pool  *pgxpool.Pool
	plans *planCache
}

// NewPostgresApps reads the projects of the database pool is of, and their
// owners' plans from accounts (RAK's billing), on the clock now (time.Now
// where nil).
func NewPostgresApps(pool *pgxpool.Pool, accounts Accounts, now func() time.Time) *PostgresApps {
	return &PostgresApps{pool: pool, plans: newPlanCache(accounts, now)}
}

func (p *PostgresApps) App(ctx context.Context, slug string) (App, error) {
	var liveURL, projectID, owner string
	var apps []byte
	// A project's other apps are rows of apps (0029), each with the address
	// a release served it at (url, "" before); projects.apps is no longer
	// written, so it is not read.
	err := p.pool.QueryRow(ctx, `SELECT p.id::text, p.user_id::text, p.live_url,
		COALESCE((SELECT jsonb_agg(jsonb_build_object('name', a.name, 'url', a.url) ORDER BY a.position, a.name)
			FROM apps a WHERE a.project_id = p.id AND a.name <> ''), '[]'::jsonb)
		FROM projects p WHERE p.slug = $1`, slug).
		Scan(&projectID, &owner, &liveURL, &apps)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, ErrUnknownApp
	}
	if err != nil {
		return App{}, fmt.Errorf("kit: the project %q could not be read: %w", slug, err)
	}
	app := App{Slug: slug, ProjectID: projectID, Owner: owner}
	if app.Plan, err = p.plans.planOf(ctx, owner); err != nil {
		app.Plan, app.PlanError = plans.Plan{}, fmt.Errorf("kit: the plan of %q: %w", slug, err)
	}
	app.Origins = originsOf(liveURL, apps)
	own, err := p.ownDomains(ctx, projectID)
	if err != nil {
		return App{}, fmt.Errorf("kit: the own domains of %q could not be read: %w", slug, err)
	}
	for _, o := range own {
		app.Origins = appendOrigin(app.Origins, o)
	}
	return app, nil
}

// ownDomains are the origins of the project's own domains its app is served
// at, or is to be once its release is out (app_domains, RAK's migration
// 0049): a sign-in on its own domain returns there. None where RAK's
// database has no such table yet, while a release from before it serves.
func (p *PostgresApps) ownDomains(ctx context.Context, projectID string) ([]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT domain FROM app_domains
		WHERE project_id = $1 AND state IN ('connecting', 'live') ORDER BY created_at, domain`, projectID)
	if err != nil {
		return nil, noTable(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		if o := originOf("https://" + d); o != "" {
			out = append(out, o)
		}
	}
	return out, noTable(rows.Err())
}

// noTable is err, but none for a table not there.
func noTable(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "42P01" { // undefined_table
		return nil
	}
	return err
}

// appendOrigin is origins with o after them, where they have it not.
func appendOrigin(origins []string, o string) []string {
	for _, have := range origins {
		if have == o {
			return origins
		}
	}
	return append(origins, o)
}

// originsOf are a project's origins: its live address's, then each of its
// apps' ([{name, url}], from the apps table, in their order), each once. A
// list that does not read gives the live address's alone.
func originsOf(liveURL string, apps []byte) []string {
	var out []string
	add := func(u string) {
		if o := originOf(u); o != "" {
			out = appendOrigin(out, o)
		}
	}
	add(liveURL)
	var list []struct {
		URL string `json:"url"`
	}
	if len(apps) > 0 && json.Unmarshal(apps, &list) == nil {
		for _, a := range list {
			add(a.URL)
		}
	}
	return out
}
