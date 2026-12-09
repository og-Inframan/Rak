package template

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	slug   = "sunrise-bakery"
	kitURL = "https://kit-rak.prod-f498af8b.alpha.inframan.live"
	kitKey = "rkp_sunrise-bakery_AbCd-ef_GhIjKlMnOpQrStUvWxYz0123"
	// rakOrigin is RAK's own, which may frame the app's pages.
	rakOrigin = "https://rak.inframan.live"
)

var vars = Vars{VarKitURL: kitURL, VarKitKey: kitKey, VarRAKOrigin: rakOrigin}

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
		"frontend/Dockerfile", "frontend/nginx.conf", "frontend/src/main.jsx", "frontend/src/App.jsx", "frontend/src/content.js",
		"frontend/src/theme.css", "frontend/src/lib/api.js", "frontend/src/components/States.jsx", "frontend/src/pages/Home.jsx",
		"backend/go.mod", "backend/go.sum", "backend/main.go", "backend/app.go", "backend/.gitignore", "Dockerfile", ".dockerignore",
		"backend/internal/web/web.go", "backend/internal/web/site/.keep",
		"backend/internal/admin/admin.go", "backend/internal/db/db.go", "backend/internal/httpx/httpx.go",
		"backend/internal/rakkit/rakkit.go", "frontend/src/components/AdminGate.jsx", ".rak/platform.md",
		".rak/skills/frontend-design/SKILL.md", ".rak/skills/frontend-design/LICENSE.txt",
		".rak/skills/impeccable/SKILL.md", ".rak/skills/impeccable/LICENSE", ".rak/skills/impeccable/NOTICE.md",
		".rak/skills/impeccable/reference/craft-floor.md", ".rak/skills/impeccable/scripts/impeccable",
		".rak/skills/impeccable/scripts/VERSION", ".rak/skills/impeccable/scripts/engine-checksums.txt",
		".rak/skills/landing-page-design/SKILL.md", ".rak/skills/landing-page-design/LICENSE",
		".rak/skills/landing-page-design/NOTICE.md",
		".rak/tc.sh", ".rak/map.sh", ".rak/admin-routes.sh", ".impeccable/config.json",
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
	// The builders read the skill down to its Commands, a third of it:
	// what comes after is the commands and playbooks a build does not run.
	before, _, found := strings.Cut(skill, "\n## Commands\n")
	if !found || !strings.Contains(before, "\n## Setup\n") || !strings.Contains(before, "\n## How to design\n") ||
		!strings.Contains(before, "\n## Modes\n") || len(before) > 8000 {
		t.Errorf("Impeccable's SKILL.md is not Setup, How to design and Modes before its ## Commands (%d bytes before it)", len(before))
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
	// Elaya's landing-page-design, the skill a landing page is designed
	// with: its one file as published, under the MIT License, whose notice
	// it keeps beside it.
	landing := string(out[".rak/skills/landing-page-design/SKILL.md"])
	if !strings.HasPrefix(landing, "---\nname: landing-page-design\n") || !strings.Contains(landing, "# PART A — Strategy and structure") ||
		!strings.Contains(landing, "## B11. Tagline reveal section (mandatory)") || strings.Contains(landing, "Changed by RAK") {
		t.Error("landing-page-design's SKILL.md is not the skill as published")
	}
	if sum := sha256.Sum256(out[".rak/skills/landing-page-design/SKILL.md"]); hex.EncodeToString(sum[:]) !=
		"0c0ad9323121c0cc4f52b637f64a3a446016f065ae9ebf012dab210559f03d5f" {
		t.Error("landing-page-design's SKILL.md is not the one its NOTICE.md names")
	}
	if l := string(out[".rak/skills/landing-page-design/LICENSE"]); !strings.HasPrefix(l, "MIT License\n\nCopyright (c) 2026 Elaya\n") ||
		!strings.Contains(l, "The above copyright notice and this permission notice shall be included") {
		t.Error("landing-page-design's LICENSE is not its MIT License")
	}
	if n := string(out[".rak/skills/landing-page-design/NOTICE.md"]); !strings.Contains(n, "https://github.com/elayadesign/ai-design-skills") ||
		!strings.Contains(n, "456d9e0d3e2d84c748bb143c6ca3d90c45e16213") || !strings.Contains(n, "**Original license:** MIT") {
		t.Error("landing-page-design's NOTICE.md does not say where it is from")
	}

	// The planners read the skills as their knowledge, which an agent holds
	// to 1,000 files and 8 MiB in all, every one of them text.
	files := 0
	for name, b := range out {
		if !strings.HasPrefix(name, ".rak/skills/") {
			continue
		}
		files++
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			t.Errorf("%s is not text, and a planner's knowledge is text alone", name)
		}
	}
	if files > 1000 || size > 8<<20 {
		t.Errorf("the skills are %d files and %d bytes: more than a planner's knowledge holds", files, size)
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
			Method     string   `yaml:"method"`
			Dockerfile string   `yaml:"dockerfile"`
			WatchPaths []string `yaml:"watch_paths"`
		} `yaml:"build"`
		Agent *struct {
			Run        string   `yaml:"run"`
			Model      string   `yaml:"model"`
			Effort     string   `yaml:"effort"`
			Repository bool     `yaml:"repository"`
			Tools      []string `yaml:"tools"`
			Egress     []string `yaml:"egress"`
			MCP        []struct {
				Name           string   `yaml:"name"`
				Target         string   `yaml:"target"`
				Tools          []string `yaml:"tools"`
				Secret         string   `yaml:"secret"`
				TimeoutSeconds int      `yaml:"timeout_seconds"`
			} `yaml:"mcp"`
			Budget struct {
				Run   string `yaml:"run"`
				Month string `yaml:"month"`
			} `yaml:"budget"`
			TimeoutMinutes int `yaml:"timeout_minutes"`
			MaxTurns       int `yaml:"max_turns"`
			Limits         struct {
				CompactAt int `yaml:"compact_at"`
			} `yaml:"limits"`
			Prompt string `yaml:"prompt"`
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

// The file is two applications: the app (its one service, web, the
// frontend alone until a step needs the server) under the project's slug,
// and the builder alone under BuilderApplication of it, so the builder's
// release waits for nothing of the app's.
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
	// Each section's name is its key, as create_application is given it.
	// The app deploys into a namespace of its own name; the builders into
	// RAK's, beside the MCP server they call (an agent calls a service's
	// server in its own namespace alone).
	for name, s := range m.Applications {
		if s.Application != name {
			t.Errorf("the section %s is the application %s", name, s.Application)
		}
	}
	if ns := m.Applications[slug].Namespace; ns != slug {
		t.Errorf("the app deploys into %s", ns)
	}
	if ns := m.Applications[builderApp].Namespace; BuilderNamespace != "rak" || ns != BuilderNamespace {
		t.Errorf("the builders deploy into %s, not RAK's namespace", ns)
	}
	if strings.Count(string(raw), "# immutable — managed by Inframan, do not edit") != 4 {
		t.Errorf("each section's application and namespace are not marked immutable")
	}

	// The app, the frontend alone (TestTheTemplatesAppIsTheFrontendAlone).
	if names := serviceNames(m.Applications[slug]); !slices.Equal(names, []string{"web"}) {
		t.Fatalf("the app's services are %v", names)
	}

	builders := m.Applications[builderApp]
	first, steps := BuilderAgent(slug), StepsAgent(slug)
	if names := serviceNames(builders); !slices.Equal(names, []string{first, steps}) {
		t.Fatalf("the builder's application holds %v", names)
	}
	if len(builders.AppStore) != 0 {
		t.Errorf("the builder's application installs %+v: it waits for nothing", builders.AppStore)
	}
	// Step 1 on the first builder, at medium effort; every later step,
	// change and fix on the steps builder, its model the Prod connection's.
	// Both are Sonnet: RAK keeps Opus for UI design, the designer's.
	for _, a := range []struct {
		name, model, run, month string
		timeout, turns          int
	}{
		{first, "anthropic/claude-sonnet-5-5", "$8", "$40", 60, 200},
		{steps, "anthropic/claude-sonnet-5-5", "$20", "$40", 60, 400},
	} {
		b := builders.Services[a.name]
		if b.Type != "agent" || b.Agent == nil || b.Agent.Run != "on_demand" || !b.Agent.Repository {
			t.Fatalf("%s is %+v", a.name, b)
		}
		ag := b.Agent
		if ag.Model != a.model || ag.Effort != "medium" {
			t.Errorf("%s runs %s at %s effort", a.name, ag.Model, ag.Effort)
		}
		if ag.Budget.Run != a.run || ag.Budget.Month != a.month || ag.TimeoutMinutes != a.timeout || ag.MaxTurns != a.turns {
			t.Errorf("%s's limits are %+v, %d minutes, %d turns", a.name, ag.Budget, ag.TimeoutMinutes, ag.MaxTurns)
		}
		if want := []string{"read", "grep", "glob", "edit", "write", "bash", "todo"}; !slices.Equal(ag.Tools, want) {
			t.Errorf("%s's tools are %v", a.name, ag.Tools)
		}
		for _, host := range []string{"registry.npmjs.org", "proxy.golang.org", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com"} {
			if !slices.Contains(ag.Egress, host) {
				t.Errorf("%s cannot reach %s", a.name, host)
			}
		}
		// RAK's MCP server, as RAK's planner calls it, its token the
		// gateway's to send: rak_next_task, and the engine's check and
		// client, which RAK lists only to an engine app's builders.
		if len(ag.MCP) != 1 {
			t.Fatalf("%s names %d MCP servers", a.name, len(ag.MCP))
		}
		mcp := ag.MCP[0]
		if mcp.Name != "rak" || mcp.Target != "service/rak/mcp" || !slices.Equal(mcp.Tools, []string{"next_task", "check_app_yaml", "engine_client", "engine_binary"}) ||
			mcp.Secret != "rak-mcp-token" || mcp.TimeoutSeconds < 300 || mcp.TimeoutSeconds > 1800 {
			t.Errorf("%s's MCP server is %+v", a.name, mcp)
		}
		// Every model call of a run carries the prompt, so it is 7,300
		// bytes at most, what only some tasks need in .rak/guide.md (an
		// agent's inline prompt may be 16 KiB): 7,000 before a restart's rule,
		// the task's id and the engine in the run (docs/plans/haiku-checker.md).
		if n := len(ag.Prompt); n > 7300 {
			t.Errorf("%s's prompt is %d bytes, over 7,300: move what only some tasks need to .rak/guide.md", a.name, n)
		}
		// It compacts later than Inframan's 64,000 tokens, which a builder
		// paid for in files read again.
		if ag.Limits.CompactAt != compactAt(a.name) {
			t.Errorf("%s compacts at %d tokens", a.name, ag.Limits.CompactAt)
		}
	}

	shared := []string{
		// The spec's sections, as the planner writes them.
		"Overview", "Users", "Rules for the whole app", "Pages", "Data", "Admin", "Look and feel", "Sample content",
		"Out of scope (build none of it)", "Kind and Steps",
		"/workspace/SPEC.md", "Never delete, move or rewrite SPEC.md or CHANGES.md", "## What changed", "open_pull_request",
		"rak_next_task with {\"published\": {\"task_id\": \"<its id>\", \"pr\": <its number>",
		// A fix or a reported bug reproduced in the run, on the engine.
		"`sh .rak/engine.sh` runs the app in your run, signed in as test people",
		"reproduce a fix or a reported bug there first, show it passes after",
		// The starter, extended, its frame (the shell, the words in every
		// language, the states) the guide's to say.
		"never start over or replace its structure", "Read .rak/frontend.md before your first UI edit",
		// The detector after UI changes, through the toolchain, which says
		// each rule's fix once; what to keep of its findings is the guide's.
		"run Impeccable's detector, `sh .rak/tc.sh detect`, until it finds nothing",
		"read .rak/guide.md's Design before you keep a finding", "theme.css's custom properties",
		// RAK Kit, for sign-in and photos.
		"RAK Kit gives Google sign-in", "one-time code by SMS", "photo uploads", "internal/rakkit", "src/rak/",
		"RAK_KIT_URL and RAK_KIT_KEY", "(it needs the server)",
		// What there is not, what runs at once, and where packages come from.
		"There is no outside service and no key of the customer's own", ".rak/platform.md", "two replicas",
		"npm's registry and Go's module proxy", "never fetch, clone or open another app's repository",
		// The admin page, as the guide says it; its PIN and staff in env.
		"Admin, unless SPEC.md's Admin section says None: read .rak/guide.md's Admin first",
		"web's ADMIN_PIN setting", "ADMIN_STAFF, never into the code",
		// The backend's ways, the guide's to say.
		"read .rak/guide.md's The backend",
		// The toolchain and the gates.
		"through .rak/tc.sh from /workspace", "`sh .rak/tc.sh setup`", "no python3 and no perl", "stops after 2 minutes",
		"600000", "Keep every test that passes passing", "run only the tests of what you changed", "not static text or markup",
		// The gates in one command, which knows them (`npm test` and `npm run
		// build`; with a Go server `go vet`, `go build` and `go test`; the
		// detector: TestTheToolchainChecksEveryGateInALine), and a test while
		// working run quietly: what failed, the rest in a log.
		"give setup, check and a full test run 600000", "run every gate once with `sh .rak/tc.sh check`",
		"and fix what fails", "through `sh .rak/tc.sh quiet <command>` (its log in .toolchain/logs/)",
		// Reading: the code map first, by line ranges, each file once, and a
		// command's output short of what the harness cuts.
		"## Reading", "Start each task with `sh .rak/map.sh`", "by those ranges", "several in one command",
		"never cat several whole files at once", "it is still in context unless the harness compacted it",
		"never reread a file you just wrote", "(the edit tool, or sed), never rewrite it whole",
		"keep a command's output under 300 lines: only its last 300 reach you",
		"unless the harness compacted it (then reread only what your next edit needs)",
		// One service, the frontend alone until a step needs the server,
		// which RAK declares; the database the app is given, and no other.
		"## The app's server", "never add a service", "path: frontend", "src/content.js",
		"RAK makes web the app's one server", "The Dockerfile at the root builds the app as one server",
		"never change web's `path`, `build` or `connections`", "use it and nothing else",
		"never make, drop or change a database or a role", "web watches only what it builds from (`watch_paths`)",
		// An app whose server is rak-engine: app.yaml is the whole backend,
		// checked before every commit, the UI calling only the client made
		// from it, and the admin the engine's.
		"With backend/app.yaml, rak-engine runs that file as the whole backend",
		"read .rak/guide.md's The engine first", "rak_check_app_yaml before every commit",
		"call the server only through src/rak/engine.ts",
		"route no page at or under /admin (owner pages go in /owner/)",
		"Else build the step's data in the Go backend",
		// A step of the frontend alone never builds or tests the backend.
		"`sh .rak/tc.sh setup frontend`, which leaves Go out",
		"(`check frontend` for a step of the frontend alone, which never builds or tests backend/)",
		// The file's two applications: the app's services in its section,
		// the builders' own section never changed.
		"two applications under `applications:`", "the app is the `" + slug + "` section, read only it",
		"the builders are the `" + builderApp + "` section, never change it", "Add no section and no service",
		"read .rak/guide.md's inframan.yaml before you change the file",
	}
	for _, a := range []struct {
		name  string
		wants []string
	}{
		{first, []string{"You are RAK's first builder", "Build step 1 of 4: …", "Keep step 1 small and fast",
			// The skills read whole, the notes written for the later steps:
			// a web app's Impeccable, a landing page's landing-page-design.
			".rak/skills/frontend-design/SKILL.md", ".rak/skills/impeccable/SKILL.md", "reference/craft-floor.md",
			// Impeccable's skill down to its commands, none of its playbooks:
			// SPEC.md, DESIGN.md and design/home.html have chosen for them.
			"SKILL.md to its `## Commands` (no playbook: the brief, world and comp are chosen)",
			"SPEC.md's Kind says what the app is (a SPEC.md with none is a web app)",
			"for a landing page, .rak/skills/landing-page-design/SKILL.md, which DESIGN.md adapts",
			"DESIGN.md, PRODUCT.md and design/home.html", "follows design/home.html", "impeccable context",
			"Write /workspace/.rak/design-notes.md as part of step 1", "4 KB at most",
			"as .rak/guide.md's Design notes says", "a code map", "Set APP_NAME and LANGUAGES in frontend/src/app.js from SPEC.md",
			`titled "Step 1: <what it built>"`, "it answers done"}},
		{steps, []string{"You are RAK's steps builder", "## Your run: a loop", "This run builds steps 2 to 4",
			`"Step N: <what it built>"`, `"Change: <what>"`, `"Fix step N: <what>"`,
			// Several steps in one pull request, and a task that needed none.
			`"Steps 3-5: <what>": RAK marks them live`, `{"published": {"task_id": "<its id>", "none": "<why, in a line>"}}`,
			"After any restart, first call rak_next_task with {}: it answers the task RAK is at",
			"A fix always has a pull request",
			"`step`, `change`, `fix`", "`wait`", "`done`", "Repeat until it answers done",
			// The notes, in place of the skills.
			"read .rak/design-notes.md", "DESIGN.md and design/home.html", "Do not read .rak/skills/ whole",
			".rak/guide.md's Design says what to open", "add its line to design-notes.md", "to its code map",
			"moves data the frontend kept in its own files to the backend", "CHANGES.md lists the changes since",
			"(on a landing page, as SPEC.md's Kind says, .rak/skills/landing-page-design/SKILL.md)",
			"SKILL.md to its `## Commands` and its reference/craft-floor.md once",
			"Never reinstall"}},
	} {
		prompt := strings.Join(strings.Fields(builders.Services[a.name].Agent.Prompt), " ")
		for _, want := range append(append([]string{}, shared...), a.wants...) {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s's prompt does not say %q", a.name, want)
			}
		}
		for _, banned := range []string{"user accounts, uploads", "Uploading photos", "already released",
			"Keep `version`, `application`, `namespace` and the `builder` service", "This builder is the",
			"for small businesses", "Never build sign-in or uploads of your own",
			// The toolchain is committed, never written by the run.
			"/tmp/tc.sh", "write this to",
			// A test's or a build's output is the toolchain's to cut, and the
			// detector is run through it.
			"tail -30", "detect frontend/src"} {
			if strings.Contains(prompt, banned) {
				t.Errorf("%s's prompt still says %q", a.name, banned)
			}
		}
	}
	stepsPrompt := strings.Join(strings.Fields(builders.Services[steps].Agent.Prompt), " ")
	for _, banned := range []string{".rak/skills/frontend-design/SKILL.md", "impeccable context", "Keep step 1 small"} {
		if strings.Contains(stepsPrompt, banned) {
			t.Errorf("the steps builder's prompt says %q: it reads the design notes", banned)
		}
	}
	readme := string(rendered(t)["README.md"])
	if !strings.Contains(readme, "`"+builderApp+"`") {
		t.Errorf("the README does not name the builder's section")
	}
}

