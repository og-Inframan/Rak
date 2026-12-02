package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
)

// Notices (store/notice.go): what the customer is told in the conversation
// as their build moves on, by the orchestrator itself, with no planner call.
// A build that ends tells of it in one notice, kept in the transaction that
// ends it (store.FinishBuildAndNotify): the step live, the last step live,
// the change live, or the build failed for good, and what was queued in the
// same transaction, the next step or a change that waited. Its key is the
// build's, so a stage tried again keeps it once. A background build tells
// nothing: the customer has not built yet.

// noticeKey is the one notice a build's end is told in.
func noticeKey(buildID string) string { return "end:" + buildID }

// noticeDraft is a build's notice before it ends: what happened, and what it
// takes to say what comes next.
type noticeDraft struct {
	card store.NoticeCard // with no Next and no Sentence yet
	said string           // what happened, in a sentence or two
	// nextSpec is the spec a step queued next is of, for its title.
	nextSpec *store.Spec
	// afterChange says the build was a change's: another change made next
	// is the customer's next.
	afterChange bool
	// quiet is a steps build's end, whose tasks were each told as they went
	// live: it tells only what is queued next, where announced (what the
	// last of them said comes next) says it is not that.
	quiet     bool
	announced func(made store.Build) bool
	// nextKind, where set, is the kind the notice says comes next: a steps
	// build's next task is the same build.
	nextKind store.BuildKind
}

// notice is the notice as it is kept, given what was queued with the build's
// end (store.NoticeFunc).
func (d *noticeDraft) notice(made store.Build, change *store.ChangeRequest) *store.Notice {
	card := d.card
	sentence := d.said
	next, words := d.next(made, change)
	if d.quiet && (next == nil || (d.announced != nil && d.announced(made))) {
		return nil
	}
	if next != nil {
		if d.nextKind != "" {
			next.BuildKind = d.nextKind
		}
		card.Next = next
		sentence = strings.TrimSpace(sentence + " " + words)
	}
	if card.Guide != "" {
		// The way to what went live, screen by screen, after all of it.
		sentence = strings.TrimSpace(sentence) + "\n\n" + card.Guide
	}
	card.Sentence = sentence
	data, err := json.Marshal(card)
	if err != nil {
		return nil
	}
	return &store.Notice{Key: noticeKey(card.BuildID), Message: store.Message{
		Role: store.RoleAssistant, Kind: store.KindNotice, Text: sentence, Data: data,
	}}
}

// noticeFunc is the draft as the store is given it; nil for none.
func (d *noticeDraft) noticeFunc() store.NoticeFunc {
	if d == nil {
		return nil
	}
	return d.notice
}

// next is the build made as this one ended, as the notice says it: "Now
// building step 2 of 4: Full gallery of our work." or "Now making your
// change: …"; nil for none (or a fix, which is the same work going on).
func (d *noticeDraft) next(made store.Build, change *store.ChangeRequest) (*store.NoticeNext, string) {
	kind := made.Kind
	if made.ChangeRun() {
		// A change's steps run is told as its plan's step, as a change
		// build's is.
		kind = store.BuildChange
	}
	switch kind {
	case store.BuildStep, store.BuildSteps:
		n := &store.NoticeNext{BuildID: made.ID, BuildKind: made.Kind, Step: made.Step}
		if d.nextSpec != nil && d.nextSpec.ID == made.SpecID && made.Step >= 1 && made.Step <= len(d.nextSpec.Steps) {
			n.Steps, n.Title = len(d.nextSpec.Steps), stepTitle(d.nextSpec.Steps[made.Step-1])
			return n, fmt.Sprintf("Now building step %d of %d: %s.", n.Step, n.Steps, n.Title)
		}
		return n, fmt.Sprintf("Now building step %d.", n.Step)
	case store.BuildChange:
		n := &store.NoticeNext{BuildID: made.ID, BuildKind: made.Kind}
		your := "your"
		if d.afterChange {
			your = "your next"
		}
		if change != nil {
			n.Change = changeWords(change.Description)
		}
		if change != nil {
			n.ChangeStep, n.ChangeSteps = store.StepOfChange(made), change.StepCount()
			n.ChangeTitle = strings.Join(strings.Fields(change.Title), " ")
		}
		if change != nil && change.StepCount() > 1 {
			// A step of a plan: the next of the plan this build built a step
			// of, or the first of another.
			k := store.StepOfChange(made)
			step := fmt.Sprintf("step %d of %d", k, change.StepCount())
			if t := stepTitleOf(*change, k); t != "" {
				step += ": " + t
			}
			if made.ChangeID == d.card.ChangeID {
				return n, fmt.Sprintf("Now building %s.", step)
			}
			return n, fmt.Sprintf("Now making %s change, %s, %s.", your, buildtask.ChangeTitle(*change), step)
		}
		if n.Change == "" {
			return n, fmt.Sprintf("Now making %s change.", your)
		}
		words := n.Change
		if !strings.HasSuffix(words, "…") {
			words = sentence(words)
		}
		return n, fmt.Sprintf("Now making %s change: %s", your, words)
	}
	return nil, ""
}

