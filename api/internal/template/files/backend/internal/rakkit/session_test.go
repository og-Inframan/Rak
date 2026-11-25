package rakkit

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestTheSessionCookieAndWhatIsKept(t *testing.T) {
	a := newTestApp(t)
	wantStatus(t, a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "9876543210"}), http.StatusOK)
	resp := a.post(a.browser, "/api/auth/otp/verify", map[string]string{"phone": "9876543210", "code": "123456"})
	wantStatus(t, resp, http.StatusOK)
	c := cookieNamed(resp, sessionCookie)
	if c == nil {
		t.Fatal("no session cookie")
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" ||
		c.MaxAge != 30*24*60*60 || len(c.Value) != 43 {
		t.Fatalf("cookie %+v", c)
	}
	var kept []byte
	var expires time.Time
	if err := a.pool.QueryRow(context.Background(), `SELECT token_hash, expires_at FROM sessions`).Scan(&kept, &expires); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte(c.Value))
	if !bytes.Equal(kept, h[:]) || bytes.Contains(kept, []byte(c.Value)) {
		t.Fatal("the session is not kept by its token's hash alone")
	}
	if d := expires.Sub(a.clock.now()); d < 30*24*time.Hour-time.Minute || d > 30*24*time.Hour+time.Minute {
		t.Fatalf("the session lasts %s", d)
	}
}

func TestMeWhenSignedOut(t *testing.T) {
	a := newTestApp(t)
	resp := a.get(a.browser, "/api/auth/me")
	wantStatus(t, resp, http.StatusUnauthorized)
	if got := decode(t, resp); got["code"] != "signed_out" || got["error"] == "" {
		t.Fatalf("answer %v", got)
	}
	// A cookie that is no session is no one.
	appURL, _ := url.Parse(a.srv.URL)
	a.browser.Jar.SetCookies(appURL, []*http.Cookie{{Name: sessionCookie, Value: randomToken(), Path: "/", Secure: true}})
	if a.me(a.browser) != nil {
		t.Fatal("a made-up token signed in")
	}
}

func TestLogoutEndsTheSession(t *testing.T) {
	a := newTestApp(t)
	a.signInByPhone(a.browser, "9876543210")
	if a.me(a.browser) == nil {
		t.Fatal("not signed in")
	}
	resp := a.post(a.browser, "/api/auth/logout", nil)
	wantStatus(t, resp, http.StatusNoContent)
	if c := cookieNamed(resp, sessionCookie); c == nil || c.MaxAge >= 0 {
		t.Fatalf("the cookie was not cleared: %+v", c)
	}
	if a.me(a.browser) != nil {
		t.Fatal("still signed in")
	}
	if n := a.count(`SELECT count(*) FROM sessions`); n != 0 {
		t.Fatalf("%d sessions kept", n)
	}
	// Signed out already, it is the same.
	wantStatus(t, a.post(a.browser, "/api/auth/logout", nil), http.StatusNoContent)
}

func TestLogoutEndsThatSessionAlone(t *testing.T) {
	a := newTestApp(t)
	phone, laptop := a.browser, a.newBrowser()
	a.signInByPhone(phone, "9876543210")
	a.signInByPhone(laptop, "9876543210")
	wantStatus(t, a.post(laptop, "/api/auth/logout", nil), http.StatusNoContent)
	if a.me(laptop) != nil || a.me(phone) == nil {
		t.Fatal("logout ended the wrong sessions")
	}
}

func TestASessionEndsAfterThirtyDays(t *testing.T) {
	a := newTestApp(t)
	a.signInByPhone(a.browser, "9876543210")
	a.clock.advance(29 * 24 * time.Hour)
	if a.me(a.browser) == nil {
		t.Fatal("signed out after 29 days")
	}
	a.clock.advance(2 * 24 * time.Hour)
	if a.me(a.browser) != nil {
		t.Fatal("still signed in after 31 days")
	}
	// The next sign-in lets go of it.
	a.signInByPhone(a.newBrowser(), "9123456789")
	if n := a.count(`SELECT count(*) FROM sessions`); n != 1 {
		t.Fatalf("%d sessions kept, want the new one alone", n)
	}
}

func TestASignInReplacesTheSessionItCameWith(t *testing.T) {
	a := newTestApp(t)
	a.signInByPhone(a.browser, "9876543210")
	appURL, _ := url.Parse(a.srv.URL)
	first := ""
	for _, c := range a.browser.Jar.Cookies(appURL) {
		if c.Name == sessionCookie {
			first = c.Value
		}
	}
	a.signInWithGoogle(a.browser, "/")
	if n := a.count(`SELECT count(*) FROM sessions WHERE token_hash = $1`, tokenHash(first)); n != 0 {
		t.Fatal("the session from before the sign-in is still kept")
	}
	if n := a.count(`SELECT count(*) FROM sessions`); n != 1 {
		t.Fatalf("%d sessions, want 1", n)
	}
}

func TestRequireUserAndCurrentUser(t *testing.T) {
	a := newTestApp(t)
	resp := a.get(a.browser, "/api/whoami")
	wantStatus(t, resp, http.StatusUnauthorized)
	if got := decode(t, resp); got["code"] != "signed_out" {
		t.Fatalf("answer %v", got)
	}
	if body := readBody(t, a.get(a.browser, "/api/greeting")); body != "hello visitor" {
		t.Fatalf("greeting %q", body)
	}

	u := a.signInByPhone(a.browser, "9876543210")
	resp = a.get(a.browser, "/api/whoami")
	wantStatus(t, resp, http.StatusOK)
	if got := decode(t, resp); got["id"] != u.ID || got["phone"] != "+919876543210" {
		t.Fatalf("whoami %v", got)
	}
	if body := readBody(t, a.get(a.browser, "/api/greeting")); body != "hello "+u.ID {
		t.Fatalf("greeting %q", body)
	}
}

func TestMigrateIsIdempotentAndBringsAnOlderTableOn(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `CREATE TABLE users (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), name text NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	k := newKit(pool, Config{})
	u, err := k.signInPhone(ctx, nil, "+919876543210")
	if err != nil || u.Phone != "+919876543210" {
		t.Fatalf("%+v %v", u, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (phone) VALUES ('+919876543210')`); !isUniqueViolation(err) {
		t.Fatalf("a second user with the phone: %v", err)
	}
}

func TestMountStartsBeforeTheDatabaseAndMakesTheTablesLater(t *testing.T) {
	base := os.Getenv("RAK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RAK_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "rakkit_test_" + hex.EncodeToString(b)
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name // not made yet
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	logs := &syncBuffer{}
	mux := http.NewServeMux()
	Mount(mux, pool, Config{Logger: slog.New(slog.NewTextHandler(logs, nil))})
	if !strings.Contains(logs.String(), "not made yet") {
		t.Fatalf("Mount did not say the tables are not made: %s", logs)
	}
	// With the database down, a visitor with a cookie is told to try again.
	r := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: randomToken()})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("me with no database: %d %s", rec.Code, rec.Body)
	}

	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(ctx)
	})
	k := mounted.Load()
	if _, err := k.signInPhone(ctx, nil, "+919876543210"); err != nil {
		t.Fatalf("the first sign-in once the database is up: %v", err)
	}
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
