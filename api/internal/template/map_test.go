package template

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// mapOf is what .rak/map.sh prints in a repository of the starter with more
// files: a SPEC.md and a CHANGES.md as RAK writes them, a page with its
// route, and a handler with its route. With git, the repository is one (the
// run's checkout is); without, the script lists the files itself.
func mapOf(t *testing.T, withGit bool, more map[string]string) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	out := rendered(t)
	for name, content := range more {
		out[name] = []byte(content)
	}
	dir := writeOut(t, out)
	if withGit {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("no git")
		}
		run(t, dir, nil, "git", "init", "-q")
		run(t, dir, nil, "git", "add", "-A")
	}
	cmd := exec.Command(sh, ".rak/map.sh")
	cmd.Dir = dir
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sh .rak/map.sh: %v\n%s", err, got)
	}
	return string(got)
}

var mapFixture = map[string]string{
	"SPEC.md": "# Sunrise Bakery\n\n## Overview\nA bakery.\n- Time zone: Asia/Kolkata\n\n## Users\n- **Customers**: order cakes\n\n" +
		"## Rules for the whole app\n- Hours: 9 to 9.\n\n## Pages\n### Home (`/`)\n- **Shows:** the cakes\n\n### Order (`/order`)\n" +
		"- **Shows:** a form\n- **Does:** saves an order\n\n## Data\n### Cake\n- `name`: text, required\n\n### Order\n- `cake`: text\n\n" +
		"## Admin\nNone.\n\n## Kind\n\nA web app.\n\n## Steps\n\n1. **Browse cakes** Home (/).\n2. **Order a cake** Order (/order); Order: cake.\n",
	"CHANGES.md":                   "# Changes\n\nWhat the owner asked.\n\n## 2026-11-20\n\nShow prices.\n",
	"frontend/src/pages/Order.jsx": "import { useState } from 'react';\n\n// The order page.\nexport default function Order() {\n" + strings.Repeat("  // a line\n", 120) + "  return null;\n}\n\nfunction Total() {\n" + strings.Repeat("  // a line\n", 10) + "  return null;\n}\n",
	"frontend/src/App.jsx": "import { Route, Routes } from 'react-router-dom';\nimport Layout from './components/Layout.jsx';\nimport Home from './pages/Home.jsx';\n" +
		"import Order from './pages/Order.jsx';\nimport NotFound from './pages/NotFound.jsx';\n\n// <Route path=\"/commented\" element={<Gone />} />\n" +
		"export default function App() {\n  return (\n    <Routes>\n      <Route element={<Layout />}>\n        <Route index element={<Home />} />\n" +
		"        <Route path=\"order\" element={<Order />} />\n        <Route path=\"old\" element={<Navigate to=\"/order\" />} />\n" +
		"        <Route path=\"*\" element={<NotFound />} />\n      </Route>\n    </Routes>\n  );\n}\n",
	"backend/orders.go": "package main\n\nimport \"net/http\"\n\n// order is an order.\ntype order struct {\n\tID   int\n\tCake string\n\tQty  int\n\tNote string\n\tWhen string\n}\n\n" +
		"// placeOrder saves one.\nfunc (a *App) placeOrder(w http.ResponseWriter, r *http.Request) {\n\tif !a.ready(w) {\n\t\treturn\n\t}\n}\n\n" +
		"func (a *App) listOrders(w http.ResponseWriter, r *http.Request) {}\n\n" + "func tiny() int { return 1 }\n" +
		strings.Repeat("// filler\n", 100),
	"backend/orders_test.go": "package main\n",
}

