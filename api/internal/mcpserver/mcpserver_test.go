package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/store"
)

const token = "the-gateways-secret"

type fixture struct {
	st      *storefake.Store
	srv     *httptest.Server
	project store.Project
	conv    string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st := storefake.New(nil)
	ctx := context.Background()
	u, _ := st.UpsertGoogleUser(ctx, "ana@bakery.example", "Ana", "sub-1")
	p, err := st.CreateProject(ctx, u.ID, "Ana's Bakery")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddConversation(ctx, p.ID, "conv-1"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(st, token))
	t.Cleanup(srv.Close)
	return &fixture{st: st, srv: srv, project: p, conv: "conv-1"}
}

type answer struct {
	status int
	header http.Header
	body   map[string]any
	raw    string
}

func (f *fixture) post(t *testing.T, body string, headers map[string]string) answer {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, f.srv.URL, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(ConversationHeader, f.conv)
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	a := answer{status: resp.StatusCode, header: resp.Header, raw: string(raw)}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a.body); err != nil {
			t.Fatalf("an answer that is not JSON: %s", raw)
		}
	}
	return a
}

func rpc(method string, params any) string {
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": params})
	return string(raw)
}

func call(name string, args any) string {
	return rpc("tools/call", map[string]any{"name": name, "arguments": args})
}

// toolResult is a tools/call result: its text, and whether it is an error.
func toolResult(t *testing.T, a answer) (string, bool, map[string]any) {
	t.Helper()
	if a.status != 200 {
		t.Fatalf("status %d: %s", a.status, a.raw)
	}
	res, ok := a.body["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %s", a.raw)
	}
	content := res["content"].([]any)
	text := content[0].(map[string]any)["text"].(string)
	isErr, _ := res["isError"].(bool)
	var parsed map[string]any
	if !isErr {
		if err := json.Unmarshal([]byte(text), &parsed); err != nil {
			t.Fatalf("a result whose text is not JSON: %s", text)
		}
	}
	return text, isErr, parsed
}

func TestInitializeEchoesTheVersionItServes(t *testing.T) {
	f := newFixture(t)
	for asked, want := range map[string]string{
		"2025-11-25": "2025-11-25", "2025-06-18": "2025-06-18", "2025-03-26": "2025-03-26",
		"2024-11-05": "2025-11-25", "": "2025-11-25", "2099-01-01": "2025-11-25",
	} {
		a := f.post(t, rpc("initialize", map[string]any{
			"protocolVersion": asked, "capabilities": map[string]any{},
			"clientInfo": map[string]any{"name": "opencode", "version": "1.19.5"},
		}), map[string]string{"Mcp-Session-Id": "a-session-it-ignores"})
		res := a.body["result"].(map[string]any)
		if a.status != 200 || res["protocolVersion"] != want {
			t.Errorf("asked %q: %d %v", asked, a.status, res["protocolVersion"])
		}
		if caps := res["capabilities"].(map[string]any); caps["tools"] == nil {
			t.Errorf("capabilities = %v", caps)
		}
		if a.body["id"] != float64(7) || a.body["jsonrpc"] != "2.0" {
			t.Errorf("envelope = %v", a.body)
		}
		if a.header.Get("Mcp-Session-Id") != "" {
			t.Error("a session was given: the server is stateless")
		}
	}
}

func TestANotificationIsAccepted(t *testing.T) {
	f := newFixture(t)
	a := f.post(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if a.status != http.StatusAccepted || a.raw != "" {
		t.Fatalf("%d %q", a.status, a.raw)
	}
}

func TestPing(t *testing.T) {
	f := newFixture(t)
	a := f.post(t, rpc("ping", nil), nil)
	if a.status != 200 || a.body["result"] == nil {
		t.Fatalf("%d %s", a.status, a.raw)
	}
}

func TestGETAndDELETEAre405(t *testing.T) {
	f := newFixture(t)
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		req, _ := http.NewRequest(m, f.srv.URL, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "POST" {
			t.Errorf("%s: %d, Allow %q", m, resp.StatusCode, resp.Header.Get("Allow"))
		}
	}
}

func TestAWrongTokenIsRefused(t *testing.T) {
	f := newFixture(t)
	for name, auth := range map[string]string{
		"none": "", "wrong": "Bearer not-it", "longer": "Bearer " + token + "x", "not bearer": "Basic " + token, "bare": token,
	} {
		h := map[string]string{"Authorization": auth}
		if auth == "" {
			h["Authorization"] = ""
		}
		a := f.post(t, rpc("tools/list", nil), h)
		if a.status != http.StatusUnauthorized || a.body["error"] == nil {
			t.Errorf("%s: %d %s", name, a.status, a.raw)
		}
	}
	// "" takes any caller.
	srv := httptest.NewServer(New(f.st, ""))
	defer srv.Close()
	resp, err := http.Post(srv.URL, "application/json", strings.NewReader(rpc("ping", nil)))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("an open server refused: %v %v", resp, err)
	}
	resp.Body.Close()
}

