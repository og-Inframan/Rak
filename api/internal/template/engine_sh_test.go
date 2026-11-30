package template

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestEngineShBootsTheAppsEngineWithTestPeople: .rak/engine.sh fetches the
// engine from RAK's tools a chunk at a time (rak_engine_binary), checks it,
// keeps it outside the workspace, boots it on backend/app.yaml on loopback,
// signs a test person in, and stops it; a second start fetches nothing.
func TestEngineShBootsTheAppsEngineWithTestPeople(t *testing.T) {
	for _, tool := range []string{"sh", "jq", "curl", "base64", "sha256sum", "gunzip"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	bin, err := os.ReadFile(engineBinary(t))
	if err != nil {
		t.Fatal(err)
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(bin)
	_ = zw.Close()
	sum := sha256.Sum256(gz.Bytes())
	const chunk = 3 << 20
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		_ = json.Unmarshal(raw, &req)
		mu.Lock()
		calls++
		mu.Unlock()
		if req.Params.Name != "engine_binary" {
			http.Error(w, "no such tool", 400)
			return
		}
		off := int(req.Params.Arguments["offset"].(float64))
		end := min(off+chunk, gz.Len())
		v := map[string]any{"data": base64.StdEncoding.EncodeToString(gz.Bytes()[off:end]), "offset": off, "length": end - off,
			"total": gz.Len(), "sha256": hex.EncodeToString(sum[:]), "done": end >= gz.Len()}
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
			"content": []map[string]any{{"type": "text", "text": "{}"}}, "structuredContent": v, "isError": false}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	dir := t.TempDir()
	script, err := fs.ReadFile(files, "files/.rak/engine.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".rak"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, ".rak", "engine.sh"), script, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "backend", "app.yaml"), []byte(`app: dukaan
timezone: Asia/Kolkata
roles:
  owner:
    from: staff
collections:
  notes:
    fields:
      text: { type: text, required: true }
    access:
      list: anyone
`), 0o644)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	ln.Close()
	tmp := t.TempDir()
	env := append(os.Environ(), "RAK_TOOLS_URL="+srv.URL+"/mcp/rak", "ENGINE_PORT="+port, "TMPDIR="+tmp,
		"XDG_CACHE_HOME="+filepath.Join(tmp, "cache"), "RAK_KIT_KEY=a-released-apps", "PATH="+os.Getenv("PATH"))
	run := func(args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{".rak/engine.sh"}, args...)...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() { _, _ = run("stop") })

	out, err := run("start", "--memory")
	if err != nil || !strings.Contains(out, "The engine is ready at http://127.0.0.1:"+port) {
		t.Fatalf("start: %v\n%s", err, out)
	}
	if calls != (gz.Len()+chunk-1)/chunk {
		t.Fatalf("the engine was fetched in %d calls", calls)
	}
	cookie, err := run("signin", "owner")
	cookie = strings.TrimSpace(cookie)
	if err != nil || !strings.HasPrefix(cookie, "Cookie: __Host-rak_session=") {
		t.Fatalf("signin: %v %s", err, cookie)
	}
	req, _ := http.NewRequest("GET", "http://127.0.0.1:"+port+"/api/me", nil)
	req.Header.Set("Cookie", strings.TrimPrefix(cookie, "Cookie: "))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var me map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if me["signed_in"] != true || !strings.Contains(strings.Join(anyStrings(me["roles"]), ","), "owner") {
		t.Fatalf("the owner signed in is %v", me)
	}
	// The same sign-in as name=value, for inframan-browser's -cookie.
	if bare, err := run("cookie", "owner"); err != nil || !strings.HasPrefix(strings.TrimSpace(bare), "__Host-rak_session=") {
		t.Fatalf("cookie: %v %q", err, bare)
	}
	// A test person's header, for inframan-browser's -header: the engine,
	// on loopback, signs them in by it (ENGINE_TEST_AUTH).
	header, err := run("header", "owner")
	name, value, _ := strings.Cut(strings.TrimSpace(header), ": ")
	if err != nil || name != "X-Test-User" || !strings.Contains(value, `"phone"`) {
		t.Fatalf("header: %v %q", err, header)
	}
	req, _ = http.NewRequest("GET", "http://127.0.0.1:"+port+"/api/me", nil)
	req.Header.Set(name, value)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	me = nil
	_ = json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if me["signed_in"] != true || !strings.Contains(strings.Join(anyStrings(me["roles"]), ","), "owner") {
		t.Fatalf("the owner signed in by the header is %v", me)
	}
	if out, err := run("stop"); err != nil || !strings.Contains(out, "stopped") {
		t.Fatalf("stop: %v %s", err, out)
	}
	// Kept outside the workspace, and fetched once.
	before := calls
	if out, err := run("start", "--memory"); err != nil || !strings.Contains(out, "ready") || calls != before {
		t.Fatalf("a second start: %v %d calls\n%s", err, calls-before, out)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("the workspace holds more than it did: %v", entries)
	}

	// An app.yaml the engine refuses is said, with why.
	_ = os.WriteFile(filepath.Join(dir, "backend", "app.yaml"), []byte("app: dukaan\ntimezone: Asia/Kolkata\ncollections:\n  a:\n    fields:\n      b: { type: nope }\n"), 0o644)
	if out, err := run("restart"); err == nil || !strings.Contains(out, "engine.sh: the engine stopped as it started") {
		t.Fatalf("a bad app.yaml: %v\n%s", err, out)
	}
}

func anyStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
