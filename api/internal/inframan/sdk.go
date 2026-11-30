package inframan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "github.com/inframan-tech/inframan-go"
)

// The capabilities RAK calls, as the backend declares them
// (inframan-backend/internal/capabilities): each one's method, path under the
// API's base (the backend mounts every capability under /v1) and where each
// parameter goes. The SDK's generated table (zz_capabilities.go) registers
// the same routes; one it has already is left to it.
var routes = map[string]sdk.Route{
	// reads.go
	"list_applications": {Method: http.MethodGet, Path: "/v1/capabilities/applications",
		In: map[string]string{"repo_url": "query", "infrastructure_id": "query", "status": "query", "kind": "query"}},
	"get_application": {Method: http.MethodGet, Path: "/v1/capabilities/applications/:application_id",
		In: map[string]string{"application_id": "path"}},
	"list_pipelines": {Method: http.MethodGet, Path: "/v1/capabilities/pipelines",
		In: map[string]string{"infrastructure_id": "query"}},
	// applications.go
	"create_application": {Method: http.MethodPost, Path: "/v1/capabilities/applications",
		In: map[string]string{"name": "body", "repo_url": "body", "pipeline_ids": "body", "branch": "body",
			"branch_for_first_deploy": "body", "namespace": "body", "github_app_id": "body"}},
	"deactivate_application": {Method: http.MethodDelete, Path: "/v1/capabilities/applications/:application_id",
		In: map[string]string{"application_id": "path", "keep_data": "query"}},
	// github.go
	"get_github_app_status": {Method: http.MethodGet, Path: "/v1/capabilities/github/status", In: map[string]string{}},
	// agents.go
	"list_agents": {Method: http.MethodGet, Path: "/v1/capabilities/agents",
		In: map[string]string{"infrastructure_id": "query", "application_id": "query"}},
	"get_agent": {Method: http.MethodGet, Path: "/v1/capabilities/agents/:service_id",
		In: map[string]string{"service_id": "path"}},
	"run_agent": {Method: http.MethodPost, Path: "/v1/capabilities/agents/:service_id/runs",
		In: map[string]string{"service_id": "path", "input": "body"}},
	"list_agent_runs": {Method: http.MethodGet, Path: "/v1/capabilities/agents/:service_id/runs",
		In: map[string]string{"service_id": "path", "limit": "query", "cursor": "query"}},
	"get_agent_run": {Method: http.MethodGet, Path: "/v1/capabilities/agents/:service_id/runs/:run_id",
		In: map[string]string{"service_id": "path", "run_id": "path", "limit": "query", "offset": "query"}},
	"stop_agent_run": {Method: http.MethodPost, Path: "/v1/capabilities/agents/:service_id/runs/:run_id/stop",
		In: map[string]string{"service_id": "path", "run_id": "path"}},
	// application_details.go
	"list_application_revisions": {Method: http.MethodGet, Path: "/v1/capabilities/applications/:application_id/revisions",
		In: map[string]string{"application_id": "path", "limit": "query"}},
	"list_application_deployments": {Method: http.MethodGet, Path: "/v1/capabilities/applications/:application_id/deployments",
		In: map[string]string{"application_id": "path", "limit": "query", "cursor": "query"}},
	"get_deployment_pipeline": {Method: http.MethodGet, Path: "/v1/capabilities/deployments/:deployment_id/pipeline",
		In: map[string]string{"deployment_id": "path"}},
	"replay_release": {Method: http.MethodPost, Path: "/v1/capabilities/applications/:application_id/replay-release",
		In: map[string]string{"application_id": "path", "deployment_id": "body", "commit": "body"}},
	// deployments.go: which release serves (going back to an earlier
	// version, and forward again).
	"update_revision_setting": {Method: http.MethodPatch, Path: "/v1/capabilities/applications/:application_id/revision-setting",
		In: map[string]string{"application_id": "path", "mode": "body", "revision_id": "body", "splits": "body"}},
	// logs.go
	"get_logs": {Method: http.MethodGet, Path: "/v1/capabilities/logs",
		In: map[string]string{"application": "query", "infrastructure_id": "query", "service": "query", "version": "query",
			"contains": "query", "minutes": "query", "around": "query", "limit": "query"}},
}

var registerOnce sync.Once

