package template

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The template's app is the frontend alone: web, built from frontend/ and
// served by nginx, with no api, no database and no connection.
func TestTheTemplatesAppIsTheFrontendAlone(t *testing.T) {
	raw := rendered(t)["inframan.yaml"]
	var m manifest
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	app := m.Applications[slug]
	if names := serviceNames(app); !slices.Equal(names, []string{"web"}) {
		t.Fatalf("the app's services are %v", names)
	}
	if len(app.AppStore) != 0 {
		t.Errorf("the app installs %+v", app.AppStore)
	}
	web := app.Services["web"]
	if web.Type != "web" || web.Path != "frontend" || web.Port != 8080 || !web.AutoDomain || web.Build.Dockerfile != "./Dockerfile" ||
		!slices.Equal(web.Build.WatchPaths, []string{"frontend"}) || len(web.Env) != 0 || len(web.Connections) != 0 {
		t.Errorf("web is %+v", web)
	}
	if server, err := HasServer(raw, slug); err != nil || server {
		t.Errorf("the template has a server: %v, %v", server, err)
	}
	// The backend's files are in the repository, ready.
	files := rendered(t)
	for _, name := range []string{"Dockerfile", ".dockerignore", "backend/main.go", "backend/internal/web/web.go",
		"backend/internal/web/site/.keep", "frontend/Dockerfile", "frontend/nginx.conf", "frontend/src/content.js"} {
		if _, ok := files[name]; !ok {
			t.Errorf("the template has no %s", name)
		}
	}
	for _, gone := range []string{"backend/Dockerfile", "frontend/nginx.conf.template"} {
		if _, ok := files[gone]; ok {
			t.Errorf("the template still has %s", gone)
		}
	}
}

var (
	ownBackend    = Backend{Vars: vars}
	sharedBackend = Backend{Vars: vars, SharedDatabase: "rak-free-apps"}
)

func backendOf(t *testing.T, file []byte, b Backend) []byte {
	t.Helper()
	out, changed, err := ApplyBackend(file, slug, b)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("the backend was not declared")
	}
	return out
}

// The backend's declaration makes web the app's one server: built from the
// repository's root by its Dockerfile, watching both folders, with RAK
// Kit's settings and its database, its own on a paid plan. Nothing else of
// the file changes, line for line; and it is declared once.
func TestTheBackendMakesWebTheOneServer(t *testing.T) {
	file := rendered(t)["inframan.yaml"]
	out := backendOf(t, file, ownBackend)
	var m manifest
	if err := yaml.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	app := m.Applications[slug]
	if names := serviceNames(app); !slices.Equal(names, []string{"web"}) {
		t.Fatalf("the app's services are %v: it is one service", names)
	}
	web := app.Services["web"]
	if web.Path != "." || web.Build.Method != "docker" || web.Build.Dockerfile != "./Dockerfile" ||
		!slices.Equal(web.Build.WatchPaths, []string{"frontend", "backend"}) || web.Port != 8080 || !web.AutoDomain {
		t.Errorf("web is %+v", web)
	}
	if web.Env["RAK_KIT_URL"] != kitURL || web.Env["RAK_KIT_KEY"] != kitKey || len(web.Env) != 2 {
		t.Errorf("web's env is %v", web.Env)
	}
	if web.Connections["DATABASE_URL"] != "postgres/"+slug+"-db" || len(web.Connections) != 1 {
		t.Errorf("web's connections are %v", web.Connections)
	}
	// Its app alone: no version, size or backup hour, any of which would make
	// it a Postgres of its own on an infrastructure with a shared one.
	if db, ok := app.AppStore[slug+"-db"]; !ok || db.App != "postgres" || db.Version != "" || len(app.AppStore) != 1 {
		t.Errorf("the appstore is %+v", app.AppStore)
	}
	if server, err := HasServer(out, slug); err != nil || !server {
		t.Errorf("the app has no server: %v, %v", server, err)
	}
	// The lines it changes, and nothing else: the builders' section and
	// every comment are as they were.
	want := strings.Replace(string(file),
		"        path: frontend\n", "        path: .\n", 1)
	want = strings.Replace(want,
		`        resources: {cpu_request: "20m", memory_request: "32Mi", cpu_limit: "250m", memory_limit: "128Mi"}`+"\n",
		`        resources: {cpu_request: "50m", memory_request: "64Mi", cpu_limit: "500m", memory_limit: "256Mi"}`+"\n", 1)
	want = strings.Replace(want,
		"        build: {method: docker, dockerfile: ./Dockerfile, watch_paths: [frontend]}\n",
		"        build: {method: docker, dockerfile: ./Dockerfile, watch_paths: [frontend, backend]}\n"+
			"        env:\n"+
			`          RAK_KIT_URL: "`+kitURL+`"`+"\n"+
			`          RAK_KIT_KEY: "`+kitKey+`"`+"\n"+
			"        connections:\n"+
			"          DATABASE_URL: postgres/"+slug+"-db\n", 1)
	want = strings.Replace(want, "\n    services:\n",
		"\n    # The app's database, given as a step first needed the server: a\n"+
			"    # database of its own in the infrastructure's shared Postgres. Its\n"+
			"    # name is the infrastructure's, shared with every other app there.\n"+
			"    appstore:\n"+
			"      "+slug+"-db:\n"+
			"        app: postgres\n"+
			"\n    services:\n", 1)
	if string(out) != want {
		t.Errorf("the file is\n%s", lineDiff(want, string(out)))
	}
	// Once declared, it is not declared again.
	again, changed, err := ApplyBackend(out, slug, ownBackend)
	if err != nil || changed || string(again) != string(out) {
		t.Errorf("declared twice: %v, %v", changed, err)
	}
}

