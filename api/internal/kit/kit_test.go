package kit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFeaturesNotWiredAreUnavailable(t *testing.T) {
	// A kit with no stores at all: nothing panics, and each feature says it
	// is not set up.
	h := New(Config{KeySecret: testSecret}, Deps{}).Handler()
	for _, tc := range []struct{ method, path string }{
		{"GET", "/v1/auth/google/start?key=x"},
		{"GET", "/v1/auth/google/callback?state=x"},
		{"POST", "/v1/auth/google/exchange"},
		{"POST", "/v1/otp/send"},
		{"POST", "/v1/otp/verify"},
		{"POST", "/v1/media/tickets"},
		{"POST", "/v1/media?ticket=x"},
		{"OPTIONS", "/v1/media?ticket=x"},
		{"GET", "/media/bakery/a.jpg"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}")))
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != http.StatusServiceUnavailable || body["code"] != "unavailable" || !strings.Contains(body["error"], "not set up") {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s %s: headers %v", tc.method, tc.path, rec.Header())
		}
	}
	// A browser is shown a page.
	req := httptest.NewRequest("GET", "/v1/auth/google/start?key=x", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(rec.Body.String(), "Sign-in with Google is not set up") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	// A store without Google is no sign-in either.
	h = New(Config{KeySecret: testSecret}, Deps{Auth: &MemoryAuthStore{}}).Handler()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/auth/google/exchange", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("Google not configured: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("healthz %d %q", rec.Code, rec.Body.String())
	}
}

func TestAPageEscapesWhatItSays(t *testing.T) {
	rec := httptest.NewRecorder()
	writePage(rec, http.StatusBadRequest, page{Code: "bad_state", Title: "<b>t</b>", Words: `"><script>alert(1)</script>`, Back: "https://bakery.example"})
	body := rec.Body.String()
	if strings.Contains(body, "<script>") || strings.Contains(body, "<b>t</b>") {
		t.Fatalf("not escaped: %s", body)
	}
	if !strings.Contains(body, `<a href="https://bakery.example">Back to https://bakery.example</a>`) ||
		!strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'none'") || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%v %s", rec.Header(), body)
	}
}

type sweptStore struct {
	MemoryAuthStore
	before time.Time
	err    error
}

func (s *sweptStore) Sweep(_ context.Context, before time.Time) error {
	s.before = before
	return s.err
}

func TestSweepAsksEveryStoreThatExpires(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	st := &sweptStore{}
	s := New(Config{KeySecret: testSecret, Now: func() time.Time { return now }}, Deps{Auth: st})
	if err := s.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !st.before.Equal(now.Add(-sweepAfter)) {
		t.Fatalf("swept before %v", st.before)
	}
	st.err = errors.New("the database is gone")
	if err := s.Sweep(context.Background()); err == nil {
		t.Fatal("a store that could not sweep is not said")
	}
	// A kit with no stores sweeps nothing, and says nothing.
	if err := New(Config{}, Deps{}).Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
}
