package mcpserver

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// builderFixture is RAK's MCP server as a project's builders call it: the
// gateway names the agent (<slug>-builder/<agent>) and its run, and a call
// of rak_next_task waits on a clock of the test's own.
type builderFixture struct {
	*fixture
	spec store.Spec

	mu    sync.Mutex
	now   time.Time
	slept int
	// onSleep is called (unlocked) at each poll of a waiting call, with how
	// many it has made.
	onSleep func(n int)
	done    chan struct{}
}

func newBuilderFixture(t *testing.T, opts ...func(*Options)) *builderFixture {
	t.Helper()
	f := &builderFixture{now: time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC), done: make(chan struct{})}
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
	sp, err := st.ProposeSpec(ctx, p.ID, store.SpecWebApp, "Ana's Bakery", "Cakes", "# Ana's Bakery",
		[]store.Step{{Title: "Order a cake", Description: "The home page and the order form."},
			{Title: "Ana's orders", Description: "The orders page."}, {Title: "Gallery", Description: "The cakes she made."}})
	if err != nil {
		t.Fatal(err)
	}
	if sp, err = st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	f.spec = sp
	o := Options{
		TaskWait: 4 * time.Minute, TaskPoll: 2 * time.Second, RunWait: 30 * time.Second, Done: f.done,
		Now: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		},
		Sleep: func(ctx context.Context, d time.Duration) error {
			f.mu.Lock()
			f.now = f.now.Add(d)
			f.slept++
			n, hook := f.slept, f.onSleep
			f.mu.Unlock()
			if hook != nil {
				hook(n)
			}
			select {
			case <-f.done:
				return errStopping
			default:
			}
			return ctx.Err()
		},
	}
	for _, opt := range opts {
		opt(&o)
	}
	srv := httptest.NewServer(NewWith(st, token, o))
	t.Cleanup(srv.Close)
	f.fixture = &fixture{st: st, srv: srv, project: p, conv: ""}
	return f
}

// agent is the gateway's name for one of the project's agents.
func (f *builderFixture) agent(service string) string {
	return template.BuilderApplication(f.project.Slug) + "/" + service
}

// steps is a steps build of the project, running run, at its first task.
func (f *builderFixture) steps(t *testing.T, run string) store.Build {
	t.Helper()
	b, err := f.st.CreateBuild(context.Background(), store.Build{ProjectID: f.project.ID, Kind: store.BuildSteps,
		SpecID: f.spec.ID, Step: 2, Stage: store.StageRun, RunID: run})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *builderFixture) set(t *testing.T, b store.Build) {
	t.Helper()
	if err := f.st.UpdateBuild(context.Background(), b); err != nil {
		t.Fatal(err)
	}
}

// next calls rak_next_task as the steps agent of the project, in run.
func (f *builderFixture) next(t *testing.T, run string, args any) (string, bool, map[string]any) {
	t.Helper()
	// A builder names the task it publishes, as RAK answered it: a publish
	// that names none is the run's current task's.
	if m, ok := args.(map[string]any); ok {
		if pub, ok := m["published"].(map[string]any); ok {
			if _, named := pub["task_id"]; !named {
				if b, err := f.st.BuildOfRun(context.Background(), run); err == nil {
					pub["task_id"] = buildtask.TaskID(b)
				}
			}
		}
	}
	return f.nextAsIs(t, run, args)
}

// nextAsIs calls next_task with args as they are.
func (f *builderFixture) nextAsIs(t *testing.T, run string, args any) (string, bool, map[string]any) {
	t.Helper()
	return toolResult(t, f.post(t, call("next_task", args), map[string]string{
		AgentHeader: f.agent(template.StepsAgent(f.project.Slug)), RunHeader: run, ConversationHeader: ""}))
}

func toolNamesOf(t *testing.T, a answer) []string {
	t.Helper()
	var names []string
	for _, raw := range a.body["result"].(map[string]any)["tools"].([]any) {
		names = append(names, raw.(map[string]any)["name"].(string))
	}
	return names
}