// registerRoutes registers each route the SDK does not know yet.
func registerRoutes() {
	registerOnce.Do(func() {
		for name, r := range routes {
			if _, ok := sdk.RouteOf(name); !ok {
				sdk.RegisterRoute(name, r)
			}
		}
	})
}

// SDKOptions is how NewSDKWith reaches Inframan beyond the client.
type SDKOptions struct {
	// PipelineName is the pipeline a project's application is linked to on
	// its infrastructure ("rak" unless set). With none of that name, a
	// pipeline of no steps of its own that releases a push to the
	// application's branch is taken; a pipeline with steps, webhooks or
	// release stages is never chosen by guess, since it would run them on
	// every customer's release.
	PipelineName string
	// GitHubAppAccount is the account Inframan's GitHub App is installed on
	// that reaches the projects' repositories (the repository's owner unless
	// set).
	GitHubAppAccount string
}

// NewSDK is Platform over the SDK's client.
func NewSDK(c *sdk.Client) Platform { return NewSDKWith(c, SDKOptions{}) }

// NewSDKWith is NewSDK with its options.
func NewSDKWith(c *sdk.Client, o SDKOptions) Platform {
	registerRoutes()
	if o.PipelineName == "" {
		o.PipelineName = "rak"
	}
	return &sdkPlatform{c: c, opts: o, runs: map[string]string{}}
}

type sdkPlatform struct {
	c    *sdk.Client
	opts SDKOptions

	mu sync.Mutex
	// runs maps a run's ID to its agent's service: Inframan's run routes
	// name both, and Platform names only the run.
	runs map[string]string
}

// RememberRun tells the platform whose run an ID is: a run started by another
// process (a build resumed on another replica) is otherwise looked for among
// the instance's agents.
func (p *sdkPlatform) RememberRun(runID, serviceID string) {
	if runID == "" || serviceID == "" {
		return
	}
	p.mu.Lock()
	p.runs[runID] = serviceID
	p.mu.Unlock()
}

// The answers' shapes, as the backend writes them.

type appService struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ServiceType    string `json:"service_type"`
	AutoDomainHost string `json:"auto_domain_host"`
	// AutoDomainHosts is name → host, absent where the service has none.
	AutoDomainHosts map[string]string `json:"auto_domain_hosts"`
}

type appAnswer struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Namespace string       `json:"namespace"`
	Status    string       `json:"status"`
	RepoURL   string       `json:"repo_url"`
	Services  []appService `json:"services"`
	// InfrastructureID is a full application's; a summary carries
	// infrastructure.id.
	InfrastructureID string `json:"infrastructure_id"`
	Infrastructure   *struct {
		ID string `json:"id"`
	} `json:"infrastructure"`
}

func (a appAnswer) infra() string {
	if a.InfrastructureID != "" {
		return a.InfrastructureID
	}
	if a.Infrastructure != nil {
		return a.Infrastructure.ID
	}
	return ""
}

func (a appAnswer) application() Application {
	out := Application{ID: a.ID, Name: a.Name, Namespace: a.Namespace, Status: a.Status, Services: []Service{}}
	for _, s := range a.Services {
		out.Services = append(out.Services, Service{ID: s.ID, Name: s.Name, Type: s.ServiceType, AutoDomainHost: s.AutoDomainHost, AutoDomainHosts: hostsOf(s.AutoDomainHosts)})
	}
	return out
}

// sameRepo says two of Inframan's forms of a repository name the same one.
func sameRepo(a, b string) bool {
	return repoKey(a) != "" && repoKey(a) == repoKey(b)
}

func repoKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, p := range []string{"https://", "http://", "git@"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.TrimPrefix(s, "github.com:")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	if strings.Count(s, "/") != 1 {
		return ""
	}
	return s
}

