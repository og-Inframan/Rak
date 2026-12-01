package orchestrator

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// The builders' line of RAK's MCP server's tools, as the template writes it
// now, and as projects made before rak_engine_binary have it.
const (
	toolsNow    = "              tools: [next_task, check_app_yaml, engine_client, engine_binary]\n"
	toolsBefore = "              tools: [next_task, check_app_yaml, engine_client]\n"
)

// toolsGiven is the line RAK says as it gives the builders the engine.
const toolsGiven = "RAK gave the builders rak_engine_binary, and waits for their release."

// fromBefore makes the project's inframan.yaml one from before
// rak_engine_binary, as its builders' release lists their tools.
func (e *env) fromBefore() {
	e.t.Helper()
	e.gh.mu.Lock()
	defer e.gh.mu.Unlock()
	r := e.gh.repos[bakeryRepo]
	file := string(r.files["inframan.yaml"])
	if strings.Count(file, toolsNow) != 2 {
		e.t.Fatalf("the builders' tools are not the template's:\n%s", file)
	}
	r.files["inframan.yaml"] = []byte(strings.ReplaceAll(file, toolsNow, toolsBefore))
}

// toolCommits is how many commits gave the builders their tools alone.
func (e *env) toolCommits() int {
	e.gh.mu.Lock()
	defer e.gh.mu.Unlock()
	n := 0
	for _, m := range e.gh.messages {
		if m == builderToolsMessage {
			n++
		}
	}
	return n
}

// replace sets *v to to for the test.
func replace[T any](t *testing.T, v *T, to T) {
	t.Helper()
	was := *v
	*v = to
	t.Cleanup(func() { *v = was })
}

// A steps run started before its builders had rak_engine_binary (its
// project's file lists the engine's other tools alone): before it is handed
// its next task, RAK gives both builders the engine's tool in their
// inframan.yaml and waits for the builder application's release of it,
// which the run calls as soon as it is out; and it does so once.
func TestAStepsRunIsGivenTheEngineBeforeItsNextTask(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	var atStep3 string
	e.pf.onTask = func(n int, _ buildtask.Answer) {
		switch n {
		case 1:
			e.fromBefore()
		case 2:
			atStep3 = e.gh.file(bakeryRepo, "inframan.yaml")
		}
	}
	e.runAll(e.engine("w1"))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if strings.Count(atStep3, toolsNow) != 2 {
		t.Fatalf("the run was handed step 3 before its builders had the engine:\n%s", atStep3)
	}
	if n := e.toolCommits(); n != 1 {
		t.Fatalf("%d commits gave the builders their tools", n)
	}
	steps := e.builds()[1]
	msgs := e.messages(steps.ID)
	// Given as step 2 went live, before step 3 was handed out.
	i := slices.Index(msgs, "smoke: "+toolsGiven)
	if live := slices.Index(msgs, "smoke: Step 2 of 3, Order a cake, is live at "+liveURL+"."); i < 0 || live != i+1 ||
		hasLine(msgs, "smoke: The builders' release of rak_engine_binary did not come, so they go on without it.") {
		t.Fatalf("the steps build's feed:\n%s", strings.Join(msgs, "\n"))
	}
	// Waited for: the builder application released the commit.
	if shas := e.gh.instructionSHAs(bakeryRepo); len(shas) == 0 {
		t.Fatal("no release of the builders' tools")
	}
}

