package kit

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGoogle is an OpenID Connect provider of the test's own: its discovery
// document, a token endpoint that checks the code's client, redirect and
// PKCE verifier, and its keys, an RSA key of the test's.
type fakeGoogle struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	kid    string
	client string
	secret string

	mu    sync.Mutex
	codes map[string]googleGrant
	// claims, when set, change the next ID token's.
	claims func(map[string]any)
	// tokenRefused makes the token endpoint refuse every code.
	tokenRefused bool
}

type googleGrant struct {
	challenge, redirectURI, nonce string
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGoogle{key: key, kid: "k1", client: "rak.apps.googleusercontent.com", secret: "shh", codes: map[string]googleGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": g.srv.URL, "authorization_endpoint": g.srv.URL + "/o/oauth2/v2/auth",
			"token_endpoint": g.srv.URL + "/token", "jwks_uri": g.srv.URL + "/oauth2/v3/certs",
		})
	})
	mux.HandleFunc("GET /oauth2/v3/certs", func(w http.ResponseWriter, r *http.Request) {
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
		refused := g.tokenRefused
		g.mu.Unlock()
		if !ok || refused || r.Form.Get("grant_type") != "authorization_code" ||
			r.Form.Get("client_id") != g.client || r.Form.Get("client_secret") != g.secret ||
			r.Form.Get("redirect_uri") != gr.redirectURI || pkceChallenge(r.Form.Get("code_verifier")) != gr.challenge {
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
		"iss": g.srv.URL, "aud": g.client, "azp": g.client, "sub": "1098765", "email": "rosa@example.com",
		"email_verified": true, "name": "Rosa", "picture": "https://lh3.googleusercontent.com/a/rosa",
		"nonce": nonce, "iat": now, "exp": now + 3600,
	}
	g.mu.Lock()
	if g.claims != nil {
		g.claims(claims)
	}
	g.mu.Unlock()
	h, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": g.kid, "typ": "JWT"})
	c, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	digest := sha256.Sum256([]byte(input))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, g.key, crypto.SHA256, digest[:])
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// authorize is the person signing in at Google: what the kit's redirect
// asked for, answered with a code bound to its challenge, redirect and nonce.
func (g *fakeGoogle) authorize(t *testing.T, location string) (code, state string, asked url.Values) {
	t.Helper()
	u, err := url.Parse(location)
	if err != nil || !strings.HasPrefix(location, g.srv.URL+"/o/oauth2/v2/auth?") {
		t.Fatalf("sent to %q", location)
	}
	q := u.Query()
	code = randomToken()
	g.mu.Lock()
	g.codes[code] = googleGrant{challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri"), nonce: q.Get("nonce")}
	g.mu.Unlock()
	return code, q.Get("state"), q
}

// rig is a kit with the fake Google and its stores, and a browser that
// follows no redirect.
type rig struct {
	google *fakeGoogle
	apps   *MemoryApps
	quota  Quota
	store  AuthStore
	kit    *Server
	srv    *httptest.Server
	client *http.Client
	key    string

	mu  sync.Mutex
	now time.Time
}

const appOrigin = "https://bakery.example"
const returnTo = appOrigin + "/api/auth/google/callback?next=%2Fmenu"

type rigOptions struct {
	quotas Quotas
	quota  Quota
	store  AuthStore
}

func newRig(t *testing.T, o rigOptions) *rig {
	t.Helper()
	g := newFakeGoogle(t)
	r := &rig{google: g, now: time.Now(), quota: o.quota, store: o.store}
	if r.quota == nil {
		r.quota = &MemoryQuota{}
	}
	if r.store == nil {
		r.store = &MemoryAuthStore{}
	}
	r.apps = NewMemoryApps(App{Slug: "bakery", Origins: []string{appOrigin}}, App{Slug: "cafe", Origins: []string{"https://cafe.example"}},
		App{Slug: "not-live"})
	mux := http.NewServeMux()
	r.srv = httptest.NewServer(mux)
	t.Cleanup(r.srv.Close)
	r.kit = New(Config{
		PublicURL: "https://kit.example/", KeySecret: testSecret,
		GoogleClientID: g.client, GoogleClientSecret: g.secret, GoogleIssuer: g.srv.URL, HTTPClient: g.srv.Client(),
		Quotas: o.quotas, Now: r.clock,
	}, Deps{Apps: r.apps, Quota: r.quota, Auth: r.store, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	mux.Handle("/", r.kit.Handler())
	r.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r.key = AppKey(testSecret, "bakery")
	return r
}

func (r *rig) clock() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now
}

func (r *rig) advance(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = r.now.Add(d)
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

// startQuery is a start's query: the app's key, return_to, state and
// challenge, with what changes laid over them.
func (r *rig) startQuery(verifier string, change map[string]string) string {
	q := url.Values{
		"key": {r.key}, "return_to": {returnTo}, "state": {"app-state-0123"}, "code_challenge": {pkceChallenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	for k, v := range change {
		if v == "" {
			q.Del(k)
		} else {
			q.Set(k, v)
		}
	}
	return q.Encode()
}

func (r *rig) start(t *testing.T, verifier string, change map[string]string) *http.Response {
	t.Helper()
	return r.get(t, "/v1/auth/google/start?"+r.startQuery(verifier, change))
}

// signIn runs a sign-in to the callback, and returns where it sent the
// browser.
func (r *rig) signIn(t *testing.T, verifier string) *url.URL {
	t.Helper()
	start := r.start(t, verifier, nil)
	if start.StatusCode != http.StatusFound {
		t.Fatalf("start answered %d: %s", start.StatusCode, readAll(start))
	}
	code, state, _ := r.google.authorize(t, start.Header.Get("Location"))
	cb := r.get(t, "/v1/auth/google/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state))
	if cb.StatusCode != http.StatusFound {
		t.Fatalf("callback answered %d: %s", cb.StatusCode, readAll(cb))
	}
	u, err := url.Parse(cb.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (r *rig) exchange(t *testing.T, key, code, verifier string) (int, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"code": code, "code_verifier": verifier})
	req, _ := http.NewRequest(http.MethodPost, r.srv.URL+"/v1/auth/google/exchange", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, v
}

func readAll(resp *http.Response) string {
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// pageCode is the error word of a page of the kit's, its rak-kit-error.
func pageCode(t *testing.T, resp *http.Response) string {
	t.Helper()
	body := readAll(resp)
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || !strings.Contains(body, "<h1>") {
		t.Fatalf("not a page (%s): %s", resp.Header.Get("Content-Type"), body)
	}
	if strings.Contains(body, "goroutine") || strings.Contains(body, ".go:") {
		t.Fatalf("a page with a stack trace: %s", body)
	}
	_, after, ok := strings.Cut(body, `<meta name="rak-kit-error" content="`)
	if !ok {
		t.Fatalf("a page with no error word: %s", body)
	}
	code, _, _ := strings.Cut(after, `"`)
	return code
}

func newVerifier() string { return randomToken() } // 43 characters of base64url

func TestSignInWithGoogleThroughTheKit(t *testing.T) {
	r := newRig(t, rigOptions{})
	verifier := newVerifier()

	// The start sends the browser to Google, with the kit's own state,
	// nonce and PKCE.
	start := r.start(t, verifier, nil)
	if start.StatusCode != http.StatusFound {
		t.Fatalf("start %d: %s", start.StatusCode, readAll(start))
	}
	code, kitState, asked := r.google.authorize(t, start.Header.Get("Location"))
	for k, want := range map[string]string{
		"response_type": "code", "client_id": r.google.client, "scope": "openid email profile",
		"redirect_uri": "https://kit.example/v1/auth/google/callback", "code_challenge_method": "S256", "prompt": "select_account",
	} {
		if asked.Get(k) != want {
			t.Errorf("asked Google for %s=%q, want %q", k, asked.Get(k), want)
		}
	}
	if asked.Get("nonce") == "" || len(kitState) != 43 || kitState == "app-state-0123" ||
		len(asked.Get("code_challenge")) != 43 || asked.Get("code_challenge") == pkceChallenge(verifier) {
		t.Fatalf("the kit's own state, nonce and challenge with Google: %v", asked)
	}
	if start.Header.Get("Cache-Control") != "no-store" || start.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("the start's headers: %v", start.Header)
	}
	if n := r.quota.(*MemoryQuota).Used("bakery", KindSignIn, r.clock()); n != 1 {
		t.Fatalf("sign-ins counted %d, want 1", n)
	}

	// Google's return sends the browser back to the app with a code and its
	// own state, its own query kept.
	cb := r.get(t, "/v1/auth/google/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(kitState))
	if cb.StatusCode != http.StatusFound {
		t.Fatalf("callback %d: %s", cb.StatusCode, readAll(cb))
	}
	back, _ := url.Parse(cb.Header.Get("Location"))
	if back.Scheme+"://"+back.Host != appOrigin || back.Path != "/api/auth/google/callback" || back.Query().Get("next") != "/menu" ||
		back.Query().Get("state") != "app-state-0123" || len(back.Query().Get("code")) != 43 || back.Query().Get("error") != "" {
		t.Fatalf("sent back to %q", cb.Header.Get("Location"))
	}
	appCode := back.Query().Get("code")

	// The app's backend exchanges it, with its verifier, for who signed in.
	status, who := r.exchange(t, r.key, appCode, verifier)
	if status != http.StatusOK {
		t.Fatalf("exchange %d: %v", status, who)
	}
	want := map[string]any{"provider": "google", "sub": "1098765", "email": "rosa@example.com", "email_verified": true,
		"name": "Rosa", "picture": "https://lh3.googleusercontent.com/a/rosa"}
	for k, v := range want {
		if who[k] != v {
			t.Errorf("%s = %v, want %v", k, who[k], v)
		}
	}
	if len(who) != len(want) {
		t.Fatalf("answered %v", who)
	}

	// The code works once.
	if status, body := r.exchange(t, r.key, appCode, verifier); status != http.StatusBadRequest || body["code"] != "bad_code" {
		t.Fatalf("a code used twice: %d %v", status, body)
	}
	// And Google's return works once.
	again := r.get(t, "/v1/auth/google/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(kitState))
	if again.StatusCode != http.StatusBadRequest || pageCode(t, again) != "sign_in_expired" {
		t.Fatalf("a callback used twice: %d", again.StatusCode)
	}
	if p, c := r.store.(*MemoryAuthStore).Kept(); p != 0 || c != 0 {
		t.Fatalf("kept %d sign-ins and %d codes after they were used", p, c)
	}
}

func TestAnEmailGoogleHasNotVerifiedIsSaidSo(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.google.claims = func(c map[string]any) { c["email_verified"] = false; delete(c, "picture") }
	verifier := newVerifier()
	back := r.signIn(t, verifier)
	status, who := r.exchange(t, r.key, back.Query().Get("code"), verifier)
	if status != http.StatusOK || who["email_verified"] != false || who["picture"] != "" {
		t.Fatalf("%d %v", status, who)
	}
}

func TestExchangesThatAreRefused(t *testing.T) {
	forged := AppKey([]byte(strings.Repeat("x", 40)), "bakery")
	for name, tc := range map[string]struct {
		key      string // "" the app's own, "-" none
		code     func(code string) string
		verifier func(verifier string) string
		wait     time.Duration
		status   int
		word     string
		spent    bool // the code cannot be used after, even rightly
	}{
		"a wrong verifier":          {verifier: func(string) string { return newVerifier() }, status: 400, word: "bad_code", spent: true},
		"a verifier too short":      {verifier: func(v string) string { return v[:20] }, status: 400, word: "bad_code", spent: true},
		"no verifier":               {verifier: func(string) string { return "" }, status: 400, word: "bad_code", spent: true},
		"another app's key":         {key: AppKey(testSecret, "cafe"), status: 400, word: "bad_code", spent: true},
		"an expired code":           {wait: codeFor + time.Second, status: 400, word: "bad_code", spent: true},
		"a code the kit never made": {code: func(string) string { return randomToken() }, status: 400, word: "bad_code"},
		"no code":                   {code: func(string) string { return "" }, status: 400, word: "bad_code"},
		"no key":                    {key: "-", status: 401, word: "bad_key"},
		"a key RAK did not make":    {key: forged, status: 401, word: "bad_key"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			verifier := newVerifier()
			code := r.signIn(t, verifier).Query().Get("code")
			key, presented, v := r.key, code, verifier
			switch tc.key {
			case "":
			case "-":
				key = ""
			default:
				key = tc.key
			}
			if tc.code != nil {
				presented = tc.code(code)
			}
			if tc.verifier != nil {
				v = tc.verifier(verifier)
			}
			r.advance(tc.wait)
			status, body := r.exchange(t, key, presented, v)
			if status != tc.status || body["code"] != tc.word || body["error"] == "" {
				t.Fatalf("%d %v, want %d %s", status, body, tc.status, tc.word)
			}
			r.advance(-tc.wait)
			status, _ = r.exchange(t, r.key, code, verifier)
			if spent := status != http.StatusOK; spent != tc.spent {
				t.Fatalf("the code is spent: %v, want %v (%d)", spent, tc.spent, status)
			}
		})
	}
	// A body that is not the call's.
	r := newRig(t, rigOptions{})
	for _, body := range []string{`{"code":"x","other":1}`, `nope`, ``} {
		req, _ := http.NewRequest(http.MethodPost, r.srv.URL+"/v1/auth/google/exchange", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+r.key)
		resp, err := r.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%q: %d", body, resp.StatusCode)
		}
	}
	// The scheme of the Authorization header is read whatever its case.
	verifier := newVerifier()
	code := r.signIn(t, verifier).Query().Get("code")
	b, _ := json.Marshal(map[string]string{"code": code, "code_verifier": verifier})
	req, _ := http.NewRequest(http.MethodPost, r.srv.URL+"/v1/auth/google/exchange", bytes.NewReader(b))
	req.Header.Set("Authorization", "bearer "+r.key)
	resp, err := r.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a lower-case bearer: %d", resp.StatusCode)
	}
}

func TestStartsThatAreRefused(t *testing.T) {
	r := newRig(t, rigOptions{})
	v := newVerifier()
	for name, tc := range map[string]struct {
		change map[string]string
		status int
		code   string
		back   bool // the page links back to the app's origin
	}{
		"no key":                       {map[string]string{"key": ""}, 401, "bad_key", false},
		"a forged key":                 {map[string]string{"key": AppKey([]byte(strings.Repeat("x", 40)), "bakery")}, 401, "bad_key", false},
		"the key of an app RAK lacks":  {map[string]string{"key": AppKey(testSecret, "nobody")}, 401, "bad_key", false},
		"a return_to off the origins":  {map[string]string{"return_to": "https://evil.example/cb"}, 400, "bad_return_to", true},
		"a return_to over http":        {map[string]string{"return_to": "http://bakery.example/cb"}, 400, "bad_return_to", true},
		"a return_to with a user":      {map[string]string{"return_to": "https://evil.example@bakery.example/cb"}, 400, "bad_return_to", true},
		"another app's origin":         {map[string]string{"return_to": "https://cafe.example/cb"}, 400, "bad_return_to", true},
		"a relative return_to":         {map[string]string{"return_to": "/cb"}, 400, "bad_return_to", true},
		"no return_to":                 {map[string]string{"return_to": ""}, 400, "bad_return_to", true},
		"a return_to too long":         {map[string]string{"return_to": appOrigin + "/" + strings.Repeat("a", 2100)}, 400, "bad_return_to", true},
		"no state":                     {map[string]string{"state": ""}, 400, "bad_state", true},
		"a state too short":            {map[string]string{"state": "abc"}, 400, "bad_state", true},
		"a state too long":             {map[string]string{"state": strings.Repeat("s", 201)}, 400, "bad_state", true},
		"a state with a space":         {map[string]string{"state": "app state 0123"}, 400, "bad_state", true},
		"no challenge":                 {map[string]string{"code_challenge": ""}, 400, "bad_challenge", true},
		"a challenge that is no S256":  {map[string]string{"code_challenge": "short"}, 400, "bad_challenge", true},
		"a plain challenge":            {map[string]string{"code_challenge_method": "plain"}, 400, "bad_challenge", true},
		"a challenge of other letters": {map[string]string{"code_challenge": strings.Repeat("!", 43)}, 400, "bad_challenge", true},
	} {
		t.Run(name, func(t *testing.T) {
			resp := r.start(t, v, tc.change)
			if resp.StatusCode != tc.status {
				t.Fatalf("%d, want %d", resp.StatusCode, tc.status)
			}
			if resp.Header.Get("Location") != "" {
				t.Fatalf("a refused start sends the browser on, to %q", resp.Header.Get("Location"))
			}
			body := readAll(resp)
			resp.Body = io.NopCloser(strings.NewReader(body))
			if code := pageCode(t, resp); code != tc.code {
				t.Fatalf("code %q, want %q", code, tc.code)
			}
			if strings.Contains(body, `href="https://evil.example`) {
				t.Fatal("the page links to the address it refused")
			}
			if got := strings.Contains(body, `<a href="`+appOrigin+`">`); got != tc.back {
				t.Fatalf("links back to the app: %v, want %v: %s", got, tc.back, body)
			}
		})
	}
	if n := r.quota.(*MemoryQuota).Used("bakery", KindSignIn, r.clock()); n != 0 {
		t.Fatalf("a refused start counted %d sign-ins", n)
	}
	if p, _ := r.store.(*MemoryAuthStore).Kept(); p != 0 {
		t.Fatalf("a refused start kept %d sign-ins", p)
	}

	// An app not live yet has nowhere to return to.
	r.key = AppKey(testSecret, "not-live")
	resp := r.start(t, v, map[string]string{"return_to": "https://not-live.example/cb"})
	body := readAll(resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "not live yet") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
}

func TestCancellingAtGoogleGoesBackToTheApp(t *testing.T) {
	r := newRig(t, rigOptions{})
	start := r.start(t, newVerifier(), nil)
	_, kitState, _ := r.google.authorize(t, start.Header.Get("Location"))
	cb := r.get(t, "/v1/auth/google/callback?error=access_denied&state="+url.QueryEscape(kitState))
	back, _ := url.Parse(cb.Header.Get("Location"))
	if cb.StatusCode != http.StatusFound || back.Host != "bakery.example" || back.Path != "/api/auth/google/callback" ||
		back.Query().Get("error") != "access_denied" || back.Query().Get("state") != "app-state-0123" || back.Query().Has("code") {
		t.Fatalf("%d to %q", cb.StatusCode, cb.Header.Get("Location"))
	}
}

func TestOtherFailuresAtGoogleGoBackToTheAppAsServerErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(r *rig)
		query func(code, state string) string
	}{
		"Google's error":          {query: func(_, s string) string { return "error=server_error&state=" + url.QueryEscape(s) }},
		"no code":                 {query: func(_, s string) string { return "state=" + url.QueryEscape(s) }},
		"a code Google refuses":   {setup: func(r *rig) { r.google.tokenRefused = true }},
		"a token for another app": {setup: func(r *rig) { r.google.claims = func(c map[string]any) { c["aud"] = "someone-else" } }},
		"a token of another sign-in": {setup: func(r *rig) {
			r.google.claims = func(c map[string]any) { c["nonce"] = "replayed" }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			if tc.setup != nil {
				tc.setup(r)
			}
			start := r.start(t, newVerifier(), nil)
			code, kitState, _ := r.google.authorize(t, start.Header.Get("Location"))
			q := "code=" + url.QueryEscape(code) + "&state=" + url.QueryEscape(kitState)
			if tc.query != nil {
				q = tc.query(code, kitState)
			}
			cb := r.get(t, "/v1/auth/google/callback?"+q)
			back, _ := url.Parse(cb.Header.Get("Location"))
			if cb.StatusCode != http.StatusFound || back.Host != "bakery.example" || back.Query().Get("error") != "server_error" ||
				back.Query().Get("error_description") == "" || back.Query().Get("state") != "app-state-0123" || back.Query().Has("code") {
				t.Fatalf("%d to %q", cb.StatusCode, cb.Header.Get("Location"))
			}
			if _, c := r.store.(*MemoryAuthStore).Kept(); c != 0 {
				t.Fatal("a failed sign-in made a code")
			}
		})
	}
}

func TestASignInThatTookTooLongIsAPage(t *testing.T) {
	r := newRig(t, rigOptions{})
	start := r.start(t, newVerifier(), nil)
	code, kitState, _ := r.google.authorize(t, start.Header.Get("Location"))
	r.advance(signInFor + time.Second)
	cb := r.get(t, "/v1/auth/google/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(kitState))
	body := readAll(cb)
	cb.Body = io.NopCloser(strings.NewReader(body))
	if cb.StatusCode != http.StatusBadRequest || cb.Header.Get("Location") != "" || pageCode(t, cb) != "sign_in_expired" {
		t.Fatalf("%d %q", cb.StatusCode, cb.Header.Get("Location"))
	}
	if !strings.Contains(body, `<a href="`+appOrigin+`">`) {
		t.Fatalf("the page of a sign-in it knows links back to the app: %s", body)
	}
	// A state it never made, or none.
	for _, q := range []string{"state=" + randomToken() + "&code=x", "code=x", "error=access_denied"} {
		resp := r.get(t, "/v1/auth/google/callback?"+q)
		if resp.StatusCode != http.StatusBadRequest || pageCode(t, resp) != "sign_in_expired" {
			t.Fatalf("%s: %d", q, resp.StatusCode)
		}
	}
}

func TestTheSignInQuota(t *testing.T) {
	r := newRig(t, rigOptions{quotas: Quotas{SignIns: 2}})
	for i := 0; i < 2; i++ {
		if resp := r.start(t, newVerifier(), nil); resp.StatusCode != http.StatusFound {
			t.Fatalf("start %d of 2: %d", i+1, resp.StatusCode)
		}
	}
	resp := r.start(t, newVerifier(), nil)
	body := readAll(resp)
	resp.Body = io.NopCloser(strings.NewReader(body))
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Location") != "" || resp.Header.Get("Retry-After") == "" ||
		pageCode(t, resp) != "quota_reached" || !strings.Contains(body, "the 2 sign-ins RAK Kit gives it a day") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if p, _ := r.store.(*MemoryAuthStore).Kept(); p != 2 {
		t.Fatalf("kept %d sign-ins, want the 2 the quota allowed", p)
	}
	// Another app has its own.
	r.key = AppKey(testSecret, "cafe")
	if resp := r.start(t, newVerifier(), map[string]string{"return_to": "https://cafe.example/cb"}); resp.StatusCode != http.StatusFound {
		t.Fatalf("another app: %d", resp.StatusCode)
	}
}

func TestGoogleUnreachableAtTheStartIsAPage(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.google.srv.Close()
	resp := r.start(t, newVerifier(), nil)
	if resp.StatusCode != http.StatusServiceUnavailable || pageCode(t, resp) != "unavailable" {
		t.Fatalf("%d", resp.StatusCode)
	}
	if n := r.quota.(*MemoryQuota).Used("bakery", KindSignIn, r.clock()); n != 0 {
		t.Fatalf("a start Google never saw counted %d", n)
	}
}

func TestSignInWithGoogleOnPostgres(t *testing.T) {
	pool := testPool(t)
	q := NewPostgresQuota(pool)
	r := newRig(t, rigOptions{quota: q, store: NewPostgresAuthStore(pool), quotas: Quotas{SignIns: 1}})
	verifier := newVerifier()
	back := r.signIn(t, verifier)
	status, who := r.exchange(t, r.key, back.Query().Get("code"), verifier)
	if status != http.StatusOK || who["sub"] != "1098765" || who["email"] != "rosa@example.com" {
		t.Fatalf("%d %v", status, who)
	}
	if status, _ := r.exchange(t, r.key, back.Query().Get("code"), verifier); status != http.StatusBadRequest {
		t.Fatalf("a code used twice: %d", status)
	}
	if n, err := q.Used(context.Background(), "bakery", KindSignIn, r.clock()); err != nil || n != 1 {
		t.Fatalf("counted %d %v", n, err)
	}
	if resp := r.start(t, newVerifier(), nil); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("over the quota: %d", resp.StatusCode)
	}
	for _, table := range []string{"kit_signins", "kit_signin_codes"} {
		var n int
		if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s holds %d after its sign-in: %v", table, n, err)
		}
	}
}
