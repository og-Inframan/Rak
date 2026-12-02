package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// The steps after the first in one run (docs/plans/builder-loop.md). A new
// project's builder application holds two agents: builder-<slug>, which
// builds step 1 (and a fix of it), and steps-<slug>, which builds the rest.
// Where the platform lets one run publish several pull requests and
// Config.StepsInOneRun is set, the steps after the first are one build of
// kind steps, one run of the steps agent. Its run publishes each task (a
// step, a change accepted meanwhile, a fix of a release that failed) as its
// own pull request, and asks RAK's MCP server for the next one
// (rak_next_task); while it builds the next, this build checks, merges,
// releases and tests the one it published, through the same stages as any
// build, and records the step live (taskLive) before the server answers it
// what comes next. The build's task fields are the state both read.
//
// A change's steps after its first are a steps build too, under the same
// conditions (stepsInOneRun): a change's steps run (store.Build.ChangeRun,
// queued by planStep as the change's step before goes live), whose tasks
// are the plan's steps from ChangeStep on, and the fixes of their releases.
// It builds no step of the spec, and ends once the plan's last step is live
// (or its next waits for credits): the work after the change is a build of
// its own, as after a change build.

// agentService is the agent the build runs: a project made before has one
// builder for everything; a new one's builder builds step 1 and a fix of it,
// and its steps agent every later step, change and fix.
func (w *work) agentService() string {
	if w.p.StepsServiceID == "" {
		return w.p.BuilderServiceID
	}
	switch {
	case w.b.Kind == store.BuildInitial:
		return w.p.BuilderServiceID
	case w.b.Kind == store.BuildFix && w.b.ChangeID == "" && stepOf(w.b) == 1:
		// Step 1 failed to release: it is the only step built, and its
		// builder mends it.
		return w.p.BuilderServiceID
	}
	return w.p.StepsServiceID
}

// builderServices is the builder application's agents among services: a new
// project's two, builder-<slug> and steps-<slug> (steps "" where it holds
// none), or a project's from before, builder alone.
func builderServices(services []inframan.Service, slug string) (builder, steps string) {
	for _, s := range services {
		if s.Type != "agent" {
			continue
		}
		switch s.Name {
		case template.BuilderAgent(slug):
			builder = s.ID
		case template.StepsAgent(slug):
			steps = s.ID
		}
	}
	if builder == "" {
		return builderService(services), ""
	}
	return builder, steps
}

// stepsInOneRun says the steps after the first are built in one run: RAK is
// set to (Config.StepsInOneRun), the project has a steps agent, not on the
// light builders, and the platform lets a run publish several pull requests.
//
// A light builder's run is held to a budget of about one step's work (the
// template's light shape, $0.60, where a light step's run costs about $0.45):
// one run of several steps would reach it partway through its second, which
// would then be built again from the start. A project on the light builders
// builds each later step in a run of its own; one whose plan cannot be read
// now too. The full and the Haiku builders' steps agent has $20 a run.
func (w *work) stepsInOneRun(ctx context.Context) bool {
	if !w.e.cfg.StepsInOneRun || w.p.StepsServiceID == "" {
		return false
	}
	plan, err := w.plan(ctx)
	if err != nil {
		w.e.cfg.Log.Warn("orchestrator: could not read the owner's plan to plan the steps in one run", "build", w.b.ID, "err", err)
		return false
	}
	if plan.Agents == plans.AgentsLite {
		return false
	}
	return w.platformTakesSeveralPRs(ctx)
}

// platformTakesSeveralPRs says the platform lists a run's pull requests,
// which it does from the release that opens a run's next pull request once
// the one before was merged: seen on any run this process read, or read
// now of this build's run. A run that cannot be read says no.
func (w *work) platformTakesSeveralPRs(ctx context.Context) bool {
	if w.e.severalPRs.Load() {
		return true
	}
	if w.b.RunID == "" {
		return false
	}
	if o, ok := w.e.infra.(runOwner); ok {
		o.RememberRun(w.b.RunID, w.agentService())
	}
	run, err := w.e.infra.AgentRun(ctx, w.b.RunID)
	if err != nil {
		w.e.cfg.Log.Warn("orchestrator: could not read whether the platform takes several pull requests a run", "build", w.b.ID, "err", err)
		return false
	}
	w.sawRun(run)
	return run.SeveralPRs
}

// sawRun keeps what a run's answer says of the platform.
func (w *work) sawRun(run inframan.Run) {
	if run.SeveralPRs {
		w.e.severalPRs.Store(true)
	}
}

