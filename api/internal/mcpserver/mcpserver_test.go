package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

const token = "the-gateways-secret"

type fixture struct {
	st      *storefake.Store
	srv     *httptest.Server
	project store.Project
	conv    string
}

// newFixture is a project of a customer on Pro, whose tools take every
// spec and design RAK had before plans.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureOn(t, plans.Pro)
}

// newFixtureOn is a project of a customer on plan.
func newFixtureOn(t *testing.T, plan plans.ID) *fixture {
	t.Helper()
	st := storefake.New(nil)
	ctx := context.Background()
	u, _ := st.UpsertGoogleUser(ctx, "ana@bakery.example", "Ana", "sub-1")
	if plan != plans.Free {
		until := time.Now().AddDate(1, 0, 0)
		if _, _, err := st.SetPlan(ctx, u.ID, plan, &until, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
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
	for _, want := range toolNames {
		if names[want] == nil {
			t.Errorf("no %s", want)
		}
	}
	if len(list) != len(toolNames) {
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
		for _, name := range toolNames {
			text, isErr, _ := toolResult(t, f.post(t, call(name, map[string]any{"title": "x", "summary": "y", "markdown": "z", "description": "d"}),
				map[string]string{ConversationHeader: conv}))
			if !isErr || text != NotOurs {
				t.Errorf("%s with conversation %q: %v %q", name, conv, isErr, text)
			}
		}
	}
}

// toolNames are the planner's tools, as tools/list names them.
var toolNames = []string{"get_project", "ask_questions", "propose_spec", "propose_palettes", "propose_design",
	"get_reference", "get_build_status", "propose_change", "get_image", "list_images", "mark_asset", "propose_logos",
	"start_redesign", "view_screen"}

// twoSteps are the steps a spec of the tests is built in.
var twoSteps = []any{
	map[string]any{"title": "Order a cake", "description": "The home page, the cakes, and an order form."},
	map[string]any{"title": "Ana's orders", "description": "A page where Ana sees the orders."},
}

// specArgs are propose_spec's arguments, with steps.
func specArgs(title, summary, markdown string) map[string]any {
	return map[string]any{"kind": "web_app", "title": title, "summary": summary, "markdown": markdown, "steps": twoSteps}
}

func TestProposeSpec(t *testing.T) {
	f := newFixture(t)
	text, isErr, res := toolResult(t, f.post(t, call("propose_spec", specArgs(
		"Ana's Bakery orders", "Customers order cakes; Ana sees the orders.", "# Ana's Bakery\n\n## Pages\n- Order a cake")), nil))
	if isErr {
		t.Fatal(text)
	}
	if note := res["note"].(string); res["spec_version"] != float64(1) || !strings.Contains(note, "propose_palettes") ||
		!strings.Contains(note, "2 steps") || strings.Contains(note, "Build it") {
		t.Fatalf("result = %v", res)
	}
	sp, _ := f.st.LatestSpec(context.Background(), f.project.ID)
	if sp.Title != "Ana's Bakery orders" || sp.Status != store.SpecProposed || len(sp.Steps) != 2 ||
		sp.Steps[1] != (store.Step{Title: "Ana's orders", Description: "A page where Ana sees the orders."}) {
		t.Fatalf("spec = %+v", sp)
	}
	p, _ := f.st.Project(context.Background(), f.project.ID)
	if p.Status != store.ProjectSpecProposed {
		t.Fatalf("project = %s", p.Status)
	}
	// Again: version 2, the first superseded.
	_, _, res = toolResult(t, f.post(t, call("propose_spec", specArgs("t", "s", "m")), nil))
	if res["spec_version"] != float64(2) {
		t.Fatalf("second = %v", res)
	}
}

func TestProposeSpecsRefusals(t *testing.T) {
	f := newFixture(t)
	long := func(n int) string { return strings.Repeat("é", n) } // characters, not bytes
	with := func(change map[string]any) map[string]any {
		args := specArgs("t", "s", "m")
		for k, v := range change {
			if v == nil {
				delete(args, k)
			} else {
				args[k] = v
			}
		}
		return args
	}
	step := func(title, description any) map[string]any {
		return map[string]any{"title": title, "description": description}
	}
	cases := map[string]struct {
		args any
		want string
	}{
		"no title":         {with(map[string]any{"title": nil}), "title is required."},
		"blank title":      {with(map[string]any{"title": "  "}), "title is required."},
		"title not text":   {with(map[string]any{"title": 5}), "title must be text."},
		"title too long":   {with(map[string]any{"title": long(121)}), "title is at most 120 characters; this one is 121."},
		"summary too long": {with(map[string]any{"summary": long(601)}), "summary is at most 600"},
		"spec too long":    {with(map[string]any{"markdown": long(20001)}), "markdown is at most 20000"},
		"an extra field":   {with(map[string]any{"build": true}), "takes no argument build"},
		"not an object":    {[]string{"t"}, "not a JSON object"},
		"no steps":         {with(map[string]any{"steps": nil}), "steps is required."},
		"steps not a list": {with(map[string]any{"steps": "one"}), "steps must be a list."},
		"no step":          {with(map[string]any{"steps": []any{}}), "steps holds at least 1; this one holds 0."},
		"a backend of words": {with(map[string]any{"steps": []any{step("a", "b"), map[string]any{"title": "a", "description": "b", "backend": "yes"}}}),
			"steps[1].backend must be true or false."},
		// On every plan, step 1 is the frontend alone.
		"step 1 on the server": {with(map[string]any{"steps": []any{map[string]any{"title": "a", "description": "b", "backend": true}, step("c", "d")}}),
			"steps[0].backend is true, and step 1 is the frontend alone (backend false)"},
		"seven steps": {with(map[string]any{"steps": []any{step("a", "b"), step("a", "b"), step("a", "b"), step("a", "b"),
			step("a", "b"), step("a", "b"), step("a", "b")}}), "steps holds at most 6; this one holds 7."},
		"a step not an object":    {with(map[string]any{"steps": []any{"a", step("a", "b")}}), "steps[0] must be an object."},
		"a step with no title":    {with(map[string]any{"steps": []any{step("a", "b"), step(nil, "b")}}), "steps[1].title is required."},
		"a step's title too long": {with(map[string]any{"steps": []any{step(long(81), "b"), step("a", "b")}}), "steps[0].title is at most 80 characters; this one is 81."},
		"a step's text too long":  {with(map[string]any{"steps": []any{step("a", long(601)), step("a", "b")}}), "steps[0].description is at most 600"},
		"a step's extra field":    {with(map[string]any{"steps": []any{step("a", "b"), map[string]any{"title": "a", "description": "b", "when": 1}}}), "steps[1] takes no field when."},
	}
	for name, c := range cases {
		text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", c.args), nil))
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %v %q", name, isErr, text)
		}
	}
	if sp, err := f.st.LatestSpec(context.Background(), f.project.ID); err == nil {
		t.Fatalf("a refused spec was kept: %+v", sp)
	}
	// At its limits it is taken.
	six := []any{step(long(80), long(600)), step("b", "b"), step("c", "c"), step("d", "d"), step("e", "e"), step("f", "f")}
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", map[string]any{"kind": "landing_page", "title": long(120), "summary": long(600),
		"markdown": long(20000), "steps": six}), nil)); isErr {
		t.Fatalf("at the limits: %s", text)
	}
	// Not while it builds, nor once it is live.
	for _, st := range []store.ProjectStatus{store.ProjectBuilding, store.ProjectLive, store.ProjectChanging} {
		p, _ := f.st.Project(context.Background(), f.project.ID)
		p.Status = st
		_ = f.st.UpdateProject(context.Background(), p)
		text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", specArgs("t", "s", "m")), nil))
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
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Orders", "Cakes", "# Spec",
		[]store.Step{{Title: "Order a cake", Description: "d1"}, {Title: "Ana's orders", Description: "d2"}, {Title: "Gallery", Description: "d3"}})
	_, _ = f.st.AcceptSpec(ctx, sp.ID)
	b, _ := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildStep, Step: 2, SpecID: sp.ID, Stage: store.StageRun, PRURL: "https://github.com/x/y/pull/1"})
	_, _ = f.st.ProposeChange(ctx, f.project.ID, "Add a gallery")
	_, _, res = toolResult(t, f.post(t, call("get_project", map[string]any{}), nil))
	if s := res["spec"].(map[string]any); s["version"] != float64(1) || s["title"] != "Orders" || s["summary"] != "Cakes" || s["status"] != "accepted" ||
		len(s["steps"].([]any)) != 3 || s["steps"].([]any)[1].(map[string]any)["title"] != "Ana's orders" {
		t.Fatalf("spec = %v", s)
	}
	if bv := res["build"].(map[string]any); bv["status"] != "queued" || bv["stage"] != "run" || bv["pr_url"] != "https://github.com/x/y/pull/1" ||
		bv["step"] != "step 2 of 3: Ana's orders" || bv["kind"] != "step" {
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
	_, _, res = toolResult(t, f.post(t, call("get_build_status", nil), nil))
	if step, _ := res["step"].(string); !strings.Contains(step, "chooses a design") {
		t.Fatalf("the background build's step %q", step)
	}
	sp, _ := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Orders", "Cakes", "# Spec", nil)
	b.SpecID, b.Step = sp.ID, 1
	b.Status, b.Stage = store.BuildRunning, store.StageRun
	_ = f.st.UpdateBuild(ctx, b)
	for i := 0; i < 14; i++ {
		_ = f.st.AddBuildEvent(ctx, b.ID, store.StageRun, "line "+string(rune('a'+i)))
	}
	_, _, res = toolResult(t, f.post(t, call("get_build_status", nil), nil))
	events := res["events"].([]any)
	if res["status"] != "running" || res["stage"] != "run" || len(events) != 10 || res["step"] != "step 1 of 1" {
		t.Fatalf("status = %v", res)
	}
	if first, last := events[0].(map[string]any), events[9].(map[string]any); first["message"] != "line e" || last["message"] != "line n" || last["stage"] != "run" || last["at"] == "" {
		t.Fatalf("events = %v … %v", first, last)
	}
}

