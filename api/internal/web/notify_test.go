package web

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/notify"
	"github.com/og-inframan/rak/api/internal/push"
)

var notifySecret = []byte("a session secret of thirty-two bytes!")

func notifyOn(t *testing.T) NotifyConfig {
	keys, err := push.GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	return NotifyConfig{Push: &push.Sender{Keys: keys}, Email: true, Secret: notifySecret, PublicURL: "https://rak.example"}
}

func browserKeys(t *testing.T) (string, string) {
	ua, _ := ecdh.P256().GenerateKey(nil)
	return base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef"))
}

func TestNotificationsOffOfferNothing(t *testing.T) {
	r := newRig(t, options{})
	c := r.customer("rosie@example.com")
	var key map[string]any
	if status := c.do("GET", "/api/push/key", nil, &key); status != 200 || key["available"] != false || key["public_key"] != nil {
		t.Fatalf("%d %v", status, key)
	}
	var v notificationsView
	if status := c.do("GET", "/api/notifications", nil, &v); status != 200 || v.Push.Available || v.Email.Available {
		t.Fatalf("%d %+v", status, v)
	}
	p256dh, auth := browserKeys(t)
	if status, code := c.refused("POST", "/api/push/subscriptions", map[string]any{
		"endpoint": "https://fcm.googleapis.com/fcm/send/x", "keys": map[string]string{"p256dh": p256dh, "auth": auth}}); status != 503 || code != "push_off" {
		t.Fatalf("%d %s", status, code)
	}
	if status, code := c.refused("PUT", "/api/notifications/email", map[string]bool{"on": false}); status != 503 || code != "email_off" {
		t.Fatalf("%d %s", status, code)
	}
	pr := c.project("Rosie's Bakery")
	if status := c.do("POST", "/api/projects/"+pr.ID+"/presence", map[string]bool{"visible": true}, nil); status != 204 {
		t.Fatalf("presence %d", status)
	}
}

func TestASubscriptionIsSavedAndDeletedByItsCustomer(t *testing.T) {
	cfg := notifyOn(t)
	r := newRig(t, options{notify: cfg})
	c := r.customer("rosie@example.com")
	var key map[string]any
	if c.do("GET", "/api/push/key", nil, &key); key["public_key"] != cfg.Push.Keys.PublicKey() {
		t.Fatalf("the key %v", key)
	}
	p256dh, auth := browserKeys(t)
	sub := map[string]any{"endpoint": "https://fcm.googleapis.com/fcm/send/abc", "keys": map[string]string{"p256dh": p256dh, "auth": auth}}

	// Signed out, and without X-RAK, refused.
	anon := &customer{rig: r, client: r.srv.Client()}
	if status, _ := anon.refused("POST", "/api/push/subscriptions", sub); status != 401 {
		t.Fatalf("signed out: %d", status)
	}
	if resp := c.request("POST", "/api/push/subscriptions", sub, false); resp.StatusCode != 403 {
		t.Fatalf("no X-RAK: %d", resp.StatusCode)
	}
	if status := c.do("POST", "/api/push/subscriptions", sub, nil); status != 201 {
		t.Fatalf("saved %d", status)
	}
	var v notificationsView
	if c.do("GET", "/api/notifications", nil, &v); !v.Push.Available || v.Push.Devices != 1 || !v.Email.Available || !v.Email.On || v.Email.Address != "rosie@example.com" {
		t.Fatalf("%+v", v)
	}
	for _, bad := range []map[string]any{
		{"endpoint": "https://evil.example/push", "keys": map[string]string{"p256dh": p256dh, "auth": auth}},
		{"endpoint": "https://fcm.googleapis.com/fcm/send/x", "keys": map[string]string{"p256dh": "short", "auth": auth}},
	} {
		if status, code := c.refused("POST", "/api/push/subscriptions", bad); status != 400 || code != "invalid_subscription" {
			t.Fatalf("%v: %d %s", bad, status, code)
		}
	}
	// Ravi cannot delete Rosie's.
	ravi := r.customer("ravi@example.com")
	var out map[string]bool
	if ravi.do("DELETE", "/api/push/subscriptions", map[string]string{"endpoint": "https://fcm.googleapis.com/fcm/send/abc"}, &out); out["deleted"] {
		t.Fatal("deleted another's")
	}
	if c.do("DELETE", "/api/push/subscriptions", map[string]string{"endpoint": "https://fcm.googleapis.com/fcm/send/abc"}, &out); !out["deleted"] {
		t.Fatal("not deleted")
	}
	if subs, _ := r.pg.PushSubscriptionsOf(context.Background(), c.user.ID); len(subs) != 0 {
		t.Fatalf("%+v", subs)
	}
}

