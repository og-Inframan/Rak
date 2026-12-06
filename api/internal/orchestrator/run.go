package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// renderTemplate is the files a project's repository starts with, in its
// owner's plan's shape.
var renderTemplate = template.RenderShape

// RunFinder is a Platform that finds a run of an agent by a line of its
// input. A build's run input ends with a line naming the build and the
// attempt (runMarker), so a build resumed after its process stopped between
// starting a run and recording it finds that run rather than starting a
// second. The SDK's Platform is one; without it the run is started again.
type RunFinder interface {
	FindRun(ctx context.Context, serviceID, marker string) (inframan.Run, bool, error)
}

// runOwner is a Platform told whose agent a run is: Inframan's run routes
// name the agent, and Platform's methods name the run alone.
type runOwner interface {
	RememberRun(runID, serviceID string)
}

// runMarker is the line a run's input ends with.
func runMarker(buildID string, attempt int) string {
	return fmt.Sprintf("(RAK build %s, run %d.)", buildID, attempt)
}

// The words a first run's ending is kept in, for the second's input.
const (
	retryPrefix = "The builder's run ended without a pull request: "
	retrySuffix = " RAK runs it once more."
)

func (w *work) what(ctx context.Context) string {
	switch w.b.Kind {
	case store.BuildChange:
		if c, err := w.changeOf(ctx); err == nil && many(c) {
			return fmt.Sprintf("step %d of %d of the change", store.StepOfChange(w.b), c.StepCount())
		}
		return "the change"
	case store.BuildFix:
		return "the fix"
	case store.BuildSteps:
		if c, err := w.changeOf(ctx); err == nil && c != nil {
			return planStepWords(*c, store.StepOfChange(w.b))
		}
		return fmt.Sprintf("step %d", stepOf(w.b))
	case store.BuildStep:
		return fmt.Sprintf("step %d", stepOf(w.b))
	case store.BuildMoveToEngine:
		return "the move"
	case store.BuildWalkthrough:
		return "the walkthrough"
	}
	return "the app"
}

func (w *work) runStage(ctx context.Context) error {
	if w.b.Kind == store.BuildSteps {
		return w.runSteps(ctx)
	}
	if w.moving() && w.b.RunID == "" && w.b.Attempt == 1 && w.b.PRNumber == 0 {
		// A move started again after RAK's checks refused the last one's
		// pull request, still open: that pull request is checked again
		// rather than the move built again from the start.
		if n, url, ok := w.refusedMovePR(ctx); ok {
			w.b.PRNumber, w.b.PRURL = n, url
			if err := w.event(ctx, "RAK checks the move's pull request #%d again, which its checks refused before: the builder does not run again.", n); err != nil {
				return err
			}
			return w.advance(ctx, store.StagePullRequest)
		}
	}
	for {
		if w.b.RunID == "" {
			if err := w.startRun(ctx); err != nil {
				return err
			}
		}
		if o, ok := w.e.infra.(runOwner); ok {
			o.RememberRun(w.b.RunID, w.agentService())
		}
		run, err := w.followRun(ctx)
		if err != nil {
			return err
		}
		w.b.CostMicros += run.CostMicros
		// Charged before anything else is written of it: a charge that
		// cannot be made now leaves the build at its run, which the next
		// claim follows to its end again, and charges once.
		if err := w.chargeRun(ctx, run); err != nil {
			return err
		}
		if run.Status == inframan.RunSucceeded && run.PullRequest != nil && run.PullRequest.Number > 0 {
			w.b.PRNumber, w.b.PRURL = run.PullRequest.Number, run.PullRequest.URL
			if err := w.event(ctx, "The builder opened pull request #%d.", w.b.PRNumber); err != nil {
				return err
			}
			return w.advance(ctx, store.StagePullRequest)
		}
		none, err := w.reportedNone(ctx)
		if err != nil {
			return err
		}
		if none != "" && w.moving() {
			// The builder stopped the move: the engine cannot say
			// something the Go code does.
			return w.moveStopped(ctx, none, run)
		}
		if none != "" {
			check := w.checkUnchangedAcceptance
			if fixOfCheck(w.b) {
				// The checker's issues were not the app's, or are fixed
				// already: checked again, a round as a fix is.
				check = w.checkFixNone
			}
			if handled, err := check(ctx); handled || err != nil {
				return err
			}
			// The builder said the task needed no change (rak_next_task's
			// published.none): the build is done, the app as it was.
			if err := w.event(ctx, noneWords, w.what(ctx), sentence(none)); err != nil {
				return err
			}
			return w.advance(ctx, store.StageDone)
		}
		why := runEnding(run)
		if w.b.Attempt >= 2 {
			return fail("The builder could not finish %s: %s", w.what(ctx), sentence(why))
		}
		if err := w.event(ctx, "%s%s%s", retryPrefix, sentence(why), retrySuffix); err != nil {
			return err
		}
		w.b.Attempt++
		w.b.RunID = ""
		w.offset, w.pending = 0, ""
		if err := w.write(ctx); err != nil {
			return err
		}
	}
}

