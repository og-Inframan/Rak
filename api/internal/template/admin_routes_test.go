package template

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// An engine app's own pages and router links at /admin, where the engine
// answers with its admin (.rak/admin-routes.sh): the check fails on one the
// run added, names one from before and passes, and says nothing of an app
// whose server is not the engine; the code map and .rak/tc.sh check carry
// it.

// adminRepo is the template as an engine app's repository holds it, with
// more, committed: the commit a run begins from.
func adminRepo(t *testing.T, engineApp bool, more map[string]string) string {
	t.Helper()
	for _, tool := range []string{"sh", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	out := rendered(t)
	if engineApp {
		out[AppYAMLPath] = []byte("app: " + slug + "\ntimezone: Asia/Kolkata\n")
		for _, p := range GoStarterAdminDoor {
			delete(out, p)
		}
	}
	for name, content := range more {
		out[name] = []byte(content)
	}
	dir := writeOut(t, out)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "The run's checkout")
	return dir
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	run(t, dir, []string{"GIT_AUTHOR_NAME=RAK", "GIT_AUTHOR_EMAIL=rak@example.com", "GIT_COMMITTER_NAME=RAK",
		"GIT_COMMITTER_EMAIL=rak@example.com"}, "git", append([]string{"-c", "commit.gpgsign=false"}, args...)...)
}

// adminRoutes runs sh .rak/admin-routes.sh with args in dir: what it
// printed and how it exited.
func adminRoutes(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{".rak/admin-routes.sh"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("sh .rak/admin-routes.sh %v: %v", args, err)
		}
		return string(out), ee.ExitCode()
	}
	return string(out), 0
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ridersApp is an App.jsx with the owner's riders page at /admin/riders,
// linked from the menu by the router, beside what is no page at /admin: a
// plain link to the engine's admin, a comment, a route under /owner/ and one
// whose name begins with admin.
const ridersApp = `import { Link, Route, Routes, useNavigate } from 'react-router-dom';
import Layout from './components/Layout.jsx';
import Riders from './pages/Riders.jsx';

// <Route path="/admin/old" element={<Old />} />
export default function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route path="/admin/riders" element={<Riders />} />
        <Route path="/owner/riders" element={<Riders />} />
        <Route path="/administration" element={<Riders />} />
      </Route>
    </Routes>
  );
}

export function Menu() {
  const navigate = useNavigate();
  return (
    <nav>
      <Link to="/admin/riders">Riders</Link>
      <a href="/admin">Admin</a>
      <button type="button" onClick={() => navigate('/admin')}>Open</button>
    </nav>
  );
}
`

// ownerItems is a menu of objects, one of them a router link to /admin.
const ownerItems = "export const items = [\n  { to: '/owner/riders', label: 'Riders' },\n  { to: '/admin', label: 'Admin' },\n];\n"

func TestAPageAtAdminThisRunAddedFailsTheCheck(t *testing.T) {
	dir := adminRepo(t, true, nil)
	out, code := adminRoutes(t, dir, "check")
	if code != 0 || strings.TrimSpace(out) != "none of the app's own at /admin" {
		t.Fatalf("a new engine app: %d %q", code, out)
	}
	if out, code := adminRoutes(t, dir); code != 0 || out != "" {
		t.Fatalf("the list of a new engine app: %d %q", code, out)
	}

	// The run adds a page there, its router links, and a menu's: each is
	// named, and nothing that is no page there.
	write(t, dir, "frontend/src/App.jsx", ridersApp)
	write(t, dir, "frontend/src/components/menu.js", ownerItems)
	out, code = adminRoutes(t, dir, "check")
	if code != 1 {
		t.Fatalf("check exited %d:\n%s", code, out)
	}
	for _, want := range []string{
		"4 added at /admin, where they never show: the engine answers /admin and every path under it",
		"frontend/src/App.jsx:10  route /admin/riders", "frontend/src/App.jsx:22  link /admin/riders",
		"frontend/src/App.jsx:24  link /admin", "frontend/src/components/menu.js:3  link /admin",
		"under /owner/ (/owner/riders)", ".rak/engine.md's The admin", `plain <a href="/admin">`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check does not say %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{"/admin/old", "/owner/riders  ", "/administration", ":23 "} {
		if strings.Contains(out, banned) {
			t.Errorf("check says %q:\n%s", banned, out)
		}
	}
	// Committed in the run, it is still the run's own.
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "Add the riders page")
	if out, code := adminRoutes(t, dir, "check"); code != 1 || !strings.Contains(out, "4 added at /admin") {
		t.Fatalf("committed in the run: %d\n%s", code, out)
	}
	if out, _ := adminRoutes(t, dir); !strings.Contains(out, "frontend/src/App.jsx:10  route /admin/riders  (new: this run added it)") {
		t.Errorf("the list:\n%s", out)
	}
	// Moved under /owner/, it passes.
	write(t, dir, "frontend/src/App.jsx", strings.NewReplacer(`path="/admin/riders"`, `path="/owner/riders/all"`,
		`to="/admin/riders"`, `to="/owner/riders"`, `navigate('/admin')`, `navigate('/owner')`).Replace(ridersApp))
	write(t, dir, "frontend/src/components/menu.js", strings.Replace(ownerItems, "{ to: '/admin', label: 'Admin' },\n", "", 1))
	if out, code := adminRoutes(t, dir, "check"); code != 0 || strings.TrimSpace(out) != "none of the app's own at /admin" {
		t.Fatalf("moved: %d %q", code, out)
	}
}

