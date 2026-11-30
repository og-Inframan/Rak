package mcpserver

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/engine"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// fakeEngine is RAK's engine service's tools as a test has them answer.
type fakeEngine struct {
	mu       sync.Mutex
	asked    []string
	problems []engine.Problem
	client   string
	err      error
}

func (e *fakeEngine) Check(_ context.Context, appYAML string) ([]engine.Problem, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked = append(e.asked, "check:"+appYAML)
	return e.problems, e.err
}

func (e *fakeEngine) Client(_ context.Context, appYAML string) (string, []engine.Problem, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked = append(e.asked, "client:"+appYAML)
	if e.err != nil || len(e.problems) > 0 {
		return "", e.problems, e.err
	}
	return e.client, nil, nil
}

func (e *fakeEngine) calls() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.asked...)
}

// engineFixture is a builderFixture whose server has the engine's tools,
// and whose project's server is backend.
func engineFixture(t *testing.T, backend store.Backend) (*builderFixture, *fakeEngine) {
	t.Helper()
	e := &fakeEngine{client: "// made by rak-engine client\nexport const app = {};\n"}
	f := newBuilderFixture(t, func(o *Options) { o.EngineTools = e })
	if backend != store.BackendNone {
		if err := f.st.SetProjectBackend(context.Background(), f.project.ID, backend); err != nil {
			t.Fatal(err)
		}
	}
	return f, e
}

// engineCall calls one of the engine's tools as the project's steps agent.
func (f *builderFixture) engineCall(t *testing.T, name string, args any) (string, bool, map[string]any) {
	t.Helper()
	return toolResult(t, f.post(t, call(name, args), map[string]string{
		AgentHeader: f.agent(template.StepsAgent(f.project.Slug)), RunHeader: "run-1", ConversationHeader: ""}))
}

const bakeryYAML = "app: anas-bakery\ncollections:\n  cakes:\n    fields:\n      name: text\n"

// The engine's tools are listed to the builders of an app whose server is
// rak-engine, beside rak_next_task, and to no one else: not a Go app's
// builders, not those of an app with no server yet, not where RAK has no
// engine tools set up, and never to the planner.
func TestOnlyAnEngineAppsBuildersAreListedTheEngineTools(t *testing.T) {
	for _, c := range []struct {
		backend store.Backend
		tools   bool
		want    string
	}{
		{store.BackendEngine, true, "next_task check_app_yaml engine_client engine_binary"},
		{store.BackendGo, true, "next_task"},
		{store.BackendNone, true, "next_task"},
		{store.BackendEngine, false, "next_task"},
	} {
		var f *builderFixture
		if c.tools {
			f, _ = engineFixture(t, c.backend)
		} else {
			f = newBuilderFixture(t)
			if err := f.st.SetProjectBackend(context.Background(), f.project.ID, c.backend); err != nil {
				t.Fatal(err)
			}
		}
		slug := f.project.Slug
		for _, agent := range []string{f.agent(template.BuilderAgent(slug)), f.agent(template.StepsAgent(slug))} {
			a := f.post(t, rpc("tools/list", nil), map[string]string{AgentHeader: agent})
			if got := strings.Join(toolNamesOf(t, a), " "); got != c.want {
				t.Errorf("%q (engine tools %v): %s is listed %q", c.backend, c.tools, agent, got)
			}
		}
		a := f.post(t, rpc("tools/list", nil), map[string]string{AgentHeader: "rak/planner", ConversationHeader: "conv-1"})
		if got := strings.Join(toolNamesOf(t, a), " "); strings.Contains(got, "app_yaml") || strings.Contains(got, "engine_client") {
			t.Errorf("the planner is listed %q", got)
		}
	}
}

