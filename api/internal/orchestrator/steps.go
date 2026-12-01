package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
)

// stepOf is the spec's step a build builds: its Step, and 1 for a first
// build recorded before steps.
func stepOf(b store.Build) int {
	if b.Step > 0 {
		return b.Step
	}
	if b.Kind == store.BuildInitial {
		return 1
	}
	return 0
}

// stepsOf is the spec's steps; a spec from before steps has none, and is
// built in one.
func stepsOf(sp store.Spec) []store.Step { return sp.Steps }

// stepName is "step 2 of 4, List your shop": a step of a spec with steps;
// "" for a spec without.
func stepName(sp store.Spec, n int) string {
	steps := stepsOf(sp)
	if n < 1 || n > len(steps) {
		return ""
	}
	return fmt.Sprintf("step %d of %d, %s", n, len(steps), strings.TrimSpace(steps[n-1].Title))
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

// buildSpec is the spec of a build that builds a step: nil for a change, a
// fix of one, and a background build.
func (w *work) buildSpec(ctx context.Context) (*store.Spec, error) {
	if w.b.SpecID == "" || stepOf(w.b) == 0 {
		return nil, nil
	}
	sp, err := w.spec(ctx)
	if err != nil {
		return nil, err
	}
	return &sp, nil
}

// goStage waits for the customer's Build with this design, then commits
// what they chose: a background build (no spec yet) is handed back, so it
// holds no worker, and cancelled after DesignWait; a first build with its
// spec commits SPEC.md with its steps, the design and the product brief, and
// the project's apps where its template was committed before its spec gave
// them (apps.go), in one commit that releases nothing. Every other build has
// nothing to wait for.
func (w *work) goStage(ctx context.Context) error {
	if w.b.Kind != store.BuildInitial {
		return w.advance(ctx, store.StageRun)
	}
	if err := w.refreshSpec(ctx); err != nil {
		return err
	}
	if w.background() {
		return w.waitForDesign(ctx)
	}
	// The project reads as building from here, whatever it read before.
	if err := w.projectStarted(ctx); err != nil {
		return err
	}
	w.b.NotBefore = nil
	sp, err := w.spec(ctx)
	if err != nil {
		return err
	}
	files := goFiles(sp)
	// The project's apps, where the repository does not have them: its
	// template was committed before its spec gave them.
	more, apps, err := w.goAppsFiles(ctx)
	if err != nil {
		return err
	}
	for name, raw := range more {
		files[name] = raw
	}
	refused, err := w.try(ctx, func() error {
		_, err := w.e.github.PutFiles(ctx, w.p.RepoFullName, w.e.cfg.Branch, files, goCommitMessage)
		return err
	})
	if refused != nil {
		return fail("RAK could not write to the app's repository: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	what := "SPEC.md"
	if _, ok := files["design/home.html"]; ok {
		what = "SPEC.md, the design"
	} else if _, ok := files["DESIGN.md"]; ok {
		what = "SPEC.md, the palette"
	}
	if len(stepsOf(sp)) > 0 {
		what += " and the plan"
	}
	if err := w.event(ctx, "Wrote %s to %s.", what, w.p.RepoFullName); err != nil {
		return err
	}
	if len(more) > 0 {
		if err := w.appsEvent(ctx, apps); err != nil {
			return err
		}
	}
	return w.advance(ctx, store.StageRun)
}

// goCommitMessage is the go commit's: [skip ci] keeps Inframan from releasing
// it, since it changes nothing that runs until the builder builds with it.
const goCommitMessage = "RAK: the spec, the design and the plan [skip ci]"

// waitForDesign hands a background build back until it has a spec, and
// cancels it once it has waited DesignWait at go.
func (w *work) waitForDesign(ctx context.Context) error {
	start, err := w.stageStart(ctx, "The app's home is ready; waiting for a design to be chosen.")
	if err != nil {
		return err
	}
	t := w.now()
	if t.Sub(start) >= w.e.cfg.DesignWait {
		return w.cancelWait(ctx, t)
	}
	next := t.Add(w.e.cfg.HandBack)
	w.b.Status, w.b.NotBefore = store.BuildQueued, &next
	if err := w.write(ctx); err != nil {
		return err
	}
	// Handed back: the next claim looks again (and, where Build with this
	// design came meanwhile, goes on).
	return errDone
}

// cancelWait cancels a background build no one built with. It is written
// with no spec, so the store refuses it (ErrConflict) where Build with this
// design gave it one meanwhile: then the build goes on with it. The project
// stays as it is.
func (w *work) cancelWait(ctx context.Context, t time.Time) error {
	sentence := fmt.Sprintf("No design was chosen within %s, so RAK stopped getting the app's home ready. Choosing a design builds the app from where this got to.", waitWords(w.e.cfg.DesignWait))
	cancelled := w.b
	cancelled.Status, cancelled.Error, cancelled.FinishedAt, cancelled.NotBefore = store.BuildCancelled, sentence, &t, nil
	err := w.e.store.UpdateBuild(ctx, cancelled)
	switch {
	case err == nil:
		w.b, w.lastWrite = cancelled, w.now()
		if err := w.event(ctx, "%s", sentence); err != nil {
			w.e.cfg.Log.Error("orchestrator: say a wait was cancelled", "build", w.b.ID, "err", err)
		}
		return errDone
	case errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrLeaseLost):
		if err := w.refreshSpec(ctx); err != nil {
			return err
		}
		if w.background() {
			return fmt.Errorf("orchestrator: the store refused to cancel build %s, which has no spec: %w", w.b.ID, err)
		}
		return nil // given its spec as it was cancelled: go on to go
	}
	return err
}

// waitWords is a wait in words: "a day", "6 hours", "90 minutes".
func waitWords(d time.Duration) string {
	switch {
	case d == 24*time.Hour:
		return "a day"
	case d == time.Hour:
		return "an hour"
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%d hours", int(d/time.Hour))
	}
	return minutes(d)
}

// nextBuild is the work after this build, queued as it ends: the oldest
// change request accepted and not built (its first step), else the spec's
// step after the last one that went live; nil when there is none, when the
// last step built failed for good (the steps stop there), or when no more of
// the spec's steps are built (builtSteps: a spec accepted before change
// plans keeps to what its owner's plan built then). The steps after the
// first are one steps build where they are built in one run
// (stepsInOneRun), each a step build of its own otherwise. A change's next
// step is not this: it is queued as its step before goes live (planNext).
func (w *work) nextBuild(ctx context.Context) (*store.Build, error) {
	c, err := w.e.store.NextAcceptedChange(ctx, w.b.ProjectID)
	switch {
	case err == nil:
		return &store.Build{ProjectID: w.b.ProjectID, Kind: store.BuildChange, ChangeID: c.ID, ChangeStep: 1,
			Attempt: 1, Status: store.BuildQueued, Stage: store.StageRepo}, nil
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	bs, err := w.builds(ctx)
	if err != nil {
		return nil, err
	}
	var last *store.Build
	for i := range bs {
		if bs[i].ID == w.b.ID {
			bs[i] = w.b // as this process has it: ended, not yet written
		}
		b := bs[i]
		if b.SpecID == "" || b.ChangeID != "" || stepOf(b) == 0 || b.Status == store.BuildCancelled {
			continue
		}
		if b.Kind == store.BuildSteps && b.Status == store.BuildFailed && b.TaskChangeID != "" {
			// It failed at a change (or its fix), which stops no step, as a
			// change build's failure does not: the steps it put live are
			// live, and the next goes on.
			b.Status = store.BuildSucceeded
		}
		last = &b
	}
	if last == nil || last.Status != store.BuildSucceeded {
		return nil, nil
	}
	sp, err := w.e.store.Spec(ctx, last.SpecID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// A change since that built later steps put them live too.
	n := max(liveStep(*last), min(store.ChangedLive(bs, sp.ID), sp.StepCount()))
	built, err := w.builtSteps(ctx, sp)
	if err != nil {
		return nil, err
	}
	if n >= built {
		return nil, nil
	}
	if w.stepsInOneRun(ctx) {
		return &store.Build{ProjectID: w.b.ProjectID, Kind: store.BuildSteps, SpecID: sp.ID, Step: n + 1, FirstStep: n + 1,
			Task: store.TaskStep, TaskSeq: 1, Attempt: 1, Status: store.BuildQueued, Stage: store.StageRepo}, nil
	}
	return &store.Build{ProjectID: w.b.ProjectID, Kind: store.BuildStep, SpecID: sp.ID, Step: n + 1,
		Attempt: 1, Status: store.BuildQueued, Stage: store.StageRepo}, nil
}

// finish writes the build, which has ended, and queues next with it in one
// write (store.FinishBuildAndNotify), so a crash between the two never loses
// the work after it; the customer is told of both in the same write, in
// notice (notices.go). With no next, the store still queues a change accepted
// as this build ended (while it read as running, so no build was made for
// it); a build made where none was asked for is said on the project.
func (w *work) finish(ctx context.Context, next *store.Build, notice *noticeDraft) error {
	var want store.Build
	if next != nil {
		want = *next
	}
	// One try: a write that fails leaves the build as it was, and the next
	// claim of it ends it again.
	made, err := w.e.store.FinishBuildAndNotify(ctx, w.b, want, notice.noticeFunc())
	switch {
	case errors.Is(err, store.ErrLeaseLost):
		return err // another worker holds the build now: it decides
	case errors.Is(err, store.ErrConflict):
		// Another build of the project is queued or running already: it is
		// the next work, and this one still ends, told with nothing after it.
		if err := w.write(ctx); err != nil {
			return err
		}
		w.notify(ctx, notice)
		return nil
	case err != nil:
		return err
	}
	w.lastWrite = w.now()
	if next == nil && made.ID != "" {
		if err := w.updateProject(ctx, func(p *store.Project) {
			if p.Status == store.ProjectLive {
				p.Status = store.ProjectChanging
			}
		}); err != nil {
			w.e.cfg.Log.Error("orchestrator: mark the project changing", "build", w.b.ID, "next", made.ID, "err", err)
		}
	}
	return nil
}

// stepFailed is what the project's error says before a failure's sentence
// when the build that failed for good built a step of a spec with steps:
// "Step 2 of 4, List your shop, did not go live:"; "" otherwise.
func (w *work) stepFailed(ctx context.Context) (string, error) {
	if c, err := w.changeOf(ctx); err == nil && many(c) {
		return planStepName(*c, store.StepOfChange(w.b)) + ", did not go live:", nil
	}
	if w.b.Kind == store.BuildSteps && (w.b.TaskChangeID != "" || w.b.ChangeRun()) {
		return "Your change did not go live:", nil
	}
	sp, err := w.buildSpec(ctx)
	if err != nil || sp == nil {
		var f failure
		if errors.As(err, &f) {
			return "", nil
		}
		return "", err
	}
	name := stepName(*sp, stepOf(w.b))
	if name == "" {
		return "", nil
	}
	return upperFirst(name) + ", did not go live:", nil
}

// liveWords is the event a build that went live ends with.
func (w *work) liveWords(ctx context.Context, live string) (string, error) {
	c, err := w.changeOf(ctx)
	if err != nil {
		return "", err
	}
	if many(c) {
		return fmt.Sprintf("%s, is live at %s.", planStepName(*c, store.StepOfChange(w.b)), live), nil
	}
	sp, err := w.buildSpec(ctx)
	if err != nil {
		return "", err
	}
	if sp != nil {
		if name := stepName(*sp, stepOf(w.b)); name != "" {
			return fmt.Sprintf("%s, is live at %s.", upperFirst(name), live), nil
		}
	}
	return fmt.Sprintf("The app is live at %s.", live), nil
}

// stepInput is what the builder is asked for a step of the spec, with what
// the step does about the app's server (need).
func stepInput(sp store.Spec, n int, need serverNeed) string {
	steps := stepsOf(sp)
	if len(steps) == 0 || n < 1 || n > len(steps) {
		return "Build the app SPEC.md describes. " + buildtask.SpecStart
	}
	st := steps[n-1]
	var b strings.Builder
	fmt.Fprintf(&b, "Build step %d of %d: %s", n, len(steps), sentence(strings.TrimSpace(st.Title)))
	if d := strings.TrimSpace(st.Description); d != "" {
		b.WriteString(" " + sentence(d))
	}
	b.WriteString(serverLine(need))
	if n > 1 {
		b.WriteString(" The steps before it are built and live: extend what is there.")
	}
	if n < len(steps) {
		b.WriteString(" Later steps are for later runs: don't build them now, but don't make them harder.")
	} else {
		b.WriteString(" It is the last step: when it is done, the app is everything SPEC.md describes.")
	}
	// What it starts from, so it does not explore: the code map, and only its
	// own parts of SPEC.md and the code, read by the map's line ranges.
	b.WriteString(" " + buildtask.StepStart(sp, n))
	return b.String()
}