// .rak/tc.sh, the builders' toolchain: Node and Go of the versions the
// starter is built with, from hosts both builders may reach, its output quiet,
// and a setup that installs what is locked.
func TestTheToolchainScript(t *testing.T) {
	tc := string(rendered(t)[".rak/tc.sh"])
	for _, want := range []string{
		"#!/bin/sh", "set -eu", "T=$W/.toolchain",
		"https://unofficial-builds.nodejs.org/download/release/v22.23.5/node-v22.23.5-linux-x64-musl.tar.gz",
		"https://dl.google.com/go/go1.26.11.linux-amd64.tar.gz",
		"GOTOOLCHAIN=local", "CGO_ENABLED=0", "IMPECCABLE_HOME=", "IMPECCABLE_NO_TELEMETRY=1",
		"NO_COLOR=1", "FORCE_COLOR=0", "CI=1", "DEBUG_PRINT_LIMIT=",
		`if [ "${1:-}" = setup ]; then`, "npm ci", "go mod download", `exec "$@"`,
		// `setup frontend` downloads Node alone, for a step of the frontend
		// alone.
		"sh .rak/tc.sh setup frontend", `"setup frontend" | "check frontend") go_too=0`,
		`[ "$go_too" = 0 ] || [ -x "$T/go/bin/go" ] || curl`,
		// Testing Library's DOM dumps uncoloured: it reads COLORS, not NO_COLOR.
		"COLORS=false",
		// The gates in one command, the detector, and a command quietly, each
		// output whole in a log of the workspace's (TestTheToolchainChecks).
		"sh .rak/tc.sh check", "sh .rak/tc.sh detect", "sh .rak/tc.sh quiet", "LOGS=$T/logs",
	} {
		if !strings.Contains(tc, want) {
			t.Errorf(".rak/tc.sh does not say %q", want)
		}
	}
	// The versions the starter builds with: its Dockerfiles' and go.mod's.
	out := rendered(t)
	if goMod := string(out["backend/go.mod"]); !strings.Contains(goMod, "go 1.26") {
		t.Errorf("the starter's go.mod is not Go 1.26:\n%s", goMod)
	}
	// Every host the script downloads from is one each builder may reach.
	var m manifest
	if err := yaml.Unmarshal(out["inframan.yaml"], &m); err != nil {
		t.Fatal(err)
	}
	hosts := regexp.MustCompile(`https://([a-z0-9.-]+)/`).FindAllStringSubmatch(tc, -1)
	if len(hosts) != 2 {
		t.Fatalf("the script downloads from %v", hosts)
	}
	builders := m.Applications[BuilderApplication(slug)]
	for _, agent := range []string{BuilderAgent(slug), StepsAgent(slug)} {
		for _, h := range hosts {
			if !slices.Contains(builders.Services[agent].Agent.Egress, h[1]) {
				t.Errorf("%s cannot reach %s, which .rak/tc.sh downloads from", agent, h[1])
			}
		}
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		dir := writeOut(t, map[string][]byte{"tc.sh": out[".rak/tc.sh"]})
		run(t, dir, nil, sh, "-n", "tc.sh")
	}
}