// A project's builders are listed their one tool, and the planner its own.
func TestEachAgentIsListedItsOwnTools(t *testing.T) {
	f := newBuilderFixture(t)
	slug := f.project.Slug
	for _, agent := range []string{f.agent(template.BuilderAgent(slug)), f.agent(template.StepsAgent(slug))} {
		a := f.post(t, rpc("tools/list", nil), map[string]string{AgentHeader: agent})
		if got := toolNamesOf(t, a); len(got) != 1 || got[0] != "next_task" {
			t.Errorf("%s is listed %v", agent, got)
		}
	}
	for _, agent := range []string{"rak/planner", "", template.BuilderApplication(slug) + "/builder", "other-builder/steps-" + slug} {
		a := f.post(t, rpc("tools/list", nil), map[string]string{AgentHeader: agent, ConversationHeader: "conv-1"})
		got := toolNamesOf(t, a)
		if len(got) != len(toolNames) || strings.Contains(strings.Join(got, " "), "next_task") {
			t.Errorf("%q is listed %v", agent, got)
		}
	}
}

// rak_next_task is a builder's, by the agent the gateway names: the planner,
// an agent of no project's builders and a call naming none are refused it,
// and a builder is refused the planner's tools.
func TestTheBuildersToolIsTheBuilders(t *testing.T) {
	f := newBuilderFixture(t)
	slug := f.project.Slug
	f.steps(t, "run-1")
	for _, agent := range []string{"rak/planner", "", template.BuilderApplication(slug) + "/builder",
		"other-builder/steps-" + slug, slug + "/steps-" + slug, "rak/steps-" + slug} {
		text, isErr, _ := toolResult(t, f.post(t, call("next_task", map[string]any{}),
			map[string]string{AgentHeader: agent, RunHeader: "run-1", ConversationHeader: "conv-1"}))
		if !isErr || text != NotTheBuilders {
			t.Errorf("%q called rak_next_task: %v %q", agent, isErr, text)
		}
	}
	for _, name := range toolNames {
		for _, conv := range []string{"", "conv-1"} {
			text, isErr, _ := toolResult(t, f.post(t, call(name, map[string]any{}),
				map[string]string{AgentHeader: f.agent(template.StepsAgent(slug)), RunHeader: "run-1", ConversationHeader: conv}))
			if !isErr || text != NotThePlanners {
				t.Errorf("a builder called %s (conversation %q): %v %q", name, conv, isErr, text)
			}
		}
	}
	// The planner's own tools are its still.
	if _, isErr, _ := toolResult(t, f.post(t, call("get_project", nil), map[string]string{AgentHeader: "rak/planner", ConversationHeader: "conv-1"})); isErr {
		t.Error("the planner was refused get_project")
	}
}

// The build is the run's: a run of another project's build, a run RAK has
// no build of and a call naming no run are refused.
func TestTheTaskIsTheRunsBuilds(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	u, _ := f.st.UpsertGoogleUser(ctx, "bo@example.com", "Bo", "sub-2")
	other, _ := f.st.CreateProject(ctx, u.ID, "Bo's Garage")
	if _, err := f.st.CreateBuild(ctx, store.Build{ProjectID: other.ID, Kind: store.BuildChange, RunID: "run-bo", ChangeID: "c"}); err != nil {
		t.Fatal(err)
	}
	if text, isErr, _ := f.next(t, "run-bo", nil); !isErr || !strings.Contains(text, "not one of this app's builds") {
		t.Errorf("another project's run: %v %q", isErr, text)
	}
	if text, isErr, _ := f.next(t, "", nil); !isErr || !strings.Contains(text, "names none") {
		t.Errorf("no run: %v %q", isErr, text)
	}
	if text, isErr, _ := f.next(t, "run-none", nil); !isErr || !strings.Contains(text, "no build of this run") {
		t.Errorf("a run of no build: %v %q", isErr, text)
	}
	// A run whose build is recorded while its first call waits is answered.
	late := f.slept
	f.onSleep = func(n int) {
		if n-late == 3 {
			f.steps(t, "run-late")
		}
	}
	if _, isErr, res := f.next(t, "run-late", nil); isErr || res["task"] != "step" || res["step"] != float64(2) {
		t.Errorf("a run recorded late: %v %v", isErr, res)
	}
	for _, bad := range []any{map[string]any{"published": map[string]any{"pr": "12"}}, map[string]any{"published": map[string]any{"pr": 0}},
		map[string]any{"publish": map[string]any{"pr": 1}}, map[string]any{"published": map[string]any{"pr": 1, "url": "x"}}} {
		if _, isErr, _ := f.next(t, "run-late", bad); !isErr {
			t.Errorf("%v was taken", bad)
		}
	}
}

