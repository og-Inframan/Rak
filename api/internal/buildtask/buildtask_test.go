package buildtask

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

var spec = store.Spec{ID: "s1", Steps: []store.Step{
	{Title: "Browse cakes", Description: "The home page."},
	{Title: "Order a cake.", Description: "A form"},
	{Title: "See the orders", Description: ""},
}}

type reader struct{ change store.ChangeRequest }

func (r reader) Spec(_ context.Context, id string) (store.Spec, error) {
	if id != spec.ID {
		return store.Spec{}, store.ErrNotFound
	}
	return spec, nil
}

func (r reader) Change(_ context.Context, id string) (store.ChangeRequest, error) {
	if id != r.change.ID {
		return store.ChangeRequest{}, store.ErrNotFound
	}
	return r.change, nil
}

// A step is said as the run's task: what it builds, that the steps before it
// are live, and the pull request's title.
func TestAStepsWords(t *testing.T) {
	a := Step(spec, 2)
	if a.Task != KindStep || a.Step != 2 || a.Of != 3 || a.Title != "Order a cake." ||
		a.WhatToDo != `Build step 2 of 3: Order a cake. A form. Step 1 is live: extend what is there. Build nothing of the later steps, and nothing that gets in their way. `+
			StepStart(spec, 2)+` Open its pull request titled "Step 2: …", then call rak_next_task with it. `+NoneLine {
		t.Fatalf("step 2: %+v", a)
	}
	if last := Step(spec, 3); !strings.Contains(last.WhatToDo, "Steps 1 to 2 are live") || !strings.Contains(last.WhatToDo, "It is the last step") ||
		strings.Contains(last.WhatToDo, "later steps") {
		t.Fatalf("the last step: %q", last.WhatToDo)
	}
	if out := Step(spec, 9); out.WhatToDo != "Build the app SPEC.md describes." {
		t.Fatalf("a step the spec lacks: %+v", out)
	}
}

// A step that needs the server is told the form the app has it in: an
// engine app's, its app.yaml and the client made from it; any other's, the
// Go backend's. A step of the frontend alone is told the same either way.
func TestAStepIsToldItsServersForm(t *testing.T) {
	sp := store.Spec{ID: "s1", Steps: []store.Step{
		{Title: "Browse cakes"},
		{Title: "Order a cake", Description: "A form, saved.", Backend: true},
	}}
	goStep := Step(sp, 2)
	if !strings.Contains(goStep.WhatToDo, ServerLine) {
		t.Fatalf("a step on the server: %q", goStep.WhatToDo)
	}
	for _, b := range []store.Backend{store.BackendNone, store.BackendGo} {
		if got := goStep.ForBackend(b); got.WhatToDo != goStep.WhatToDo {
			t.Fatalf("%q's step: %q", b, got.WhatToDo)
		}
	}
	engine := goStep.ForBackend(store.BackendEngine)
	if strings.Contains(engine.WhatToDo, ServerLine) || !strings.Contains(engine.WhatToDo, EngineServerLine) ||
		strings.Replace(engine.WhatToDo, EngineServerLine, ServerLine, 1) != goStep.WhatToDo {
		t.Fatalf("an engine app's step: %q", engine.WhatToDo)
	}
	for _, want := range []string{"backend/app.yaml is its whole backend", "rak_check_app_yaml", "rak_engine_client",
		"frontend/src/rak/engine.ts", "calling the server only through that client",
		"Its admin is the engine's, at /admin and every path under it: route no page there", "goes under /owner/"} {
		if !strings.Contains(EngineServerLine, want) {
			t.Errorf("the engine's line does not say %q", want)
		}
	}
	if pages := Step(sp, 1); pages.ForBackend(store.BackendEngine).WhatToDo != pages.WhatToDo {
		t.Fatal("a step of the frontend alone is told otherwise on the engine")
	}
	if ServerLineFor(store.BackendEngine) != EngineServerLine || ServerLineFor(store.BackendGo) != ServerLine ||
		ServerLineFor(store.BackendNone) != ServerLine {
		t.Fatal("the server lines by backend")
	}
	if strings.Contains(engine.WhatToDo, EngineAdminLine) {
		t.Fatal("a step is told to move the app's pages at /admin: a change moves them")
	}
}

