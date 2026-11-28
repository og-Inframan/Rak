package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	engine "github.com/og-inframan/rak/engine"
	"github.com/og-inframan/rak/engine/spec"
)

// toolsAnswer is an answer of the tools.
type toolsAnswer struct {
	status int
	header http.Header
	body   []byte
}

func (a toolsAnswer) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(a.body, &m); err != nil {
		t.Fatalf("not JSON (%d): %s", a.status, a.body)
	}
	return m
}

// callTools asks the tools' handler, logging into logs.
func callTools(t *testing.T, logs *bytes.Buffer, method, path, body string) toolsAnswer {
	t.Helper()
	h := toolsHandler(slog.New(slog.NewJSONHandler(logs, nil)))
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return toolsAnswer{status: w.Code, header: w.Header(), body: w.Body.Bytes()}
}

// appYAML is a body sending file.
func appYAML(file string) string {
	b, _ := json.Marshal(map[string]string{"app_yaml": file})
	return string(b)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const badApp = "app: x\ntimezone: Asia/Kolkata\ncollections:\n  a:\n    fields:\n      b: { type: nope }\n    bogus: 1\n"

func TestToolsCheckSaysWhatCheckSays(t *testing.T) {
	var logs bytes.Buffer
	good := callTools(t, &logs, "POST", "/v1/check", appYAML(readFile(t, sidhpura)))
	if good.status != 200 || good.header.Get("Cache-Control") != "no-store" ||
		!strings.HasPrefix(good.header.Get("Content-Type"), "application/json") {
		t.Fatalf("a good file: %d %v %s", good.status, good.header, good.body)
	}
	if string(bytes.TrimSpace(good.body)) != `{"problems":[]}` {
		t.Fatalf("a good file's problems: %s", good.body)
	}

	// Every rule rak-engine check reads: the same problems, in order, as
	// {path, message}.
	for name, file := range map[string]string{
		"a bad shape":       badApp,
		"a bad expression":  "app: x\ntimezone: Asia/Kolkata\ncollections:\n  a:\n    fields:\n      b: { type: int }\n    rules:\n      - check: \"b >\"\n        message: m\n",
		"the engine's own":  "app: x\ncollections:\n  a:\n    fields:\n      b: { type: text, pattern: '(?<x>' }\n",
		"not YAML":          "app: [x\n",
		"empty":             "",
		"a role that isn't": "app: x\ncollections:\n  a:\n    fields: { b: text }\n    access: { list: shopkeeper }\n",
	} {
		a := callTools(t, &logs, "POST", "/v1/check", appYAML(file))
		if a.status != 200 {
			t.Fatalf("%s: %d %s", name, a.status, a.body)
		}
		var got problemsAnswer
		if err := json.Unmarshal(a.body, &got); err != nil {
			t.Fatal(err)
		}
		p := write(t, file)
		lines := checkFile(p)
		if len(lines) == 0 || len(got.Problems) != len(lines) {
			t.Fatalf("%s: the tools say %d problems, check %d:\n%v\n%v", name, len(got.Problems), len(lines), got.Problems, lines)
		}
		for i, pr := range got.Problems {
			if pr.String() != lines[i] || pr.Message == "" {
				t.Errorf("%s: problem %d is %q, check says %q", name, i, pr.String(), lines[i])
			}
		}
	}
	// The bodies are never logged.
	if strings.Contains(logs.String(), "nope") || strings.Contains(logs.String(), "apni-dukaan") {
		t.Fatalf("a body was logged: %s", logs.String())
	}
}

func TestToolsClient(t *testing.T) {
	var logs bytes.Buffer
	a := callTools(t, &logs, "POST", "/v1/client", appYAML(readFile(t, sidhpura)))
	if a.status != 200 {
		t.Fatalf("the client: %d %s", a.status, a.body)
	}
	got := a.json(t)["client"].(string)
	_, out, _ := runCmd("client", sidhpura)
	if got != out {
		t.Fatal("the tools' client is not what rak-engine client prints")
	}
	// A file the engine would refuse makes no client: its problems, 422.
	a = callTools(t, &logs, "POST", "/v1/client", appYAML(badApp))
	if a.status != 422 {
		t.Fatalf("a bad file's client: %d %s", a.status, a.body)
	}
	var refused problemsAnswer
	if err := json.Unmarshal(a.body, &refused); err != nil || len(refused.Problems) == 0 {
		t.Fatalf("a bad file's problems: %s", a.body)
	}
	if _, ok := a.json(t)["client"]; ok {
		t.Fatal("a refused file has a client")
	}
}

func TestToolsFormatAndHealth(t *testing.T) {
	var logs bytes.Buffer
	a := callTools(t, &logs, "GET", "/v1/format", "")
	if a.status != 200 || a.json(t)["markdown"] != engine.Format || !strings.Contains(engine.Format, "# ") {
		t.Fatalf("the format: %d %.80s", a.status, a.body)
	}
	if code, out, _ := runCmd("format"); code != 0 || out != engine.Format {
		t.Fatalf("rak-engine format: %d", code)
	}
	a = callTools(t, &logs, "GET", "/healthz", "")
	if a.status != 200 || string(a.body) != "ok" || a.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("/healthz: %d %q %v", a.status, a.body, a.header)
	}
	if a := callTools(t, &logs, "HEAD", "/healthz", ""); a.status != 200 {
		t.Fatalf("HEAD /healthz: %d", a.status)
	}
}

