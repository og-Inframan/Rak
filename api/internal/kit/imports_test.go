package kit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestImportTicketsAreOneAppsAndExpire(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	ticket := ImportTicket(testSecret, "bakery", now.Add(ImportTicketLife))
	if !strings.HasPrefix(ticket, ImportTicketPrefix) {
		t.Fatalf("ticket %q", ticket)
	}
	if !ImportTicketValid(testSecret, "bakery", ticket, now) {
		t.Fatal("RAK's ticket for the bakery is refused")
	}
	for name, ok := range map[string]bool{
		"another app's":      ImportTicketValid(testSecret, "cafe", ticket, now),
		"after it expires":   ImportTicketValid(testSecret, "bakery", ticket, now.Add(ImportTicketLife+time.Second)),
		"another secret's":   ImportTicketValid([]byte(strings.Repeat("x", 40)), "bakery", ticket, now),
		"one good for a day": ImportTicketValid(testSecret, "bakery", ImportTicket(testSecret, "bakery", now.Add(24*time.Hour)), now),
		"a forged expiry":    ImportTicketValid(testSecret, "bakery", strings.Replace(ticket, "_", "9_", 1), now),
		"no ticket":          ImportTicketValid(testSecret, "bakery", "", now),
		"an app key for one": ImportTicketValid(testSecret, "bakery", AppKey(testSecret, "bakery"), now),
		"with no key secret": ImportTicketValid(nil, "bakery", ticket, now),
	} {
		if ok {
			t.Errorf("%s: taken", name)
		}
	}
}

func TestAnAppAsksTheKitAboutAnImportsTicket(t *testing.T) {
	now := time.Now()
	s := New(Config{KeySecret: testSecret, Now: func() time.Time { return now }},
		Deps{Apps: NewMemoryApps(App{Slug: "bakery"}, App{Slug: "cafe"})})
	h := s.Handler()
	ask := func(key, ticket string) int {
		req := httptest.NewRequest("POST", "/v1/imports/verify", strings.NewReader(`{"ticket":"`+ticket+`"}`))
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	ticket := ImportTicket(testSecret, "bakery", now.Add(time.Minute))
	if code := ask(AppKey(testSecret, "bakery"), ticket); code != http.StatusOK {
		t.Fatalf("the bakery's own ticket: %d", code)
	}
	if code := ask(AppKey(testSecret, "cafe"), ticket); code != http.StatusForbidden {
		t.Fatalf("the cafe asking about the bakery's ticket: %d", code)
	}
	if code := ask("", ticket); code != http.StatusUnauthorized {
		t.Fatalf("no key: %d", code)
	}
}
