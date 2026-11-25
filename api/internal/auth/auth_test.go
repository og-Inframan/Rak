package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// memStore is the users and sessions of store.Store, in memory.
type memStore struct {
	store.Store
	mu       sync.Mutex
	users    map[string]store.User // by Google subject
	sessions map[string]string     // secret → subject
}

func newMemStore() *memStore {
	return &memStore{users: map[string]store.User{}, sessions: map[string]string{}}
}

func (m *memStore) UpsertGoogleUser(_ context.Context, email, name, sub string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[sub]
	if !ok {
		u = store.User{ID: fmt.Sprintf("user-%d", len(m.users)+1), GoogleSub: sub, CreatedAt: time.Now()}
	}
	u.Email, u.Name = strings.ToLower(email), name
	m.users[sub] = u
	return u, nil
}

func (m *memStore) CreateSession(_ context.Context, userID string, _ time.Duration) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	secret := randomToken()
	for sub, u := range m.users {
		if u.ID == userID {
			m.sessions[secret] = sub
		}
	}
	return secret, nil
}

func (m *memStore) UserBySession(_ context.Context, secret string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sub, ok := m.sessions[secret]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return m.users[sub], nil
}

func (m *memStore) DeleteSession(_ context.Context, secret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, secret)
	return nil
}

// fakeGoogle is an OpenID Connect provider of the test's own: its discovery
// document, a token endpoint that checks the code's PKCE verifier, and its
// keys, an RSA key of the test's.
type fakeGoogle struct {
	t      *testing.T
	srv    *httptest.Server
	key    *rsa.PrivateKey
	kid    string
	client string
	secret string

	mu        sync.Mutex
	codes     map[string]grant
	keyFetchs int
	// claims, when set, change the next ID token's.
	claims func(map[string]any)
	// signer, when set, signs the next ID token instead of key.
	signer *rsa.PrivateKey
	header map[string]any
}

type grant struct {
	challenge, redirectURI, nonce string
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGoogle{t: t, key: key, kid: "k1", client: "rak.apps.googleusercontent.com", secret: "shh", codes: map[string]grant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": g.srv.URL, "authorization_endpoint": g.srv.URL + "/o/oauth2/v2/auth",
			"token_endpoint": g.srv.URL + "/token", "jwks_uri": g.srv.URL + "/oauth2/v3/certs",
		})
	})
	mux.HandleFunc("GET /oauth2/v3/certs", func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.keyFetchs++
		g.mu.Unlock()
		pub := g.key.PublicKey
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": g.kid, "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		g.mu.Lock()
		gr, ok := g.codes[r.Form.Get("code")]
		delete(g.codes, r.Form.Get("code"))
		g.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		switch {
		case !ok, r.Form.Get("grant_type") != "authorization_code",
			r.Form.Get("client_id") != g.client, r.Form.Get("client_secret") != g.secret,
			r.Form.Get("redirect_uri") != gr.redirectURI,
			base64.RawURLEncoding.EncodeToString(sum[:]) != gr.challenge:
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 3599,
			"id_token": g.idToken(gr.nonce)})
	})
	g.srv = httptest.NewTLSServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGoogle) idToken(nonce string) string {
	now := time.Now().Unix()
	claims := map[string]any{
		"iss": g.srv.URL, "aud": g.client, "azp": g.client, "sub": "1098765", "email": "Rosa@Example.com",
		"email_verified": true, "name": "Rosa", "nonce": nonce, "iat": now, "exp": now + 3600,
	}
	header := map[string]any{"alg": "RS256", "kid": g.kid, "typ": "JWT"}
	g.mu.Lock()
	if g.claims != nil {
		g.claims(claims)
	}
	signer := g.key
	if g.signer != nil {
		signer = g.signer
	}
	if g.header != nil {
		header = g.header
	}
	g.mu.Unlock()
	return sign(signer, header, claims)
}

