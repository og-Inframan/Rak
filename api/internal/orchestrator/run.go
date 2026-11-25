package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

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

func (w *work) what() string {
	switch w.b.Kind {
	case store.BuildChange:
		return "the change"
	case store.BuildFix:
		return "the fix"
	case store.BuildStep, store.BuildSteps:
		return fmt.Sprintf("step %d", stepOf(w.b))
	}
	return "the app"
}

func (w *work) runStage(ctx context.Context) error {
	if w.b.Kind == store.BuildSteps {
		return w.runSteps(ctx)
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
		why := runEnding(run)
		if w.b.Attempt >= 2 {
			return fail("The builder could not finish %s: %s", w.what(), sentence(why))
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

// startRun starts the build's run, or finds the one it started already.
func (w *work) startRun(ctx context.Context) error {
	input, err := w.runInput(ctx)
	if err != nil {
		return err
	}
	marker := runMarker(w.b.ID, w.b.Attempt)
	input = strings.TrimSpace(input) + "\n\n" + marker
	finder, _ := w.e.infra.(RunFinder)
	agent := w.agentService()
	var run inframan.Run
	for i := 0; ; i++ {
		if finder != nil {
			found, ok, err := finder.FindRun(ctx, agent, marker)
			if err != nil {
				// Without knowing, a run is not started: it might be a second.
				return err
			}
			if ok {
				w.b.RunID = found.ID
				return w.write(ctx)
			}
		}
		if i == 0 {
			// A run is started only while its owner has what the plan's
			// builders need; one started already is followed whatever is
			// left.
			if err := w.creditsToRun(ctx); err != nil {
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
	again := ""
	if w.b.Attempt > 1 {
		again = ", once more"
	}
	switch w.b.Kind {
	case store.BuildChange:
		return w.event(ctx, "The builder is making the change%s.", again)
	case store.BuildFix:
		return w.event(ctx, "The builder is fixing the release%s.", again)
	case store.BuildSteps:
		sp, err := w.spec(ctx)
		if err != nil {
			return err
		}
		words, err := w.taskWords(ctx)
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
		c, err := w.e.store.Change(ctx, w.b.ChangeID)
		if errors.Is(err, store.ErrNotFound) {
			return "", fail("The change request this build is of is gone.")
		}
		if err != nil {
			return "", err
		}
		input = c.Description
	case store.BuildFix:
		text, err := w.fixInput(ctx)
		if err != nil {
			return "", err
		}
		input = text
		// rak_next_task answers it too, from the build.
		w.b.TaskError = text
	default:
		sp, err := w.spec(ctx)
		if err != nil {
			return "", err
		}
		input = stepInput(sp, stepOf(w.b))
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
	revision := 0
	if len(bs) > 0 {
		revision = bs[len(bs)-1].Revision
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
	intro := "The release of your last change failed. Fix what made it fail, so it releases."
	sp, err := w.buildSpec(ctx)
	if err != nil {
		return "", err
	}
	if sp != nil {
		if name := stepName(*sp, stepOf(w.b)); name != "" {
			intro = fmt.Sprintf("You were building %s, and its release failed. Fix what made it fail, so it releases; build nothing of the later steps.", name)
		}
	}
	return intro + "\n\n" + strings.TrimSpace(text), nil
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
		}
		if err := w.wait(ctx); err != nil {
			return inframan.Run{}, err
		}
	}
}

// progressPages is how many pages of a transcript one look reads.
const progressPages = 20

// progress reads the run's transcript on from where it was read to, and
// writes its newest tool call as the build's progress, one line every
// ProgressEvery at most. A transcript that cannot be read now is read on at
// the next look.
func (w *work) progress(ctx context.Context) error {
	for page := 0; page < progressPages; page++ {
		events, next, err := w.e.infra.RunEvents(ctx, w.b.RunID, w.offset)
		if err != nil {
			break
		}
		for _, ev := range events {
			if ev.Kind != "tool" {
				continue
			}
			if words := toolWords(ev.Text); words != "" {
				w.pending = words
			}
		}
		moved := next > w.offset
		w.offset = next
		if !moved || len(events) == 0 {
			break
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

// toolVerbs is what a tool does, as the progress line says it. A tool's
// line from the transcript is its name and what it was about (a path, a
// command, a pattern), never what it wrote or read.
var toolVerbs = map[string]string{
	"read":                       "Reading",
	"write":                      "Writing",
	"edit":                       "Editing",
	"bash":                       "Running",
	"grep":                       "Searching for",
	"glob":                       "Looking for",
	"todo":                       "Planning its work",
	"todowrite":                  "Planning its work",
	"web_fetch":                  "Reading",
	"subagents":                  "Handing work to a helper",
	"platform_open_pull_request": "Opening the pull request",
	"platform_post_message":      "Writing a message",
}

// toolWords is a tool call's line in a few words.
func toolWords(text string) string {
	name, subject, _ := strings.Cut(strings.TrimSpace(text), " ")
	if name == "" {
		return ""
	}
	verb, ok := toolVerbs[name]
	switch {
	case !ok && strings.HasPrefix(name, "inframan_"):
		verb, subject = "Reading Inframan", ""
	case !ok:
		verb, subject = "Using "+name, ""
	case verb == "Planning its work" || verb == "Handing work to a helper" || verb == "Writing a message":
		subject = ""
	}
	line := verb
	if s := strings.TrimSpace(subject); s != "" {
		if verb == "Opening the pull request" {
			line += ": " + s
		} else {
			line += " " + s
		}
	}
	if r := []rune(line); len(r) > 120 {
		line = string(r[:119]) + "…"
	}
	return line
}