// The engine's tools are an engine app's builders', whoever lists them: the
// planner and an agent of no project's builders are refused them, a Go
// app's builder is told its app has no app.yaml, and an engine app's builder
// where RAK has no engine tools set up is told not to commit the file yet.
func TestTheEngineToolsAreAnEngineAppsBuilders(t *testing.T) {
	f, e := engineFixture(t, store.BackendEngine)
	slug := f.project.Slug
	for _, name := range []string{"check_app_yaml", "engine_client"} {
		for _, agent := range []string{"rak/planner", "", "other-builder/steps-" + slug} {
			text, isErr, _ := toolResult(t, f.post(t, call(name, map[string]any{"app_yaml": bakeryYAML}),
				map[string]string{AgentHeader: agent, ConversationHeader: "conv-1"}))
			if !isErr || text != NotAnEngineAppsBuilders {
				t.Errorf("%q called %s: %v %q", agent, name, isErr, text)
			}
		}
	}
	if got := e.calls(); len(got) != 0 {
		t.Fatalf("the engine was asked %v", got)
	}

	goApp, ge := engineFixture(t, store.BackendGo)
	for _, name := range []string{"check_app_yaml", "engine_client"} {
		if text, isErr, _ := goApp.engineCall(t, name, map[string]any{"app_yaml": bakeryYAML}); !isErr || text != NotAnEngineApp {
			t.Errorf("a Go app's builder called %s: %v %q", name, isErr, text)
		}
	}
	if got := ge.calls(); len(got) != 0 {
		t.Fatalf("the engine was asked %v for a Go app", got)
	}

	none := newBuilderFixture(t)
	if err := none.st.SetProjectBackend(context.Background(), none.project.ID, store.BackendEngine); err != nil {
		t.Fatal(err)
	}
	if text, isErr, _ := none.engineCall(t, "check_app_yaml", map[string]any{"app_yaml": bakeryYAML}); !isErr || text != noEngineTools {
		t.Errorf("with no engine tools: %v %q", isErr, text)
	}
}

// rak_check_app_yaml sends the whole file to the engine and answers ok, or
// each problem where and what.
func TestCheckAppYAMLAnswersTheEnginesProblems(t *testing.T) {
	f, e := engineFixture(t, store.BackendEngine)
	_, isErr, res := f.engineCall(t, "check_app_yaml", map[string]any{"app_yaml": bakeryYAML})
	if isErr || res["ok"] != true || len(res["problems"].([]any)) != 0 || !strings.Contains(res["next"].(string), "commit") {
		t.Fatalf("a clean file: %v %v", isErr, res)
	}
	if got := e.calls(); len(got) != 1 || got[0] != "check:"+bakeryYAML {
		t.Fatalf("the engine was asked %q", got)
	}

	e.problems = []engine.Problem{{Path: "collections.cakes.fields.price", Message: "money is written as money, not number"}}
	_, isErr, res = f.engineCall(t, "check_app_yaml", map[string]any{"app_yaml": bakeryYAML})
	ps, _ := res["problems"].([]any)
	if isErr || res["ok"] != false || len(ps) != 1 ||
		ps[0].(map[string]any)["path"] != "collections.cakes.fields.price" ||
		ps[0].(map[string]any)["message"] != "money is written as money, not number" {
		t.Fatalf("a file with a problem: %v %v", isErr, res)
	}

	e.problems, e.err = nil, errors.New("engine: dial tcp: connection refused")
	if text, isErr, _ := f.engineCall(t, "check_app_yaml", map[string]any{"app_yaml": bakeryYAML}); !isErr || text != engineUnreachable {
		t.Fatalf("an engine not answering: %v %q", isErr, text)
	}
	e.err = engine.ErrTooLarge
	for _, name := range []string{"check_app_yaml", "engine_client"} {
		if text, isErr, _ := f.engineCall(t, name, map[string]any{"app_yaml": bakeryYAML}); !isErr || text != engineTooLarge {
			t.Fatalf("%s of a file too large for the tools: %v %q", name, isErr, text)
		}
	}
}

// rak_engine_client answers the client and where it is written, or the
// file's problems as a refusal.
func TestEngineClientAnswersTheClient(t *testing.T) {
	f, e := engineFixture(t, store.BackendEngine)
	_, isErr, res := f.engineCall(t, "engine_client", map[string]any{"app_yaml": bakeryYAML})
	if isErr || res["path"] != template.EngineClientPath || res["client"] != e.client ||
		!strings.Contains(res["next"].(string), template.EngineClientPath) {
		t.Fatalf("the client: %v %v", isErr, res)
	}
	if got := e.calls(); len(got) != 1 || got[0] != "client:"+bakeryYAML {
		t.Fatalf("the engine was asked %q", got)
	}

	e.problems = []engine.Problem{{Path: "flows.order", Message: "a flow needs at least one step"}, {Message: "app is required"}}
	text, isErr, _ := f.engineCall(t, "engine_client", map[string]any{"app_yaml": bakeryYAML})
	if !isErr || !strings.Contains(text, "- flows.order: a flow needs at least one step") || !strings.Contains(text, "- app is required") {
		t.Fatalf("a file with problems: %v %q", isErr, text)
	}
}