// The passages both prompts share, word for word: the app's server, RAK
// Kit, what SPEC.md becomes, and how the staff get into the admin page. In every shape: a
// shape changes no prompt.
func TestBothPromptsKeepTheSharedPassagesAlike(t *testing.T) {
	for _, shape := range allShapes {
		var m manifest
		if err := yaml.Unmarshal(renderedIn(t, shape)["inframan.yaml"], &m); err != nil {
			t.Fatal(err)
		}
		b := m.Applications[BuilderApplication(slug)]
		passage := func(prompt string) string {
			start, end := strings.Index(prompt, "## The app's server"), strings.Index(prompt, "## Design\n")
			if start < 0 || end < start {
				t.Fatalf("%s: a prompt has no passage from the app's server to Design", shape)
			}
			return prompt[start:end]
		}
		first, steps := passage(b.Services[BuilderAgent(slug)].Agent.Prompt), passage(b.Services[StepsAgent(slug)].Agent.Prompt)
		if first != steps {
			t.Errorf("%s: the two prompts' passages differ:\n%s\n---\n%s", shape, first, steps)
		}
		for _, want := range []string{"## What SPEC.md becomes", "Admin, unless SPEC.md's Admin section says None", "web's ADMIN_PIN setting", "ADMIN_STAFF", "## The app's server"} {
			if !strings.Contains(first, want) {
				t.Errorf("%s: the passages do not say %q", shape, want)
			}
		}
	}
}

