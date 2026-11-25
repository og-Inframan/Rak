package rakkit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestGoogleSignInComesBackSignedIn(t *testing.T) {
	a := newTestApp(t)
	end := a.signInWithGoogle(a.browser, "/orders?tab=open")
	if end.Host != strings.TrimPrefix(a.srv.URL, "https://") || end.Path != "/orders" || end.Query().Get("tab") != "open" {
		t.Fatalf("ended at %s, want the app's /orders?tab=open", end)
	}
	if e := end.Query().Get("signin_error"); e != "" {
		t.Fatalf("signin_error=%s", e)
	}
	if a.kit.exchanges != 1 {
		t.Fatalf("%d exchanges, want 1", a.kit.exchanges)
	}
	start := a.kit.starts[0]
	if start.Get("key") != testKey || start.Get("return_to") != a.srv.URL+"/api/auth/google/callback" {
		t.Fatalf("the kit's start was given %v", start)
	}
	u := a.me(a.browser)
	if u == nil {
		t.Fatal("not signed in after the callback")
	}
	if u.Email != "asha@example.com" || u.Name != "Asha Rao" || u.Picture == "" || u.ID == "" || u.Phone != "" {
		t.Fatalf("me is %+v", u)
	}
	var sub string
	if err := a.pool.QueryRow(context.Background(), `SELECT google_sub FROM users WHERE id = $1::uuid`, u.ID).Scan(&sub); err != nil || sub != "google-sub-1" {
		t.Fatalf("google_sub %q, %v", sub, err)
	}
	// The sign-in's own cookie went with the callback.
	appURL, _ := url.Parse(a.srv.URL)
	for _, c := range a.browser.Jar.Cookies(appURL) {
		if c.Name == googleCookie {
			t.Fatal("the sign-in's cookie is still there")
		}
	}

	// The same Google account, in another browser, is the same user.
	other := a.newBrowser()
	a.signInWithGoogle(other, "/")
	if again := a.me(other); again == nil || again.ID != u.ID {
		t.Fatalf("second sign-in is %+v, want user %s", again, u.ID)
	}
	if n := a.count(`SELECT count(*) FROM users`); n != 1 {
		t.Fatalf("%d users, want 1", n)
	}
}