// A project from before whose builders' instructions cannot be brought to
// the template's (ApplyInstructions refuses its file): before its change's
// run starts, RAK still gives the builders the engine's tool alone, waits
// for its release, and tells the run nothing of the engine. Where its
// instructions are brought up to date, they carry the tools, and nothing
// more is committed: one read of the file.
func TestAProjectFromBeforeIsGivenTheEngineBeforeItsRun(t *testing.T) {
	for _, refused := range []bool{false, true} {
		e := newEnv(t)
		e.runAll(e.engine("w0"))
		e.fromBefore()
		if refused {
			replace(t, &applyInstructions, func([]byte, string) ([]byte, bool, error) {
				return nil, false, errors.New("template: cannot rewrite inframan.yaml: a prompt of the owner's")
			})
		}
		ctx := context.Background()
		ch, _ := e.st.ProposeChange(ctx, e.project.ID, "Add a gallery of cakes to the home page.")
		ch, _ = e.st.AcceptChange(ctx, ch.ID)
		b, err := e.st.CreateBuild(ctx, store.Build{ProjectID: e.project.ID, Kind: store.BuildChange, ChangeID: ch.ID})
		if err != nil {
			t.Fatal(err)
		}
		e.build = b
		e.runAll(e.engine("w1"))
		if _, got := e.reload(); got.Status != store.BuildSucceeded {
			t.Fatalf("refused %v: the change %+v", refused, got)
		}
		if file := e.gh.file(bakeryRepo, "inframan.yaml"); strings.Count(file, toolsNow) != 2 {
			t.Fatalf("refused %v: the builders lack the engine:\n%s", refused, file)
		}
		want := 0
		if refused {
			want = 1
		}
		if n := e.toolCommits(); n != want {
			t.Fatalf("refused %v: %d commits of the builders' tools alone", refused, n)
		}
		msgs := e.messages(b.ID)
		if hasLine(msgs, "run: "+toolsGiven) != refused {
			t.Fatalf("refused %v: the change's feed:\n%s", refused, strings.Join(msgs, "\n"))
		}
		in := e.pf.inputs()
		if last := in[len(in)-1]; strings.Contains(last, ".rak/engine.sh") {
			t.Fatalf("refused %v: the run was told of the engine: %q", refused, last)
		}
	}
}

// Where the builders cannot be given the engine's tool, an engine app's run
// is told it cannot run the engine, rather than try and fail; the
// release that does not come is said, and what is left without it named.
func TestARunThatCannotRunTheEngineIsToldSo(t *testing.T) {
	e := newEnv(t)
	e.runAll(e.engine("w0"))
	ctx := context.Background()
	p := e.project1()
	if err := e.st.SetProjectBackend(ctx, p.ID, store.BackendEngine); err != nil {
		t.Fatal(err)
	}
	p.Backend = store.BackendEngine
	e.fromBefore()

	// Its release does not come: the agent is left without it, and it is
	// said.
	e.pf.builderRelease = "failed"
	eng := e.engine("w1")
	wait := func(ctx context.Context) error { return e.clock.Sleep(ctx, time.Minute) }
	var said []string
	say := func(line string) error { said = append(said, line); return nil }
	lacking, err := eng.builderToolsReady(ctx, p, template.StepsAgent("bakery"), wait, say)
	if err != nil || !slices.Equal(lacking, []string{template.EngineBinaryTool}) {
		t.Fatalf("lacking %v, %v", lacking, err)
	}
	if !slices.Equal(said, []string{toolsGiven, "The builders' release of rak_engine_binary did not come, so they go on without it."}) {
		t.Fatalf("said %q", said)
	}
	// Released: nothing is left without it, and nothing more is written.
	e.pf.builderRelease = ""
	puts := e.gh.puts
	if lacking, err := eng.builderToolsReady(ctx, p, template.StepsAgent("bakery"), wait, say); err != nil || lacking != nil {
		t.Fatalf("again: lacking %v, %v", lacking, err)
	}
	if e.gh.puts != puts {
		t.Fatal("a file with the tools was written again")
	}

	// A file it cannot give them in: the run's input says so.
	e.fromBefore()
	replace(t, &applyInstructions, func([]byte, string) ([]byte, bool, error) {
		return nil, false, errors.New("template: cannot rewrite inframan.yaml")
	})
	replace(t, &applyBuilderTools, func([]byte, string) ([]byte, bool, error) {
		return nil, false, errors.New("template: cannot rewrite inframan.yaml: its tools are under an anchor")
	})
	ch, _ := e.st.ProposeChange(ctx, p.ID, "Add a gallery of cakes to the home page.")
	ch, _ = e.st.AcceptChange(ctx, ch.ID)
	if e.build, err = e.st.CreateBuild(ctx, store.Build{ProjectID: p.ID, Kind: store.BuildChange, ChangeID: ch.ID}); err != nil {
		t.Fatal(err)
	}
	e.runAll(e.engine("w2"))
	in := e.pf.inputs()
	if last := in[len(in)-1]; !strings.Contains(last, noEngineBinary) || !strings.Contains(last, "Add a gallery of cakes") {
		t.Fatalf("the run was not told it cannot run the engine: %q", last)
	}
}