// Each agent's name reads back as the app it builds.
func TestAgentNamesReadBack(t *testing.T) {
	for _, app := range []string{slug, "builder-x", "steps-x", "a"} {
		if got, stepsAgent, ok := AgentOf(BuilderAgent(app)); !ok || stepsAgent || got != app {
			t.Errorf("%s reads back as %q, %v, %v", BuilderAgent(app), got, stepsAgent, ok)
		}
		if got, stepsAgent, ok := AgentOf(StepsAgent(app)); !ok || !stepsAgent || got != app {
			t.Errorf("%s reads back as %q, %v, %v", StepsAgent(app), got, stepsAgent, ok)
		}
	}
	for _, bad := range []string{"builder", "planner", "builder-", "steps-", "steps-Bad", "api"} {
		if _, _, ok := AgentOf(bad); ok {
			t.Errorf("%s reads as a builder", bad)
		}
	}
}

// What the prompt says the starter has, it has, and the starter's own docs
// say the rest, where the builder reads them as it opens the code.
func TestThePromptPointsAtWhatTheStarterHas(t *testing.T) {
	out := rendered(t)
	has := func(path string) bool {
		for name := range out {
			if name == path || strings.HasPrefix(name, strings.TrimSuffix(path, "/")+"/") {
				return true
			}
		}
		return false
	}
	for _, path := range []string{
		".rak/platform.md", "frontend/src/components/AdminGate.jsx", "frontend/src/rak/", "backend/internal/rakkit/",
		"backend/internal/admin/",
	} {
		if !has(path) {
			t.Errorf("the prompt names %s, which the starter does not have", path)
		}
	}
	// The package's doc, as one line of words.
	var doc []string
	for _, l := range strings.Split(string(out["backend/internal/admin/admin.go"]), "\n") {
		if strings.HasPrefix(l, "//") {
			doc = append(doc, strings.TrimPrefix(l, "//"))
		}
	}
	admin := strings.Join(strings.Fields(strings.Join(doc, " ")), " ")
	for _, want := range []string{
		"# ADMIN_STAFF", `" (owner)"`, "Indian mobile number", "whatever its case", "is refused at start",
		"Wrap every admin route in Require", "what only an owner may do in RequireOwner", "# GET /api/admin/check",
		"answers 204 to the right one", `200 {"access": "sign-in", "owner", "user"}`, `401 (code "signed_out")`,
		`403 ("not_staff")`, `403 ("not_owner")`, "frontend/src/components/AdminGate.jsx",
	} {
		if !strings.Contains(admin, want) {
			t.Errorf("internal/admin's doc does not say %q", want)
		}
	}
	gate := string(out["frontend/src/components/AdminGate.jsx"])
	for _, want := range []string{"/admin/check", "setAdminPIN", "GoogleButton", "PhoneSignIn", "signOut", "useAdmin"} {
		if !strings.Contains(gate, want) {
			t.Errorf("AdminGate.jsx does not use %s", want)
		}
	}
	if !strings.Contains(string(out["backend/internal/rakkit/doc.go"]), "ADMIN_STAFF") {
		t.Error("rakkit's doc does not say the staff sign in through internal/admin")
	}
}

