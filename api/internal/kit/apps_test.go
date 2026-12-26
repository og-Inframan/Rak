package kit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

var testSecret = []byte(strings.Repeat("s", 40))

func TestAppKeysRoundTrip(t *testing.T) {
	// Many slugs, so some keys' macs hold "_" or "-" of their own.
	underscores := 0
	for i := 0; i < 300; i++ {
		slug := fmt.Sprintf("app-%d", i)
		key := AppKey(testSecret, slug)
		if !strings.HasPrefix(key, "rkp_"+slug+"_") || len(key) != len("rkp_"+slug+"_")+macLen {
			t.Fatalf("the key of %q is %q", slug, key)
		}
		if strings.Contains(key[len(key)-macLen:], "_") {
			underscores++
		}
		got, ok := SlugOfKey(testSecret, key)
		if !ok || got != slug {
			t.Fatalf("SlugOfKey(%q) = %q, %v", key, got, ok)
		}
	}
	if underscores == 0 {
		t.Fatal("no key's mac held an underscore: the test does not cover it")
	}
}

func TestKeysRAKDidNotMake(t *testing.T) {
	key := AppKey(testSecret, "bakery")
	mac := key[len(key)-macLen:]
	flipped := []byte(key)
	if flipped[len(flipped)-1] == 'A' {
		flipped[len(flipped)-1] = 'B'
	} else {
		flipped[len(flipped)-1] = 'A'
	}
	for name, k := range map[string]string{
		"empty":                  "",
		"no prefix":              strings.TrimPrefix(key, "rkp_"),
		"another prefix":         "rks_" + strings.TrimPrefix(key, "rkp_"),
		"a forged mac":           string(flipped),
		"another slug, same mac": "rkp_cafe_" + mac,
		"another secret's":       AppKey([]byte(strings.Repeat("x", 40)), "bakery"),
		"no slug":                "rkp__" + mac,
		"short":                  "rkp_bakery_abc",
		"no separator":           "rkp_bakery" + mac,
		"very long":              "rkp_" + strings.Repeat("a", 300) + "_" + mac,
	} {
		if slug, ok := SlugOfKey(testSecret, k); ok {
			t.Errorf("%s: %q read as %q's", name, k, slug)
		}
	}
	// Another slug's key names that slug, not this one.
	if slug, ok := SlugOfKey(testSecret, AppKey(testSecret, "cafe")); !ok || slug != "cafe" {
		t.Fatalf("another slug's key: %q %v", slug, ok)
	}
}

func TestAnAppAllowsOnlyItsOwnOrigins(t *testing.T) {
	a := App{Slug: "bakery", Origins: []string{"https://bakery.example", "https://www.bakery.example"}}
	for u, want := range map[string]bool{
		"https://bakery.example":                       true,
		"https://bakery.example/":                      true,
		"https://BAKERY.example/api/auth/callback?x=1": true,
		"https://www.bakery.example/cb":                true,
		"http://bakery.example/cb":                     false, // http
		"https://evil.example/cb":                      false, // another host
		"https://bakery.example.evil.example/cb":       false,
		"https://evilbakery.example/cb":                false,
		"https://bakery.example:8443/cb":               false, // another port is another origin
		"https://user@bakery.example/cb":               false, // userinfo
		"https://user:pw@bakery.example/cb":            false,
		"https://evil.example@bakery.example/cb":       false,
		`https://evil.example\@bakery.example/cb`:      false,
		`https://bakery.example\@evil.example/`:        false,
		"https://bakery.example /cb":                   false,
		"//bakery.example/cb":                          false,
		"/cb":                                          false,
		"https:bakery.example":                         false,
		"javascript:alert(1)//https://bakery.example":  false,
		"":         false,
		"https://": false,
		"https://bakery.example\r\nLocation: evil":      false,
		"ftp://bakery.example/":                         false,
		"HTTPS://bakery.example/cb":                     true,
		"https://bakery.example/../../evil.example/x":   true, // the same origin, whatever the path
		"https://bakery.example#https://evil.example/x": true,
	} {
		if got := a.Allows(u); got != want {
			t.Errorf("Allows(%q) = %v, want %v", u, got, want)
		}
	}
	if (App{Slug: "not-live"}).Allows("https://bakery.example/") {
		t.Fatal("an app with no origins allows one")
	}
}