// On the Free plan the app connects to the Postgres every Free app shares,
// each with a database of its own: no appstore entry of its own.
func TestAFreeBackendConnectsToTheSharedDatabase(t *testing.T) {
	out := backendOf(t, rendered(t)["inframan.yaml"], sharedBackend)
	var m manifest
	if err := yaml.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	app := m.Applications[slug]
	if len(app.AppStore) != 0 || strings.Contains(string(out), "appstore:") {
		t.Errorf("a Free app installs %+v", app.AppStore)
	}
	web := app.Services["web"]
	if web.Connections["DATABASE_URL"] != "postgres/rak-free-apps" || web.Path != "." || len(web.Env) != 2 {
		t.Errorf("web is %+v", web)
	}
	if _, changed, err := ApplyBackend(out, slug, sharedBackend); err != nil || changed {
		t.Errorf("declared twice: %v, %v", changed, err)
	}
}

// The plan's shape is applied to the one server as it was to the frontend:
// web's scaling, and nothing of the backend's declaration.
func TestTheShapeKeepsTheBackend(t *testing.T) {
	for _, shape := range allShapes {
		out := backendOf(t, renderedIn(t, shape)["inframan.yaml"], ownBackend)
		shaped, changed, err := ApplyShape(out, slug, shape)
		if err != nil || changed {
			t.Errorf("%s: the shape rewrote a file in it: %v, %v", shape, changed, err)
		}
		for _, other := range allShapes {
			re, _, err := ApplyShape(shaped, slug, other)
			if err != nil {
				t.Fatalf("%s to %s: %v", shape, other, err)
			}
			if server, err := HasServer(re, slug); err != nil || !server || !strings.Contains(string(re), "DATABASE_URL: postgres/"+slug+"-db") {
				t.Errorf("%s to %s: the server is gone", shape, other)
			}
		}
	}
}

