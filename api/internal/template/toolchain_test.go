package template

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// What .rak/tc.sh's check, detect and quiet print, run in a repository of the
// starter against stand-ins for npm, go and Impeccable's detector that say
// what the real ones say: a line for each gate that passes, and for one that
// fails the lines that say what failed, short of the 300 lines a builder is
// shown of a command, the whole output in a log of the workspace's.

// vitestPassing is what `npm test` prints when every test passes.
const vitestPassing = `
> app-frontend@0.1.0 test
> vitest run


 RUN  v2.1.9 /workspace/frontend

 ✓ src/rak/ImageUpload.test.jsx (9 tests) 243ms
 ✓ src/App.test.jsx (2 tests) 83ms

 Test Files  9 passed (9)
      Tests  70 passed (70)
   Start at  13:56:04
   Duration  3.04s (transform 398ms, setup 403ms)
`

// vitestFailing is what `npm test` prints when two tests fail, as vitest
// 2.1.9 does with Testing Library: each failure twice, its message a list of
// the page's roles and a dump of its DOM, Testing Library's frames in
// node_modules, the test's own frame and its code. Colours too, which the
// toolchain takes out.
func vitestFailing() string {
	var b strings.Builder
	b.WriteString("\n> app-frontend@0.1.0 test\n> vitest run\n\n\n RUN  v2.1.9 /workspace/frontend\n\n")
	b.WriteString(" ✓ src/rak/ImageUpload.test.jsx (9 tests) 242ms\n")
	b.WriteString(" ❯ src/App.test.jsx (2 tests | 2 failed) 174ms\n")
	dump := func(n int) {
		b.WriteString("Here are the accessible roles:\n\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "  \x1b[36m<div\x1b[39m class=\"dom-line-%d\" />\n", i)
		}
	}
	for _, name := range []string{"the home page says the app is on its way", "a path with no page is the not-found page"} {
		fmt.Fprintf(&b, "   × %s 136ms\n     → Unable to find an accessible element with the role \"heading\"\n\n", name)
		dump(60)
	}
	b.WriteString("\n⎯⎯⎯⎯⎯⎯⎯ Failed Tests 2 ⎯⎯⎯⎯⎯⎯⎯\n\n")
	for i, name := range []string{"the home page says the app is on its way", "a path with no page is the not-found page"} {
		fmt.Fprintf(&b, " FAIL  src/App.test.jsx > %s\n", name)
		fmt.Fprintf(&b, "TestingLibraryElementError: Unable to find an accessible element with the role \"heading\" and name `/failure %d/i`\n\n", i+1)
		dump(120)
		b.WriteString(" ❯ Object.getElementError node_modules/@testing-library/dom/dist/config.js:37:19\n")
		b.WriteString(" ❯ node_modules/@testing-library/dom/dist/query-helpers.js:76:38\n")
		fmt.Fprintf(&b, " ❯ src/App.test.jsx:%d:17\n", 16+6*i)
		fmt.Fprintf(&b, "     %d| test('%s', () => {\n", 14+6*i, name)
		fmt.Fprintf(&b, "     %d|   expect(screen.getByRole('heading')).toBeInTheDocument();\n", 16+6*i)
		b.WriteString("       |                 ^\n\n")
		fmt.Fprintf(&b, "⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯[%d/2]⎯\n\n", i+1)
	}
	b.WriteString(" Test Files  1 failed | 8 passed (9)\n      Tests  2 failed | 68 passed (70)\n   Start at  14:05:35\n   Duration  3.07s\n")
	return b.String()
}

const viteBuilt = `
> app-frontend@0.1.0 build
> vite build

vite v5.4.21 building for production...
transforming...
✓ 39 modules transformed.
dist/index.html                   0.56 kB │ gzip:  0.33 kB
dist/assets/index-b5ijEHHO.css    3.80 kB │ gzip:  1.31 kB
✓ built in 786ms
`

const goTestPassing = "ok  \tapp\t0.015s\nok  \tapp/internal/admin\t0.004s\n?   \tapp/internal/web\t[no test files]\n"

// eslintFailing is what `npm run lint -- --quiet` prints where the frontend's
// lint finds errors, as eslint 10 does: each file, each error's line and
// rule, and a count.
const eslintFailing = `
> app-frontend@0.1.0 lint
> eslint . --quiet


/workspace/frontend/src/pages/Orders.jsx
  12:7   error  'allPages' is not defined                                                          no-undef
  18:15  error  'total' was used before it was defined                                             no-use-before-define
  31:9   error  Put "Your orders" in i18n/words.js, a row in every language, and show it with t('its.id')  words/in-the-table

\u2716 3 problems (3 errors, 0 warnings)

`

// goTestFailing is go test's output for a failed test and a panic.
func goTestFailing() string {
	var b strings.Builder
	b.WriteString("--- FAIL: TestOrders (0.00s)\n    orders_test.go:6: got 1 orders, want 2\n")
	b.WriteString("--- FAIL: TestPanics (0.00s)\npanic: assignment to entry in nil map [recovered]\n\ngoroutine 26 [running]:\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "testing.frame%d()\n\t/go/src/testing/testing.go:%d +0x232\n", i, 1900+i)
	}
	b.WriteString("FAIL\tapp/internal/orders\t0.026s\nok  \tapp/internal/db\t0.003s\nFAIL\n")
	return b.String()
}

// detectorFindings is what Impeccable's detector writes, to stderr, where it
// finds something: its note on what it could not check, each finding with
// its rule's fix, the same fix again for each of the rule's findings.
func detectorFindings(dir string) string {
	fix := map[string]string{
		"side-tab":      "A bar down one side of a rounded box. Use a full border, a background tint, or a leading icon or label instead.",
		"gradient-text": "Gradient text is decorative rather than meaningful. Use solid colors for text.",
	}
	var b strings.Builder
	b.WriteString("\n20 files scanned with regex matching only (.css, .js, .jsx).\n")
	b.WriteString("Rules that need a parsed page (tiny-text, low-contrast and other element rules) did not run on them; findings are an undercount.\n")
	b.WriteString("For the full check, scan the running dev server (npx impeccable detect http://localhost:PORT) or a static site's built .html.\n\n")
	fmt.Fprintf(&b, "%s/frontend/src/pages/Promo.css (imported by Promo.jsx)\n", dir)
	for _, f := range []struct {
		line int
		rule string
	}{{2, "side-tab"}, {4, "side-tab"}, {5, "side-tab"}, {3, "gradient-text"}} {
		fmt.Fprintf(&b, "  line %d: [%s] border-left: 4px solid red\n    → %s\n", f.line, f.rule, fix[f.rule])
	}
	b.WriteString("\n4 anti-patterns found.\n")
	return b.String()
}

// toolchainRepo is a repository of the starter whose toolchain is stand-ins:
// node, npm and go print what the files of stub/ hold for them and exit as
// they say (npm-test.out and npm-test.rc for `npm test`), and record that
// they ran; the detector the same, from detect.out and detect.rc.
func toolchainRepo(t *testing.T) (dir, stub string) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir = writeOut(t, rendered(t))
	stub = filepath.Join(dir, "stub")
	for _, d := range []string{"stub", ".git/info", "frontend/node_modules", ".toolchain/node/bin", ".toolchain/go/bin"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tool := func(path, name string) {
		// The tool's name and its first two words name its files: npm-test,
		// npm-run (a build), go-vet, go-build, go-test.
		script := fmt.Sprintf(`#!/bin/sh
k=%s-$1
[ "$1" != run ] || k=%s-$2
echo "$k" >> %q/ran
echo "$*" > %q/args-$k
env | grep -E '^(COLORS|NO_COLOR|CI|DEBUG_PRINT_LIMIT)=' | sort > %q/env-$k
[ ! -f %q/$k.out ] || cat %q/$k.out
exit $(cat %q/$k.rc 2>/dev/null || echo 0)
`, name, name, stub, stub, stub, stub, stub, stub)
		if err := os.WriteFile(filepath.Join(dir, path), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tool(".toolchain/node/bin/node", "node")
	tool(".toolchain/node/bin/npm", "npm")
	tool(".toolchain/go/bin/go", "go")
	// The detector writes its findings to stderr, as Impeccable's does.
	launcher := fmt.Sprintf(`#!/bin/sh
echo "impeccable-$1" >> %q/ran
[ ! -f %q/detect.out ] || cat %q/detect.out >&2
exit $(cat %q/detect.rc 2>/dev/null || echo 0)
`, stub, stub, stub, stub)
	if err := os.WriteFile(filepath.Join(dir, ".rak/skills/impeccable/scripts/impeccable"), []byte(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, stub
}

func say(t *testing.T, stub, name, out string, rc int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(stub, name+".out"), []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stub, name+".rc"), []byte(fmt.Sprint(rc)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tc runs sh .rak/tc.sh with args in dir, as a builder runs it: what it
// printed and how it exited.
func tc(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{".rak/tc.sh"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("sh .rak/tc.sh %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	return string(out), code
}

func ran(t *testing.T, stub string) string {
	t.Helper()
	raw, _ := os.ReadFile(filepath.Join(stub, "ran"))
	_ = os.Remove(filepath.Join(stub, "ran"))
	return strings.Join(strings.Fields(string(raw)), " ")
}

// Every gate that passes is a line, and the whole output of each is in its
// log; the frontend's gates alone leave Go out; the tests see no colours.
func TestTheToolchainChecksEveryGateInALine(t *testing.T) {
	dir, stub := toolchainRepo(t)
	say(t, stub, "npm-test", vitestPassing, 0)
	say(t, stub, "npm-build", viteBuilt, 0)
	say(t, stub, "go-test", goTestPassing, 0)
	out, code := tc(t, dir, "check")
	want := []string{
		"ok    npm run lint (",
		"ok    npm test: Tests 70 passed (70) (",
		"ok    npm run build: built in 786ms (",
		"ok    go vet ./... (",
		"ok    go build ./... (",
		"ok    go test ./...: 2 packages ok, 1 with no tests (",
		"ok    detector: nothing found in frontend/src (",
		"All 7 gates pass.",
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != len(want) {
		t.Fatalf("check exited %d, printing:\n%s", code, out)
	}
	for i, w := range want {
		if !strings.HasPrefix(lines[i], w) {
			t.Errorf("line %d is %q, want %q", i+1, lines[i], w)
		}
	}
	if got := ran(t, stub); got != "npm-lint npm-test npm-build go-vet go-build go-test impeccable-detect" {
		t.Errorf("check ran %s", got)
	}
	// Its errors alone: a warning of the lint never stops a gate.
	if args, _ := os.ReadFile(filepath.Join(stub, "args-npm-lint")); strings.TrimSpace(string(args)) != "run lint -- --quiet" {
		t.Errorf("the lint ran as npm %q", args)
	}
	for name, has := range map[string]string{"npm-test": "src/rak/ImageUpload.test.jsx", "npm-build": "dist/assets/index-b5ijEHHO.css", "go-test": "app/internal/admin"} {
		raw, err := os.ReadFile(filepath.Join(dir, ".toolchain/logs", name+".log"))
		if err != nil || !strings.Contains(string(raw), has) {
			t.Errorf("the log of %s does not hold its whole output (%v):\n%s", name, err, raw)
		}
	}
	env, _ := os.ReadFile(filepath.Join(stub, "env-npm-test"))
	if want := "CI=1\nCOLORS=false\nDEBUG_PRINT_LIMIT=1500\nNO_COLOR=1\n"; string(env) != want {
		t.Errorf("npm test ran with %q, want %q", env, want)
	}

	// The frontend alone: no Go, which is never downloaded for it.
	out, code = tc(t, dir, "check", "frontend")
	if code != 0 || strings.Contains(out, "go ") || !strings.Contains(out, "All 4 gates pass.") {
		t.Errorf("check frontend exited %d, printing:\n%s", code, out)
	}
	if got := ran(t, stub); got != "npm-lint npm-test npm-build impeccable-detect" {
		t.Errorf("check frontend ran %s", got)
	}

	// An app made before the frontend's lint has no lint script: no such gate.
	pkg := filepath.Join(dir, "frontend/package.json")
	raw, err := os.ReadFile(pkg)
	if err != nil || !strings.Contains(string(raw), `"lint": "eslint ."`) {
		t.Fatalf("the starter's package.json has no lint script (%v)", err)
	}
	before := strings.Replace(string(raw), `,
    "lint": "eslint ."`, "", 1)
	if err := os.WriteFile(pkg, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code = tc(t, dir, "check", "frontend")
	if code != 0 || strings.Contains(out, "lint") || !strings.Contains(out, "All 3 gates pass.") || ran(t, stub) != "npm-test npm-build impeccable-detect" {
		t.Errorf("check frontend of an app with no lint exited %d, printing:\n%s", code, out)
	}
	if err := os.WriteFile(pkg, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	// A workspace whose packages are not installed installs them first.
	if err := os.RemoveAll(filepath.Join(dir, "frontend/node_modules")); err != nil {
		t.Fatal(err)
	}
	out, _ = tc(t, dir, "check", "frontend")
	if !strings.HasPrefix(out, "ok    npm ci") || !strings.HasPrefix(ran(t, stub), "npm-ci npm-lint npm-test") {
		t.Errorf("check with no node_modules printed:\n%s", out)
	}
}

// A gate that fails says what failed in a few lines, never a test's DOM dump
// or node_modules' frames, under 300 lines however long its output, and
// names the lines of its log it leaves out; the detector says each rule's
// fix once, its paths from the workspace.
func TestTheToolchainSaysWhatFailedInAFewLines(t *testing.T) {
	dir, stub := toolchainRepo(t)
	failing := vitestFailing()
	say(t, stub, "npm-lint", eslintFailing, 1)
	say(t, stub, "npm-test", failing, 1)
	say(t, stub, "npm-build", viteBuilt, 0)
	say(t, stub, "go-test", goTestFailing(), 1)
	say(t, stub, "detect", detectorFindings(dir), 2)
	out, code := tc(t, dir, "check")
	if code != 1 {
		t.Fatalf("check exited %d", code)
	}
	if n := strings.Count(out, "\n"); n >= 150 {
		t.Errorf("check printed %d lines:\n%s", n, out)
	}
	logLines := strings.Count(failing, "\n")
	for _, want := range []string{
		"FAIL  npm test (exit 1, ", fmt.Sprintf("its log, %d lines: .toolchain/logs/npm-test.log", logLines),
		"⎯⎯⎯⎯⎯⎯⎯ Failed Tests 2 ⎯⎯⎯⎯⎯⎯⎯",
		" FAIL  src/App.test.jsx > the home page says the app is on its way",
		"TestingLibraryElementError: Unable to find an accessible element with the role \"heading\" and name `/failure 1/i`",
		" ❯ src/App.test.jsx:16:17", "     16|   expect(screen.getByRole('heading')).toBeInTheDocument();", "       |                 ^",
		" FAIL  src/App.test.jsx > a path with no page is the not-found page", " ❯ src/App.test.jsx:22:17",
		"of the log left out", "      Tests  2 failed | 68 passed (70)",
		"ok    npm run build: built in 786ms",
		"FAIL  go test ./... (exit 1", "--- FAIL: TestOrders (0.00s)", "    orders_test.go:6: got 1 orders, want 2",
		"panic: assignment to entry in nil map", "goroutine 26 [running]:", "FAIL\tapp/internal/orders\t0.026s",
		"FAIL  detector: what it found in frontend/src, each rule's fix said once; its log: .toolchain/logs/detector.log",
		"frontend/src/pages/Promo.css (imported by Promo.jsx)", "  line 4: [side-tab] border-left: 4px solid red",
		"4 anti-patterns found.",
		"FAIL  npm run lint (exit 1, ", fmt.Sprintf("its log, %d lines: .toolchain/logs/npm-lint.log", strings.Count(eslintFailing, "\n")),
		"/workspace/frontend/src/pages/Orders.jsx", "12:7   error  'allPages' is not defined", "no-undef",
		"'total' was used before it was defined", `Put "Your orders" in i18n/words.js`, "3 problems (3 errors, 0 warnings)",
		"Failed: npm run lint, npm test, go test ./..., detector.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check does not say %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{"node_modules/", "dom-line-12", "\x1b[", "✓ src/rak", "Start at", "ok  \tapp/internal/db",
		"testing.frame20", "files scanned with regex", dir} {
		if strings.Contains(out, banned) {
			t.Errorf("check says %q:\n%s", banned, out)
		}
	}
	if n := strings.Count(out, "→ A bar down one side"); n != 1 {
		t.Errorf("the detector's fix for side-tab is said %d times:\n%s", n, out)
	}
	// The lines it left out are in the log, where it says, without colours.
	raw, err := os.ReadFile(filepath.Join(dir, ".toolchain/logs/npm-test.log"))
	if err != nil || strings.Contains(string(raw), "\x1b[") || !strings.Contains(string(raw), "dom-line-119") {
		t.Errorf("the log of npm test is not its whole output without colours (%v)", err)
	}
	var from, to int
	for _, l := range strings.Split(out, "\n") {
		if _, err := fmt.Sscanf(strings.TrimSpace(l), "... lines %d-%d of the log left out", &from, &to); err == nil {
			break
		}
	}
	logged := strings.Split(string(raw), "\n")
	if from < 1 || to > len(logged) || !strings.Contains(strings.Join(logged[from-1:to], "\n"), "dom-line-100") {
		t.Errorf("the lines left out (%d-%d) are not the DOM dump's", from, to)
	}

	// The detector alone says the same, and exits as it does.
	out, code = tc(t, dir, "detect")
	if code != 2 || !strings.HasPrefix(out, "FAIL  detector:") || strings.Count(out, "→ Gradient text") != 1 {
		t.Errorf("detect exited %d, printing:\n%s", code, out)
	}
	// A detector that cannot run is said, and is no gate that fails.
	say(t, stub, "detect", "impeccable: could not download engine 0.1.30\n", 1)
	say(t, stub, "npm-lint", "", 0)
	say(t, stub, "npm-test", vitestPassing, 0)
	say(t, stub, "go-test", goTestPassing, 0)
	out, code = tc(t, dir, "check")
	if code != 0 || !strings.Contains(out, "--    detector could not run (exit 1): say so in the pull request.") ||
		!strings.Contains(out, "      impeccable: could not download engine 0.1.30") {
		t.Errorf("check with a detector that cannot run exited %d, printing:\n%s", code, out)
	}
}

// A command run quietly is a line where it passes, and where it fails its
// own lines or its last ones, exiting as it did.
func TestTheToolchainRunsACommandQuietly(t *testing.T) {
	dir, stub := toolchainRepo(t)
	say(t, stub, "npm-test", vitestPassing, 0)
	out, code := tc(t, dir, "quiet", "npm", "test")
	if code != 0 || !strings.HasPrefix(out, "ok (") || !strings.HasSuffix(out, "s): Tests 70 passed (70). Its log: .toolchain/logs/quiet.log\n") ||
		strings.Count(out, "\n") != 1 {
		t.Errorf("quiet exited %d, printing:\n%s", code, out)
	}
	// A command it knows nothing of: its last line where it passes, its end
	// where it fails, the lines before named.
	var long strings.Builder
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&long, "line %d\n", i)
	}
	long.WriteString("Error: it broke at the end\n")
	if err := os.WriteFile(filepath.Join(stub, "long.out"), []byte(long.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code = tc(t, dir, "quiet", "sh", "-c", "cat stub/long.out; exit 3")
	if code != 3 || !strings.HasPrefix(out, "FAIL (exit 3, ") || !strings.Contains(out, "its log, 501 lines: .toolchain/logs/quiet.log") ||
		!strings.Contains(out, "  ... lines 1-421 of the log left out") || !strings.HasSuffix(out, "line 499\nError: it broke at the end\n") ||
		strings.Count(out, "\n") > 82 {
		t.Errorf("quiet of a long failure exited %d, printing:\n%s", code, out)
	}
	out, code = tc(t, dir, "quiet", "sh", "-c", "echo first; echo the last line")
	if code != 0 || !strings.Contains(out, ": the last line. Its log") {
		t.Errorf("quiet of a command it does not know printed %q", out)
	}
	if _, code := tc(t, dir, "quiet"); code != 2 {
		t.Errorf("quiet with no command exited %d", code)
	}
}

// The detector leaves RAK Kit's files out: the builder cannot change them,
// and its Google button's Roboto is Google's to choose.
func TestTheDetectorLeavesRAKKitOut(t *testing.T) {
	var config struct {
		Detector struct {
			IgnoreRules  []string `json:"ignoreRules"`
			IgnoreFiles  []string `json:"ignoreFiles"`
			IgnoreValues []any    `json:"ignoreValues"`
		} `json:"detector"`
	}
	out := rendered(t)
	if err := json.Unmarshal(out[".impeccable/config.json"], &config); err != nil {
		t.Fatal(err)
	}
	if strings.Join(config.Detector.IgnoreFiles, ",") != "frontend/src/rak/**" || len(config.Detector.IgnoreRules) != 0 ||
		config.Detector.IgnoreValues == nil {
		t.Errorf("the detector's config is %+v", config.Detector)
	}
	if !strings.Contains(string(out["frontend/src/rak/rak.css"]), "Roboto") {
		t.Error("RAK Kit's stylesheet no longer names Roboto: is its ignore still needed?")
	}
}

// The script is what a run's container can run: POSIX sh, and awk without
// gawk's extensions, as busybox's is.
func TestTheToolchainIsPlainShell(t *testing.T) {
	raw := string(rendered(t)[".rak/tc.sh"])
	for _, banned := range []string{"gensub(", "asort", "PROCINFO", "#!/bin/bash", "[[ ", "python", "perl", "\tlocal ", "$'\\", "<<<", "mapfile", "declare "} {
		if strings.Contains(raw, banned) {
			t.Errorf(".rak/tc.sh uses %q", banned)
		}
	}
	for _, sh := range []string{"sh", "dash", "busybox"} {
		p, err := exec.LookPath(sh)
		if err != nil {
			continue
		}
		args := []string{"-n", "tc.sh"}
		if sh == "busybox" {
			args = append([]string{"sh"}, args...)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "tc.sh"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		run(t, dir, nil, p, args...)
	}
}