// liveStep is the last step of the spec a build put live: a steps build's
// LiveThrough (the step before its first, where it put none), another's
// step.
func liveStep(b store.Build) int {
	if b.Kind == store.BuildSteps {
		return max(b.LiveThrough, b.FirstStep-1)
	}
	return stepOf(b)
}

// stepsSpan is "steps 2 to 4" of a steps build.
func stepsSpan(b store.Build, sp store.Spec) string {
	last := len(sp.Steps)
	if b.FirstStep >= last {
		return fmt.Sprintf("step %d", last)
	}
	return fmt.Sprintf("steps %d to %d", b.FirstStep, last)
}

// task is the steps build's current task as rak_next_task answers it.
func (w *work) task(ctx context.Context) (buildtask.Answer, error) {
	var spec *store.Spec
	if !w.b.ChangeRun() {
		sp, err := w.spec(ctx)
		if err != nil {
			return buildtask.Answer{}, err
		}
		spec = &sp
	}
	var change *store.ChangeRequest
	if id := w.b.TaskChangeID; id != "" || w.b.ChangeRun() {
		if id == "" {
			id = w.b.ChangeID
		}
		c, err := w.e.store.Change(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return buildtask.Answer{}, fail("The change request this build makes is gone.")
		}
		if err != nil {
			return buildtask.Answer{}, err
		}
		change = &c
	}
	// A project of several apps is told of them, as rak_next_task tells it.
	if _, err := w.projectApps(ctx); err != nil {
		return buildtask.Answer{}, err
	}
	return buildtask.OfBuild(w.b, spec, change).ForBackend(w.p.Backend).ForApps(buildtask.AppsOf(w.p)), nil
}

