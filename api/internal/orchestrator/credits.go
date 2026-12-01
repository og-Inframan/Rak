package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// Plans and credits in a build (docs/plans/plans-and-credits.md): a run is
// started only while the project's owner has the credits their plan's
// builders need, each run is charged as it ends, and a new repository is
// written in the shape of its owner's plan.

// ist is India's time, which a period's end is said in.
var ist = time.FixedZone("IST", 5*3600+30*60)

// outOfCredits is a run the project's owner has too few credits to start:
// the app's first build ends waiting for them (failForCredits); any later
// build waits for them, and goes on once they come (waitForCredits).
type outOfCredits struct{ sentence string }

func (o outOfCredits) Error() string { return "out_of_credits: " + o.sentence }

// plan is the plan the project's owner is on now.
func (w *work) plan(ctx context.Context) (plans.Plan, error) {
	a, err := w.e.store.Account(ctx, w.p.UserID, w.now())
	if err != nil {
		return plans.Plan{}, err
	}
	return plans.Of(a.Plan), nil
}

// shape is the shape a new repository of the project is written in: its
// owner's plan's, as the infrastructure can give it.
func (w *work) shape(ctx context.Context) (plans.Shape, error) {
	p, err := w.plan(ctx)
	if err != nil {
		return plans.Shape{}, err
	}
	return p.ShapeOn(w.e.cfg.KnativeReady), nil
}

// creditsToRun says whether the project's owner has what a run of their
// plan's builders needs to start (Plan.MinToBuild): nil, or outOfCredits.
func (w *work) creditsToRun(ctx context.Context) error {
	if w.moving() || w.shooting() {
		// A move, and an admin's walkthrough, are RAK's: they need none of
		// the owner's credits.
		return nil
	}
	plan, err := w.plan(ctx)
	if err != nil {
		return err
	}
	period, err := w.e.store.CurrentPeriod(ctx, w.p.UserID, w.now())
	if err != nil {
		return err
	}
	need, left := plan.MinToBuild(), period.BalanceMilli()
	if left >= need {
		return nil
	}
	when := period.EndsAt.In(ist).Format("2 January")
	more := fmt.Sprintf("Your %s plan gives %d more on %s, or upgrade for more now.", plan.Name, plan.MonthlyCredits, when)
	if plan.ID != plans.Free {
		more = fmt.Sprintf("Your next %d come on %s.", plan.MonthlyCredits, when)
	}
	return outOfCredits{fmt.Sprintf("The builder needs %s credits to start, and %s are left. %s",
		wholeCredits(need), plans.Credits(left), more)}
}

// creditsForNextTask is why a steps build's run is given no further task for
// its owner's credits: "" where they have what the next task needs. A run is
// charged only as it ends, and Inframan says what it cost only then, so the
// owner's balance says nothing yet of the run's tasks so far: each task and
// each fix of one is counted at what a run needs to start (Plan.MinToBuild),
// as each was a run of its own before (one usually costs less, on the full
// builders), and the next task needs as much again. The run's first task is
// its start, which creditsToRun holds to the credits; a task refused here is
// a new build's, which waits for them as any later build does.
func (w *work) creditsForNextTask(ctx context.Context) (string, error) {
	plan, err := w.plan(ctx)
	if err != nil {
		return "", err
	}
	period, err := w.e.store.CurrentPeriod(ctx, w.p.UserID, w.now())
	if err != nil {
		return "", err
	}
	need := plan.MinToBuild()
	done := int64(w.b.TasksLive + 1 + w.b.RunFixes)
	left := period.BalanceMilli() - done*need
	if left >= need {
		return "", nil
	}
	return fmt.Sprintf("its builder needs %s credits for it, and about %s are left once this run's work so far is charged",
		wholeCredits(need), plans.Credits(max(left, 0))), nil
}

// wholeCredits is milli-credits in words, with no decimal where they are
// whole: "2", "2.5".
func wholeCredits(milli int64) string {
	if milli%plans.MilliPerCredit == 0 {
		return fmt.Sprint(milli / plans.MilliPerCredit)
	}
	return plans.Credits(milli)
}

