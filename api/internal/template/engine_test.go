package template

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// engineImage is the engine's image as RAK reads it from its engine
// service's serving deployment: pinned by its digest.
const engineImage = "asia-south1-docker.pkg.dev/og-inframan/prod-f498af8b-registry/engine:019c91af658d45cc@sha256:" +
	"b4f7fb808552e88f4ab04a421f3858fdb8a0fa43657966d3343900511caa242d"

// engineApp is the template rendered for a new project and given its server
// as rak-engine: the files as its repository holds them then.
func engineApp(t *testing.T) (map[string][]byte, EngineServer) {
	t.Helper()
	out := rendered(t)
	srv, changed, err := ApplyEngineBackend(out["inframan.yaml"], slug, Backend{Vars: vars}, engineImage)
	if err != nil || !changed {
		t.Fatalf("the engine's server: changed %v, %v", changed, err)
	}
	for _, p := range srv.Remove {
		delete(out, p)
	}
	for p, raw := range srv.Files {
		out[p] = raw
	}
	return out, srv
}

// The engine form of an app's server: the root Dockerfile builds the
// frontend against the client made from app.yaml and makes the image FROM
// the engine's, named by its digest; app.yaml begins as RAK writes it; the
// Go starter's backend is taken out; inframan.yaml makes web the one server
// as ApplyBackend does, with what the engine reads beside RAK Kit's.
func TestTheEngineFormIsTheAppsOneServer(t *testing.T) {
	out, srv := engineApp(t)
	var names []string
	for p := range srv.Files {
		names = append(names, p)
	}
	slices.Sort(names)
	if want := []string{".rak/engine.md", "Dockerfile", "backend/app.yaml", "inframan.yaml"}; !slices.Equal(names, want) {
		t.Fatalf("the engine's server commits %v", names)
	}

	// The Dockerfile: every FROM but Node's is the engine's image, named
	// by its digest, never by a tag alone.
	docker := string(out["Dockerfile"])
	froms := regexp.MustCompile(`(?m)^FROM (\S+)`).FindAllStringSubmatch(docker, -1)
	if len(froms) != 3 || froms[0][1] != engineImage || froms[1][1] != "node:22-alpine" || froms[2][1] != engineImage {
		t.Fatalf("the Dockerfile's images are %v", froms)
	}
	for _, want := range []string{
		"FROM " + engineImage + " AS engine\n", "FROM node:22-alpine AS frontend\n",
		"COPY frontend/package.json frontend/package-lock.json ./", "RUN npm ci --no-audit --no-fund",
		"COPY backend/app.yaml /app.yaml", "COPY --from=engine /rak-engine /usr/local/bin/rak-engine",
		"RUN rak-engine check /app.yaml && rak-engine client /app.yaml -o src/rak/engine.ts",
		"RUN npm test && npm run build",
		"COPY backend/app.yaml /app/app.yaml", "COPY --from=frontend /src/dist /app/site", "EXPOSE 8080",
		// The app's server, whatever the engine's image runs by default.
		"ENTRYPOINT [\"/rak-engine\"]\nCMD [\"serve\"]\n",
	} {
		if !strings.Contains(docker, want) {
			t.Errorf("the Dockerfile does not say %q", want)
		}
	}
	// The client is made before the frontend is tested and built.
	if strings.Index(docker, "rak-engine client") > strings.Index(docker, "npm test") {
		t.Error("the frontend is tested before its client is made")
	}
	for _, gone := range []string{"golang", "go build", "USER", "latest"} {
		if strings.Contains(docker, gone) {
			t.Errorf("the Dockerfile says %q: the engine's image is the app's, its user its own", gone)
		}
	}
	if strings.Count(docker, "CMD") != 1 || strings.Count(docker, "ENTRYPOINT") != 1 {
		t.Error("the Dockerfile says its command more than once")
	}

	// The Go starter's backend is gone, and its door to the admin page,
	// which the engine answers itself: nothing else of it.
	for p := range out {
		if strings.HasPrefix(p, "backend/") && p != AppYAMLPath {
			t.Errorf("%s is still in the repository", p)
		}
		if strings.Contains(p, "AdminGate") {
			t.Errorf("%s is still in the repository: an engine app's /admin is the engine's", p)
		}
	}
	for _, kept := range []string{"frontend/package.json", "frontend/src/rak/useUser.js", "frontend/Dockerfile", ".rak/guide.md",
		"frontend/src/App.jsx", "frontend/src/lib/api.js", ".rak/admin-routes.sh"} {
		if _, ok := out[kept]; !ok {
			t.Errorf("%s was taken out", kept)
		}
	}
	gone, err := GoStarterPaths()
	if err != nil || !slices.Contains(gone, "backend/go.mod") || !slices.Contains(gone, "backend/internal/rakkit/rakkit.go") ||
		slices.Contains(gone, AppYAMLPath) || !slices.Equal(srv.Remove, append(gone, GoStarterAdminDoor...)) {
		t.Fatalf("the Go starter's paths: %v, %v (removed %v)", gone, err, srv.Remove)
	}
	for _, p := range GoStarterAdminDoor {
		if _, ok := rendered(t)[p]; !ok {
			t.Errorf("the template has no %s to take out", p)
		}
	}

	// inframan.yaml: web the one server, built from the root, its env what
	// the engine reads, its database its own; the rest of the file as it was.
	file := out["inframan.yaml"]
	if has, err := HasServer(file, slug); err != nil || !has {
		t.Fatalf("the app has no server: %v", err)
	}
	var m manifest
	if err := yaml.Unmarshal(file, &m); err != nil {
		t.Fatal(err)
	}
	app := m.Applications[slug]
	if names := serviceNames(app); !slices.Equal(names, []string{"web"}) {
		t.Fatalf("the app's services are %v", names)
	}
	web := app.Services["web"]
	if web.Path != "." || web.Build.Method != "docker" || web.Build.Dockerfile != "./Dockerfile" ||
		!slices.Equal(web.Build.WatchPaths, []string{"frontend", "backend"}) || web.Port != 8080 || !web.AutoDomain {
		t.Fatalf("web is %+v", web)
	}
	for name, want := range map[string]string{
		"RAK_KIT_URL": kitURL, "RAK_KIT_KEY": kitKey, "RAK_ORIGIN": rakOrigin, "ENGINE_DB_MAX_CONNS": "4",
	} {
		if web.Env[name] != want {
			t.Errorf("web's %s is %q, not %q", name, web.Env[name], want)
		}
	}
	if web.Connections["DATABASE_URL"] != "postgres/"+AppDatabase(slug) || app.AppStore[AppDatabase(slug)].App != "postgres" {
		t.Fatalf("web's database: %v, %+v", web.Connections, app.AppStore)
	}
	// The builders' section is the template's, byte for byte.
	builders := func(raw []byte) string {
		s := string(raw)
		return s[strings.Index(s, "\n  "+BuilderApplication(slug)+":\n"):]
	}
	if builders(file) != builders(rendered(t)["inframan.yaml"]) {
		t.Error("the builders' section changed")
	}
	// The same as the Go form's but for what the engine reads.
	goForm, _, err := ApplyBackend(rendered(t)["inframan.yaml"], slug, Backend{Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	extra := regexp.MustCompile(`(?m)^ +(RAK_ORIGIN|ENGINE_DB_MAX_CONNS): .*\n`)
	if got := extra.ReplaceAllString(string(file), ""); got != string(goForm) {
		t.Errorf("the engine form differs from the Go form in more than RAK_ORIGIN and ENGINE_DB_MAX_CONNS:\n%s", file)
	}

	if !bytes.Equal(out[EngineFormatPath], must(EngineFiles())[EngineFormatPath]) || len(out[EngineFormatPath]) == 0 {
		t.Error(".rak/engine.md is not the template's")
	}
}

// Given a server already, or on a plan's shared database, it is given what
// ApplyBackend gives; and it refuses what it cannot write.
func TestTheEngineFormIsGivenOnce(t *testing.T) {
	out, _ := engineApp(t)
	if _, changed, err := ApplyEngineBackend(out["inframan.yaml"], slug, Backend{Vars: vars}, engineImage); err != nil || changed {
		t.Fatalf("given again: changed %v, %v", changed, err)
	}
	// A project made before has its api: nothing to give.
	legacy := []byte("version: v1\napplication: " + slug + "\nservices:\n  api:\n    type: web\n")
	if _, changed, err := ApplyEngineBackend(legacy, slug, Backend{Vars: vars}, engineImage); err != nil || changed {
		t.Fatalf("a project made before: changed %v, %v", changed, err)
	}
	shared, changed, err := ApplyEngineBackend(rendered(t)["inframan.yaml"], slug, Backend{Vars: vars, SharedDatabase: "rak-free-db"}, engineImage)
	if err != nil || !changed || !strings.Contains(string(shared.Files["inframan.yaml"]), "DATABASE_URL: postgres/rak-free-db\n") ||
		strings.Contains(string(shared.Files["inframan.yaml"]), AppDatabase(slug)+":") {
		t.Fatalf("on the shared database: %v, %v", changed, err)
	}
	for _, bad := range []string{"engine:latest", "engine", engineImage + " AS evil", "Engine@sha256:" + strings.Repeat("a", 64), ""} {
		if _, _, err := ApplyEngineBackend(rendered(t)["inframan.yaml"], slug, Backend{Vars: vars}, bad); err == nil {
			t.Errorf("the image %q was taken", bad)
		}
	}
	noOrigin := Vars{VarKitURL: kitURL, VarKitKey: kitKey}
	if _, _, err := ApplyEngineBackend(rendered(t)["inframan.yaml"], slug, Backend{Vars: noOrigin}, engineImage); err == nil {
		t.Error("a server with no RAK_ORIGIN was given")
	}
	if _, err := StartingAppYAML("Not A Slug"); err == nil {
		t.Error("an app.yaml for a name that is no slug")
	}
}

// .rak/engine.md is engine/FORMAT.md, as the engine has it: the builders
// write app.yaml from the same reference the engine is held to.
func TestTheEngineFormatIsTheEngines(t *testing.T) {
	format, err := os.ReadFile(filepath.Join(repoRoot, "engine", "FORMAT.md"))
	if os.IsNotExist(err) {
		t.Skip("engine/FORMAT.md is not in this tree yet (part E's): copy it to engineform/engine.md once it is")
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := must(EngineFiles())[EngineFormatPath]; !bytes.Equal(got, format) {
		t.Fatalf("engineform/engine.md is not engine/FORMAT.md: copy it again (%d bytes, the engine's %d)", len(got), len(format))
	}
}

// engineBinary is rak-engine built from this repository's engine/, or the
// test skipped where it cannot be (no go, no engine/, or -short).
func engineBinary(t *testing.T) string {
	t.Helper()
	if testing.Short() || os.Getenv("RAK_TEST_SKIP_STARTER") != "" {
		t.Skip("-short or RAK_TEST_SKIP_STARTER: the engine is not built")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go")
	}
	src, err := filepath.Abs(filepath.Join(repoRoot, "engine"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(src, "cmd", "rak-engine")); err != nil {
		t.Skip("no engine/cmd/rak-engine in this tree")
	}
	bin := filepath.Join(t.TempDir(), "rak-engine")
	run(t, src, []string{"GOWORK=off", "CGO_ENABLED=0", "GOFLAGS=-mod=readonly"}, goBin, "build", "-o", bin, "./cmd/rak-engine")
	return bin
}

// The engine app as its image builds it: its starting app.yaml passes the
// real engine's check (engine/, built here: the api module never imports
// it), the client is made from it, and the frontend tests and builds with
// that client imported, as the Dockerfile's frontend stage does. It needs
// Go and npm, as the starter's own build does.
func TestTheEngineAppChecksAndBuilds(t *testing.T) {
	bin := engineBinary(t)
	out, _ := engineApp(t)
	dir := writeOut(t, out)
	appYAML := filepath.Join(dir, AppYAMLPath)
	run(t, dir, nil, bin, "check", appYAML)
	run(t, dir, nil, bin, "client", appYAML, "-o", filepath.Join(dir, EngineClientPath))
	client, err := os.ReadFile(filepath.Join(dir, EngineClientPath))
	if err != nil || !strings.Contains(string(client), "export class EngineError") {
		t.Fatalf("the client: %v\n%.400s", err, client)
	}
	// A file the engine refuses fails the same check.
	bad := filepath.Join(t.TempDir(), "app.yaml")
	if err := os.WriteFile(bad, []byte("app: "+slug+"\ncollections:\n  orders:\n    fields:\n      total: {type: nonsense}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if said, err := exec.Command(bin, "check", bad).CombinedOutput(); err == nil {
		t.Fatalf("the engine took a field of no type:\n%s", said)
	}

	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("no npm")
	}
	front := filepath.Join(dir, "frontend")
	// The client imported by a page's code, as the builder's UI imports it.
	smoke := "import { api, EngineError } from './rak/engine';\n\n" +
		"test('the client made from app.yaml loads', () => {\n" +
		"  expect(typeof api).toBe('object');\n" +
		"  expect(new EngineError(400, 'invalid', 'A sentence.').message).toBe('A sentence.');\n" +
		"});\n"
	if err := os.WriteFile(filepath.Join(front, "src", "engine.smoke.test.js"), []byte(smoke), 0o644); err != nil {
		t.Fatal(err)
	}
	quiet := []string{"npm_config_fund=false", "npm_config_audit=false", "npm_config_update_notifier=false"}
	run(t, front, quiet, "npm", "ci")
	run(t, front, quiet, "npm", "run", "lint", "--", "--quiet")
	run(t, front, quiet, "npm", "test")
	run(t, front, quiet, "npm", "run", "build")
}

// must is v, its error a panic.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// The code map of an engine app reads its app.yaml: each section by its
// lines, a collection by its own; and no Go, which it has none of.
func TestTheCodeMapReadsAnEngineApp(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	out, _ := engineApp(t)
	out[AppYAMLPath] = append(out[AppYAMLPath], []byte("\ncollections:\n  cakes:\n    fields:\n      name: { type: text }\n"+
		"  orders:\n    fields:\n      cake: { type: ref, to: cakes }\n")...)
	dir := writeOut(t, out)
	cmd := exec.Command(sh, ".rak/map.sh")
	cmd.Dir = dir
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sh .rak/map.sh: %v\n%s", err, got)
	}
	m := string(got)
	for _, want := range []string{"Backend (backend/app.yaml 27, rak-engine; .rak/engine.md is its format):",
		" auth 13-15\n", " roles 17-19 owner:18\n", " collections 21-27 cakes:22 orders:25\n",
		" settings: app:8 timezone:10 currency:11\n"} {
		if !strings.Contains(m, want) {
			t.Errorf("the map does not say %q:\n%s", want, m)
		}
	}
	for _, banned := range []string{"Backend (backend/)", "rakkit", ".go"} {
		if strings.Contains(m, banned) {
			t.Errorf("the map says %q:\n%s", banned, m)
		}
	}
}

// An app moving onto the engine is built as any engine app, its image also
// carrying its import, which the engine runs once as it first boots.
func TestAMovingAppsDockerfileCarriesItsImport(t *testing.T) {
	image := "asia-south1-docker.pkg.dev/og-inframan/prod/engine:1@sha256:" + strings.Repeat("b", 64)
	plain, moving := string(must(EngineDockerfile(image))), string(must(EngineDockerfileImporting(image)))
	want := "COPY backend/app.yaml /app/app.yaml\nCOPY backend/import.sql /app/import.sql\n"
	if !strings.Contains(moving, want) || strings.Replace(moving, "COPY backend/import.sql /app/import.sql\n", "", 1) != plain {
		t.Fatalf("the moving app's Dockerfile:\n%s", moving)
	}
	// After the frontend's build, in the image the app runs.
	if strings.Index(moving, "import.sql") < strings.LastIndex(moving, "FROM ") {
		t.Fatal("the import is not in the app's image")
	}
	if _, err := EngineDockerfileImporting("engine:latest"); err == nil {
		t.Fatal("an image not pinned by its digest was taken")
	}
	if ImportSQLPath != "backend/import.sql" {
		t.Fatalf("the import is %s", ImportSQLPath)
	}
}

// A moving app's inframan.yaml: web, the app's one server with its Go
// backend, gains the engine's env (RAK's origin and its pool) and nothing
// else, line for line; given again, nothing changes. An app whose web is
// not its one server built from the root is not moved.
func TestAMovingAppIsGivenTheEnginesEnv(t *testing.T) {
	file := backendOf(t, rendered(t)["inframan.yaml"], ownBackend)
	out, changed, err := MoveEngineEnv(file, slug, vars[VarRAKOrigin])
	if err != nil || !changed {
		t.Fatalf("the engine's env was not given: changed %v, %v", changed, err)
	}
	var m manifest
	if err := yaml.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	env := m.Applications[slug].Services["web"].Env
	if env["RAK_ORIGIN"] != vars[VarRAKOrigin] || env["ENGINE_DB_MAX_CONNS"] != engineDBMaxConns ||
		env["RAK_KIT_URL"] != vars[VarKitURL] || env["RAK_KIT_KEY"] != vars[VarKitKey] {
		t.Errorf("web's env is %v", env)
	}
	// Two lines added, every other line kept.
	before, after := strings.Split(string(file), "\n"), strings.Split(string(out), "\n")
	if len(after) != len(before)+2 {
		t.Fatalf("%d lines became %d", len(before), len(after))
	}
	var added []string
	for i, j := 0, 0; j < len(after); j++ {
		if i < len(before) && after[j] == before[i] {
			i++
			continue
		}
		added = append(added, strings.TrimSpace(after[j]))
	}
	if !slices.Equal(added, []string{`RAK_ORIGIN: "` + vars[VarRAKOrigin] + `"`, `ENGINE_DB_MAX_CONNS: "4"`}) {
		t.Errorf("the lines added are %q", added)
	}
	again, changed, err := MoveEngineEnv(out, slug, vars[VarRAKOrigin])
	if err != nil || changed || string(again) != string(out) {
		t.Errorf("given again: changed %v, %v", changed, err)
	}

	for name, file := range map[string]string{
		"an api and web":      "version: v1\napplications:\n  " + slug + ":\n    services:\n      api:\n        type: web\n        path: backend\n      web:\n        type: web\n        path: frontend\n",
		"one application":     "version: v1\napplication: " + slug + "\nservices:\n  web:\n    type: web\n    path: .\n",
		"web of another path": "version: v1\napplications:\n  " + slug + ":\n    services:\n      web:\n        type: web\n        path: site\n",
		"the frontend alone":  string(rendered(t)["inframan.yaml"]),
	} {
		if _, _, err := MoveEngineEnv([]byte(file), slug, vars[VarRAKOrigin]); !errors.Is(err, ErrNotMovable) {
			t.Errorf("%s: %v, not ErrNotMovable", name, err)
		}
	}
	if _, _, err := MoveEngineEnv(file, slug, `"quoted"`); err == nil {
		t.Error("an origin with a quote was taken")
	}
}
