package orchestrator

import (
	"context"
	"fmt"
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
// the build ends waiting for them (failForCredits), and nothing starts it
// again by itself.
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
	if w.moving() {
		// A move is RAK's: it needs none of the owner's credits.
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
	if w.moving() {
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
		return "Making a change"
	case store.BuildSteps:
		if sp, err := w.spec(ctx); err == nil && len(sp.Steps) > 0 {
			return "Building " + stepsSpan(w.b, sp)
		}
		return fmt.Sprintf("Building step %d", w.b.FirstStep)
	}
	return fmt.Sprintf("Building step %d", max(stepOf(w.b), 1))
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
// why, and where the app is.
func (w *work) creditsNotice(ctx context.Context, sentence string, first bool) (*noticeDraft, error) {
	d := &noticeDraft{afterChange: w.changes()}
	d.card = store.NoticeCard{Event: store.NoticeFailed, BuildID: w.b.ID, BuildKind: w.b.Kind}
	live := w.p.LiveURL
	switch {
	case first || live == "":
		d.said = fmt.Sprintf("Your app waits for credits, so RAK has not started building it. %s Once you have them, "+
			"tell the planner, and it can help you try again.", sentence)
	case w.changes():
		d.card.URL = live
		d.said = fmt.Sprintf("Your change waits for credits, so RAK has not started making it. %s Your app stays live as "+
			"it was: %s. Once you have them, tell the planner, and it can help you go on.", sentence, live)
	default:
		d.card.URL = live
		step, steps, title, err := w.spanOf(ctx)
		if err != nil {
			return nil, err
		}
		d.card.Step, d.card.Steps, d.card.Title = step, steps, title
		if steps > 1 {
			d.said = fmt.Sprintf("Step %d of %d, %s, waits for credits, so RAK has not started building it. %s Your app "+
				"stays live with the steps before it: %s. Once you have them, tell the planner, and it can help you go on.",
				step, steps, title, sentence, live)
		} else {
			d.said = fmt.Sprintf("The update waits for credits, so RAK has not started it. %s Your app stays live as it "+
				"was: %s. Once you have them, tell the planner, and it can help you go on.", sentence, live)
		}
	}
	return d, nil
}