// noneWords is the event of a task (its words, then the builder's why) that
// needed no change.
const noneWords = "The builder opened no pull request for %s, as it needed no change: %s"

// reportedNone is the builder's word that the build's task, as its run has
// it now, needed no change (rak_next_task's published.none, kept by RAK's
// MCP server), read again; "" where it said none.
func (w *work) reportedNone(ctx context.Context) (string, error) {
	got, err := w.e.store.Build(ctx, w.b.ID)
	if err != nil {
		return "", err
	}
	w.b.PublishedPR, w.b.PublishedSeq, w.b.PublishedNone = got.PublishedPR, got.PublishedSeq, got.PublishedNone
	return w.b.ReportedNone(), nil
}

// runEnding is what ended a run that opened no pull request, in words.
func runEnding(r inframan.Run) string {
	if r.Status != inframan.RunSucceeded && strings.TrimSpace(r.Error) != "" {
		return strings.TrimSpace(r.Error)
	}
	switch r.Status {
	case inframan.RunSucceeded:
		return "it finished without opening a pull request"
	case inframan.RunTimedOut:
		return "it ran out of time"
	case inframan.RunBudgetReached:
		return "it reached its budget"
	case inframan.RunCancelled:
		return "it was stopped"
	case inframan.RunSkipped:
		return "it never started"
	}
	return "it failed"
}

// startRun starts the build's run, or finds the one it started already: the
// app given its server first, where the step needs one it does not have
// (declareServer), so the run's checkout has it. A run is started only
// while its owner has what the plan's builders need, which is asked before
// anything is written for the run; one started already is followed
// whatever is left.
func (w *work) startRun(ctx context.Context) error {
	marker := runMarker(w.b.ID, w.b.Attempt)
	finder, _ := w.e.infra.(RunFinder)
	agent := w.agentService()
	found, err := w.foundRun(ctx, finder, agent, marker)
	if err != nil || found {
		return err
	}
	// A change that fixes a reported bug: its investigation first, which
	// the run's input carries.
	if err := w.investigateReport(ctx); err != nil {
		return err
	}
	if err := w.creditsToRun(ctx); err != nil {
		return err
	}
	if err := w.declareServer(ctx); err != nil {
		return err
	}
	// The owner's images the planner made part of the app, in the
	// repository before the run's checkout (assets.go).
	if err := w.commitAssets(ctx); err != nil {
		return err
	}
	// The builders' tools of RAK's MCP server, as the template has them
	// now (builder_tools.go), released before the run starts.
	lacking, err := w.builderTools(ctx)
	if err != nil {
		return err
	}
	path, err := w.prepareAcceptance(ctx)
	if err != nil {
		return err
	}
	if path != "" {
		if err := w.creditsToRun(ctx); err != nil {
			return err
		}
	}
	input, err := w.runInput(ctx)
	if err != nil {
		return err
	}
	if path != "" {
		input = strings.TrimSpace(input) + "\n\n" + acceptanceInstructions(path)
	}
	if note := w.engineNote(input, lacking); note != "" {
		input = strings.TrimSpace(input) + "\n\n" + note
	}
	// Its task's id, and what to do first after a restart: Inframan begins a
	// run again from its input when its pod is replaced, and RAK may have
	// moved past the input's task (buildtask.RestartLine).
	input = strings.TrimSpace(input) + "\n\n" + buildtask.IDLine(buildtask.TaskID(w.b)) + " " + buildtask.RestartLine +
		"\n\n" + marker
	var run inframan.Run
	for i := 0; ; i++ {
		if i > 0 {
			if found, err := w.foundRun(ctx, finder, agent, marker); err != nil || found {
				return err
			}
		}
		run, err = w.e.infra.RunAgent(ctx, agent, input)
		if err == nil {
			break
		}
		if permanent(err) {
			return fail("Inframan would not start the builder: %s.", cause(err))
		}
		if i+1 >= tries || finder == nil || ctx.Err() != nil {
			return err
		}
		if err := w.wait(ctx); err != nil {
			return err
		}
	}
	w.b.RunID = run.ID
	if err := w.write(ctx); err != nil {
		return err
	}
	if err := w.creditsCame(ctx); err != nil {
		return err
	}
	again := ""
	if w.b.Attempt > 1 {
		again = ", once more"
	}
	switch w.b.Kind {
	case store.BuildChange:
		c, err := w.changeOf(ctx)
		if err != nil {
			return err
		}
		if many(c) {
			return w.event(ctx, "The builder is building %s%s.", lowerFirst(planStepName(*c, store.StepOfChange(w.b))), again)
		}
		return w.event(ctx, "The builder is making the change%s.", again)
	case store.BuildFix:
		return w.event(ctx, "The builder is fixing the release%s.", again)
	case store.BuildMoveToEngine:
		return w.event(ctx, "The builder is moving the app's backend onto rak-engine%s.", again)
	case store.BuildWalkthrough:
		return w.event(ctx, "The builder is making the app's walkthrough%s: every screen, with a picture.", again)
	case store.BuildSteps:
		words, err := w.taskWords(ctx)
		if err != nil {
			return err
		}
		if w.b.ChangeRun() {
			c, err := w.changeOf(ctx)
			if err != nil {
				return err
			}
			return w.event(ctx, "The builder is building %s of %s in one run%s, beginning with %s.",
				changeSpan(*c, store.StepOfChange(w.b)), buildtask.ChangeTitle(*c), again, words)
		}
		sp, err := w.spec(ctx)
		if err != nil {
			return err
		}
		return w.event(ctx, "The builder is building %s in one run%s, beginning with %s.", stepsSpan(w.b, sp), again, words)
	}
	sp, err := w.buildSpec(ctx)
	if err != nil {
		return err
	}
	if sp != nil {
		if name := stepName(*sp, stepOf(w.b)); name != "" {
			return w.event(ctx, "The builder is building %s%s.", name, again)
		}
	}
	return w.event(ctx, "The builder is writing the app%s.", again)
}