func TestAStoreThatFailsIsASentence(t *testing.T) {
	f := newFixture(t)
	f.st.Fail = func(string) error { return errors.New("the database is down") }
	text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", specArgs("t", "s", "m")), nil))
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

// A spec proposed now is changed by edits, what they leave out staying as it
// was, and keep_look carries the palette the customer chose over, with the
// designs made in it; without one, the planner is told to propose palettes.
func TestProposeSpecEditsAndKeepsTheLook(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	md := "# Ana's Bakery\n\n## Pages\n- Order a cake\n- See the cakes"
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", specArgs("Ana's Bakery", "Cakes to order.", md)), nil)); isErr {
		t.Fatal(text)
	}

	edit := func(find, replace string) map[string]any { return map[string]any{"find": find, "replace": replace} }
	text, isErr, res := toolResult(t, f.post(t, call("propose_spec", map[string]any{
		"edits": []any{edit("- Order a cake", "- Order a cake or bread"), edit("\n- See the cakes", "")}}), nil))
	if isErr {
		t.Fatal(text)
	}
	sp, _ := f.st.LatestSpec(ctx, f.project.ID)
	if res["spec_version"] != float64(2) || sp.Markdown != "# Ana's Bakery\n\n## Pages\n- Order a cake or bread" ||
		sp.Title != "Ana's Bakery" || sp.Summary != "Cakes to order." || len(sp.Steps) != 2 {
		t.Fatalf("edited %v: %+v", res, sp)
	}
	if note := res["note"].(string); !strings.Contains(note, "propose_palettes") {
		t.Fatalf("no palette to keep, and the note says %q", note)
	}

	// keep_look with no palette chosen: the note says so, and asks for palettes.
	_, _, res = toolResult(t, f.post(t, call("propose_spec", map[string]any{"title": "Ana's Bakehouse",
		"edits": []any{edit("bread", "bread and buns")}, "keep_look": true}), nil))
	if note := res["note"].(string); !strings.Contains(note, "No palette had been chosen") || !strings.Contains(note, "propose_palettes") {
		t.Fatalf("keep_look with no palette: %q", note)
	}
	if sp, _ = f.st.LatestSpec(ctx, f.project.ID); sp.Title != "Ana's Bakehouse" || sp.Palette != nil {
		t.Fatalf("spec %+v", sp)
	}

	// The customer chooses a palette; a change keeping the look keeps it.
	chosen := store.Palette{Name: "Sunrise", Mood: "Warm"}
	if _, err := f.st.ChooseSpecPalette(ctx, sp.ID, chosen); err != nil {
		t.Fatal(err)
	}
	_, _, res = toolResult(t, f.post(t, call("propose_spec", map[string]any{
		"edits": []any{edit("buns", "buns, delivered")}, "keep_look": true}), nil))
	sp, _ = f.st.LatestSpec(ctx, f.project.ID)
	if note := res["note"].(string); res["spec_version"] != float64(4) || !strings.Contains(note, "Sunrise") ||
		!strings.Contains(note, "designs made in it kept") || sp.Palette == nil || sp.Palette.Name != "Sunrise" {
		t.Fatalf("kept look %v: %+v", res, sp)
	}
	// Without keep_look, the look is chosen again.
	_, _, res = toolResult(t, f.post(t, call("propose_spec", map[string]any{"edits": []any{edit("delivered", "delivered daily")}}), nil))
	if sp, _ = f.st.LatestSpec(ctx, f.project.ID); sp.Palette != nil || !strings.Contains(res["note"].(string), "propose_palettes") {
		t.Fatalf("without keep_look: %v %+v", res, sp)
	}

	// Each refused, and so nothing changes between them.
	for _, c := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"both", map[string]any{"markdown": "m", "edits": []any{edit("a", "b")}}, "not both"},
		{"neither", map[string]any{"title": "t", "summary": "s", "steps": twoSteps}, "markdown is required."},
		{"not there", map[string]any{"edits": []any{edit("pastries", "pies")}}, "edits[0].find is not in the spec"},
		{"twice", map[string]any{"edits": []any{edit("ake", "x")}}, "is in the spec 2 times"},
		{"blank find", map[string]any{"edits": []any{edit("  ", "x")}}, "edits[0].find is required"},
		{"an extra field", map[string]any{"edits": []any{map[string]any{"find": "Ana's", "replace": "x", "all": true}}}, "takes no field all"},
		{"no edits", map[string]any{"edits": []any{}}, "edits holds at least 1"},
		{"emptied", map[string]any{"edits": []any{edit(sp.Markdown, "")}}, "leave the spec empty"},
		{"keep_look text", map[string]any{"edits": []any{edit("Pages", "x")}, "keep_look": "yes"}, "keep_look must be true or false."},
	} {
		text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", c.args), nil))
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %v %q", c.name, isErr, text)
		}
	}
	if after, _ := f.st.LatestSpec(ctx, f.project.ID); after.Version != sp.Version {
		t.Fatalf("a refused edit was kept: version %d", after.Version)
	}

	// With no spec proposed there is nothing to edit.
	g := newFixture(t)
	text, isErr, _ = toolResult(t, g.post(t, call("propose_spec", map[string]any{"edits": []any{edit("a", "b")}}), nil))
	if !isErr || !strings.Contains(text, "no spec proposed to edit") {
		t.Fatalf("no spec: %v %q", isErr, text)
	}
}