// chargeRun charges a run that has ended to the project's owner, at what it
// cost, once a run however often it is charged. A run that cost nothing is
// not charged. A move's run is RAK's, never its owner's: its cost is kept on
// the build and the move (move.go), and charged to no one.
func (w *work) chargeRun(ctx context.Context, run inframan.Run) error {
	if w.moving() || w.shooting() {
		// RAK's own: kept as the build's cost alone.
		return nil
	}
	id := run.ID
	if id == "" {
		id = w.b.RunID
	}
	milli := w.e.cfg.Rates.MilliOfMicros(run.CostMicros)
	if id == "" || milli <= 0 {
		return nil
	}
	_, _, err := w.e.store.Charge(ctx, store.CreditEntry{
		UserID: w.p.UserID, ProjectID: w.p.ID, Milli: milli, Ref: store.RefBuildRun, RefID: id, Note: w.runNote(ctx),
	}, w.now())
	return err
}

// runNote is what the customer reads of a run's charge.
func (w *work) runNote(ctx context.Context) string {
	switch w.b.Kind {
	case store.BuildFix:
		return "Fixing the release"
	case store.BuildChange:
		if c, err := w.changeOf(ctx); err == nil && many(c) {
			return fmt.Sprintf("Making a change, step %d of %d", store.StepOfChange(w.b), c.StepCount())
		}
		return "Making a change"
	case store.BuildSteps:
		if w.b.ChangeRun() {
			// The plan's steps its run put live, from its first.
			n := 0
			if c, err := w.changeOf(ctx); err == nil {
				n = c.StepCount()
			}
			first, last := w.b.ChangeRunFirst(), w.b.ChangeRunLive()
			if last > first {
				return fmt.Sprintf("Making a change, steps %d to %d of %d", first, last, n)
			}
			return fmt.Sprintf("Making a change, step %d of %d", first, n)
		}
		// The steps its run put live, from its first: not the spec's last,
		// which a run that ended with steps left never reached.
		if last := max(w.b.LiveThrough, w.b.FirstStep); last > w.b.FirstStep {
			return fmt.Sprintf("Building steps %d to %d", w.b.FirstStep, last)
		}
		return fmt.Sprintf("Building step %d", w.b.FirstStep)
	}
	return fmt.Sprintf("Building step %d", max(stepOf(w.b), 1))
}

// outOfCredits is a build that could not start its run for credits: the
// app's first build ends waiting for them (failForCredits), as the app is
// not live yet; any later build (a step of the spec, a change's step, a fix)
// waits for them, handed back, and goes on once they come (waitForCredits).
func (w *work) outOfCredits(ctx context.Context, sentence string) error {
	first, err := w.firstBuild(ctx)
	if err != nil {
		return err
	}
	if first || w.background() {
		return w.failForCredits(ctx, sentence)
	}
	return w.waitForCredits(ctx, sentence)
}

// waitingForCredits says the build waits for credits to start its run: it
// was handed back for them, and has no run yet.
func (w *work) waitingForCredits() bool {
	return strings.HasPrefix(w.b.Error, store.OutOfCreditsPrefix) && w.b.RunID == ""
}

// creditsNoticeKey is the one notice a build's wait for credits is told in.
func creditsNoticeKey(buildID string) string { return "credits:" + buildID }

// waitForCredits hands back a build that could not start its run for
// credits, to look again in CreditWait: its error reads "out_of_credits:
// <sentence>" while it waits, the project reads live with the wait as its
// error, and the customer is told once, in a notice. Once the owner has the
// credits (a new period, a top-up, a higher plan), the next look starts the
// run, and the build goes on. It holds no worker meanwhile.
func (w *work) waitForCredits(ctx context.Context, sentence string) error {
	said := store.OutOfCreditsPrefix + sentence
	if w.b.Error != said {
		if err := w.event(ctx, "Waiting for credits: %s RAK starts it once they come.", sentence); err != nil {
			return err
		}
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		p.Status, p.Error = store.ProjectLive, "Waiting for credits: "+sentence
	}); err != nil {
		return err
	}
	notice, err := w.creditsNotice(ctx, sentence, false)
	if err != nil {
		return err
	}
	if n := notice.notice(store.Build{}, nil); n != nil {
		n.Key, n.Message.ProjectID = creditsNoticeKey(w.b.ID), w.b.ProjectID
		if _, _, err := w.e.store.AddNotice(ctx, *n); err != nil {
			return err
		}
	}
	next := w.now().Add(w.e.cfg.CreditWait)
	w.b.Status, w.b.Error, w.b.NotBefore = store.BuildQueued, said, &next
	// Handed back: the next claim looks at the credits again.
	return w.write(ctx)
}