// CreateApplication makes the application from its repository, linked to the
// infrastructure's pipeline for RAK, or returns the one of that name already
// made from that repository on that infrastructure. create_application reads
// the services from the repository's inframan.yaml itself, whose
// application: must be the name, and starts the first release.
func (p *sdkPlatform) CreateApplication(ctx context.Context, in CreateApplicationInput) (Application, error) {
	if in.Name == "" || in.Repository == "" || in.Branch == "" || in.InfrastructureID == "" {
		return Application{}, errors.New("inframan: an application needs its name, repository, branch and infrastructure")
	}
	if app, ok, err := p.existing(ctx, in); err != nil || ok {
		return app, err
	}
	ghApp := strings.TrimSpace(in.GitHubAppID)
	if ghApp == "" {
		id, err := p.githubApp(ctx, in.Repository)
		if err != nil {
			return Application{}, err
		}
		ghApp = strconv.FormatInt(id, 10)
	}
	pipeline := strings.TrimSpace(in.PipelineID)
	if pipeline == "" {
		var err error
		if pipeline, err = p.pipeline(ctx, in.InfrastructureID, in.Branch); err != nil {
			return Application{}, err
		}
	}
	var made struct {
		Applications []appAnswer `json:"applications"`
	}
	// Every parameter is text: the backend reads each with Args.String, and
	// a number there reads as nothing.
	args := map[string]any{
		"name":          in.Name,
		"repo_url":      in.Repository,
		"branch":        in.Branch,
		"pipeline_ids":  pipeline,
		"github_app_id": ghApp,
	}
	if ns := strings.TrimSpace(in.Namespace); ns != "" && ns != in.Name {
		args["namespace"] = ns
	}
	err := p.c.Call(ctx, "create_application", args, &made)
	if err != nil {
		// Made a moment ago by another replica: it is the one.
		if app, ok, lerr := p.existing(ctx, in); lerr == nil && ok {
			return app, nil
		}
		return Application{}, err
	}
	for _, a := range made.Applications {
		if a.infra() == "" || a.infra() == in.InfrastructureID {
			return p.Application(ctx, a.ID)
		}
	}
	return Application{}, fmt.Errorf("inframan: create_application made no application on infrastructure %s", in.InfrastructureID)
}

// existing is the application of the name made from the repository on the
// infrastructure, if there is one.
func (p *sdkPlatform) existing(ctx context.Context, in CreateApplicationInput) (Application, bool, error) {
	var apps []appAnswer
	if err := p.c.Call(ctx, "list_applications", map[string]any{
		"repo_url": in.Repository, "infrastructure_id": in.InfrastructureID,
	}, &apps); err != nil {
		return Application{}, false, err
	}
	for _, a := range apps {
		if a.Name == in.Name && sameRepo(a.RepoURL, in.Repository) && (a.infra() == "" || a.infra() == in.InfrastructureID) {
			app, err := p.Application(ctx, a.ID)
			return app, err == nil, err
		}
	}
	return Application{}, false, nil
}

// githubApp is the ID (the platform's own, not GitHub's) of the connected
// GitHub App that reaches the repository: the one installed on its owner, or
// the only one.
func (p *sdkPlatform) githubApp(ctx context.Context, repository string) (int64, error) {
	var status struct {
		Configured bool `json:"configured"`
		Apps       []struct {
			ID          int64  `json:"id"`
			AccountName string `json:"account_name"`
		} `json:"apps"`
	}
	if err := p.c.Call(ctx, "get_github_app_status", nil, &status); err != nil {
		return 0, err
	}
	if len(status.Apps) == 0 {
		return 0, errors.New("inframan: no GitHub App is connected to the instance, so no push could release a project")
	}
	account := p.opts.GitHubAppAccount
	if account == "" {
		account, _, _ = strings.Cut(repository, "/")
	}
	for _, a := range status.Apps {
		if strings.EqualFold(a.AccountName, account) {
			return a.ID, nil
		}
	}
	if len(status.Apps) == 1 {
		return status.Apps[0].ID, nil
	}
	return 0, fmt.Errorf("inframan: none of the instance's GitHub Apps is installed on %s", account)
}

type pipelineAnswer struct {
	ID               string            `json:"id"`
	InfrastructureID string            `json:"infrastructure_id"`
	Name             string            `json:"name"`
	Status           string            `json:"status"`
	TriggerEvent     string            `json:"trigger_event"`
	TriggerBranch    string            `json:"trigger_branch"`
	PreBuildSteps    []json.RawMessage `json:"pre_build_steps"`
	PreDeploySteps   []json.RawMessage `json:"pre_deploy_steps"`
	PostDeploySteps  []json.RawMessage `json:"post_deploy_steps"`
	Webhooks         []json.RawMessage `json:"webhooks"`
	ReleaseStages    []json.RawMessage `json:"release_stages"`
}

func (p pipelineAnswer) releases(branch string) bool {
	if p.Status == "disabled" || p.TriggerEvent != "push" {
		return false
	}
	glob := p.TriggerBranch
	if glob == "" {
		glob = "*"
	}
	ok, err := path.Match(glob, branch)
	return err == nil && ok
}