// The code map: each part of the app a builder would otherwise open files to
// find, with its lines, in a few lines of its own.
func TestTheCodeMapSaysWhatIsWhere(t *testing.T) {
	more := map[string]string{}
	for k, v := range mapFixture {
		more[k] = v
	}
	// The routes: the starter's, and the fixture's at their handlers.
	more["backend/app.go"] = strings.Replace(string(rendered(t)["backend/app.go"]),
		"\tmux.HandleFunc(\"GET /api/health\", a.health)\n",
		"\tmux.HandleFunc(\"GET /api/health\", a.health)\n\tmux.HandleFunc(\"POST /api/orders\", a.placeOrder)\n\tmux.HandleFunc(\"GET /api/orders\", a.listOrders)\n", 1)
	for _, git := range []bool{true, false} {
		got := mapOf(t, git, more)
		for _, want := range []string{
			"Code map: name:line",
			// SPEC.md's sections, the pages and the data by their own lines.
			"SPEC.md 38:", "3-6 Overview", "7-9 Users", "10-12 Rules for the whole app", "13-20 Pages: 14-16 Home (/), 17-20 Order (/order)",
			"21-27 Data: 22-24 Cake, 25-27 Order", "28-30 Admin, 31-34 Kind, 35-38 Steps",
			"CHANGES.md 7:", "5-7 2026-11-20",
			// A handler at its routes, the second of the same path its method
			// alone; a short function left out, a struct of some length in.
			"orders.go+t 123: placeOrder:15 [POST /orders] listOrders:21 [GET] | types order:6",
			"app.go+t", "health:", "[GET /health]",
			"internal/rakkit/: RAK Kit",
			// A page at its route, a short component and a redirect left out,
			// and the small files named alone.
			"pages/Order.jsx 140: Order:4 [order] Total:128",
			"small: ./ App.jsx+t", "pages/ Home.jsx [index] NotFound.jsx [*]",
			// The stylesheet's sections and their classes.
			"styles.css", "1-132 The app's base styles", "What every screen uses: surface muted button",
			// The frame: the shell's styles in a section of their own, the
			// words table and the routes beside their tests.
			"The shell (Layout.jsx): app", "i18n/words.js+t", "routes.jsx+t",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("git %v: the map does not say %q:\n%s", git, want, got)
			}
		}
		for _, banned := range []string{"tiny", "/commented", "Gone", "[old", "skills", "node_modules", "package-lock"} {
			if strings.Contains(got, banned) {
				t.Errorf("git %v: the map says %q:\n%s", git, banned, got)
			}
		}
		// The starter's frame (the shell, its words, its states) is most of
		// what the frontend's lines name.
		if len(got) > 2600 {
			t.Errorf("git %v: the map of an app this small is %d characters:\n%s", git, len(got), got)
		}
	}
}

// The script is what a run's container can run: POSIX sh, and awk without
// gawk's extensions, as busybox's is.
func TestTheCodeMapIsPlainShell(t *testing.T) {
	raw := string(rendered(t)[".rak/map.sh"])
	for _, want := range []string{"#!/bin/sh", "set -u", "sh .rak/map.sh", "git ls-files -co --exclude-standard"} {
		if !strings.Contains(raw, want) {
			t.Errorf(".rak/map.sh does not say %q", want)
		}
	}
	for _, banned := range []string{"gensub(", "asort", "PROCINFO", "#!/bin/bash", "[[", "python", "perl", "node "} {
		if strings.Contains(raw, banned) {
			t.Errorf(".rak/map.sh uses %q", banned)
		}
	}
	for _, sh := range []string{"sh", "dash"} {
		if p, err := exec.LookPath(sh); err == nil {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "map.sh"), []byte(raw), 0o644); err != nil {
				t.Fatal(err)
			}
			run(t, dir, nil, p, "-n", "map.sh")
		}
	}
}