// An app that had pages at /admin before the run is not held by them: the
// check names them and passes, the map says a change moves them, and one
// the run adds beside them fails.
func TestPagesAtAdminFromBeforeAreNamedNotFailed(t *testing.T) {
	dir := adminRepo(t, true, map[string]string{"frontend/src/App.jsx": ridersApp})
	out, code := adminRoutes(t, dir, "check")
	if code != 0 || !strings.HasPrefix(out, "none added; from before this run, never shown") ||
		!strings.Contains(out, "a change moves them under /owner/") || !strings.Contains(out, "frontend/src/App.jsx:10  route /admin/riders") {
		t.Fatalf("pages from before: %d\n%s", code, out)
	}
	out, _ = adminRoutes(t, dir, "brief")
	if !strings.HasPrefix(out, "Pages and links of the app's own at /admin: App.jsx:10 route /admin/riders, App.jsx:22 link /admin/riders, App.jsx:24 link /admin.") ||
		!strings.Contains(out, "A change moves them under /owner/ (its task says so") || strings.Count(out, "\n") != 1 {
		t.Errorf("the brief:\n%s", out)
	}
	if got := mapIn(t, dir); !strings.Contains(got, "Pages and links of the app's own at /admin: App.jsx:10 route /admin/riders") {
		t.Errorf("the code map does not name them:\n%s", got)
	}
	write(t, dir, "frontend/src/components/menu.js", ownerItems)
	out, code = adminRoutes(t, dir, "check")
	if code != 1 || !strings.HasPrefix(out, "1 added at /admin") || !strings.Contains(out, "frontend/src/components/menu.js:3  link /admin") ||
		!strings.Contains(out, "From before this run, and never shown either:") || !strings.Contains(out, "frontend/src/App.jsx:10  route /admin/riders") {
		t.Fatalf("one more beside them: %d\n%s", code, out)
	}
}

// Where the app's server is not the engine, /admin is the app's own: the
// script says nothing, and the code map no line of it.
func TestAnAppWithoutTheEngineKeepsItsAdmin(t *testing.T) {
	dir := adminRepo(t, false, map[string]string{"frontend/src/App.jsx": ridersApp})
	for _, args := range [][]string{nil, {"check"}, {"brief"}} {
		if out, code := adminRoutes(t, dir, args...); code != 0 || out != "" {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
	if got := mapIn(t, dir); strings.Contains(got, "of the app's own at /admin") {
		t.Errorf("the code map of a Go app names its pages at /admin:\n%s", got)
	}
	if out, code := adminRoutes(t, dir, "nonsense"); code != 2 || !strings.Contains(out, "usage:") {
		t.Errorf("a mode it has not: %d %q", code, out)
	}
}

// .rak/tc.sh check runs it as a gate of an engine app's frontend.
func TestTheToolchainChecksAnEngineAppsAdminRoutes(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir, stub := toolchainRepo(t)
	for _, p := range GoStarterAdminDoor {
		_ = os.Remove(filepath.Join(dir, filepath.FromSlash(p)))
	}
	if err := os.RemoveAll(filepath.Join(dir, "backend")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, AppYAMLPath, "app: "+slug+"\ntimezone: Asia/Kolkata\n")
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "-A", "frontend", "backend", ".rak")
	gitIn(t, dir, "commit", "-q", "-m", "The run's checkout")
	say(t, stub, "npm-test", vitestPassing, 0)
	say(t, stub, "npm-build", viteBuilt, 0)
	out, code := tc(t, dir, "check", "frontend")
	// The lint, the tests, the build, the admin's routes and the detector.
	if code != 0 || !strings.Contains(out, "ok    admin routes: none of the app's own at /admin\n") || !strings.Contains(out, "All 5 gates pass.") {
		t.Fatalf("check frontend exited %d:\n%s", code, out)
	}
	write(t, dir, "frontend/src/App.jsx", ridersApp)
	out, code = tc(t, dir, "check")
	if code != 1 || !strings.Contains(out, "FAIL  admin routes: 3 added at /admin, where they never show") ||
		!strings.Contains(out, "frontend/src/App.jsx:10  route /admin/riders") || !strings.Contains(out, "Failed: admin routes.") ||
		!strings.Contains(out, "sh .rak/admin-routes.sh check") || strings.Contains(out, "go ") {
		t.Fatalf("check with a page at /admin exited %d:\n%s", code, out)
	}
}

// The script is what a run's container can run: POSIX sh, and awk without
// gawk's extensions, as busybox's is.
func TestTheAdminRoutesCheckIsPlainShell(t *testing.T) {
	raw := string(rendered(t)[".rak/admin-routes.sh"])
	for _, want := range []string{"#!/bin/sh", "set -u", "git ls-files -co --exclude-standard", "backend/app.yaml"} {
		if !strings.Contains(raw, want) {
			t.Errorf(".rak/admin-routes.sh does not say %q", want)
		}
	}
	for _, banned := range []string{"gensub(", "asort", "PROCINFO", "#!/bin/bash", "[[", "python", "perl", "node ", "grep -P"} {
		if strings.Contains(raw, banned) {
			t.Errorf(".rak/admin-routes.sh uses %q", banned)
		}
	}
}

// mapIn is what .rak/map.sh prints in dir.
func mapIn(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("sh", ".rak/map.sh")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sh .rak/map.sh: %v\n%s", err, out)
	}
	return string(out)
}