// What rak_next_task answers a steps build's run, as the orchestrator moves
// its task on: its first task; a wait while its last pull request goes
// live; the next step once it is; a fix of a release that failed, first; a
// change the customer accepted meanwhile; done once nothing is left.
func TestNextTaskAnswersTheBuildsTaskInTurn(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b := f.steps(t, "run-1")

	_, isErr, res := f.next(t, "run-1", map[string]any{})
	if isErr || res["task"] != "step" || res["step"] != float64(2) || res["of"] != float64(3) || res["title"] != "Ana's orders" ||
		!strings.Contains(res["what_to_do"].(string), `"Step 2: …"`) {
		t.Fatalf("the first task: %v %v", isErr, res)
	}

	// The builder published step 2 as #12: it waits while RAK puts it live,
	// and is answered wait at the call's end.
	start := f.slept
	_, isErr, res = f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 12, "summary": "The orders page."}})
	if isErr || res["task"] != "wait" || f.slept-start != 120 {
		t.Fatalf("while #12 goes live: %v %v after %d polls", isErr, res, f.slept-start)
	}
	if got, _ := f.st.Build(ctx, b.ID); got.PublishedPR != 12 || got.PublishedSeq != 1 {
		t.Fatalf("what it published was not kept: %+v", got)
	}
	// Asked again with nothing, it still waits for #12.
	f.onSleep = func(n int) {
		if n == f.slept && n-start == 125 {
			// RAK put step 2 live: step 3 is the run's next task.
			got, _ := f.st.Build(ctx, b.ID)
			got.LastPR, got.LiveThrough, got.TasksLive, got.Step, got.TaskSeq = 12, 2, 1, 3, 2
			f.set(t, got)
		}
	}
	_, isErr, res = f.next(t, "run-1", map[string]any{})
	if isErr || res["task"] != "step" || res["step"] != float64(3) || !strings.Contains(res["what_to_do"].(string), "It is the last step") {
		t.Fatalf("once step 2 is live: %v %v", isErr, res)
	}
	f.onSleep = nil

	// Step 3's release failed while the run went on: the fix is its next
	// task, the failure quoted.
	got, _ := f.st.Build(ctx, b.ID)
	got.LastPR, got.Task, got.TaskError, got.TaskSeq, got.RunFixes = 13, store.TaskFix, "npm ERR! missing script: build", 3, 1
	f.set(t, got)
	_, isErr, res = f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 13}})
	if isErr || res["task"] != "fix" || res["step"] != float64(3) || res["error"] != "npm ERR! missing script: build" ||
		!strings.Contains(res["what_to_do"].(string), `"Fix step 3: …"`) {
		t.Fatalf("a fix: %v %v", isErr, res)
	}
	// A pull request of an earlier task is said, and the task stays.
	text, isErr, res := f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 12}})
	if isErr || res["task"] != "fix" || !strings.Contains(text, "#12 was an earlier task's") {
		t.Fatalf("an earlier pull request: %v %s", isErr, text)
	}

	// A change the customer accepted meanwhile, once the fix is live.
	c, _ := f.st.ProposeChange(ctx, f.project.ID, "Show the cakes' prices in rupees.")
	c, _ = f.st.AcceptChange(ctx, c.ID)
	got, _ = f.st.Build(ctx, b.ID)
	got.LastPR, got.LiveThrough, got.Task, got.TaskError, got.TaskChangeID, got.TaskSeq = 14, 3, store.TaskChange, "", c.ID, 4
	f.set(t, got)
	_, isErr, res = f.next(t, "run-1", nil)
	if isErr || res["task"] != "change" || res["change"] != "Show the cakes' prices in rupees." ||
		!strings.Contains(res["what_to_do"].(string), `"Change: …"`) {
		t.Fatalf("a change: %v %v", isErr, res)
	}

	// Nothing left.
	got, _ = f.st.Build(ctx, b.ID)
	got.LastPR, got.Task, got.TaskChangeID, got.TaskSeq = 15, "", "", 5
	f.set(t, got)
	if _, isErr, res = f.next(t, "run-1", nil); isErr || res["task"] != "done" {
		t.Fatalf("nothing left: %v %v", isErr, res)
	}
	// An ended build is done, whatever its task.
	got, _ = f.st.Build(ctx, b.ID)
	got.Status, got.Task, got.TaskSeq = store.BuildFailed, store.TaskStep, 6
	f.set(t, got)
	if _, isErr, res = f.next(t, "run-1", nil); isErr || res["task"] != "done" {
		t.Fatalf("an ended build: %v %v", isErr, res)
	}
}

