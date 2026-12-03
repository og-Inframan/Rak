package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	sdk "github.com/inframan-tech/inframan-go"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
	"github.com/og-inframan/rak/api/internal/template"
)

// work is one claimed build as this process advances it.
type work struct {
	e *Engine
	b store.Build
	p store.Project

	// lastWrite is when the build was last written, which renewed its lease.
	lastWrite time.Time
	// started is when this process found each waiting stage begun, by
	// stage (and, for a steps build, the stage's entry: each task's).
	started map[string]time.Time
	// offset is where the run's transcript was last read to; lastProgress
	// and pending are the newest progress line written and the one waiting
	// its turn.
	offset       int
	lastProgress time.Time
	pending      string
	// feed is the live feed of the run being followed (feed.go).
	feed *feed
	// moveLines are a move's checks of its rows, as its smoke stage found
	// them, for its report (move.go).
	moveLines []string
	// pendingBack is the going back a restore build commits now, which
	// CHANGES.md tells of before it is kept (restore.go).
	pendingBack *pendingBack
}

// failure is a build that cannot go on: its sentence is the customer's.
type failure struct{ sentence string }

func (f failure) Error() string { return f.sentence }

func fail(format string, args ...any) error { return failure{fmt.Sprintf(format, args...)} }

func (w *work) now() time.Time { return w.e.cfg.Now() }

func (w *work) run(ctx context.Context) error {
	if ended(w.b) {
		return nil
	}
	p, err := w.e.store.Project(ctx, w.b.ProjectID)
	if err != nil {
		return err
	}
	w.p = p
	if w.b.Status != store.BuildRunning || w.b.StartedAt == nil || w.b.Stage == "" || w.b.Attempt == 0 {
		w.b.Status = store.BuildRunning
		if w.b.StartedAt == nil {
			t := w.now()
			w.b.StartedAt = &t
		}
		if w.b.Stage == "" {
			w.b.Stage = store.StageRepo
		}
		if w.b.Attempt == 0 {
			w.b.Attempt = 1
		}
		if err := w.write(ctx); err != nil {
			return err
		}
	}
	if err := w.projectStarted(ctx); err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		switch w.b.Stage {
		case store.StageRepo:
			err = w.repo(ctx)
		case store.StageApp:
			err = w.app(ctx)
		case store.StageBuilder:
			err = w.builder(ctx)
		case store.StageGo:
			err = w.goStage(ctx)
		case store.StageRun:
			err = w.runStage(ctx)
		case store.StagePullRequest:
			err = w.pullRequest(ctx)
		case store.StageMerge:
			err = w.merge(ctx)
		case store.StageRelease:
			err = w.release(ctx)
		case store.StageSmoke:
			err = w.smoke(ctx)
		case store.StageDone:
			err = w.done(ctx)
		default:
			err = fail("RAK does not know the build's stage %q.", w.b.Stage)
		}
		var f failure
		var short outOfCredits
		switch {
		case errors.Is(err, errDone):
			return nil
		case errors.As(err, &short):
			return w.outOfCredits(ctx, short.sentence)
		case errors.As(err, &f):
			return w.fail(ctx, f.sentence)
		case err != nil:
			return err
		}
	}
}

// ended says the build has ended: nothing takes it again.
func ended(b store.Build) bool {
	return b.Status == store.BuildSucceeded || b.Status == store.BuildFailed || b.Status == store.BuildCancelled
}

// background says the build is a background build the customer has not
// built with yet: begun when a palette was chosen, it has no spec until Build
// with this design gives it one (store.QueueDesignBuild).
func (w *work) background() bool {
	return w.b.Kind == store.BuildInitial && w.b.SpecID == ""
}

// refreshSpec reads the spec a background build was given while this process
// held it: QueueDesignBuild writes it on the store's copy, which a write of
// this process's copy must not take away.
func (w *work) refreshSpec(ctx context.Context) error {
	if !w.background() {
		return nil
	}
	b, err := w.e.store.Build(ctx, w.b.ID)
	if err != nil {
		return err
	}
	w.b.SpecID = b.SpecID
	return nil
}

// write writes the build, which renews its lease.
func (w *work) write(ctx context.Context) error {
	if err := w.refreshSpec(ctx); err != nil {
		return err
	}
	if err := w.e.store.UpdateBuild(ctx, w.b); err != nil {
		return err
	}
	w.lastWrite = w.now()
	return nil
}

// advance records the build at its next stage, with what the last made.
func (w *work) advance(ctx context.Context, next store.BuildStage) error {
	w.b.Stage = next
	return w.write(ctx)
}

// event is a line of the build's progress, at its stage.
func (w *work) event(ctx context.Context, format string, args ...any) error {
	return w.e.store.AddBuildEvent(ctx, w.b.ID, w.b.Stage, fmt.Sprintf(format, args...))
}

// wait sleeps a poll, writing the build first where its lease wants it.
func (w *work) wait(ctx context.Context) error {
	if w.now().Sub(w.lastWrite) >= w.e.cfg.Lease/4 {
		if err := w.write(ctx); err != nil {
			return err
		}
	}
	return w.e.cfg.Sleep(ctx, w.e.cfg.Poll)
}

// stageStart is when the build's stage began: its first event at the stage,
// written by the process that began it, so a stage resumed elsewhere keeps
// its deadline. A stage with none begins now, with entry as its event. A
// steps build passes through the stages once a task, so its stage began at
// its first event of entry, which names the task's pull request.
func (w *work) stageStart(ctx context.Context, entry string) (time.Time, error) {
	return w.entryStart(ctx, entry, w.b.Kind == store.BuildSteps)
}

// entryStart is stageStart, the stage begun at its first event of entry
// where exact.
func (w *work) entryStart(ctx context.Context, entry string, exact bool) (time.Time, error) {
	key := string(w.b.Stage)
	if exact {
		key += "\x00" + entry
	}
	if t, ok := w.started[key]; ok {
		return t, nil
	}
	events, err := w.e.store.BuildEvents(ctx, w.b.ID, 0)
	if err != nil {
		return time.Time{}, err
	}
	for _, ev := range events {
		if ev.Stage == w.b.Stage && (!exact || ev.Message == entry) {
			w.started[key] = ev.At
			return ev.At, nil
		}
	}
	t := w.now()
	if err := w.event(ctx, "%s", entry); err != nil {
		return time.Time{}, err
	}
	w.started[key] = t
	return t, nil
}

// stageEntry is the entry of a waiting stage: words, and for a steps build
// the pull request of the task it waits for.
func (w *work) stageEntry(words string) string {
	if w.b.Kind == store.BuildSteps {
		return fmt.Sprintf("%s (pull request #%d).", strings.TrimSuffix(words, "."), w.b.PRNumber)
	}
	return words
}

// updateProject reads the project again, changes it and writes it: the web
// API writes projects too, and a write of an old copy would undo its own.
func (w *work) updateProject(ctx context.Context, change func(p *store.Project)) error {
	p, err := w.e.store.Project(ctx, w.b.ProjectID)
	if err != nil {
		return err
	}
	change(&p)
	if err := w.e.store.UpdateProject(ctx, p); err != nil {
		return err
	}
	w.p = p
	return nil
}

