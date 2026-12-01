package buildtask

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

var portal = store.ChangeRequest{ID: "c2", Title: "Seller portal", Description: "Sellers run their own shop.",
	Steps: []store.ChangeStep{
		{Title: "Sellers sign in", Description: "A sign-in page for sellers (/sell)."},
		{Title: "List your products", Description: "Sellers add products (/sell/products)."},
		{Title: "Orders", Description: "The seller's orders (/sell/orders)."},
	}}

// Every step of a change is told to reuse what the app has, in its own run
// or in a change's steps run; a change's steps run's step says its later
// steps are the run's next tasks, and that its pull request goes to
// rak_next_task.
func TestAChangesStepsWords(t *testing.T) {
	own := ChangeStep(portal, 2).WhatToDo
	run := ChangeRunStep(portal, 2).WhatToDo
	for _, w := range []string{own, run} {
		for _, want := range []string{`Make step 2 of 3 of a change the owner asked for, "Seller portal": List your products.`,
			"Sellers add products (/sell/products).", ReuseLine, ChangeStart, NoneLine} {
			if !strings.Contains(w, want) {
				t.Errorf("no %q in %q", want, w)
			}
		}
		if strings.Contains(w, "The seller's orders") {
			t.Errorf("a later step's description in %q", w)
		}
	}
	if !strings.Contains(own, "the later steps are for later runs, so build nothing of them, and nothing that gets in their way.") ||
		!strings.HasSuffix(strings.TrimSuffix(own, " "+NoneLine), `Open its pull request titled "Change step 2: …".`) {
		t.Errorf("a step's own run: %q", own)
	}
	if !strings.Contains(run, "the later steps are this run's next tasks, once this one is live, so build nothing of them now, and nothing "+
		"that gets in their way.") || !strings.Contains(run, `Open its pull request titled "Change step 2: …", then call rak_next_task with it.`) {
		t.Errorf("a change's steps run's step: %q", run)
	}
	last := ChangeRunStep(portal, 3)
	if last.Step != 3 || last.Of != 3 || last.Title != "Orders" ||
		!strings.Contains(last.WhatToDo, "Build only this step, the last: the steps before it are built and live, so extend what is there.") {
		t.Errorf("the last step: %+v", last)
	}
	if one := ChangeStep(store.ChangeRequest{Title: "Logo", Steps: []store.ChangeStep{{Title: "A bigger logo"}}}, 1).WhatToDo; !strings.Contains(one, ReuseLine) {
		t.Errorf("a plan of one step: %q", one)
	}
}

// A fix of a change's step's release, in a change's steps run, names the
// step.
func TestAChangesStepsFixWords(t *testing.T) {
	a := ChangeStepFix(portal, 2, "npm ERR! build failed")
	if a.Task != KindFix || a.Error != "npm ERR! build failed" || a.Change != portal.Description ||
		!strings.HasPrefix(a.WhatToDo, `The release of step 2 of 3 of the change "Seller portal", List your products, failed: find what made it fail`) ||
		!strings.Contains(a.WhatToDo, `Open its pull request titled "Fix: …", then call rak_next_task with it.`) {
		t.Errorf("the fix: %+v", a)
	}
}

// rak_next_task answers a change's steps run the plan's step it is at, a
// fix of its release, then done.
func TestNextOfAChangesStepsRun(t *testing.T) {
	ctx := context.Background()
	st := reader{change: portal}
	run := store.Build{Kind: store.BuildSteps, ChangeID: "c2", ChangeStep: 2, Task: store.TaskChange, TaskChangeID: "c2", TaskSeq: 1,
		Status: store.BuildRunning}
	a, ready, err := Next(ctx, st, run, 0)
	if err != nil || !ready || a.Task != KindChange || a.Step != 2 || a.Of != 3 || a.WhatToDo != ChangeRunStep(portal, 2).WithID(TaskID(run)).WhatToDo || a.ID != "t1" {
		t.Fatalf("the step: %+v, %v, %v", a, ready, err)
	}
	if _, ready, _ := Next(ctx, st, run, 7); ready {
		t.Fatal("ready with its pull request just published")
	}
	fix := with(run, func(b *store.Build) { b.Task, b.TaskError, b.TaskSeq = store.TaskFix, "boom", 2 })
	if a, _, _ := Next(ctx, st, fix, 0); a.Task != KindFix || !strings.HasPrefix(a.WhatToDo, "The release of step 2 of 3 of the change") {
		t.Fatalf("the fix: %+v", a)
	}
	next := with(run, func(b *store.Build) { b.ChangeStep, b.TaskSeq, b.LastPR = 3, 2, 7 })
	if a, _, _ := Next(ctx, st, next, 0); a.Task != KindChange || a.Step != 3 {
		t.Fatalf("the next step: %+v", a)
	}
	done := with(run, func(b *store.Build) { b.ChangeStep, b.Task, b.TaskChangeID, b.TaskSeq = 3, "", "", 3 })
	if a, _, _ := Next(ctx, st, done, 0); a.Task != KindDone || !strings.HasPrefix(a.WhatToDo, "Nothing is left for this run to build.") {
		t.Fatalf("done: %+v", a)
	}
}