// stepsRunInput is what a steps build's run is asked: the steps it builds,
// and its first task. A change's steps run's are the steps of the change's
// plan from the one it is at.
func (w *work) stepsRunInput(ctx context.Context) (string, error) {
	t, err := w.task(ctx)
	if err != nil {
		return "", err
	}
	const each = ", one task at a time, each its own pull request: once you open one, call rak_next_task with it for the next. " +
		"Your first task:\n\n"
	if w.b.ChangeRun() {
		c, err := w.changeOf(ctx)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("This run builds %s of a change the owner asked for, %q"+each+"%s",
			changeSpan(*c, store.StepOfChange(w.b)), buildtask.ChangeTitle(*c), t.Input()), nil
	}
	sp, err := w.spec(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("This run builds %s of the app"+each+"%s", stepsSpan(w.b, sp), t.Input()), nil
}

// taskWords is the steps build's task in a few words, for its events.
func (w *work) taskWords(ctx context.Context) (string, error) {
	if w.b.ChangeRun() {
		c, err := w.changeOf(ctx)
		if err != nil {
			return "", err
		}
		words := planStepWords(*c, store.StepOfChange(w.b))
		if w.b.Task == store.TaskFix {
			return "the fix of " + words, nil
		}
		return words, nil
	}
	switch w.b.Task {
	case store.TaskChange:
		return "the change", nil
	case store.TaskFix:
		if w.b.TaskChangeID != "" {
			return "the fix of the change", nil
		}
	}
	sp, err := w.buildSpec(ctx)
	if err != nil || sp == nil {
		return fmt.Sprintf("step %d", w.b.Step), err
	}
	name := stepName(*sp, w.b.Step)
	if name == "" {
		name = fmt.Sprintf("step %d", w.b.Step)
	}
	if w.b.Task == store.TaskFix {
		return "the fix of " + name, nil
	}
	return name, nil
}

// runSteps follows the steps build's run: each pull request it opens goes
// through the stages after the run (pull_request, merge, release, smoke),
// which bring the build back here, the run still going, for the next. Once
// the run has ended and nothing it published is left, the build is done, or
// ends with work left (a new build goes on with it), or the run is tried
// again (one that put nothing live), as a run that opened nothing is.
func (w *work) runSteps(ctx context.Context) error {
	for {
		if w.b.RunID == "" {
			if w.b.Task == "" {
				return w.advance(ctx, store.StageDone)
			}
			if err := w.startRun(ctx); err != nil {
				return err
			}
		}
		if o, ok := w.e.infra.(runOwner); ok {
			o.RememberRun(w.b.RunID, w.agentService())
		}
		run, pr, err := w.watchRun(ctx)
		if err != nil {
			return err
		}
		if pr != nil {
			w.b.PRNumber, w.b.PRURL, w.b.MergedSHA, w.b.Revision = pr.Number, pr.URL, "", 0
			words, err := w.taskWords(ctx)
			if err != nil {
				return err
			}
			if err := w.event(ctx, "The builder opened pull request #%d: %s.", pr.Number, words); err != nil {
				return err
			}
			return w.advance(ctx, store.StagePullRequest)
		}
		if w.taskSaidNone() {
			if err := w.taskUnchanged(ctx); err != nil {
				return err
			}
			continue
		}
		// The run has ended, and nothing it published is left to put live.
		w.b.CostMicros += run.CostMicros
		if err := w.chargeRun(ctx, run); err != nil {
			return err
		}
		if w.b.Task == "" {
			w.b.RunID = ""
			return w.advance(ctx, store.StageDone)
		}
		if pr := newPullRequest(run, w.b.LastPR); pr != nil && pr.Unfinished() {
			// What the run had of its task when it ended is left in its
			// pull request, unmerged: the task is built again.
			words, err := w.taskWords(ctx)
			if err != nil {
				return err
			}
			if err := w.eventOnce(ctx, fmt.Sprintf("The builder's run ended before it finished %s: what it had is in pull request #%d, "+
				"which RAK does not merge, so the task is built again.", words, pr.Number)); err != nil {
				return err
			}
		}
		why := runEnding(run)
		if w.b.Task == store.TaskFix {
			// The release of its last pull request failed, and the run ended
			// before it published the fix: a fix build mends it, as one that
			// fails after a run of one task ends.
			return w.fixAfterRun(ctx, why)
		}
		if w.b.TasksLive > 0 {
			return w.endWithWorkLeft(ctx, why)
		}
		if w.b.Attempt >= 2 {
			words, err := w.taskWords(ctx)
			if err != nil {
				return err
			}
			return fail("The builder could not finish %s: %s", words, sentence(why))
		}
		if err := w.event(ctx, "%s%s%s", retryPrefix, sentence(why), retrySuffix); err != nil {
			return err
		}
		w.b.Attempt++
		// A new run is given the task afresh: what the last said it
		// published is not this one's.
		w.b.RunID, w.b.TaskSeq = "", w.b.TaskSeq+1
		w.offset, w.pending = 0, ""
		if err := w.write(ctx); err != nil {
			return err
		}
	}
}

// watchRun follows the run until it has published its task's pull request,
// or ends; pr is nil where it ended with none left.
//
// A pull request of the run's is its task's once the builder has said so
// (rak_next_task's published, for the task it is at: that one, open, and no
// other of the run's), or once the run has
// ended: a pull request it left open while it was given its next task (a
// commit after its last was merged opens a new one) is not taken for the
// next task's before the builder has built it. Nor is one that holds
// unfinished work (Inframan's partial publish, as a run nears its time,
// budget or turns, or is stopped), whoever says it is the task's: RAK never
// merges half a task. A later publish that is not partial finishes it, and
// it is taken then; a run that ends with it unfinished ends with its task
// not done (runSteps).
func (w *work) watchRun(ctx context.Context) (inframan.Run, *inframan.PullRequest, error) {
	failed := 0
	for {
		run, err := w.e.infra.AgentRun(ctx, w.b.RunID)
		switch {
		case err != nil && permanent(err):
			return inframan.Run{}, nil, fail("Inframan could not read the builder's run: %s.", cause(err))
		case err != nil:
			if lerr := readFailed(&failed, err); lerr != nil {
				return inframan.Run{}, nil, lerr
			}
		default:
			failed = 0
			w.sawRun(run)
			w.keepRunPRs(ctx, run)
			if err := w.progress(ctx); err != nil {
				return inframan.Run{}, nil, err
			}
			said, err := w.publishedTask(ctx)
			if err != nil {
				return inframan.Run{}, nil, err
			}
			if w.taskSaidNone() {
				// The builder said the task needed no change: runSteps
				// moves it on.
				return run, nil, nil
			}
			if pr := taskPullRequest(run, w.b.LastPR, w.b.PublishedPR, said); pr != nil && !pr.Unfinished() {
				return run, pr, nil
			}
			if run.Status.Finished() {
				return run, nil, nil
			}
		}
		if err := w.watch(ctx); err != nil {
			return inframan.Run{}, nil, err
		}
	}
}

// publishedTask says the builder has said it published the build's task:
// what RAK's MCP server keeps (store.PublishTask, store.PublishNone), read
// again.
func (w *work) publishedTask(ctx context.Context) (bool, error) {
	got, err := w.e.store.Build(ctx, w.b.ID)
	if err != nil {
		return false, err
	}
	w.b.PublishedPR, w.b.PublishedSeq, w.b.PublishedNone = got.PublishedPR, got.PublishedSeq, got.PublishedNone
	return w.b.PublishedSeq == w.b.TaskSeq && w.b.PublishedPR > w.b.LastPR, nil
}

// taskSaidNone says the builder has said the build's task, as it is now,
// needed no change (as publishedTask last read it).
func (w *work) taskSaidNone() bool {
	return w.b.Task != "" && w.b.Task != store.TaskFix && w.b.PublishedSeq == w.b.TaskSeq && w.b.PublishedNone != ""
}

// taskUnchanged moves the steps build's task on as the builder said it
// needed no change (rak_next_task's published.none): a step the app has
// already is counted live, a change done. Nothing new went live, so the
// customer is told nothing; the run is given its next task as taskLive
// gives it, and the project reads live once it has none.
func (w *work) taskUnchanged(ctx context.Context) error {
	if w.b.ChangeRun() {
		return w.planTaskUnchanged(ctx)
	}
	sp, err := w.spec(ctx)
	if err != nil {
		return err
	}
	words, err := w.taskWords(ctx)
	if err != nil {
		return err
	}
	if w.changes() {
		if err := w.e.store.MarkChangeDone(ctx, w.b.TaskChangeID); err != nil {
			return err
		}
	} else {
		w.b.LiveThrough = max(w.b.LiveThrough, w.b.Step)
	}
	next, changeID, err := w.nextTask(ctx, sp)
	if err != nil {
		return err
	}
	if err := w.toolsBeforeTask(ctx, next); err != nil {
		return err
	}
	if err := w.event(ctx, noneWords, words, sentence(w.b.PublishedNone)); err != nil {
		return err
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		p.Error, p.Status = "", store.ProjectChanging
		if next == "" {
			p.Status = store.ProjectLive
		}
	}); err != nil {
		return err
	}
	w.b.TasksLive++ // counted as done: the run's work is not lost if it ends
	w.b.RunFixes, w.b.TaskError, w.b.Task, w.b.TaskChangeID = 0, "", next, changeID
	w.b.Step = min(w.b.LiveThrough+1, len(sp.Steps))
	w.b.TaskSeq++
	return w.write(ctx)
}

