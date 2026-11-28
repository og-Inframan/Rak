// Package auth signs RAK's customers in: with Google (OpenID Connect, the
// authorization code flow with PKCE), or, in development alone, as anyone
// (RAK_DEV_LOGIN). A signed-in customer holds a session, kept in the store by
// its secret's hash, whose secret is the cookie rak_session.
//
// Every request that changes something carries the header X-RAK: 1 (CSRF):
// another site's page cannot set a header on a request to RAK without RAK's
// say-so, which it never gives.
package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/store"
)

const (
	// SessionCookie holds a signed-in customer's session secret.
	SessionCookie = "rak_session"
	// SessionTTL is how long a session lasts.
	SessionTTL = 30 * 24 * time.Hour
	// CSRFHeader must be on every mutation, valued "1".
	CSRFHeader = "X-RAK"

	stateCookie = "rak_oauth"
	statePath   = "/api/auth/google"
)

// Config is how RAK signs people in.
type Config struct {
	// PublicURL is RAK's origin, as a browser reaches it: Google sends the
	// customer back to PublicURL/api/auth/google/callback.
	PublicURL          string
	GoogleClientID     string
	GoogleClientSecret string
	// StateSecret signs the cookie a sign-in carries to its callback.
	StateSecret []byte
	// DevLogin lets /api/auth/dev-login sign anyone in.
	DevLogin bool
	// Issuer is Google's, but in tests.
	Issuer     string
	HTTPClient *http.Client
	Now        func() time.Time
	Logger     *slog.Logger
}

// Auth is RAK's sign-in.
type Auth struct {
	cfg    Config
	store  store.Store
	google *Provider
	log    *slog.Logger
}

// New is sign-in with Google where the Config names a client, and dev login
// where it allows it.
func New(cfg Config, st store.Store) *Auth {
	if cfg.Issuer == "" {
		cfg.Issuer = GoogleIssuer
	}
	cfg.Issuer = strings.TrimSuffix(cfg.Issuer, "/")
	cfg.PublicURL = strings.TrimSuffix(cfg.PublicURL, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	a := &Auth{cfg: cfg, store: st, log: cfg.Logger}
	if cfg.GoogleClientID != "" {
		a.google = NewProvider(cfg.Issuer, cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.HTTPClient, cfg.Now)
	}
	return a
}

// Register mounts the sign-in's routes and /api/me.
func (a *Auth) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/config", a.handleConfig)
	mux.HandleFunc("GET /api/auth/google/start", a.handleGoogleStart)
	mux.HandleFunc("GET /api/auth/google/callback", a.handleGoogleCallback)
	mux.HandleFunc("POST /api/auth/dev-login", a.handleDevLogin)
	mux.HandleFunc("POST /api/auth/logout", a.handleLogout)
	mux.Handle("GET /api/me", a.RequireUser(http.HandlerFunc(a.handleMe)))
}

func (a *Auth) handleConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"google": a.google != nil, "dev_login": a.cfg.DevLogin})
}

func (a *Auth) redirectURI() string { return a.cfg.PublicURL + "/api/auth/google/callback" }