func (p pipelineAnswer) bare() bool {
	return len(p.PreBuildSteps) == 0 && len(p.PreDeploySteps) == 0 && len(p.PostDeploySteps) == 0 &&
		len(p.Webhooks) == 0 && len(p.ReleaseStages) == 0
}

// pipeline is the infrastructure's pipeline a project is linked to: the one
// named for RAK that releases a push to the branch, else a bare one that does.
func (p *sdkPlatform) pipeline(ctx context.Context, infraID, branch string) (string, error) {
	var pipelines []pipelineAnswer
	if err := p.c.Call(ctx, "list_pipelines", map[string]any{"infrastructure_id": infraID}, &pipelines); err != nil {
		return "", err
	}
	return choosePipeline(pipelines, infraID, branch, p.opts.PipelineName)
}

func choosePipeline(pipelines []pipelineAnswer, infraID, branch, name string) (string, error) {
	var bareExact, bareGlob string
	for _, pl := range pipelines {
		if (pl.InfrastructureID != "" && pl.InfrastructureID != infraID) || !pl.releases(branch) {
			continue
		}
		if pl.Name == name {
			return pl.ID, nil
		}
		if !pl.bare() {
			continue
		}
		if pl.TriggerBranch == branch && bareExact == "" {
			bareExact = pl.ID
		} else if bareGlob == "" {
			bareGlob = pl.ID
		}
	}
	if bareExact != "" {
		return bareExact, nil
	}
	if bareGlob != "" {
		return bareGlob, nil
	}
	return "", fmt.Errorf("inframan: infrastructure %s has no pipeline for RAK's projects: make one named %q that releases a push to %s, with no steps of its own", infraID, name, branch)
}

func (p *sdkPlatform) Application(ctx context.Context, appID string) (Application, error) {
	var a appAnswer
	if err := p.c.Call(ctx, "get_application", map[string]any{"application_id": appID}, &a); err != nil {
		return Application{}, err
	}
	return a.application(), nil
}

func (p *sdkPlatform) Agent(ctx context.Context, serviceID string) (Agent, error) {
	var a struct {
		ID           string `json:"id"`
		Status       string `json:"status"`
		StatusDetail string `json:"status_detail"`
	}
	if err := p.c.Call(ctx, "get_agent", map[string]any{"service_id": serviceID}, &a); err != nil {
		if sdk.StatusOf(err) == http.StatusNotFound {
			// No agent of the ID yet: a service its first release has not
			// made an agent of.
			return Agent{ServiceID: serviceID, Status: "not_released", StatusDetail: "Inframan has no agent of this service yet."}, nil
		}
		return Agent{}, err
	}
	if a.ID == "" {
		a.ID = serviceID
	}
	return Agent{ServiceID: a.ID, Status: a.Status, StatusDetail: a.StatusDetail}, nil
}

// runAnswer is a run as get_agent_run and list_agent_runs write it.
type runAnswer struct {
	ID               string     `json:"id"`
	ServiceID        string     `json:"service_id"`
	Status           string     `json:"status"`
	StatusDetail     string     `json:"status_detail"`
	StartedAt        *time.Time `json:"started_at"`
	EndedAt          *time.Time `json:"ended_at"`
	CostMicros       int64      `json:"cost_micros"`
	Summary          string     `json:"summary"`
	AwaitingApproval int        `json:"awaiting_approval"`
	Input            string     `json:"input"`
	PullRequest      *prAnswer  `json:"pull_request"`
	// PullRequests is every pull request of the run, newest first: absent
	// from a platform that knows one a run (json.RawMessage, to tell absent
	// from empty).
	PullRequests json.RawMessage  `json:"pull_requests"`
	Events       []runEventAnswer `json:"events"`
	NextOffset   *int             `json:"next_offset"`
}

type prAnswer struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Branch string `json:"branch"`
	State  string `json:"state"`
	Title  string `json:"title"`
	Seq    int    `json:"seq"`
	// Partial and Draft are a run's unfinished work (a partial publish),
	// where the platform says; one from before says neither.
	Partial bool `json:"partial"`
	Draft   bool `json:"draft"`
}

func (a prAnswer) pullRequest() PullRequest {
	return PullRequest{Number: a.Number, URL: a.URL, Branch: a.Branch, State: a.State, Title: a.Title, Seq: a.Seq,
		Partial: a.Partial, Draft: a.Draft}
}

