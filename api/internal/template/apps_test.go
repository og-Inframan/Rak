package template

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// webNames is the app's web service's auto_domain_names as the file reads,
// and whether it has the key.
func webNames(t *testing.T, file []byte, app string, two bool) ([]string, bool) {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(file, &doc); err != nil {
		t.Fatalf("the file does not read: %v\n%s", err, file)
	}
	path := []string{"services", "web"}
	if two {
		path = append([]string{"applications", app}, path...)
	}
	web, _ := dig(doc, path...).(map[string]any)
	raw, ok := web[AppNamesKey]
	if !ok {
		return nil, false
	}
	list, _ := raw.([]any)
	var out []string
	for _, n := range list {
		s, _ := n.(string)
		out = append(out, s)
	}
	return out, true
}

// The template's web service is given its apps' addresses after its
// auto_domain, on one line; asked again, the file is unchanged; given other
// names, the line is written over; given none, it is taken out, and the file
// is the template's again, byte for byte.
func TestApplyAppNamesToTheTemplate(t *testing.T) {
	file := rendered(t)["inframan.yaml"]
	out, changed, err := ApplyAppNames(file, slug, []string{"partner", "admin"})
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	want := strings.Replace(string(file), "        auto_domain: true\n",
		"        auto_domain: true\n        auto_domain_names: [partner, admin]   "+appNamesComment+"\n", 1)
	if string(out) != want {
		t.Fatalf("got:\n%s", out)
	}
	if got, _ := webNames(t, out, slug, true); strings.Join(got, ",") != "partner,admin" {
		t.Fatalf("the names read %v", got)
	}
	again, changed, err := ApplyAppNames(out, slug, []string{"partner", "admin"})
	if err != nil || changed || string(again) != string(out) {
		t.Fatalf("again: %v %v", changed, err)
	}
	three, changed, err := ApplyAppNames(out, slug, []string{"partner", "admin", "rider"})
	if err != nil || !changed || string(three) != strings.Replace(want, "[partner, admin]", "[partner, admin, rider]", 1) {
		t.Fatalf("three: %v %v\n%s", changed, err, three)
	}
	none, changed, err := ApplyAppNames(three, slug, nil)
	if err != nil || !changed || string(none) != string(file) {
		t.Fatalf("none: %v %v\n%s", changed, err, none)
	}
	if same, changed, err := ApplyAppNames(file, slug, nil); err != nil || changed || string(same) != string(file) {
		t.Fatalf("none of none: %v %v", changed, err)
	}
	// A builder's shape and instructions are rewritten around them.
	if _, _, err := ApplyShape(out, slug, FullShape); err != nil {
		t.Fatalf("ApplyShape of a file with apps: %v", err)
	}
	if _, _, err := ApplyInstructions(out, slug); err != nil {
		t.Fatalf("ApplyInstructions of a file with apps: %v", err)
	}
}