// stepTitle is a step's title as a notice names it.
func stepTitle(st store.Step) string {
	return strings.TrimRight(strings.TrimSpace(st.Title), ".")
}

// changeWords is a change request in a few words: its first sentence, or
// the start of it cut at a word near 120 characters, without the Markdown
// the planner writes it with.
func changeWords(description string) string {
	var lines []string
	for _, l := range strings.Split(description, "\n") {
		// A heading's, a quote's or a list's mark, and emphasis; a heading
		// reads as what the line after it is about.
		l = strings.TrimSpace(l)
		heading := strings.HasPrefix(l, "#")
		l = strings.TrimLeft(l, "#>-*•+ ")
		if l = strings.NewReplacer("**", "", "__", "", "`", "").Replace(l); l == "" {
			continue
		}
		if heading && !strings.HasSuffix(l, ":") {
			l += ":"
		}
		lines = append(lines, l)
	}
	text := strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
	r := []rune(text)
	head := text
	if len(r) > 120 {
		head = string(r[:120])
	}
	for _, end := range []string{". ", "! ", "? "} {
		if i := strings.Index(head, end); i > 0 {
			return head[:i+1]
		}
	}
	if len(r) <= 120 {
		return text
	}
	if i := strings.LastIndex(head, " "); i > 60 {
		head = head[:i]
	}
	return strings.TrimRight(head, " ,;:.") + "…"
}

// plainWords is what a failure's sentence says before its detail: up to its
// first ": " (the cause, in a platform's words) or the end of its first
// sentence, so a notice says what went wrong plainly.
func plainWords(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, ": "); i > 0 {
		s = s[:i]
	}
	if i := strings.Index(s, ". "); i > 0 {
		s = s[:i]
	}
	return strings.TrimRight(strings.TrimSpace(s), ".")
}

// spanOf is the step the build built, how many the spec has and the step's
// title; 0, 0 and "" for a change (and a fix of one), a background build, or
// a spec from before steps.
func (w *work) spanOf(ctx context.Context) (step, steps int, title string, err error) {
	sp, err := w.buildSpec(ctx)
	if err != nil || sp == nil {
		return 0, 0, "", err
	}
	n := stepOf(w.b)
	if n < 1 || n > len(sp.Steps) {
		return 0, 0, "", nil
	}
	return n, len(sp.Steps), stepTitle(sp.Steps[n-1]), nil
}

// nextSpecOf is the spec of the step queued next, where it is one.
func (w *work) nextSpecOf(ctx context.Context, next *store.Build) (*store.Spec, error) {
	if next == nil || (next.Kind != store.BuildStep && next.Kind != store.BuildSteps) || next.SpecID == "" {
		return nil, nil
	}
	sp, err := w.e.store.Spec(ctx, next.SpecID)
	if err != nil {
		// Without it the notice names the step by its number.
		return nil, nil
	}
	return &sp, nil
}