// What a run is told of the engine: an engine app's (or a move's) run
// whose agent lacks rak_engine_binary is told it cannot run it; another
// app's run is told so where its input names .rak/engine.sh (a fix of the
// checker's issues); every other run is told nothing.
func TestEngineNote(t *testing.T) {
	fix := "RAK's checker tried what you last built, live (against the engine in your run where it is the server's: `sh .rak/engine.sh start`)."
	lacks := []string{template.EngineBinaryTool}
	for _, c := range []struct {
		name    string
		backend store.Backend
		kind    store.BuildKind
		input   string
		lacking []string
		want    string
	}{
		{"an engine app lacking it", store.BackendEngine, store.BuildChange, "Add a gallery.", lacks, noEngineBinary},
		{"an engine app with it", store.BackendEngine, store.BuildChange, fix, nil, ""},
		{"a move lacking it", store.BackendGo, store.BuildMoveToEngine, "Move.", lacks, noEngineBinary},
		{"another app's fix", store.BackendGo, store.BuildFix, fix, nil, notAnEngineApp},
		{"another app's fix lacking it", store.BackendNone, store.BuildFix, fix, lacks, notAnEngineApp},
		{"another app's change", store.BackendNone, store.BuildChange, "Add a gallery.", lacks, ""},
	} {
		w := &work{p: store.Project{Backend: c.backend}, b: store.Build{Kind: c.kind}}
		if got := w.engineNote(c.input, c.lacking); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

func TestToolWords(t *testing.T) {
	for _, c := range []struct {
		missing map[string][]string
		want    string
	}{
		{map[string][]string{"steps-x": {"engine_binary"}, "builder-x": {"engine_binary"}}, "rak_engine_binary"},
		{map[string][]string{"steps-x": {"check_app_yaml", "engine_client", "engine_binary"}, "builder-x": {"engine_binary"}},
			"rak_check_app_yaml, rak_engine_client and rak_engine_binary"},
		{nil, "their tools"},
	} {
		if got := toolWords(c.missing); got != c.want {
			t.Errorf("%v: %q", c.missing, got)
		}
	}
}

// A project whose checker RAK wrote before its builders had
// rak_engine_binary (Apni Dukaan): readying the checker, as a check or an
// investigation does, gives the builders the engine's tool in the same
// commit, says so, and waits for its release; readying it again writes
// nothing.
func TestTheCheckerGivesTheBuildersTheEngine(t *testing.T) {
	e := newEnv(t)
	e.onPlan(plans.Showcase, 500*plans.MilliPerCredit)
	e.runAll(e.engine("w0"))
	if !strings.Contains(e.gh.file(bakeryRepo, "inframan.yaml"), template.CheckerAgent("bakery")+":") {
		t.Fatal("the project was given no checker")
	}
	e.fromBefore()
	ctx := context.Background()
	eng := e.engine("w1")
	wait := func(ctx context.Context) error { return e.clock.Sleep(ctx, time.Minute) }
	var said []string
	say := func(line string) error { said = append(said, line); return nil }
	releases := len(e.gh.instructionSHAs(bakeryRepo))
	service, why, err := eng.checkerReady(ctx, e.project1(), wait, say)
	if err != nil || service == "" || why != "" {
		t.Fatalf("the checker: %q %q %v", service, why, err)
	}
	if file := e.gh.file(bakeryRepo, "inframan.yaml"); strings.Count(file, toolsNow) != 2 {
		t.Fatalf("the builders lack the engine:\n%s", file)
	}
	if !slices.Equal(said, []string{toolsGiven}) || len(e.gh.instructionSHAs(bakeryRepo)) != releases+1 {
		t.Fatalf("said %q, %d releases", said, len(e.gh.instructionSHAs(bakeryRepo))-releases)
	}
	puts := e.gh.puts
	if _, _, err := eng.checkerReady(ctx, e.project1(), wait, say); err != nil || e.gh.puts != puts || len(said) != 1 {
		t.Fatalf("again: %v, %d writes, said %q", err, e.gh.puts-puts, said)
	}
}