// Every form a file has: one application; names written as a block, or in
// brackets with a comment of the file's own; as nothing; a web service with
// no auto_domain; CRLF line breaks; a last line with no break.
func TestApplyAppNamesInEveryForm(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		names          []string
		two            bool
	}{
		{name: "one application", names: []string{"partner"},
			in:   "version: v1\napplication: shop\nservices:\n  web:\n    type: web\n    auto_domain: true\n    port: 8080\n",
			want: "version: v1\napplication: shop\nservices:\n  web:\n    type: web\n    auto_domain: true\n    auto_domain_names: [partner]   " + appNamesComment + "\n    port: 8080\n"},
		{name: "no auto_domain", names: []string{"partner"},
			in:   "version: v1\napplication: shop\nservices:\n  web:\n    type: web\n    port: 8080\n    path: frontend\n",
			want: "version: v1\napplication: shop\nservices:\n  web:\n    type: web\n    port: 8080\n    path: frontend\n    auto_domain_names: [partner]   " + appNamesComment + "\n"},
		{name: "in brackets, a comment kept", names: []string{"rider"}, two: true,
			in:   "applications:\n  shop:\n    services:\n      web:\n        type: web\n        auto_domain_names: [partner]  # mine\n        port: 8080\n",
			want: "applications:\n  shop:\n    services:\n      web:\n        type: web\n        auto_domain_names: [rider]  # mine\n        port: 8080\n"},
		{name: "a block", names: []string{"partner", "rider"}, two: true,
			in:   "applications:\n  shop:\n    services:\n      web:\n        type: web\n        auto_domain_names:\n          - partner\n          # a note\n          - admin\n        port: 8080\n",
			want: "applications:\n  shop:\n    services:\n      web:\n        type: web\n        auto_domain_names: [partner, rider]   " + appNamesComment + "\n        port: 8080\n"},
		{name: "a block at the key's indent", names: []string{"rider"}, two: true,
			in:   "applications:\n  shop:\n    services:\n      web:\n        type: web\n        auto_domain_names:\n        - partner\n        port: 8080\n",
			want: "applications:\n  shop:\n    services:\n      web:\n        type: web\n        auto_domain_names: [rider]   " + appNamesComment + "\n        port: 8080\n"},
		{name: "a block taken out", two: true,
			in:   "applications:\n  shop:\n    services:\n      web:\n        type: web\n        auto_domain_names:\n          - partner\n        port: 8080\n",
			want: "applications:\n  shop:\n    services:\n      web:\n        type: web\n        port: 8080\n"},
		{name: "written as nothing", names: []string{"partner"},
			in:   "application: shop\nservices:\n  web:\n    type: web\n    auto_domain_names:\n    port: 8080\n",
			want: "application: shop\nservices:\n  web:\n    type: web\n    auto_domain_names: [partner]   " + appNamesComment + "\n    port: 8080\n"},
		{name: "empty brackets taken out",
			in:   "application: shop\nservices:\n  web:\n    type: web\n    auto_domain_names: []\n    port: 8080\n",
			want: "application: shop\nservices:\n  web:\n    type: web\n    port: 8080\n"},
		{name: "CRLF", names: []string{"partner"},
			in:   "application: shop\r\nservices:\r\n  web:\r\n    type: web\r\n    auto_domain: true\r\n",
			want: "application: shop\r\nservices:\r\n  web:\r\n    type: web\r\n    auto_domain: true\r\n    auto_domain_names: [partner]   " + appNamesComment + "\r\n"},
		{name: "no last break", names: []string{"partner"},
			in:   "application: shop\nservices:\n  web:\n    type: web\n    auto_domain: true",
			want: "application: shop\nservices:\n  web:\n    type: web\n    auto_domain: true\n    auto_domain_names: [partner]   " + appNamesComment + "\n"},
		{name: "a word YAML reads otherwise", names: []string{"off", "staff"},
			in:   "application: shop\nservices:\n  web:\n    type: web\n    auto_domain: true\n",
			want: "application: shop\nservices:\n  web:\n    type: web\n    auto_domain: true\n    auto_domain_names: [\"off\", staff]   " + appNamesComment + "\n"},
	} {
		out, changed, err := ApplyAppNames([]byte(c.in), "shop", c.names)
		if err != nil || !changed || string(out) != c.want {
			t.Errorf("%s: %v %v\n%q\nwant\n%q", c.name, changed, err, out, c.want)
			continue
		}
		got, has := webNames(t, out, "shop", c.two)
		if strings.Join(got, ",") != strings.Join(c.names, ",") || has != (len(c.names) > 0) {
			t.Errorf("%s: the names read %v (%v)", c.name, got, has)
		}
		if again, changed, err := ApplyAppNames(out, "shop", c.names); err != nil || changed || string(again) != string(out) {
			t.Errorf("%s again: %v %v", c.name, changed, err)
		}
	}
}

// What cannot be written in place is refused, saying so, and nothing else is
// ever written: a web service on one line, an alias, a list across lines, a
// file of another application, bad names.
func TestApplyAppNamesRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		in    string
		names []string
	}{
		"web on one line":      {"application: shop\nservices:\n  web: {type: web, auto_domain: true}\n", []string{"partner"}},
		"an alias":             {"x: &n [a]\napplication: shop\nservices:\n  web:\n    type: web\n    auto_domain_names: *n\n", []string{"partner"}},
		"brackets over lines":  {"application: shop\nservices:\n  web:\n    type: web\n    auto_domain_names: [partner,\n      admin]\n", []string{"rider"}},
		"not a list":           {"application: shop\nservices:\n  web:\n    type: web\n    auto_domain_names: partner\n", []string{"rider"}},
		"another application":  {"application: cafe\nservices:\n  web:\n    type: web\n", []string{"partner"}},
		"no section":           {"applications:\n  cafe:\n    services: {}\n", []string{"partner"}},
		"no web":               {"application: shop\nservices:\n  api:\n    type: web\n", []string{"partner"}},
		"web not a web":        {"application: shop\nservices:\n  web:\n    type: worker\n", []string{"partner"}},
		"nothing to add after": {"application: shop\nservices:\n  web:\n    build: {method: docker}\n    type: [web]\n", []string{"partner"}},
		"not YAML":             {"application: [shop\n", []string{"partner"}},
		"a hyphen in a name":   {"application: shop\nservices:\n  web:\n    type: web\n    auto_domain: true\n", []string{"part-ner"}},
		"a name twice":         {"application: shop\nservices:\n  web:\n    type: web\n    auto_domain: true\n", []string{"partner", "partner"}},
	} {
		if _, _, err := ApplyAppNames([]byte(c.in), "shop", c.names); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	// With no names, a file with no web service has nothing to take out.
	in := "application: shop\nservices:\n  api:\n    type: web\n"
	if out, changed, err := ApplyAppNames([]byte(in), "shop", nil); err != nil || changed || string(out) != in {
		t.Fatalf("no names, no web: %v %v", changed, err)
	}
	if _, _, err := ApplyAppNames([]byte(in), "Bad Slug", nil); err == nil {
		t.Fatal("a bad slug was taken")
	}
}

