package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/kit"
)

const kitKey = "rkp_shop_Qx_3k-9_ZpLw7"

// fakeKit is RAK Kit's API, enough for a phone sign-in and a ticket.
type fakeKit struct {
	srv     *httptest.Server
	mu      sync.Mutex
	sends   []string
	tickets int
}

func newFakeKit(t *testing.T) *fakeKit {
	f := &fakeKit{}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+kitKey {
				w.WriteHeader(401)
				reply(w, map[string]string{"error": "bad key", "code": "bad_key"})
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("POST /v1/otp/send", auth(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		f.sends = append(f.sends, in["phone"])
		f.mu.Unlock()
		reply(w, map[string]any{"sent": true, "expires_in": 300, "resend_after": 30})
	}))
	mux.HandleFunc("POST /v1/otp/verify", auth(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["code"] != "123456" {
			reply(w, map[string]any{"verified": false, "attempts_left": 4})
			return
		}
		reply(w, map[string]any{"verified": true, "phone": "+91" + strings.TrimPrefix(in["phone"], "+91")})
	}))
	mux.HandleFunc("POST /v1/media/tickets", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.tickets++
		f.mu.Unlock()
		reply(w, map[string]any{"ticket": "tkt_1", "upload_url": "https://kit.example/v1/media?ticket=tkt_1",
			"expires_at": "2026-11-28T10:10:00Z", "max_bytes": 10485760})
	}))
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// signIn signs in by phone through the server and is the session cookie.
func signIn(t *testing.T, do func(method, path string, body any, headers ...string) answer, phone string) string {
	t.Helper()
	a := do("POST", "/api/auth/otp/send", map[string]string{"phone": phone}, "Sec-Fetch-Site", "same-origin")
	want(t, a, 200)
	a = do("POST", "/api/auth/otp/verify", map[string]string{"phone": phone, "code": "123456"}, "Sec-Fetch-Site", "same-origin")
	want(t, a, 200)
	for _, c := range a.Cookies() {
		if c.Name == kit.SessionCookie {
			if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || len(c.Value) != 43 {
				t.Fatalf("the session cookie %+v", c)
			}
			return c.Value
		}
	}
	t.Fatalf("no session cookie: %v", a.Header)
	return ""
}

func TestSignInThroughRAKKitIsThePerson(t *testing.T) {
	fk := newFakeKit(t)
	store := kit.NewMemStore()
	k := kit.New(store, kit.Config{URL: fk.srv.URL, Key: kitKey, Logger: quiet})
	f := newFake()
	keeper := "+919876543210"
	f.roles = func(u core.User) []string {
		if u.Phone == keeper {
			return []string{"shopkeeper", "customer"}
		}
		return []string{"customer"}
	}
	app := newTest(t, f, Options{Kit: k})
	call := func(method, path string, body any, headers ...string) answer {
		return do(t, app, method, path, body, headers...)
	}

	// Not signed in: me says so, and the kit's own route is 401.
	if got := call("GET", "/api/me", nil).json(t); got["signed_in"] != false {
		t.Fatalf("me before: %v", got)
	}
	want(t, call("GET", "/api/auth/me", nil), 401)

	token := signIn(t, call, "9876543210")
	cookie := kit.SessionCookie + "=" + token
	a := call("GET", "/api/me", nil, "Cookie", cookie)
	want(t, a, 200)
	got := a.json(t)
	if got["signed_in"] != true || got["user"].(map[string]any)["phone"] != keeper {
		t.Fatalf("me after: %v", got)
	}
	if roles, _ := json.Marshal(got["roles"]); string(roles) != `["shopkeeper","customer","anyone"]` {
		t.Fatalf("roles %s", roles)
	}
	a = call("GET", "/api/auth/me", nil, "Cookie", cookie)
	want(t, a, 200)
	if got := a.json(t); got["phone"] != keeper {
		t.Fatalf("the kit's me: %v", got)
	}
	// A write of the engine's carries the person.
	want(t, call("POST", "/api/c/products", map[string]any{"name": "x"}, "Cookie", cookie), 201)
	if c := f.last(); c.Me.User.Phone != keeper || c.Me.User.ID == "" {
		t.Fatalf("the person %+v", c.Me.User)
	}
	// A shopkeeper may upload (uploads.by): the kit's ticket.
	a = call("POST", "/api/uploads/ticket", nil, "Cookie", cookie)
	want(t, a, 200)
	if got := a.json(t); got["ticket"] != "tkt_1" || got["upload_url"] == "" {
		t.Fatalf("ticket %v", got)
	}

	// A customer alone may not.
	other := signIn(t, call, "9123456789")
	a = call("POST", "/api/uploads/ticket", nil, "Cookie", kit.SessionCookie+"="+other)
	want(t, a, 403)
	if got := a.json(t); got["code"] != "forbidden" {
		t.Fatalf("a customer's ticket: %v", got)
	}
	// Nobody signed in is told to.
	a = call("POST", "/api/uploads/ticket", nil)
	want(t, a, 401)
	if got := a.json(t); got["code"] != "signed_out" {
		t.Fatalf("nobody's ticket: %v", got)
	}
	// Nor from another site.
	want(t, call("POST", "/api/uploads/ticket", nil, "Cookie", cookie, "Sec-Fetch-Site", "cross-site"), 403)
	if fk.tickets != 1 {
		t.Fatalf("the kit was asked for %d tickets, want 1", fk.tickets)
	}

	// Logging out ends it.
	a = call("POST", "/api/auth/logout", nil, "Cookie", cookie, "Sec-Fetch-Site", "same-origin")
	want(t, a, 204)
	if got := call("GET", "/api/me", nil, "Cookie", cookie).json(t); got["signed_in"] != false {
		t.Fatalf("me after logout: %v", got)
	}
	// A made-up token is nobody.
	if got := call("GET", "/api/me", nil, "Cookie", kit.SessionCookie+"=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA").json(t); got["signed_in"] != false {
		t.Fatalf("a made-up token: %v", got)
	}
}

func TestTheStaffUploadWithThePIN(t *testing.T) {
	fk := newFakeKit(t)
	k := kit.New(kit.NewMemStore(), kit.Config{URL: fk.srv.URL, Key: kitKey, Logger: quiet})
	app := newTest(t, newFake(), Options{Kit: k, PIN: kit.NewPIN("4321", nil)})
	for _, path := range []string{"/api/uploads/ticket", "/api/admin/uploads/ticket"} {
		want(t, do(t, app, "POST", path, nil, kit.PINHeader, "4321"), 200)
		want(t, do(t, app, "POST", path, nil, kit.PINHeader, "1111"), 401)
	}
}

func TestSignInWithNoKitSaysSo(t *testing.T) {
	app := newTest(t, newFake(), Options{})
	a := do(t, app, "POST", "/api/auth/otp/send", map[string]string{"phone": "9876543210"})
	want(t, a, 503)
	if got := a.json(t); got["code"] != "not_configured" {
		t.Fatalf("answer %v", got)
	}
	a = do(t, app, "GET", "/api/auth/google/start?next=/cart", nil)
	want(t, a, 302)
	if loc := a.Header.Get("Location"); loc != "/cart?signin_error=unavailable" {
		t.Fatalf("Location %q", loc)
	}
	want(t, do(t, app, "GET", "/api/auth/nothing", nil), 404)
}