// handleGoogleStart sends the customer to Google, with a fresh state, nonce
// and PKCE verifier kept in a signed cookie for the callback.
func (a *Auth) handleGoogleStart(w http.ResponseWriter, r *http.Request) {
	if a.google == nil {
		a.signInFailed(w, r, failNotConfigured, nil)
		return
	}
	d, err := a.google.Discovery(r.Context())
	if err != nil {
		a.signInFailed(w, r, failUnreachable, err)
		return
	}
	st := oauthState{
		State:    randomToken(),
		Nonce:    randomToken(),
		Verifier: randomToken(),
		Next:     safeNext(r.URL.Query().Get("next")),
		Expires:  a.cfg.Now().Add(stateFor).Unix(),
	}
	http.SetCookie(w, &http.Cookie{
		Name: stateCookie, Value: st.seal(a.cfg.StateSecret), Path: statePath,
		MaxAge: int(stateFor / time.Second), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {a.cfg.GoogleClientID},
		"redirect_uri":          {a.redirectURI()},
		"scope":                 {"openid email profile"},
		"state":                 {st.State},
		"nonce":                 {st.Nonce},
		"code_challenge":        {pkceChallenge(st.Verifier)},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	http.Redirect(w, r, d.AuthorizationEndpoint+sep+q.Encode(), http.StatusFound)
}

// SignInPage is where a sign-in with Google that failed lands, with the
// sentence the customer reads in its error parameter:
// /signin?error=<url-encoded words>.
const SignInPage = "/signin"

// Why a sign-in with Google failed, as the customer reads it.
const (
	failNotConfigured = "Sign-in with Google is not set up here."
	failUnreachable   = "Google could not be reached. Try again in a moment."
	failCancelled     = "You cancelled signing in with Google."
	failRefused       = "Google did not complete the sign-in. Try again."
	failState         = "The sign-in took too long, or was started in another tab. Try again."
	failToken         = "Google's answer could not be verified. Try again."
	failUnavailable   = "RAK could not sign you in just now. Try again in a moment."
)

func (a *Auth) signInFailed(w http.ResponseWriter, r *http.Request, words string, err error) {
	a.log.Warn("a sign-in with Google failed", "said", words, "error", errText(err))
	http.Redirect(w, r, SignInPage+"?error="+url.QueryEscape(words), http.StatusFound)
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// handleGoogleCallback is Google sending the customer back: the state checked
// against the cookie, the code exchanged with its verifier, the ID token
// verified, and the customer signed in.
func (a *Auth) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	if a.google == nil {
		a.signInFailed(w, r, failNotConfigured, nil)
		return
	}
	// The cookie is spent whatever happens.
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: "", Path: statePath, MaxAge: -1,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		words := failRefused
		if e == "access_denied" {
			words = failCancelled
		}
		a.signInFailed(w, r, words, errors.New("Google said "+e))
		return
	}
	cookie, err := r.Cookie(stateCookie)
	if err != nil {
		a.signInFailed(w, r, failState, errors.New("the callback came with no sign-in cookie"))
		return
	}
	st, err := openState(a.cfg.StateSecret, cookie.Value, a.cfg.Now())
	if err != nil {
		a.signInFailed(w, r, failState, err)
		return
	}
	if !equalStrings(q.Get("state"), st.State) {
		a.signInFailed(w, r, failState, errors.New("the callback's state is not the sign-in's"))
		return
	}
	code := q.Get("code")
	if code == "" {
		a.signInFailed(w, r, failState, errors.New("the callback came with no code"))
		return
	}
	idToken, err := a.google.Exchange(r.Context(), code, st.Verifier, a.redirectURI())
	if err != nil {
		a.signInFailed(w, r, failRefused, err)
		return
	}
	who, err := a.google.verify(r.Context(), idToken, st.Nonce)
	if err != nil {
		a.signInFailed(w, r, failToken, err)
		return
	}
	u, err := a.store.UpsertGoogleUser(r.Context(), who.Email, who.Name, who.Subject)
	if err != nil {
		a.signInFailed(w, r, failUnavailable, err)
		return
	}
	if err := a.startSession(w, r, u); err != nil {
		a.signInFailed(w, r, failUnavailable, err)
		return
	}
	a.log.Info("signed in with Google", "user", u.ID)
	http.Redirect(w, r, st.Next, http.StatusFound)
}

func (a *Auth) startSession(w http.ResponseWriter, r *http.Request, u store.User) error {
	secret, err := a.store.CreateSession(r.Context(), u.ID, SessionTTL)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: secret, Path: "/", MaxAge: int(SessionTTL / time.Second),
		Expires: a.cfg.Now().Add(SessionTTL), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// handleDevLogin signs anyone in by the email they name: development only.
func (a *Auth) handleDevLogin(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.DevLogin {
		writeError(w, http.StatusNotFound, "not_found", "There is no such page.")
		return
	}
	var body struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", `Send {"email": "...", "name": "..."}.`)
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	name := strings.TrimSpace(body.Name)
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email || len(email) > 254 {
		writeError(w, http.StatusBadRequest, "invalid_email", "That is not an email address.")
		return
	}
	if utf8.RuneCountInString(name) > 100 {
		writeError(w, http.StatusBadRequest, "invalid_name", "A name can be 100 characters at most.")
		return
	}
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	u, err := a.store.UpsertGoogleUser(r.Context(), email, name, "dev:"+email)
	if err != nil {
		a.log.Error("a dev login failed", "error", err.Error())
		writeError(w, http.StatusInternalServerError, "unavailable", "RAK could not sign you in. Try again in a moment.")
		return
	}
	if err := a.startSession(w, r, u); err != nil {
		a.log.Error("a dev login's session could not be made", "error", err.Error())
		writeError(w, http.StatusInternalServerError, "unavailable", "RAK could not sign you in. Try again in a moment.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (a *Auth) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookie); err == nil && c.Value != "" {
		if err := a.store.DeleteSession(r.Context(), c.Value); err != nil {
			a.log.Error("a session could not be deleted", "error", err.Error())
			writeError(w, http.StatusInternalServerError, "unavailable", "RAK could not sign you out. Try again in a moment.")
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
}

func (a *Auth) handleMe(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

type userKey struct{}

// UserFrom is the signed-in customer RequireUser put on the request.
func UserFrom(ctx context.Context) (store.User, bool) {
	u, ok := ctx.Value(userKey{}).(store.User)
	return u, ok
}

// WithUser is a context of the customer, for tests of what RequireUser
// guards.
func WithUser(ctx context.Context, u store.User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// User is the customer the request's session cookie signs in, if any.
func (a *Auth) User(r *http.Request) (store.User, bool, error) {
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return store.User{}, false, nil
	}
	u, err := a.store.UserBySession(r.Context(), c.Value)
	if errors.Is(err, store.ErrNotFound) {
		return store.User{}, false, nil
	}
	if err != nil {
		return store.User{}, false, err
	}
	return u, true, nil
}

type asUserKey struct{}

// AsUser is a context for a request RAK makes of its own web API, in its own
// process, for u: another of RAK's channels (WhatsApp) that signed u in
// itself. RequireUser takes it in place of a session. No request from outside
// can carry it: a context is the process's own.
func AsUser(ctx context.Context, u store.User) context.Context {
	return context.WithValue(ctx, asUserKey{}, u)
}

// SignInAs starts a session for u in the browser that asked, as signing in
// with Google does: for a one-time sign-in link another channel sent u.
func (a *Auth) SignInAs(w http.ResponseWriter, r *http.Request, u store.User) error {
	return a.startSession(w, r, u)
}

// RequireUser answers 401 unauthenticated to a request no session signs in,
// and puts the customer on the request's context for next.
func (a *Auth) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := r.Context().Value(asUserKey{}).(store.User); ok && u.ID != "" {
			next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), u)))
			return
		}
		u, ok, err := a.User(r)
		if err != nil {
			a.log.Error("a session could not be read", "error", err.Error())
			writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK could not read your session. Try again in a moment.")
			return
		}
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "Sign in first.")
			return
		}
		next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), u)))
	})
}

// CSRF refuses a request that changes something (anything but GET, HEAD and
// OPTIONS) without the header X-RAK: 1, with 403 csrf.
func CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if r.Header.Get(CSRFHeader) != "1" {
				writeError(w, http.StatusForbidden, "csrf", "This request needs the header X-RAK: 1.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// equalStrings compares a secret in constant time; "" equals nothing.
func equalStrings(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": message, "code": code})
}
