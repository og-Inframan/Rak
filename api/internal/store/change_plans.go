package store

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Change plans (docs/plans/change-plans.md): a change to a live app is a plan
// of one to six steps, each a slice of the app released on its own. One
// acceptance builds the whole plan: each step is a build of kind change of
// its step (Build.ChangeStep), through the first build's loop (run, pull
// request, merge, release, live check), the next step's queued as the one
// before goes live, as far as the account's credits pay. A step whose release
// fails is fixed once; still failing, the plan stops there (ChangeFailed),
// to be resumed or its steps left amended. One plan is built at a time.

// The limits of a plan, in characters.
const (
	MaxChangeTitle           = 80
	MaxChangeStepTitle       = 80
	MaxChangeStepDescription = 2000
	MaxChangeOverview        = 4000
	MaxChangeSteps           = 6
)

// ChangeStep is a step of a change plan, written for the builder.
type ChangeStep struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

// ChangePlan is a change as the planner proposes it: a title, an overview
// (Description) and its steps, and the plan it amends, if any.
type ChangePlan struct {
	Title       string
	Description string
	// Steps are 1 to MaxChangeSteps; none is one step, the plan's
	// description its own.
	Steps []ChangeStep
	// Amends is the plan whose steps not started yet this one replaces.
	Amends string
	// Apps are the apps the change adds to the project, held to
	// AppsProblem with the project's own by the caller.
	Apps []App
	// BugReport is what the customer reported broken, in their words, where
	// the change fixes it: RAK's investigator reproduces it before the
	// builder fixes it (docs/plans/haiku-checker.md). "" for a change that
	// fixes nothing reported.
	BugReport string
	// InvestigationID is the project's earlier investigation of the same
	// problem the planner named for the bug report: its finding is the
	// change's lead, and is reused where the app has not changed since. The
	// caller holds it to the project's.
	InvestigationID string
}

// MaxBugReport is the most of a change's bug report.
const MaxBugReport = 2000

// Problem is why the plan is not one RAK keeps, in a sentence the planner
// can act on; "" for a plan it keeps.
func (p ChangePlan) Problem() string {
	if strings.TrimSpace(p.Description) == "" {
		return "A change needs its description: what to change and why."
	}
	if n := utf8.RuneCountInString(p.Title); n > MaxChangeTitle {
		return fmt.Sprintf("A change's title is at most %d characters; this one is %d.", MaxChangeTitle, n)
	}
	if n := utf8.RuneCountInString(p.Description); n > MaxChangeOverview {
		return fmt.Sprintf("A change's description is at most %d characters; this one is %d.", MaxChangeOverview, n)
	}
	if n := utf8.RuneCountInString(p.BugReport); n > MaxBugReport {
		return fmt.Sprintf("A change's bug_report is at most %d characters; this one is %d.", MaxBugReport, n)
	}
	if p.InvestigationID != "" && strings.TrimSpace(p.BugReport) == "" {
		return "A change names an earlier investigation only with the bug report it fixes."
	}
	if len(p.Steps) > MaxChangeSteps {
		return fmt.Sprintf("A change is at most %d steps; this one has %d. Propose the first %d now, and the rest as the next "+
			"change once this one is done.", MaxChangeSteps, len(p.Steps), MaxChangeSteps)
	}
	for i, st := range p.Steps {
		switch {
		case strings.TrimSpace(st.Title) == "":
			return fmt.Sprintf("Step %d needs its title: what it adds, in a few words.", i+1)
		case strings.TrimSpace(st.Description) == "":
			return fmt.Sprintf("Step %d needs its description: what to build, as the builder should read it.", i+1)
		case utf8.RuneCountInString(st.Title) > MaxChangeStepTitle:
			return fmt.Sprintf("Step %d's title is at most %d characters; this one is %d.", i+1, MaxChangeStepTitle,
				utf8.RuneCountInString(st.Title))
		case utf8.RuneCountInString(st.Description) > MaxChangeStepDescription:
			return fmt.Sprintf("Step %d's description is at most %d characters; this one is %d.", i+1, MaxChangeStepDescription,
				utf8.RuneCountInString(st.Description))
		}
	}
	return ""
}

// Clean is the plan with its words trimmed, and its steps none where they
// are none.
func (p ChangePlan) Clean() ChangePlan {
	out := ChangePlan{Title: strings.TrimSpace(p.Title), Description: strings.TrimSpace(p.Description), Amends: p.Amends,
		BugReport: strings.TrimSpace(p.BugReport), InvestigationID: strings.TrimSpace(p.InvestigationID)}
	for _, a := range p.Apps {
		out.Apps = append(out.Apps, App{Name: strings.TrimSpace(a.Name), Title: strings.TrimSpace(a.Title), For: strings.TrimSpace(a.For)})
	}
	for _, st := range p.Steps {
		out.Steps = append(out.Steps, ChangeStep{Title: strings.TrimSpace(st.Title), Description: strings.TrimSpace(st.Description)})
	}
	return out
}

