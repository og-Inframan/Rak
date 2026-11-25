package template

import (
	"bytes"
	"go/format"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"
)

const (
	slug   = "sunrise-bakery"
	kitURL = "https://kit-rak.prod-f498af8b.alpha.inframan.live"
	kitKey = "rkp_sunrise-bakery_AbCd-ef_GhIjKlMnOpQrStUvWxYz0123"
)

var vars = Vars{VarKitURL: kitURL, VarKitKey: kitKey}

func rendered(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := Render(slug, vars)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Every file of the template renders: the templates filled, everything else
// byte for byte as it is embedded.
func TestEveryFileRenders(t *testing.T) {
	out := rendered(t)
	embedded := 0
	err := fs.WalkDir(files, "files", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		embedded++
		raw, _ := files.ReadFile(path)
		name := strings.TrimPrefix(path, "files/")
		if strings.HasSuffix(name, ".tmpl") {
			name = strings.TrimSuffix(name, ".tmpl")
			got, ok := out[name]
			if !ok {
				t.Errorf("%s did not render", name)
			}
			if left := placeholderRe.Find(got); left != nil {
				t.Errorf("%s still says %s", name, left)
			}
			return nil
		}
		if got, ok := out[name]; !ok || !bytes.Equal(got, raw) {
			t.Errorf("%s is not committed as it is embedded", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != embedded {
		t.Errorf("%d files embedded, %d rendered", embedded, len(out))
	}
	for name := range out {
		if strings.HasSuffix(name, ".tmpl") {
			t.Errorf("%s keeps its .tmpl", name)
		}
	}
	for _, want := range []string{
		"inframan.yaml", "README.md", ".gitignore",
		"frontend/package.json", "frontend/package-lock.json", "frontend/index.html", "frontend/vite.config.js",
		"frontend/Dockerfile", "frontend/nginx.conf.template", "frontend/src/main.jsx", "frontend/src/App.jsx",
		"frontend/src/theme.css", "frontend/src/lib/api.js", "frontend/src/components/States.jsx", "frontend/src/pages/Home.jsx",
		"backend/go.mod", "backend/go.sum", "backend/main.go", "backend/app.go", "backend/Dockerfile", "backend/.gitignore",
		"backend/internal/admin/admin.go", "backend/internal/db/db.go", "backend/internal/httpx/httpx.go",
		"backend/internal/rakkit/rakkit.go",
		".rak/skills/frontend-design/SKILL.md", ".rak/skills/frontend-design/LICENSE.txt",
		".rak/skills/impeccable/SKILL.md", ".rak/skills/impeccable/LICENSE", ".rak/skills/impeccable/NOTICE.md",
		".rak/skills/impeccable/reference/craft-floor.md", ".rak/skills/impeccable/scripts/impeccable",
		".rak/skills/impeccable/scripts/VERSION", ".rak/skills/impeccable/scripts/engine-checksums.txt",
	} {
		if _, ok := out[want]; !ok {
			t.Errorf("the template has no %s", want)
		}
	}
	readme := string(out["README.md"])
	if !strings.HasPrefix(readme, "# "+slug+"\n") || !strings.Contains(readme, "## About this repository") {
		t.Errorf("README.md begins %q", strings.SplitN(readme, "\n", 2)[0])
	}
}

// What RAK vendors stays as its authors wrote it, but for the paths: the
// skill's commands name .rak/skills/impeccable, and it is small enough to
// commit to every repository.
func TestTheSkillsAreVendoredWhole(t *testing.T) {
	out := rendered(t)
	size := 0
	for name, b := range out {
		if !strings.HasPrefix(name, ".rak/skills/") {
			continue
		}
		size += len(b)
		if bytes.Contains(b, []byte("workspace/custom-skills")) {
			t.Errorf("%s still names workspace/custom-skills", name)
		}
	}
	if size > 500_000 {
		t.Errorf("the skills are %d bytes", size)
	}
	skill := string(out[".rak/skills/impeccable/SKILL.md"])
	if !strings.HasPrefix(skill, "---\nname: impeccable\n") || !strings.Contains(skill, "version: 4.11.0") ||
		!strings.Contains(skill, ".rak/skills/impeccable/scripts/impeccable") || !strings.Contains(skill, "Changed by RAK") {
		t.Error("Impeccable's SKILL.md is not 4.11.0's, pointed at .rak/skills")
	}
	if v := strings.TrimSpace(string(out[".rak/skills/impeccable/scripts/VERSION"])); v != "0.1.30" {
		t.Errorf("the engine is %s", v)
	}
	if !strings.Contains(string(out[".rak/skills/impeccable/scripts/engine-checksums.txt"]), "0.1.30 impeccable-linux-x64 ") {
		t.Error("the launcher has no checksum for linux-x64's engine")
	}
	for _, name := range []string{".rak/skills/impeccable/LICENSE", ".rak/skills/frontend-design/LICENSE.txt"} {
		if !strings.Contains(string(out[name]), "Apache License") {
			t.Errorf("%s is not the Apache License", name)
		}
	}
	for name := range out {
		if strings.HasPrefix(name, ".rak/skills/impeccable/") &&
			(strings.Contains(name, "native") || strings.Contains(name, "live") || strings.HasSuffix(name, "hooks.md") || strings.HasSuffix(name, ".cmd")) {
			t.Errorf("%s is native, live or hooks material", name)
		}
	}
}

// section is an application of the rendered inframan.yaml, read as far as
// these tests need.
type section struct {
	Application string `yaml:"application"`
	Namespace   string `yaml:"namespace"`
	AppStore    map[string]struct {
		App     string `yaml:"app"`
		Version string `yaml:"version"`
	} `yaml:"appstore"`
	Services map[string]struct {
		Type        string            `yaml:"type"`
		Path        string            `yaml:"path"`
		Port        int               `yaml:"port"`
		AutoDomain  bool              `yaml:"auto_domain"`
		Env         map[string]string `yaml:"env"`
		Connections map[string]string `yaml:"connections"`
		Build       struct {
			Method     string `yaml:"method"`
			Dockerfile string `yaml:"dockerfile"`
		} `yaml:"build"`
		Agent *struct {
			Run        string   `yaml:"run"`
			Model      string   `yaml:"model"`
			Repository bool     `yaml:"repository"`
			Tools      []string `yaml:"tools"`
			Egress     []string `yaml:"egress"`
			Prompt     string   `yaml:"prompt"`
		} `yaml:"agent"`
	} `yaml:"services"`
}

// manifest is the rendered inframan.yaml: a version and its applications.
type manifest struct {
	Version      string              `yaml:"version"`
	Applications map[string]*section `yaml:"applications"`
}

func serviceNames(s *section) []string {
	var names []string
	for n := range s.Services {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// The file is two applications: the app (its api, web and database) under
// the project's slug, and the builder alone under BuilderApplication of it,
// so the builder's release waits for nothing of the app's.
func TestInframanYAMLDeclaresTheAppAndTheBuilderApart(t *testing.T) {
	raw := rendered(t)["inframan.yaml"]
	var top map[string]any
	if err := yaml.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range top {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Inframan reads only version and applications: beside them, a key would
	// be passed over (ParseManifest), and a top-level application: or
	// services: is refused.
	if !slices.Equal(keys, []string{"applications", "version"}) {
		t.Fatalf("the file's top-level keys are %v", keys)
	}
	var m manifest
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	builderApp := BuilderApplication(slug)
	if builderApp != slug+"-builder" {
		t.Fatalf("the builder's application is %q", builderApp)
	}
	var apps []string
	for name := range m.Applications {
		apps = append(apps, name)
	}
	sort.Strings(apps)
	if m.Version != "v1" || !slices.Equal(apps, []string{slug, builderApp}) {
		t.Fatalf("the file is %s of %v", m.Version, apps)
	}
	// Each section's name and namespace are its key: create_application is
	// given the key, and its namespace defaults to it.
	for name, s := range m.Applications {
		if s.Application != name || s.Namespace != name {
			t.Errorf("the section %s is %s in %s", name, s.Application, s.Namespace)
		}
	}
	if strings.Count(string(raw), "# immutable — managed by Inframan, do not edit") != 4 {
		t.Errorf("each section's application and namespace are not marked immutable")
	}

	app := m.Applications[slug]
	if names := serviceNames(app); !slices.Equal(names, []string{"api", "web"}) {
		t.Fatalf("the app's services are %v", names)
	}
	db, ok := app.AppStore[slug+"-db"]
	if !ok || db.App != "postgres" || len(app.AppStore) != 1 {
		t.Fatalf("the appstore is %+v", app.AppStore)
	}
	api, web := app.Services["api"], app.Services["web"]
	if api.Type != "web" || api.Path != "backend" || api.Port != 8080 || api.AutoDomain || api.Build.Dockerfile != "./Dockerfile" {
		t.Errorf("api is %+v", api)
	}
	if api.Connections["DATABASE_URL"] != "postgres/"+slug+"-db" {
		t.Errorf("api's connections are %v", api.Connections)
	}
	if api.Env["RAK_KIT_URL"] != kitURL || api.Env["RAK_KIT_KEY"] != kitKey || len(api.Env) != 2 {
		t.Errorf("api's env is %v", api.Env)
	}
	if web.Type != "web" || web.Path != "frontend" || !web.AutoDomain || web.Connections["API_URL"] != "service/"+slug+"/api" {
		t.Errorf("web is %+v", web)
	}

	builder := m.Applications[builderApp]
	if names := serviceNames(builder); !slices.Equal(names, []string{"builder"}) {
		t.Fatalf("the builder's application holds %v", names)
	}
	if len(builder.AppStore) != 0 {
		t.Errorf("the builder's application installs %+v: it waits for nothing", builder.AppStore)
	}
	b := builder.Services["builder"]
	if b.Type != "agent" || b.Agent == nil || b.Agent.Run != "on_demand" || !b.Agent.Repository || b.Agent.Model != "anthropic/claude-opus-5-5" {
		t.Fatalf("the builder is %+v", b)
	}
	for _, host := range []string{"registry.npmjs.org", "proxy.golang.org", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com"} {
		if !slices.Contains(b.Agent.Egress, host) {
			t.Errorf("the builder cannot reach %s", host)
		}
	}
	prompt := strings.Join(strings.Fields(b.Agent.Prompt), " ")
	if len(b.Agent.Prompt) > 16<<10 {
		t.Errorf("the builder's prompt is %d bytes; an agent's is 16 KiB at most", len(b.Agent.Prompt))
	}
	for _, want := range []string{
		// The spec's sections, as the planner writes them.
		"Overview", "Users", "Pages", "Data", "Admin", "Look and feel", "Sample content", "Out of scope", "Steps",
		"/workspace/SPEC.md", "CHANGES.md", "Never delete, move or rewrite SPEC.md or CHANGES.md",
		"First build:", "Step:", "Change:", "Fix:", "## What changed", "open_pull_request",
		// The starter, extended.
		"extend it, and never start over", "Build only the step the input names", "Keep step 1 small and fast",
		// The design skills, before the first UI edit, and the detector after.
		".rak/skills/frontend-design/SKILL.md", ".rak/skills/impeccable/SKILL.md", "reference/craft-floor.md",
		"DESIGN.md, PRODUCT.md and design/home.html", "follows design/home.html",
		"sh /tmp/tc.sh sh .rak/skills/impeccable/scripts/impeccable detect frontend/src",
		// RAK Kit, and no sign-in or uploads of the app's own.
		"internal/rakkit", "src/rak/", "Never build sign-in or uploads of your own", "never store a password",
		"RAK_KIT_URL and RAK_KIT_KEY",
		// The toolchain and the gates.
		"/tmp/tc.sh", "node-v22.23.5-linux-x64-musl", "go1.26.11.linux-amd64", "/workspace/.toolchain",
		"`go vet ./...`", "`go test ./...`", "`npm test`", "`npm run build`", "API_URL: service/" + slug + "/api",
		// The file's two applications: the app's services in its section,
		// the builder's own section never changed.
		"two Inframan applications under `applications:`", "The app is the `" + slug + "` section",
		"This builder is the `" + builderApp + "` section, alone: never change that section",
		"Keep the `applications:` structure",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the builder's prompt does not say %q", want)
		}
	}
	for _, banned := range []string{"user accounts, uploads", "Uploading photos", "already released",
		"Keep `version`, `application`, `namespace` and the `builder` service"} {
		if strings.Contains(prompt, banned) {
			t.Errorf("the builder's prompt still says %q", banned)
		}
	}
	readme := string(rendered(t)["README.md"])
	if !strings.Contains(readme, "`"+builderApp+"`") {
		t.Errorf("the README does not name the builder's section")
	}
}

// The Dockerfiles are RAK's own images' pattern.
func TestTheDockerfiles(t *testing.T) {
	out := rendered(t)
	web := string(out["frontend/Dockerfile"])
	for _, want := range []string{
		"FROM node:22-alpine AS build", "npm ci", "FROM scratch AS alpine-index",
		"FROM nginxinc/nginx-unprivileged:1.30.6-alpine@sha256:f5116ed4606f3eb015dd4a8e28cb9b351476dc0ad4bc6e9f93b19cec130cdf03",
		"--mount=from=alpine-index,target=/tmp/alpine-index apk upgrade", "USER 101", "ENV NGINX_ENVSUBST_FILTER=^API_URL$", "EXPOSE 8080",
	} {
		if !strings.Contains(web, want) {
			t.Errorf("frontend/Dockerfile does not say %q", want)
		}
	}
	api := string(out["backend/Dockerfile"])
	for _, want := range []string{"FROM golang:1.26.11-alpine AS build", "COPY go.mod go.sum ./", "CGO_ENABLED=0", "FROM gcr.io/distroless/static-debian13:nonroot", "USER 65532:65532"} {
		if !strings.Contains(api, want) {
			t.Errorf("backend/Dockerfile does not say %q", want)
		}
	}
	conf := string(out["frontend/nginx.conf.template"])
	for _, want := range []string{
		"listen 8080;", "location = /healthz", "location /api/ {\n        proxy_pass ${API_URL};", "try_files $uri $uri/ /index.html;",
		"style-src 'self' https://fonts.googleapis.com", "font-src 'self' https://fonts.gstatic.com",
		"https://images.unsplash.com", "img-src 'self' data: blob: https://images.unsplash.com https://lh3.googleusercontent.com " + kitURL + ";",
		"connect-src 'self' " + kitURL + ";", "frame-ancestors 'none'",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("nginx.conf.template does not say %q", want)
		}
	}
}

func TestTheStarterFrontendStartsNeutral(t *testing.T) {
	theme := string(rendered(t)["frontend/src/theme.css"])
	for _, prop := range []string{"--color-background", "--color-surface", "--color-text", "--color-muted", "--color-primary", "--color-accent", "--color-on-primary", "--font-heading", "--font-body"} {
		if !strings.Contains(theme, prop+":") {
			t.Errorf("theme.css has no %s", prop)
		}
	}
	if strings.Contains(theme, "@import") {
		t.Error("the starter's theme.css loads fonts: it is neutral")
	}
}

// The backend's Go is committed gofmt'd, as the module app.
func TestTheBackendIsGoFormatted(t *testing.T) {
	out := rendered(t)
	n := 0
	for name, src := range out {
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		n++
		formatted, err := format.Source(src)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if !bytes.Equal(formatted, src) {
			t.Errorf("%s is not gofmt'd", name)
		}
	}
	if n == 0 {
		t.Fatal("no Go")
	}
	if !strings.HasPrefix(string(out["backend/go.mod"]), "module app\n") {
		t.Error("the backend is not the module app")
	}
	if !strings.Contains(string(out["backend/main.go"]), "rakkit.Mount(mux, pool, rakkit.ConfigFromEnv())") {
		t.Error("main.go does not mount RAK Kit's client")
	}
}

func TestRenderRefuses(t *testing.T) {
	// A slug of 56 characters or more leaves its builder's application
	// (slug-builder) past a DNS label's 63.
	for _, bad := range []string{"", "Bakery", "-bakery", "bakery-", "ba kery", "bäkery", strings.Repeat("a", 64), strings.Repeat("a", 56)} {
		if _, err := Render(bad, vars); err == nil {
			t.Errorf("the slug %q rendered", bad)
		}
	}
	if _, err := Render(strings.Repeat("a", 55), vars); err != nil {
		t.Errorf("a slug of 55 characters, its builder's application 63: %v", err)
	}
	for name, value := range map[string]string{
		"RAK_KIT_URL": `https://kit" injected: "x`, "RAK_KIT_KEY": "rkp_a\nb", "OTHER": "a$API_URL", "lower": "x", "APP": "x",
	} {
		v := Vars{VarKitURL: kitURL, VarKitKey: kitKey, name: value}
		if _, err := Render(slug, v); err == nil {
			t.Errorf("%s=%q rendered", name, value)
		}
	}
	// Without the kit's variables, inframan.yaml names placeholders nothing
	// fills.
	if _, err := Render(slug, nil); err == nil || !strings.Contains(err.Error(), "__RAK_KIT_") {
		t.Errorf("a render with no variables: %v", err)
	}
}

func TestOnlyTemplatesAreFilled(t *testing.T) {
	fsys := fstest.MapFS{
		"files/a.txt.tmpl":   {Data: []byte("app __APP__ at __RAK_KIT_URL__\n")},
		"files/vendored.md":  {Data: []byte("say __APP__ and __ANYTHING__ as written\n")},
		"files/x/y.go.tmpl":  {Data: []byte("package y\n")},
		"files/.dot/z.json":  {Data: []byte(`{"__APP__": 1}`)},
		"files/sub/key.tmpl": {Data: []byte("__RAK_KIT_KEY__")},
	}
	out, err := render(fsys, "files", "bakery", Vars{VarKitURL: "https://kit.example", VarKitKey: "rkp_bakery___APP___x"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"a.txt":       "app bakery at https://kit.example\n",
		"vendored.md": "say __APP__ and __ANYTHING__ as written\n",
		"x/y.go":      "package y\n",
		".dot/z.json": `{"__APP__": 1}`,
		// A value is put in once, as it is, even where it looks like a
		// placeholder.
		"sub/key": "rkp_bakery___APP___x",
	}
	if len(out) != len(want) {
		t.Fatalf("rendered %v", out)
	}
	for name, content := range want {
		if string(out[name]) != content {
			t.Errorf("%s is %q, want %q", name, out[name], content)
		}
	}
	fsys["files/b.conf.tmpl"] = &fstest.MapFile{Data: []byte("__NOT_A_VAR__\n")}
	if _, err := render(fsys, "files", "bakery", Vars{VarKitURL: "https://kit.example", VarKitKey: "k"}); err == nil || !strings.Contains(err.Error(), "__NOT_A_VAR__") {
		t.Errorf("a placeholder no variable fills: %v", err)
	}
}

// writeOut writes the rendered files into a directory of their own.
func writeOut(t *testing.T, out map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range out {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func run(t *testing.T, dir string, env []string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	outb, err := cmd.CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(outb)), "\n")
		if len(lines) > 40 {
			lines = lines[len(lines)-40:]
		}
		t.Fatalf("%s %s in %s: %v\n%s", name, strings.Join(args, " "), filepath.Base(dir), err, strings.Join(lines, "\n"))
	}
}

// The starter app, as a new repository holds it, builds and passes its tests:
// npm ci, npm run build and npm test in frontend/, go vet and go test in
// backend/. It needs npm and Go, and npm's registry and Go's proxy (or their
// caches); go test -short, or RAK_TEST_SKIP_STARTER set, leaves it out.
func TestTheStarterAppBuildsAndPasses(t *testing.T) {
	if testing.Short() || os.Getenv("RAK_TEST_SKIP_STARTER") != "" {
		t.Skip("-short or RAK_TEST_SKIP_STARTER: the starter's builds are left out")
	}
	dir := writeOut(t, rendered(t))
	t.Run("frontend", func(t *testing.T) {
		if _, err := exec.LookPath("npm"); err != nil {
			t.Skip("no npm")
		}
		front := filepath.Join(dir, "frontend")
		quiet := []string{"npm_config_fund=false", "npm_config_audit=false", "npm_config_update_notifier=false"}
		run(t, front, quiet, "npm", "ci")
		run(t, front, quiet, "npm", "run", "build")
		run(t, front, quiet, "npm", "test")
		html, err := os.ReadFile(filepath.Join(front, "dist", "index.html"))
		if err != nil || !regexp.MustCompile(`/assets/index-[A-Za-z0-9_-]+\.js`).Match(html) {
			t.Fatalf("the build's page: %v\n%s", err, html)
		}
	})
	t.Run("backend", func(t *testing.T) {
		goBin, err := exec.LookPath("go")
		if err != nil {
			t.Skip("no go")
		}
		back := filepath.Join(dir, "backend")
		env := []string{"GOWORK=off", "GOFLAGS=-mod=readonly", "CGO_ENABLED=0"}
		run(t, back, env, goBin, "vet", "./...")
		run(t, back, env, goBin, "test", "./...")
		run(t, back, env, goBin, "build", "-o", filepath.Join(t.TempDir(), "app"), ".")
	})
}
