package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/store/pg/pgtest"
)

const sidhpura = "../../testdata/sidhpura.app.yaml"

func TestMain(m *testing.M) { pgtest.Main(m) }

func runCmd(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestCommands(t *testing.T) {
	if code, _, stderr := runCmd(); code != 2 || !strings.Contains(stderr, "rak-engine serve") {
		t.Fatalf("no command: %d %s", code, stderr)
	}
	if code, _, stderr := runCmd("deploy"); code != 2 || !strings.Contains(stderr, `"deploy" is not a command`) {
		t.Fatalf("an unknown command: %d %s", code, stderr)
	}
	if code, out, _ := runCmd("help"); code != 0 || !strings.Contains(out, "rak-engine check") {
		t.Fatalf("help: %d %s", code, out)
	}
}

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "app.yaml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheck(t *testing.T) {
	code, out, stderr := runCmd("check", sidhpura)
	if code != 0 || out != "" || !strings.Contains(stderr, "no problems") {
		t.Fatalf("Sidhpura: %d %q %q", code, out, stderr)
	}
	t.Setenv("ENGINE_APP", sidhpura)
	if code, _, _ := runCmd("check"); code != 0 {
		t.Fatalf("ENGINE_APP: %d", code)
	}

	bad := write(t, "app: x\ntimezone: Asia/Kolkata\ncollections:\n  a:\n    fields:\n      b: { type: nope }\n    bogus: 1\n")
	code, out, _ = runCmd("check", "-app", bad)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 1 || len(lines) < 2 || !strings.HasPrefix(lines[0], "collections.a.") {
		t.Fatalf("a bad file: %d\n%s", code, out)
	}
	// An expression that does not compile is one line, said once.
	cel := write(t, "app: x\ntimezone: Asia/Kolkata\ncollections:\n  a:\n    fields:\n      b: { type: int }\n    rules:\n      - check: \"b >\"\n        message: m\n")
	code, out, _ = runCmd("check", cel)
	lines = strings.Split(strings.TrimSpace(out), "\n")
	if code != 1 || len(lines) != 1 || !strings.HasPrefix(lines[0], "collections.a.rules[0].check: ") {
		t.Fatalf("a bad expression: %d\n%s", code, out)
	}
	// A check, an empty sentence, a slug's tries and a range's sentence:
	// each wrong use one line, where it is.
	refusals := write(t, `app: x
timezone: Asia/Kolkata
roles:
  owner: { from: staff }
collections:
  a:
    fields:
      name: text
      code: { type: text, max_tries: 5 }
    actions:
      go:
        by: owner
        empty_message: true
        checks: [{ check: "nme != ''", message: "Name it." }]
        set: { name: x }
exports:
  e:
    from: a
    by: owner
    range: { field: created_at, too_long: "At most {days} days." }
    columns: { Name: name }
`)
	code, out, _ = runCmd("check", refusals)
	for _, want := range []string{
		"collections.a.fields.code.max_tries: max_tries is for a slug made from another field",
		"collections.a.actions.go.empty_message: empty_message refuses a request that sends none of the action's input, but the action takes no input",
		"collections.a.actions.go.checks[0].check: The expression 'nme != ''' does not compile",
		"exports.e.range.too_long: The {days} in this message does not compile",
	} {
		if code != 1 || !strings.Contains(out, want) {
			t.Fatalf("the new keys' problems: %d, no %q in\n%s", code, want, out)
		}
	}
	code, out, _ = runCmd("check", filepath.Join(t.TempDir(), "none.yaml"))
	if code != 1 || !strings.Contains(out, "cannot be read") {
		t.Fatalf("no file: %d %s", code, out)
	}
	if code, _, _ := runCmd("check", "a.yaml", "b.yaml"); code != 2 {
		t.Fatalf("two files: %d", code)
	}
}