type runEventAnswer struct {
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Text    string    `json:"text"`
	Tool    string    `json:"tool"`
	ToolID  string    `json:"tool_id"`
	Input   string    `json:"input"`
	IsError bool      `json:"is_error"`
}

func (r runAnswer) run() Run {
	out := Run{ID: r.ID, Status: RunStatus(r.Status), Summary: r.Summary, CostMicros: r.CostMicros,
		StartedAt: r.StartedAt, FinishedAt: r.EndedAt}
	if out.Status == RunRunning && r.AwaitingApproval > 0 {
		out.Status = RunAwaitingApproval
	}
	if out.Status != RunSucceeded {
		out.Error = r.StatusDetail
	}
	if r.PullRequest != nil && r.PullRequest.Number > 0 {
		pr := r.PullRequest.pullRequest()
		out.PullRequest = &pr
	}
	// A platform that lists a run's pull requests writes the list whatever
	// it holds, [] for none; one from before writes no such key.
	if raw := bytes.TrimSpace(r.PullRequests); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		out.SeveralPRs = true
		var all []prAnswer
		if json.Unmarshal(r.PullRequests, &all) == nil {
			for _, a := range all {
				if a.Number > 0 {
					out.PullRequests = append(out.PullRequests, a.pullRequest())
				}
			}
		}
	}
	return out
}

func (p *sdkPlatform) RunAgent(ctx context.Context, serviceID, input string) (Run, error) {
	var out struct {
		Run runAnswer `json:"run"`
	}
	if err := p.c.Call(ctx, "run_agent", map[string]any{"service_id": serviceID, "input": input}, &out); err != nil {
		return Run{}, err
	}
	if out.Run.ID == "" {
		return Run{}, errors.New("inframan: run_agent answered no run")
	}
	p.RememberRun(out.Run.ID, serviceID)
	return out.Run.run(), nil
}

// serviceOfRun is the agent whose run it is: remembered, or looked for among
// the instance's on-demand agents' newest runs.
func (p *sdkPlatform) serviceOfRun(ctx context.Context, runID string) (string, error) {
	p.mu.Lock()
	svc := p.runs[runID]
	p.mu.Unlock()
	if svc != "" {
		return svc, nil
	}
	var agents struct {
		Agents []struct {
			ID   string `json:"id"`
			Mode string `json:"mode"`
		} `json:"agents"`
	}
	if err := p.c.Call(ctx, "list_agents", nil, &agents); err != nil {
		return "", err
	}
	for _, a := range agents.Agents {
		if a.Mode != "on_demand" {
			continue
		}
		found := false
		err := p.eachRun(ctx, a.ID, 4, func(r runAnswer) bool {
			found = r.ID == runID
			return found
		})
		if err != nil {
			return "", err
		}
		if found {
			p.RememberRun(runID, a.ID)
			return a.ID, nil
		}
	}
	return "", fmt.Errorf("inframan: no agent of the instance has a run %s", runID)
}

// eachRun calls fn for an agent's runs, newest first, up to pages pages of
// 25; fn answering true stops it.
func (p *sdkPlatform) eachRun(ctx context.Context, serviceID string, pages int, fn func(runAnswer) bool) error {
	cursor := ""
	for page := 0; page < pages; page++ {
		args := map[string]any{"service_id": serviceID, "limit": 25}
		if cursor != "" {
			args["cursor"] = cursor
		}
		var out struct {
			Runs       []runAnswer `json:"runs"`
			NextCursor string      `json:"next_cursor"`
		}
		if err := p.c.Call(ctx, "list_agent_runs", args, &out); err != nil {
			return err
		}
		for _, r := range out.Runs {
			if fn(r) {
				return nil
			}
		}
		if out.NextCursor == "" {
			return nil
		}
		cursor = out.NextCursor
	}
	return nil
}

func (p *sdkPlatform) runDetail(ctx context.Context, runID string, limit, offset int) (runAnswer, error) {
	svc, err := p.serviceOfRun(ctx, runID)
	if err != nil {
		return runAnswer{}, err
	}
	var out struct {
		Run runAnswer `json:"run"`
	}
	err = p.c.Call(ctx, "get_agent_run", map[string]any{
		"service_id": svc, "run_id": runID, "limit": limit, "offset": offset,
	}, &out)
	return out.Run, err
}