// .rak/guide.md holds what only some tasks need, which the builders'
// prompts leave to it: each section a prompt names is there, and says what
// the prompts said before they pointed to it.
func TestTheGuideHoldsWhatThePromptsLeaveToIt(t *testing.T) {
	out := rendered(t)
	guide := string(out[".rak/guide.md"])
	sections := map[string]string{}
	var name string
	for _, l := range strings.Split(guide, "\n") {
		if h, ok := strings.CutPrefix(l, "## "); ok {
			name = h
			continue
		}
		if name != "" {
			sections[name] += l + "\n"
		}
	}
	words := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	var m manifest
	if err := yaml.Unmarshal(out["inframan.yaml"], &m); err != nil {
		t.Fatal(err)
	}
	b := m.Applications[BuilderApplication(slug)]
	named := 0
	for _, agent := range []string{BuilderAgent(slug), StepsAgent(slug)} {
		prompt := words(b.Services[agent].Agent.Prompt)
		for _, ref := range regexp.MustCompile(`\.rak/guide\.md's ((?:The )?[A-Za-z.]+(?: notes)?)`).FindAllStringSubmatch(prompt, -1) {
			named++
			if section := strings.TrimSuffix(ref[1], "."); sections[section] == "" {
				t.Errorf("%s's prompt names .rak/guide.md's %s, which it does not have", agent, section)
			}
		}
	}
	if named < 10 {
		t.Errorf("the prompts name the guide %d times", named)
	}
	for section, wants := range map[string][]string{
		"The backend": {"relative path under /api", "throws an ApiError carrying the API's sentence", "App.Routes",
			"WriteJSON, WriteError with a sentence the page shows, ReadJSON", "CREATE TABLE IF NOT EXISTS",
			"seed Sample content only when a table is empty", "`if !a.ready(w) { return }`",
			"GET /api/health answers 200 whether or not the database is up", "reads DATABASE_URL"},
		"The engine": {"rak-engine, which runs that file, and nothing else is the backend", "Write no server code",
			".rak/engine.md is the file's whole format", "rak_check_app_yaml before every commit", "check again until it answers none",
			"frontend/src/rak/engine.ts is the typed client made from app.yaml", "run `sh .rak/client.sh`, which calls rak_engine_client with the file",
			"Never type it out or edit it by hand", "The image's build makes it again", "The UI calls the server only through it",
			"never fetch /api yourself", "/admin and every path under it are the engine's: its admin, made from app.yaml",
			"A page of the app's own there never shows", "never build admin pages or an /admin route, nor one under it (/admin/riders)",
			"plain `<a href=\"/admin\">`, never the router's Link or navigate", ".rak/engine.md's The admin",
			"never an `owner:` key on what they work through", "Build only what SPEC.md's Admin asks beyond it, as pages under /owner/ (/owner/riders)",
			"`api.me()`'s roles hold the owner's", "`sh .rak/tc.sh check` fails on such a route or link this run added",
			"a change moves those from before (the code map names them) under /owner/", "there is no Go",
			"`sh .rak/tc.sh check` runs the frontend's gates alone"},
		"Admin": {"`Access:`", "With backend/app.yaml, /admin is the engine's: build none", "web's ADMIN_PIN setting, never into the code or the frontend's build", "`a.Admin.Require`",
			"src/components/AdminGate.jsx", "GET /api/admin/check answers 204 to the right one", "ADMIN_STAFF",
			"RequireOwner", "internal/admin's package doc"},
		"inframan.yaml": {"The app is the `" + slug + "` section", "The builders are the `" + slug + "-builder` section: never change it",
			"Keep the `applications:` structure", "Never change web's `path`, `build` or `connections`",
			"Inframan sets DATABASE_URL", "Never write an address or a password into the code or the file",
			"web watches only what it builds from (`watch_paths`)"},
		"Design": {"exits 0 when it finds nothing and 2 when it finds something", "impeccable ignores add-value <rule> <value>",
			"`sh .rak/tc.sh detect`", "`sh .rak/tc.sh check`'s gates", "a rule's fix said once",
			"RAK Kit's files (frontend/src/rak/) are left out: .impeccable/config.json ignores them",
			"On a landing page, a finding against what landing-page-design asks for and DESIGN.md keeps is kept too",
			"If the detector cannot run, say so in the pull request", "DESIGN.md wins", "never the skills whole"},
		"Design notes": {"4 KB at most", "the palette", "(from landing-page-design, on a landing page)", "a code map", "sh .rak/map.sh"},
		"Icons": {"Every app has a logo of its own, never another app's", "DESIGN.md's Logos", "frontend/logos/<app>.svg",
			"no `<text>`", "inside the middle 60%", "`sh .rak/icons.sh`", "`sh .rak/icons.sh check`",
			"frontend/public/icons/<app>/", "src/rak/showSplash.jsx", "add no script that swaps icons, manifests or titles",
			"serves each app its own at its own address", "Build none of your own"},
	} {
		got := words(sections[section])
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf(".rak/guide.md's %s does not say %q", section, want)
			}
		}
	}
	// 11 KiB at most: a builder reads it by section, as a task needs one.
	if strings.Contains(guide, "__APP__") || len(guide) > 11264 {
		t.Errorf(".rak/guide.md is %d bytes, its app %v", len(guide), !strings.Contains(guide, "__APP__"))
	}
}