// newPullRequest is the run's oldest pull request after last, the last one
// handled: each task's is one, opened in turn.
func newPullRequest(run inframan.Run, last int) *inframan.PullRequest {
	prs := run.PullRequests
	if len(prs) == 0 && run.PullRequest != nil {
		prs = []inframan.PullRequest{*run.PullRequest}
	}
	var pick *inframan.PullRequest
	for i := range prs {
		if pr := prs[i]; pr.Number > last && (pick == nil || pr.Number < pick.Number) {
			pick = &prs[i]
		}
	}
	return pick
}

// nextTask is what the steps build's run does after the task that went
// live: a change of one step accepted meanwhile, else the step after the
// last live, where it is built (builtSteps), else nothing. A change of
// several steps is no task of the run: it waits, and its steps are change
// builds of their own once the run ends (nextBuild). A step that
// needs a server the app does not have yet is not the run's: the run ends,
// and the next build gives the app its server before its own run builds the
// step (declareServer), so the checkout it builds on has it. Nor is a task
// its owner's credits do not cover (creditsForNextTask): the run ends, and
// the next build starts it once they are there, as a run of its own did.
func (w *work) nextTask(ctx context.Context, sp store.Spec) (store.BuildTask, string, error) {
	// An image the owner gave meanwhile is put on the repository's main
	// branch, which the next task's pull request is opened on (assets.go).
	if err := w.commitAssets(ctx); err != nil {
		if ctx.Err() != nil {
			return "", "", err
		}
		w.e.cfg.Log.Warn("orchestrator: the owner's images were not put in the repository before the next task", "build", w.b.ID, "err", err)
	}
	c, err := w.e.store.NextAcceptedChange(ctx, w.b.ProjectID)
	switch {
	case err == nil && c.StepCount() == 1:
		return w.ifCredits(ctx, store.TaskChange, c.ID, "The change the owner accepted")
	case err != nil && !errors.Is(err, store.ErrNotFound):
		return "", "", err
	}
	built, err := w.builtSteps(ctx, sp)
	if err != nil || w.b.LiveThrough >= built {
		return "", "", err
	}
	wanted, err := w.serverWanted(ctx, sp, w.b.LiveThrough+1)
	if err != nil {
		return "", "", err
	}
	if wanted {
		return "", "", w.eventOnce(ctx, fmt.Sprintf("%s needs the app's server: RAK gives the app one before a new run builds it.",
			w.stepWords(sp, w.b.LiveThrough+1)))
	}
	return w.ifCredits(ctx, store.TaskStep, "", w.stepWords(sp, w.b.LiveThrough+1))
}

