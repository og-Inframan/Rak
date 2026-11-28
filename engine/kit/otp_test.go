package kit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOTPSendPassesOnTheKitsAnswer(t *testing.T) {
	a := newTestApp(t)
	resp := a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "+91 98765 43210"})
	wantStatus(t, resp, http.StatusOK)
	got := decode(t, resp)
	if got["sent"] != true || got["expires_in"] != float64(300) || got["resend_after"] != float64(30) {
		t.Fatalf("answer %v", got)
	}
	if len(a.kit.sends) != 1 || a.kit.sends[0] != "9876543210" {
		t.Fatalf("the kit sent %v", a.kit.sends)
	}
	// The kit is told whom the code is for: here the test's own address.
	if a.kit.visitors[0] != "127.0.0.1" {
		t.Fatalf("the send named the visitor %q, want 127.0.0.1", a.kit.visitors[0])
	}
	if a.kit.auth[0] != "Bearer "+testKey {
		t.Fatalf("Authorization %q", a.kit.auth[0])
	}
}

func TestOTPSendPassesOnTheKitsRefusal(t *testing.T) {
	a := newTestApp(t)
	resp := a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "12345"})
	wantStatus(t, resp, http.StatusBadRequest)
	if got := decode(t, resp); got["code"] != "bad_phone" || got["error"] != "That is not an Indian mobile number." {
		t.Fatalf("answer %v", got)
	}

	a.kit.refuseWith = &kitError{Status: http.StatusTooManyRequests, Code: "too_many",
		Message: "Wait 25 seconds before asking for another code.", RetryAfter: json.RawMessage(`25`)}
	resp = a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "9876543210"})
	wantStatus(t, resp, http.StatusTooManyRequests)
	if got := decode(t, resp); got["code"] != "too_many" || got["retry_after"] != float64(25) ||
		got["error"] != "Wait 25 seconds before asking for another code." {
		t.Fatalf("answer %v", got)
	}

	a.kit.refuseWith = &kitError{Status: http.StatusBadGateway, Code: "sms_failed", Message: "The text message could not be sent."}
	resp = a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "9876543210"})
	wantStatus(t, resp, http.StatusBadGateway)
	if got := decode(t, resp); got["code"] != "sms_failed" || got["retry_after"] != nil {
		t.Fatalf("answer %v", got)
	}
}

