package kit

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Google sign-in, through RAK's own Google client (track K1,
// docs/plans/kit.md): OAuth's authorization code with PKCE, with the kit in
// the middle.
//
//  1. The app's page sends the browser to GET /v1/auth/google/start with its
//     key, the page to return to (one of its own origins'), its state and its
//     PKCE challenge. The kit keeps them under a state of its own and sends
//     the browser on to Google, with a PKCE verifier and a nonce of its own.
//  2. Google returns the browser to GET /v1/auth/google/callback. The kit
//     trades Google's code for an ID token, verifies it, makes a one-time
//     code bound to the app and its challenge, and sends the browser to
//     return_to?code=…&state=…; one who cancels at Google is sent to
//     return_to?error=access_denied&state=…, and any other failure once the
//     kit knows where to send it to return_to?error=server_error&state=…
//     with an error_description.
//  3. The app's backend posts the code and its verifier to
//     POST /v1/auth/google/exchange with its key, and is told who signed in.
//
// What the kit cannot send back to the app (a key or return_to that is not
// the app's, a sign-in that has run out) it says to the person on a page.

const (
	// signInFor is how long a sign-in may take at Google.
	signInFor = 10 * time.Minute
	// codeFor is how long the app has to exchange its code.
	codeFor = 60 * time.Second
	// maxReturnTo is the longest return_to taken.
	maxReturnTo = 2048
	// providerGoogle is the exchange's provider.
	providerGoogle = "google"
)

func (s *Server) mountAuth(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/auth/google/start", s.handleGoogleStart)
	mux.HandleFunc("GET /v1/auth/google/callback", s.handleGoogleCallback)
	mux.HandleFunc("POST /v1/auth/google/exchange", s.handleGoogleExchange)
}

// redirectURI is where Google sends the browser back: what RAK's Google
// client lists as an authorized redirect URI.
func (s *Server) redirectURI() string { return s.cfg.PublicURL + "/v1/auth/google/callback" }

// What a person reads when the kit cannot sign them in.
const (
	wordsBadKey        = "This app's RAK key is missing or wrong, so RAK cannot sign you in to it. Tell whoever runs the app."
	wordsNotLive       = "This app is not live yet, so there is no page of it to sign you in to."
	wordsBadReturnTo   = "The page this sign-in would return to is not one of this app's, so RAK will not send you there."
	wordsBadState      = "This sign-in was started without the state it needs (8 to 200 characters), so RAK cannot start it. Tell whoever runs the app."
	wordsBadChallenge  = "This sign-in was started without the code challenge it needs (S256, 43 characters), so RAK cannot start it. Tell whoever runs the app."
	wordsUnreachable   = "Google could not be reached just now. Go back and try again in a moment."
	wordsUnavailable   = "RAK could not sign you in just now. Go back and try again in a moment."
	wordsExpired       = "This sign-in took too long, or has been used already. Go back to the app and sign in again."
	wordsGoogleRefused = "Google did not complete the sign-in. Try again."
	wordsTokenRefused  = "Google's answer could not be verified. Try again."
	wordsCodeNotKept   = "RAK could not finish signing you in just now. Try again in a moment."
)