func TestTheMemoryAppDirectory(t *testing.T) {
	apps := NewMemoryApps(App{Slug: "bakery", Origins: []string{"https://bakery.example"}})
	a, err := apps.App(context.Background(), "bakery")
	if err != nil || !a.Allows("https://bakery.example/x") {
		t.Fatalf("%+v %v", a, err)
	}
	a.Origins[0] = "https://evil.example"
	if b, _ := apps.App(context.Background(), "bakery"); b.Origins[0] != "https://bakery.example" {
		t.Fatal("a caller changed the directory's app")
	}
	if _, err := apps.App(context.Background(), "nobody"); !errors.Is(err, ErrUnknownApp) {
		t.Fatalf("no such app: %v", err)
	}
	apps.Set(App{Slug: "nobody"})
	if a, err := apps.App(context.Background(), "nobody"); err != nil || len(a.Origins) != 0 {
		t.Fatalf("%+v %v", a, err)
	}
}

// An app's origins are its live address's and each of its project's apps'
// (the apps table's url), each once, in their order; an app with no address
// yet adds none, and a list that does not read leaves the live address's.
func TestAnAppsOriginsAreEveryAppsAddress(t *testing.T) {
	apps := `[{"name":"partner","title":"Partner app","for":"Shops.","url":"https://Partner-shop.prod.example/x"},` +
		`{"name":"rider","title":"Riders","for":"Riders.","url":""},` +
		`{"name":"admin","title":"Owner","for":"The owner.","url":"https://admin-shop.prod.example"},` +
		`{"name":"again","title":"Again","for":"Again.","url":"https://web-shop.prod.example/"}]`
	got := originsOf("https://web-shop.prod.example", []byte(apps))
	want := []string{"https://web-shop.prod.example", "https://partner-shop.prod.example", "https://admin-shop.prod.example"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("origins %v, want %v", got, want)
	}
	for name, c := range map[string]struct {
		live, apps string
		want       []string
	}{
		"one app":            {"https://web-shop.prod.example", "[]", []string{"https://web-shop.prod.example"}},
		"not live":           {"", "[]", nil},
		"apps not read":      {"https://web-shop.prod.example", "{", []string{"https://web-shop.prod.example"}},
		"an app before main": {"", `[{"name":"partner","url":"https://partner-shop.prod.example"}]`, []string{"https://partner-shop.prod.example"}},
		"no list":            {"https://web-shop.prod.example", "", []string{"https://web-shop.prod.example"}},
	} {
		if got := originsOf(c.live, []byte(c.apps)); strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	a := App{Slug: "shop", Origins: got}
	if !a.Allows("https://admin-shop.prod.example/api/auth/google/callback") || a.Allows("https://rider-shop.prod.example/") {
		t.Fatal("the apps' addresses are not what the app allows")
	}
}

func TestAnAppMadeOutsideRAK(t *testing.T) {
	const at = "https://party.example"
	dir := OutsideApps{
		Next:    NewMemoryApps(App{Slug: "tea", Origins: []string{"https://tea.example"}, Owner: "u1"}),
		Origins: map[string]string{"party": at, "tea": "https://elsewhere.example"},
	}
	app, err := dir.App(context.Background(), "party")
	if err != nil || !app.Allows(at+"/api/auth/google/callback") || app.Allows("https://tea.example/") {
		t.Fatalf("%+v %v", app, err)
	}
	if app.Plan.PhoneCodes || app.Owner != "" {
		t.Fatalf("an app with no owner to charge is given codes: %+v", app)
	}
	// A project of RAK's is never answered for.
	if app, err := dir.App(context.Background(), "tea"); err != nil || app.Owner != "u1" || app.Allows("https://elsewhere.example/") {
		t.Fatalf("%+v %v", app, err)
	}
	if _, err := dir.App(context.Background(), "nobody"); !errors.Is(err, ErrUnknownApp) {
		t.Fatalf("%v", err)
	}
	// A database that cannot be read is not an app that is not there.
	down := errors.New("down")
	dir.Next = failingApps{down}
	if _, err := dir.App(context.Background(), "party"); !errors.Is(err, down) {
		t.Fatalf("%v", err)
	}
}

type failingApps struct{ err error }

func (f failingApps) App(context.Context, string) (App, error) { return App{}, f.err }
