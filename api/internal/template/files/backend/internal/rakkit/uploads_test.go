package rakkit

import (
	"net/http"
	"testing"
)

func TestAnUploadTicketNeedsAUser(t *testing.T) {
	a := newTestApp(t)
	resp := a.post(a.browser, "/api/uploads/ticket", nil)
	wantStatus(t, resp, http.StatusUnauthorized)
	if got := decode(t, resp); got["code"] != "signed_out" {
		t.Fatalf("answer %v", got)
	}
	if a.kit.tickets != 0 {
		t.Fatal("the kit was asked for a ticket")
	}
}

func TestAnUploadTicketIsTheKits(t *testing.T) {
	a := newTestApp(t)
	a.signInByPhone(a.browser, "9876543210")
	resp := a.post(a.browser, "/api/uploads/ticket", nil)
	wantStatus(t, resp, http.StatusOK)
	got := decode(t, resp)
	if got["ticket"] != "tkt_1" || got["upload_url"] != a.kit.srv.URL+"/v1/media?ticket=tkt_1" ||
		got["max_bytes"] != float64(10485760) || got["expires_at"] != "2026-11-25T10:10:00Z" {
		t.Fatalf("answer %v", got)
	}
	if a.kit.tickets != 1 || a.kit.bodies[0] != "{}" {
		t.Fatalf("the kit was asked %d times, with %q", a.kit.tickets, a.kit.bodies)
	}
	if last := a.kit.auth[len(a.kit.auth)-1]; last != "Bearer "+testKey {
		t.Fatalf("Authorization %q", last)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("a ticket may be cached")
	}
}

func TestCanUploadNarrowsWhoGetsATicket(t *testing.T) {
	staff := ""
	a := newTestApp(t, func(c *Config) {
		c.CanUpload = func(r *http.Request, u User) bool { return u.ID == staff }
	})
	staff = a.signInByPhone(a.newBrowser(), "9123456789").ID
	a.signInByPhone(a.browser, "9876543210")
	resp := a.post(a.browser, "/api/uploads/ticket", nil)
	wantStatus(t, resp, http.StatusForbidden)
	if got := decode(t, resp); got["code"] != "forbidden" {
		t.Fatalf("answer %v", got)
	}
	if a.kit.tickets != 0 {
		t.Fatal("the kit was asked for a ticket")
	}
}

func TestTicketHandlerServesWhatTheAppPutsItBehind(t *testing.T) {
	a := newTestApp(t)
	// The app's own route, behind its admin PIN.
	pinned := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Admin-PIN") != "4321" {
				writeError(w, http.StatusUnauthorized, "bad_pin", "Wrong PIN.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	mux := a.srv.Config.Handler.(*http.ServeMux)
	mux.Handle("POST /api/admin/uploads/ticket", pinned(TicketHandler()))

	wantStatus(t, a.post(a.browser, "/api/admin/uploads/ticket", nil), http.StatusUnauthorized)
	resp := a.post(a.browser, "/api/admin/uploads/ticket", nil, "X-Admin-PIN", "4321")
	wantStatus(t, resp, http.StatusOK)
	if got := decode(t, resp); got["ticket"] != "tkt_1" {
		t.Fatalf("answer %v", got)
	}
	resp = a.post(a.browser, "/api/admin/uploads/ticket", nil, "X-Admin-PIN", "4321", "Sec-Fetch-Site", "cross-site")
	wantStatus(t, resp, http.StatusForbidden)
}

func TestAKitTicketWithNoUploadURLIsRefused(t *testing.T) {
	a := newTestApp(t)
	a.signInByPhone(a.browser, "9876543210")
	a.kit.ticketWithoutURL = true
	resp := a.post(a.browser, "/api/uploads/ticket", nil)
	wantStatus(t, resp, http.StatusBadGateway)
	if got := decode(t, resp); got["code"] != "kit_unavailable" {
		t.Fatalf("answer %v", got)
	}
}