func sign(key *rsa.PrivateKey, header, claims map[string]any) string {
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	digest := sha256.Sum256([]byte(input))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// authorize is the customer signing in at Google: what RAK's redirect asked
// for, answered with a code bound to its challenge and nonce.
func (g *fakeGoogle) authorize(t *testing.T, location string) (code, state string) {
	t.Helper()
	u, err := url.Parse(location)
	if err != nil || !strings.HasPrefix(location, g.srv.URL+"/o/oauth2/v2/auth?") {
		t.Fatalf("redirected to %q", location)
	}
	q := u.Query()
	if q.Get("response_type") != "code" || q.Get("client_id") != g.client || q.Get("code_challenge_method") != "S256" ||
		q.Get("scope") != "openid email profile" || q.Get("nonce") == "" || q.Get("state") == "" || q.Get("code_challenge") == "" {
		t.Fatalf("asked Google for %v", q)
	}
	code = randomToken()
	g.mu.Lock()
	g.codes[code] = grant{challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri"), nonce: q.Get("nonce")}
	g.mu.Unlock()
	return code, q.Get("state")
}

type rig struct {
	google *fakeGoogle
	store  *memStore
	auth   *Auth
	srv    *httptest.Server
	client *http.Client
}

func newRig(t *testing.T, devLogin bool) *rig {
	g := newFakeGoogle(t)
	st := newMemStore()
	r := &rig{google: g, store: st}
	mux := http.NewServeMux()
	r.srv = httptest.NewTLSServer(CSRF(mux))
	t.Cleanup(r.srv.Close)
	r.auth = New(Config{
		PublicURL: r.srv.URL, GoogleClientID: g.client, GoogleClientSecret: g.secret,
		StateSecret: []byte(strings.Repeat("k", 40)), DevLogin: devLogin, Issuer: g.srv.URL,
		HTTPClient: g.srv.Client(),
	}, st)
	r.auth.Register(mux)
	jar, _ := cookiejar.New(nil)
	r.client = r.srv.Client()
	r.client.Jar = jar
	r.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return r
}

func (r *rig) get(t *testing.T, path string) *http.Response {
	t.Helper()
	resp, err := r.client.Get(r.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func (r *rig) post(t *testing.T, path, body string, csrf bool) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, r.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if csrf {
		req.Header.Set(CSRFHeader, "1")
	}
	resp, err := r.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func cookieOf(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func decode(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// signIn runs the flow up to the callback and returns the callback's answer.
func (r *rig) signIn(t *testing.T, next string) *http.Response {
	t.Helper()
	start := r.get(t, "/api/auth/google/start?next="+url.QueryEscape(next))
	if start.StatusCode != http.StatusFound {
		t.Fatalf("start answered %d", start.StatusCode)
	}
	oauth := cookieOf(start, stateCookie)
	if oauth == nil || !oauth.HttpOnly || !oauth.Secure || oauth.SameSite != http.SameSiteLaxMode || oauth.Path != statePath {
		t.Fatalf("the state cookie %+v", oauth)
	}
	code, state := r.google.authorize(t, start.Header.Get("Location"))
	return r.get(t, "/api/auth/google/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state))
}

func TestSignInWithGoogle(t *testing.T) {
	r := newRig(t, false)
	cfg := decode(t, r.get(t, "/api/auth/config"))
	if cfg["google"] != true || cfg["dev_login"] != false {
		t.Fatalf("config %v", cfg)
	}
	if me := r.get(t, "/api/me"); me.StatusCode != http.StatusUnauthorized || decode(t, me)["code"] != "unauthenticated" {
		t.Fatal("signed in before signing in")
	}
	cb := r.signIn(t, "/projects/abc?tab=chat")
	if cb.StatusCode != http.StatusFound || cb.Header.Get("Location") != "/projects/abc?tab=chat" {
		t.Fatalf("callback %d to %q", cb.StatusCode, cb.Header.Get("Location"))
	}
	session := cookieOf(cb, SessionCookie)
	if session == nil || !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteLaxMode ||
		session.Path != "/" || session.MaxAge != int(SessionTTL/time.Second) {
		t.Fatalf("the session cookie %+v", session)
	}
	if c := cookieOf(cb, stateCookie); c == nil || c.MaxAge >= 0 {
		t.Fatal("the state cookie is not spent by the callback")
	}
	me := decode(t, r.get(t, "/api/me"))
	user, _ := me["user"].(map[string]any)
	if user["email"] != "rosa@example.com" || user["name"] != "Rosa" {
		t.Fatalf("me %v", me)
	}
	if _, leaked := user["google_sub"]; leaked {
		t.Fatal("the Google subject is shown")
	}
	if r.store.users["1098765"].ID == "" {
		t.Fatal("the user is kept by Google's subject")
	}

	// Signing out ends the session.
	if out := r.post(t, "/api/auth/logout", "", true); out.StatusCode != http.StatusNoContent {
		t.Fatalf("logout %d", out.StatusCode)
	}
	if me := r.get(t, "/api/me"); me.StatusCode != http.StatusUnauthorized {
		t.Fatal("signed in after signing out")
	}
	if len(r.store.sessions) != 0 {
		t.Fatal("the session is kept after signing out")
	}
}

func TestANextPageOfAnotherSiteIsRAKsProjects(t *testing.T) {
	for _, next := range []string{"//evil.example/x", `/\evil.example`, "https://evil.example", "javascript:alert(1)", "evil", ""} {
		r := newRig(t, false)
		cb := r.signIn(t, next)
		if cb.StatusCode != http.StatusFound || cb.Header.Get("Location") != DefaultNext {
			t.Errorf("next %q landed on %q", next, cb.Header.Get("Location"))
		}
	}
}

func signInError(t *testing.T, resp *http.Response) string {
	t.Helper()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("answered %d", resp.StatusCode)
	}
	u, _ := url.Parse(resp.Header.Get("Location"))
	if u.Path != SignInPage || cookieOf(resp, SessionCookie) != nil {
		t.Fatalf("a failed sign-in landed on %q, or signed someone in", resp.Header.Get("Location"))
	}
	return u.Query().Get("error")
}

func TestIDTokensThatAreRefused(t *testing.T) {
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	for name, tc := range map[string]struct {
		claims func(map[string]any)
		signer *rsa.PrivateKey
		header map[string]any
	}{
		"expired":           {claims: func(c map[string]any) { c["exp"] = time.Now().Add(-5 * time.Minute).Unix() }},
		"issued later":      {claims: func(c map[string]any) { c["iat"] = time.Now().Add(10 * time.Minute).Unix() }},
		"another client":    {claims: func(c map[string]any) { c["aud"] = "someone-else" }},
		"given to another":  {claims: func(c map[string]any) { c["aud"] = []string{"rak.apps.googleusercontent.com", "x"}; c["azp"] = "x" }},
		"another issuer":    {claims: func(c map[string]any) { c["iss"] = "https://evil.example" }},
		"another nonce":     {claims: func(c map[string]any) { c["nonce"] = "replayed" }},
		"unverified email":  {claims: func(c map[string]any) { c["email_verified"] = false }},
		"no verified claim": {claims: func(c map[string]any) { delete(c, "email_verified") }},
		"no subject":        {claims: func(c map[string]any) { c["sub"] = "" }},
		"another key":       {signer: other},
		"an unknown key":    {header: map[string]any{"alg": "RS256", "kid": "k9"}},
		"HS256":             {header: map[string]any{"alg": "HS256", "kid": "k1"}},
		"none":              {header: map[string]any{"alg": "none", "kid": "k1"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, false)
			r.google.claims, r.google.signer, r.google.header = tc.claims, tc.signer, tc.header
			if code := signInError(t, r.signIn(t, "/")); code != failToken {
				t.Fatalf("code %q", code)
			}
		})
	}
	// A string "true" is Google's too.
	r := newRig(t, false)
	r.google.claims = func(c map[string]any) {
		c["email_verified"] = "true"
		c["iss"] = strings.TrimPrefix(r.google.srv.URL, "https://")
	}
	if cb := r.signIn(t, "/"); cookieOf(cb, SessionCookie) == nil {
		t.Fatal(`email_verified "true", and an issuer without its scheme, refused`)
	}
}

func TestCallbacksThatAreNotTheSignIns(t *testing.T) {
	r := newRig(t, false)
	start := r.get(t, "/api/auth/google/start")
	code, state := r.google.authorize(t, start.Header.Get("Location"))

	// Another state.
	if c := signInError(t, r.get(t, "/api/auth/google/callback?code="+code+"&state=forged")); c != failState {
		t.Fatalf("another state: %q", c)
	}
	// No cookie at all (the jar's was spent by that callback).
	if c := signInError(t, r.get(t, "/api/auth/google/callback?code="+code+"&state="+state)); c != failState {
		t.Fatalf("no cookie: %q", c)
	}
	// A cookie RAK did not sign.
	forged := oauthState{State: "s", Nonce: "n", Verifier: "v", Next: "/", Expires: time.Now().Add(time.Hour).Unix()}.seal([]byte("not RAK's"))
	req, _ := http.NewRequest(http.MethodGet, r.srv.URL+"/api/auth/google/callback?code="+code+"&state=s", nil)
	req.AddCookie(&http.Cookie{Name: stateCookie, Value: forged})
	resp, err := r.srv.Client().Transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if c := signInError(t, resp); c != failState {
		t.Fatalf("a forged cookie: %q", c)
	}
	// A sign-in that took too long.
	late := oauthState{State: "s", Nonce: "n", Verifier: "v", Next: "/", Expires: time.Now().Add(-time.Second).Unix()}.seal(r.auth.cfg.StateSecret)
	if _, err := openState(r.auth.cfg.StateSecret, late, time.Now()); err == nil {
		t.Fatal("an expired state opened")
	}
	// A code with the wrong verifier: Google refuses it.
	r2 := newRig(t, false)
	start = r2.get(t, "/api/auth/google/start")
	code, state = r2.google.authorize(t, start.Header.Get("Location"))
	r2.google.mu.Lock()
	g := r2.google.codes[code]
	g.challenge = "not-the-challenge"
	r2.google.codes[code] = g
	r2.google.mu.Unlock()
	if c := signInError(t, r2.get(t, "/api/auth/google/callback?code="+code+"&state="+state)); c != failRefused {
		t.Fatalf("a verifier Google refuses: %q", c)
	}
	// The customer said no at Google.
	if c := signInError(t, r2.get(t, "/api/auth/google/callback?error=access_denied")); c != failCancelled {
		t.Fatalf("access denied: %q", c)
	}
}

func TestKeysAreFetchedForAnUnknownKeyAtMostOnceAMinute(t *testing.T) {
	r := newRig(t, false)
	for i := 0; i < 3; i++ {
		if cookieOf(r.signIn(t, "/"), SessionCookie) == nil {
			t.Fatal("sign-in failed")
		}
	}
	r.google.header = map[string]any{"alg": "RS256", "kid": "rotated"}
	for i := 0; i < 3; i++ {
		_ = r.signIn(t, "/")
	}
	if r.google.keyFetchs != 1 {
		t.Fatalf("keys fetched %d times: once, and not again for an unknown key within the minute", r.google.keyFetchs)
	}
	now := time.Now().Add(2 * time.Minute)
	r.auth.google.now = func() time.Time { return now }
	r.auth.cfg.Now = r.auth.google.now
	_ = r.signIn(t, "/")
	_ = r.signIn(t, "/")
	if r.google.keyFetchs != 2 {
		t.Fatalf("keys fetched %d times: a minute on, once more", r.google.keyFetchs)
	}
}

func TestDevLogin(t *testing.T) {
	off := newRig(t, false)
	if resp := off.post(t, "/api/auth/dev-login", `{"email":"a@b.example"}`, true); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("dev login without RAK_DEV_LOGIN: %d", resp.StatusCode)
	}
	r := newRig(t, true)
	if resp := r.post(t, "/api/auth/dev-login", `{"email":"a@b.example"}`, false); resp.StatusCode != http.StatusForbidden || decode(t, resp)["code"] != "csrf" {
		t.Fatalf("dev login without X-RAK: %d", resp.StatusCode)
	}
	for _, bad := range []string{`{"email":"not an email"}`, `{"email":"Ada <a@b.example>"}`, `nope`} {
		if resp := r.post(t, "/api/auth/dev-login", bad, true); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, resp.StatusCode)
		}
	}
	resp := r.post(t, "/api/auth/dev-login", `{"email":" Dev@Example.com ","name":"Dev"}`, true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dev login %d", resp.StatusCode)
	}
	user := decode(t, resp)["user"].(map[string]any)
	if user["email"] != "dev@example.com" || cookieOf(resp, SessionCookie) == nil {
		t.Fatalf("signed in %v", user)
	}
	if r.store.users["dev:dev@example.com"].ID == "" {
		t.Fatal("a dev user is kept by a subject of its own")
	}
	if me := r.get(t, "/api/me"); me.StatusCode != http.StatusOK {
		t.Fatalf("me %d", me.StatusCode)
	}
	if cfg := decode(t, r.get(t, "/api/auth/config")); cfg["dev_login"] != true {
		t.Fatalf("config %v", cfg)
	}
}

func TestCSRF(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := CSRF(ok)
	for _, tc := range []struct {
		method, header string
		want           int
	}{
		{"GET", "", 418}, {"HEAD", "", 418}, {"OPTIONS", "", 418},
		{"POST", "", 403}, {"POST", "0", 403}, {"POST", "true", 403}, {"POST", "1", 418},
		{"PUT", "", 403}, {"PATCH", "", 403}, {"DELETE", "", 403}, {"DELETE", "1", 418},
	} {
		req := httptest.NewRequest(tc.method, "/api/x", nil)
		if tc.header != "" {
			req.Header.Set(CSRFHeader, tc.header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s with X-RAK %q: %d, want %d", tc.method, tc.header, rec.Code, tc.want)
		}
	}
}

func TestAStolenStateCookieIsUselessWithoutTheSecret(t *testing.T) {
	secret := []byte(strings.Repeat("k", 40))
	sealed := oauthState{State: "s", Nonce: "n", Verifier: "v", Next: "/x", Expires: time.Now().Add(time.Minute).Unix()}.seal(secret)
	payload, _, _ := strings.Cut(sealed, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	tampered := strings.Replace(string(raw), `"/x"`, `"//evil"`, 1)
	forged := base64.RawURLEncoding.EncodeToString([]byte(tampered)) + sealed[len(payload):]
	if _, err := openState(secret, forged, time.Now()); err == nil {
		t.Fatal("a tampered state opened")
	}
	if s, err := openState(secret, sealed, time.Now()); err != nil || s.Next != "/x" {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestSignInWithGoogleWhereItIsNotSetUp(t *testing.T) {
	a := New(Config{PublicURL: "https://rak.example", DevLogin: true}, newMemStore())
	mux := http.NewServeMux()
	a.Register(mux)
	for _, path := range []string{"/api/auth/google/start?next=/x", "/api/auth/google/callback?code=c&state=s"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		u, _ := url.Parse(rec.Header().Get("Location"))
		if rec.Code != http.StatusFound || u.Path != SignInPage || u.Query().Get("error") != failNotConfigured {
			t.Fatalf("%s: %d to %q", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}
