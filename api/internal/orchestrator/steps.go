package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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
// spec commits SPEC.md with its steps, the design and the product brief, in
// one commit that releases nothing. Every other build has nothing to wait for.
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
		sentence := fmt.Sprintf("No design was chosen within %s, so RAK stopped waiting. Choosing a design builds the app from where this build got to.", waitWords(w.e.cfg.DesignWait))
		if err := w.event(ctx, "%s", sentence); err != nil {
			return err
		}
		w.b.Status, w.b.Error, w.b.FinishedAt, w.b.NotBefore = store.BuildCancelled, sentence, &t, nil
		if err := w.write(ctx); err != nil {
			return err
		}
		if !w.background() {
			// Build with this design came as it was cancelled: its spec
			// goes on in a build of its own.
			return w.requeueCancelled(ctx)
		}
		return errDone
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

// requeueCancelled queues a first build of the spec a cancelled background
// build was given as it was cancelled, so the customer's Build with this
// design is not lost.
func (w *work) requeueCancelled(ctx context.Context) error {
	_, err := w.e.store.CreateBuild(ctx, store.Build{
		ProjectID: w.b.ProjectID, Kind: store.BuildInitial, SpecID: w.b.SpecID, Step: 1,
		Attempt: 1, Status: store.BuildQueued, Stage: store.StageRepo,
	})
	if err != nil && !errors.Is(err, store.ErrConflict) {
		return err
	}
	return errDone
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
// change request accepted and not built, else the spec's step after the last
// one that went live; nil when there is none, or when the last step built
// failed for good (the steps stop there).
func (w *work) nextBuild(ctx context.Context) (*store.Build, error) {
	c, err := w.e.store.NextAcceptedChange(ctx, w.b.ProjectID)
	switch {
	case err == nil:
		return &store.Build{ProjectID: w.b.ProjectID, Kind: store.BuildChange, ChangeID: c.ID,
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
		b := bs[i]
		if b.ID == w.b.ID {
			b = w.b // as this process has it: ended, not yet written
		}
		if b.SpecID == "" || b.ChangeID != "" || stepOf(b) == 0 || b.Status == store.BuildCancelled {
			continue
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
	n := stepOf(*last)
	if n >= len(stepsOf(sp)) {
		return nil, nil
	}
	return &store.Build{ProjectID: w.b.ProjectID, Kind: store.BuildStep, SpecID: sp.ID, Step: n + 1,
		Attempt: 1, Status: store.BuildQueued, Stage: store.StageRepo}, nil
}

// finish writes the build, which has ended, and queues next in the same
// write where there is next work. With none it looks once more for a change
// accepted as it ended (while it still read as running, so no build was made
// for it), and queues it.
func (w *work) finish(ctx context.Context, next *store.Build) error {
	if next == nil {
		if err := w.write(ctx); err != nil {
			return err
		}
		w.queueLateChange(ctx)
		return nil
	}
	refused, err := w.try(ctx, func() error {
		_, err := w.e.store.FinishBuildAndQueue(ctx, w.b, *next)
		switch {
		case errors.Is(err, store.ErrLeaseLost):
			return err // another worker holds the build now: it decides
		case errors.Is(err, store.ErrConflict):
			// Another build of the project is queued or running already: it
			// is the next work, and this one still ends.
			return w.write(ctx)
		case err == nil:
			w.lastWrite = w.now()
		}
		return err
	})
	if err == nil {
		err = refused
	}
	return err
}

// queueLateChange queues the build of a change accepted while this build
// ended; best effort: the web API queues a change accepted with no build
// running.
func (w *work) queueLateChange(ctx context.Context) {
	if w.p.Status != store.ProjectLive {
		return // a first build that failed: there is no app to change
	}
	c, err := w.e.store.NextAcceptedChange(ctx, w.b.ProjectID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			w.e.cfg.Log.Error("orchestrator: look for a change accepted as a build ended", "build", w.b.ID, "err", err)
		}
		return
	}
	_, err = w.e.store.CreateBuild(ctx, store.Build{ProjectID: w.b.ProjectID, Kind: store.BuildChange, ChangeID: c.ID,
		Attempt: 1, Status: store.BuildQueued, Stage: store.StageRepo})
	switch {
	case errors.Is(err, store.ErrConflict):
		return // a build of the project is queued already
	case err != nil:
		w.e.cfg.Log.Error("orchestrator: queue a change accepted as a build ended", "build", w.b.ID, "change", c.ID, "err", err)
		return
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		if p.Status == store.ProjectLive {
			p.Status = store.ProjectChanging
		}
	}); err != nil {
		w.e.cfg.Log.Error("orchestrator: mark the project changing", "build", w.b.ID, "err", err)
	}
}

// stepFailed is what the project's error says before a failure's sentence
// when the build that failed for good built a step of a spec with steps:
// "Step 2 of 4, List your shop, did not go live:"; "" otherwise.
func (w *work) stepFailed(ctx context.Context) (string, error) {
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

// stepInput is what the builder is asked for a step of the spec.
func stepInput(sp store.Spec, n int) string {
	steps := stepsOf(sp)
	if len(steps) == 0 || n < 1 || n > len(steps) {
		return "Build the app SPEC.md describes."
	}
	st := steps[n-1]
	var b strings.Builder
	fmt.Fprintf(&b, "Build step %d of %d: %s", n, len(steps), sentence(strings.TrimSpace(st.Title)))
	if d := strings.TrimSpace(st.Description); d != "" {
		b.WriteString(" " + sentence(d))
	}
	if n > 1 {
		b.WriteString(" The steps before it are built and live: extend what is there.")
	}
	if n < len(steps) {
		b.WriteString(" Later steps are for later runs: don't build them now, but don't make them harder.")
	} else {
		b.WriteString(" It is the last step: when it is done, the app is everything SPEC.md describes.")
	}
	return b.String()
}