func TestOTPVerifySignsInAndMakesTheUser(t *testing.T) {
	a := newTestApp(t)
	wantStatus(t, a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "9876543210"}), http.StatusOK)

	resp := a.post(a.browser, "/api/auth/otp/verify", map[string]string{"phone": "9876543210", "code": "111111"})
	wantStatus(t, resp, http.StatusOK)
	if got := decode(t, resp); got["verified"] != false || got["attempts_left"] != float64(4) {
		t.Fatalf("a wrong code answered %v", got)
	}
	if cookieNamed(resp, sessionCookie) != nil || a.me(a.browser) != nil {
		t.Fatal("a wrong code signed in")
	}

	resp = a.post(a.browser, "/api/auth/otp/verify", map[string]string{"phone": "9876543210", "code": " 123456 "})
	wantStatus(t, resp, http.StatusOK)
	var out struct {
		Verified bool `json:"verified"`
		User     User `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if !out.Verified || out.User.Phone != "+919876543210" || out.User.ID == "" || out.User.Name != "" {
		t.Fatalf("answer %+v", out)
	}
	if u := a.me(a.browser); u == nil || *u != out.User {
		t.Fatalf("me is %+v, want %+v", u, out.User)
	}

	// The same phone in another browser is the same user.
	if again := a.signInByPhone(a.newBrowser(), "+919876543210"); again.ID != out.User.ID {
		t.Fatalf("second sign-in is user %s, want %s", again.ID, out.User.ID)
	}
	if n := a.db.users(); n != 1 {
		t.Fatalf("%d users, want 1", n)
	}
}

func TestOTPVerifyOfAnExpiredCode(t *testing.T) {
	a := newTestApp(t)
	resp := a.post(a.browser, "/api/auth/otp/verify", map[string]string{"phone": "9876543210", "code": "000000"})
	wantStatus(t, resp, http.StatusOK)
	if got := decode(t, resp); got["verified"] != false || got["expired"] != true {
		t.Fatalf("answer %v", got)
	}
}

func TestOTPVerifyWhileSignedInWithGoogleAddsThePhone(t *testing.T) {
	a := newTestApp(t)
	a.signInWithGoogle(a.browser, "/")
	google := a.me(a.browser)
	byPhone := a.signInByPhone(a.browser, "9876543210")
	if byPhone.ID != google.ID || byPhone.Phone != "+919876543210" || byPhone.Email != "asha@example.com" {
		t.Fatalf("phone sign-in is %+v, want user %s with the phone added", byPhone, google.ID)
	}
	// A phone another user has signs in as that user instead.
	other := a.signInByPhone(a.newBrowser(), "9123456789")
	if u := a.signInByPhone(a.browser, "9123456789"); u.ID != other.ID {
		t.Fatalf("signed in as %s, want %s", u.ID, other.ID)
	}
}

func TestOTPRequestsMissingAFieldAreRefusedHere(t *testing.T) {
	a := newTestApp(t)
	resp := a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": " "})
	wantStatus(t, resp, http.StatusBadRequest)
	resp = a.post(a.browser, "/api/auth/otp/verify", map[string]string{"phone": "9876543210"})
	wantStatus(t, resp, http.StatusBadRequest)
	resp = a.post(a.browser, "/api/auth/otp/send", "not an object")
	wantStatus(t, resp, http.StatusBadRequest)
	if got := decode(t, resp); got["code"] != "bad_request" {
		t.Fatalf("answer %v", got)
	}
	if len(a.kit.auth) != 0 {
		t.Fatal("the kit was called")
	}
}

func TestOTPSendsAreLimitedPerVisitor(t *testing.T) {
	a := newTestApp(t)
	for range visitorSendsAnHour {
		resp := a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "9876543210"},
			"X-Forwarded-For", "10.0.0.1, 203.0.113.7")
		wantStatus(t, resp, http.StatusOK)
	}
	resp := a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "9876543210"},
		"X-Forwarded-For", "10.0.0.9, 203.0.113.7")
	wantStatus(t, resp, http.StatusTooManyRequests)
	if got := decode(t, resp); got["code"] != "too_many" || got["retry_after"] != float64(3600) ||
		!strings.Contains(got["error"].(string), "60 minutes") {
		t.Fatalf("answer %v", got)
	}
	// Another visitor is not held to it.
	resp = a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "9876543210"},
		"X-Forwarded-For", "203.0.113.8")
	wantStatus(t, resp, http.StatusOK)
	if len(a.kit.sends) != visitorSendsAnHour+1 {
		t.Fatalf("%d sends reached the kit", len(a.kit.sends))
	}
}

func TestAKeyTheKitRefusesIsTheAppsSetupAndNeverShown(t *testing.T) {
	a := newTestApp(t, func(c *Config) { c.Key = "rkp_shop_wrongwrongwrong" })
	resp := a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "9876543210"})
	wantStatus(t, resp, http.StatusBadGateway)
	got := decode(t, resp)
	if got["code"] != "bad_key" {
		t.Fatalf("answer %v", got)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "rkp_shop_wrong") || strings.Contains(a.logs.String(), "rkp_shop_wrong") {
		t.Fatalf("the key was shown: %s / %s", raw, a.logs.String())
	}
	if !strings.Contains(a.logs.String(), "refused the app's key") {
		t.Fatalf("nothing logged: %s", a.logs.String())
	}
}

func TestAKitThatDoesNotAnswer(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	a := newTestApp(t, func(c *Config) { c.URL = gone.URL })
	resp := a.post(a.browser, "/api/auth/otp/send", map[string]string{"phone": "9876543210"})
	wantStatus(t, resp, http.StatusBadGateway)
	if got := decode(t, resp); got["code"] != "kit_unavailable" {
		t.Fatalf("answer %v", got)
	}
	if strings.Contains(a.logs.String(), testKey) {
		t.Fatal("the key was logged")
	}

	// A kit answering what is not its JSON is the same.
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "<html>bad gateway</html>", http.StatusBadGateway)
	}))
	defer html.Close()
	b := newTestApp(t, func(c *Config) { c.URL = html.URL })
	resp = b.post(b.browser, "/api/auth/otp/verify", map[string]string{"phone": "9876543210", "code": "123456"})
	wantStatus(t, resp, http.StatusBadGateway)
	if got := decode(t, resp); got["code"] != "kit_unavailable" {
		t.Fatalf("answer %v", got)
	}
}

func TestPostsFromAnotherSiteAreRefused(t *testing.T) {
	a := newTestApp(t)
	for _, path := range []string{"/api/auth/otp/send", "/api/auth/otp/verify", "/api/auth/logout", "/api/uploads/ticket"} {
		resp := a.post(a.browser, path, map[string]string{"phone": "9876543210", "code": "123456"},
			"Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example")
		wantStatus(t, resp, http.StatusForbidden)
		if got := decode(t, resp); got["code"] != "cross_origin" {
			t.Fatalf("%s answered %v", path, got)
		}
	}
	if len(a.kit.auth) != 0 {
		t.Fatal("the kit was called")
	}
}

func TestOTPWithNoKitSaysSo(t *testing.T) {
	k := New(NewMemStore(), Config{Logger: quiet})
	rec := httptest.NewRecorder()
	k.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/otp/send", strings.NewReader(`{"phone":"9876543210"}`)))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"not_configured"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestInWords(t *testing.T) {
	for secs, want := range map[int]string{1: "a second", 25: "25 seconds", 60: "a minute", 119: "a minute", 600: "10 minutes", 3600: "60 minutes"} {
		if got := inWords(secs); got != want {
			t.Errorf("inWords(%d) = %q, want %q", secs, got, want)
		}
	}
}
