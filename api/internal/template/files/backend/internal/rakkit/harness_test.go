package rakkit

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The tests that need Postgres run where RAK_TEST_DATABASE_URL names one, a
// database of their own each; the rest run anywhere:
//
//	RAK_TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable' go test ./internal/rakkit/

// testKey is opaque, as a real key is: its MAC part may hold "_".
const testKey = "rkp_shop_Qx_3k-9_ZpLw7"

// quiet is a logger for tests that look at no log.
var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// testPool is a pool on a new database of the test's own, dropped after it.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("RAK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RAK_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "rakkit_test_" + hex.EncodeToString(b)
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connecting to RAK_TEST_DATABASE_URL: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("CREATE DATABASE: %v", err)
	}
	_ = admin.Close(ctx)
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		admin, err := pgx.Connect(ctx, base)
		if err != nil {
			return
		}
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(ctx)
	})
	return pool
}

// fakeKit is RAK Kit's API as docs/plans/kit.md gives it, in memory.
type fakeKit struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	returnTo   string            // the return_to the start must be given
	starts     []url.Values      // each start's query
	codes      map[string]string // the kit's one-time code → its challenge
	exchanges  int               // exchanges that worked
	identity   googleIdentity    // whom an exchange names
	deny       bool              // the person cancels at Google
	failWith   string            // the kit fails after Google, with these words
	sends      []string          // phones a code was sent to
	verifies   int
	tickets    int
	bodies     []string // the tickets' request bodies
	auth       []string // every Authorization header of an API call
	refuseWith *kitError
	// ticketWithoutURL makes a ticket with no upload_url.
	ticketWithoutURL bool
}

func newFakeKit(t *testing.T) *fakeKit {
	f := &fakeKit{t: t, codes: map[string]string{}, identity: googleIdentity{
		Provider: "google", Sub: "google-sub-1", Email: "Asha@Example.com", EmailVerified: true,
		Name: "Asha Rao", Picture: "https://lh3.googleusercontent.com/a/asha",
	}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/auth/google/start", f.start)
	mux.HandleFunc("POST /v1/auth/google/exchange", f.api(f.exchange))
	mux.HandleFunc("POST /v1/otp/send", f.api(f.send))
	mux.HandleFunc("POST /v1/otp/verify", f.api(f.verify))
	mux.HandleFunc("POST /v1/media/tickets", f.api(f.ticket))
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeKit) refuse(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}

// api checks the bearer key and any refusal the test set before h.
func (f *fakeKit) api(h func(w http.ResponseWriter, r *http.Request, body []byte)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		refusal := f.refuseWith
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+testKey {
			f.refuse(w, http.StatusUnauthorized, "bad_key", "This call needs the app's RAK Kit key.")
			return
		}
		if refusal != nil {
			body := map[string]any{"error": refusal.Message, "code": refusal.Code}
			if refusal.RetryAfter != nil {
				body["retry_after"] = refusal.RetryAfter
			}
			writeJSON(w, refusal.Status, body)
			return
		}
		h(w, r, body)
	}
}

func (f *fakeKit) start(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, q)
	if q.Get("key") != testKey {
		f.refuse(w, http.StatusUnauthorized, "bad_key", "Not this app's key.")
		return
	}
	if q.Get("return_to") != f.returnTo {
		http.Error(w, "return_to is not one of the app's origins", http.StatusBadRequest)
		return
	}
	if n := len(q.Get("state")); n < 8 || n > 200 || len(q.Get("code_challenge")) != 43 {
		http.Error(w, "bad state or challenge", http.StatusBadRequest)
		return
	}
	back := url.Values{"state": {q.Get("state")}}
	if f.deny {
		back.Set("error", "access_denied")
	} else if f.failWith != "" {
		back.Set("error", "server_error")
		back.Set("error_description", f.failWith)
	} else {
		code := randomToken()
		f.codes[code] = q.Get("code_challenge")
		back.Set("code", code)
	}
	http.Redirect(w, r, q.Get("return_to")+"?"+back.Encode(), http.StatusFound)
}

