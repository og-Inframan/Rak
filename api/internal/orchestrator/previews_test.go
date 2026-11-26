package orchestrator

import (
	"context"
	"errors"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// The Pro previews (internal/previews) are made only when a Free project's
// customer asks for one in "What Go Pro builds next": a first version going
// live, by its build or by a fix of it, makes none.

func TestTheFirstVersionGoingLiveMakesNoProPreview(t *testing.T) {
	ctx := context.Background()
	e := newBareEnv(t)
	e.proposeWithSteps(bakerySteps)
	e.build = e.buildWithDesign()
	e.runAll(e.engine("w1"))
	if p, _ := e.reload(); p.LiveURL == "" {
		t.Fatal("the project is not live")
	}
	if _, err := e.st.ProPreviewOf(ctx, e.project.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("going live made a preview: %v", err)
	}
	if n, err := e.st.ProPreviewCount(ctx); err != nil || n != 0 {
		t.Fatalf("%d previews, %v", n, err)
	}
}

func TestAFixOfStepOneGoingLiveMakesNoProPreview(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.pf.releases = []string{"failed", "succeeded"}
	e.runAll(e.engine("w1"))
	if bs := e.builds(); len(bs) != 2 || bs[1].Kind != store.BuildFix || bs[1].Status != store.BuildSucceeded {
		t.Fatalf("builds %+v", bs)
	}
	if n, err := e.st.ProPreviewCount(ctx); err != nil || n != 0 {
		t.Fatalf("%d previews, %v", n, err)
	}
}