func TestEmailsTurnedOffOnTheAccountOrByTheirLink(t *testing.T) {
	r := newRig(t, options{notify: notifyOn(t)})
	c := r.customer("rosie@example.com")
	var v notificationsView
	if status := c.do("PUT", "/api/notifications/email", map[string]bool{"on": false}, &v); status != 200 || v.Email.On {
		t.Fatalf("%d %+v", status, v)
	}
	if status := c.do("PUT", "/api/notifications/email", map[string]bool{"on": true}, &v); status != 200 || !v.Email.On {
		t.Fatalf("%d %+v", status, v)
	}

	link, _ := url.Parse(notify.UnsubscribeURL("https://rak.example", notifySecret, c.user.ID))
	path := link.Path + "?" + link.RawQuery
	// The page changes nothing: a mail scanner may open it.
	page := r.plainRequest("GET", path, "")
	body, _ := io.ReadAll(page.Body)
	if page.StatusCode != 200 || !strings.Contains(string(body), "<form method=\"post\"") || !strings.Contains(page.Header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("%d %s", page.StatusCode, body)
	}
	if on, _ := r.pg.EmailNotices(context.Background(), c.user.ID); !on {
		t.Fatal("opening the page turned them off")
	}
	// A mail client's one-click POST: no session, no X-RAK.
	done := r.plainRequest("POST", path, "List-Unsubscribe=One-Click")
	if done.StatusCode != 200 {
		t.Fatalf("one-click %d", done.StatusCode)
	}
	if on, _ := r.pg.EmailNotices(context.Background(), c.user.ID); on {
		t.Fatal("still on")
	}
	for _, bad := range []string{notify.UnsubscribePath, notify.UnsubscribePath + "?t=nope", notify.UnsubscribePath + "?t=" + notify.UnsubscribeToken([]byte("another secret"), c.user.ID)} {
		if resp := r.plainRequest("POST", bad, ""); resp.StatusCode != 400 {
			t.Fatalf("%s: %d", bad, resp.StatusCode)
		}
	}
}

func TestPresenceIsTheCustomersOwnProject(t *testing.T) {
	r := newRig(t, options{notify: notifyOn(t)})
	c := r.customer("rosie@example.com")
	pr := c.project("Rosie's Bakery")
	if status := c.do("POST", "/api/projects/"+pr.ID+"/presence", map[string]bool{"visible": true}, nil); status != 204 {
		t.Fatalf("%d", status)
	}
	p, _ := r.pg.PresenceOf(context.Background(), c.user.ID, pr.ID)
	if p.VisibleAt == nil {
		t.Fatal("not noted")
	}
	ravi := r.customer("ravi@example.com")
	if status, _ := ravi.refused("POST", "/api/projects/"+pr.ID+"/presence", map[string]bool{"visible": true}); status != 404 {
		t.Fatalf("another's project: %d", status)
	}
}

// plainRequest is a request with no session and no X-RAK.
func (r *rig) plainRequest(method, path, body string) *http.Response {
	r.t.Helper()
	req, _ := http.NewRequest(method, r.srv.URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { resp.Body.Close() })
	return resp
}