func (f *fakeKit) exchange(w http.ResponseWriter, r *http.Request, body []byte) {
	code, verifier := jsonField(body, "code"), jsonField(body, "code_verifier")
	f.mu.Lock()
	defer f.mu.Unlock()
	challenge, ok := f.codes[code]
	delete(f.codes, code)
	if !ok || challengeOf(verifier) != challenge {
		f.refuse(w, http.StatusBadRequest, "bad_code", "That sign-in code does not work.")
		return
	}
	f.exchanges++
	writeJSON(w, http.StatusOK, f.identity)
}

func (f *fakeKit) send(w http.ResponseWriter, r *http.Request, body []byte) {
	phone, ok := indianMobile(jsonField(body, "phone"))
	if !ok {
		f.refuse(w, http.StatusBadRequest, "bad_phone", "That is not an Indian mobile number.")
		return
	}
	f.mu.Lock()
	f.sends = append(f.sends, phone)
	f.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "expires_in": 300, "resend_after": 30})
}

// The fake's codes: 123456 is right, 000000 has expired, any other is wrong.
func (f *fakeKit) verify(w http.ResponseWriter, r *http.Request, body []byte) {
	phone, ok := indianMobile(jsonField(body, "phone"))
	if !ok {
		f.refuse(w, http.StatusBadRequest, "bad_phone", "That is not an Indian mobile number.")
		return
	}
	f.mu.Lock()
	f.verifies++
	f.mu.Unlock()
	switch jsonField(body, "code") {
	case "123456":
		writeJSON(w, http.StatusOK, map[string]any{"verified": true, "phone": "+91" + phone})
	case "000000":
		writeJSON(w, http.StatusOK, map[string]any{"verified": false, "expired": true})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"verified": false, "attempts_left": 4})
	}
}

func (f *fakeKit) ticket(w http.ResponseWriter, r *http.Request, body []byte) {
	f.mu.Lock()
	f.tickets++
	f.bodies = append(f.bodies, string(body))
	broken := f.ticketWithoutURL
	f.mu.Unlock()
	if broken {
		writeJSON(w, http.StatusOK, map[string]any{"ticket": "tkt_1"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":     "tkt_1",
		"upload_url": f.srv.URL + "/v1/media?ticket=tkt_1",
		"expires_at": "2026-11-25T10:10:00Z",
		"max_bytes":  10485760,
	})
}

func indianMobile(s string) (string, bool) {
	s = strings.ReplaceAll(s, " ", "")
	for _, p := range []string{"+91", "91", "0"} {
		if len(s) > 10 && strings.HasPrefix(s, p) {
			s = strings.TrimPrefix(s, p)
			break
		}
	}
	if len(s) != 10 || s[0] < '6' || s[0] > '9' {
		return "", false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return s, true
}

func jsonField(body []byte, name string) string {
	var m map[string]any
	_ = json.Unmarshal(body, &m)
	s, _ := m[name].(string)
	return s
}

// testApp is an app with rakkit mounted, behind TLS (the cookies are
// Secure), with a browser of its own.
type testApp struct {
	t    *testing.T
	srv  *httptest.Server
	pool *pgxpool.Pool
	kit  *fakeKit
	logs *syncBuffer
	// clock is what Config.Now answers.
	clock *testClock
	// browser follows redirects and keeps cookies.
	browser *http.Client
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newTestApp(t *testing.T, opts ...func(*Config)) *testApp {
	t.Helper()
	pool := testPool(t)
	a := &testApp{t: t, pool: pool, kit: newFakeKit(t), logs: &syncBuffer{},
		clock: &testClock{t: time.Now()}}
	mux := http.NewServeMux()
	a.srv = httptest.NewUnstartedServer(mux)
	a.srv.StartTLS()
	t.Cleanup(a.srv.Close)
	a.kit.returnTo = a.srv.URL + "/api/auth/google/callback"
	cfg := Config{
		KitURL:    a.kit.srv.URL,
		Key:       testKey,
		PublicURL: a.srv.URL,
		Logger:    slog.New(slog.NewTextHandler(a.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:       a.clock.now,
	}
	for _, o := range opts {
		o(&cfg)
	}
	Mount(mux, pool, cfg)
	// The app's own routes.
	mux.Handle("GET /api/whoami", RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := CurrentUser(r)
		if !ok {
			t.Error("CurrentUser behind RequireUser gave no user")
		}
		writeJSON(w, http.StatusOK, u)
	})))
	mux.HandleFunc("GET /api/greeting", func(w http.ResponseWriter, r *http.Request) {
		if u, ok := CurrentUser(r); ok {
			_, _ = io.WriteString(w, "hello "+u.ID)
			return
		}
		_, _ = io.WriteString(w, "hello visitor")
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "page "+r.URL.Path)
	})
	a.browser = a.newBrowser()
	return a
}

// newBrowser is another browser, with cookies of its own.
func (a *testApp) newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	c := *a.srv.Client()
	c.Jar = jar
	return &c
}