// What a builder may have written beside it is kept: a setting in web's env,
// connections of its own, a database's entry, and its own words.
func TestTheBackendKeepsWhatIsThere(t *testing.T) {
	file := `version: v1
applications:
  ` + slug + `:
    application: ` + slug + `
    namespace: ` + slug + `
    appstore:
      other:
        app: redis
    services:
      web:
        type: web
        path: frontend   # the pages
        port: 8080
        resources: {cpu_request: "40m", memory_request: "96Mi"}
        build:
          method: docker
          dockerfile: ./Dockerfile
          watch_paths: [frontend]
        env:
          ADMIN_PIN: "246810"
          RAK_KIT_URL: "https://kit.elsewhere"
        connections:
`
	out := backendOf(t, []byte(file), ownBackend)
	var m manifest
	if err := yaml.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	app := m.Applications[slug]
	web := app.Services["web"]
	if web.Env["ADMIN_PIN"] != "246810" || web.Env["RAK_KIT_URL"] != "https://kit.elsewhere" || web.Env["RAK_KIT_KEY"] != kitKey {
		t.Errorf("web's env is %v", web.Env)
	}
	if web.Connections["DATABASE_URL"] != "postgres/"+slug+"-db" || !slices.Equal(web.Build.WatchPaths, []string{"frontend", "backend"}) {
		t.Errorf("web is %+v", web)
	}
	if _, ok := app.AppStore["other"]; !ok || app.AppStore[slug+"-db"].App != "postgres" {
		t.Errorf("the appstore is %+v", app.AppStore)
	}
	for _, kept := range []string{"path: .   # the pages", `resources: {cpu_request: "40m", memory_request: "96Mi"}`} {
		if !strings.Contains(string(out), kept) {
			t.Errorf("the file lost %q:\n%s", kept, out)
		}
	}
}

// A project made before keeps its api and web as they are: it has its
// server, and nothing is declared.
func TestAProjectMadeBeforeKeepsItsServices(t *testing.T) {
	for name, file := range map[string]string{
		"an api and web": "version: v1\napplications:\n  " + slug + ":\n    services:\n      api:\n        type: web\n        path: backend\n" +
			"      web:\n        type: web\n        path: frontend\n        connections:\n          API_URL: service/" + slug + "/api\n",
		"one application":     "version: v1\napplication: " + slug + "\nservices:\n  web:\n    type: web\n    path: frontend\n",
		"web of another path": "version: v1\napplications:\n  " + slug + ":\n    services:\n      web:\n        type: web\n        path: site\n",
	} {
		out, changed, err := ApplyBackend([]byte(file), slug, ownBackend)
		if err != nil || changed || string(out) != file {
			t.Errorf("%s: declared (%v, %v)", name, changed, err)
		}
		if server, err := HasServer([]byte(file), slug); err != nil || !server {
			t.Errorf("%s: no server: %v, %v", name, server, err)
		}
	}
}

func TestTheBackendRefuses(t *testing.T) {
	file := rendered(t)["inframan.yaml"]
	for name, b := range map[string]Backend{
		"no kit":          {},
		"a quoted key":    {Vars: Vars{VarKitURL: kitURL, VarKitKey: `a"b`}},
		"a bad install":   {Vars: vars, SharedDatabase: "Free Apps"},
		"an install path": {Vars: vars, SharedDatabase: "a/b"},
	} {
		if _, _, err := ApplyBackend(file, slug, b); err == nil {
			t.Errorf("%s: declared", name)
		}
	}
	for name, f := range map[string]string{
		"no section":    "version: v1\napplications:\n  other:\n    services: {}\n",
		"no web":        "version: v1\napplications:\n  " + slug + ":\n    services:\n      site:\n        type: web\n",
		"web on a line": "version: v1\napplications:\n  " + slug + ":\n    services:\n      web: {type: web, path: frontend}\n",
		"env on a line": "version: v1\napplications:\n  " + slug + ":\n    services:\n      web:\n        type: web\n        path: frontend\n" +
			"        build: {method: docker}\n        env: {A: b}\n",
		"not YAML": "version: [v1\n",
	} {
		if _, _, err := ApplyBackend([]byte(f), slug, ownBackend); err == nil {
			t.Errorf("%s: declared", name)
		}
	}
}