// ifCredits is task (of changeID, for a change), what says it, where its
// owner's credits cover it; else no task, as the run's next, and why.
func (w *work) ifCredits(ctx context.Context, task store.BuildTask, changeID, what string) (store.BuildTask, string, error) {
	short, err := w.creditsForNextTask(ctx)
	if err != nil || short == "" {
		return task, changeID, err
	}
	return "", "", w.eventOnce(ctx, fmt.Sprintf("%s waits for credits: %s. RAK ends this run here, and a new run starts it once they are there.",
		what, short))
}

// taskLive records the steps build's task live, its release out and the
// app answering: the customer told (taskLiveNotice, in a notice of its own,
// kept once by the task's key), and the run given its next task, which
// rak_next_task answers it. The project reads changing while the run has a
// task, and live once it has none.
func (w *work) taskLive(ctx context.Context) error {
	app, err := w.application(ctx, w.p.AppID)
	if err != nil {
		return err
	}
	live := w.p.LiveURL
	if host := webHost(app); host != "" {
		live = "https://" + host
	}
	// Each of the project's apps' address too, as the release gave it, before
	// the customer is told.
	w.recordAppURLs(ctx, app)
	if w.b.ChangeRun() {
		return w.planTaskLive(ctx, live)
	}
	sp, err := w.spec(ctx)
	if err != nil {
		return err
	}
	total := len(sp.Steps)
	var logged string
	if w.changes() {
		// A change, or the fix of one: the change is live.
		if err := w.e.store.MarkChangeDone(ctx, w.b.TaskChangeID); err != nil {
			return err
		}
		logged = fmt.Sprintf("The change is live at %s.", live)
	} else {
		w.b.LiveThrough = max(w.b.LiveThrough, w.b.Step)
		name := stepName(sp, w.b.Step)
		if name == "" {
			name = fmt.Sprintf("step %d", w.b.Step)
		}
		logged = upperFirst(name) + ", is live at " + live + "."
	}
	next, changeID, err := w.nextTask(ctx, sp)
	if err != nil {
		return err
	}
	if err := w.toolsBeforeTask(ctx, next); err != nil {
		return err
	}
	var change *store.ChangeRequest
	if next == store.TaskChange {
		c, err := w.e.store.Change(ctx, changeID)
		if err != nil {
			return err
		}
		change = &c
		if strings.TrimSpace(c.BugReport) != "" {
			// The bug it fixes is investigated first: rak_next_task gives
			// the run the change with what RAK's investigator found.
			if _, _, err := w.queueInvestigation(ctx, c); err != nil {
				return err
			}
		}
	}
	nextStep := min(w.b.LiveThrough+1, total)
	notice, err := w.taskLiveNotice(ctx, live, next, nextStep, change, 1)
	if err != nil {
		return err
	}
	if notice != nil {
		// Kept before the task moves on: a write that fails leaves the build
		// at its smoke stage, which tells it again, once, by its key.
		if _, _, err := w.e.store.AddNotice(ctx, *notice); err != nil {
			return err
		}
	}
	if err := w.event(ctx, "%s", logged); err != nil {
		return err
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		p.LiveURL, p.Error, p.Status = live, "", store.ProjectChanging
		if next == "" {
			// Nothing left for the run: it ends with its summary.
			p.Status = store.ProjectLive
		}
	}); err != nil {
		return err
	}
	// What went live, kept as a version before its merge is let go of.
	if err := w.recordVersion(ctx); err != nil {
		return err
	}
	// The task's end and the next task, in one write: rak_next_task answers
	// from it.
	w.b.TasksLive++
	w.b.LastPR, w.b.PRNumber, w.b.PRURL, w.b.MergedSHA, w.b.Revision = w.b.PRNumber, 0, "", "", 0
	w.b.RunFixes, w.b.TaskError, w.b.Task, w.b.TaskChangeID = 0, "", next, changeID
	w.b.Step = nextStep
	w.b.TaskSeq++
	return w.advance(ctx, store.StageRun)
}