func TestToolsRefuseWhatIsNoRequest(t *testing.T) {
	var logs bytes.Buffer
	big := appYAML("app: x\n# " + strings.Repeat("x", toolsBodyLimit) + "\n")
	for name, c := range map[string]struct {
		method, path, body string
		status             int
		says               string
	}{
		"over 1 MiB":         {"POST", "/v1/check", big, 413, "1 MiB"},
		"not JSON":           {"POST", "/v1/check", "app: x", 400, "not JSON"},
		"empty":              {"POST", "/v1/check", "", 400, "empty"},
		"no app_yaml":        {"POST", "/v1/check", `{}`, 400, "no app_yaml"},
		"another field":      {"POST", "/v1/check", `{"yaml": "app: x"}`, 400, `unknown field "yaml"`},
		"not a string":       {"POST", "/v1/client", `{"app_yaml": 3}`, 400, "app_yaml is a string"},
		"two objects":        {"POST", "/v1/check", `{"app_yaml": ""} {}`, 400, "one JSON object"},
		"a GET of check":     {"GET", "/v1/check", "", 405, "takes a POST"},
		"a POST of format":   {"POST", "/v1/format", "", 405, "takes a GET"},
		"nothing there":      {"GET", "/v1/nope", "", 404, "There is nothing at /v1/nope"},
		"the client too big": {"POST", "/v1/client", big, 413, "1 MiB"},
	} {
		a := callTools(t, &logs, c.method, c.path, c.body)
		if a.status != c.status || !strings.Contains(a.json(t)["error"].(string), c.says) {
			t.Errorf("%s: %d %s", name, a.status, a.body)
		}
	}
	if strings.Contains(logs.String(), "xxxx") {
		t.Fatal("a body was logged")
	}
}

func TestToolsServe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveTools(ctx, ln, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	base := "http://" + ln.Addr().String()
	resp, err := http.Post(base+"/v1/check", "application/json", strings.NewReader(appYAML(badApp)))
	if err != nil {
		t.Fatal(err)
	}
	var got problemsAnswer
	err = json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || len(got.Problems) == 0 {
		t.Fatalf("over the network: %d %v %v", resp.StatusCode, err, got)
	}
	var p spec.Problem = got.Problems[0]
	if !strings.HasPrefix(p.Path, "collections.a.") {
		t.Fatalf("the first problem: %+v", p)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the tools stopped with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the tools did not stop")
	}
	if code, _, stderr := runCmd("tools", "x"); code != 2 || !strings.Contains(stderr, "no arguments") {
		t.Fatalf("tools with an argument: %d %s", code, stderr)
	}
}