// changes says the build was a change's: a change build, or a fix of one,
// or a steps build at a change.
func (w *work) changes() bool {
	return w.b.Kind == store.BuildChange || w.b.ChangeID != "" || (w.b.Kind == store.BuildSteps && w.b.TaskChangeID != "")
}

// taskNoticeKey is the notice a steps build's task going live is told in:
// one a task, each task its own number in the build (TaskSeq).
func taskNoticeKey(buildID string, seq int) string { return fmt.Sprintf("task:%s:%d", buildID, seq) }

// taskLiveNotice is "step N went live" in a steps run (steps_run.go,
// taskLive): the notice of the steps build's task gone live at live, in the
// words a build's end tells it in (liveNotice), with the run's next task as
// what comes next ("Step 2 of 4, …, is live: <url>. Now building step 3 of
// 4: …."; "Now making your change: …"; nothing after the last). It is kept
// as it happens, once by its task's key, while the run goes on: next is the
// next task (a step, nextStep; a change, change, at its plan's step
// changeStep; "" for none). A change's steps run's task live is its plan's
// step live, told as a change build's ("Seller portal: step 2 of 3, …, is
// live: <url>. Now building step 3 of 3: …").
func (w *work) taskLiveNotice(ctx context.Context, live string, next store.BuildTask, nextStep int, change *store.ChangeRequest, changeStep int) (*store.Notice, error) {
	d, err := w.liveNotice(ctx, live, nil)
	if err != nil {
		return nil, err
	}
	var made store.Build
	switch next {
	case store.TaskStep:
		made = store.Build{ID: w.b.ID, Kind: store.BuildSteps, SpecID: w.b.SpecID, Step: nextStep}
		if d.nextSpec, err = w.nextSpecOf(ctx, &made); err != nil {
			return nil, err
		}
	case store.TaskChange:
		if change == nil {
			return nil, errors.New("orchestrator: a change task's notice names its change")
		}
		// The change is the same run's next task: the notice says it as a
		// change's, of this build.
		made = store.Build{ID: w.b.ID, Kind: store.BuildChange, ChangeID: change.ID, ChangeStep: changeStep}
		d.nextKind = store.BuildSteps
	}
	n := d.notice(made, change)
	if n == nil {
		return nil, nil
	}
	n.Key = taskNoticeKey(w.b.ID, w.b.TaskSeq)
	n.Message.ProjectID = w.b.ProjectID
	return n, nil
}

// androidUpdatedWords is what a live notice adds where the owner has an
// Android app of the project in hand (androidAppInHand).
const androidUpdatedWords = "Your Android app is updated too, on the fly: it opens your live app, so there is nothing new to download."