// A run of a build of one task (a step's own run, as where RAK builds one
// step a run, and every build of a project from before) is answered its one
// task, and done once it has published it.
func TestARunOfOneTaskIsDoneOnceItPublished(t *testing.T) {
	f := newBuilderFixture(t)
	if _, err := f.st.CreateBuild(context.Background(), store.Build{ProjectID: f.project.ID, Kind: store.BuildStep,
		SpecID: f.spec.ID, Step: 2, Stage: store.StageRun, RunID: "run-2"}); err != nil {
		t.Fatal(err)
	}
	if _, isErr, res := f.next(t, "run-2", nil); isErr || res["task"] != "step" || res["step"] != float64(2) {
		t.Fatalf("its task: %v %v", isErr, res)
	}
	start := f.slept
	if _, isErr, res := f.next(t, "run-2", map[string]any{"published": map[string]any{"pr": 4}}); isErr || res["task"] != "done" || f.slept != start {
		t.Fatalf("once published: %v %v, %d polls", isErr, res, f.slept-start)
	}
}

// A run of one task is never handed the task again once it reported on it:
// with a pull request, or with none (the task needed no change), which is
// kept on its build. A fix is never none.
func TestARunIsNotHandedATaskItReportedOn(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	var last *store.Build
	changeBuild := func(run, desc string, kind store.BuildKind) store.Build {
		t.Helper()
		if last != nil {
			// A project builds one build at a time: the last one ended.
			got, _ := f.st.Build(ctx, last.ID)
			got.Status, got.Stage = store.BuildSucceeded, store.StageDone
			f.set(t, got)
		}
		c, _ := f.st.ProposeChange(ctx, f.project.ID, desc)
		c, _ = f.st.AcceptChange(ctx, c.ID)
		b, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: kind, ChangeID: c.ID,
			Stage: store.StageRun, RunID: run})
		if err != nil {
			t.Fatal(err)
		}
		last = &b
		return b
	}

	changeBuild("run-1", "Build step 3", store.BuildChange)
	if _, isErr, res := f.next(t, "run-1", nil); isErr || res["task"] != "change" || res["change"] != "Build step 3" {
		t.Fatalf("its task: %v %v", isErr, res)
	}
	if _, isErr, res := f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 4, "summary": "Steps 3-5."}}); isErr || res["task"] != "done" {
		t.Fatalf("once published: %v %v", isErr, res)
	}
	// Asked again with nothing, the run is done: the change is not its again.
	if _, isErr, res := f.next(t, "run-1", map[string]any{}); isErr || res["task"] != "done" {
		t.Fatalf("asked again: %v %v", isErr, res)
	}

	b := changeBuild("run-2", "Build step 3 again", store.BuildChange)
	text, isErr, res := f.next(t, "run-2", map[string]any{"published": map[string]any{"none": "The gallery is live already, from #4."}})
	if isErr || res["task"] != "done" {
		t.Fatalf("none: %v %s", isErr, text)
	}
	if got, _ := f.st.Build(ctx, b.ID); got.ReportedNone() != "The gallery is live already, from #4." || got.PublishedPR != 0 {
		t.Fatalf("the none was not kept: %+v", got)
	}
	if _, isErr, res := f.next(t, "run-2", nil); isErr || res["task"] != "done" {
		t.Fatalf("asked again after none: %v %v", isErr, res)
	}

	// None is a line of text, and no pull request with it.
	for _, bad := range []any{map[string]any{"published": map[string]any{"none": ""}},
		map[string]any{"published": map[string]any{"none": 3}},
		map[string]any{"published": map[string]any{"none": strings.Repeat("a", 601)}},
		map[string]any{"published": map[string]any{"none": "x", "pr": 5}}} {
		if _, isErr, _ := f.next(t, "run-2", bad); !isErr {
			t.Errorf("%v was taken", bad)
		}
	}
	// A release's fix is a pull request.
	changeBuild("run-3", "Fix it", store.BuildFix)
	if text, isErr, _ := f.next(t, "run-3", map[string]any{"published": map[string]any{"none": "Nothing to fix."}}); !isErr || !strings.Contains(text, "A fix is a pull request") {
		t.Fatalf("a fix's none: %v %q", isErr, text)
	}
	// A fix of the checker's issues may need no change: the acceptance
	// tests, not the app, were wrong, and RAK checks again.
	fix := changeBuild("run-4", "Fix the checker's issues", store.BuildFix)
	fix.TaskError = buildtask.CheckIssuesLead + ":\n\n1. FAIL: page errors on /"
	f.set(t, fix)
	why := "The test greps \"uncaught\", which the clean report says; the page has no errors."
	if text, isErr, _ := f.next(t, "run-4", map[string]any{"published": map[string]any{"none": why}}); isErr {
		t.Fatalf("a check fix's none: %q", text)
	}
	if got, _ := f.st.Build(ctx, fix.ID); got.ReportedNone() != why {
		t.Fatalf("the check fix's none was not kept: %+v", got)
	}
}