// A change of an engine app is told to move the app's own pages at /admin,
// which the code map names, under /owner/: before what RAK's investigator
// found, and once. Any other app's change is told nothing of it.
func TestAnEngineAppsChangeMovesItsPagesAtAdmin(t *testing.T) {
	c := store.ChangeRequest{ID: "c1", Description: "Show prices in rupees."}
	plain := Change(c)
	for _, b := range []store.Backend{store.BackendNone, store.BackendGo} {
		if got := plain.ForBackend(b); got.WhatToDo != plain.WhatToDo {
			t.Fatalf("%q's change: %q", b, got.WhatToDo)
		}
	}
	engine := plain.ForBackend(store.BackendEngine)
	if engine.WhatToDo != plain.WhatToDo+" "+EngineAdminLine || engine.ForBackend(store.BackendEngine).WhatToDo != engine.WhatToDo {
		t.Fatalf("an engine app's change: %q", engine.WhatToDo)
	}
	for _, want := range []string{"`sh .rak/map.sh` names pages or links of the app's own at /admin", "move them under /owner/ in this change",
		"the engine answers /admin and every path under it, so they never show"} {
		if !strings.Contains(EngineAdminLine, want) {
			t.Errorf("the admin line does not say %q", want)
		}
	}
	reported := Answer{Task: KindChange, WhatToDo: "Fix the partners.\n\nRAK's investigator reproduced the reported bug."}
	if got := reported.ForBackend(store.BackendEngine).WhatToDo; got != "Fix the partners. "+EngineAdminLine+"\n\nRAK's investigator reproduced the reported bug." {
		t.Fatalf("with its investigation: %q", got)
	}
	if got := WithEngineAdminLine("Change it.\n\nStart from the code map."); got != "Change it. "+EngineAdminLine+"\n\nStart from the code map." {
		t.Fatalf("a change build's input: %q", got)
	}
}

// A fix quotes its failure, cut at MaxError, and names the step it mends;
// a change's names none.
func TestAFixsWords(t *testing.T) {
	long := strings.Repeat("e", MaxError+50)
	a := Fix(&spec, 2, "", long)
	if a.Task != KindFix || a.Step != 2 || len([]rune(a.Error)) != MaxError+1 || !strings.HasSuffix(a.Error, "…") ||
		!strings.Contains(a.WhatToDo, `"Fix step 2: …"`) {
		t.Fatalf("a fix of step 2: %+v", a)
	}
	if !strings.HasPrefix(a.Input(), a.WhatToDo+"\n\n") {
		t.Fatalf("a fix's input quotes the failure after the task: %q", a.Input()[:80])
	}
	if !strings.Contains(a.WhatToDo, FixStart) || !strings.Contains(FixStart, "sh .rak/map.sh") {
		t.Fatalf("a fix does not start from the code map: %q", a.WhatToDo)
	}
	c := Fix(nil, 0, "Show prices.", "boom")
	if c.Step != 0 || c.Change != "Show prices." || !strings.Contains(c.WhatToDo, `"Fix: …"`) {
		t.Fatalf("a fix of a change: %+v", c)
	}
}

// A wait is to call again at once, or after the seconds it gives, said as
// the command that waits them: a call made at once to a server that is
// restarting finds none.
func TestAWaitsWords(t *testing.T) {
	if a := Wait("RAK is still merging pull request #12", 0); a.Task != KindWait || a.Seconds != 0 ||
		a.WhatToDo != "RAK is still merging pull request #12. Call rak_next_task again, with {}." {
		t.Fatalf("a wait: %+v", a)
	}
	if a := Wait("RAK's server is restarting", 30); a.Seconds != 30 ||
		a.WhatToDo != "RAK's server is restarting. Wait 30 seconds (`sleep 30`), then call rak_next_task again, with {}." {
		t.Fatalf("a wait of 30 seconds: %+v", a)
	}
}

