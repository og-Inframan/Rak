package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/og-inframan/rak/engine/api"
	"github.com/og-inframan/rak/engine/kit"
)

// localApp has a staff role and a collection only the signed in may write.
const localApp = `app: dukaan
timezone: Asia/Kolkata
roles:
  owner:
    from: staff
  member:
    from: signed_in
collections:
  partner_accounts:
    fields:
      name: { type: text, required: true }
    access:
      create: member
      list: owner
`

// TestALocalEngineSignsTheTestPeopleIn: with ENGINE_LOCAL_SIGNIN=1 the
// engine listens on loopback, signs each test person in with a session of
// RAK Kit's, and the owner is its staff.
func TestALocalEngineSignsTheTestPeopleIn(t *testing.T) {
	base, _ := serveFile(t, write(t, localApp), map[string]string{"ENGINE_LOCAL_SIGNIN": "1"})
	waitFor(t, 10e9, func() bool { return health(t, base)["database"] == "ready" })

	signIn := func(persona string) map[string]any {
		t.Helper()
		var got map[string]any
		code, err := getJSON(base+"/api/_local/signin?persona="+persona, nil, &got)
		if err != nil || code != 200 {
			t.Fatalf("signing %s in: %d %v %v", persona, code, err, got)
		}
		return got
	}
	me := func(cookie string) map[string]any {
		t.Helper()
		var got map[string]any
		if code, err := getJSON(base+"/api/me", map[string]string{"Cookie": cookie}, &got); err != nil || code != 200 {
			t.Fatalf("/api/me: %d %v", code, err)
		}
		return got
	}
	customer := signIn("customer")
	if customer["cookie"] != kit.SessionCookie+"="+customer["token"].(string) || customer["staff"] != false {
		t.Fatalf("the customer's sign-in: %v", customer)
	}
	m := me(customer["cookie"].(string))
	if m["signed_in"] != true || hasRole(m, "owner") || m["user"].(map[string]any)["phone"] != "+919000000001" {
		t.Fatalf("the customer is %v", m)
	}
	owner := signIn("owner")
	if m := me(owner["cookie"].(string)); m["signed_in"] != true || !hasRole(m, "owner") {
		t.Fatalf("the owner is %v", m)
	}

	// A person signed in may write; the owner reads what they wrote.
	req, _ := http.NewRequest("POST", base+"/api/c/partner_accounts", strings.NewReader(`{"name": "Ravi"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", signIn("delivery")["cookie"].(string))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("the delivery partner's write: %v %v", err, resp)
	}
	resp.Body.Close()
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if code, err := getJSON(base+"/api/c/partner_accounts", map[string]string{"Cookie": owner["cookie"].(string)}, &page); err != nil || code != 200 || len(page.Items) != 1 {
		t.Fatalf("the owner's list: %d %v %v", code, err, page)
	}

	// A browser is signed in and sent on.
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = noFollow.Get(base + "/api/_local/signin?persona=owner&next=/admin")
	if err != nil || resp.StatusCode != 303 || resp.Header.Get("Location") != "/admin" || !strings.Contains(resp.Header.Get("Set-Cookie"), kit.SessionCookie+"=") {
		t.Fatalf("a browser's sign-in: %v %v", err, resp)
	}
	resp.Body.Close()
	if code, _, body := get(t, base+"/api/_local/signin?persona=owner&next=//evil.example"); code != 400 {
		t.Fatalf("next elsewhere: %d %s", code, body)
	}
	if code, _, body := get(t, base+"/api/_local/signin?persona=king"); code != 400 || !strings.Contains(body, "customer, customer2, delivery, shopkeeper, owner") {
		t.Fatalf("an unknown persona: %d %s", code, body)
	}

	// Through a proxy it is not there.
	var refused map[string]any
	if code, _ := getJSON(base+"/api/_local/signin?persona=owner", map[string]string{"X-Forwarded-For": "203.0.113.9"}, &refused); code != 404 {
		t.Fatalf("a sign-in through a proxy: %d %v", code, refused)
	}
}

// TestTheTestSignInIsNeverServedBeyondLoopback: a test sign-in is refused
// where anything but this machine could reach it, or the app is a released
// one; and without its flag the route is not there.
func TestTheTestSignInIsNeverServedBeyondLoopback(t *testing.T) {
	app := write(t, localApp)
	for _, c := range []struct {
		vars map[string]string
		want string
	}{
		{map[string]string{"ENGINE_LOCAL_SIGNIN": "1", "ENGINE_HOST": "0.0.0.0"}, `ENGINE_HOST is "0.0.0.0"`},
		{map[string]string{"ENGINE_LOCAL_SIGNIN": "1", "ENGINE_HOST": "10.4.0.7"}, "served on loopback alone"},
		{map[string]string{"ENGINE_TEST_AUTH": "1", "ENGINE_HOST": "::"}, "ENGINE_TEST_AUTH=1"},
		{map[string]string{"ENGINE_LOCAL_SIGNIN": "1", "RAK_KIT_KEY": "k", "RAK_KIT_URL": "https://kit.example"}, "RAK_KIT_KEY is set"},
	} {
		if _, err := readSettings(app, env(c.vars)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v", c.vars, err)
		}
	}
	for _, host := range []string{"", "127.0.0.1", "::1", "localhost"} {
		s, err := readSettings(app, env(map[string]string{"ENGINE_LOCAL_SIGNIN": "1", "ENGINE_HOST": host}))
		if err != nil || !api.LoopbackHost(s.host) {
			t.Errorf("ENGINE_HOST %q: %v %q", host, err, s.host)
		}
	}
	if s, _ := readSettings(app, env(map[string]string{})); s.host != "" || s.localSignIn {
		t.Errorf("an engine with no test sign-in: %+v", s)
	}

	// The released app's engine has no such route.
	base, _ := serveFile(t, app, map[string]string{})
	code, _, body := get(t, base+"/api/_local/signin?persona=owner")
	var e map[string]any
	_ = json.Unmarshal([]byte(body), &e)
	if code != 404 || e["code"] != "not_found" {
		t.Fatalf("a released app's /api/_local/signin: %d %s", code, body)
	}
}

// hasRole says /api/me's answer m has role.
func hasRole(m map[string]any, role string) bool {
	roles, _ := m["roles"].([]any)
	for _, r := range roles {
		if r == role {
			return true
		}
	}
	return false
}
