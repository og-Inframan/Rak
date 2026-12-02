// Package buildtask is what a builder is told to do next, in the one form
// both sides of the loop use (docs/plans/builder-loop.md): the orchestrator
// gives a run its first task in the run's input, and RAK's MCP server
// answers rak_next_task with each later one. Both say a task in the same
// words, from the same store rows.
package buildtask

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// Kind is what an answer of rak_next_task asks of the builder.
type Kind string

const (
	// KindStep is a step of the spec to build.
	KindStep Kind = "step"
	// KindChange is a change the owner accepted meanwhile.
	KindChange Kind = "change"
	// KindFix is a fix of a release that failed, its error quoted.
	KindFix Kind = "fix"
	// KindWait is RAK still putting the last pull request live: call again.
	KindWait Kind = "wait"
	// KindDone is nothing left for the run: end it with its summary.
	KindDone Kind = "done"
)

// Answer is rak_next_task's answer: the task and what to do, in a sentence
// or two the builder acts on (WhatToDo).
type Answer struct {
	Task Kind `json:"task"`
	// ID is the task's id (TaskID), which the builder names as
	// published.task_id when it says what it published for it: RAK takes
	// what it says only of the task it is at now.
	ID string `json:"task_id,omitempty"`
	// Investigation is RAK's investigator's report of the bug a change
	// fixes, and the earlier finding it started from (InvestigationText),
	// where it has one.
	Investigation string `json:"investigation,omitempty"`
	// Step and Of are a step's number and the spec's steps, for a step and
	// a fix of one; Title and Description the step's.
	Step        int    `json:"step,omitempty"`
	Of          int    `json:"of,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	// Change is the change asked for, for a change and a fix of one.
	Change string `json:"change,omitempty"`
	// Error is the failed release's failure, for a fix.
	Error string `json:"error,omitempty"`
	// Seconds is how soon to call again, for a wait.
	Seconds int `json:"seconds,omitempty"`
	// WhatToDo is the task in words.
	WhatToDo string `json:"what_to_do"`
}

// MaxError is the most of a release's failure a fix task quotes.
const MaxError = 6000

// What a step is told of the app's server (docs/plans/live-build.md): the
// app is one service, web, its pages alone until a step needs the server,
// which RAK declares in inframan.yaml before that step is built.
const (
	// ServerLine is a step that needs the server, which the app has.
	ServerLine = "It needs the app's server, which the app has (web is one server, as inframan.yaml says): build its data in " +
		"the backend, backend/, with the database in DATABASE_URL, and its pages in the frontend."
	// EngineServerLine is a step that needs the server, which the app has
	// as rak-engine (docs/plans/engine-switch.md): ServerLine for an app
	// whose backend is its backend/app.yaml.
	EngineServerLine = "It needs the app's server, which the app has as rak-engine (web is one server, as inframan.yaml says, and " +
		"backend/app.yaml is its whole backend): add the step's data, rules and flows to app.yaml, checked with rak_check_app_yaml, " +
		"make frontend/src/rak/engine.ts from it with `sh .rak/client.sh` (rak_engine_client, written as it comes), and build its pages in the frontend, calling the server " +
		"only through that client. Its admin is the engine's, at /admin and every path under it: route no page there (an " +
		"owner's page goes under /owner/)."
	// EngineAdminLine is what a change of an app whose server is rak-engine
	// is told of the pages of its own at /admin, which the code map names
	// where it has any (.rak/admin-routes.sh): the change moves them.
	EngineAdminLine = "Where `" + MapCommand + "` names pages or links of the app's own at /admin, move them under /owner/ " +
		"in this change (shown to the owner alone), or delete one the engine's admin shows already: the engine answers " +
		"/admin and every path under it, so they never show (.rak/guide.md's The engine)."
	// FrontendLine is a step that needs no server: the frontend's alone, so
	// its run never builds or tests the backend.
	FrontendLine = "It is the frontend alone: it needs no server, so build it in frontend/, and leave backend/ as it is, " +
		"never building or testing it."
	// NoServerLine is a step that needs the server on a plan that gives the
	// app none yet: it is built as the frontend alone.
	NoServerLine = "The app's plan gives it no server yet, so build this step in the frontend alone and save nothing: where it " +
		"would save something (a booking, an order, a form), let visitors reach the business another way for now, by a call " +
		"or a WhatsApp link. " + FrontendLine
)

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "!") && !strings.HasSuffix(s, "?") {
		s += "."
	}
	return s
}

// Step is step n of the spec as a task of a run that goes on to the next
// one: build it alone, on the steps before it, live already.
func Step(sp store.Spec, n int) Answer {
	steps := sp.Steps
	if n < 1 || n > len(steps) {
		return Answer{Task: KindStep, Step: n, WhatToDo: "Build the app SPEC.md describes."}
	}
	st := steps[n-1]
	a := Answer{Task: KindStep, Step: n, Of: len(steps), Title: clean(st.Title), Description: strings.TrimSpace(st.Description)}
	var b strings.Builder
	fmt.Fprintf(&b, "Build step %d of %d: %s", n, len(steps), sentence(a.Title))
	if d := clean(a.Description); d != "" {
		b.WriteString(" " + sentence(d))
	}
	if st.Backend {
		// A steps run builds a step that needs the server only once the app
		// has it: RAK ends the run before one that would not.
		b.WriteString(" " + ServerLine)
	}
	switch {
	case n == 2:
		b.WriteString(" Step 1 is live: extend what is there.")
	case n > 2:
		fmt.Fprintf(&b, " Steps 1 to %d are live: extend what is there.", n-1)
	}
	if n < len(steps) {
		b.WriteString(" Build nothing of the later steps, and nothing that gets in their way.")
	} else {
		b.WriteString(" It is the last step: once it is live, the app is everything SPEC.md describes.")
	}
	b.WriteString(" " + StepStart(sp, n))
	fmt.Fprintf(&b, ` Open its pull request titled "Step %d: …", then call rak_next_task with it.`, n)
	b.WriteString(" " + NoneLine)
	a.WhatToDo = b.String()
	return a
}

// NoneLine is what a builder does with a task its app has done already: it
// changes nothing and says why, which RAK counts as the task done.
const NoneLine = `If the app on main does all of it already (a pull request before built it), change nothing and open no pull request: ` +
	`call rak_next_task with {"published": {"none": "<why, in a line>"}}.`

// Change is a change the owner asked for, as a task.
func Change(c store.ChangeRequest) Answer {
	desc := strings.TrimSpace(c.Description)
	return Answer{Task: KindChange, Change: desc, WhatToDo: "Make this change the owner asked for, and nothing else: " +
		sentence(clean(desc)) + " Where it and SPEC.md disagree, it wins. Add tests for what you change. " + ChangeStart + " " +
		`Open its pull request titled "Change: …", then call rak_next_task with it. ` + NoneLine}
}

// Fix is a fix of a release that failed: of step n of the spec (sp nil, or
// n 0, for a change's), its failure quoted.
func Fix(sp *store.Spec, n int, change, failure string) Answer {
	failure = strings.TrimSpace(failure)
	if r := []rune(failure); len(r) > MaxError {
		failure = string(r[:MaxError]) + "…"
	}
	a := Answer{Task: KindFix, Change: strings.TrimSpace(change), Error: failure}
	what := "your last change"
	if sp != nil && n >= 1 && n <= len(sp.Steps) {
		a.Step, a.Of, a.Title = n, len(sp.Steps), clean(sp.Steps[n-1].Title)
		what = fmt.Sprintf("step %d of %d, %s,", n, len(sp.Steps), a.Title)
	}
	a.WhatToDo = fmt.Sprintf("The release of %s failed: find what made it fail, make the smallest fix, and run the same build or test "+
		"until it passes. Change nothing else. %s", what, FixStart)
	if a.Step > 0 {
		a.WhatToDo += fmt.Sprintf(` Open its pull request titled "Fix step %d: …", then call rak_next_task with it.`, a.Step)
	} else {
		a.WhatToDo += ` Open its pull request titled "Fix: …", then call rak_next_task with it.`
	}
	return a
}

// Wait is RAK still putting the last pull request live, or its server not
// there to answer: call again, seconds from now where it says (a call made at
// once would find the server still restarting, and fail).
func Wait(why string, seconds int) Answer {
	again := "Call rak_next_task again, with {}."
	if seconds > 0 {
		again = fmt.Sprintf("Wait %d seconds (`sleep %d`), then call rak_next_task again, with {}.", seconds, seconds)
	}
	return Answer{Task: KindWait, Seconds: seconds, WhatToDo: sentence(why) + " " + again}
}

// Recheck is a pull request the builder reported that RAK has not taken (it
// cannot see it among the run's open ones, or has not started on it): wait,
// check it, then report it again for task taskID. Reporting it again is
// safe: one RAK has already is not taken twice.
func Recheck(why string, seconds, pr int, taskID string) Answer {
	return Answer{Task: KindWait, Seconds: seconds, WhatToDo: sentence(why) + fmt.Sprintf(
		" Wait %d seconds (`sleep %d`), then check pull request #%d is this run's own, still open and not a draft, "+
			"and report it again: call rak_next_task with {\"published\": {\"task_id\": %q, \"pr\": %d}}. "+
			"Where it is not, open the task's pull request and report that one.", seconds, seconds, pr, taskID, pr)}
}

// Done is nothing left for the run.
func Done(why string) Answer {
	return Answer{Task: KindDone, WhatToDo: sentence(why) + " End the run with a short summary: what you did and tested, and anything left undone."}
}

// ServerLineFor is what a step that needs the server is told of it, as the
// app has it: rak-engine, or a Go backend (any other backend).
func ServerLineFor(backend store.Backend) string {
	if backend == store.BackendEngine {
		return EngineServerLine
	}
	return ServerLine
}

// ForBackend is the answer as it is told to the builder of an app whose
// server is backend: a step's server line its form's, and a change of an
// engine app told to move its pages at /admin (EngineAdminLine).
func (a Answer) ForBackend(backend store.Backend) Answer {
	if line := ServerLineFor(backend); line != ServerLine {
		a.WhatToDo = strings.Replace(a.WhatToDo, ServerLine, line, 1)
	}
	if backend == store.BackendEngine && a.Task == KindChange && !strings.Contains(a.WhatToDo, EngineAdminLine) {
		a.WhatToDo = WithEngineAdminLine(a.WhatToDo)
	}
	return a
}

// WithEngineAdminLine is a change's task with EngineAdminLine after its
// first paragraph: before what follows it (RAK's investigator's report).
func WithEngineAdminLine(task string) string {
	if i := strings.Index(task, "\n\n"); i >= 0 {
		return strings.TrimSpace(task[:i]) + " " + EngineAdminLine + task[i:]
	}
	return strings.TrimSpace(task) + " " + EngineAdminLine
}

// Input is the task as a run's input says it: what to do, and the failure
// a fix mends.
func (a Answer) Input() string {
	if a.Task == KindFix && a.Error != "" {
		return a.WhatToDo + "\n\n" + a.Error
	}
	return a.WhatToDo
}

// OfBuild is a build's current task: a steps build's, or the one task of
// any other build, with its id (TaskID). spec is the build's spec (nil for
// a change, or a fix of one), change its change request (or a steps build's
// change task's).
func OfBuild(b store.Build, spec *store.Spec, change *store.ChangeRequest) Answer {
	return ofBuild(b, spec, change).WithID(TaskID(b))
}

func ofBuild(b store.Build, spec *store.Spec, change *store.ChangeRequest) Answer {
	if b.Kind == store.BuildMoveToEngine {
		// The run's input names the app's tables; the brief is the same.
		return Move(MoveFacts{})
	}
	if b.Kind == store.BuildWalkthrough {
		// The run's input names the project's apps and its server, as
		// rak_next_task does (WalkthroughOf); most apps' server is the
		// engine's.
		return Walkthrough(Apps{}, store.BackendEngine)
	}
	kind, step := b.Task, b.Step
	if b.Kind != store.BuildSteps {
		switch b.Kind {
		case store.BuildChange:
			kind = store.TaskChange
		case store.BuildFix:
			kind = store.TaskFix
		default:
			kind = store.TaskStep
			if step == 0 {
				step = 1
			}
		}
	}
	switch kind {
	case store.TaskChange:
		if change == nil {
			return Answer{Task: KindChange, WhatToDo: "Make the change the run's input asks for. " + NoneLine}
		}
		switch {
		case b.Kind == store.BuildChange:
			// A step of its plan (the change itself, for one of one step).
			return ChangeStep(*change, store.StepOfChange(b))
		case b.ChangeRun():
			// The step of its plan a change's steps run is at.
			return ChangeRunStep(*change, store.StepOfChange(b))
		}
		return Change(*change)
	case store.TaskFix:
		desc := ""
		if change != nil {
			desc = change.Description
		}
		if IsCheckIssues(b.TaskError) {
			// The issues RAK's checker found in the work live now.
			if change != nil || b.ChangeID != "" || b.ChangeRun() {
				return CheckFix(nil, 0, b.TaskError)
			}
			return CheckFix(spec, step, b.TaskError)
		}
		if b.ChangeRun() && change != nil {
			return ChangeStepFix(*change, store.StepOfChange(b), b.TaskError)
		}
		if change != nil || b.ChangeID != "" {
			return Fix(nil, 0, desc, b.TaskError)
		}
		return Fix(spec, step, "", b.TaskError)
	case store.TaskStep:
		if spec == nil {
			return Answer{Task: KindStep, Step: step, WhatToDo: "Build the step the run's input names."}
		}
		return Step(*spec, step)
	}
	return Done("The run has nothing left to build")
}

// Reader is what Next reads of the store.
type Reader interface {
	Spec(ctx context.Context, id string) (store.Spec, error)
	Change(ctx context.Context, id string) (store.ChangeRequest, error)
}

// Next is rak_next_task's answer for build b as the store has it now, and
// whether it is ready: false while RAK still puts the run's last pull
// request live, when the caller waits and asks again. published is the pull
// request the caller says it has just opened, 0 for none.
//
// A steps build answers its current task until the run has published it:
// the run's pull request found (PRNumber), or the builder's word of it
// (PublishedSeq, for its task), or its word that the task needed no change
// (PublishedNone). The orchestrator moves the task on as the one before
// goes live, or fails to (a fix, first), or as the builder said it changed
// nothing, so its next answer is ready then. Any other build has one task:
// its own, until its run has reported on it (a pull request, or no change),
// then done: RAK merges and releases a pull request once the run ends. A
// run is never handed back a task it has reported on.
func Next(ctx context.Context, st Reader, b store.Build, published int) (Answer, bool, error) {
	if b.Status != store.BuildQueued && b.Status != store.BuildRunning {
		return Done("RAK's build of this run has ended"), true, nil
	}
	if b.Kind != store.BuildSteps {
		switch {
		case published > 0 || (b.Reported() && b.PublishedPR > 0):
			return Done("RAK merges and releases your pull request once this run ends"), true, nil
		case b.ReportedNone() != "" && b.Kind == store.BuildMoveToEngine:
			return Done(moveStoppedWords), true, nil
		case b.ReportedNone() != "":
			return Done("RAK has your word that the task needed no change, and counts it done"), true, nil
		}
		return of(ctx, st, b)
	}
	if b.Task == "" {
		if b.ChangeRun() {
			return Done("Nothing is left for this run to build"), true, nil
		}
		return Done("Every step is live, and nothing else waits"), true, nil
	}
	reported := b.PublishedSeq == b.TaskSeq && (b.PublishedPR > b.LastPR || b.PublishedNone != "")
	inFlight := b.PRNumber > 0 || reported || published > b.LastPR
	if inFlight {
		return Answer{}, false, nil
	}
	return of(ctx, st, b)
}

// of is the build's current task, its spec and change read.
func of(ctx context.Context, st Reader, b store.Build) (Answer, bool, error) {
	var spec *store.Spec
	if b.SpecID != "" {
		sp, err := st.Spec(ctx, b.SpecID)
		switch {
		case err == nil:
			spec = &sp
		case !errors.Is(err, store.ErrNotFound):
			return Answer{}, false, err
		}
	}
	var change *store.ChangeRequest
	if id := b.TaskChangeID; id != "" || b.ChangeID != "" {
		if id == "" {
			id = b.ChangeID
		}
		c, err := st.Change(ctx, id)
		switch {
		case err == nil:
			change = &c
		case !errors.Is(err, store.ErrNotFound):
			return Answer{}, false, err
		}
	}
	return OfBuild(b, spec, change), true, nil
}