// A spec is a landing page or a web app: a whole spec says which, an edit
// keeps it unless it says otherwise, get_project reads it, and a change of
// kind keeps no look, since a landing page's designs are no web app's.
func TestProposeSpecsKind(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)

	// The schema offers the store's kinds, and nothing else.
	for _, raw := range f.post(t, rpc("tools/list", map[string]any{}), nil).body["result"].(map[string]any)["tools"].([]any) {
		tl := raw.(map[string]any)
		if tl["name"] != "propose_spec" {
			continue
		}
		kind := tl["inputSchema"].(map[string]any)["properties"].(map[string]any)["kind"].(map[string]any)
		var enum []store.SpecKind
		for _, v := range kind["enum"].([]any) {
			enum = append(enum, store.SpecKind(v.(string)))
		}
		if !reflect.DeepEqual(enum, store.SpecKinds) || !strings.Contains(kind["description"].(string), "landing_page: one page") {
			t.Errorf("propose_spec.kind is %v", kind)
		}
	}

	args := specArgs("Crumb & Co.", "The bakery on one page.", "# Crumb & Co.\n\n## Pages\n- Home")
	for name, c := range map[string]struct {
		kind any
		want string
	}{
		"no kind":      {nil, "kind is required: landing_page, for one page"},
		"blank kind":   {" ", "kind is required"},
		"a word":       {"website", "kind is required"},
		"not text":     {true, "kind is required"},
		"an upper one": {"LANDING_PAGE", "kind is required"},
	} {
		a := map[string]any{}
		for k, v := range args {
			a[k] = v
		}
		if c.kind == nil {
			delete(a, "kind")
		} else {
			a["kind"] = c.kind
		}
		text, isErr, _ := toolResult(t, f.post(t, call("propose_spec", a), nil))
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %v %q", name, isErr, text)
		}
	}
	if _, err := f.st.LatestSpec(ctx, f.project.ID); err == nil {
		t.Fatal("a spec of no kind was kept")
	}

	args["kind"] = "landing_page"
	text, isErr, res := toolResult(t, f.post(t, call("propose_spec", args), nil))
	if isErr || res["kind"] != "landing_page" {
		t.Fatalf("a landing page: %v %q %v", isErr, text, res)
	}
	sp, _ := f.st.LatestSpec(ctx, f.project.ID)
	if sp.Kind != store.SpecLandingPage || !sp.IsLandingPage() {
		t.Fatalf("spec %+v", sp)
	}
	_, _, res = toolResult(t, f.post(t, call("get_project", nil), nil))
	if got := res["spec"].(map[string]any)["kind"]; got != "landing_page" {
		t.Fatalf("get_project's spec is of kind %v", got)
	}

	// An edit keeps the kind, and the look with keep_look.
	edit := func(find, replace string) map[string]any { return map[string]any{"find": find, "replace": replace} }
	if _, err := f.st.ChooseSpecPalette(ctx, sp.ID, store.Palette{Name: "Warm crust", Mood: "Warm"}); err != nil {
		t.Fatal(err)
	}
	_, _, res = toolResult(t, f.post(t, call("propose_spec", map[string]any{"edits": []any{edit("Home", "Home, and the menu")},
		"keep_look": true}), nil))
	if sp, _ = f.st.LatestSpec(ctx, f.project.ID); sp.Kind != store.SpecLandingPage || sp.Palette == nil || res["kind"] != "landing_page" {
		t.Fatalf("an edit of a landing page: %v, %+v", res, sp)
	}

	// An edit that makes it a web app keeps no look, keep_look or not.
	_, _, res = toolResult(t, f.post(t, call("propose_spec", map[string]any{"kind": "web_app",
		"edits": []any{edit("the menu", "orders")}, "keep_look": true}), nil))
	sp, _ = f.st.LatestSpec(ctx, f.project.ID)
	note, _ := res["note"].(string)
	if sp.Kind != store.SpecWebApp || sp.Palette != nil || !strings.Contains(note, "The spec is now a web app, and the designs were made for a landing page") ||
		!strings.Contains(note, "propose_palettes") {
		t.Fatalf("a landing page made a web app: %q, %+v", note, sp)
	}
	// And an edit's kind is refused as a whole spec's is.
	text, isErr, _ = toolResult(t, f.post(t, call("propose_spec", map[string]any{"kind": "shop", "edits": []any{edit("orders", "pickups")}}), nil))
	if !isErr || !strings.Contains(text, "kind is required") {
		t.Fatalf("an edit of no kind: %v %q", isErr, text)
	}
}
