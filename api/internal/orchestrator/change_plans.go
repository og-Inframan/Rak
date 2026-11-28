package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
)

// Change plans (docs/plans/change-plans.md): a change is a plan of steps,
// each a build of kind change of its step (Build.ChangeStep), through the
// same stages as a step of the spec. When a step's build is done (released,
// and the app answering), the next step's build is queued with its end
// (planNext), as the spec's next step is; after the last, the change is
// done, and the work after it goes on (nextBuild). A step whose release
// fails is fixed as any build's (queueFix; the fix keeps the step); one that
// fails for good marks the plan failed (planFailed), the steps after it
// waiting for a resume or an amendment. A step that cannot start for credits
// waits for them (waitForCredits) and goes on once they come.

// changeOf is the change the build makes, a step of: a change build's, or
// its fix's, read now; nil for a build of no change.
func (w *work) changeOf(ctx context.Context) (*store.ChangeRequest, error) {
	if w.b.ChangeID == "" || (w.b.Kind != store.BuildChange && w.b.Kind != store.BuildFix) {
		return nil, nil
	}
	c, err := w.e.store.Change(ctx, w.b.ChangeID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fail("The change request this build is of is gone.")
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// planned says the change is a plan of steps to tell apart: more than one,
// or one with a title. A change of one step with no title is told as every
// change was before plans.
func planned(c *store.ChangeRequest) bool {
	return c != nil && !c.Unplanned()
}

// many says the change is a plan of several steps.
func many(c *store.ChangeRequest) bool {
	return c != nil && c.StepCount() > 1
}

// planNext is what follows a build of a change's step that went live: the
// plan's next step, queued with its end; nil after the plan's last step (or
// for a build of no change), the change marked done first, so the work after
// it (nextBuild: another plan accepted meanwhile, or the spec's next step)
// is free to start.
func (w *work) planNext(ctx context.Context) (*store.Build, error) {
	c, err := w.changeOf(ctx)
	if err != nil || c == nil {
		return nil, err
	}
	k := store.StepOfChange(w.b)
	if c.Status == store.ChangeAccepted && k < c.StepCount() {
		return &store.Build{ProjectID: w.b.ProjectID, Kind: store.BuildChange, ChangeID: c.ID, ChangeStep: k + 1,
			Attempt: 1, Status: store.BuildQueued, Stage: store.StageRepo}, nil
	}
	if err := w.e.store.MarkChangeDone(ctx, c.ID); err != nil && !errors.Is(err, store.ErrConflict) {
		return nil, err
	}
	return nil, nil
}

// planFailed marks the plan of a step whose build failed for good failed:
// a change build's, its fix's, or a steps build's change task's. The steps
// after it wait for a resume, or an amendment of the steps left.
func (w *work) planFailed(ctx context.Context) error {
	id := ""
	switch {
	case w.b.ChangeID != "" && (w.b.Kind == store.BuildChange || w.b.Kind == store.BuildFix):
		id = w.b.ChangeID
	case w.b.Kind == store.BuildSteps && w.b.TaskChangeID != "" && (w.b.Task == store.TaskChange || w.b.Task == store.TaskFix):
		id = w.b.TaskChangeID
	}
	if id == "" {
		return nil
	}
	err := w.e.store.MarkChangeFailed(ctx, id)
	if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
		// Done, or gone: there is no plan to stop.
		w.e.cfg.Log.Warn("orchestrator: the change of a build that failed is not accepted", "build", w.b.ID, "change", id, "err", err)
		return nil
	}
	return err
}

// stepTitleOf is a plan's step's title as a sentence names it.
func stepTitleOf(c store.ChangeRequest, k int) string {
	if k < 1 || k > len(c.Steps) {
		return ""
	}
	return strings.TrimRight(strings.Join(strings.Fields(c.Steps[k-1].Title), " "), ".")
}

// planStepName is step k of plan c in words: "Seller portal: step 2 of 4,
// Add the products page"; "" for a change of one step.
func planStepName(c store.ChangeRequest, k int) string {
	if c.StepCount() < 2 {
		return ""
	}
	name := fmt.Sprintf("%s: step %d of %d", upperFirst(buildtask.ChangeTitle(c)), k, c.StepCount())
	if t := stepTitleOf(c, k); t != "" {
		name += ", " + t
	}
	return name
}