// .rak/platform.md says what the starter's code does: a number it gives that
// the code no longer holds would lead the builder wrong.
func TestThePlatformNotesAgreeWithTheStarter(t *testing.T) {
	out := rendered(t)
	server, _, err := ApplyBackend(out["inframan.yaml"], slug, Backend{Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	out["inframan.yaml, once the app is one server"] = server
	notes := strings.Join(strings.Fields(string(out[".rak/platform.md"])), " ")
	for _, c := range []struct{ fact, file, code string }{
		{"7352001 is the migrations'", "backend/internal/db/db.go", "lockKey = 7_352_001"},
		{"The pool is 4 a process", "backend/internal/db/db.go", "const MaxConns = 4"},
		{"WriteTimeout is 60 seconds", "backend/main.go", "WriteTimeout:      60 * time.Second"},
		{"A database of the app's own on a Postgres shared with other apps", "inframan.yaml, once the app is one server",
			"      " + slug + "-db:\n        app: postgres\n\n"},
		{"lets the browser call only the app itself and RAK Kit", "frontend/nginx.conf", "connect-src 'self' " + kitURL + ";"},
		{"lets the browser call only the app itself and RAK Kit", "backend/internal/web/web.go", `"connect-src 'self'" + extra + "; frame-ancestors`},
		{"backend/internal/web", "backend/main.go", `mux.Handle("/", web.Pages(site))`},
	} {
		if !strings.Contains(notes, c.fact) {
			t.Errorf(".rak/platform.md does not say %q", c.fact)
		}
		if !strings.Contains(string(out[c.file]), c.code) {
			t.Errorf(".rak/platform.md says %q, but %s no longer has %q", c.fact, c.file, c.code)
		}
	}
	for _, want := range []string{"advisory lock", "NOTIFY", "X-Accel-Buffering: no", "SetWriteDeadline", "The app is one service, `web`"} {
		if !strings.Contains(notes, want) {
			t.Errorf(".rak/platform.md does not say %q", want)
		}
	}
	for _, gone := range []string{"api process", "nginx closes"} {
		if strings.Contains(notes, gone) {
			t.Errorf(".rak/platform.md still says %q", gone)
		}
	}
}

// The Dockerfiles are RAK's own images' pattern: the frontend alone served
// by nginx, and the app as one server, the frontend's build in the backend.
func TestTheDockerfiles(t *testing.T) {
	out := rendered(t)
	web := string(out["frontend/Dockerfile"])
	for _, want := range []string{
		"FROM node:22-alpine AS build", "npm ci", "FROM scratch AS alpine-index",
		"FROM nginxinc/nginx-unprivileged:1.30.6-alpine@sha256:f5116ed4606f3eb015dd4a8e28cb9b351476dc0ad4bc6e9f93b19cec130cdf03",
		"--mount=from=alpine-index,target=/tmp/alpine-index apk upgrade", "USER 101",
		"COPY nginx.conf /etc/nginx/conf.d/default.conf", "EXPOSE 8080",
	} {
		if !strings.Contains(web, want) {
			t.Errorf("frontend/Dockerfile does not say %q", want)
		}
	}
	if strings.Contains(web, "ENVSUBST") || strings.Contains(web, "templates/") {
		t.Error("frontend/Dockerfile fills a template as nginx starts: nothing of it waits for a setting")
	}
	server := string(out["Dockerfile"])
	for _, want := range []string{
		"FROM node:22-alpine AS frontend", "COPY frontend/package.json frontend/package-lock.json ./", "RUN npm test && npm run build",
		"FROM golang:1.26.11-alpine AS backend", "COPY backend/go.mod backend/go.sum ./", "COPY backend/ ./",
		"COPY --from=frontend /src/dist ./internal/web/site", "CGO_ENABLED=0",
		"FROM gcr.io/distroless/static-debian13:nonroot", "USER 65532:65532", "EXPOSE 8080",
	} {
		if !strings.Contains(server, want) {
			t.Errorf("the Dockerfile does not say %q", want)
		}
	}
	if !strings.Contains(string(out["backend/internal/web/web.go"]), "//go:embed all:site") {
		t.Error("internal/web does not embed site/, where the Dockerfile copies the frontend's build")
	}
	if ignore := string(out[".dockerignore"]); !strings.Contains(ignore, "**/node_modules") || !strings.Contains(ignore, "frontend/dist") {
		t.Errorf(".dockerignore is %q", ignore)
	}
	conf := string(out["frontend/nginx.conf"])
	for _, want := range []string{
		"listen 8080;", "location = /healthz", "location /api/ {\n        default_type application/json;\n        return 404",
		"try_files $uri $uri/ /index.html;",
		"style-src 'self' https://fonts.googleapis.com", "font-src 'self' https://fonts.gstatic.com",
		"https://images.unsplash.com", "img-src 'self' data: blob: https://images.unsplash.com https://lh3.googleusercontent.com " + kitURL + ";",
		"connect-src 'self' " + kitURL + ";",
		// RAK's live view frames the app: RAK alone may.
		"frame-ancestors " + rakOrigin + ";",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("nginx.conf does not say %q", want)
		}
	}
	if web := string(out["backend/internal/web/web.go"]); !strings.Contains(web, `const RAKOrigin = "`+rakOrigin+`"`) ||
		strings.Contains(web, `"X-Frame-Options"`) {
		t.Error("the one server does not let RAK alone frame its pages")
	}
	for _, gone := range []string{"proxy_pass", "API_URL", "${"} {
		if strings.Contains(conf, gone) {
			t.Errorf("nginx.conf still says %q: it serves with nothing to fill in", gone)
		}
	}
	if strings.Contains(conf, "add_header X-Frame-Options") {
		t.Error("nginx.conf sends X-Frame-Options: frame-ancestors lets RAK frame the pages")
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
	main := string(out["backend/main.go"])
	if !strings.Contains(main, "rakkit.Mount(mux, pool, kit)") || !strings.Contains(main, "handler(app, pool, rakkit.ConfigFromEnv(), web.Site())") {
		t.Error("main.go does not mount RAK Kit's client")
	}
}

func TestRenderRefuses(t *testing.T) {
	// A slug of 49 characters or more leaves a version of its first builder
	// (builder-<slug>-v<revision>, its pods' label) past 63 characters; a
	// project's slug is 36 at most (store.MaxSlugBase and its suffix).
	for _, bad := range []string{"", "Bakery", "-bakery", "bakery-", "ba kery", "bäkery", strings.Repeat("a", 64), strings.Repeat("a", 56), strings.Repeat("a", 49)} {
		if _, err := Render(bad, vars); err == nil {
			t.Errorf("the slug %q rendered", bad)
		}
	}
	if _, err := Render(strings.Repeat("a", 48), vars); err != nil {
		t.Errorf("a slug of 48 characters, builder-<slug>-v99999 63: %v", err)
	}
	for name, value := range map[string]string{
		"RAK_KIT_URL": `https://kit" injected: "x`, "RAK_KIT_KEY": "rkp_a\nb", "OTHER": "a$API_URL", "lower": "x", "APP": "x",
	} {
		v := Vars{VarKitURL: kitURL, VarKitKey: kitKey, VarRAKOrigin: rakOrigin, name: value}
		if _, err := Render(slug, v); err == nil {
			t.Errorf("%s=%q rendered", name, value)
		}
	}
	// Without the variables, the files name placeholders nothing fills.
	if _, err := Render(slug, nil); err == nil || !strings.Contains(err.Error(), "which no variable fills") {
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
	out := rendered(t)
	// The backend is tested as a step that needs it has it: web the app's
	// one server, its settings in web's env.
	server, _, err := ApplyBackend(out["inframan.yaml"], slug, Backend{Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	out["inframan.yaml"] = server
	dir := writeOut(t, out)
	t.Run("frontend", func(t *testing.T) {
		if _, err := exec.LookPath("npm"); err != nil {
			t.Skip("no npm")
		}
		front := filepath.Join(dir, "frontend")
		quiet := []string{"npm_config_fund=false", "npm_config_audit=false", "npm_config_update_notifier=false"}
		run(t, front, quiet, "npm", "ci")
		// The lint finds no error in the starter: what a builder adds is
		// what it finds (.rak/frontend.md's The checks).
		run(t, front, quiet, "npm", "run", "lint", "--", "--quiet")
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

		// The staff's sign-in, as the builder writes it into web's env:
		// the starter's test takes a setting that reads, and refuses one that
		// does not before it is released.
		manifest := filepath.Join(dir, "inframan.yaml")
		raw, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		withStaff := func(staff string) {
			t.Helper()
			out := strings.Replace(string(raw), "          RAK_KIT_KEY:", "          ADMIN_STAFF: "+staff+"\n          RAK_KIT_KEY:", 1)
			if out == string(raw) {
				t.Fatal("inframan.yaml has no RAK_KIT_KEY to put ADMIN_STAFF beside")
			}
			if err := os.WriteFile(manifest, []byte(out), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		check := []string{"test", "-count=1", "-run", "TestTheAdminSettingsInInframanYAMLAreTaken", "."}
		withStaff(`"asha.bakes@gmail.com (owner), +91 98765 43210"`)
		run(t, back, env, goBin, check...)
		withStaff(`"Asha — asha.bakes@gmail.com (owner)"`)
		cmd := exec.Command(goBin, check...)
		cmd.Dir, cmd.Env = back, append(os.Environ(), env...)
		said, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(said), "ADMIN_STAFF") || !strings.Contains(string(said), "not an email address") {
			t.Errorf("an ADMIN_STAFF that does not read was taken (%v):\n%s", err, said)
		}
		if err := os.WriteFile(manifest, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	})
}

// compactAt is where a builder's context is compacted, in tokens: later
// than Inframan's 64,000, which a builder paid for in files read again; the
// steps builder, whose runs are longest (a move onto the engine, several
// steps), later still.
func compactAt(agent string) int {
	if strings.HasPrefix(agent, "steps-") {
		return 128000
	}
	return 96000
}