// builds is the project's builds, oldest first.
func (w *work) builds(ctx context.Context) ([]store.Build, error) {
	bs, err := w.e.store.BuildsOf(ctx, w.b.ProjectID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(bs, func(i, j int) bool { return bs[i].CreatedAt.Before(bs[j].CreatedAt) })
	return bs, nil
}

// before is the project's builds made before this one, oldest first.
func (w *work) before(ctx context.Context) ([]store.Build, error) {
	bs, err := w.builds(ctx)
	if err != nil {
		return nil, err
	}
	var out []store.Build
	for _, b := range bs {
		if b.ID == w.b.ID {
			break
		}
		out = append(out, b)
	}
	return out, nil
}

// firstBuild says no build of the project has succeeded before this one: its
// failure fails the project, where a later one's leaves it live.
func (w *work) firstBuild(ctx context.Context) (bool, error) {
	bs, err := w.before(ctx)
	if err != nil {
		return false, err
	}
	for _, b := range bs {
		if b.Status == store.BuildSucceeded {
			return false, nil
		}
	}
	return w.p.LiveURL == "", nil
}

// projectStarted puts the project in the status of the build it is having. A
// background build leaves it as it is: the customer has not built yet.
func (w *work) projectStarted(ctx context.Context) error {
	if w.background() || w.moving() || w.shooting() || w.restoring() || w.waitingForCredits() {
		// A move, and a walkthrough, are RAK's own: the app reads as live
		// while they run, as it does while it goes back to an earlier
		// version. A build waiting for credits leaves the project saying so.
		return nil
	}
	first, err := w.firstBuild(ctx)
	if err != nil {
		return err
	}
	want := store.ProjectChanging
	if first {
		want = store.ProjectBuilding
	}
	if w.p.Status == want && w.p.Error == "" {
		return nil
	}
	return w.updateProject(ctx, func(p *store.Project) { p.Status, p.Error = want, "" })
}

// fail ends the build with a sentence the customer reads, on the build and
// on the project: a first build's failure fails the project, a later one's
// leaves it live, naming the step that did not make it, and queues the work
// after it (a change accepted while it ran). A background build's failure
// leaves the project alone: Build with this design starts another.
func (w *work) fail(ctx context.Context, sentence string) error {
	if w.moving() {
		// A move that did not make it leaves the app as it was.
		return w.moveFailed(ctx, sentence)
	}
	if w.restoring() {
		// So does a going back that did not.
		return w.restoreFailed(ctx, sentence)
	}
	if w.shooting() {
		// A walkthrough that did not make it leaves the app, and the last
		// walkthrough, as they were.
		return w.walkthroughFailed(ctx, sentence)
	}
	if err := w.refreshSpec(ctx); err != nil {
		return err
	}
	if w.background() {
		if err := w.event(ctx, "%s", sentence); err != nil {
			return err
		}
		t := w.now()
		w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildFailed, sentence, &t
		if err := w.write(ctx); err != nil {
			return err
		}
		if w.background() {
			return nil
		}
		// Build with this design gave it its spec as it failed: the
		// customer's build has failed, and the project says so.
		if err := w.updateProject(ctx, func(p *store.Project) {
			p.Status, p.Error = store.ProjectFailed, sentence
		}); err != nil {
			return err
		}
		if notice, err := w.failedNotice(ctx, sentence, true, nil); err == nil {
			w.notify(ctx, notice)
		}
		return nil
	}
	first, err := w.firstBuild(ctx)
	if err != nil {
		return err
	}
	w.stopRun(ctx)
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildFailed, sentence, &t
	said := sentence
	var next *store.Build
	if !first {
		// A plan's step that failed for good stops the plan there, before
		// the work after it is looked for: another plan may go on.
		if err := w.planFailed(ctx); err != nil {
			return err
		}
		if label, err := w.stepFailed(ctx); err != nil {
			return err
		} else if label != "" {
			said = label + " " + sentence
		}
		if next, err = w.nextBuild(ctx); err != nil {
			return err
		}
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		p.Error = said
		switch {
		case first:
			p.Status = store.ProjectFailed
		case next != nil:
			p.Status = store.ProjectChanging
		default:
			p.Status = store.ProjectLive
		}
	}); err != nil {
		return err
	}
	if err := w.event(ctx, "%s", sentence); err != nil {
		return err
	}
	notice, err := w.failedNotice(ctx, sentence, first, next)
	if err != nil {
		return err
	}
	return w.finish(ctx, next, notice)
}

// stopRun stops a steps build's run that goes on as the build fails: it
// would build on for nothing. Best effort: a run that cannot be stopped ends
// within its own time and budget.
func (w *work) stopRun(ctx context.Context) {
	if (w.b.Kind != store.BuildSteps && !w.moving() && !w.shooting()) || w.b.RunID == "" {
		return
	}
	if o, ok := w.e.infra.(runOwner); ok {
		o.RememberRun(w.b.RunID, w.agentService())
	}
	if run, err := w.e.infra.AgentRun(ctx, w.b.RunID); err == nil && run.Status.Finished() {
		// It ended before the build: its cost is known, and charged.
		if err := w.chargeRun(ctx, run); err != nil {
			w.e.cfg.Log.Error("orchestrator: could not charge the steps build's run", "build", w.b.ID, "run", w.b.RunID, "err", err)
		}
		return
	}
	if err := w.e.infra.StopRun(ctx, w.b.RunID); err != nil {
		w.e.cfg.Log.Warn("orchestrator: could not stop the steps build's run", "build", w.b.ID, "run", w.b.RunID, "err", err)
		return
	}
	if !w.moving() && !w.shooting() {
		w.chargeStopped(ctx)
	}
}

// stopLooks is how many polls a stopped run is waited for to say what it
// cost (two minutes, at a 10 s poll): its pod has its grace to stop in, and
// its runtime reports what the run spent as it ends.
const stopLooks = 12

// chargeStopped charges the steps build's run once it has ended after a
// stop: nothing else follows it once the build has ended, and the tasks it
// built before it was stopped (some of them live) would otherwise be its
// owner's for nothing. A run that never says it ended is not charged, and
// said so.
func (w *work) chargeStopped(ctx context.Context) {
	for i := 0; i < stopLooks; i++ {
		if err := w.wait(ctx); err != nil {
			return
		}
		run, err := w.e.infra.AgentRun(ctx, w.b.RunID)
		if err != nil || !run.Status.Finished() || (run.CostMicros == 0 && i+1 < stopLooks) {
			// Its cost comes with its runtime's last report, which can
			// follow the stop that ended it.
			continue
		}
		if err := w.chargeRun(ctx, run); err != nil {
			w.e.cfg.Log.Error("orchestrator: could not charge the steps build's stopped run", "build", w.b.ID, "run", w.b.RunID, "err", err)
		}
		return
	}
	w.e.cfg.Log.Warn("orchestrator: the steps build's stopped run did not end, and is not charged", "build", w.b.ID, "run", w.b.RunID)
}

// permanent says a platform's answer will be the same when asked again: a
// refusal (4xx but a time-out or a rate limit).
func permanent(err error) bool {
	status := sdk.StatusOf(err)
	if status == 0 {
		status = githubapp.StatusOf(err)
	}
	return status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests
}

// cause is what went wrong, in the platform's own words.
func cause(err error) string {
	var se *sdk.Error
	var ge *githubapp.Error
	msg := err.Error()
	switch {
	case errors.As(err, &se) && se.Message != "":
		msg = se.Message
	case errors.As(err, &ge) && ge.Message != "":
		msg = ge.Message
	}
	msg = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(msg), "."))
	if r := []rune(msg); len(r) > 300 {
		msg = string(r[:300]) + "…"
	}
	return msg
}

// tries is how often a step is tried before the build is left for a later
// claim; a refusal is not tried again.
const tries = 4

// try calls fn until it works, is refused, or has failed tries times, a poll
// apart; refused is the refusal, for the build's failure.
func (w *work) try(ctx context.Context, fn func() error) (refused error, err error) {
	for i := 0; ; i++ {
		err = fn()
		if err == nil {
			return nil, nil
		}
		if permanent(err) {
			return err, nil
		}
		if i+1 >= tries || ctx.Err() != nil {
			return nil, err
		}
		if werr := w.wait(ctx); werr != nil {
			return nil, werr
		}
	}
}