// liveNotice is the notice of a build that went live at live: "Step 1 of 4,
// See our work and book a cut, is live: <url>.", "All 4 steps are live:
// <url>.", "Your change is live: <url>.", or "Your app is live: <url>." for an
// app built in one; with androidUpdatedWords after it where the owner has an
// Android app of the project.
func (w *work) liveNotice(ctx context.Context, live string, next *store.Build) (*noticeDraft, error) {
	d := &noticeDraft{afterChange: w.changes()}
	d.card = store.NoticeCard{BuildID: w.b.ID, BuildKind: w.b.Kind, URL: live}
	switch {
	case w.changes():
		d.card.Event = store.NoticeChangeLive
		d.said = fmt.Sprintf("Your change is live: %s.", live)
		c, k, err := w.noticeChange(ctx)
		if err != nil {
			return nil, err
		}
		if c != nil {
			w.planCard(&d.card, *c, k)
		}
		if many(c) {
			// A step of the plan before its last is a step live; the last
			// is the change live.
			d.card.Event = store.NoticeChangeStepLive
			d.said = fmt.Sprintf("%s, is live: %s.", planStepName(*c, k), live)
			if k >= c.StepCount() {
				d.card.Event = store.NoticeChangeLive
				d.said = fmt.Sprintf("%s is done: all %d steps are live: %s.", upperFirst(buildtask.ChangeTitle(*c)), c.StepCount(), live)
			}
		}
	default:
		step, steps, title, err := w.spanOf(ctx)
		if err != nil {
			return nil, err
		}
		d.card.Step, d.card.Steps, d.card.Title = step, steps, title
		switch {
		case steps > 1 && step < steps:
			d.card.Event = store.NoticeLive
			d.said = fmt.Sprintf("Step %d of %d, %s, is live: %s.", step, steps, title, live)
			if sp, err := w.buildSpec(ctx); err == nil && sp != nil && step >= sp.BuiltSteps() {
				// The last of the steps a spec accepted before change plans
				// builds (Spec.BuiltStepsCap): the rest are not built, and
				// nothing says one comes next.
				d.said = strings.TrimSpace(d.said + " " + stepsLeftWords(step, steps))
			}
		case steps > 1:
			d.card.Event = store.NoticeAllLive
			d.said = fmt.Sprintf("All %d steps are live: %s.", steps, live)
		default:
			d.card.Event = store.NoticeAllLive
			d.card.Step, d.card.Steps = 1, 1
			d.said = fmt.Sprintf("Your app is live: %s.", live)
		}
	}
	// Where to find what went live, screen by screen, as the builder said
	// and the walkthrough read at the merge has it.
	d.withGuide(w.liveGuide(ctx))
	if w.androidAppInHand(ctx) {
		d.said += " " + androidUpdatedWords
	}
	var err error
	if d.nextSpec, err = w.nextSpecOf(ctx, next); err != nil {
		return nil, err
	}
	return d, nil
}

// androidAppsOf is the store's read of a project's Android apps
// (store.AndroidApps, which Postgres has and a store for other tests may
// not).
type androidAppsOf interface {
	AndroidAppsOf(ctx context.Context, projectID string) ([]store.AndroidApp, error)
}

// androidAppInHand says the project's owner has an Android app of it in
// hand: one whose file they downloaded (AndroidApp.LockedAt), of any of the
// project's apps. It opens the live app, so what goes live is in it at once,
// with nothing to download. A store that keeps none, or a read that fails,
// says no: the notice is told without it.
func (w *work) androidAppInHand(ctx context.Context) bool {
	as, ok := w.e.store.(androidAppsOf)
	if !ok {
		return false
	}
	apps, err := as.AndroidAppsOf(ctx, w.b.ProjectID)
	if err != nil {
		w.e.cfg.Log.Warn("orchestrator: could not read the project's Android apps for its notice", "build", w.b.ID, "err", err)
		return false
	}
	for _, a := range apps {
		if a.LockedAt != nil {
			return true
		}
	}
	return false
}