// creditsCame is a build that waited for credits starting its run: its
// error cleared, and the project building again.
func (w *work) creditsCame(ctx context.Context) error {
	if !strings.HasPrefix(w.b.Error, store.OutOfCreditsPrefix) {
		return nil
	}
	w.b.Error, w.b.NotBefore = "", nil
	if err := w.write(ctx); err != nil {
		return err
	}
	if err := w.event(ctx, "The credits came: the builder starts."); err != nil {
		return err
	}
	return w.projectStarted(ctx)
}

// failForCredits ends the build that could not start its run for credits:
// its error is "out_of_credits: <sentence>", the project says it waits for
// credits (live as it was, or not live yet), and the customer is told in a
// notice. Nothing is queued after it, and nothing starts it again by
// itself: once the owner has credits, the planner helps them go on.
func (w *work) failForCredits(ctx context.Context, sentence string) error {
	if err := w.refreshSpec(ctx); err != nil {
		return err
	}
	first, err := w.firstBuild(ctx)
	if err != nil {
		return err
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		p.Error = "Waiting for credits: " + sentence
		if first {
			p.Status = store.ProjectFailed
		} else {
			p.Status = store.ProjectLive
		}
	}); err != nil {
		return err
	}
	if err := w.event(ctx, "Waiting for credits: %s", sentence); err != nil {
		return err
	}
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildFailed, outOfCredits{sentence}.Error(), &t
	if err := w.write(ctx); err != nil {
		return err
	}
	notice, err := w.creditsNotice(ctx, sentence, first)
	if err != nil {
		w.e.cfg.Log.Error("orchestrator: tell the customer a build waits for credits", "build", w.b.ID, "err", err)
		return nil
	}
	w.notify(ctx, notice)
	return nil
}

// creditsNotice is the notice of a build that waits for credits: what waits,
// why, and where the app is. A first build's ends (failForCredits): the
// planner helps the customer try again. Any later build's starts by itself
// once the credits come.
func (w *work) creditsNotice(ctx context.Context, sentence string, first bool) (*noticeDraft, error) {
	d := &noticeDraft{afterChange: w.changes()}
	d.card = store.NoticeCard{Event: store.NoticeFailed, BuildID: w.b.ID, BuildKind: w.b.Kind}
	live := w.p.LiveURL
	const itself = "It starts by itself once you have them."
	switch {
	case first || live == "":
		d.said = fmt.Sprintf("Your app waits for credits, so RAK has not started building it. %s Once you have them, "+
			"tell the planner, and it can help you try again.", sentence)
	case w.changes():
		d.card.URL = live
		c, k, err := w.noticeChange(ctx)
		if err != nil {
			return nil, err
		}
		if c != nil {
			w.planCard(&d.card, *c, k)
		}
		what := "Your change waits for credits, so RAK has not started making it."
		if many(c) {
			what = fmt.Sprintf("%s, waits for credits, so RAK has not started it.", planStepName(*c, k))
		}
		d.said = fmt.Sprintf("%s %s %s Your app stays live as it was: %s.", what, sentence, itself, live)
	default:
		d.card.URL = live
		step, steps, title, err := w.spanOf(ctx)
		if err != nil {
			return nil, err
		}
		d.card.Step, d.card.Steps, d.card.Title = step, steps, title
		if steps > 1 {
			d.said = fmt.Sprintf("Step %d of %d, %s, waits for credits, so RAK has not started building it. %s %s Your app "+
				"stays live with the steps before it: %s.", step, steps, title, sentence, itself, live)
		} else {
			d.said = fmt.Sprintf("The update waits for credits, so RAK has not started it. %s %s Your app stays live as it "+
				"was: %s.", sentence, itself, live)
		}
	}
	return d, nil
}