// A file as the template wrote it before (testdata) is given its names too.
func TestApplyAppNamesToAFileFromBefore(t *testing.T) {
	file := before(t)
	out, changed, err := ApplyAppNames(file, slug, []string{"partner"})
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	if got, _ := webNames(t, out, slug, true); strings.Join(got, ",") != "partner" {
		t.Fatalf("the names read %v", got)
	}
}

// apps.json is the same bytes for the same apps, indented, ending with a
// break; the template's is no apps.
func TestAppsJSON(t *testing.T) {
	if got := string(AppsJSON(nil)); got != "{\n  \"apps\": []\n}\n" {
		t.Fatalf("no apps: %q", got)
	}
	if string(rendered(t)[AppsJSONFile]) != string(AppsJSON(nil)) {
		t.Fatalf("the template's apps.json is %q", rendered(t)[AppsJSONFile])
	}
	apps := []App{
		{Name: "partner", Title: "Partner & Co", For: "Shopkeepers <list> stock.", URL: "https://partner-shop.example"},
		{Name: "rider", Title: "Riders", For: "Riders deliver."},
	}
	got := string(AppsJSON(apps))
	want := `{
  "apps": [
    {
      "name": "partner",
      "title": "Partner & Co",
      "for": "Shopkeepers <list> stock.",
      "url": "https://partner-shop.example"
    },
    {
      "name": "rider",
      "title": "Riders",
      "for": "Riders deliver.",
      "url": ""
    }
  ]
}
`
	if got != want {
		t.Fatalf("got:\n%s", got)
	}
	var back struct{ Apps []App }
	if err := json.Unmarshal([]byte(got), &back); err != nil || len(back.Apps) != 2 || back.Apps[0] != apps[0] {
		t.Fatalf("read back: %+v %v", back, err)
	}
}

// apps.js is the template's, the frontend's contract: APPS, currentApp and
// appURL, read from apps.json, the choice kept in sessionStorage's rak-app.
func TestAppsJS(t *testing.T) {
	js := string(AppsJS())
	if js != string(rendered(t)[AppsJSFile]) {
		t.Fatal("AppsJS is not the template's apps.js")
	}
	for _, want := range []string{
		"import data from './apps.json';", "export const APPS", "export function currentApp(location = window.location)",
		"export function appURL(name)", "'rak-app'", "sessionStorage", "name === 'main'", ".split('-')[0]",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("apps.js does not say %q", want)
		}
	}
	if _, ok := rendered(t)["frontend/src/rak/apps.test.js"]; !ok {
		t.Error("the template has no test of apps.js")
	}
	if app := string(rendered(t)["frontend/src/App.jsx"]); !strings.Contains(app, "const app = currentApp();") {
		t.Error("App.jsx does not show how an app's pages are picked")
	}
	if p := string(rendered(t)[".rak/platform.md"]); !strings.Contains(p, "## Several apps") || !strings.Contains(p, "auto_domain_names") {
		t.Error(".rak/platform.md does not say what several apps are")
	}
}

// Every other rewrite of the file keeps web's addresses: the server given,
// as a Go backend or rak-engine, the engine's settings of a move, a plan's
// shape, the builders' instructions and the shared database.
func TestTheFilesOtherRewritesKeepTheAppsAddresses(t *testing.T) {
	file, _, err := ApplyAppNames(rendered(t)["inframan.yaml"], slug, []string{"partner"})
	if err != nil {
		t.Fatal(err)
	}
	keeps := func(what string, out []byte) {
		t.Helper()
		if got, _ := webNames(t, out, slug, true); strings.Join(got, ",") != "partner" {
			t.Errorf("%s: the names read %v", what, got)
		}
	}
	server, changed, err := ApplyBackend(file, slug, Backend{Vars: vars})
	if err != nil || !changed {
		t.Fatalf("ApplyBackend: %v %v", changed, err)
	}
	keeps("ApplyBackend", server)
	engine, changed, err := ApplyEngineBackend(file, slug, Backend{Vars: vars}, engineImage)
	if err != nil || !changed {
		t.Fatalf("ApplyEngineBackend: %v %v", changed, err)
	}
	keeps("ApplyEngineBackend", engine.Files["inframan.yaml"])
	moved, _, err := MoveEngineEnv(server, slug, vars[VarRAKOrigin])
	if err != nil {
		t.Fatalf("MoveEngineEnv: %v", err)
	}
	keeps("MoveEngineEnv", moved)
	shared, _, err := ApplySharedDatabase(server, slug, "rak-free-db")
	if err != nil {
		t.Fatalf("ApplySharedDatabase: %v", err)
	}
	keeps("ApplySharedDatabase", shared)
	shaped, _, err := ApplyShape(file, slug, FullShape)
	if err != nil {
		t.Fatalf("ApplyShape: %v", err)
	}
	keeps("ApplyShape", shaped)
	// And the server's file is given other names as the frontend's is.
	if out, changed, err := ApplyAppNames(server, slug, []string{"partner", "rider"}); err != nil || !changed {
		t.Fatalf("names of a server's file: %v %v\n%s", changed, err, out)
	}
}
