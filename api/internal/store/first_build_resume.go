package store

import (
	"context"
	"errors"
	"fmt"
)

// ---- Trying a first build again from the step it stopped at ----

// ErrNothingToResume is a project whose spec's build has nothing to try
// again: its newest step build did not stop with steps of the spec left, or
// none of its steps is live yet. It is ErrConflict.
var ErrNothingToResume = fmt.Errorf("%w: the build has no step to try again", ErrConflict)

// ErrBuildActive is a project with a build queued or running: it is the
// project's work now, and nothing is tried again beside it. It is
// ErrConflict.
var ErrBuildActive = fmt.Errorf("%w: a build of the project is queued or running", ErrConflict)

// specStepOf is the spec's step a build builds, as the orchestrator reads it:
// its Step, 1 for a first build recorded before steps, and 0 for a build of
// no step.
func specStepOf(b Build) int {
	if b.Step > 0 {
		return b.Step
	}
	if b.Kind == BuildInitial {
		return 1
	}
	return 0
}

// LastSpecBuild is the newest build of builds bs (a project's, in any order)
// that built a step of a spec: no change's, none cancelled, none of no step.
// ok is false where there is none.
func LastSpecBuild(bs []Build) (Build, bool) {
	var last Build
	ok := false
	for _, b := range bs {
		if b.SpecID == "" || b.ChangeID != "" || specStepOf(b) == 0 || b.Status == BuildCancelled {
			continue
		}
		if !ok || b.CreatedAt.After(last.CreatedAt) || (b.CreatedAt.Equal(last.CreatedAt) && b.ID > last.ID) {
			last, ok = b, true
		}
	}
	return last, ok
}

// FirstBuildResume is the build that tries the build of spec sp again from
// the first of its steps not live, of builds bs (the project's, in any
// order), where it stopped part-way: its newest step build (LastSpecBuild,
// of sp) failed, or succeeded with no build of the project made after it
// and nothing queued after it, at least one of sp's steps is live, and
// steps of sp are left to build (Spec.BuiltSteps). A steps build that
// failed at a change, not a step, stops no step, and reads as succeeded, as
// the orchestrator reads it. Nothing is tried again while a build of the
// project is queued or running.
//
// The build is the kind the stopped one was: a steps build from the step
// (Step and FirstStep the step, its task the step), and a step build of it
// otherwise. A first build that stopped at step 1 after step 1 was released
// (its check, or the fix of it, failed) is tried again as a fix of step 1,
// carrying what stopped it. ok is false where there is nothing to try again;
// a first build that failed at step 1 before releasing it is not tried
// again here.
func FirstBuildResume(bs []Build, sp Spec) (Build, bool) {
	for _, b := range bs {
		if b.Status == BuildQueued || b.Status == BuildRunning {
			return Build{}, false
		}
	}
	last, ok := LastSpecBuild(bs)
	if !ok || sp.ID == "" || last.SpecID != sp.ID {
		return Build{}, false
	}
	stopped := last.Status == BuildFailed && (last.Kind != BuildSteps || last.TaskChangeID == "")
	if !stopped {
		if last.Status != BuildSucceeded && last.Status != BuildFailed {
			return Build{}, false
		}
		// It ended well: the orchestrator queues the next step with its end,
		// so a build of the project made after it is that work's, or the work
		// it waited for.
		for _, b := range bs {
			if b.ID != last.ID && !b.CreatedAt.Before(last.CreatedAt) {
				return Build{}, false
			}
		}
	}
	n := min(LiveSteps(bs, sp.ID), sp.StepCount())
	if n < 1 && stopped && specStepOf(last) == 1 && released(bs, sp.ID) {
		// Step 1 went out (a release of it is live) and its build stopped
		// after, at its check or the fix of it: step 1 is tried again as
		// a fix of what stopped it, which the builder may find needs no
		// change, and RAK checks again.
		return Build{ProjectID: last.ProjectID, Kind: BuildFix, SpecID: sp.ID, Step: 1, TaskError: last.TaskError,
			Attempt: 1, Status: BuildQueued, Stage: StageRepo}, true
	}
	if n < 1 || n >= sp.BuiltSteps() {
		return Build{}, false
	}
	if last.Kind == BuildSteps {
		return Build{ProjectID: last.ProjectID, Kind: BuildSteps, SpecID: sp.ID, Step: n + 1, FirstStep: n + 1,
			Task: TaskStep, TaskSeq: 1, Attempt: 1, Status: BuildQueued, Stage: StageRepo}, true
	}
	return Build{ProjectID: last.ProjectID, Kind: BuildStep, SpecID: sp.ID, Step: n + 1,
		Attempt: 1, Status: BuildQueued, Stage: StageRepo}, true
}

// released says a build of spec specID, of builds bs, put a release out.
func released(bs []Build, specID string) bool {
	for _, b := range bs {
		if b.SpecID == specID && b.ChangeID == "" && b.Revision > 0 {
			return true
		}
	}
	return false
}

// ResumeFirstBuild tries the build of a project's spec again from the step
// it stopped at (FirstBuildResume), in one transaction with the project's
// row taken: the step's build queued, and the project changing (building,
// where it has no address yet), its error cleared. ErrBuildActive while a
// build of the project is queued or running; ErrNothingToResume where there
// is nothing to try again; ErrNotFound for no such project.
func (p *Postgres) ResumeFirstBuild(ctx context.Context, projectID string) (Build, error) {
	if !isID(projectID) {
		return Build{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Build{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return Build{}, err
	}
	rows, err := tx.Query(ctx, "SELECT "+buildCols+" FROM builds WHERE project_id = $1", projectID)
	if err != nil {
		return Build{}, err
	}
	bs := []Build{}
	for rows.Next() {
		b, err := scanBuild(rows)
		if err != nil {
			rows.Close()
			return Build{}, err
		}
		bs = append(bs, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Build{}, err
	}
	for _, b := range bs {
		if b.Status == BuildQueued || b.Status == BuildRunning {
			return Build{}, ErrBuildActive
		}
	}
	last, ok := LastSpecBuild(bs)
	if !ok {
		return Build{}, ErrNothingToResume
	}
	sp, err := scanSpec(tx.QueryRow(ctx, "SELECT "+specCols+" FROM specs WHERE id = $1", last.SpecID))
	if errors.Is(err, ErrNotFound) {
		return Build{}, ErrNothingToResume
	}
	if err != nil {
		return Build{}, err
	}
	want, ok := FirstBuildResume(bs, sp)
	if !ok {
		return Build{}, ErrNothingToResume
	}
	// The step tried again gets its fix rounds afresh, as a change's does.
	if err := setAsideChecks(ctx, tx, projectID, "resumed", roundStatuses, CheckSubjectOfStep(sp.ID, specStepOf(want))); err != nil {
		return Build{}, err
	}
	b, err := insertBuild(ctx, tx, want)
	if err != nil {
		return Build{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET
		status = CASE WHEN live_url <> '' THEN 'changing' ELSE 'building' END,
		error = '', updated_at = clock_timestamp() WHERE id = $1`, projectID); err != nil {
		return Build{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Build{}, mapErr(err)
	}
	return b, nil
}
