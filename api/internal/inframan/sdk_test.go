package inframan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/inframan-tech/inframan-go"
)

// fakeInstance is an Inframan instance's API: each route answers as the
// backend's handler writes its answer, and every request is kept.
type fakeInstance struct {
	t        *testing.T
	mu       sync.Mutex
	handlers map[string]func(r request) (int, any)
	requests []request
}

type request struct {
	Method string
	Path   string
	Query  url.Values
	Body   map[string]any
	Auth   string
}

func newFakeInstance(t *testing.T) (*fakeInstance, *sdk.Client) {
	t.Helper()
	f := &fakeInstance{t: t, handlers: map[string]func(request) (int, any){}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := request{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Auth: r.Header.Get("Authorization")}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			if err := json.Unmarshal(raw, &req.Body); err != nil {
				t.Errorf("%s %s: a body that is not a JSON object: %s", r.Method, r.URL.Path, raw)
			}
		}
		f.mu.Lock()
		f.requests = append(f.requests, req)
		h := f.handlers[r.Method+" "+r.URL.Path]
		f.mu.Unlock()
		if h == nil {
			t.Errorf("an unexpected request: %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":"no such route"}`))
			return
		}
		status, body := h(req)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	c, err := sdk.New(srv.URL+"/api", sdk.WithTokenSource(sdk.StaticToken("rak-token")))
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *fakeInstance) on(method, path string, h func(r request) (int, any)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[method+" /api"+path] = h
}

func (f *fakeInstance) answer(method, path string, status int, body any) {
	f.on(method, path, func(request) (int, any) { return status, body })
}

func (f *fakeInstance) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		s := r.Method + " " + strings.TrimPrefix(r.Path, "/api")
		if len(r.Query) > 0 {
			s += "?" + r.Query.Encode()
		}
		out = append(out, s)
		if r.Auth != "Bearer rak-token" {
			f.t.Errorf("%s was not signed with the token: %q", s, r.Auth)
		}
	}
	return out
}

func (f *fakeInstance) body(method, path string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.requests {
		if r.Method == method && r.Path == "/api"+path {
			return r.Body
		}
	}
	f.t.Fatalf("no request %s %s", method, path)
	return nil
}

func sameCalls(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calls:\n got  %q\n want %q", got, want)
	}
}

// The answers, as the backend's handlers write them.

// fullApp is get_application's answer: a models.Application with its
// services (models.Service, service_type) and its infrastructure.
func fullApp(id string) map[string]any {
	return map[string]any{
		"id": id, "instance_id": "inst", "name": "bakery", "namespace": "bakery", "status": "active",
		"repo_url": "https://github.com/rak-apps/bakery.git", "branch": "main", "source": "repository",
		"infrastructure_id": "infra-prod", "traffic_mode": "latest", "kind": "repository",
		"services": []map[string]any{
			{"id": "svc-builder", "name": "builder", "service_type": "agent", "auto_domain": false, "port": 80},
			{"id": "svc-web", "name": "web", "service_type": "web", "auto_domain": true, "auto_domain_host": "web-bakery.prod-1234abcd.inframan.live"},
		},
		"created_at": "2026-11-25T10:00:00Z", "updated_at": "2026-11-25T10:00:00Z",
	}
}

// summary is one of list_applications' entries (capabilities.applicationSummary).
func summary(id, name, repo, infra string) map[string]any {
	return map[string]any{
		"id": id, "name": name, "namespace": name, "status": "active", "repo_url": repo, "branch": "main",
		"is_monorepo": false, "traffic_mode": "latest", "source": "repository", "last_release_branch": "",
		"infrastructure": map[string]any{"id": infra, "name": "Prod", "tag": "prod", "region": "asia-south1", "status": "READY"},
		"services":       []map[string]any{{"id": "svc-builder", "name": "builder", "type": "agent"}},
	}
}

func githubStatus() map[string]any {
	return map[string]any{"configured": true, "apps": []map[string]any{
		{"id": 2, "app_id": 1111, "slug": "inframan-og", "account_type": "Organization", "account_name": "og-inframan"},
		{"id": 3, "app_id": 2222, "slug": "inframan-rak", "account_type": "Organization", "account_name": "rak-apps"},
	}}
}

// pipeline is a models.Pipeline as its MarshalJSON writes it: the step
// arrays as arrays.
func pipeline(id, name, event, branch string, stages int) map[string]any {
	release := []any{}
	for i := 0; i < stages; i++ {
		release = append(release, map[string]any{"id": "promote", "type": "promote_images"})
	}
	return map[string]any{
		"id": id, "instance_id": "inst", "infrastructure_id": "infra-prod", "name": name, "status": "active",
		"trigger_event": event, "trigger_branch": branch,
		"pre_build_steps": []any{}, "pre_deploy_steps": []any{}, "post_deploy_steps": []any{}, "webhooks": []any{},
		"release_stages": release,
	}
}

func newPlatform(t *testing.T) (*fakeInstance, *sdkPlatform) {
	f, c := newFakeInstance(t)
	return f, NewSDK(c).(*sdkPlatform)
}

var bakery = CreateApplicationInput{Name: "bakery", Repository: "rak-apps/bakery", Branch: "main", InfrastructureID: "infra-prod"}

func TestCreateApplicationMakesItLinkedToRAKsPipeline(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/applications", 200, []any{})
	f.answer("GET", "/v1/capabilities/github/status", 200, githubStatus())
	f.answer("GET", "/v1/capabilities/pipelines", 200, []any{
		pipeline("pl-prod", "Prod (master)", "push", "master", 3),
		pipeline("pl-any", "Everything", "push", "*", 0),
		pipeline("pl-rak", "rak", "push", "main", 0),
	})
	f.answer("POST", "/v1/capabilities/applications", 200, map[string]any{
		"applications": []any{fullApp("app-1")},
		"note":         "One application per infrastructure across the pipelines you linked. Deploys fire on the next matching push.",
	})
	f.answer("GET", "/v1/capabilities/applications/app-1", 200, fullApp("app-1"))

	app, err := p.CreateApplication(context.Background(), bakery)
	if err != nil {
		t.Fatal(err)
	}
	sameCalls(t, f.calls(), []string{
		"GET /v1/capabilities/applications?infrastructure_id=infra-prod&repo_url=rak-apps%2Fbakery",
		"GET /v1/capabilities/github/status",
		"GET /v1/capabilities/pipelines?infrastructure_id=infra-prod",
		"POST /v1/capabilities/applications",
		"GET /v1/capabilities/applications/app-1",
	})
	// Every parameter is a string where the backend reads one with
	// Args.String: a number there would be read as nothing.
	want := map[string]any{"name": "bakery", "repo_url": "rak-apps/bakery", "branch": "main",
		"pipeline_ids": "pl-rak", "github_app_id": "3"}
	if got := f.body("POST", "/v1/capabilities/applications"); !reflect.DeepEqual(got, want) {
		t.Fatalf("create_application's body = %v, want %v", got, want)
	}
	wantApp := Application{ID: "app-1", Name: "bakery", Namespace: "bakery", Status: "active", Services: []Service{
		{ID: "svc-builder", Name: "builder", Type: "agent"},
		{ID: "svc-web", Name: "web", Type: "web", AutoDomainHost: "web-bakery.prod-1234abcd.inframan.live"},
	}}
	if !reflect.DeepEqual(app, wantApp) {
		t.Fatalf("app = %+v", app)
	}
}

func TestCreateApplicationWithItsPipelineAndGitHubAppGiven(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/applications", 200, []any{})
	f.answer("POST", "/v1/capabilities/applications", 201, map[string]any{"applications": []any{fullApp("app-1")}})
	f.answer("GET", "/v1/capabilities/applications/app-1", 200, fullApp("app-1"))
	in := bakery
	in.PipelineID, in.GitHubAppID = "pl-given", "7"
	if _, err := p.CreateApplication(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	// Nothing is looked up that was given.
	sameCalls(t, f.calls(), []string{
		"GET /v1/capabilities/applications?infrastructure_id=infra-prod&repo_url=rak-apps%2Fbakery",
		"POST /v1/capabilities/applications",
		"GET /v1/capabilities/applications/app-1",
	})
	want := map[string]any{"name": "bakery", "repo_url": "rak-apps/bakery", "branch": "main",
		"pipeline_ids": "pl-given", "github_app_id": "7"}
	if got := f.body("POST", "/v1/capabilities/applications"); !reflect.DeepEqual(got, want) {
		t.Fatalf("create_application's body = %v, want %v", got, want)
	}
}

func TestCreateApplicationReturnsTheOneThere(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/applications", 200, []any{
		summary("app-other", "bakery", "https://github.com/someone/bakery.git", "infra-prod"),
		summary("app-1", "bakery", "https://github.com/rak-apps/bakery.git", "infra-prod"),
	})
	f.answer("GET", "/v1/capabilities/applications/app-1", 200, fullApp("app-1"))
	app, err := p.CreateApplication(context.Background(), bakery)
	if err != nil || app.ID != "app-1" {
		t.Fatalf("app = %+v, %v", app, err)
	}
	sameCalls(t, f.calls(), []string{
		"GET /v1/capabilities/applications?infrastructure_id=infra-prod&repo_url=rak-apps%2Fbakery",
		"GET /v1/capabilities/applications/app-1",
	})
}

func TestCreateApplicationMadeByAnotherReplicaMeanwhile(t *testing.T) {
	f, p := newPlatform(t)
	lists := 0
	f.on("GET", "/v1/capabilities/applications", func(request) (int, any) {
		lists++
		if lists == 1 {
			return 200, []any{}
		}
		return 200, []any{summary("app-1", "bakery", "https://github.com/rak-apps/bakery.git", "infra-prod")}
	})
	f.answer("GET", "/v1/capabilities/github/status", 200, githubStatus())
	f.answer("GET", "/v1/capabilities/pipelines", 200, []any{pipeline("pl-rak", "rak", "push", "main", 0)})
	f.answer("POST", "/v1/capabilities/applications", 400, map[string]any{
		"error": `invalid application: an application named "bakery" already exists in this instance.`})
	f.answer("GET", "/v1/capabilities/applications/app-1", 200, fullApp("app-1"))
	app, err := p.CreateApplication(context.Background(), bakery)
	if err != nil || app.ID != "app-1" {
		t.Fatalf("app = %+v, %v", app, err)
	}
}

func TestCreateApplicationsRefusalIsTheBackendsWords(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/applications", 200, []any{})
	f.answer("GET", "/v1/capabilities/github/status", 200, githubStatus())
	f.answer("GET", "/v1/capabilities/pipelines", 200, []any{pipeline("pl-rak", "rak", "push", "main", 0)})
	f.answer("POST", "/v1/capabilities/applications", 400, map[string]any{
		"error": "invalid inframan.yaml: services.builder.agent.model is not a model"})
	_, err := p.CreateApplication(context.Background(), bakery)
	var e *sdk.Error
	if !errors.As(err, &e) || e.Status != 400 || !strings.Contains(e.Message, "invalid inframan.yaml") {
		t.Fatalf("err = %v", err)
	}
}

func TestChoosePipeline(t *testing.T) {
	steps := pipeline("pl-steps", "CI", "push", "main", 0)
	steps["pre_build_steps"] = []any{map[string]any{"name": "test", "image": "golang", "commands": []string{"go test"}}}
	disabled := pipeline("pl-off", "rak", "push", "main", 0)
	disabled["status"] = "disabled"
	cases := []struct {
		name      string
		pipelines []map[string]any
		want      string
	}{
		{"named, whatever its steps", []map[string]any{pipeline("pl-bare", "bare", "push", "main", 0), pipeline("pl-rak", "rak", "push", "main", 2)}, "pl-rak"},
		{"a bare one on the branch over a glob", []map[string]any{pipeline("pl-glob", "all", "push", "*", 0), pipeline("pl-main", "main", "push", "main", 0)}, "pl-main"},
		{"a bare glob", []map[string]any{pipeline("pl-glob", "all", "push", "m*", 0)}, "pl-glob"},
		{"never one with steps, stages or another trigger", []map[string]any{
			steps, pipeline("pl-prod", "Prod (master)", "push", "main", 3),
			pipeline("pl-pr", "PRs", "pull_request", "main", 0), pipeline("pl-dev", "dev", "push", "dev", 0), disabled}, ""},
		{"another infrastructure's", []map[string]any{func() map[string]any {
			p := pipeline("pl-x", "rak", "push", "main", 0)
			p["infrastructure_id"] = "infra-dev"
			return p
		}()}, ""},
	}
	for _, c := range cases {
		raw, _ := json.Marshal(c.pipelines)
		var pls []pipelineAnswer
		if err := json.Unmarshal(raw, &pls); err != nil {
			t.Fatal(err)
		}
		got, err := choosePipeline(pls, "infra-prod", "main", "rak")
		if got != c.want || (c.want == "") != (err != nil) {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
		if err != nil && !strings.Contains(err.Error(), `named "rak"`) {
			t.Errorf("%s: the refusal does not say what to make: %v", c.name, err)
		}
	}
}

func TestTheGitHubAppIsTheOneOnTheRepositorysOwner(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/github/status", 200, githubStatus())
	if id, err := p.githubApp(context.Background(), "rak-apps/bakery"); err != nil || id != 3 {
		t.Fatalf("id = %d, %v", id, err)
	}
	if _, err := p.githubApp(context.Background(), "elsewhere/bakery"); err == nil {
		t.Fatal("an App on another account was taken")
	}
	f.answer("GET", "/v1/capabilities/github/status", 200, map[string]any{"configured": true,
		"apps": []map[string]any{{"id": 9, "app_id": 1, "account_name": "solo"}}})
	if id, err := p.githubApp(context.Background(), "elsewhere/bakery"); err != nil || id != 9 {
		t.Fatalf("the only App: %d, %v", id, err)
	}
	f.answer("GET", "/v1/capabilities/github/status", 200, map[string]any{"configured": false, "apps": []any{}})
	if _, err := p.githubApp(context.Background(), "rak-apps/bakery"); err == nil {
		t.Fatal("no App, and no refusal")
	}
}

func TestAgent(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/agents/svc-builder", 200, map[string]any{
		"id": "svc-builder", "name": "builder", "application_id": "app-1", "mode": "on_demand",
		"status": "failing", "status_detail": "Its newest release failed: the image could not be pulled.",
		"budget": map[string]any{}, "spent": map[string]any{}, "triggers": []any{}, "recent_runs": []any{},
		"egress": map[string]any{"hosts": []any{}, "enforced": false}, "inframan": "none", "can_run": false,
	})
	a, err := p.Agent(context.Background(), "svc-builder")
	if err != nil || a != (Agent{ServiceID: "svc-builder", Status: "failing", StatusDetail: "Its newest release failed: the image could not be pulled."}) {
		t.Fatalf("agent = %+v, %v", a, err)
	}
	f.answer("GET", "/v1/capabilities/agents/svc-new", 404, map[string]any{
		"error": "No agent of that ID: it may have been removed from its application's inframan.yaml."})
	if a, err := p.Agent(context.Background(), "svc-new"); err != nil || a.Status != "not_released" {
		t.Fatalf("an agent not made yet: %+v, %v", a, err)
	}
	f.answer("GET", "/v1/capabilities/agents/svc-x", 500, map[string]any{"error": "Could not read the agent"})
	if _, err := p.Agent(context.Background(), "svc-x"); sdk.StatusOf(err) != 500 {
		t.Fatalf("a 500 was not an error: %v", err)
	}
}

// runView is an AgentRunView as handlers/agent_runs.go writes it.
func runView(id, status string) map[string]any {
	return map[string]any{
		"id": id, "service_id": "svc-builder", "service_name": "builder", "application_id": "app-1", "application_name": "bakery",
		"trigger": map[string]any{"type": "manual", "detail": "rak-api@rak.iam.gserviceaccount.com"},
		"status":  status, "status_detail": "", "queued_at": "2026-11-25T10:00:00Z",
		"duration_seconds": 0, "turns": 0, "cost_micros": 0, "usage": map[string]any{}, "summary": "",
		"version": "builder-v1", "deployment_id": "dep-1", "initiated_by": "rak-api", "awaiting_approval": 0,
		"pull_request": nil,
	}
}

func TestRunAgentAndReadTheRun(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("POST", "/v1/capabilities/agents/svc-builder/runs", 200, map[string]any{"run": runView("run-1", "queued")})
	run, err := p.RunAgent(context.Background(), "svc-builder", "Build the app SPEC.md describes.")
	if err != nil || run.ID != "run-1" || run.Status != RunQueued {
		t.Fatalf("run = %+v, %v", run, err)
	}
	if got := f.body("POST", "/v1/capabilities/agents/svc-builder/runs"); !reflect.DeepEqual(got, map[string]any{"input": "Build the app SPEC.md describes."}) {
		t.Fatalf("run_agent's body = %v", got)
	}

	done := runView("run-1", "succeeded")
	done["started_at"], done["ended_at"] = "2026-11-25T10:01:00Z", "2026-11-25T10:20:00Z"
	done["cost_micros"], done["summary"] = 2_920_000, "Built the bakery app."
	done["status_detail"] = "ignored on success"
	done["pull_request"] = map[string]any{"number": 4, "url": "https://github.com/rak-apps/bakery/pull/4", "branch": "inframan/agent-builder-1234abcd", "title": "Build the app", "state": "open"}
	done["events"], done["events_total"], done["next_offset"] = []any{}, 40, 1
	f.answer("GET", "/v1/capabilities/agents/svc-builder/runs/run-1", 200, map[string]any{"run": done})
	got, err := p.AgentRun(context.Background(), "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != RunSucceeded || got.CostMicros != 2_920_000 || got.Summary != "Built the bakery app." || got.Error != "" ||
		got.PullRequest == nil || got.PullRequest.Number != 4 || got.FinishedAt == nil || got.StartedAt == nil {
		t.Fatalf("run = %+v", got)
	}
	sameCalls(t, f.calls(), []string{
		"POST /v1/capabilities/agents/svc-builder/runs",
		"GET /v1/capabilities/agents/svc-builder/runs/run-1?limit=1&offset=0",
	})
}

func TestARunsServiceIsFoundOnAnotherReplica(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/agents", 200, map[string]any{"agents": []any{
		map[string]any{"id": "svc-docs", "mode": "always", "status": "ready"},
		map[string]any{"id": "svc-other", "mode": "on_demand", "status": "ready"},
		map[string]any{"id": "svc-builder", "mode": "on_demand", "status": "running"},
	}})
	f.answer("GET", "/v1/capabilities/agents/svc-other/runs", 200, map[string]any{"runs": []any{runView("run-0", "succeeded")}, "next_cursor": ""})
	f.answer("GET", "/v1/capabilities/agents/svc-builder/runs", 200, map[string]any{"runs": []any{runView("run-9", "running")}, "next_cursor": ""})
	failed := runView("run-9", "failed")
	failed["status_detail"] = "The run reached its limit of 60 turns: raise max_turns."
	f.answer("GET", "/v1/capabilities/agents/svc-builder/runs/run-9", 200, map[string]any{"run": failed})
	run, err := p.AgentRun(context.Background(), "run-9")
	if err != nil || run.Status != RunFailed || run.Error != "The run reached its limit of 60 turns: raise max_turns." {
		t.Fatalf("run = %+v, %v", run, err)
	}
	// Found once, it is remembered.
	if _, err := p.AgentRun(context.Background(), "run-9"); err != nil {
		t.Fatal(err)
	}
	sameCalls(t, f.calls(), []string{
		"GET /v1/capabilities/agents",
		"GET /v1/capabilities/agents/svc-other/runs?limit=25",
		"GET /v1/capabilities/agents/svc-builder/runs?limit=25",
		"GET /v1/capabilities/agents/svc-builder/runs/run-9?limit=1&offset=0",
		"GET /v1/capabilities/agents/svc-builder/runs/run-9?limit=1&offset=0",
	})

	// A run told of needs no search.
	g, q := newPlatform(t)
	q.RememberRun("run-9", "svc-builder")
	g.answer("GET", "/v1/capabilities/agents/svc-builder/runs/run-9", 200, map[string]any{"run": failed})
	if _, err := q.AgentRun(context.Background(), "run-9"); err != nil {
		t.Fatal(err)
	}
	sameCalls(t, g.calls(), []string{"GET /v1/capabilities/agents/svc-builder/runs/run-9?limit=1&offset=0"})
}

func TestAWaitingRunIsAwaitingApproval(t *testing.T) {
	r := runView("r", "running")
	r["awaiting_approval"] = 1
	raw, _ := json.Marshal(r)
	var a runAnswer
	_ = json.Unmarshal(raw, &a)
	if got := a.run().Status; got != RunAwaitingApproval {
		t.Fatalf("status = %s", got)
	}
}

func TestRunEventsAreToolLinesAndWordsNeverOutput(t *testing.T) {
	f, p := newPlatform(t)
	p.RememberRun("run-1", "svc-builder")
	r := runView("run-1", "running")
	r["events"] = []any{
		map[string]any{"seq": 1, "at": "2026-11-25T10:00:00Z", "kind": "prompt", "text": "Build the app SPEC.md describes."},
		map[string]any{"seq": 2, "at": "2026-11-25T10:00:01Z", "kind": "text", "text": "I will start with the API."},
		map[string]any{"seq": 3, "at": "2026-11-25T10:00:02Z", "kind": "tool", "tool": "write", "tool_id": "t1",
			"input": `{"filePath":"api/main.go","content":"package main\n\nfunc main() { secret := 1 }"}`},
		map[string]any{"seq": 4, "at": "2026-11-25T10:00:03Z", "kind": "tool_result", "tool_id": "t1", "text": "Wrote file successfully."},
		map[string]any{"seq": 5, "at": "2026-11-25T10:00:04Z", "kind": "tool", "tool": "bash", "tool_id": "t2",
			"input": `{"command":"cd web && npm test\nnpm run build","description":"Run the tests"}`},
		map[string]any{"seq": 6, "at": "2026-11-25T10:00:05Z", "kind": "tool", "tool": "inframan_get_logs", "tool_id": "t3", "input": `{"application":"bakery"}`},
		map[string]any{"seq": 7, "at": "2026-11-25T10:00:06Z", "kind": "note", "text": "The run reached its budget."},
		map[string]any{"seq": 8, "at": "2026-11-25T10:00:07Z", "kind": "tool_result", "tool_id": "t2",
			"text": "RAK_KIT_KEY=sk-12345\n Test Files  3 passed (3)\n      Tests  12 passed (12)"},
		map[string]any{"seq": 9, "at": "2026-11-25T10:00:08Z", "kind": "tool", "tool": "todo", "tool_id": "t4",
			"input": `{"todos":[{"content":"Read SPEC.md","status":"completed"},{"content":"Build the Menu page","status":"in_progress"}]}`},
		map[string]any{"seq": 10, "at": "2026-11-25T10:00:09Z", "kind": "tool_result", "tool_id": "t5", "is_error": true, "text": "3 passed"},
	}
	r["next_offset"] = 207
	f.answer("GET", "/v1/capabilities/agents/svc-builder/runs/run-1", 200, map[string]any{"run": r})
	events, next, err := p.RunEvents(context.Background(), "run-1", 200)
	if err != nil {
		t.Fatal(err)
	}
	at := func(s int) time.Time { return time.Date(2026, 11, 25, 10, 0, s, 0, time.UTC) }
	want := []RunEvent{
		{N: 2, Kind: "text", Text: "I will start with the API.", At: at(1)},
		{N: 3, Kind: "tool", Text: "write api/main.go", At: at(2), ToolID: "t1"},
		// What a write answered is no verdict: no outcome, and never its words.
		{N: 4, Kind: "result", At: at(3), ToolID: "t1"},
		{N: 5, Kind: "tool", Text: "bash cd web && npm test", At: at(4), ToolID: "t2", Says: "Run the tests"},
		{N: 6, Kind: "tool", Text: "inframan_get_logs", At: at(5), ToolID: "t3"},
		{N: 7, Kind: "note", Text: "The run reached its budget.", At: at(6)},
		// A test run's verdict, and nothing of what it printed.
		{N: 8, Kind: "result", At: at(7), ToolID: "t2", Outcome: OutcomePassed},
		{N: 9, Kind: "tool", Text: "todo", At: at(8), ToolID: "t4", Says: "Build the Menu page"},
		// A tool that failed to run says nothing of how a test came out.
		{N: 10, Kind: "result", At: at(9), ToolID: "t5"},
	}
	if !reflect.DeepEqual(events, want) || next != 207 {
		t.Fatalf("events = %+v, next %d", events, next)
	}
	sameCalls(t, f.calls(), []string{"GET /v1/capabilities/agents/svc-builder/runs/run-1?limit=200&offset=200"})

	// At the transcript's end next_offset is -1: the next read begins after
	// what this one read.
	r["next_offset"] = -1
	f.answer("GET", "/v1/capabilities/agents/svc-builder/runs/run-1", 200, map[string]any{"run": r})
	if _, next, _ := p.RunEvents(context.Background(), "run-1", 200); next != 210 {
		t.Fatalf("next = %d, want 210", next)
	}
}

func TestFindRunByItsInput(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/agents/svc-builder/runs", 200, map[string]any{"runs": []any{
		runView("run-3", "skipped"), runView("run-2", "running"), runView("run-1", "failed")}, "next_cursor": "c2"})
	for id, input := range map[string]string{"run-2": "Fix it.\n\nRAK build b-1, run 2.", "run-1": "Build it.\n\nRAK build b-1, run 1."} {
		d := runView(id, "running")
		d["input"] = input
		f.answer("GET", "/v1/capabilities/agents/svc-builder/runs/"+id, 200, map[string]any{"run": d})
	}
	run, ok, err := p.FindRun(context.Background(), "svc-builder", "RAK build b-1, run 1.")
	if err != nil || !ok || run.ID != "run-1" {
		t.Fatalf("run = %+v, %v, %v", run, ok, err)
	}
	if _, ok, err := p.FindRun(context.Background(), "svc-builder", "RAK build b-1, run 3."); err != nil || ok {
		t.Fatalf("a run never started was found: %v, %v", ok, err)
	}
}

func TestStopRun(t *testing.T) {
	f, p := newPlatform(t)
	p.RememberRun("run-1", "svc-builder")
	f.answer("POST", "/v1/capabilities/agents/svc-builder/runs/run-1/stop", 200, map[string]any{"run": runView("run-1", "running"), "message": "The run is being stopped"})
	if err := p.StopRun(context.Background(), "run-1"); err != nil {
		t.Fatal(err)
	}
	f.answer("POST", "/v1/capabilities/agents/svc-builder/runs/run-1/stop", 409, map[string]any{"error": "The run has already ended.", "code": "run_ended"})
	if err := p.StopRun(context.Background(), "run-1"); err != nil {
		t.Fatalf("a run ended already: %v", err)
	}
}

// revision is a models.ApplicationRevision as list_application_revisions
// writes it.
func revision(id string, n int, status, trigger string) map[string]any {
	return map[string]any{
		"id": id, "application_id": "app-1", "revision_number": n, "traffic_weight": 0, "status": status,
		"exists_in_cluster": true, "trigger_reason": trigger, "branch": "main",
		"service_states": []any{}, "created_at": "2026-11-25T10:00:00Z", "updated_at": "2026-11-25T10:00:00Z",
	}
}

func TestReleases(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/applications/app-1/revisions", 200, []any{
		revision("r7", 7, "pending", "Push (main, 9f8e7d6)"),
		revision("r6", 6, "failed", "Push (main, abc1234)"),
		revision("r5", 5, "active", "Push (main, 1234567)"),
		revision("r4", 4, "superseded", "Push (main, 7654321)"),
		revision("r3", 3, "unchanged", "Push (feature/x, deadbee)"),
		revision("r2", 2, "cancelled", "Replay: Push (main, 0000000)"),
		revision("r1", 1, "retired", "Initial deploy"),
	})
	rels, err := p.Releases(context.Background(), "app-1")
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range rels {
		got = append(got, r.Status+":"+r.Commit)
	}
	want := []string{"pending:9f8e7d6", "failed:abc1234", "succeeded:1234567", "superseded:7654321", "succeeded:deadbee", "failed:0000000", "succeeded:"}
	if !reflect.DeepEqual(got, want) || rels[0].Revision != 7 {
		t.Fatalf("releases = %v", got)
	}
	sameCalls(t, f.calls(), []string{"GET /v1/capabilities/applications/app-1/revisions?limit=20"})
}

func TestReleaseFailureNamesTheStepAndItsLogsTail(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("GET", "/v1/capabilities/applications/app-1/revisions", 200, []any{
		revision("r7", 7, "failed", "Push (main, abc1234)"), revision("r6", 6, "active", "Push (main, 1111111)")})
	dep := func(id, rev, status, svc string) map[string]any {
		return map[string]any{"id": id, "service_id": "s-" + svc, "status": status, "revision_id": rev, "commit_hash": "",
			"trigger_reason": "Push (main, abc1234)", "service": map[string]any{"id": "s-" + svc, "name": svc}}
	}
	f.answer("GET", "/v1/capabilities/applications/app-1/deployments", 200, map[string]any{
		"count":       4,
		"deployments": []any{dep("d-web", "r7", "FAILED", "web"), dep("d-api", "r7", "SKIPPED", "api"), dep("d-old", "r6", "DEPLOYED", "web")},
		"next_cursor": "",
	})
	log := strings.Repeat("compiling…\n", 2000) + "src/App.jsx: Unexpected token (12:4)\nnpm ERR! build failed"
	sys := "The build exited 1."
	f.answer("GET", "/v1/capabilities/deployments/d-web/pipeline", 200, map[string]any{
		"deployment_id": "d-web", "status": "FAILED", "service_name": "web",
		"steps": []any{
			map[string]any{"id": "s1", "name": "Clone", "step_type": "clone", "status": "completed", "logs": nil, "system_log": nil},
			map[string]any{"id": "s2", "name": "Build image", "step_type": "build", "status": "failed", "logs": log, "system_log": sys},
			map[string]any{"id": "s3", "name": "Deploy", "step_type": "deploy", "status": "skipped", "logs": nil},
		},
	})
	text, err := p.ReleaseFailure(context.Background(), "app-1", 7)
	if err != nil {
		t.Fatal(err)
	}
	for _, must := range []string{"Release 7", `Service web: step "Build image" (build) failed.`, "npm ERR! build failed", "Unexpected token", sys} {
		if !strings.Contains(text, must) {
			t.Errorf("the failure does not say %q:\n%s", must, text)
		}
	}
	if strings.Contains(text, "api") || len(text) > maxFailure+200 {
		t.Errorf("the failure is %d bytes or names a service that did not fail:\n%s", len(text), text)
	}
	sameCalls(t, f.calls(), []string{
		"GET /v1/capabilities/applications/app-1/revisions?limit=100",
		"GET /v1/capabilities/applications/app-1/deployments?limit=100",
		"GET /v1/capabilities/deployments/d-web/pipeline",
	})
	if _, err := p.ReleaseFailure(context.Background(), "app-1", 99); err == nil {
		t.Fatal("a release that is not there")
	}
}

func TestDeactivateKeepsTheData(t *testing.T) {
	f, p := newPlatform(t)
	f.answer("DELETE", "/v1/capabilities/applications/app-1", 200, map[string]any{"application_id": "app-1", "status": "deactivation_started"})
	if err := p.Deactivate(context.Background(), "app-1"); err != nil {
		t.Fatal(err)
	}
	sameCalls(t, f.calls(), []string{"DELETE /v1/capabilities/applications/app-1?keep_data=true"})
}

func TestCommitOf(t *testing.T) {
	for in, want := range map[string]string{
		"Push (main, abc1234)":          "abc1234",
		"Push (release/1.0, abc1234)":   "abc1234",
		"Replay: Push (main, abc1234)":  "abc1234",
		"Initial deploy":                "",
		"Tag (v1.0.0)":                  "",
		"Push (main, abc12)":            "",
		"PR pull_request (main, ABC12)": "",
	} {
		if got := commitOf(in); got != want {
			t.Errorf("commitOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestARouteTheSDKHasIsLeftToIt(t *testing.T) {
	// registerRoutes ran (newPlatform); a route registered before it keeps
	// its own.
	for name := range routes {
		if _, ok := sdk.RouteOf(name); !ok {
			t.Errorf("%s is not registered", name)
		}
	}
}

// A run read from a platform that lists a run's pull requests (the release
// that opens a run's next once the one before is merged) says so, whatever
// it lists; one from before says nothing of them, and neither does a null.
func TestARunSaysWhetherThePlatformTakesSeveralPullRequests(t *testing.T) {
	read := func(t *testing.T, edit func(v map[string]any)) Run {
		t.Helper()
		f, p := newPlatform(t)
		v := runView("run-1", "running")
		edit(v)
		f.answer("GET", "/v1/capabilities/agents/svc-builder/runs/run-1", 200, map[string]any{"run": v})
		p.RememberRun("run-1", "svc-builder")
		run, err := p.AgentRun(context.Background(), "run-1")
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	pr := func(n, seq int, state string) map[string]any {
		return map[string]any{"number": n, "url": fmt.Sprintf("https://github.com/rak-apps/bakery/pull/%d", n),
			"branch": "inframan/agent-steps-bakery-1234abcd", "title": fmt.Sprintf("Step %d: …", seq+1), "state": state, "seq": seq}
	}
	if run := read(t, func(map[string]any) {}); run.SeveralPRs || run.PullRequests != nil {
		t.Errorf("a platform from before: %+v", run)
	}
	if run := read(t, func(v map[string]any) { v["pull_requests"] = nil }); run.SeveralPRs {
		t.Errorf("a null list read as the platform's: %+v", run)
	}
	if run := read(t, func(v map[string]any) { v["pull_requests"] = []any{} }); !run.SeveralPRs || len(run.PullRequests) != 0 {
		t.Errorf("an empty list: %+v", run)
	}
	run := read(t, func(v map[string]any) {
		v["pull_request"] = pr(13, 2, "open")
		v["pull_requests"] = []any{pr(13, 2, "open"), pr(12, 1, "merged")}
	})
	want := []PullRequest{
		{Number: 13, URL: "https://github.com/rak-apps/bakery/pull/13", Branch: "inframan/agent-steps-bakery-1234abcd", State: "open", Title: "Step 3: …", Seq: 2},
		{Number: 12, URL: "https://github.com/rak-apps/bakery/pull/12", Branch: "inframan/agent-steps-bakery-1234abcd", State: "merged", Title: "Step 2: …", Seq: 1},
	}
	if !run.SeveralPRs || !reflect.DeepEqual(run.PullRequests, want) || run.PullRequest == nil || run.PullRequest.Number != 13 {
		t.Errorf("a run of two pull requests: %+v", run)
	}
	// A run near its limit publishes what it has as a draft, partial: it
	// says so of the pull request, in the list and as the newest.
	run = read(t, func(v map[string]any) {
		unfinished := pr(14, 3, "open")
		unfinished["partial"], unfinished["draft"], unfinished["title"] = true, true, "[Unfinished] Step 4: …"
		v["pull_request"] = unfinished
		v["pull_requests"] = []any{unfinished, pr(13, 2, "merged")}
	})
	if len(run.PullRequests) != 2 || !run.PullRequests[0].Unfinished() || !run.PullRequests[0].Partial || !run.PullRequests[0].Draft ||
		run.PullRequests[1].Unfinished() || run.PullRequest == nil || !run.PullRequest.Unfinished() {
		t.Errorf("a run's unfinished pull request: %+v", run)
	}
	// A draft alone is unfinished too: GitHub merges no draft.
	if (PullRequest{Draft: true}).Unfinished() != true || (PullRequest{}).Unfinished() {
		t.Error("Unfinished is a partial publish or a draft")
	}
}

// The builder's application is made in RAK's namespace, which
// create_application is told; an application in its own name's is not.
func TestCreateApplicationInANamespaceNamesIt(t *testing.T) {
	for _, tc := range []struct {
		namespace string
		sent      any
	}{{"rak", "rak"}, {"bakery-builder", nil}, {"", nil}} {
		f, p := newPlatform(t)
		f.answer("GET", "/v1/capabilities/applications", 200, []any{})
		f.answer("GET", "/v1/capabilities/github/status", 200, githubStatus())
		f.answer("GET", "/v1/capabilities/pipelines", 200, []any{pipeline("pl-rak", "rak", "push", "main", 0)})
		f.answer("POST", "/v1/capabilities/applications", 200, map[string]any{"applications": []any{fullApp("app-1")}})
		f.answer("GET", "/v1/capabilities/applications/app-1", 200, fullApp("app-1"))
		in := bakery
		in.Name, in.Namespace = "bakery-builder", tc.namespace
		if _, err := p.CreateApplication(context.Background(), in); err != nil {
			t.Fatal(err)
		}
		body := f.body("POST", "/v1/capabilities/applications")
		if got := body["namespace"]; !reflect.DeepEqual(got, tc.sent) {
			t.Errorf("namespace %q: create_application was sent %v", tc.namespace, got)
		}
	}
}

// A web service served at more addresses (auto_domain_names) says each, by
// name, beside its own; one with none says nothing of them.
func TestAnApplicationsServiceSaysItsMoreAddresses(t *testing.T) {
	f, p := newPlatform(t)
	app := fullApp("app-1")
	web := app["services"].([]map[string]any)[1]
	web["auto_domain_hosts"] = map[string]any{
		"partner": "partner-bakery.prod-1234abcd.inframan.live",
		"admin":   "admin-bakery.prod-1234abcd.inframan.live",
		"ghost":   "",
	}
	f.answer("GET", "/v1/capabilities/applications/app-1", 200, app)
	got, err := p.Application(context.Background(), "app-1")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"partner": "partner-bakery.prod-1234abcd.inframan.live", "admin": "admin-bakery.prod-1234abcd.inframan.live"}
	if s := got.Services[1]; s.Name != "web" || s.AutoDomainHost != "web-bakery.prod-1234abcd.inframan.live" || !reflect.DeepEqual(s.AutoDomainHosts, want) {
		t.Fatalf("web is %+v", s)
	}
	if got.Services[0].AutoDomainHosts != nil {
		t.Fatalf("the builder says more addresses: %+v", got.Services[0])
	}
}