// readChangeSteps is a change's steps as they are read: those it was kept
// with, or, for a change kept with none (a description alone, or one from
// before plans), one step whose description is the change's.
func readChangeSteps(kept []ChangeStep, description string) []ChangeStep {
	if len(kept) > 0 {
		return kept
	}
	return []ChangeStep{{Title: "", Description: description}}
}

// Unplanned says the change is one step with no title: a description alone,
// as every change was before plans, which the builder is asked for in its
// own words.
func (c ChangeRequest) Unplanned() bool {
	return len(c.Steps) <= 1 && (len(c.Steps) == 0 || c.Steps[0].Title == "")
}

// StepCount is how many steps the plan has: one at least.
func (c ChangeRequest) StepCount() int {
	if len(c.Steps) == 0 {
		return 1
	}
	return len(c.Steps)
}

// StepState is where a step of a change plan is.
type StepState string

const (
	StepPending        StepState = "pending"         // not started
	StepBuilding       StepState = "building"        // its build runs, or is queued to
	StepWaitingCredits StepState = "waiting_credits" // its build waits for the credits to start its run
	StepLive           StepState = "live"            // released and checked: live
	StepFailed         StepState = "failed"          // its build failed past its fix
)

// ChangeStepState is a step's state, when it went live and its pull request,
// and why it failed.
type ChangeStepState struct {
	State  StepState  `json:"state"`
	LiveAt *time.Time `json:"live_at"`
	PRURL  string     `json:"pr_url"`
	Error  string     `json:"error"`
}

// OutOfCreditsPrefix begins the error of a build that waits for credits, or
// ended for them.
const OutOfCreditsPrefix = "out_of_credits: "

// StepOfChange is the step of its change's plan a build builds: a change
// build's, or its fix's, ChangeStep, and step 1 for one made before plans; a
// change's steps run's, the step it is at (Build.ChangeRun); a spec's steps
// build's change task is step 1 (only a change of one step is a task of
// one). 0 for a build of no change.
func StepOfChange(b Build) int {
	switch {
	case b.Kind == BuildSteps && (b.ChangeID != "" || b.TaskChangeID != ""):
		return max(b.ChangeStep, 1)
	case b.ChangeID == "" || (b.Kind != BuildChange && b.Kind != BuildFix):
		return 0
	case b.ChangeStep > 0:
		return b.ChangeStep
	}
	return 1
}

// builds of change id, by step: each step's, oldest first. A step replaced
// by an amendment (from replacedFrom on) counts only the builds made since
// (replacedAt).
func changeBuilds(id string, builds []Build, replacedFrom int, replacedAt *time.Time) map[int][]Build {
	sorted := append([]Build(nil), builds...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].CreatedAt.Before(sorted[j].CreatedAt) })
	out := map[int][]Build{}
	for _, b := range sorted {
		of := b.ChangeID == id && (b.Kind == BuildChange || b.Kind == BuildFix)
		// A steps build holds its change task while it runs, and once it
		// failed at it; one that ended with it left let it go.
		of = of || (b.Kind == BuildSteps && b.TaskChangeID == id && b.Status != BuildSucceeded && b.Status != BuildCancelled)
		if !of {
			continue
		}
		k := StepOfChange(b)
		// A steps run going on builds the plan as it is now: an amendment
		// keeps the step it is at, and the steps after it the run moves on
		// to are the amendment's.
		goingOn := b.Kind == BuildSteps && (b.Status == BuildQueued || b.Status == BuildRunning)
		if replacedFrom > 0 && k >= replacedFrom && replacedAt != nil && b.CreatedAt.Before(*replacedAt) && !goingOn {
			continue
		}
		out[k] = append(out[k], b)
	}
	return out
}

// Replaced is where an amendment last replaced a plan's steps: from step
// From on, only the builds made since At are the plan's.
type Replaced struct {
	From int
	At   *time.Time
}