// Next: a steps build's task until its run has published it (RAK's word of
// its pull request, the builder's, or the caller's), then not ready until
// RAK moves the task on; done once it has none, or has ended. Any other
// build's task is its one task, then done once published.
func TestNext(t *testing.T) {
	ctx := context.Background()
	st := reader{change: store.ChangeRequest{ID: "c1", Description: "Show prices in rupees."}}
	steps := store.Build{Kind: store.BuildSteps, SpecID: "s1", Step: 2, FirstStep: 2, Task: store.TaskStep, TaskSeq: 1, Status: store.BuildRunning}
	for _, c := range []struct {
		name      string
		b         store.Build
		published int
		ready     bool
		task      Kind
	}{
		{"its first task", steps, 0, true, KindStep},
		{"published by the caller", steps, 12, false, ""},
		{"its pull request found", with(steps, func(b *store.Build) { b.PRNumber = 12 }), 0, false, ""},
		{"published before, for this task", with(steps, func(b *store.Build) { b.PublishedPR, b.PublishedSeq = 12, 1 }), 0, false, ""},
		{"published before, for another task", with(steps, func(b *store.Build) { b.PublishedPR, b.PublishedSeq, b.TaskSeq, b.LastPR = 12, 1, 2, 12 }), 0, true, KindStep},
		{"an earlier task's pull request", with(steps, func(b *store.Build) { b.LastPR = 12 }), 12, true, KindStep},
		{"a change", with(steps, func(b *store.Build) { b.Task, b.TaskChangeID = store.TaskChange, "c1" }), 0, true, KindChange},
		{"a fix", with(steps, func(b *store.Build) { b.Task, b.TaskError = store.TaskFix, "boom" }), 0, true, KindFix},
		{"nothing left", with(steps, func(b *store.Build) { b.Task = "" }), 0, true, KindDone},
		{"ended", with(steps, func(b *store.Build) { b.Status = store.BuildFailed }), 0, true, KindDone},
		{"a step's own run", store.Build{Kind: store.BuildStep, SpecID: "s1", Step: 3, Status: store.BuildRunning}, 0, true, KindStep},
		{"a step's own run, published", store.Build{Kind: store.BuildStep, SpecID: "s1", Step: 3, Status: store.BuildRunning}, 4, true, KindDone},
		{"no change needed, for this task", with(steps, func(b *store.Build) { b.PublishedNone, b.PublishedSeq = "live already", 1 }), 0, false, ""},
		{"no change needed, for another task", with(steps, func(b *store.Build) { b.PublishedNone, b.PublishedSeq, b.TaskSeq = "live already", 1, 2 }), 0, true, KindStep},
		{"a change build", store.Build{Kind: store.BuildChange, ChangeID: "c1", Status: store.BuildRunning, Attempt: 1}, 0, true, KindChange},
		{"a change build, published before", store.Build{Kind: store.BuildChange, ChangeID: "c1", Status: store.BuildRunning, Attempt: 1,
			PublishedPR: 5, PublishedSeq: 1}, 0, true, KindDone},
		{"a change build, no change needed", store.Build{Kind: store.BuildChange, ChangeID: "c1", Status: store.BuildRunning, Attempt: 1,
			PublishedNone: "Step 3 is live already.", PublishedSeq: 1}, 0, true, KindDone},
		{"a change build's next attempt", store.Build{Kind: store.BuildChange, ChangeID: "c1", Status: store.BuildRunning, Attempt: 2,
			PublishedNone: "Step 3 is live already.", PublishedSeq: 1}, 0, true, KindChange},
		{"a fix of a change", store.Build{Kind: store.BuildFix, ChangeID: "c1", TaskError: "boom", Status: store.BuildRunning}, 0, true, KindFix},
		{"step 1's", store.Build{Kind: store.BuildInitial, SpecID: "s1", Status: store.BuildRunning}, 0, true, KindStep},
	} {
		a, ready, err := Next(ctx, st, c.b, c.published)
		if err != nil || ready != c.ready || (ready && a.Task != c.task) {
			t.Errorf("%s: %+v, ready %v, %v", c.name, a, ready, err)
		}
	}
	if a, _, _ := Next(ctx, st, with(steps, func(b *store.Build) { b.Task, b.TaskChangeID = store.TaskChange, "c1" }), 0); a.Change != "Show prices in rupees." {
		t.Errorf("the change task: %+v", a)
	}
	if a, _, _ := Next(ctx, st, store.Build{Kind: store.BuildInitial, SpecID: "s1", Status: store.BuildRunning}, 0); a.Step != 1 {
		t.Errorf("step 1's task: %+v", a)
	}
}

func with(b store.Build, change func(*store.Build)) store.Build {
	change(&b)
	return b
}
