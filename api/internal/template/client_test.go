package template

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// clientRun runs .rak/client.sh in a repository of the starter whose
// backend/app.yaml is appYAML, against a stand-in for the run's tools that
// answers each request with answer; it returns what the script printed, its
// error, the request the stand-in was sent and the repository.
func clientRun(t *testing.T, appYAML string, answer func(w http.ResponseWriter)) (string, error, map[string]any, string) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	for _, tool := range []string{"jq", "curl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	var (
		mu  sync.Mutex
		got map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		_ = json.Unmarshal(raw, &got)
		mu.Unlock()
		answer(w)
	}))
	defer srv.Close()
	out := rendered(t)
	if appYAML != "" {
		out["backend/app.yaml"] = []byte(appYAML)
	}
	dir := writeOut(t, out)
	if appYAML == "" {
		_ = os.Remove(filepath.Join(dir, "backend", "app.yaml"))
	}
	cmd := exec.Command(sh, ".rak/client.sh")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "RAK_TOOLS_URL="+srv.URL+"/mcp/rak")
	printed, err := cmd.CombinedOutput()
	mu.Lock()
	defer mu.Unlock()
	return string(printed), err, got, dir
}

// The client is written as rak_engine_client answers it, byte for byte, the
// whole of app.yaml sent as its argument: a builder never types it out.
func TestClientShWritesTheEnginesClient(t *testing.T) {
	appYAML := "app: bakery\n# a quote \" and a backslash \\ and a tab\t\ncollections:\n  cakes: {}\n"
	client := "// made by rak-engine\nexport const api = {};\n" + strings.Repeat("// a line \"quoted\" \\ \n", 2000)
	printed, err, req, dir := clientRun(t, appYAML, func(w http.ResponseWriter) {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
			"content":           []map[string]any{{"type": "text", "text": "{}"}},
			"structuredContent": map[string]any{"path": EngineClientPath, "client": client},
			"isError":           false,
		}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	if err != nil {
		t.Fatalf("sh .rak/client.sh: %v\n%s", err, printed)
	}
	if !strings.Contains(printed, "Wrote frontend/src/rak/engine.ts") {
		t.Errorf("it printed %q", printed)
	}
	written, err := os.ReadFile(filepath.Join(dir, EngineClientPath))
	if err != nil || string(written) != client {
		t.Errorf("engine.ts is not the client as it came (%v): %d bytes of %d", err, len(written), len(client))
	}
	params, _ := req["params"].(map[string]any)
	args, _ := params["arguments"].(map[string]any)
	if req["method"] != "tools/call" || params["name"] != "engine_client" || args["app_yaml"] != appYAML {
		t.Errorf("the tools were sent %v", req)
	}
}

// A client in the answer's text alone (no structured content), and one sent
// as a stream's data line, are written as well.
func TestClientShReadsTheAnswerInEitherForm(t *testing.T) {
	text, _ := json.Marshal(map[string]any{"path": EngineClientPath, "client": "export const api = 1;\n"})
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
		"content": []map[string]any{{"type": "text", "text": string(text)}}, "isError": false,
	}})
	for name, write := range map[string]func(w http.ResponseWriter){
		"json":   func(w http.ResponseWriter) { _, _ = w.Write(body) },
		"stream": func(w http.ResponseWriter) { _, _ = w.Write([]byte("event: message\ndata: " + string(body) + "\n\n")) },
	} {
		printed, err, _, dir := clientRun(t, "app: bakery\n", write)
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, printed)
		}
		if written, _ := os.ReadFile(filepath.Join(dir, EngineClientPath)); string(written) != "export const api = 1;\n" {
			t.Errorf("%s: engine.ts is %q", name, written)
		}
	}
}

// What the engine finds wrong with app.yaml is printed, the client left as
// it was, and the script fails; so is an answer that is no JSON, and a file
// with no app.yaml.
func TestClientShSaysWhatStoppedIt(t *testing.T) {
	refusal, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
		"content": []map[string]any{{"type": "text", "text": "The engine makes no client of this app.yaml: fix each problem, then ask again.\n- collections.cakes: no fields"}},
		"isError": true,
	}})
	printed, err, _, dir := clientRun(t, "app: bakery\n", func(w http.ResponseWriter) { _, _ = w.Write(refusal) })
	if err == nil || !strings.Contains(printed, "collections.cakes: no fields") {
		t.Errorf("a refusal: %v\n%s", err, printed)
	}
	if _, statErr := os.Stat(filepath.Join(dir, EngineClientPath)); statErr == nil {
		if written, _ := os.ReadFile(filepath.Join(dir, EngineClientPath)); strings.Contains(string(written), "fix each problem") {
			t.Error("the refusal was written as the client")
		}
	}
	printed, err, _, _ = clientRun(t, "app: bakery\n", func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html>bad gateway</html>"))
	})
	if err == nil || !strings.Contains(printed, "answered 502 with no JSON") {
		t.Errorf("no JSON: %v\n%s", err, printed)
	}
	printed, err, _, _ = clientRun(t, "", func(w http.ResponseWriter) {})
	if err == nil || !strings.Contains(printed, "no backend/app.yaml") {
		t.Errorf("no app.yaml: %v\n%s", err, printed)
	}
}

// The script is the template's own: plain sh, and it calls the tools through
// the pod's loopback, never the network's proxy.
func TestClientShIsPlainSh(t *testing.T) {
	raw := string(rendered(t)[".rak/client.sh"])
	for _, want := range []string{"#!/bin/sh", "set -eu", "--noproxy '*'", "http://127.0.0.1:7003/mcp/rak", "engine_client"} {
		if !strings.Contains(raw, want) {
			t.Errorf(".rak/client.sh does not say %q", want)
		}
	}
	for _, banned := range []string{"[[", "function ", "local "} {
		if strings.Contains(raw, banned) {
			t.Errorf(".rak/client.sh uses %q, which plain sh has not", banned)
		}
	}
}