func TestClientCommand(t *testing.T) {
	code, out, stderr := runCmd("client", sidhpura)
	if code != 0 || !strings.Contains(out, "export const api = {") {
		t.Fatalf("client: %d %s", code, stderr)
	}
	dst := filepath.Join(t.TempDir(), "src", "rak", "engine.ts")
	if code, _, stderr := runCmd("client", sidhpura, "-o", dst); code != 0 {
		t.Fatalf("client -o: %d %s", code, stderr)
	}
	b, err := os.ReadFile(dst)
	if err != nil || string(b) != out {
		t.Fatalf("the file written is not the client printed: %v", err)
	}
	if code, _, _ := runCmd("client", filepath.Join(t.TempDir(), "none.yaml")); code != 1 {
		t.Fatalf("no file: %d", code)
	}
}

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestSettings(t *testing.T) {
	s, err := readSettings(sidhpura, env(map[string]string{
		"ADMIN_STAFF": "owner@test.in (owner), +91 98765 43210", "ADMIN_PIN": " 4321 ",
		"RAK_KIT_URL": "https://kit.example/", "RAK_KIT_KEY": "k", "APP_PUBLIC_URL": "https://Shop.Example/x",
		"ENGINE_TEST_AUTH": "1", "ENGINE_DB_MAX_CONNS": "3",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if s.port != "8080" || s.pin != "4321" || len(s.staff) != 2 || !s.testAuth || s.testTimers || s.maxConns != 3 ||
		s.kit.URL != "https://kit.example" || s.kit.PublicURL != "https://shop.example" || s.app.Name != "apni-dukaan" {
		t.Fatalf("%+v", s)
	}
	for vars, says := range map[string]map[string]string{
		"ADMIN_STAFF":         {"ADMIN_STAFF": "Asha <asha@example.com>"},
		"ENGINE_DB_MAX_CONNS": {"ENGINE_DB_MAX_CONNS": "lots"},
	} {
		if _, err := readSettings(sidhpura, env(says)); err == nil || !strings.Contains(err.Error(), vars) {
			t.Errorf("%v: %v", says, err)
		}
	}
	if _, err := readSettings("none.yaml", env(nil)); err == nil {
		t.Error("no app.yaml")
	}
}

// freePort is a port nothing listens on.
func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

// serveFor runs the server on vars until the test ends, and is its address.
func serveFor(t *testing.T, vars map[string]string) string {
	t.Helper()
	port := freePort(t)
	vars["PORT"] = port
	s, err := readSettings(sidhpura, env(vars))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveUntil(ctx, s, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve stopped with %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("serve did not stop")
		}
	})
	base := "http://127.0.0.1:" + port
	// It listens at once, and is ready once the engine has booted.
	deadline := time.Now().Add(60 * time.Second)
	for {
		var h map[string]any
		if code, err := getJSON(base+"/api/health", nil, &h); err == nil && code == 200 && h["database"] == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the engine did not boot")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return base
}

func getJSON(url string, headers map[string]string, v any) (int, error) {
	req, _ := http.NewRequest("GET", url, nil)
	for k, h := range headers {
		req.Header.Set(k, h)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, json.NewDecoder(resp.Body).Decode(v)
}

func driveSidhpura(t *testing.T, base string) {
	t.Helper()
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if code, err := getJSON(base+"/api/c/products?limit=200", nil, &page); err != nil || code != 200 || len(page.Items) != 12 {
		t.Fatalf("products: %d %v %d", code, err, len(page.Items))
	}
	var me map[string]any
	asha := map[string]string{"X-Test-User": `{"email": "asha@test.in", "name": "Asha", "phone": "9123456789"}`}
	if code, err := getJSON(base+"/api/me", asha, &me); err != nil || code != 200 || me["profile"] == "" || me["signed_in"] != true {
		t.Fatalf("me: %d %v %v", code, err, me)
	}
	var again map[string]any
	getJSON(base+"/api/me", asha, &again)
	if again["profile"] != me["profile"] {
		t.Fatalf("two profiles: %v %v", me["profile"], again["profile"])
	}
	owner := map[string]string{"X-Test-User": `{"email": "owner@test.in", "name": "Owner"}`}
	getJSON(base+"/api/me", owner, &me)
	if roles, _ := me["roles"].([]any); len(roles) == 0 || roles[0] != "owner" {
		t.Fatalf("ADMIN_STAFF's owner: %v", me)
	}
	// The PIN opens it as the staff.
	getJSON(base+"/api/me", map[string]string{"X-Admin-PIN": "4321"}, &me)
	if roles, _ := me["roles"].([]any); len(roles) == 0 || roles[0] != "owner" {
		t.Fatalf("the PIN: %v", me)
	}
	resp, err := http.Get(base + "/admin/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("/admin/: %v %v", resp, err)
	}
	resp.Body.Close()
}

func TestServeInMemory(t *testing.T) {
	base := serveFor(t, map[string]string{"ENGINE_TEST_AUTH": "1", "ADMIN_STAFF": "owner@test.in", "ADMIN_PIN": "4321"})
	driveSidhpura(t, base)
}

func TestServeOnPostgres(t *testing.T) {
	url := pgtest.URL(t)
	base := serveFor(t, map[string]string{"DATABASE_URL": url, "ENGINE_TEST_AUTH": "1", "ADMIN_STAFF": "owner@test.in", "ADMIN_PIN": "4321"})
	driveSidhpura(t, base)
}

func TestServeRefusesAnAppTheEngineWouldNot(t *testing.T) {
	bad := write(t, "app: x\ntimezone: Asia/Kolkata\ncollections:\n  a:\n    fields:\n      b: { type: int }\n    rules:\n      - check: \"b >\"\n        message: m\n")
	t.Setenv("PORT", freePort(t))
	var stderr bytes.Buffer
	if code := serve([]string{bad}, &stderr); code != 1 {
		t.Fatalf("serve of a bad app: %d", code)
	}
}

// templateServer is RAK's template's Go server, whose environment serve
// reads in its place.
const templateServer = "../../../api/internal/template/files/backend"

var getenvRE = regexp.MustCompile(`(?:Getenv|envOr)\("([A-Z][A-Z0-9_]*)"`)

// TestServeReadsTheTemplatesEnvironment holds serve to every variable the
// template's server reads (outside its tests), under the same name.
func TestServeReadsTheTemplatesEnvironment(t *testing.T) {
	var names []string
	err := filepath.WalkDir(templateServer, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(p, "_test.go.tmpl") || !strings.HasSuffix(p, ".go.tmpl") {
			return err
		}
		b, err := os.ReadFile(p)
		for _, m := range getenvRE.FindAllStringSubmatch(string(b), -1) {
			names = append(names, m[1])
		}
		return err
	})
	if os.IsNotExist(err) {
		t.Skip("RAK's template is not beside the engine")
	}
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if want := []string{"ADMIN_PIN", "ADMIN_STAFF", "APP_PUBLIC_URL", "DATABASE_URL", "PORT", "RAK_KIT_KEY", "RAK_KIT_URL"}; !slices.Equal(names, want) {
		t.Fatalf("the template's server reads %v; this test knows %v: teach serve the new ones", names, want)
	}
	// Each is read, and lands where the template's server put it.
	app := write(t, "app: t\ncollections:\n  notes:\n    fields: { body: text }\n    access: { list: anyone }\n")
	vals := map[string]string{
		"ADMIN_PIN": "2468", "ADMIN_STAFF": "asha@example.com (owner), +91 98765 43210", "APP_PUBLIC_URL": "https://shop.example/",
		"DATABASE_URL": "postgres://u@db/app", "PORT": "9090", "RAK_KIT_KEY": "kit-key", "RAK_KIT_URL": "https://kit.example/",
	}
	asked := map[string]bool{}
	s, err := readSettings(app, func(k string) string { asked[k] = true; return vals[k] })
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if !asked[n] {
			t.Errorf("serve never reads %s", n)
		}
	}
	if s.pin != "2468" || len(s.staff) != 2 || s.kit.PublicURL != "https://shop.example" || s.databaseURL != "postgres://u@db/app" ||
		s.port != "9090" || s.kit.Key != "kit-key" || s.kit.URL != "https://kit.example" {
		t.Fatalf("%+v", s)
	}
	// An app.yaml that names its own PIN variable is read by it alone.
	other := write(t, "app: t\nauth: { admin_pin: SHOP_PIN }\ncollections:\n  notes:\n    fields: { body: text }\n")
	s, _ = readSettings(other, env(map[string]string{"ADMIN_PIN": "2468", "SHOP_PIN": "1357"}))
	if s.pin != "1357" {
		t.Fatalf("auth.admin_pin's variable: %q", s.pin)
	}
	// PUBLIC_URL stands in for APP_PUBLIC_URL where that is unset.
	s, _ = readSettings(app, env(map[string]string{"PUBLIC_URL": "https://Other.example/path"}))
	if s.kit.PublicURL != "https://other.example" {
		t.Fatalf("PUBLIC_URL: %q", s.kit.PublicURL)
	}
	s, _ = readSettings(app, env(map[string]string{"PUBLIC_URL": "https://other.example", "APP_PUBLIC_URL": "https://shop.example"}))
	if s.kit.PublicURL != "https://shop.example" {
		t.Fatalf("APP_PUBLIC_URL first: %q", s.kit.PublicURL)
	}
}