func TestToolsList(t *testing.T) {
	f := newFixture(t)
	a := f.post(t, rpc("tools/list", map[string]any{}), nil)
	res := a.body["result"].(map[string]any)
	list := res["tools"].([]any)
	names := map[string]map[string]any{}
	for _, raw := range list {
		tl := raw.(map[string]any)
		names[tl["name"].(string)] = tl
		if tl["description"] == "" {
			t.Errorf("%s has no description", tl["name"])
		}
		if schema := tl["inputSchema"].(map[string]any); schema["type"] != "object" {
			t.Errorf("%s's schema = %v", tl["name"], schema)
		}
	}
	for _, want := range []string{"get_project", "propose_spec", "get_build_status", "propose_change"} {
		if names[want] == nil {
			t.Errorf("no %s", want)
		}
	}
	if len(list) != 4 {
		t.Errorf("%d tools", len(list))
	}
	props := names["propose_spec"]["inputSchema"].(map[string]any)["properties"].(map[string]any)
	for field, max := range map[string]float64{"title": 120, "summary": 600, "markdown": 20000} {
		if props[field].(map[string]any)["maxLength"] != max {
			t.Errorf("propose_spec.%s maxLength = %v", field, props[field])
		}
	}
	desc := names["propose_change"]["inputSchema"].(map[string]any)["properties"].(map[string]any)["description"].(map[string]any)
	if desc["maxLength"] != float64(4000) {
		t.Errorf("propose_change.description = %v", desc)
	}
	// A list is the same without a conversation.
	if b := f.post(t, rpc("tools/list", nil), map[string]string{ConversationHeader: ""}); b.status != 200 {
		t.Fatalf("%d", b.status)
	}
}

func TestEveryToolWithoutAConversationSaysSo(t *testing.T) {
	f := newFixture(t)
	for _, conv := range []string{"", "someone-elses"} {
		for _, name := range []string{"get_project", "propose_spec", "get_build_status", "propose_change"} {
			text, isErr, _ := toolResult(t, f.post(t, call(name, map[string]any{"title": "x", "summary": "y", "markdown": "z", "description": "d"}),
				map[string]string{ConversationHeader: conv}))
			if !isErr || text != NotOurs {
				t.Errorf("%s with conversation %q: %v %q", name, conv, isErr, text)
			}
		}
	}
}

func TestProposeSpec(t *testing.T) {
	f := newFixture(t)
	text, isErr, res := toolResult(t, f.post(t, call("propose_spec", map[string]any{
		"title": "Ana's Bakery orders", "summary": "Customers order cakes; Ana sees the orders.",
		"markdown": "# Ana's Bakery\n\n## Pages\n- Order a cake",
	}), nil))
	if isErr {
		t.Fatal(text)
	}
	if res["spec_version"] != float64(1) || !strings.Contains(res["note"].(string), "Build it") {
		t.Fatalf("result = %v", res)
	}
	sp, _ := f.st.LatestSpec(context.Background(), f.project.ID)
	if sp.Title != "Ana's Bakery orders" || sp.Status != store.SpecProposed {
		t.Fatalf("spec = %+v", sp)
	}
	p, _ := f.st.Project(context.Background(), f.project.ID)
	if p.Status != store.ProjectSpecProposed {
		t.Fatalf("project = %s", p.Status)
	}
	// Again: version 2, the first superseded.
	_, _, res = toolResult(t, f.post(t, call("propose_spec", map[string]any{"title": "t", "summary": "s", "markdown": "m"}), nil))
	if res["spec_version"] != float64(2) {
		t.Fatalf("second = %v", res)
	}
}