// foundRun records the run of the build's marker the platform finds, where
// it started one already; found is false where it finds none, or cannot
// look. Without knowing, a run is not started: it might be a second.
func (w *work) foundRun(ctx context.Context, finder RunFinder, agent, marker string) (found bool, err error) {
	if finder == nil {
		return false, nil
	}
	run, ok, err := finder.FindRun(ctx, agent, marker)
	if err != nil || !ok {
		return false, err
	}
	if w.b.Kind == store.BuildFix && w.b.TaskError == "" {
		// What rak_next_task answers the fix's run, as its input said it.
		text, err := w.fixInput(ctx)
		if err != nil {
			return false, err
		}
		w.b.TaskError = text
	}
	w.b.RunID = run.ID
	if err := w.write(ctx); err != nil {
		return true, err
	}
	return true, w.creditsCame(ctx)
}

// runInput is what the builder is asked: to build a step of the app SPEC.md
// describes (all of it, for a spec from before steps), to make the change
// requested, or to mend the release that failed; and, on a second try, what
// ended the first.
func (w *work) runInput(ctx context.Context) (string, error) {
	var input string
	switch w.b.Kind {
	case store.BuildSteps:
		text, err := w.stepsRunInput(ctx)
		if err != nil {
			return "", err
		}
		input = text
	case store.BuildChange:
		c, err := w.changeOf(ctx)
		if err != nil {
			return "", err
		}
		// The change itself, or the step of its plan this build builds.
		input = buildtask.ChangeInput(*c, store.StepOfChange(w.b))
		if w.p.Backend == store.BackendEngine {
			// Its pages at /admin, where the engine answers, moved.
			input = buildtask.WithEngineAdminLine(input)
		}
	case store.BuildFix:
		var text string
		var err error
		switch handed := strings.TrimSpace(w.b.TaskError); {
		case strings.HasPrefix(handed, buildtask.CheckIssuesLead):
			// What it fixes came with it: a step tried again carries the
			// checker's issues that stopped it.
			text, err = w.fixIntro(ctx, handed)
		case handed != "":
			text = handed // as its first attempt was given it
		default:
			text, err = w.fixInput(ctx)
		}
		if err != nil {
			return "", err
		}
		input = text
		// rak_next_task answers it too, from the build.
		w.b.TaskError = text
	case store.BuildMoveToEngine:
		text, err := w.moveInput(ctx)
		if err != nil {
			return "", err
		}
		input = text
	case store.BuildWalkthrough:
		// Its task names the project's apps itself.
		input = w.walkthroughInput()
	default:
		sp, err := w.spec(ctx)
		if err != nil {
			return "", err
		}
		if input, err = w.stepInputFor(ctx, sp, stepOf(w.b)); err != nil {
			return "", err
		}
	}
	if c, err := w.reportChange(ctx); err != nil {
		return "", err
	} else if c != nil {
		// What RAK's investigator found of the bug the change fixes.
		if report := w.reportOf(ctx, c.ID); report != "" {
			input = strings.TrimSpace(input) + "\n\n" + report
		}
	}
	if w.b.Kind != store.BuildSteps && w.b.Kind != store.BuildMoveToEngine && w.b.Kind != store.BuildWalkthrough {
		// What it builds in a project of several apps, which a steps build's
		// task says itself.
		section, err := w.appsSection(ctx)
		if err != nil {
			return "", err
		}
		input = withAppsSection(input, section, w.b.Kind == store.BuildFix)
	}
	if w.b.Kind != store.BuildMoveToEngine && w.b.Kind != store.BuildWalkthrough {
		// The owner's images in the repository (assets.go).
		input = withAssets(input, w.assetsSection(ctx))
	}
	if w.b.Attempt > 1 {
		events, err := w.e.store.BuildEvents(ctx, w.b.ID, 0)
		if err != nil {
			return "", err
		}
		why := ""
		for _, ev := range events {
			if s, ok := strings.CutPrefix(ev.Message, retryPrefix); ok {
				why = strings.TrimSuffix(s, retrySuffix)
			}
		}
		if why == "" {
			why = "it opened no pull request."
		}
		input += "\n\nYour last run ended without a pull request: " + why
	}
	return input, nil
}