// failedNotice is the notice of a build that failed for good, with sentence:
// what went wrong in plain words, as the project's error says it, and where
// the app is (live as it was before, or not yet live).
func (w *work) failedNotice(ctx context.Context, sentence string, first bool, next *store.Build) (*noticeDraft, error) {
	d := &noticeDraft{afterChange: w.changes()}
	d.card = store.NoticeCard{Event: store.NoticeFailed, BuildID: w.b.ID, BuildKind: w.b.Kind}
	why := plainWords(sentence)
	if why == "" {
		why = "RAK could not finish it"
	}
	live := w.p.LiveURL
	switch {
	case first || live == "":
		d.said = fmt.Sprintf("Your app did not go live: %s. Nothing is live yet; tell the planner, and it can help you try again.", why)
	case w.changes():
		d.card.URL = live
		d.said = fmt.Sprintf("Your change did not go live: %s. Your app stays live as it was: %s.", why, live)
		c, k, err := w.noticeChange(ctx)
		var f failure
		if err != nil && !errors.As(err, &f) {
			return nil, err
		}
		if c != nil {
			w.planCard(&d.card, *c, k)
		}
		if many(c) {
			again := fmt.Sprintf("The steps after it wait: you can try again from step %d, or ask the planner to change the steps left.", k)
			if k >= c.StepCount() {
				again = fmt.Sprintf("You can try again from step %d, or ask the planner to change it.", k)
			}
			d.said = fmt.Sprintf("%s, did not go live: %s. Your app stays live as it was: %s. %s", planStepName(*c, k), why, live, again)
		}
	default:
		d.card.URL = live
		step, steps, title, err := w.spanOf(ctx)
		var f failure
		if err != nil && !errors.As(err, &f) {
			// A spec that is gone is no step: the build fails all the same.
			return nil, err
		}
		d.card.Step, d.card.Steps, d.card.Title = step, steps, title
		if steps > 1 {
			d.said = fmt.Sprintf("Step %d of %d, %s, did not go live: %s. Your app stays live with the steps before it: %s.",
				step, steps, title, why, live)
			// Nothing queued after it: the owner's project page has Try
			// again from step N (store.FirstBuildResume).
			if next == nil && step > 1 {
				d.said += fmt.Sprintf(" You can try again from step %d on your project page.", step)
			}
		} else {
			d.said = fmt.Sprintf("The update did not go live: %s. Your app stays live as it was: %s.", why, live)
		}
	}
	if !first {
		var err error
		if d.nextSpec, err = w.nextSpecOf(ctx, next); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// notify keeps a notice outside a build's ending transaction, as nothing
// was queued with it: where the store could not end the build with one
// (another build was active), or a background build given its spec as it
// failed. It is kept once by its key; one that cannot be kept now is said
// in the log, the build's end standing.
func (w *work) notify(ctx context.Context, d *noticeDraft) {
	if d == nil {
		return
	}
	n := d.notice(store.Build{}, nil)
	if n == nil {
		return
	}
	n.Message.ProjectID = w.b.ProjectID
	if _, _, err := w.e.store.AddNotice(ctx, *n); err != nil {
		w.e.cfg.Log.Error("orchestrator: tell the customer the build ended", "build", w.b.ID, "err", err)
	}
}

// stepsLeftWords is what a notice says of a spec's steps after step, where
// they are not built: a spec accepted before change plans builds what its
// owner's plan built then (Spec.BuiltStepsCap), and its later steps do not
// start by themselves. "" where none is left.
func stepsLeftWords(step, steps int) string {
	switch {
	case step >= steps:
		return ""
	case step+1 == steps:
		return fmt.Sprintf("Step %d is not built yet: ask the planner when you want it.", steps)
	}
	return fmt.Sprintf("Steps %d to %d are not built yet: ask the planner when you want them.", step+1, steps)
}

// noticeChange is the change a build's notice names, and its step: a change
// build's, or its fix's, a change's steps run's (the step it is at), or a
// steps build's change task's (a change of one step); nil for a build of no
// change.
func (w *work) noticeChange(ctx context.Context) (*store.ChangeRequest, int, error) {
	if w.b.Kind == store.BuildSteps {
		id := w.b.TaskChangeID
		if w.b.ChangeRun() {
			id = w.b.ChangeID
		}
		if id == "" {
			return nil, 0, nil
		}
		c, err := w.e.store.Change(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil, 0, nil
		}
		if err != nil {
			return nil, 0, err
		}
		return &c, store.StepOfChange(w.b), nil
	}
	c, err := w.changeOf(ctx)
	if err != nil || c == nil {
		return nil, 0, err
	}
	return c, store.StepOfChange(w.b), nil
}

// planCard is the notice's card naming step k of change plan c.
func (w *work) planCard(card *store.NoticeCard, c store.ChangeRequest, k int) {
	card.ChangeID, card.ChangeStep, card.ChangeSteps = c.ID, k, c.StepCount()
	card.ChangeTitle = strings.Join(strings.Fields(c.Title), " ")
}