func TestProposeSpecsRefusals(t *testing.T) {
	f := newFixture(t)
	long := func(n int) string { return strings.Repeat("é", n) } // characters, not bytes
	cases := map[string]struct {
		args any
		want string
	}{
		"no title":         {map[string]any{"summary": "s", "markdown": "m"}, "title is required."},
		"blank title":      {map[string]any{"title": "  ", "summary": "s", "markdown": "m"}, "title is required."},
		"title not text":   {map[string]any{"title": 5, "summary": "s", "markdown": "m"}, "title must be text."},
		"title too long":   {map[string]any{"title": long(121), "summary": "s", "markdown": "m"}, "title is at most 120 characters; this one is 121."},
		"summary too long": {map[string]any{"title": "t", "summary": long(601), "markdown": "m"}, "summary is at most 600"},
		"spec too long":    {map[string]any{"title": "t", "summary": "s", "markdown": long(20001)}, "markdown is at most 20000"},
		"an extra field":   {map[string]any{"title": "t", "summary": "s", "markdown": "m", "build": true}, "takes no argument build"},
		"not an object":    {[]string{"t"}, "not a JSON object"},
	}
	for name, c := range cases {
		text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", c.args), nil))
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %v %q", name, isErr, text)
		}
	}
	// At its limits it is taken.
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", map[string]any{"title": long(120), "summary": long(600), "markdown": long(20000)}), nil)); isErr {
		t.Fatalf("at the limits: %s", text)
	}
	// Not while it builds, nor once it is live.
	for _, st := range []store.ProjectStatus{store.ProjectBuilding, store.ProjectLive, store.ProjectChanging} {
		p, _ := f.st.Project(context.Background(), f.project.ID)
		p.Status = st
		_ = f.st.UpdateProject(context.Background(), p)
		text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", map[string]any{"title": "t", "summary": "s", "markdown": "m"}), nil))
		if !isErr || text == "" {
			t.Errorf("%s: %v %q", st, isErr, text)
		}
	}
}

func TestProposeChangeOnlyForALiveApp(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "Add a cake gallery."}), nil))
	if !isErr || !strings.Contains(text, "only for a live app") || !strings.Contains(text, "chatting") {
		t.Fatalf("a chatting project: %v %q", isErr, text)
	}
	p, _ := f.st.Project(ctx, f.project.ID)
	p.Status, p.LiveURL = store.ProjectChanging, "https://web-bakery.example"
	_ = f.st.UpdateProject(ctx, p)
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "x"}), nil)); !isErr || !strings.Contains(text, "being made now") {
		t.Fatalf("while changing: %q", text)
	}
	p.Status = store.ProjectLive
	_ = f.st.UpdateProject(ctx, p)
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": strings.Repeat("a", 4001)}), nil)); !isErr || !strings.Contains(text, "at most 4000") {
		t.Fatalf("too long: %q", text)
	}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{}), nil)); !isErr || text != "description is required." {
		t.Fatalf("none: %q", text)
	}
	text, isErr, res := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "Add a cake gallery."}), nil))
	if isErr {
		t.Fatal(text)
	}
	ch, _ := f.st.LatestChange(ctx, f.project.ID)
	if res["change_id"] != ch.ID || ch.Description != "Add a cake gallery." || !strings.Contains(res["note"].(string), "accept") {
		t.Fatalf("result = %v, change %+v", res, ch)
	}
}

func TestGetProject(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, _, res := toolResult(t, f.post(t, call("get_project", nil), nil))
	proj := res["project"].(map[string]any)
	if proj["name"] != "Ana's Bakery" || proj["status"] != "chatting" || res["spec"] != nil || res["build"] != nil || res["change"] != nil {
		t.Fatalf("a new project: %v", res)
	}
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, "Orders", "Cakes", "# Spec", nil)
	_, _ = f.st.AcceptSpec(ctx, sp.ID)
	b, _ := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildInitial, SpecID: sp.ID, Stage: store.StageRun, PRURL: "https://github.com/x/y/pull/1"})
	_, _ = f.st.ProposeChange(ctx, f.project.ID, "Add a gallery")
	_, _, res = toolResult(t, f.post(t, call("get_project", map[string]any{}), nil))
	if s := res["spec"].(map[string]any); s["version"] != float64(1) || s["title"] != "Orders" || s["summary"] != "Cakes" || s["status"] != "accepted" {
		t.Fatalf("spec = %v", s)
	}
	if bv := res["build"].(map[string]any); bv["status"] != "queued" || bv["stage"] != "run" || bv["pr_url"] != "https://github.com/x/y/pull/1" {
		t.Fatalf("build = %v", bv)
	}
	if c := res["change"].(map[string]any); c["description"] != "Add a gallery" || c["status"] != "proposed" {
		t.Fatalf("change = %v", c)
	}
	// A build ended is still the newest.
	b.Status, b.Error = store.BuildFailed, "The builder could not finish the app: it ran out of time."
	_ = f.st.UpdateBuild(ctx, b)
	_, _, res = toolResult(t, f.post(t, call("get_project", nil), nil))
	if bv := res["build"].(map[string]any); bv["status"] != "failed" || bv["error"] != b.Error {
		t.Fatalf("an ended build = %v", bv)
	}
}