func (p *sdkPlatform) AgentRun(ctx context.Context, runID string) (Run, error) {
	r, err := p.runDetail(ctx, runID, 1, 0)
	if err != nil {
		return Run{}, err
	}
	return r.run(), nil
}

// FindRun is the newest run of the agent whose input carries marker: a run a
// build started and did not live to record. Its five newest runs are read.
func (p *sdkPlatform) FindRun(ctx context.Context, serviceID, marker string) (Run, bool, error) {
	var ids []string
	if err := p.eachRun(ctx, serviceID, 1, func(r runAnswer) bool {
		if len(ids) < 5 && r.Status != string(RunSkipped) {
			ids = append(ids, r.ID)
		}
		return len(ids) >= 5
	}); err != nil {
		return Run{}, false, err
	}
	for _, id := range ids {
		p.RememberRun(id, serviceID)
		r, err := p.runDetail(ctx, id, 1, 0)
		if err != nil {
			return Run{}, false, err
		}
		if marker != "" && strings.Contains(r.Input, marker) {
			return r.run(), true, nil
		}
	}
	return Run{}, false, nil
}

// RunEvents is a page of the run's transcript from offset: its words, tool
// calls, notes and results. A tool call is its tool's name and what it was
// about (a path, a command's first line, a pattern), with what the builder
// said it is for (Says), never its input whole or its output; a result is its
// call's ID and how a test or build came out (Outcome), never what it said;
// the run's prompt is left out, but counted in the offset.
func (p *sdkPlatform) RunEvents(ctx context.Context, runID string, offset int) ([]RunEvent, int, error) {
	r, err := p.runDetail(ctx, runID, 200, offset)
	if err != nil {
		return nil, offset, err
	}
	next := offset + len(r.Events)
	if r.NextOffset != nil && *r.NextOffset >= 0 {
		next = *r.NextOffset
	}
	out := []RunEvent{}
	for _, e := range r.Events {
		switch e.Kind {
		case "text", "note":
			out = append(out, RunEvent{N: int(e.Seq), Kind: e.Kind, Text: e.Text, At: e.At})
		case "tool":
			text := e.Tool
			if s := toolSubject(e.Tool, e.Input); s != "" {
				text += " " + s
			}
			out = append(out, RunEvent{N: int(e.Seq), Kind: "tool", Text: text, At: e.At,
				ToolID: e.ToolID, Says: toolSays(e.Tool, e.Input)})
		case "tool_result":
			if e.ToolID == "" {
				continue
			}
			outcome := ""
			if !e.IsError {
				outcome = judgeOutput(e.Text)
			}
			out = append(out, RunEvent{N: int(e.Seq), Kind: "result", At: e.At, ToolID: e.ToolID, Outcome: outcome})
		}
	}
	return out, next, nil
}

// toolSubject is what a tool call was about, as the console's run view reads
// it (console/src/pages/agents/runs.js, TOOL_SUBJECT): one short line.
func toolSubject(tool, input string) string {
	var fields map[string]any
	if json.Unmarshal([]byte(input), &fields) != nil {
		return ""
	}
	str := func(k string) string { s, _ := fields[k].(string); return s }
	var s string
	switch strings.TrimPrefix(tool, "platform_") {
	case "read", "edit", "write":
		s = str("filePath")
	case "bash":
		s = str("command")
	case "grep", "glob":
		s = str("pattern")
	case "web_fetch":
		s = str("url")
	case "open_pull_request":
		s = str("title")
	default:
		return ""
	}
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100]) + "…"
	}
	return s
}

func (p *sdkPlatform) StopRun(ctx context.Context, runID string) error {
	svc, err := p.serviceOfRun(ctx, runID)
	if err != nil {
		return err
	}
	err = p.c.Call(ctx, "stop_agent_run", map[string]any{"service_id": svc, "run_id": runID}, nil)
	if sdk.CodeOf(err) == "run_ended" {
		return nil
	}
	return err
}

type revisionAnswer struct {
	ID             string    `json:"id"`
	RevisionNumber int       `json:"revision_number"`
	Status         string    `json:"status"`
	TrafficWeight  int       `json:"traffic_weight"`
	TriggerReason  string    `json:"trigger_reason"`
	CreatedAt      time.Time `json:"created_at"`
}