// A wait under way as the server stops is answered wait at once, asking the
// builder to wait before it calls again: a release replaces the server, and a
// call made at once would find none.
func TestAWaitEndsAsTheServerStops(t *testing.T) {
	f := newBuilderFixture(t)
	f.steps(t, "run-1")
	start := f.slept
	f.onSleep = func(n int) {
		if n-start == 3 {
			close(f.done)
		}
	}
	_, isErr, res := f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 12}})
	if isErr || res["task"] != "wait" || f.slept-start != 3 || !strings.Contains(res["what_to_do"].(string), "restarting") {
		t.Fatalf("as the server stops: %v %v after %d polls", isErr, res, f.slept-start)
	}
	if res["seconds"] != float64(restartWait) || !strings.Contains(res["what_to_do"].(string), "Wait 30 seconds (`sleep 30`), then call rak_next_task again") {
		t.Fatalf("as the server stops, the builder is not asked to wait: %v", res)
	}
}

// Steps a change's pull request built ("Steps 2-3: …") are live: get_project
// and get_build_status say so, and propose_change refuses a change that only
// asks for one of them, in words the planner passes on.
func TestAStepAChangeBuiltIsLive(t *testing.T) {
	f := newBuilderFixture(t)
	f.conv = "conv-1"
	ctx := context.Background()
	planner := map[string]string{AgentHeader: "rak/planner"}
	first, _ := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildInitial, SpecID: f.spec.ID, Step: 1})
	first.Status, first.Stage = store.BuildSucceeded, store.StageDone
	f.set(t, first)
	p, _ := f.st.Project(ctx, f.project.ID)
	p.Status, p.LiveURL = store.ProjectLive, "https://web-bakery.example"
	_ = f.st.UpdateProject(ctx, p)

	// Only step 1 is live: step 3 is a change to make.
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "Build step 3."}), planner)); isErr {
		t.Fatalf("step 3 before it is live: %s", text)
	}
	// A change asked for step 2 and its pull request built steps 2 to 3.
	ch, _ := f.st.LatestChange(ctx, f.project.ID)
	ch, _ = f.st.AcceptChange(ctx, ch.ID)
	b, _ := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
	b.Status, b.Stage, b.LiveThrough = store.BuildSucceeded, store.StageDone, 3
	f.set(t, b)

	_, _, proj := toolResult(t, f.post(t, call("get_project", nil), planner))
	if bv, _ := proj["build"].(map[string]any); bv["kind"] != "change" || bv["live_steps"] != float64(3) {
		t.Fatalf("get_project's build: %v", proj["build"])
	}
	if _, _, res := toolResult(t, f.post(t, call("get_build_status", nil), planner)); res["live_steps"] != float64(3) {
		t.Fatalf("get_build_status: %v", res)
	}
	for _, asked := range []string{"Build step 3", "Please build step 3: Gallery.", "step 2", "Build the gallery", "Gallery", "Step 3 of the plan"} {
		text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": asked}), planner))
		if !isErr || !strings.Contains(text, "is live already") || !strings.Contains(text, "all 3 steps of the plan are built and live") ||
			!strings.Contains(text, "Nothing was proposed") {
			t.Errorf("%q: %v %q", asked, isErr, text)
		}
	}
	// A change to a live step is a change.
	for _, asked := range []string{"Add prices to the gallery", "Build step 3 again with bigger photos", "Step 30"} {
		if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": asked}), planner)); isErr {
			t.Errorf("%q was refused: %s", asked, text)
		}
	}
	// A change that failed put nothing live.
	b.Status = store.BuildFailed
	f.set(t, b)
	if text, isErr, _ := toolResult(t, f.post(t, call("propose_change", map[string]any{"description": "Build step 3"}), planner)); isErr {
		t.Errorf("after a change that failed: %s", text)
	}
}