// handleGoogleStart checks the app's request, counts a sign-in, keeps it
// under a state of the kit's own, and sends the browser to Google.
func (s *Server) handleGoogleStart(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	app, err := s.appOf(r.Context(), q.Get("key"))
	switch {
	case badKey(err):
		writePage(w, http.StatusUnauthorized, page{Code: "bad_key", Title: "RAK cannot sign you in", Words: wordsBadKey})
		return
	case err != nil:
		s.log.Error("kit: an app could not be read", "error", err.Error())
		writePage(w, http.StatusServiceUnavailable, page{Code: "unavailable", Title: "RAK cannot sign you in just now", Words: wordsUnavailable})
		return
	}
	returnTo := q.Get("return_to")
	if len(returnTo) > maxReturnTo || !app.Allows(returnTo) {
		words := wordsBadReturnTo
		if len(app.Origins) == 0 {
			words = wordsNotLive
		}
		writePage(w, http.StatusBadRequest, page{Code: "bad_return_to", Title: "RAK cannot sign you in here", Words: words, Back: firstOrigin(app)})
		return
	}
	back := originOf(returnTo)
	appState := q.Get("state")
	if !validAppState(appState) {
		writePage(w, http.StatusBadRequest, page{Code: "bad_state", Title: "RAK cannot sign you in", Words: wordsBadState, Back: back})
		return
	}
	challenge := q.Get("code_challenge")
	if m := q.Get("code_challenge_method"); (m != "" && m != "S256") || !validChallenge(challenge) {
		writePage(w, http.StatusBadRequest, page{Code: "bad_challenge", Title: "RAK cannot sign you in", Words: wordsBadChallenge, Back: back})
		return
	}
	d, err := s.google.Discovery(r.Context())
	if err != nil {
		s.log.Warn("kit: Google could not be reached to start a sign-in", "slug", app.Slug, "error", err.Error())
		writePage(w, http.StatusServiceUnavailable, page{Code: "unavailable", Title: "RAK cannot sign you in just now", Words: wordsUnreachable, Back: back})
		return
	}
	refused, err := s.takeQuota(r.Context(), app.Slug, KindSignIn, 1)
	if err != nil {
		s.log.Error("kit: a sign-in could not be counted", "slug", app.Slug, "error", err.Error())
		writePage(w, http.StatusServiceUnavailable, page{Code: "unavailable", Title: "RAK cannot sign you in just now", Words: wordsUnavailable, Back: back})
		return
	}
	if refused != nil {
		w.Header().Set("Retry-After", retryAfterSeconds(refused.retryAfter))
		writePage(w, http.StatusTooManyRequests, page{Code: "quota_reached", Title: "This app cannot sign anyone in today", Words: refused.words, Back: back})
		return
	}
	state, nonce, verifier := randomToken(), randomToken(), randomToken()
	err = s.auth.SavePending(r.Context(), PendingSignIn{
		StateHash: hashOf(state), Slug: app.Slug, ReturnTo: returnTo, AppState: appState, CodeChallenge: challenge,
		Nonce: nonce, Verifier: verifier, ExpiresAt: s.cfg.Now().Add(signInFor),
	})
	if err != nil {
		s.log.Error("kit: a sign-in could not be kept", "slug", app.Slug, "error", err.Error())
		writePage(w, http.StatusServiceUnavailable, page{Code: "unavailable", Title: "RAK cannot sign you in just now", Words: wordsUnavailable, Back: back})
		return
	}
	google := url.Values{
		"response_type":         {"code"},
		"client_id":             {s.cfg.GoogleClientID},
		"redirect_uri":          {s.redirectURI()},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {pkceChallenge(verifier)},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, d.AuthorizationEndpoint+sep+google.Encode(), http.StatusFound)
}

// handleGoogleCallback is Google sending the browser back: the sign-in taken
// by its state, Google's code exchanged, its ID token verified, and the
// browser sent to the app with a one-time code.
func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	if state == "" || len(state) > 200 {
		writePage(w, http.StatusBadRequest, page{Code: "sign_in_expired", Title: "This sign-in has expired", Words: wordsExpired})
		return
	}
	p, err := s.auth.TakePending(r.Context(), hashOf(state))
	if errors.Is(err, ErrNotFound) {
		writePage(w, http.StatusBadRequest, page{Code: "sign_in_expired", Title: "This sign-in has expired", Words: wordsExpired})
		return
	}
	if err != nil {
		s.log.Error("kit: a sign-in could not be read", "error", err.Error())
		writePage(w, http.StatusServiceUnavailable, page{Code: "unavailable", Title: "RAK cannot sign you in just now", Words: wordsUnavailable})
		return
	}
	now := s.cfg.Now()
	if !now.Before(p.ExpiresAt) {
		writePage(w, http.StatusBadRequest, page{Code: "sign_in_expired", Title: "This sign-in has expired", Words: wordsExpired, Back: originOf(p.ReturnTo)})
		return
	}
	if e := q.Get("error"); e != "" {
		if e == "access_denied" {
			s.backToApp(w, r, p, url.Values{"error": {"access_denied"}})
			return
		}
		s.log.Warn("kit: Google did not complete a sign-in", "slug", p.Slug, "google_error", e)
		s.failBack(w, r, p, wordsGoogleRefused)
		return
	}
	googleCode := q.Get("code")
	if googleCode == "" {
		s.log.Warn("kit: Google came back with no code", "slug", p.Slug)
		s.failBack(w, r, p, wordsGoogleRefused)
		return
	}
	idToken, err := s.google.Exchange(r.Context(), googleCode, p.Verifier, s.redirectURI())
	if err != nil {
		s.log.Warn("kit: Google's code could not be exchanged", "slug", p.Slug, "error", err.Error())
		s.failBack(w, r, p, wordsGoogleRefused)
		return
	}
	who, err := s.google.VerifyIDToken(r.Context(), idToken, p.Nonce)
	if err != nil {
		s.log.Warn("kit: Google's ID token was refused", "slug", p.Slug, "error", err.Error())
		s.failBack(w, r, p, wordsTokenRefused)
		return
	}
	code := randomToken()
	err = s.auth.SaveCode(r.Context(), SignInCode{
		CodeHash: hashOf(code), Slug: p.Slug, CodeChallenge: p.CodeChallenge, ExpiresAt: now.Add(codeFor),
		Identity: Identity{Provider: providerGoogle, Subject: who.Subject, Email: who.Email,
			EmailVerified: who.EmailVerified, Name: who.Name, Picture: who.Picture},
	})
	if err != nil {
		s.log.Error("kit: a sign-in's code could not be kept", "slug", p.Slug, "error", err.Error())
		s.failBack(w, r, p, wordsCodeNotKept)
		return
	}
	s.log.Info("kit: signed in with Google", "slug", p.Slug)
	s.backToApp(w, r, p, url.Values{"code": {code}})
}