// reads is how many reads in a row of a waiting stage may fail before the
// build is left for a later claim.
const reads = 6

// readFailed counts a waiting stage's read that failed: n is how many in a
// row; the build is left once there have been reads of them.
func readFailed(n *int, err error) error {
	*n++
	if *n >= reads {
		return err
	}
	return nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	if !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "!") && !strings.HasSuffix(s, "?") {
		s += "."
	}
	return s
}

// The stages.

func (w *work) repo(ctx context.Context) error {
	if w.moving() {
		return w.moveRepo(ctx)
	}
	if w.restoring() {
		return w.restorePrepare(ctx)
	}
	if w.shooting() {
		// The builder shoots the app as its repository has it.
		if w.p.RepoFullName == "" || w.p.LiveURL == "" {
			return fail("The app has no repository, or is not live: there is nothing to walk through.")
		}
		return w.advance(ctx, store.StageApp)
	}
	if w.b.Kind == store.BuildFix || w.b.Kind == store.BuildStep || (w.b.Kind == store.BuildSteps && !w.b.ChangeRun()) {
		// The fix, and the steps after the first, are the builder's: the
		// repository is as the last release left it.
		return w.advance(ctx, store.StageApp)
	}
	if w.p.RepoFullName == "" && w.changeBuild() {
		return fail("The app has no repository to change.")
	}
	if w.p.RepoFullName == "" {
		// Before anything is made under the slug: the repository, the
		// template's RAK Kit key, the applications and the address.
		if err := w.nameFromPlan(ctx); err != nil {
			return err
		}
	}
	// What the commit holds is worked out first: a template that cannot be
	// made makes no repository either.
	files, message, shape, err := w.repoFiles(ctx)
	if err != nil {
		return err
	}
	if w.p.RepoFullName == "" {
		if err := w.event(ctx, "Making the app's repository."); err != nil {
			return err
		}
		var repo githubapp.Repo
		refused, err := w.try(ctx, func() error {
			var err error
			repo, err = w.e.github.CreateRepo(ctx, w.p.Slug, fmt.Sprintf("%s for %s.", githubapp.MadeByRAK, w.p.Name))
			return err
		})
		if refused != nil {
			return fail("RAK could not make the app's repository: %s.", cause(refused))
		}
		if err != nil {
			return err
		}
		if err := w.updateProject(ctx, func(p *store.Project) { p.RepoFullName = repo.FullName }); err != nil {
			return err
		}
	}
	if len(files) == 0 {
		return w.advance(ctx, store.StageApp)
	}
	refused, err := w.try(ctx, func() error {
		_, err := w.e.github.PutFiles(ctx, w.p.RepoFullName, w.e.cfg.Branch, files, message)
		return err
	})
	if refused != nil {
		return fail("RAK could not write to the app's repository: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	if shape != (plans.Shape{}) && w.p.AppliedShape != shape.String() {
		// The repository is in this shape now: the plan sync rewrites it
		// once the owner's plan is another.
		if err := w.updateProject(ctx, func(p *store.Project) { p.AppliedShape = shape.String() }); err != nil {
			return err
		}
	}
	if _, design := files["DESIGN.md"]; design && w.changeBuild() {
		err = w.event(ctx, "Wrote the change request to CHANGES.md, and the new design, in %s.", w.p.RepoFullName)
	} else if w.changeBuild() {
		err = w.event(ctx, "Wrote the change request to CHANGES.md in %s.", w.p.RepoFullName)
	} else {
		err = w.event(ctx, "Wrote the app's template and its starter app to %s.", w.p.RepoFullName)
		if err == nil && len(w.p.Apps) > 0 {
			err = w.appsEvent(ctx, w.p.Apps)
		}
	}
	if err != nil {
		return err
	}
	return w.advance(ctx, store.StageApp)
}

// nameFromPlan names a project that has no repository yet from its plan:
// the title of the spec the build is of, or, for the background build (made
// as a palette is chosen, before Build with this design gives it a spec),
// of the project's newest spec proposed. A project is made with the
// customer's first words as its name ("a website for a jewellery store"),
// and its slug is the name of everything made for it (its repository, its
// applications, its address), so it is named from what is built ("Snip &
// Shine") before any of it is made. With no spec, or a plan of the name it
// has, it keeps its name; once the repository exists the store refuses a
// rename, and the project keeps the slug it was made under.
func (w *work) nameFromPlan(ctx context.Context) error {
	title, err := w.planTitle(ctx)
	if err != nil || title == "" || title == w.p.Name {
		return err
	}
	old := w.p.Slug
	p, err := w.e.store.RenameProjectSlug(ctx, w.p.ID, title)
	switch {
	case errors.Is(err, store.ErrConflict):
		// It has its repository after all, or no slug was free: it keeps
		// what it has, read again.
		w.e.cfg.Log.Warn("orchestrator: the project keeps its name", "project", w.p.ID, "title", title, "err", err)
		if p, err = w.e.store.Project(ctx, w.p.ID); err != nil {
			return err
		}
		w.p = p
		return nil
	case err != nil:
		return err
	}
	w.p = p
	if p.Slug == old {
		return nil
	}
	return w.event(ctx, "Named the app %s, after its plan.", p.Slug)
}

// planTitle is the title of the build's plan, in one line; "" where it has
// none.
func (w *work) planTitle(ctx context.Context) (string, error) {
	if err := w.refreshSpec(ctx); err != nil {
		return "", err
	}
	var sp store.Spec
	var err error
	if w.b.SpecID != "" {
		sp, err = w.e.store.Spec(ctx, w.b.SpecID)
	} else {
		sp, err = w.e.store.LatestSpec(ctx, w.b.ProjectID)
		if err == nil && sp.Status != store.SpecProposed && sp.Status != store.SpecAccepted {
			return "", nil
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.Join(strings.Fields(sp.Title), " "), nil
}

// repoFiles is what the build commits: a first build the template with its
// starter app (SPEC.md and the design come at go), in the shape of its
// owner's plan, which shape is, and with the project's apps; a change
// CHANGES.md with every change made so far and this one, dated. Both are
// worked out from the store, so a commit made again is the same commit,
// which PutFiles leaves. A first build after one that made an application
// commits nothing.
func (w *work) repoFiles(ctx context.Context) (files map[string][]byte, message string, shape plans.Shape, err error) {
	if w.changeBuild() {
		files, message, err := w.changesFile(ctx)
		if err != nil {
			return nil, "", plans.Shape{}, err
		}
		design, err := w.redesignFiles(ctx)
		for name, raw := range design {
			files[name] = raw
		}
		if len(design) > 0 {
			message = "RAK: a change request and the app's new design"
		}
		return files, message, plans.Shape{}, err
	}
	if w.p.AppID != "" || w.p.BuilderAppID != "" {
		// A first build again, after one that failed or a background build
		// that went as far: the template was committed before the first of
		// the project's applications was made, and the builder may have built
		// on it since. The template written again would undo its work.
		return nil, "", plans.Shape{}, nil
	}
	vars, err := w.templateVars()
	if err != nil {
		return nil, "", plans.Shape{}, err
	}
	if shape, err = w.shape(ctx); err != nil {
		return nil, "", plans.Shape{}, err
	}
	files, err = renderTemplate(w.p.Slug, vars, shape)
	if err != nil {
		return nil, "", plans.Shape{}, fmt.Errorf("orchestrator: the template: %w", err)
	}
	// The project's apps, which its spec gave it as it was accepted: web
	// served at their addresses too, and the frontend's list of them.
	apps, err := w.projectApps(ctx)
	if err != nil {
		return nil, "", plans.Shape{}, err
	}
	if err := withApps(files, w.p.Slug, apps); err != nil {
		return nil, "", plans.Shape{}, fmt.Errorf("orchestrator: the template's apps: %w", err)
	}
	return files, "RAK: the app's template and its starter app", shape, nil
}

// changeBuild says the build writes its change to CHANGES.md before its run,
// as every build of a change's step does: a change build, and a change's
// steps run (the plan as it is now, an amendment since its first step's
// build included).
func (w *work) changeBuild() bool {
	return w.b.Kind == store.BuildChange || w.b.ChangeRun()
}

// changesFile is CHANGES.md with every change made so far and this build's,
// dated, and the commit's message.
func (w *work) changesFile(ctx context.Context) (map[string][]byte, string, error) {
	changes, err := w.changesSoFar(ctx)
	if err != nil {
		return nil, "", err
	}
	var md strings.Builder
	md.WriteString("# Changes\n\nWhat the app's owner asked to change since it was first built, oldest first.\n")
	for _, c := range changes {
		date := c.CreatedAt.UTC().Format("2006-01-02")
		c = w.pendingBack.undoneChange(c)
		if !planned(&c) {
			fmt.Fprintf(&md, "\n## %s\n\n%s\n", date, strings.TrimSpace(c.Description))
			md.WriteString(undoneLine(c))
			continue
		}
		// A plan: its title, overview and steps, each built in turn.
		fmt.Fprintf(&md, "\n## %s: %s\n\n%s\n\n", date, buildtask.ChangeTitle(c), strings.TrimSpace(c.Description))
		for i, st := range c.Steps {
			fmt.Fprintf(&md, "%d. **%s**: %s\n", i+1, strings.TrimSpace(st.Title), strings.Join(strings.Fields(st.Description), " "))
		}
		md.WriteString(undoneLine(c))
	}
	back, err := w.goneBackMarkdown(ctx)
	if err != nil {
		return nil, "", err
	}
	md.WriteString(back)
	return map[string][]byte{"CHANGES.md": []byte(md.String())}, "RAK: a change request", nil
}

// templateVars are what a new repository's template is filled with: RAK
// Kit's address and the app's key there, and RAK's own origin, which may
// frame the app's pages.
func (w *work) templateVars() (template.Vars, error) {
	if len(w.e.cfg.KitKeySecret) == 0 {
		return nil, fail("RAK cannot make the app's key for RAK Kit: the secret it is made from is not set.")
	}
	return template.Vars{
		template.VarKitURL:    w.e.cfg.KitURL,
		template.VarKitKey:    kit.AppKey(w.e.cfg.KitKeySecret, w.p.Slug),
		template.VarRAKOrigin: w.e.cfg.RAKOrigin,
	}, nil
}

// spec is the accepted spec the build is of.
func (w *work) spec(ctx context.Context) (store.Spec, error) {
	if w.b.SpecID != "" {
		sp, err := w.e.store.Spec(ctx, w.b.SpecID)
		if errors.Is(err, store.ErrNotFound) {
			return store.Spec{}, fail("The spec this build is of is gone.")
		}
		return sp, err
	}
	sp, err := w.e.store.LatestSpec(ctx, w.b.ProjectID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && sp.Status != store.SpecAccepted) {
		return store.Spec{}, fail("The build has no accepted spec to build.")
	}
	return sp, err
}

// changesSoFar is the change requests of the project's change builds (and
// changes' steps runs) up to this one, in the order they were made.
func (w *work) changesSoFar(ctx context.Context) ([]store.ChangeRequest, error) {
	bs, err := w.before(ctx)
	if err != nil {
		return nil, err
	}
	bs = append(bs, w.b)
	seen := map[string]bool{}
	var out []store.ChangeRequest
	for _, b := range bs {
		if (b.Kind != store.BuildChange && !b.ChangeRun()) || b.ChangeID == "" || seen[b.ChangeID] {
			continue
		}
		seen[b.ChangeID] = true
		c, err := w.e.store.Change(ctx, b.ChangeID)
		if errors.Is(err, store.ErrNotFound) {
			if b.ID == w.b.ID {
				return nil, fail("The change request this build is of is gone.")
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if b.ID == w.b.ID || b.Status == store.BuildSucceeded || c.Status == store.ChangeDone {
			out = append(out, c)
		}
	}
	// A change a steps build's run made, as one of its tasks, has no change
	// build of its own: it is done all the same, and listed with the rest,
	// in the order they were asked for.
	all, err := w.e.store.ChangesOf(ctx, w.b.ProjectID)
	if err != nil {
		return nil, err
	}
	more := false
	for _, c := range all {
		if c.Status == store.ChangeDone && !seen[c.ID] {
			seen[c.ID], more = true, true
			out = append(out, c)
		}
	}
	if more {
		sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	}
	return out, nil
}

// app makes the builder's Inframan application (template.BuilderApplication
// of the slug: the builder agents alone, from their section of the
// repository's inframan.yaml), whose first release builds nothing and is out
// in about a minute, and records its agents. It is all setup releases: the
// app's own application (the slug, from the app's section) is made once the
// builder's first pull request has merged (makeApp, at the release stage),
// so the app's first release is its first version, never the starter app.
// CreateApplication returns an application of the name already made from
// the repository, so a stage begun again makes none twice.
//
// A project made before has its app's application made at setup already,
// and is built as it was: one whose builder has an application of its own
// has both; one from before builders had applications of their own has
// one, AppID, whose services hold the builder too, which is taken from
// there (BuilderAppID stays ""). One whose app's application holds no
// builder has the builder's made beside it.
func (w *work) app(ctx context.Context) error {
	if w.p.BuilderServiceID == "" {
		var services []inframan.Service // the builder's application's
		if w.p.BuilderAppID == "" {
			if w.p.AppID != "" {
				app, err := w.application(ctx, w.p.AppID)
				if err != nil {
					return err
				}
				if builder := builderService(app.Services); builder != "" {
					// The app holds its builder: a project from before.
					if err := w.updateProject(ctx, func(p *store.Project) { p.BuilderServiceID = builder }); err != nil {
						return err
					}
					return w.advance(ctx, store.StageBuilder)
				}
			}
			if err := w.event(ctx, "Making the app's builder on Inframan."); err != nil {
				return err
			}
			app, err := w.makeApplication(ctx, template.BuilderApplication(w.p.Slug), template.BuilderNamespace, "the app's builder")
			if err != nil {
				return err
			}
			if err := w.updateProject(ctx, func(p *store.Project) { p.BuilderAppID = app.ID }); err != nil {
				return err
			}
			services = app.Services
		} else {
			app, err := w.application(ctx, w.p.BuilderAppID)
			if err != nil {
				return err
			}
			services = app.Services
		}
		builder, steps := builderServices(services, w.p.Slug)
		if builder == "" {
			return fail("The app's inframan.yaml declares no builder agent, so nothing can build it.")
		}
		if err := w.updateProject(ctx, func(p *store.Project) { p.BuilderServiceID, p.StepsServiceID = builder, steps }); err != nil {
			return err
		}
	}
	return w.advance(ctx, store.StageBuilder)
}

// makeApplication makes the application of name, the section of the
// repository's inframan.yaml it is made from, in its section's namespace
// ("" for its name); what names it in a failure.
func (w *work) makeApplication(ctx context.Context, name, namespace, what string) (inframan.Application, error) {
	var app inframan.Application
	refused, err := w.try(ctx, func() error {
		var err error
		app, err = w.e.infra.CreateApplication(ctx, inframan.CreateApplicationInput{
			Name: name, Namespace: namespace, Repository: w.p.RepoFullName, Branch: w.e.cfg.Branch,
			InfrastructureID: w.e.cfg.InfrastructureID, PipelineID: w.e.cfg.PipelineID, GitHubAppID: w.e.cfg.GitHubAppID,
		})
		return err
	})
	if refused != nil {
		return inframan.Application{}, fail("Inframan could not make %s: %s.", what, cause(refused))
	}
	return app, err
}

// application reads one of the project's applications.
func (w *work) application(ctx context.Context, appID string) (inframan.Application, error) {
	var app inframan.Application
	refused, err := w.try(ctx, func() error {
		var err error
		app, err = w.e.infra.Application(ctx, appID)
		return err
	})
	if refused != nil {
		return inframan.Application{}, fail("Inframan could not read the app: %s.", cause(refused))
	}
	return app, err
}

// builderService is the builder agent's service among services, or "".
func builderService(services []inframan.Service) string {
	for _, s := range services {
		if s.Name == "builder" && s.Type == "agent" {
			return s.ID
		}
	}
	return ""
}

func (w *work) builder(ctx context.Context) error {
	// The builder's instructions and tools as RAK has them now, released
	// before it is run.
	if err := w.refreshBuilders(ctx); err != nil {
		return err
	}
	// Ready is waited for from the wait's own entry, after the refresh and
	// whatever of its release it waited for.
	start, err := w.entryStart(ctx, "Waiting for the builder to be ready.", true)
	if err != nil {
		return err
	}
	failed := 0
	for {
		a, err := w.e.infra.Agent(ctx, w.agentService())
		switch {
		case err != nil && permanent(err):
			return fail("Inframan could not read the builder: %s.", cause(err))
		case err != nil:
			if lerr := readFailed(&failed, err); lerr != nil {
				return lerr
			}
		default:
			failed = 0
			switch a.Status {
			case "ready", "last_run_failed", "running":
				if err := w.event(ctx, "The builder is ready."); err != nil {
					return err
				}
				return w.advance(ctx, store.StageGo)
			case "failing":
				why := sentence(a.StatusDetail)
				if why == "" {
					why = "its release failed."
				}
				return fail("The builder could not be released: %s", lowerFirst(why))
			}
			if w.now().Sub(start) >= w.e.cfg.BuilderWait {
				why := ""
				if d := sentence(a.StatusDetail); d != "" {
					why = " " + d
				}
				return fail("The builder was not ready after %s.%s", minutes(w.e.cfg.BuilderWait), why)
			}
		}
		if err := w.wait(ctx); err != nil {
			return err
		}
	}
}

func minutes(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m == 1 {
		return "a minute"
	}
	return fmt.Sprintf("%d minutes", m)
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if len(r) > 1 && r[1] >= 'A' && r[1] <= 'Z' {
		return s // an acronym
	}
	if r[0] >= 'A' && r[0] <= 'Z' {
		r[0] += 'a' - 'A'
	}
	return string(r)
}

func (w *work) pullRequest(ctx context.Context) error {
	var pr githubapp.PullRequest
	refused, err := w.try(ctx, func() error {
		var err error
		pr, err = w.e.github.PullRequest(ctx, w.p.RepoFullName, w.b.PRNumber)
		return err
	})
	if refused != nil {
		return fail("RAK could not read the builder's pull request #%d: %s.", w.b.PRNumber, cause(refused))
	}
	if err != nil {
		return err
	}
	switch {
	case pr.Merged:
	case pr.State != "open":
		return fail("The builder's pull request #%d was closed without being merged.", w.b.PRNumber)
	case len(pr.Files) == 0:
		return fail("The builder's pull request #%d changes no files.", w.b.PRNumber)
	case w.moving():
		if err := w.movePullRequest(ctx, pr.HeadSHA); err != nil {
			return err
		}
	case w.shooting():
		if err := walkthroughPullRequest(pr.Files); err != nil {
			return err
		}
		if err := w.event(ctx, "The builder's walkthrough pull request #%d changes %d files of %s.", w.b.PRNumber,
			len(pr.Files), store.WalkthroughDir); err != nil {
			return err
		}
	default:
		n := "files"
		if len(pr.Files) == 1 {
			n = "file"
		}
		if err := w.event(ctx, "The builder's pull request #%d changes %d %s.", w.b.PRNumber, len(pr.Files), n); err != nil {
			return err
		}
	}
	return w.advance(ctx, store.StageMerge)
}

// merges is how often a merge is tried before the build fails.
const merges = 6

func (w *work) merge(ctx context.Context) error {
	if w.b.MergedSHA != "" {
		return w.advance(ctx, w.afterMerge())
	}
	if w.restoring() {
		return w.restoreCommit(ctx)
	}
	var lastErr error
	for i := 0; i < merges; i++ {
		var pr githubapp.PullRequest
		refused, err := w.try(ctx, func() error {
			var err error
			pr, err = w.e.github.PullRequest(ctx, w.p.RepoFullName, w.b.PRNumber)
			return err
		})
		if refused != nil {
			return fail("RAK could not read the builder's pull request #%d: %s.", w.b.PRNumber, cause(refused))
		}
		if err != nil {
			return err
		}
		if w.b.Kind == store.BuildChange {
			// A change that built steps of the spec puts them live with it.
			// A plan's step is titled "Change step N: …", never a step of
			// the spec.
			c, err := w.changeOf(ctx)
			if err != nil {
				return err
			}
			if !planned(c) {
				w.b.LiveThrough = titleSteps(pr.Title)
			}
		}
		if pr.Merged && pr.MergeSHA != "" {
			return w.merged(ctx, pr.MergeSHA)
		}
		if pr.State != "open" {
			return fail("The builder's pull request #%d was closed without being merged.", w.b.PRNumber)
		}
		if pr.Mergeable != nil && !*pr.Mergeable {
			return fail("The builder's pull request #%d cannot be merged: it conflicts with %s.", w.b.PRNumber, w.e.cfg.Branch)
		}
		if err := w.verifyAcceptanceFile(ctx, pr.HeadSHA); err != nil {
			return err
		}
		design, err := w.designForCheck(ctx)
		if err != nil {
			return err
		}
		if err := w.verifyChosenHome(ctx, pr.HeadSHA, design); err != nil {
			return err
		}
		title := strings.TrimSpace(pr.Title)
		if title == "" {
			title = "The builder's change"
		}
		sha, err := w.e.github.MergePullRequest(ctx, w.p.RepoFullName, w.b.PRNumber, fmt.Sprintf("%s (#%d)", title, w.b.PRNumber))
		if err == nil {
			return w.merged(ctx, sha)
		}
		lastErr = err
		if err := w.wait(ctx); err != nil {
			return err
		}
	}
	if permanent(lastErr) {
		return fail("RAK could not merge the builder's pull request #%d: %s.", w.b.PRNumber, cause(lastErr))
	}
	return lastErr
}

func (w *work) merged(ctx context.Context, sha string) error {
	w.b.MergedSHA = sha
	if err := w.event(ctx, "Merged the builder's pull request #%d.", w.b.PRNumber); err != nil {
		return err
	}
	return w.advance(ctx, w.afterMerge())
}

// afterMerge is the stage after a merge: the release of it, but for a
// walkthrough's, which changes .rak/walkthrough alone, a file no service
// builds from, and so releases nothing: it is done once merged.
func (w *work) afterMerge() store.BuildStage {
	if w.shooting() {
		return store.StageDone
	}
	return store.StageRelease
}

// titleSteps is the last step of the spec a pull request's title says it
// builds: 5 of "Steps 3-5: …" (or "Steps 3 to 5", "Steps 3, 4 and 5"), 3
// of "Step 3: …"; 0 of any other title ("Change: …", "Fix step 3: …").
func titleSteps(title string) int {
	head, _, found := strings.Cut(strings.TrimSpace(title), ":")
	if !found {
		return 0
	}
	words := strings.Fields(strings.NewReplacer("-", " ", "–", " ", "—", " ", ",", " ", "&", " ").Replace(strings.ToLower(head)))
	if len(words) < 2 || (words[0] != "step" && words[0] != "steps") {
		return 0
	}
	last := 0
	for _, word := range words[1:] {
		if word == "to" || word == "and" {
			continue
		}
		n, err := strconv.Atoi(word)
		if err != nil || n < 1 || n > 100 {
			return 0
		}
		last = max(last, n)
	}
	return last
}

// releaseOf is the newest release of the commit, matched on the short SHA
// the release names.
func releaseOf(rels []inframan.Release, sha string) (inframan.Release, bool) {
	sha = strings.ToLower(sha)
	var best inframan.Release
	found := false
	for _, r := range rels {
		c := strings.ToLower(r.Commit)
		if len(c) < 7 || !strings.HasPrefix(sha, c) {
			continue
		}
		if !found || r.Revision > best.Revision {
			best, found = r, true
		}
	}
	return best, found
}

// skipLookAfter is how long a merge's release is waited for before Inframan's
// feed is read for a skip of it: the webhook decides within seconds.
const skipLookAfter = time.Minute

// servingRelease is the newest release that succeeded: what the app serves.
func servingRelease(rels []inframan.Release) (inframan.Release, bool) {
	var best inframan.Release
	found := false
	for _, r := range rels {
		if r.Status == "succeeded" && (!found || r.Revision > best.Revision) {
			best, found = r, true
		}
	}
	return best, found
}

// firstRelease is the release Inframan makes as it makes an application: of
// its branch as it stands, naming no commit ("Initial deploy"); the first of
// those where there are several.
func firstRelease(rels []inframan.Release) (inframan.Release, bool) {
	var first inframan.Release
	found := false
	for _, r := range rels {
		if r.Commit == "" && (!found || r.Revision < first.Revision) {
			first, found = r, true
		}
	}
	return first, found
}

// appMadeEntry is the release stage's first event in a build that makes the
// app's application: the one whose merge is the app's first version.
const appMadeEntry = "Making the app on Inframan: its first release puts the merged pull request live."

// makeApp makes the app's own application, from the app's section of the
// repository's inframan.yaml, once the builder's first pull request has
// merged: making it releases the branch as it stands, which is the merge,
// so the app's first release is its first version. A stage begun again
// finds it made (CreateApplication returns it by name).
func (w *work) makeApp(ctx context.Context) error {
	if _, err := w.stageStart(ctx, appMadeEntry); err != nil {
		return err
	}
	app, err := w.makeApplication(ctx, w.p.Slug, "", "the app")
	if err != nil {
		return err
	}
	return w.updateProject(ctx, func(p *store.Project) { p.AppID = app.ID })
}

// madeApp says this build made the app's application at its release stage
// (makeApp): its merge is released by the release that made it.
func (w *work) madeApp(ctx context.Context) (bool, error) {
	events, err := w.e.store.BuildEvents(ctx, w.b.ID, 0)
	if err != nil {
		return false, err
	}
	for _, ev := range events {
		if ev.Stage == store.StageRelease && ev.Message == appMadeEntry {
			return true, nil
		}
	}
	return false, nil
}

func (w *work) release(ctx context.Context) error {
	if w.p.AppID == "" {
		// The app's first version: its application is made now.
		if err := w.makeApp(ctx); err != nil {
			return err
		}
	}
	start, err := w.stageStart(ctx, w.stageEntry("Releasing the app."))
	if err != nil {
		return err
	}
	first, err := w.madeApp(ctx)
	if err != nil {
		return err
	}
	// A merge released again for the platform's fault (platform_faults.go):
	// its replay is a release newer than the one that failed, waited for
	// from when it was asked.
	replays, replayedFrom, replayedAt, err := w.replays(ctx)
	if err != nil {
		return err
	}
	if replays > 0 && replayedAt.After(start) {
		start = replayedAt
	}
	failed := 0
	for {
		rels, err := w.e.infra.Releases(ctx, w.p.AppID)
		switch {
		case err != nil && permanent(err):
			return fail("Inframan could not read the app's releases: %s.", cause(err))
		case err != nil:
			if lerr := readFailed(&failed, err); lerr != nil {
				return lerr
			}
		default:
			failed = 0
			r, ok := releaseOf(rels, w.b.MergedSHA)
			if ok && replays > 0 && r.Revision <= replayedFrom {
				ok = false // the replay's release is not listed yet
			}
			if !ok && first && replays == 0 {
				// The release that made the application, of the merge. Not
				// once the merge was released again: the first release may be
				// the very one that failed, and the replay's is waited for.
				r, ok = firstRelease(rels)
			}
			if !ok && !first && replays == 0 && w.now().Sub(start) >= skipLookAfter {
				// No release of the merge: Inframan may have skipped it, as
				// the merge changed nothing the app runs. The app goes on
				// serving what it did, which is then the merge's outcome.
				if skipped, err := w.e.infra.SkippedRelease(ctx, w.p.AppID, w.b.MergedSHA); err == nil && skipped {
					serving, found := servingRelease(rels)
					if !found {
						return fail("Inframan did not release the builder's change, as it changes nothing the app runs, and the app has no release that served.")
					}
					w.b.Revision = serving.Revision
					if err := w.event(ctx, "Inframan did not release the change, as it changes nothing the app runs: release %d goes on serving.", serving.Revision); err != nil {
						return err
					}
					return w.advance(ctx, store.StageSmoke)
				}
			}
			if ok {
				if r.Status == "superseded" {
					// A newer release served first, and carries this commit:
					// the newest of them that ended is this one's outcome.
					newest := r
					for _, n := range rels {
						if n.Revision > newest.Revision && (n.Status == "succeeded" || n.Status == "failed") {
							newest = n
						}
					}
					r = newest
				}
				switch r.Status {
				case "succeeded":
					w.b.Revision = r.Revision
					if err := w.event(ctx, "Release %d is out.", r.Revision); err != nil {
						return err
					}
					return w.advance(ctx, store.StageSmoke)
				case "failed":
					w.b.Revision = r.Revision
					return w.releaseFailed(ctx, r)
				}
			}
			if w.now().Sub(start) >= w.e.cfg.ReleaseWait {
				return fail("The release of the builder's change did not finish within %s.", minutes(w.e.cfg.ReleaseWait))
			}
		}
		if err := w.wait(ctx); err != nil {
			return err
		}
	}
}

// releaseFailed ends the build and, where the release's fixes are not spent,
// starts a fix build: the builder is given what went wrong.
func (w *work) releaseFailed(ctx context.Context, r inframan.Release) error {
	text, err := w.e.infra.ReleaseFailure(ctx, w.p.AppID, r.Revision)
	if err != nil {
		text = r.Error
	}
	why := failureLine(text)
	if w.moving() {
		// A move is not fixed by another build: the release that failed left
		// the version before it serving, and the move ends there.
		if why != "" {
			return fail("The app's release %d on rak-engine failed: %s The version before it goes on serving.", r.Revision, sentence(why))
		}
		return fail("The app's release %d on rak-engine failed. The version before it goes on serving.", r.Revision)
	}
	if fault, ok := inframan.PlatformFault(text); ok {
		// Nothing in the app made it fail: released again, not fixed.
		if handled, err := w.platformFailed(ctx, r, fault); handled || err != nil {
			return err
		}
	}
	return w.fixRelease(ctx, r.Revision, why, text, "")
}

// fixRelease is a release that failed (or put the app out with its server
// never ready): while the release's fixes are not spent, the builder is
// given its failure, text, to fix (why is its line the customer reads);
// after them the build fails. handed is the failure a fix build is given
// in place of Inframan's record of the release ("" to read that): a
// release that succeeded has no failed step to read.
func (w *work) fixRelease(ctx context.Context, revision int, why, text, handed string) error {
	if w.restoring() {
		// A going back is not fixed by the builder, whether its release
		// failed or its server never came up: the app goes back to what it
		// was (restoreFailed).
		if why != "" {
			return fail("The release of the earlier version failed: %s", sentence(why))
		}
		return fail("The release of the earlier version failed.")
	}
	if w.b.Kind == store.BuildSteps {
		return w.stepsReleaseFailed(ctx, revision, why, text)
	}
	fixes, err := w.fixesSoFar(ctx)
	if err != nil {
		return err
	}
	if fixes >= w.e.cfg.Fixes {
		if why != "" {
			return fail("The app's release %d failed, and RAK's %d fixes did not mend it: %s", revision, fixes, sentence(why))
		}
		return fail("The app's release %d failed, and RAK's %d fixes did not mend it.", revision, fixes)
	}
	msg := fmt.Sprintf("Release %d failed.", revision)
	if why != "" {
		msg = fmt.Sprintf("Release %d failed: %s", revision, sentence(why))
	}
	return w.queueFix(ctx, revision, msg, handed)
}

// queueFix ends the build whose release failed (msg says how) and queues its
// fix build in one write, the builder given what went wrong: the same work,
// for the project, which keeps the status of the build it is having. A
// steps build's is of the task it was at: a step, or a change. handed is
// what the fix build's builder is given of the failure where it is not
// Inframan's record of the release (fixInput): the app's server never
// became ready, and why; "" for a release that failed.
func (w *work) queueFix(ctx context.Context, revision int, msg, handed string) error {
	fixes, err := w.fixesSoFar(ctx)
	if err != nil {
		return err
	}
	msg += fmt.Sprintf(" RAK asked the builder to fix it (fix %d of %d).", fixes+1, w.e.cfg.Fixes)
	return w.endForFix(ctx, revision, msg, handed)
}

// endForFix ends the build and queues its fix build in one write, msg the
// event and the build's error, handed (where not "") the failure the fix's
// builder is given, kept as the ended build's TaskError, which fixInput
// reads.
func (w *work) endForFix(ctx context.Context, revision int, msg, handed string) error {
	if err := w.event(ctx, "%s", msg); err != nil {
		return err
	}
	w.stopRun(ctx)
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildFailed, msg, &t
	if handed != "" {
		w.b.TaskError = handed
	}
	fix := store.Build{
		ProjectID: w.b.ProjectID, Kind: store.BuildFix, SpecID: w.b.SpecID, ChangeID: w.b.ChangeID,
		Step: stepOf(w.b), Attempt: 1, Status: store.BuildQueued, Stage: store.StageRepo,
	}
	if w.b.ChangeID != "" {
		// The fix of a change's step is of the same step.
		fix.ChangeStep = w.b.ChangeStep
	}
	if w.b.Kind == store.BuildSteps && w.b.TaskChangeID != "" {
		// The change's step the run was at: a change's steps run's, or the
		// one step of a change a spec's run made.
		fix.ChangeID, fix.Step, fix.ChangeStep = w.b.TaskChangeID, 0, store.StepOfChange(w.b)
	}
	refused, err := w.try(ctx, func() error {
		_, err := w.e.store.FinishBuildAndQueue(ctx, w.b, fix)
		switch {
		case errors.Is(err, store.ErrLeaseLost):
			return err // another worker holds the build now: it decides
		case errors.Is(err, store.ErrConflict):
			// Another build of the project is queued or running already:
			// this one still ends.
			return w.write(ctx)
		case err == nil:
			w.lastWrite = w.now()
		}
		return err
	})
	if refused == nil && err == nil {
		return errDone
	}
	if err == nil {
		err = refused
	}
	// The build has ended, and nothing will take it again: the project is
	// told, so it does not read as being built for good.
	first, ferr := w.firstBuild(ctx)
	if ferr == nil {
		said := fmt.Sprintf("Release %d failed, and RAK could not start its fix.", revision)
		_ = w.updateProject(ctx, func(p *store.Project) {
			p.Error = said
			if first {
				p.Status = store.ProjectFailed
			} else {
				p.Status = store.ProjectLive
			}
		})
	}
	return fmt.Errorf("orchestrator: the fix of release %d was not queued: %w", revision, err)
}

// failureLine is the line of a release's failure a customer reads: the step
// that failed.
func failureLine(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "Service ") {
			return l
		}
	}
	return firstLine(text)
}

// fixesSoFar is how many fix builds have followed the change or first build
// this one carries on, this one included.
func (w *work) fixesSoFar(ctx context.Context) (int, error) {
	bs, err := w.before(ctx)
	if err != nil {
		return 0, err
	}
	bs = append(bs, w.b)
	n := 0
	for _, b := range bs {
		switch b.Kind {
		case store.BuildFix:
			if buildtask.IsCheckIssues(b.TaskError) {
				// A fix of what RAK's checker found (check.go), its release
				// live: no release failed, and its fixes are counted apart.
				continue
			}
			n++
		case store.BuildSteps:
			// The fixes its run made of the task it ended at.
			n = b.RunFixes
		default:
			n = 0
		}
	}
	return n, nil
}

// webHost is the app's web service's automatic address, once it has one.
func webHost(app inframan.Application) string {
	for _, s := range app.Services {
		if s.Name == "web" && s.AutoDomainHost != "" {
			return s.AutoDomainHost
		}
	}
	return ""
}

// smokePaths are what the smoke stage asks the app: its page, and where it
// has a server (an api, as a project made before has, or web as one), its
// API's health.
func (w *work) smokePaths(ctx context.Context, app inframan.Application) ([]string, error) {
	has := hasAPI(app)
	if !has {
		var err error
		if has, err = w.hasServer(ctx); err != nil {
			return nil, err
		}
	}
	if has {
		return []string{"/", healthPath}, nil
	}
	return []string{"/"}, nil
}

func (w *work) smoke(ctx context.Context) error {
	if w.moving() {
		return w.moveChecks(ctx)
	}
	if w.restoring() {
		// The visitors to the release just made of it, before it is checked.
		if err := w.restoreServeLatest(ctx); err != nil {
			return err
		}
	}
	start, err := w.stageStart(ctx, w.stageEntry("Checking that the app answers."))
	if err != nil {
		return err
	}
	var paths []string
	failed := 0
	why := "its web service still had no address"
	// server is what the app's server last said of itself where it was not
	// ready: its health answered, its database still starting.
	var server *serverHealth
	for {
		app, err := w.e.infra.Application(ctx, w.p.AppID)
		switch {
		case err != nil && permanent(err):
			return fail("Inframan could not read the app: %s.", cause(err))
		case err != nil:
			if lerr := readFailed(&failed, err); lerr != nil {
				return lerr
			}
		default:
			failed = 0
			if host := webHost(app); host != "" {
				if paths == nil {
					if paths, err = w.smokePaths(ctx, app); err != nil {
						return err
					}
				}
				ok := true
				server = nil
				for _, path := range paths {
					good, said, h := w.ask(ctx, host, path)
					if h != nil && h.failed() {
						// The server said its boot stopped for good: a fix,
						// now, with its error.
						return w.serverNotReady(ctx, host, *h)
					}
					if !good {
						ok, why, server = false, said, h
						break
					}
				}
				if ok {
					return w.answered(ctx)
				}
			}
			if w.now().Sub(start) >= w.e.cfg.SmokeWait {
				if server != nil {
					// Its pages answer, and its server never did: the release
					// is not live, and its builder is given why.
					return w.serverNotReady(ctx, webHost(app), *server)
				}
				return fail("The app was released, but after %s %s.", minutes(w.e.cfg.SmokeWait), why)
			}
		}
		if err := w.wait(ctx); err != nil {
			return err
		}
	}
}

// answered moves the build on once the app answers as the smoke stage asks
// it: the step checked (check.go, where its plan has a checker), then live.
func (w *work) answered(ctx context.Context) error {
	if handled, err := w.checkStep(ctx); handled || err != nil {
		return err
	}
	if w.b.Kind == store.BuildSteps {
		return w.taskLive(ctx)
	}
	return w.advance(ctx, store.StageDone)
}

// serverHealth is what an app's /api/health says of its server: the
// engine's "ready", "starting" while it boots, "failed" with its error once
// its boot stopped for good; the Go starter's "starting", "up" or "down".
type serverHealth struct {
	Database string `json:"database"`
	Error    string `json:"error"`
}

// starting says the server has not booted: its data calls answer 503.
func (h serverHealth) starting() bool { return h.Database == "starting" }

// failed says the server's boot stopped for good, and will not boot without
// a new release.
func (h serverHealth) failed() bool { return h.Database == "failed" }

// maxHealthBody is the most of a health answer read.
const maxHealthBody = 64 << 10

// ask says whether the app answers path with 200, and what it said where not.
// The app's /api/health is ready only once its server has booted: a 200
// that says its database is starting, or its boot failed, is not, and h is
// what it said.
func (w *work) ask(ctx context.Context, host, path string) (ok bool, said string, h *serverHealth) {
	url := w.e.cfg.SmokeURL(host, path)
	shown := "https://" + host + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, shown + " still could not be asked", nil
	}
	req.Header.Set("User-Agent", "rak-smoke")
	resp, err := w.e.cfg.HTTP.Do(req)
	if err != nil {
		return false, shown + " still did not answer", nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Sprintf("%s still answered %d, not 200", shown, resp.StatusCode), nil
	}
	if path != healthPath {
		return true, "", nil
	}
	var got serverHealth
	if body, err := io.ReadAll(io.LimitReader(resp.Body, maxHealthBody)); err != nil || json.Unmarshal(body, &got) != nil {
		// A health that says nothing of its server is taken as it answered.
		return true, "", nil
	}
	switch {
	case got.failed():
		return false, shown + " said the app's server could not start", &got
	case got.starting():
		return false, shown + " still said the app's database was starting", &got
	}
	return true, "", nil
}

// healthPath is the app's server's own health.
const healthPath = "/api/health"

func (w *work) done(ctx context.Context) error {
	if w.moving() {
		return w.moveDone(ctx)
	}
	if w.restoring() {
		return w.restoreDone(ctx)
	}
	if w.shooting() {
		return w.walkthroughDone(ctx)
	}
	var app inframan.Application
	refused, err := w.try(ctx, func() error {
		var err error
		app, err = w.e.infra.Application(ctx, w.p.AppID)
		return err
	})
	if refused != nil {
		return fail("Inframan could not read the app: %s.", cause(refused))
	}
	if err != nil {
		return err
	}
	live := w.p.LiveURL
	if host := webHost(app); host != "" {
		live = "https://" + host
	}
	t := w.now()
	w.b.Status, w.b.Error, w.b.FinishedAt = store.BuildSucceeded, "", &t
	// A change's next step goes first; after its last, the change is done,
	// and the work after it is looked for.
	next, err := w.planNext(ctx)
	if err != nil {
		return err
	}
	if next == nil {
		if next, err = w.nextBuild(ctx); err != nil {
			return err
		}
	}
	if err := w.updateProject(ctx, func(p *store.Project) {
		p.Status, p.LiveURL, p.Error = store.ProjectLive, live, ""
		if next != nil {
			// The next step or change is queued as this one ends.
			p.Status = store.ProjectChanging
		}
	}); err != nil {
		return err
	}
	// And each of its apps' address, as the release gave it.
	w.recordAppURLs(ctx, app)
	if w.b.Kind == store.BuildSteps {
		return w.stepsDone(ctx, next)
	}
	if w.b.ReportedNone() != "" {
		// Its task needed no change (runStage said why): nothing new is
		// live, so the build's end tells only what is queued next.
		notice := &noticeDraft{quiet: true, afterChange: w.changes()}
		notice.card = store.NoticeCard{BuildID: w.b.ID, BuildKind: w.b.Kind, URL: live}
		if notice.nextSpec, err = w.nextSpecOf(ctx, next); err != nil {
			return err
		}
		if err := w.finish(ctx, next, notice); err != nil {
			return err
		}
		return errDone
	}
	if err := w.recordVersion(ctx); err != nil {
		return err
	}
	said, err := w.liveWords(ctx, live)
	if err != nil {
		return err
	}
	if err := w.event(ctx, "%s", said); err != nil {
		return err
	}
	notice, err := w.liveNotice(ctx, live, next)
	if err != nil {
		return err
	}
	if err := w.finish(ctx, next, notice); err != nil {
		return err
	}
	return errDone
}

// stepsDone ends a steps build whose run has ended with nothing left: each
// of its tasks was told as it went live, the last saying what came next, so
// its end tells only what is queued now that was not said (a change
// accepted as the run ended).
func (w *work) stepsDone(ctx context.Context, next *store.Build) error {
	if w.b.ChangeRun() {
		return w.changeRunDone(ctx, next)
	}
	if w.b.LiveThrough > 0 {
		w.b.Step = w.b.LiveThrough
	}
	sp, err := w.spec(ctx)
	if err != nil {
		return err
	}
	if err := w.event(ctx, "The builder's run has ended: %s %s live.", stepsSpan(w.b, sp), isAre(w.b)); err != nil {
		return err
	}
	notice := &noticeDraft{quiet: true, afterChange: w.b.TaskChangeID != ""}
	notice.card = store.NoticeCard{BuildID: w.b.ID, BuildKind: w.b.Kind, URL: w.p.LiveURL}
	if notice.nextSpec, err = w.nextSpecOf(ctx, next); err != nil {
		return err
	}
	if err := w.finish(ctx, next, notice); err != nil {
		return err
	}
	return errDone
}

// changeRunDone ends a change's steps run whose run has ended with nothing
// left: each of its plan's steps was told as it went live, so its end tells
// only what is queued now (the plan's next step, short of credits, as a
// change build's step tells it; another change; the spec's next step).
func (w *work) changeRunDone(ctx context.Context, next *store.Build) error {
	c, err := w.changeOf(ctx)
	if err != nil {
		return err
	}
	first, last := w.b.ChangeRunFirst(), w.b.ChangeRunLive()
	span := fmt.Sprintf("step %d of %s is", last, buildtask.ChangeTitle(*c))
	if last > first {
		span = fmt.Sprintf("steps %d to %d of %s are", first, last, buildtask.ChangeTitle(*c))
	}
	if err := w.event(ctx, "The builder's run has ended: %s live.", span); err != nil {
		return err
	}
	notice := &noticeDraft{quiet: true, afterChange: true}
	notice.card = store.NoticeCard{BuildID: w.b.ID, BuildKind: w.b.Kind, URL: w.p.LiveURL}
	w.planCard(&notice.card, *c, last)
	if notice.nextSpec, err = w.nextSpecOf(ctx, next); err != nil {
		return err
	}
	if err := w.finish(ctx, next, notice); err != nil {
		return err
	}
	return errDone
}

// isAre is "is" for a steps build of one step, "are" for several.
func isAre(b store.Build) string {
	if b.LiveThrough > b.FirstStep {
		return "are"
	}
	return "is"
}