func TestAskedStep(t *testing.T) {
	sp := &store.Spec{Steps: []store.Step{{Title: "Order a cake"}, {Title: "Ana's orders"}, {Title: "The gallery."}}}
	for desc, want := range map[string]int{
		"Build step 3": 3, "build step 3.": 3, "Please build step 2 now": 2, "Step 3: The gallery": 3, "step 3 (Gallery)": 3,
		"Go ahead with step 1!": 1, "Add the gallery": 3, "Ana's orders": 2, "make step 3 of the plan": 3,
		"Build step 3 and step 4": 0, "Step 4": 0, "Step 0": 0, "step 3 with prices": 0, "Add prices to the gallery": 0,
		"": 0, "Build": 0, "steps 2": 0,
	} {
		if got := askedStep(desc, sp); got != want {
			t.Errorf("askedStep(%q) = %d, want %d", desc, got, want)
		}
	}
	if askedStep("Build step 1", nil) != 0 {
		t.Error("a project with no spec asked for a step")
	}
}

// get_build_status and get_project tell the truth of a steps build: the
// task its run is at, and how many steps are live.
func TestABuildOfTheStepsInOneRunSaysWhereItIs(t *testing.T) {
	f := newBuilderFixture(t)
	f.conv = "conv-1"
	ctx := context.Background()
	b := f.steps(t, "run-1")
	status := func() map[string]any {
		t.Helper()
		_, isErr, res := toolResult(t, f.post(t, call("get_build_status", nil), map[string]string{AgentHeader: "rak/planner"}))
		if isErr {
			t.Fatalf("get_build_status: %v", res)
		}
		return res
	}
	if res := status(); res["step"] != "step 2 of 3: Ana's orders (one run builds steps 2 to 3, and step 1 is live)" || res["live_steps"] != float64(1) {
		t.Fatalf("at its first task: %v", res)
	}
	// Step 2 live; a change taken before step 3.
	c, _ := f.st.ProposeChange(ctx, f.project.ID, "Show prices in rupees.")
	c, _ = f.st.AcceptChange(ctx, c.ID)
	got, _ := f.st.Build(ctx, b.ID)
	got.LiveThrough, got.TasksLive, got.Step, got.Task, got.TaskChangeID, got.TaskSeq = 2, 1, 3, store.TaskChange, c.ID, 2
	f.set(t, got)
	if res := status(); res["step"] != "a change the customer accepted, before step 3 of 3: Gallery (one run builds steps 2 to 3, and steps 1 to 2 are live)" ||
		res["live_steps"] != float64(2) {
		t.Fatalf("at a change: %v", res)
	}
	// Step 3's release failed: the run fixes it.
	got.Task, got.TaskChangeID, got.TaskError, got.TaskSeq = store.TaskFix, "", "npm ERR!", 4
	f.set(t, got)
	if res := status(); res["step"] != "fixing the release of step 3 of 3: Gallery (one run builds steps 2 to 3, and steps 1 to 2 are live)" {
		t.Fatalf("at a fix: %v", res)
	}
	_, _, proj := toolResult(t, f.post(t, call("get_project", nil), map[string]string{AgentHeader: "rak/planner"}))
	if bv, _ := proj["build"].(map[string]any); bv["kind"] != "steps" || bv["live_steps"] != float64(2) ||
		!strings.HasPrefix(bv["step"].(string), "fixing the release of step 3 of 3") {
		t.Fatalf("get_project's build: %v", proj["build"])
	}
	// Every step live, the run ending.
	got.LiveThrough, got.Task, got.TaskError, got.TaskSeq = 3, "", "", 5
	f.set(t, got)
	if res := status(); res["step"] != "all 3 steps are live; the run has ended or is ending" || res["live_steps"] != float64(3) {
		t.Fatalf("all live: %v", res)
	}
	// A build that failed at a step says it did not go live.
	got.LiveThrough, got.Step, got.Task, got.Status = 2, 3, store.TaskFix, store.BuildFailed
	f.set(t, got)
	if res := status(); res["status"] != "failed" || res["step"] != "step 3 of 3: Gallery, which did not go live (one run builds steps 2 to 3, and steps 1 to 2 are live)" {
		t.Fatalf("failed: %v", res)
	}
}