// noFollow is browser b that stops at the first redirect.
func noFollow(b *http.Client) *http.Client {
	c := *b
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

func (a *testApp) get(b *http.Client, path string) *http.Response {
	a.t.Helper()
	resp, err := b.Get(a.srv.URL + path)
	if err != nil {
		a.t.Fatalf("GET %s: %v", path, err)
	}
	a.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// post sends body as JSON from the app's own page, as fetch would.
func (a *testApp) post(b *http.Client, path string, body any, headers ...string) *http.Response {
	a.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(http.MethodPost, a.srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := b.Do(req)
	if err != nil {
		a.t.Fatalf("POST %s: %v", path, err)
	}
	a.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func decode(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatalf("%s: not JSON: %v", resp.Request.URL.Path, err)
	}
	return m
}

func wantStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	if resp.StatusCode != want {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s %s: status %d, want %d: %s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, want, body)
	}
}

// me is GET /api/auth/me: the user, or nil for 401.
func (a *testApp) me(b *http.Client) *User {
	a.t.Helper()
	resp := a.get(b, "/api/auth/me")
	if resp.StatusCode == http.StatusUnauthorized {
		return nil
	}
	wantStatus(a.t, resp, http.StatusOK)
	var u User
	if err := json.NewDecoder(resp.Body).Decode(&u); err != nil {
		a.t.Fatal(err)
	}
	return &u
}

// signInByPhone signs browser b in as phone (10 digits) and is the user.
func (a *testApp) signInByPhone(b *http.Client, phone string) User {
	a.t.Helper()
	wantStatus(a.t, a.post(b, "/api/auth/otp/send", map[string]string{"phone": phone}), http.StatusOK)
	resp := a.post(b, "/api/auth/otp/verify", map[string]string{"phone": phone, "code": "123456"})
	wantStatus(a.t, resp, http.StatusOK)
	var out struct {
		Verified bool `json:"verified"`
		User     User `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || !out.Verified {
		a.t.Fatalf("verify: %+v %v", out, err)
	}
	return out.User
}

// signInWithGoogle runs the whole Google sign-in in browser b, from next,
// and is where it ended.
func (a *testApp) signInWithGoogle(b *http.Client, next string) *url.URL {
	a.t.Helper()
	resp := a.get(b, "/api/auth/google/start?next="+url.QueryEscape(next))
	wantStatus(a.t, resp, http.StatusOK)
	return resp.Request.URL
}

func (a *testApp) count(query string, args ...any) int {
	a.t.Helper()
	var n int
	if err := a.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		a.t.Fatalf("%s: %v", query, err)
	}
	return n
}

func cookieNamed(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}