// fixInput is the failure of the release this fix build mends: the release
// of the build before it.
func (w *work) fixInput(ctx context.Context) (string, error) {
	bs, err := w.before(ctx)
	if err != nil {
		return "", err
	}
	var prev *store.Build
	revision := 0
	if len(bs) > 0 {
		prev = &bs[len(bs)-1]
		revision = prev.Revision
	}
	if text := handedFailure(prev); text != "" {
		return w.fixIntro(ctx, text)
	}
	if revision == 0 {
		rels, err := w.e.infra.Releases(ctx, w.p.AppID)
		if err != nil {
			return "", err
		}
		for _, r := range rels {
			if r.Status == "failed" && r.Revision > revision {
				revision = r.Revision
			}
		}
	}
	if revision == 0 {
		return "", fail("RAK could not find the release this fix is for.")
	}
	var text string
	refused, err := w.try(ctx, func() error {
		var err error
		text, err = w.e.infra.ReleaseFailure(ctx, w.p.AppID, revision)
		return err
	})
	if err != nil {
		return "", err
	}
	if refused != nil || strings.TrimSpace(text) == "" {
		text = fmt.Sprintf("Release %d failed, and Inframan said nothing of why.", revision)
	}
	return w.fixIntro(ctx, text)
}

// handedFailure is the failure the build before handed its fix (its
// TaskError), where Inframan's record of its release is not it: a build
// that ended at the smoke stage, its release out and its app's server never
// ready, or its checker's issues (check.go); and a steps build whose run
// ended with a fix to make (fixAfterRun), the failure its run was given.
// "" for a release that failed, whose record says why.
func handedFailure(prev *store.Build) string {
	if prev == nil || strings.TrimSpace(prev.TaskError) == "" {
		return ""
	}
	switch {
	case prev.Stage == store.StageSmoke:
	case prev.Kind == store.BuildSteps && prev.Task == store.TaskFix && prev.Stage == store.StageRun:
	default:
		return ""
	}
	return strings.TrimSpace(prev.TaskError)
}

// fixIntro is a fix build's input: what it mends, and text, the failure.
func (w *work) fixIntro(ctx context.Context, text string) (string, error) {
	intro := "The release of your last change failed. Fix what made it fail, so it releases."
	sp, err := w.buildSpec(ctx)
	if err != nil {
		return "", err
	}
	c, err := w.changeOf(ctx)
	if err != nil {
		return "", err
	}
	if many(c) {
		k := store.StepOfChange(w.b)
		intro = fmt.Sprintf("You were building step %d of %d of the change %q, %s, and its release failed. Fix what made it "+
			"fail, so it releases; build nothing of the change's later steps.", k, c.StepCount(), buildtask.ChangeTitle(*c), stepTitleOf(*c, k))
	} else if sp != nil {
		if name := stepName(*sp, stepOf(w.b)); name != "" {
			intro = fmt.Sprintf("You were building %s, and its release failed. Fix what made it fail, so it releases; build nothing of the later steps.", name)
		}
	}
	if buildtask.IsCheckIssues(text) {
		// The release is live: RAK's checker found what is wrong in it.
		intro = "RAK's checker tried what you last built, live, and found the issues below. For each, reproduce it first " +
			"(against the engine in your run where it is the server's: `sh .rak/engine.sh start`), make the smallest fix, and " +
			"show the reproduction now passes. Fix only these; build nothing of the later steps. " + buildtask.CheckFixNoneLine
	}
	return intro + " " + buildtask.FixStart + "\n\n" + strings.TrimSpace(text), nil
}