// releaseStatus is a revision's status in Release's words. superseded, a
// release built and never deployed because a newer one served first, is
// kept as it is.
func releaseStatus(s string) string {
	switch s {
	case "pending":
		return "pending"
	case "stopping":
		return "running"
	case "active", "retired", "unchanged":
		return "succeeded"
	case "failed", "cancelled":
		return "failed"
	}
	return s
}

// commitOf is the commit a revision's trigger names: "Push (main, abc1234)"
// names abc1234, the push's short SHA.
func commitOf(trigger string) string {
	open := strings.LastIndex(trigger, "(")
	end := strings.LastIndex(trigger, ")")
	if open < 0 || end < open {
		return ""
	}
	inside := trigger[open+1 : end]
	if i := strings.LastIndex(inside, ","); i >= 0 {
		inside = inside[i+1:]
	}
	c := strings.TrimSpace(inside)
	for _, r := range c {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return ""
		}
	}
	if len(c) < 7 {
		return ""
	}
	return c
}

func (p *sdkPlatform) revisions(ctx context.Context, appID string, limit int) ([]revisionAnswer, error) {
	var revs []revisionAnswer
	err := p.c.Call(ctx, "list_application_revisions", map[string]any{"application_id": appID, "limit": limit}, &revs)
	return revs, err
}