func TestGetBuildStatus(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, _, res := toolResult(t, f.post(t, call("get_build_status", nil), nil))
	if res["status"] != "none" || len(res["events"].([]any)) != 0 {
		t.Fatalf("no build: %v", res)
	}
	b, _ := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildInitial})
	b.Status, b.Stage = store.BuildRunning, store.StageRun
	_ = f.st.UpdateBuild(ctx, b)
	for i := 0; i < 14; i++ {
		_ = f.st.AddBuildEvent(ctx, b.ID, store.StageRun, "line "+string(rune('a'+i)))
	}
	_, _, res = toolResult(t, f.post(t, call("get_build_status", nil), nil))
	events := res["events"].([]any)
	if res["status"] != "running" || res["stage"] != "run" || len(events) != 10 {
		t.Fatalf("status = %v", res)
	}
	if first, last := events[0].(map[string]any), events[9].(map[string]any); first["message"] != "line e" || last["message"] != "line n" || last["stage"] != "run" || last["at"] == "" {
		t.Fatalf("events = %v … %v", first, last)
	}
}

func TestAStoreThatFailsIsASentence(t *testing.T) {
	f := newFixture(t)
	f.st.Fail = func(string) error { return errors.New("the database is down") }
	text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", map[string]any{"title": "t", "summary": "s", "markdown": "m"}), nil))
	if !isErr || strings.Contains(text, "database") || !strings.Contains(text, "Try again") {
		t.Fatalf("%v %q", isErr, text)
	}
}

func TestWhatIsNoToolOrMethod(t *testing.T) {
	f := newFixture(t)
	a := f.post(t, call("build_it", nil), nil)
	if e := a.body["error"].(map[string]any); a.status != 200 || e["code"] != float64(codeInvalidParams) || !strings.Contains(e["message"].(string), "build_it") {
		t.Fatalf("an unknown tool: %d %s", a.status, a.raw)
	}
	a = f.post(t, rpc("resources/list", nil), nil)
	if e := a.body["error"].(map[string]any); e["code"] != float64(codeMethodNotFound) {
		t.Fatalf("an unknown method: %s", a.raw)
	}
	for body, want := range map[string]int{
		`[` + rpc("ping", nil) + `]`:            http.StatusBadRequest,
		`not json`:                              http.StatusBadRequest,
		`{"jsonrpc":"1.0","id":1,"method":"x"}`: http.StatusBadRequest,
		`{"jsonrpc":"2.0","id":1}`:              http.StatusBadRequest,
	} {
		if a := f.post(t, body, nil); a.status != want || a.body["error"] == nil {
			t.Errorf("%q: %d %s", body, a.status, a.raw)
		}
	}
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", maxBody) + `"}}`
	if a := f.post(t, big, nil); a.status != http.StatusRequestEntityTooLarge {
		t.Errorf("a body past 1 MiB: %d", a.status)
	}
}

func TestTheStatelessRevision(t *testing.T) {
	f := newFixture(t)
	meta := map[string]any{"_meta": map[string]any{metaProtocolVersion: versionStateless}}
	a := f.post(t, rpc("server/discover", meta), nil)
	res := a.body["result"].(map[string]any)
	if res["resultType"] != "complete" || res["supportedVersions"] == nil {
		t.Fatalf("discover = %s", a.raw)
	}
	a = f.post(t, rpc("tools/call", map[string]any{"name": "get_project", "arguments": map[string]any{}, "_meta": meta["_meta"]}), nil)
	res = a.body["result"].(map[string]any)
	if res["resultType"] != "complete" || res["isError"] != false {
		t.Fatalf("a stateless call = %s", a.raw)
	}
	if a := f.post(t, rpc("prompts/list", meta), nil); a.status != http.StatusNotFound {
		t.Fatalf("a stateless unknown method: %d", a.status)
	}
}

// What OpenCode (1.19.5, through the agent gateway) sends: initialize with
// 2025-11-25, the initialized notification, tools/list, then calls, each
// with the session the transport keeps, here never given.
func TestASessionAsOpenCodeOpensIt(t *testing.T) {
	f := newFixture(t)
	h := map[string]string{"MCP-Protocol-Version": "2025-11-25"}
	if a := f.post(t, rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "opencode", "version": "1.19.5"}}), nil); a.status != 200 {
		t.Fatal(a.raw)
	}
	if a := f.post(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, h); a.status != 202 {
		t.Fatal(a.status)
	}
	if a := f.post(t, rpc("tools/list", map[string]any{}), h); a.status != 200 {
		t.Fatal(a.raw)
	}
	_, isErr, res := toolResult(t, f.post(t, call("get_project", map[string]any{}), h))
	if isErr || res["project"] == nil {
		t.Fatalf("%v", res)
	}
}