// ChangeProgress is each step's state of change c, from builds (a project's,
// or c's own; any order), and the step building now (StepNow: building, or
// waiting for credits; 0 for none). A change done
// has every step live; a step's newest build says where it is: queued or
// running (waiting for credits where its error says so), succeeded, or
// failed. A steps build that took c as its task, and has moved on since,
// leaves the change to say it: done. A change's steps run of c says each of
// the plan's steps it put live is live.
func ChangeProgress(c ChangeRequest, builds []Build) ([]ChangeStepState, int) {
	n := c.StepCount()
	byStep := changeBuilds(c.ID, builds, c.Replaced.From, c.Replaced.At)
	// A change's steps run puts the plan's steps live in turn, with no build
	// of each: those through the last it put live are live, whatever its end.
	runLive := 0
	for _, b := range builds {
		if b.ChangeRun() && b.ChangeID == c.ID && b.Status != BuildCancelled {
			runLive = max(runLive, b.ChangeRunLive())
		}
	}
	out := make([]ChangeStepState, n)
	for k := 1; k <= n; k++ {
		st := ChangeStepState{State: StepPending}
		bs := byStep[k]
		if len(bs) > 0 {
			newest := bs[len(bs)-1]
			switch newest.Status {
			case BuildQueued, BuildRunning:
				st.State = StepBuilding
				if strings.HasPrefix(newest.Error, OutOfCreditsPrefix) {
					st.State, st.Error = StepWaitingCredits, strings.TrimPrefix(newest.Error, OutOfCreditsPrefix)
				}
			case BuildSucceeded:
				st.State = StepLive
			case BuildFailed:
				st.State, st.Error = StepFailed, newest.Error
				if strings.HasPrefix(newest.Error, OutOfCreditsPrefix) {
					// A build of before ended for credits.
					st.Error = strings.TrimPrefix(newest.Error, OutOfCreditsPrefix)
				}
			}
		}
		if c.Status == ChangeDone || k <= runLive {
			st.State, st.Error = StepLive, ""
		}
		if st.State == StepLive {
			// When it went live, and its pull request: its newest build that
			// succeeded (a steps build that took it as its task went on, and
			// says neither).
			for i := len(bs) - 1; i >= 0; i-- {
				if bs[i].Status == BuildSucceeded && bs[i].Kind != BuildSteps {
					st.LiveAt, st.PRURL = bs[i].FinishedAt, bs[i].PRURL
					break
				}
			}
		} else if len(bs) > 0 {
			st.PRURL = bs[len(bs)-1].PRURL
		}
		out[k-1] = st
	}
	now := 0
	for k, st := range out {
		if st.State == StepBuilding || st.State == StepWaitingCredits {
			now = k + 1
			break
		}
	}
	return out, now
}

// NextStep is the plan's first step not live (the one to build next, or to
// build again), from its progress; 0 when every one is live.
func (c ChangeRequest) NextStep() int {
	for k, st := range c.Progress {
		if st.State != StepLive {
			return k + 1
		}
	}
	if len(c.Progress) == 0 && c.Status != ChangeDone {
		return 1
	}
	return 0
}

// KeptSteps is how many of a plan's steps an amendment keeps: those live,
// building or waiting for credits, from the first; the rest (a step that
// failed, and every one not started) it replaces.
func KeptSteps(progress []ChangeStepState) int {
	m := 0
	for _, st := range progress {
		if st.State != StepLive && st.State != StepBuilding && st.State != StepWaitingCredits {
			break
		}
		m++
	}
	return m
}

// ErrPlanTooLong is an amendment that would make its plan more than
// MaxChangeSteps steps: the plan moved on since it was proposed. It is
// ErrConflict.
var ErrPlanTooLong = fmt.Errorf("%w: the amended plan would be more than %d steps", ErrConflict, MaxChangeSteps)

// AmendedSteps is plan's steps once amendment is applied (progress the
// plan's): those kept (KeptSteps), then the amendment's, and the step its
// steps replace from. A plan of more than MaxChangeSteps so is refused, with
// why.
func AmendedSteps(plan ChangeRequest, progress []ChangeStepState, amendment ChangeRequest) (steps []ChangeStep, from int, problem string) {
	m := KeptSteps(progress)
	kept := append([]ChangeStep(nil), plan.Steps[:min(m, len(plan.Steps))]...)
	for i := range kept {
		if kept[i].Title == "" {
			// A change of one step kept before plans: its step titled from
			// its words.
			kept[i].Title = clipWords(kept[i].Description, MaxChangeStepTitle)
		}
	}
	steps = kept
	for _, st := range amendment.Steps {
		if st.Title == "" {
			st.Title = clipWords(st.Description, MaxChangeStepTitle)
		}
		steps = append(steps, st)
	}
	if len(steps) > MaxChangeSteps {
		return nil, 0, fmt.Sprintf("The plan has %d steps kept (built, or being built) and the amendment %d, and a plan is at "+
			"most %d.", m, len(amendment.Steps), MaxChangeSteps)
	}
	return steps, m + 1, ""
}

// clipWords is s on one line, at most max characters, cut at a word.
func clipWords(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	cut := string(r[:max-1])
	if i := strings.LastIndex(cut, " "); i > max/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.") + "…"
}

// Resumable says plan c has a step to build again: it failed (at its
// NextStep), or it is accepted with none of its steps building or waiting
// (its last build ended leaving none after it).
func Resumable(c ChangeRequest) bool {
	k := c.NextStep()
	if k < 1 || k > len(c.Progress) || c.StepNow != 0 {
		return false
	}
	st := c.Progress[k-1].State
	switch c.Status {
	case ChangeFailed:
		return true
	case ChangeAccepted:
		return st == StepPending || st == StepFailed
	}
	return false
}

// InProgress says plan c is being made: accepted, with a step left to build
// that has not failed (being built, waiting for credits, or not started).
// One whose step failed waits for a resume or an amendment, and is not.
func (c ChangeRequest) InProgress() bool {
	if c.Status != ChangeAccepted {
		return false
	}
	k := c.NextStep()
	if k < 1 {
		return false
	}
	return k > len(c.Progress) || c.Progress[k-1].State != StepFailed
}