func TestGoogleSignInLinksTheUserWithItsVerifiedEmail(t *testing.T) {
	a := newTestApp(t)
	var id string
	if err := a.pool.QueryRow(context.Background(),
		`INSERT INTO users (email, phone) VALUES ('asha@example.com', '+919876543210') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	a.signInWithGoogle(a.browser, "/")
	u := a.me(a.browser)
	if u == nil || u.ID != id || u.Phone != "+919876543210" || u.Name != "Asha Rao" {
		t.Fatalf("me is %+v, want user %s with the phone kept and the name filled", u, id)
	}
}

func TestGoogleSignInWithAnUnverifiedEmailIsAnotherUser(t *testing.T) {
	a := newTestApp(t)
	if _, err := a.pool.Exec(context.Background(), `INSERT INTO users (email) VALUES ('asha@example.com')`); err != nil {
		t.Fatal(err)
	}
	a.kit.identity.EmailVerified = false
	a.signInWithGoogle(a.browser, "/")
	u := a.me(a.browser)
	if u == nil || u.Email != "" {
		t.Fatalf("me is %+v, want a new user with no email", u)
	}
	if n := a.count(`SELECT count(*) FROM users`); n != 2 {
		t.Fatalf("%d users, want 2", n)
	}
}

func TestGoogleSignInWhileSignedInByPhoneIsTheSameUser(t *testing.T) {
	a := newTestApp(t)
	byPhone := a.signInByPhone(a.browser, "9876543210")
	a.signInWithGoogle(a.browser, "/")
	u := a.me(a.browser)
	if u == nil || u.ID != byPhone.ID || u.Phone != "+919876543210" || u.Email != "asha@example.com" {
		t.Fatalf("me is %+v, want user %s with phone and email", u, byPhone.ID)
	}
}

func TestGoogleCallbackRefusesAStateThatIsNotItsOwn(t *testing.T) {
	a := newTestApp(t)
	b := noFollow(a.browser)
	resp := a.get(b, "/api/auth/google/start?next=/cart")
	wantStatus(t, resp, http.StatusFound)
	kitStart, _ := url.Parse(resp.Header.Get("Location"))
	if !strings.HasPrefix(kitStart.String(), a.kit.srv.URL+"/v1/auth/google/start?") {
		t.Fatalf("start sent the browser to %s", kitStart)
	}
	state := kitStart.Query().Get("state")

	resp = a.get(b, "/api/auth/google/callback?code=anything&state="+url.QueryEscape(state+"x"))
	wantStatus(t, resp, http.StatusFound)
	if loc := resp.Header.Get("Location"); loc != "/cart?signin_error=failed" {
		t.Fatalf("callback sent the browser to %q", loc)
	}
	if cookieNamed(resp, sessionCookie) != nil {
		t.Fatal("a session cookie was set")
	}
	if a.kit.exchanges != 0 || len(a.kit.auth) != 0 {
		t.Fatal("the kit was asked to exchange a code whose state did not match")
	}
	if a.me(a.browser) != nil {
		t.Fatal("signed in")
	}
	// The attempt is gone: its own state does not work after it.
	resp = a.get(b, "/api/auth/google/callback?code=anything&state="+url.QueryEscape(state))
	if loc := resp.Header.Get("Location"); loc != "/?signin_error=expired" {
		t.Fatalf("a second callback sent the browser to %q", loc)
	}
}

func TestGoogleCallbackWithNoSignInUnderWayHasExpired(t *testing.T) {
	a := newTestApp(t)
	resp := a.get(noFollow(a.newBrowser()), "/api/auth/google/callback?code=c&state=s")
	wantStatus(t, resp, http.StatusFound)
	if loc := resp.Header.Get("Location"); loc != "/?signin_error=expired" {
		t.Fatalf("Location %q", loc)
	}
}

func TestGoogleCallbackRefusesACodeTheKitDoesNot(t *testing.T) {
	a := newTestApp(t)
	b := noFollow(a.browser)
	resp := a.get(b, "/api/auth/google/start?next=/")
	kitStart, _ := url.Parse(resp.Header.Get("Location"))
	resp = a.get(b, "/api/auth/google/callback?code=forged&state="+url.QueryEscape(kitStart.Query().Get("state")))
	if loc := resp.Header.Get("Location"); loc != "/?signin_error=failed" {
		t.Fatalf("Location %q", loc)
	}
	if a.me(a.browser) != nil {
		t.Fatal("signed in with a forged code")
	}
}

func TestGoogleCancelledComesBackSaying(t *testing.T) {
	a := newTestApp(t)
	a.kit.deny = true
	end := a.signInWithGoogle(a.browser, "/account")
	if end.Path != "/account" || end.Query().Get("signin_error") != "cancelled" {
		t.Fatalf("ended at %s", end)
	}
	if a.me(a.browser) != nil {
		t.Fatal("signed in")
	}
}

func TestGoogleFailureAtTheKitComesBackWithItsWords(t *testing.T) {
	a := newTestApp(t)
	a.kit.failWith = "Google did not answer.\nTry again in a minute."
	b := noFollow(a.browser)
	resp := a.get(b, "/api/auth/google/start?next=/account")
	kitStart := resp.Header.Get("Location")
	resp, err := b.Get(kitStart)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	resp = a.get(b, strings.TrimPrefix(resp.Header.Get("Location"), a.srv.URL))
	if loc := resp.Header.Get("Location"); loc != "/account?signin_error=failed" {
		t.Fatalf("Location %q", loc)
	}
	c := cookieNamed(resp, signInErrorCookie)
	if c == nil || c.HttpOnly || !c.Secure || c.Path != "/" || c.MaxAge != 60 {
		t.Fatalf("the words' cookie is %+v", c)
	}
	if words, _ := url.QueryUnescape(c.Value); words != "Google did not answer. Try again in a minute." {
		t.Fatalf("the words are %q", words)
	}
	if cookieNamed(resp, sessionCookie) != nil || a.kit.exchanges != 0 || a.me(a.browser) != nil {
		t.Fatal("signed in")
	}
}

func TestPlainWords(t *testing.T) {
	if got := plainWords(" a\tb\r\n\x00c  "); got != "a b c" {
		t.Fatalf("%q", got)
	}
	if got := plainWords(strings.Repeat("é", 300)); len([]rune(got)) != 201 || !strings.HasSuffix(got, "…") {
		t.Fatalf("%d runes", len([]rune(got)))
	}
}

func TestGoogleSignInNeverSendsThePersonAway(t *testing.T) {
	a := newTestApp(t)
	host := strings.TrimPrefix(a.srv.URL, "https://")
	for _, next := range []string{
		"//evil.example/x", "https://evil.example/", "/\\evil.example", "\\\\evil.example",
		"javascript:alert(1)", "evil.example", "/\tx", "http:/evil.example", "/x\r\nLocation: https://evil.example",
	} {
		b := a.newBrowser()
		end := a.signInWithGoogle(b, next)
		if end.Host != host || end.Path != "/" || end.RawQuery != "" {
			t.Errorf("next %q ended at %s, want the app's /", next, end)
		}
		if a.me(b) == nil {
			t.Errorf("next %q: not signed in", next)
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "/",
		"/":                             "/",
		"/orders":                       "/orders",
		"/orders?tab=open#top":          "/orders?tab=open#top",
		"/a/b/../c":                     "/a/b/../c",
		"//evil.example":                "/",
		"///evil.example":               "/",
		"/\\evil.example":               "/",
		"https://evil.example/":         "/",
		"http:/evil.example":            "/",
		"javascript:alert(1)":           "/",
		"evil.example":                  "/",
		"/x\r\nLocation: //evil":        "/",
		"/\x00":                         "/",
		"/%0d%0aSet-Cookie:x=1":         "/%0d%0aSet-Cookie:x=1", // encoded: a path, not a header
		"/" + strings.Repeat("a", 2001): "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGoogleStartKeepsItsStateInACookie(t *testing.T) {
	k := newKit(nil, Config{KitURL: "https://kit.example", Key: testKey, PublicURL: "https://shop.example", Logger: quiet})
	mux := http.NewServeMux()
	k.routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/auth/google/start?next=/menu", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("status %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	q := loc.Query()
	if loc.Scheme+"://"+loc.Host+loc.Path != "https://kit.example/v1/auth/google/start" ||
		q.Get("return_to") != "https://shop.example/api/auth/google/callback" || q.Get("key") != testKey {
		t.Fatalf("Location %s", loc)
	}
	var c *http.Cookie
	for _, x := range rec.Result().Cookies() {
		if x.Name == googleCookie {
			c = x
		}
	}
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != 600 {
		t.Fatalf("cookie %+v", c)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(c.Value)
	var att googleAttempt
	if err := json.Unmarshal(raw, &att); err != nil {
		t.Fatal(err)
	}
	if att.State != q.Get("state") || att.Next != "/menu" || challengeOf(att.Verifier) != q.Get("code_challenge") ||
		len(q.Get("code_challenge")) != 43 || len(att.Verifier) != 43 {
		t.Fatalf("attempt %+v against %v", att, q)
	}
}

func TestReturnToIsTheAppsOwnOrigin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		public  string
		headers map[string]string
		host    string
		want    string
	}{
		{"APP_PUBLIC_URL", "https://shop.example/ignored/path", map[string]string{"X-Forwarded-Host": "other.example"}, "api:8080", "https://shop.example"},
		{"forwarded", "", map[string]string{"X-Forwarded-Host": "web-shop.prod.example", "X-Forwarded-Proto": "https"}, "api:8080", "https://web-shop.prod.example"},
		{"forwarded lists", "", map[string]string{"X-Forwarded-Host": "a.example, b.example", "X-Forwarded-Proto": "https,http"}, "api:8080", "https://a.example"},
		{"host alone is https", "", nil, "shop.example", "https://shop.example"},
		{"a laptop", "", nil, "localhost:5173", "http://localhost:5173"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := newKit(nil, Config{KitURL: "https://kit.example", Key: testKey, PublicURL: tc.public, Logger: quiet})
			r := httptest.NewRequest(http.MethodGet, "/api/auth/google/start", nil)
			r.Host = tc.host
			for h, v := range tc.headers {
				r.Header.Set(h, v)
			}
			if got := k.appOrigin(r); got != tc.want {
				t.Fatalf("appOrigin = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGoogleStartWithNoKitSaysSo(t *testing.T) {
	k := newKit(nil, Config{Logger: quiet})
	mux := http.NewServeMux()
	k.routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/auth/google/start?next=/menu", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/menu?signin_error=unavailable" {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Location"))
	}
}
