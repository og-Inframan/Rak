package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// appsFrontend is a built frontend of a project of two apps, the main app
// and partner, each with its own icons and manifest (RAK's .rak/icons.sh),
// the main app's at the site's own paths too.
func appsFrontend(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	page := `<!doctype html><html><head><title>Apni Dukaan · Sidhpura</title>` +
		`<meta name="theme-color" content="#136c3a" /><link rel="manifest" href="/manifest.webmanifest" /></head>` +
		`<body><div id="root"></div></body></html>`
	write("index.html", page)
	for app, m := range map[string]string{
		"main":    `{"name": "Apni Dukaan", "short_name": "Apni Dukaan", "theme_color": "#136c3a"}`,
		"partner": `{"name": "Apni Dukaan Partner & Rider", "short_name": "Partner", "theme_color": "#1f2a44"}`,
	} {
		write("icons/"+app+"/manifest.webmanifest", m)
		write("icons/"+app+"/logo.svg", `<svg id="`+app+`"></svg>`)
		write("icons/"+app+"/apple-touch-icon.png", "png of "+app)
		write("icons/"+app+"/icon-512.png", "512 of "+app)
	}
	write("manifest.webmanifest", `{"name": "Apni Dukaan", "short_name": "Apni Dukaan", "theme_color": "#136c3a"}`)
	write("favicon.svg", `<svg id="main"></svg>`)
	write("apple-touch-icon.png", "png of main")
	// Not an app's: a folder of icons/ with no manifest, and a name no app has.
	write("icons/brand/logo.svg", "<svg id=brand></svg>")
	write("icons/Bad-Name/manifest.webmanifest", `{"name": "x"}`)
	return dir
}

// Each app's address answers with that app's own manifest, favicon and
// iPhone icon at the site's own paths, and its page with its own title and
// theme-color; the main app's address, an owner's own domain and an
// address of no app answer with the site's own files, as before.
func TestEachAppsAddressServesItsOwnIcons(t *testing.T) {
	app := newTest(t, newFake(), Options{FrontendDir: appsFrontend(t)})
	partner := "http://partner-apni-dukaan.prod-1a2b3c4d.inframan.live"
	main := "http://web-apni-dukaan.prod-1a2b3c4d.inframan.live"
	for path, want := range map[string]string{
		"/manifest.webmanifest":       `"short_name": "Partner"`,
		"/favicon.svg":                `<svg id="partner">`,
		"/apple-touch-icon.png":       "png of partner",
		"/icons/partner/icon-512.png": "512 of partner",
		// The other apps' own files stay where they are.
		"/icons/main/logo.svg": `<svg id="main">`,
	} {
		a := do(t, app, "GET", partner+path, nil)
		want200(t, a)
		if !strings.Contains(string(a.body), want) {
			t.Errorf("the partner app's %s is %q, not its own", path, a.body)
		}
		if strings.HasPrefix(path, "/icons/") {
			continue
		}
		if a.Header.Get("Cache-Control") != cachePage {
			t.Errorf("%s is kept, though it is each address's own: %v", path, a.Header)
		}
	}
	for _, path := range []string{"/", "/orders/12", "/index.html"} {
		a := do(t, app, "GET", partner+path, nil)
		want200(t, a)
		page := string(a.body)
		if !strings.Contains(page, "<title>Apni Dukaan Partner &amp; Rider</title>") ||
			!strings.Contains(page, `<meta name="theme-color" content="#1f2a44" />`) ||
			!strings.Contains(page, `<meta name="apple-mobile-web-app-title" content="Partner" />`+"\n  </head>") ||
			strings.Contains(page, "#136c3a") {
			t.Errorf("the partner app's page %s: %s", path, page)
		}
	}
	// The address's port and case are passed over.
	if body := string(do(t, app, "GET", "http://PARTNER-apni-dukaan.example:8080/manifest.webmanifest", nil).body); !strings.Contains(body, "Partner") {
		t.Errorf("an address with a port: %s", body)
	}

	// The main app's address: its own icons, and its page as the site has it
	// but for its colour, which is its manifest's.
	if body := string(do(t, app, "GET", main+"/favicon.svg", nil).body); body != `<svg id="main"></svg>` {
		t.Errorf("the main app's favicon: %s", body)
	}
	if page := string(do(t, app, "GET", main+"/", nil).body); !strings.Contains(page, "<title>Apni Dukaan · Sidhpura</title>") ||
		!strings.Contains(page, `content="#136c3a"`) || strings.Contains(page, "apple-mobile-web-app-title") {
		t.Errorf("the main app's page: %s", page)
	}
	// Any other address is the site's own: an owner's domain, a folder of
	// icons/ with no manifest, a name no app has.
	for _, host := range []string{"http://shop.example.com", "http://brand-x.example.live", "http://bad-name.example.live", "http://localhost"} {
		if body := string(do(t, app, "GET", host+"/manifest.webmanifest", nil).body); !strings.Contains(body, `"short_name": "Apni Dukaan"`) {
			t.Errorf("%s's manifest: %s", host, body)
		}
		if page := string(do(t, app, "GET", host+"/", nil).body); !strings.Contains(page, "Sidhpura") {
			t.Errorf("%s's page: %s", host, page)
		}
	}
	// A hidden file of an app is no more served than the site's.
	want(t, do(t, app, "GET", partner+"/assets/gone.js", nil), 404)
}

// A site of no apps' icons (an app made before, or one app alone) is served
// as it always was, whatever the address.
func TestASiteWithNoAppIconsIsServedAsBefore(t *testing.T) {
	app := newTest(t, newFake(), Options{FrontendDir: frontend(t)})
	for _, host := range []string{"http://partner-apni-dukaan.example.live", "http://web-apni-dukaan.example.live"} {
		if body := string(do(t, app, "GET", host+"/", nil).body); body != "<!doctype html><title>Apni Dukaan</title>" {
			t.Errorf("%s's page: %s", host, body)
		}
		if body := string(do(t, app, "GET", host+"/favicon.svg", nil).body); body != "<svg></svg>" {
			t.Errorf("%s's favicon: %s", host, body)
		}
	}
}

// The page's head is each app's own: tags it lacks are added, and a name
// written in the page's own characters is escaped.
func TestAppHead(t *testing.T) {
	bare := []byte("<html><head><title>Shop</title></head><body></body></html>")
	got := string(appHead(bare, false, appManifest{Name: `A "$1" <b>`, ShortName: "B&C", Theme: "#abcdef"}))
	for _, want := range []string{
		`<title>A &#34;$1&#34; &lt;b&gt;</title>`,
		`<meta name="theme-color" content="#abcdef" />`,
		`<meta name="apple-mobile-web-app-title" content="B&amp;C" />`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("appHead lacks %s: %s", want, got)
		}
	}
	// A colour that is none is not written; the main app's title is its page's.
	got = string(appHead(bare, true, appManifest{Name: "X", Theme: "red; x"}))
	if got != string(bare) {
		t.Errorf("the main app's head with no colour: %s", got)
	}
}

func want200(t *testing.T, a answer) {
	t.Helper()
	want(t, a, 200)
}
