package template

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
			"styles.css", "1-100 The app's base styles", "What every screen uses: surface muted button",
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
		if len(got) > 2500 {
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
