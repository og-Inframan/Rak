package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"

	sdk "github.com/inframan-tech/inframan-go"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
)

// A first build that stopped part-way, tried again by its owner (the web's
// POST /api/projects/{id}/build/resume): the build the store queues is
// claimed as any step's, and builds the steps left from the one not live.

// failedRun is a builder's run that fails.
var failedRun = runScript{status: inframan.RunFailed, err: "connect to the cluster: i/o timeout", polls: 1}

// stopAtStep2 runs the project's first build until step 2 fails for good,
// step 1 live: its builder's runs fail, or, where the steps are one run,
// Inframan will not start it.
func stopAtStep2(t *testing.T, e *env) {
	t.Helper()
	e.pf.scripts = []runScript{success, failedRun, failedRun, failedRun, failedRun}
	eng := e.engine("w1")
	for i := 0; e.stepsInOneRun; i++ {
		if bs := e.builds(); bs[len(bs)-1].Kind == store.BuildSteps {
			e.pf.mu.Lock()
			e.pf.runAgentErr = []error{&sdk.Error{Status: 422, Message: "connect to the cluster: i/o timeout"}}
			e.pf.mu.Unlock()
			break
		}
		if ok, err := eng.RunOnce(context.Background()); err != nil || !ok || i > 20 {
			t.Fatalf("step 1 did not end: %v (%s)", err, e.kinds())
		}
	}
	e.runAll(eng)
	bs := e.builds()
	if last := bs[len(bs)-1]; last.Status != store.BuildFailed || last.Step != 2 {
		t.Fatalf("the builds ran as %s", e.kinds())
	}
	e.pf.mu.Lock()
	e.pf.scripts, e.pf.runAgentErr = nil, nil
	e.pf.mu.Unlock()
}

// Each step its own run (the switch off): step 2 is a step build again, and
// step 3 follows it as the steps did, the app live with all three.
func TestAStoppedFirstBuildTriedAgainBuildsTheStepsLeft(t *testing.T) {
	e := stepsEnv(t, bakerySteps, false, true)
	ctx := context.Background()
	stopAtStep2(t, e)
	before := len(e.builds())

	b, err := e.st.ResumeFirstBuild(ctx, e.project.ID)
	if err != nil || b.Kind != store.BuildStep || b.Step != 2 || b.SpecID != e.spec.ID {
		t.Fatalf("tried again: %+v %v", b, err)
	}
	if _, err := e.st.ResumeFirstBuild(ctx, e.project.ID); !errors.Is(err, store.ErrBuildActive) {
		t.Fatalf("pressed twice: %v", err)
	}
	e.runAll(e.engine("w1"))
	bs := e.builds()[before-1:]
	var got []string
	for _, x := range bs {
		got = append(got, string(x.Kind)+":"+string(x.Status))
	}
	if len(bs) != 3 || bs[1].ID != b.ID || bs[1].Status != store.BuildSucceeded || bs[2].Step != 3 || bs[2].Status != store.BuildSucceeded {
		t.Fatalf("after the try: %s", e.kinds())
	}
	if !strings.HasPrefix(e.pf.inputs()[len(e.pf.inputs())-2], "Build step 2 of 3: Order a cake.") {
		t.Fatalf("the step's input: %q", e.pf.inputs())
	}
	if p := e.project1(); p.Status != store.ProjectLive {
		t.Fatalf("project %+v (%s)", p, strings.Join(got, " "))
	}
	if _, err := e.st.ResumeFirstBuild(ctx, e.project.ID); !errors.Is(err, store.ErrNothingToResume) {
		t.Fatalf("every step live: %v", err)
	}
}

// The steps after the first in one run: the steps build is tried again from
// step 2, one run building steps 2 and 3.
func TestAStoppedStepsRunTriedAgainIsOneRunFromTheStep(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	ctx := context.Background()
	stopAtStep2(t, e)
	runs := len(e.stepsRuns())

	b, err := e.st.ResumeFirstBuild(ctx, e.project.ID)
	if err != nil || b.Kind != store.BuildSteps || b.FirstStep != 2 || b.Task != store.TaskStep {
		t.Fatalf("tried again: %+v %v", b, err)
	}
	e.runAll(e.engine("w1"))
	if got := e.build1(b.ID); got.Status != store.BuildSucceeded || got.LiveThrough != 3 {
		t.Fatalf("the steps build %+v (%s)", got, e.kinds())
	}
	if srs := e.stepsRuns(); len(srs) != runs+1 || taskWords(srs[len(srs)-1]) != "step:2 step:3" {
		t.Fatalf("the runs %d", len(srs))
	}
	if p := e.project1(); p.Status != store.ProjectLive {
		t.Fatalf("project %+v", p)
	}
}
