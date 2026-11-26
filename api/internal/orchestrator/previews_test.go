package orchestrator

import (
	"context"
	"sync"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// The Pro previews (internal/previews) are begun as a project's first
// version goes live: Config.FirstLive is told once step 1 is live and its
// end written, with the spec it was built from, and never for a later step
// or a change.

type firstLives struct {
	mu    sync.Mutex
	calls [][2]string
	// live is whether the project read as live, with its build's end
	// written, as each call came.
	live []bool
}

func (f *firstLives) hook(e *env) func(projectID, specID string) {
	return func(projectID, specID string) {
		p, _ := e.st.Project(context.Background(), projectID)
		ended := false
		for _, b := range e.builds() {
			ended = ended || (b.Step <= 1 && b.Status == store.BuildSucceeded)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, [2]string{projectID, specID})
		f.live = append(f.live, p.LiveURL != "" && ended)
	}
}

func TestTheFirstVersionGoingLiveIsToldOnce(t *testing.T) {
	e := newBareEnv(t)
	var told firstLives
	e.firstLive = told.hook(e)
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	e.runAll(e.engine("w1"))
	if bs := e.builds(); len(bs) != 3 {
		t.Fatalf("%d builds", len(bs))
	}
	if len(told.calls) != 1 || told.calls[0] != [2]string{e.project.ID, e.spec.ID} || !told.live[0] {
		t.Fatalf("told %v (live %v)", told.calls, told.live)
	}
}

func TestAFixOfStepOneGoingLiveIsTheFirstVersion(t *testing.T) {
	e := newEnv(t)
	var told firstLives
	e.firstLive = told.hook(e)
	e.pf.releases = []string{"failed", "succeeded"}
	e.runAll(e.engine("w1"))
	if bs := e.builds(); len(bs) != 2 || bs[1].Kind != store.BuildFix || bs[1].Status != store.BuildSucceeded {
		t.Fatalf("builds %+v", bs)
	}
	if len(told.calls) != 1 || told.calls[0][0] != e.project.ID {
		t.Fatalf("told %v", told.calls)
	}
}

func TestAChangeGoingLiveIsNotTheFirstVersion(t *testing.T) {
	e := newEnv(t)
	e.liveProject("Add a gallery of cakes to the home page.")
	var told firstLives
	e.firstLive = told.hook(e)
	e.runAll(e.engine("w1"))
	if _, b := e.reload(); b.Kind != store.BuildChange || b.Status != store.BuildSucceeded {
		t.Fatalf("the change's build %+v", b)
	}
	if len(told.calls) != 0 {
		t.Fatalf("a change told %v", told.calls)
	}
}
