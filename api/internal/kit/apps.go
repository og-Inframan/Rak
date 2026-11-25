package kit

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// An app key is "rkp_<slug>_<mac>", the mac the first 24 bytes of
// HMAC-SHA256(KeySecret, "rak-kit-app-key:" + slug), base64url. It is
// publishable, like a Firebase API key: it names the app and is held to the
// app's quotas, and nothing it opens is worth more than that (a sign-in's
// code goes only to the app's own domain, an upload needs a ticket the app's
// backend asks for with it). It is derived, so RAK keeps no copy to lose.
const keyPrefix = "rkp_"

// AppKey is the slug's key.
func AppKey(secret []byte, slug string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("rak-kit-app-key:" + slug))
	return keyPrefix + slug + "_" + base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:24])
}

// SlugOfKey is the app a key names, ok false for a key RAK did not make.
func SlugOfKey(secret []byte, key string) (slug string, ok bool) {
	rest, found := strings.CutPrefix(key, keyPrefix)
	if !found {
		return "", false
	}
	i := strings.LastIndexByte(rest, '_')
	if i <= 0 {
		return "", false
	}
	slug = rest[:i]
	return slug, hmac.Equal([]byte(AppKey(secret, slug)), []byte(key))
}

// App is an app the kit serves: its slug and the origins (scheme://host)
// its pages are served from, which a sign-in may return to and an upload may
// come from.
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

// appOfRequest is the app whose key the request carries as its bearer
// token; ok false once the answer is written.
func (s *Server) appOfRequest(w http.ResponseWriter, r *http.Request) (App, bool) {
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return s.appOfKey(w, r, key)
}

func (s *Server) appOfKey(w http.ResponseWriter, r *http.Request, key string) (App, bool) {
	slug, ok := SlugOfKey(s.cfg.KeySecret, strings.TrimSpace(key))
	if !ok {
		writeError(w, http.StatusUnauthorized, "bad_key", "This app's RAK key is missing or wrong.")
		return App{}, false
	}
	app, err := s.apps.App(r.Context(), slug)
	if errors.Is(err, ErrUnknownApp) {
		writeError(w, http.StatusUnauthorized, "bad_key", "This app's RAK key is missing or wrong.")
		return App{}, false
	}
	if err != nil {
		s.log.Error("kit: an app could not be read", "slug", slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not read the app just now. Try again in a moment.")
		return App{}, false
	}
	return app, true
}

// Allows says whether u (a URL or an origin) is served from one of the app's
// origins: the same scheme and host, https alone.
func (a App) Allows(u string) bool {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.Host == "" || p.User != nil {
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