func (p *sdkPlatform) Releases(ctx context.Context, appID string) ([]Release, error) {
	revs, err := p.revisions(ctx, appID, 20)
	if err != nil {
		return nil, err
	}
	out := make([]Release, 0, len(revs))
	for _, r := range revs {
		out = append(out, Release{Revision: r.RevisionNumber, Commit: commitOf(r.TriggerReason),
			Status: releaseStatus(r.Status), CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// SkippedRelease reads the application's feed for the release_skipped
// event of commit: Inframan records one where a push to a pipeline's branch
// changed nothing the application's services watch, or its message asked to
// skip. The newest fifty deploy events are read.
func (p *sdkPlatform) SkippedRelease(ctx context.Context, appID, commit string) (bool, error) {
	commit = strings.ToLower(strings.TrimSpace(commit))
	if len(commit) < 7 {
		return false, nil
	}
	var out struct {
		Events []struct {
			EventType  string `json:"event_type"`
			CommitHash string `json:"commit_hash"`
		} `json:"events"`
	}
	if err := p.c.Call(ctx, "list_application_activity", map[string]any{
		"application_id": appID, "categories": "deploy", "limit": 50,
	}, &out); err != nil {
		return false, err
	}
	for _, e := range out.Events {
		c := strings.ToLower(e.CommitHash)
		if e.EventType == "release_skipped" && len(c) >= 7 && (strings.HasPrefix(commit, c) || strings.HasPrefix(c, commit)) {
			return true, nil
		}
	}
	return false, nil
}

// maxFailure is about what ReleaseFailure answers at most.
const maxFailure = 6000

// ReleaseFailure is what went wrong in a failed release: for each service of
// it whose run failed, the step that failed and its log's tail.
func (p *sdkPlatform) ReleaseFailure(ctx context.Context, appID string, revision int) (string, error) {
	revs, err := p.revisions(ctx, appID, 100)
	if err != nil {
		return "", err
	}
	var rev *revisionAnswer
	for i := range revs {
		if revs[i].RevisionNumber == revision {
			rev = &revs[i]
			break
		}
	}
	if rev == nil {
		return "", fmt.Errorf("inframan: the application has no release %d", revision)
	}
	// Newest first: the release's runs are together, and once runs of an
	// older release follow them there are no more.
	var failed []deploymentAnswer
	cursor, seen, past := "", false, false
	for page := 0; page < 5 && !past; page++ {
		args := map[string]any{"application_id": appID, "limit": 100}
		if cursor != "" {
			args["cursor"] = cursor
		}
		var out struct {
			Deployments []deploymentAnswer `json:"deployments"`
			NextCursor  string             `json:"next_cursor"`
		}
		if err := p.c.Call(ctx, "list_application_deployments", args, &out); err != nil {
			return "", err
		}
		for _, d := range out.Deployments {
			if d.RevisionID == nil || *d.RevisionID != rev.ID {
				if seen {
					past = true
				}
				continue
			}
			seen = true
			if strings.EqualFold(d.Status, "FAILED") {
				failed = append(failed, d)
			}
		}
		if out.NextCursor == "" {
			break
		}
		cursor = out.NextCursor
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Release %d (%s) failed.\n", revision, rev.TriggerReason)
	if len(failed) == 0 {
		b.WriteString("Inframan recorded no failed step for it.\n")
		return b.String(), nil
	}
	app := &appOf{p: p, id: appID}
	for i, d := range failed {
		if i == 3 {
			fmt.Fprintf(&b, "\nAnd %d more services failed.\n", len(failed)-3)
			break
		}
		name := "a service"
		if d.Service != nil && d.Service.Name != "" {
			name = d.Service.Name
		}
		b.WriteString(p.failedStep(ctx, app, d, name, (maxFailure-b.Len())/(len(failed)-i)))
	}
	out := b.String()
	if len(out) > maxFailure+200 {
		out = out[:maxFailure+200]
	}
	return out, nil
}

// failedStep is a run's failing step and the tail of its log, in about room
// bytes. Where the step that failed is the server's start (it crashed, or
// never became ready), what the server printed as it started is added from
// its own log: Inframan's step says only that it crashed, and why is in the
// server's log alone. A run that failed before any of its steps ran (a
// database inframan.yaml declares that did not install) is said by the run's
// own log, which is where Inframan writes why.
func (p *sdkPlatform) failedStep(ctx context.Context, app *appOf, d deploymentAnswer, service string, room int) string {
	if room < 400 {
		room = 400
	}
	var run struct {
		Steps []struct {
			Name       string     `json:"name"`
			StepType   string     `json:"step_type"`
			Status     string     `json:"status"`
			SystemLog  *string    `json:"system_log"`
			Logs       *string    `json:"logs"`
			FinishedAt *time.Time `json:"finished_at"`
		} `json:"steps"`
	}
	if err := p.c.Call(ctx, "get_deployment_pipeline", map[string]any{"deployment_id": d.ID}, &run); err != nil {
		if own := d.log(); own != "" {
			head := fmt.Sprintf("\nService %s failed; its steps could not be read (%v). Inframan's log of it:\n", service, err)
			return head + tail(own, room-len(head)) + "\n"
		}
		return fmt.Sprintf("\nService %s failed; its steps could not be read: %v\n", service, err)
	}
	for _, s := range run.Steps {
		if s.Status != "failed" {
			continue
		}
		log := ""
		if s.Logs != nil {
			log = *s.Logs
		}
		if s.SystemLog != nil && *s.SystemLog != "" {
			if log != "" {
				log += "\n"
			}
			log += *s.SystemLog
		}
		head := fmt.Sprintf("\nService %s: step %q (%s) failed.\n", service, s.Name, s.StepType)
		if startFailed(s.Name, log) && d.VersionName != "" {
			at := d.UpdatedAt
			if s.FinishedAt != nil {
				at = *s.FinishedAt
			}
			if printed := p.startLines(ctx, app, service, d.VersionName, at); printed != "" {
				// The step says that the server did not start; the room is
				// for what the server said, which says why.
				said := tail(log, min(startStepRoom, room/3))
				printedHead := fmt.Sprintf("What %s printed as it started (its own log, oldest first):\n", d.VersionName)
				return head + said + "\n" + printedHead + tail(printed, room-len(head)-len(said)-len(printedHead)) + "\n"
			}
		}
		return head + tail(log, room-len(head)) + "\n"
	}
	if own := d.log(); own != "" {
		head := fmt.Sprintf("\nService %s failed before any of its steps ran. Inframan's log of it:\n", service)
		return head + tail(own, room-len(head)) + "\n"
	}
	return fmt.Sprintf("\nService %s failed, with no step marked failed.\n", service)
}

// tail is the last n bytes of s, cut at a line.
func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 || len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	if i := strings.IndexByte(s, '\n'); i >= 0 && i < len(s)-1 {
		s = s[i+1:]
	}
	return "…\n" + s
}

// Deactivate takes the application's services off the cluster and keeps its
// record and its data (keep_data true, as an agent's surface must).
func (p *sdkPlatform) Deactivate(ctx context.Context, appID string) error {
	return p.c.Call(ctx, "deactivate_application", map[string]any{"application_id": appID, "keep_data": true}, nil)
}

// hostsOf is a service's more automatic addresses as RAK keeps them: nil for
// none, and each name's host as Inframan gave it, an empty one left out.
func hostsOf(hosts map[string]string) map[string]string {
	var out map[string]string
	for name, host := range hosts {
		if name == "" || host == "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = host
	}
	return out
}