// What the engine's tools are sent is held to the schema before the engine
// is asked anything.
func TestTheEngineToolsArgumentsAreChecked(t *testing.T) {
	f, e := engineFixture(t, store.BackendEngine)
	for _, args := range []any{
		map[string]any{},
		map[string]any{"app_yaml": "  \n"},
		map[string]any{"app_yaml": 7},
		map[string]any{"app_yaml": bakeryYAML, "path": "backend/app.yaml"},
		map[string]any{"app_yaml": strings.Repeat("a", maxAppYAMLChars+1)},
	} {
		for _, name := range []string{"check_app_yaml", "engine_client"} {
			if _, isErr, _ := f.engineCall(t, name, args); !isErr {
				t.Errorf("%s took %.80v", name, args)
			}
		}
	}
	if got := e.calls(); len(got) != 0 {
		t.Fatalf("the engine was asked %d times", len(got))
	}
}

// An engine app's builder is told its server's form by rak_next_task too,
// as its run's input tells it.
func TestNextTaskTellsAnEngineAppItsServersForm(t *testing.T) {
	for _, backend := range []store.Backend{store.BackendEngine, store.BackendGo} {
		f, _ := engineFixture(t, backend)
		ctx := context.Background()
		sp, err := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Ana's Bakery", "Cakes", "# Ana's Bakery",
			[]store.Step{{Title: "Order a cake", Description: "The home page."},
				{Title: "Ana's orders", Description: "The orders, saved.", Backend: true}})
		if err != nil {
			t.Fatal(err)
		}
		if sp, err = f.st.AcceptSpec(ctx, sp.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildSteps,
			SpecID: sp.ID, Step: 2, Stage: store.StageRun, RunID: "run-1"}); err != nil {
			t.Fatal(err)
		}
		_, isErr, res := f.next(t, "run-1", map[string]any{})
		what, _ := res["what_to_do"].(string)
		want := buildtask.ServerLineFor(backend)
		if isErr || !strings.Contains(what, want) {
			t.Fatalf("%s: the task: %v %q", backend, isErr, what)
		}
		if backend == store.BackendEngine && strings.Contains(what, buildtask.ServerLine) {
			t.Fatalf("an engine app was told the Go backend's line: %q", what)
		}
	}
}

// A Go app moving onto the engine (a move queued or running) is given the
// engine's tools: its move's builder writes the app's app.yaml and client.
// Once the move ends, a Go app's builders are listed them no more.
func TestAMovingGoAppsBuildersAreGivenTheEngineTools(t *testing.T) {
	f, e := engineFixture(t, store.BackendGo)
	ctx := context.Background()
	moves, err := f.st.QueueEngineMigrations(ctx, []store.MigrationAsk{{ProjectID: f.project.ID, Reason: "Move it", AskedBy: "admin-1"}})
	if err != nil || len(moves) != 1 {
		t.Fatalf("the move %v: %v", moves, err)
	}
	listed := func() string {
		a := f.post(t, rpc("tools/list", nil), map[string]string{AgentHeader: f.agent(template.StepsAgent(f.project.Slug))})
		return strings.Join(toolNamesOf(t, a), " ")
	}
	if got := listed(); got != "next_task check_app_yaml engine_client engine_binary" {
		t.Fatalf("a moving Go app's builder is listed %q", got)
	}
	if text, isErr, _ := f.engineCall(t, "check_app_yaml", map[string]any{"app_yaml": bakeryYAML}); isErr {
		t.Fatalf("a moving Go app's check was refused: %q", text)
	}
	if got := e.calls(); len(got) != 1 || got[0] != "check:"+bakeryYAML {
		t.Fatalf("the engine was asked %v", got)
	}
	if err := f.st.FinishEngineMigration(ctx, moves[0].ID, store.MigrationStopped, "The engine cannot say a timed job.", "stopped", 0); err != nil {
		t.Fatal(err)
	}
	if got := listed(); got != "next_task" {
		t.Fatalf("a Go app whose move ended is listed %q", got)
	}
}