// failBack sends the browser back to the app with error=server_error and
// the words saying why.
func (s *Server) failBack(w http.ResponseWriter, r *http.Request, p PendingSignIn, words string) {
	s.backToApp(w, r, p, url.Values{"error": {"server_error"}, "error_description": {words}})
}

// backToApp sends the browser to the sign-in's return_to with params and
// the app's own state, in place of any of the same names it carried.
func (s *Server) backToApp(w http.ResponseWriter, r *http.Request, p PendingSignIn, params url.Values) {
	u, err := url.Parse(p.ReturnTo) // checked as the sign-in started
	if err != nil {
		writePage(w, http.StatusBadRequest, page{Code: "bad_return_to", Title: "RAK cannot sign you in here", Words: wordsBadReturnTo})
		return
	}
	q := u.Query()
	for _, k := range []string{"code", "state", "error", "error_description"} {
		q.Del(k)
	}
	for k, v := range params {
		q[k] = v
	}
	q.Set("state", p.AppState)
	u.RawQuery = q.Encode()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// handleGoogleExchange is the app's backend trading its one-time code, with
// its PKCE verifier, for who signed in. A code is spent the first time it is
// presented, whatever comes of it.
func (s *Server) handleGoogleExchange(w http.ResponseWriter, r *http.Request) {
	app, ok := s.appOfRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		Code         string `json:"code"`
		CodeVerifier string `json:"code_verifier"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	const badCode = "This sign-in's code is wrong, used, expired, or another app's, or its verifier is not the one of its challenge. Start the sign-in again."
	if body.Code == "" || len(body.Code) > 200 {
		writeError(w, http.StatusBadRequest, "bad_code", badCode)
		return
	}
	c, err := s.auth.TakeCode(r.Context(), hashOf(body.Code))
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusBadRequest, "bad_code", badCode)
		return
	}
	if err != nil {
		s.log.Error("kit: a sign-in's code could not be read", "slug", app.Slug, "error", err.Error())
		writeError(w, http.StatusServiceUnavailable, "unavailable", "RAK Kit could not read the sign-in just now. Start it again in a moment.")
		return
	}
	switch {
	case c.Slug != app.Slug:
		s.log.Warn("kit: another app's sign-in code was presented", "slug", app.Slug, "code_of", c.Slug)
		writeError(w, http.StatusBadRequest, "bad_code", badCode)
		return
	case !s.cfg.Now().Before(c.ExpiresAt):
		writeError(w, http.StatusBadRequest, "bad_code", badCode)
		return
	case !validVerifier(body.CodeVerifier) ||
		subtle.ConstantTimeCompare([]byte(pkceChallenge(body.CodeVerifier)), []byte(c.CodeChallenge)) != 1:
		writeError(w, http.StatusBadRequest, "bad_code", badCode)
		return
	}
	writeJSON(w, http.StatusOK, c.Identity)
}

// firstOrigin is the app's first origin, "" for an app not live.
func firstOrigin(a App) string {
	if len(a.Origins) == 0 {
		return ""
	}
	return a.Origins[0]
}

func randomToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func hashOf(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

// pkceChallenge is the S256 challenge of a verifier (RFC 7636).
func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// validAppState is an app's state: 8 to 200 printable characters, no space.
func validAppState(s string) bool {
	if len(s) < 8 || len(s) > 200 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// validChallenge is an S256 challenge: a sha256 in base64url, 43
// characters.
func validChallenge(s string) bool {
	if len(s) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(b) == sha256.Size
}

// validVerifier is a PKCE verifier: 43 to 128 of A–Z, a–z, 0–9 and "-._~".
func validVerifier(s string) bool {
	if len(s) < 43 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~') {
			return false
		}
	}
	return true
}