// stepsReleaseFailed is a steps build's task whose release failed: while its
// run goes on and its fixes are not spent, the run is given the fix as its
// next task; once the run has ended, the build ends and a fix build is
// queued, as for any build.
func (w *work) stepsReleaseFailed(ctx context.Context, revision int, why, text string) error {
	if w.b.RunFixes >= w.e.cfg.Fixes {
		if why != "" {
			return fail("The app's release %d failed, and RAK's %d fixes did not mend it: %s", revision, w.b.RunFixes, sentence(why))
		}
		return fail("The app's release %d failed, and RAK's %d fixes did not mend it.", revision, w.b.RunFixes)
	}
	running := false
	run, err := w.e.infra.AgentRun(ctx, w.b.RunID)
	switch {
	case err == nil:
		running = !run.Status.Finished()
	case !permanent(err):
		// Whether the run goes on decides who fixes it: the build is left
		// for the next claim, which reads the release again.
		return err
	}
	words, err := w.taskWords(ctx)
	if err != nil {
		return err
	}
	msg := fmt.Sprintf("Release %d failed.", revision)
	if why != "" {
		msg = fmt.Sprintf("Release %d failed: %s", revision, sentence(why))
	}
	if running {
		// A fix is a task of the run as any is: one its owner's credits do
		// not cover is a fix build's, which waits for them.
		short, err := w.creditsForNextTask(ctx)
		if err != nil {
			return err
		}
		if short != "" {
			msg += fmt.Sprintf(" Its fix waits for credits: %s.", short)
			running = false
		}
	}
	if !running {
		return w.queueFix(ctx, revision, msg, strings.TrimSpace(text))
	}
	if err := w.toolsBeforeTask(ctx, store.TaskFix); err != nil {
		return err
	}
	msg += fmt.Sprintf(" RAK asked the builder's run to fix %s (fix %d of %d).", strings.TrimPrefix(words, "the fix of "), w.b.RunFixes+1, w.e.cfg.Fixes)
	if err := w.event(ctx, "%s", msg); err != nil {
		return err
	}
	failure := strings.TrimSpace(text)
	if failure == "" {
		failure = fmt.Sprintf("Release %d failed, and Inframan said nothing of why.", revision)
	}
	w.b.Task, w.b.TaskError = store.TaskFix, failure
	w.b.RunFixes++
	w.b.TaskSeq++
	w.b.LastPR, w.b.PRNumber, w.b.PRURL, w.b.MergedSHA = w.b.PRNumber, 0, "", ""
	return w.advance(ctx, store.StageRun)
}

// fixAfterRun ends a steps build whose run ended with a fix to make (a
// release failed, and the run had not published its fix), and queues the
// fix build: the fix the run was given and never made is not counted.
func (w *work) fixAfterRun(ctx context.Context, why string) error {
	w.b.RunFixes = max(0, w.b.RunFixes-1)
	msg := fmt.Sprintf("The builder's run ended before it fixed release %d (%s).", w.b.Revision, strings.TrimSuffix(why, "."))
	if w.b.Revision == 0 {
		msg = fmt.Sprintf("The builder's run ended before it fixed the release (%s).", strings.TrimSuffix(why, "."))
	}
	w.b.RunID = ""
	// The failure the run was given to fix, its TaskError, is the fix
	// build's (fixInput).
	return w.queueFix(ctx, w.b.Revision, msg, "")
}

// endWithWorkLeft ends a steps build whose run ended with work left, having
// put something live: the build has succeeded as far as it went, and a new
// build goes on from the next step not live (the change it was making, if
// it was making one, runs first).
func (w *work) endWithWorkLeft(ctx context.Context, why string) error {
	words, err := w.taskWords(ctx)
	if err != nil {
		return err
	}
	if err := w.event(ctx, "The builder's run ended (%s) before %s: RAK goes on from there in a new run.", strings.TrimSuffix(why, "."), words); err != nil {
		return err
	}
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildSucceeded, "", &t
	announced := w.b // what the customer was told comes next
	w.b.RunID = ""
	// A change's steps run goes on from the plan's step it was at; any other
	// from the next step not live, a change it was making first.
	next, err := w.planNext(ctx)
	if err == nil && next == nil {
		next, err = w.nextBuild(ctx)
	}
	if err != nil {
		return err
	}
	notice := &noticeDraft{quiet: true, announced: func(made store.Build) bool {
		switch {
		case made.Kind == store.BuildChange || made.ChangeRun():
			return announced.Task == store.TaskChange && made.ChangeID == announced.TaskChangeID &&
				store.StepOfChange(made) == store.StepOfChange(announced)
		case made.Kind == store.BuildSteps || made.Kind == store.BuildStep:
			return announced.Task != store.TaskChange && made.Step == announced.Step
		}
		return false
	}}
	notice.card = store.NoticeCard{BuildID: w.b.ID, BuildKind: w.b.Kind}
	notice.nextSpec, _ = w.nextSpecOf(ctx, next)
	if err := w.finish(ctx, next, notice); err != nil {
		return err
	}
	return errDone
}