// followRun waits for the build's run to end, turning its tool calls into
// the build's progress.
func (w *work) followRun(ctx context.Context) (inframan.Run, error) {
	failed := 0
	for {
		run, err := w.e.infra.AgentRun(ctx, w.b.RunID)
		switch {
		case err != nil && permanent(err):
			return inframan.Run{}, fail("Inframan could not read the builder's run: %s.", cause(err))
		case err != nil:
			if lerr := readFailed(&failed, err); lerr != nil {
				return inframan.Run{}, lerr
			}
		default:
			failed = 0
			w.sawRun(run)
			if err := w.progress(ctx); err != nil {
				return inframan.Run{}, err
			}
			if run.Status.Finished() {
				return run, nil
			}
			if why := w.walkthroughOverLimit(run); why != "" {
				// A walkthrough's run is held to a screenshot pass's limits.
				w.stopRun(ctx)
				return inframan.Run{}, fail("%s", why)
			}
		}
		if err := w.watch(ctx); err != nil {
			return inframan.Run{}, err
		}
	}
}

// watch waits a poll as wait does, reading the run's transcript every
// FeedEvery meanwhile, so the build's live feed keeps up with the builder:
// the run's state is still read once a poll. A store that keeps no feed
// waits the poll whole.
func (w *work) watch(ctx context.Context) error {
	poll, every := w.e.cfg.Poll, w.e.cfg.FeedEvery
	if _, feeds := w.e.store.(store.ActivityStore); !feeds || every <= 0 || every >= poll {
		return w.wait(ctx)
	}
	if w.now().Sub(w.lastWrite) >= w.e.cfg.Lease/4 {
		if err := w.write(ctx); err != nil {
			return err
		}
	}
	for slept := time.Duration(0); slept < poll; {
		d := min(every, poll-slept)
		if err := w.e.cfg.Sleep(ctx, d); err != nil {
			return err
		}
		if slept += d; slept < poll {
			if err := w.progress(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// progressPages is how many pages of a transcript one look reads.
const progressPages = 20

// progress reads the run's transcript on from where it was read to, and
// writes what the builder did meanwhile, in the customer's words (feed.go),
// as the build's live feed: a line for each meaningful thing, as it was
// done. A store that keeps no feed is written the newest line among the
// build's events, one every ProgressEvery at most. A transcript that cannot
// be read now is read on at the next look.
func (w *work) progress(ctx context.Context) error {
	acts, feeds := w.e.store.(store.ActivityStore)
	if w.feed == nil || w.feed.runID != w.b.RunID {
		f := newFeed(w.b.RunID)
		if feeds {
			// A build resumed by another process: what it wrote is not
			// written again.
			last, ok, err := acts.LastActivity(ctx, w.b.ID, w.b.RunID)
			if err != nil {
				return nil
			}
			if ok {
				f.since = last.Seq
			}
		}
		w.feed = f
	}
	step := stepOf(w.b)
	for page := 0; page < progressPages; page++ {
		events, next, err := w.e.infra.RunEvents(ctx, w.b.RunID, w.offset)
		if err != nil {
			break
		}
		for _, ev := range events {
			w.feed.see(ev, step)
		}
		moved := next > w.offset
		w.offset = next
		if !moved || len(events) == 0 {
			break
		}
	}
	lines := w.feed.take(w.now())
	if feeds {
		if len(lines) == 0 {
			return nil
		}
		return acts.AddActivity(ctx, w.b.ID, lines)
	}
	if n := len(lines); n > 0 {
		w.pending = lines[n-1].Words
		if lines[n-1].Done {
			w.pending += " ✓"
		}
	}
	if w.pending == "" {
		return nil
	}
	if !w.lastProgress.IsZero() && w.now().Sub(w.lastProgress) < w.e.cfg.ProgressEvery {
		return nil
	}
	if err := w.event(ctx, "%s", w.pending); err != nil {
		return err
	}
	w.lastProgress, w.pending = w.now(), ""
	return nil
}