// A change's steps run (store.Build.ChangeRun): its tasks are the steps of
// its change's plan, from ChangeStep on, each moved on as the one before
// goes live (planTaskLive) or needs no change (planTaskUnchanged).

// nextPlanTask is what a change's steps run does after step k of plan c went
// live: the plan's next step, where its owner's credits cover it
// (creditsForNextTask), else nothing. With nothing, the run ends with its
// summary: after the plan's last step, the work after it is a build of its
// own (nextBuild), as after a change build; a step short of credits is a new
// build's (planNext), which waits for them.
func (w *work) nextPlanTask(ctx context.Context, c store.ChangeRequest, k int) (store.BuildTask, string, error) {
	if c.Status != store.ChangeAccepted || k >= c.StepCount() {
		return "", "", nil
	}
	return w.ifCredits(ctx, store.TaskChange, c.ID, upperFirst(planStepName(c, k+1))+",")
}

// planTaskLive records the change's steps run's step live, its release out
// and the app answering at live: the customer told as a change build's step
// is told (taskLiveNotice), and the run given the plan's next step, which
// rak_next_task answers it. The change is done with its last step; the
// project reads changing while the run has a task, and live once it has
// none.
func (w *work) planTaskLive(ctx context.Context, live string) error {
	c, err := w.changeOf(ctx)
	if err != nil {
		return err
	}
	k := store.StepOfChange(w.b)
	if k >= c.StepCount() {
		if err := w.e.store.MarkChangeDone(ctx, c.ID); err != nil && !errors.Is(err, store.ErrConflict) {
			return err
		}
	}
	logged := fmt.Sprintf("The change is live at %s.", live)
	if many(c) {
		logged = fmt.Sprintf("%s, is live at %s.", planStepName(*c, k), live)
	}
	next, changeID, err := w.nextPlanTask(ctx, *c, k)
	if err != nil {
		return err
	}
	if err := w.toolsBeforeTask(ctx, next); err != nil {
		return err
	}
	var change *store.ChangeRequest
	if next != "" {
		change = c
		if err := w.writeChanges(ctx); err != nil {
			return err
		}
	}
	notice, err := w.taskLiveNotice(ctx, live, next, 0, change, k+1)
	if err != nil {
		return err
	}
	if notice != nil {
		// Kept before the task moves on: a write that fails leaves the build
		// at its smoke stage, which tells it again, once, by its key.
		if _, _, err := w.e.store.AddNotice(ctx, *notice); err != nil {
			return err
		}
	}
	if err := w.event(ctx, "%s", logged); err != nil {
		return err
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		p.LiveURL, p.Error, p.Status = live, "", store.ProjectChanging
		if next == "" {
			p.Status = store.ProjectLive
		}
	}); err != nil {
		return err
	}
	// What went live, kept as a version before its merge is let go of.
	if err := w.recordVersion(ctx); err != nil {
		return err
	}
	// The step's end and the next task, in one write: rak_next_task answers
	// from it.
	w.b.TasksLive++
	w.b.LastPR, w.b.PRNumber, w.b.PRURL, w.b.MergedSHA, w.b.Revision = w.b.PRNumber, 0, "", "", 0
	w.moveToPlanStep(next, changeID, k)
	return w.advance(ctx, store.StageRun)
}

// planTaskUnchanged moves the change's steps run on as the builder said its
// step needed no change (rak_next_task's published.none): the step counted
// live, the change done with its last. Nothing new went live, so the
// customer is told nothing; the run is given the plan's next step as
// planTaskLive gives it.
func (w *work) planTaskUnchanged(ctx context.Context) error {
	c, err := w.changeOf(ctx)
	if err != nil {
		return err
	}
	words, err := w.taskWords(ctx)
	if err != nil {
		return err
	}
	k := store.StepOfChange(w.b)
	if k >= c.StepCount() {
		if err := w.e.store.MarkChangeDone(ctx, c.ID); err != nil && !errors.Is(err, store.ErrConflict) {
			return err
		}
	}
	next, changeID, err := w.nextPlanTask(ctx, *c, k)
	if err != nil {
		return err
	}
	if err := w.toolsBeforeTask(ctx, next); err != nil {
		return err
	}
	if next != "" {
		if err := w.writeChanges(ctx); err != nil {
			return err
		}
	}
	if err := w.event(ctx, noneWords, words, sentence(w.b.PublishedNone)); err != nil {
		return err
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		p.Error, p.Status = "", store.ProjectChanging
		if next == "" {
			p.Status = store.ProjectLive
		}
	}); err != nil {
		return err
	}
	w.b.TasksLive++ // counted as done: the run's work is not lost if it ends
	w.moveToPlanStep(next, changeID, k)
	return w.write(ctx)
}

// moveToPlanStep gives the change's steps run its next task after step k
// (next, of changeID; "" for none): the plan's step after it, or none, its
// ChangeStep left at k, the last it put live.
func (w *work) moveToPlanStep(next store.BuildTask, changeID string, k int) {
	w.b.RunFixes, w.b.TaskError, w.b.Task, w.b.TaskChangeID = 0, "", next, changeID
	if next != "" {
		w.b.ChangeStep = k + 1
	}
	w.b.TaskSeq++
}

// writeChanges writes CHANGES.md again before the change's steps run moves
// on to plan c's next step, as the build of each step writes it before its
// run: an amendment since lists the steps the plan has now, and a file the
// same is no commit (PutFiles). One GitHub refuses is said, the run going
// on: the file is the owner's record, and nothing builds from it.
func (w *work) writeChanges(ctx context.Context) error {
	files, message, err := w.changesFile(ctx)
	if err != nil {
		return err
	}
	refused, err := w.try(ctx, func() error {
		_, err := w.e.github.PutFiles(ctx, w.p.RepoFullName, w.e.cfg.Branch, files, message)
		return err
	})
	if err != nil {
		return err
	}
	if refused != nil {
		return w.eventOnce(ctx, fmt.Sprintf("RAK could not write the change request to CHANGES.md: %s.", cause(refused)))
	}
	return nil
}

// keepRunPRs keeps the run's pull requests as Inframan lists them now, for
// RAK's MCP server to check one the builder reports against before it keeps
// the report (store.RunPRStore): it has no way to Inframan of its own. They
// are written only as they change; a write that fails is logged, and made
// again at the next read of the run, the report waiting for it meanwhile.
func (w *work) keepRunPRs(ctx context.Context, run inframan.Run) {
	keep, ok := w.e.store.(store.RunPRStore)
	if !ok || w.b.RunID == "" {
		return
	}
	prs := run.PullRequests
	if len(prs) == 0 && run.PullRequest != nil {
		prs = []inframan.PullRequest{*run.PullRequest}
	}
	list := make([]store.RunPR, 0, len(prs))
	for _, pr := range prs {
		list = append(list, store.RunPR{Number: pr.Number, Branch: pr.Branch, State: pr.State, Unfinished: pr.Unfinished()})
	}
	seen := fmt.Sprintf("%s %v", w.b.RunID, list)
	if seen == w.keptPRs {
		return
	}
	if err := keep.KeepRunPRs(ctx, w.b.RunID, list); err != nil {
		w.e.cfg.Log.Warn("orchestrator: the run's pull requests could not be kept", "build", w.b.ID, "run", w.b.RunID, "err", err)
		return
	}
	w.keptPRs = seen
}

// taskPullRequest is the run's pull request of its task: the one the builder
// reported (said, rak_next_task's published.pr) where the run has it open,
// and never another of its, which a run may have left open; else, once the
// run has ended, its oldest after the last handled (newPullRequest).
func taskPullRequest(run inframan.Run, last, reported int, said bool) *inframan.PullRequest {
	if said {
		if pr := runPullRequest(run, reported); pr != nil && pr.Number > last && openState(pr.State) {
			return pr
		}
	}
	if run.Status.Finished() {
		return newPullRequest(run, last)
	}
	return nil
}

// runPullRequest is the run's pull request number n, nil where it has none.
func runPullRequest(run inframan.Run, n int) *inframan.PullRequest {
	prs := run.PullRequests
	if len(prs) == 0 && run.PullRequest != nil {
		prs = []inframan.PullRequest{*run.PullRequest}
	}
	for i := range prs {
		if prs[i].Number == n {
			return &prs[i]
		}
	}
	return nil
}

// openState says a pull request's state is open, or not said.
func openState(state string) bool { return state == "" || state == "open" }
