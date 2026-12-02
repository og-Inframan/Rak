package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/og-inframan/rak/api/internal/store"
)

// Change plans (docs/plans/change-plans.md): rak_propose_change proposes a
// change to the live app as a plan of one to six steps, each built through
// the first build's loop, one after another, as far as the customer's
// credits pay. One plan is made at a time: while one is, a change is either
// an amendment of its steps left (amends), or waits for it. get_project,
// get_build_status and project_now give each plan with its steps' states. A
// plan can give the project more apps besides its main one (apps.go).

// changePlanView is a change plan as the planner reads it: its words, and
// each step's state.
type changePlanView struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description"`
	Status      string `json:"status"`
	// Amends is the plan whose steps left this change replaces, once
	// accepted.
	Amends string `json:"amends,omitempty"`
	// Apps are the apps the change adds to the project, or renames.
	Apps  []appView        `json:"apps,omitempty"`
	Steps []changeStepView `json:"steps"`
	// StepNow is the step being built, or waiting for credits; none while
	// none is.
	StepNow int `json:"step_now,omitempty"`
	// InvestigationID is the earlier investigation named for its bug report.
	InvestigationID string `json:"investigation_id,omitempty"`
}

// changeStepView is a step of a change plan: its words, and its state
// (pending, building, waiting_credits, live or failed), when it went live
// and why it failed or waits.
type changeStepView struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	State       string `json:"state"`
	LiveAt      string `json:"live_at,omitempty"`
	Error       string `json:"error,omitempty"`
}

// A list of plans holds the newest maxListedChanges, each its description
// clipped to maxListedChange and its steps' titles and states, none of
// their descriptions.
const (
	maxListedChange  = 300
	maxListedChanges = 5
)

// changePlanOf is change c as the planner reads it: its steps in full where
// full, else their titles and states, and its description clipped to max.
func changePlanOf(c store.ChangeRequest, full bool, max int) changePlanView {
	v := changePlanView{ID: c.ID, Title: c.Title, Description: clipText(c.Description, max), Status: string(c.Status),
		Amends: c.Amends, Apps: appViews(c.Apps), StepNow: c.StepNow, Steps: make([]changeStepView, 0, c.StepCount()),
		InvestigationID: c.InvestigationID}
	steps := c.Steps
	if len(steps) == 0 {
		steps = []store.ChangeStep{{Description: c.Description}}
	}
	for i, st := range steps {
		sv := changeStepView{Title: st.Title, State: string(store.StepPending)}
		if full && (!c.Unplanned() || st.Description != c.Description) {
			sv.Description = st.Description
		}
		if i < len(c.Progress) {
			p := c.Progress[i]
			sv.State, sv.Error = string(p.State), p.Error
			if p.LiveAt != nil {
				sv.LiveAt = p.LiveAt.UTC().Format("2006-01-02T15:04:05Z")
			}
		}
		if c.UndoneFrom > 0 && i+1 >= c.UndoneFrom && sv.State == string(store.StepLive) {
			// Live once, and taken out by a going back to an earlier version.
			sv.State = stepUndone
		}
		v.Steps = append(v.Steps, sv)
	}
	return v
}

// proposedPlanOf is the plan a call of rak_propose_change proposes: title,
// description (the overview, or the whole change), steps, amends and apps,
// or why it is refused. The apps are held to the project's own by
// proposeChange.
func proposedPlanOf(args map[string]any) (store.ChangePlan, string) {
	if why := unexpected(args, "title", "description", "steps", "amends", "apps", "bug_report", "investigation_id"); why != "" {
		return store.ChangePlan{}, why
	}
	description, why := text(args, "description", MaxDescription)
	if why != "" {
		return store.ChangePlan{}, why
	}
	title, why := field(args, "title", "title", store.MaxChangeTitle, false)
	if why != "" {
		return store.ChangePlan{}, why
	}
	amends, why := field(args, "amends", "amends", 64, false)
	if why != "" {
		return store.ChangePlan{}, why
	}
	apps, _, why := appsOf(args)
	if why != "" {
		return store.ChangePlan{}, why
	}
	report, why := field(args, "bug_report", "bug_report", store.MaxBugReport, false)
	if why != "" {
		return store.ChangePlan{}, why
	}
	investigation, why := field(args, "investigation_id", "investigation_id", 64, false)
	if why != "" {
		return store.ChangePlan{}, why
	}
	if investigation != "" && strings.TrimSpace(report) == "" {
		return store.ChangePlan{}, "investigation_id goes with bug_report: name an earlier investigation only for a change that " +
			"fixes something reported broken."
	}
	plan := store.ChangePlan{Title: title, Description: description, Amends: amends, Apps: apps, BugReport: report,
		InvestigationID: investigation}
	if v, ok := args["steps"]; !ok || v == nil {
		return plan, ""
	}
	items, why := list(args, "steps", "steps", 1, math.MaxInt)
	if why != "" {
		return store.ChangePlan{}, why
	}
	if len(items) > store.MaxChangeSteps {
		return store.ChangePlan{}, fmt.Sprintf("A change is at most %d steps; this one has %d. Propose the first %d now, the "+
			"most useful first, and the rest as the next change once this one is done.", store.MaxChangeSteps, len(items),
			store.MaxChangeSteps)
	}
	for i, item := range items {
		path := fmt.Sprintf("steps[%d]", i)
		m, why := object(item, path)
		if why == "" {
			why = unexpectedAt(m, path, "title", "description")
		}
		if why != "" {
			return store.ChangePlan{}, why
		}
		stepTitle, why := field(m, "title", path+".title", store.MaxChangeStepTitle, true)
		if why != "" {
			return store.ChangePlan{}, why
		}
		stepDescription, why := field(m, "description", path+".description", store.MaxChangeStepDescription, true)
		if why != "" {
			return store.ChangePlan{}, why
		}
		plan.Steps = append(plan.Steps, store.ChangeStep{Title: stepTitle, Description: stepDescription})
	}
	if plan.Title == "" && plan.Amends == "" {
		return store.ChangePlan{}, "title is required with steps: the change in a few words, as the customer sees it."
	}
	return plan, ""
}

// planName is plan c as a sentence names it: "the change Seller portal", or
// "the change" for one with no title.
func planName(c store.ChangeRequest) string {
	if t := strings.TrimSpace(c.Title); t != "" {
		return "the change " + t
	}
	return "the change"
}

// stepTitled is step k of plan c with its title in brackets, for a
// sentence: "step 2 of 4 (Add the products page)".
func stepTitled(c store.ChangeRequest, k int) string {
	words := fmt.Sprintf("step %d of %d", k, c.StepCount())
	if k >= 1 && k <= len(c.Steps) {
		if t := strings.TrimRight(strings.TrimSpace(c.Steps[k-1].Title), "."); t != "" {
			words += " (" + t + ")"
		}
	}
	return words
}

// planWhereWords is where plan c is, in a sentence the planner passes on:
// the step being built or waiting for credits, or the step that failed, and
// how many steps are live.
func planWhereWords(c store.ChangeRequest) string {
	live := 0
	for _, st := range c.Progress {
		if st.State == store.StepLive {
			live++
		}
	}
	var where string
	switch k := c.StepNow; {
	case k > 0 && k <= len(c.Progress) && c.Progress[k-1].State == store.StepWaitingCredits:
		where = stepTitled(c, k) + " waits for credits, and starts once they come"
	case k > 0:
		where = stepTitled(c, k) + " is being built"
	default:
		k = c.NextStep()
		switch {
		case k < 1:
			where = "every step is live"
		case k <= len(c.Progress) && c.Progress[k-1].State == store.StepFailed:
			where = stepTitled(c, k) + " failed"
		default:
			where = stepTitled(c, k) + " is next"
		}
	}
	lives := fmt.Sprintf("%d of its %d steps are live", live, c.StepCount())
	if live == 1 {
		lives = fmt.Sprintf("1 of its %d steps is live", c.StepCount())
	}
	return fmt.Sprintf("%s: %s, and %s", planName(c), where, lives)
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// heldByARun says plan c is built as a task of a steps build of the spec
// that runs or is queued: one run builds it with the app's steps, so it has
// no steps left to change. A change's steps run of c is not: it reads the
// plan as each of its steps begins, so an amendment's steps are the ones it
// builds next.
func heldByARun(builds []store.Build, c store.ChangeRequest) bool {
	for _, b := range builds {
		if b.Kind == store.BuildSteps && !b.ChangeRun() && b.TaskChangeID == c.ID && (b.Status == store.BuildQueued || b.Status == store.BuildRunning) {
			return true
		}
	}
	return false
}

// amendmentRefusal is why plan cannot amend amended (one of the project's
// plans, nil where amends names none of them), "" where it can: a plan being
// made, or stopped at a step that failed, with room for plan's steps after
// those it keeps.
func amendmentRefusal(plan store.ChangePlan, amended *store.ChangeRequest, builds []store.Build) string {
	if amended == nil {
		return "amends names no change plan of this project. Send the id of the plan being made (get_project's change.id), " +
			"or leave amends out to propose a new change."
	}
	if amended.Status != store.ChangeAccepted && amended.Status != store.ChangeFailed {
		return fmt.Sprintf("amends names %s, which is %s, so it has no steps left to change. Leave amends out to propose a new change.",
			planName(*amended), amended.Status)
	}
	if amended.Status == store.ChangeAccepted && amended.NextStep() < 1 {
		return fmt.Sprintf("amends names %s, whose steps are all live, so it has no steps left to change. Leave amends out "+
			"to propose a new change.", planName(*amended))
	}
	if heldByARun(builds, *amended) {
		return fmt.Sprintf("%s is being built in one run with the app's steps, so it has no steps left to change. Propose what "+
			"to add once it is done: get_build_status follows it.", upperFirst(planName(*amended)))
	}
	kept := store.KeptSteps(amended.Progress)
	n := max(len(plan.Steps), 1)
	if kept+n > store.MaxChangeSteps {
		if kept >= store.MaxChangeSteps {
			return fmt.Sprintf("All %d steps of %s are built or being built, and a plan is at most %d: propose what to add as "+
				"the next change once it is done.", kept, planName(*amended), store.MaxChangeSteps)
		}
		return fmt.Sprintf("%s keeps its %d steps built or being built, and a plan is at most %d, so its new steps are at most "+
			"%d; this amendment has %d. Send at most %d, and the rest as the next change once it is done.",
			upperFirst(planName(*amended)), kept, store.MaxChangeSteps, store.MaxChangeSteps-kept, n, store.MaxChangeSteps-kept)
	}
	return ""
}

// inProgressRefusal is the refusal of a new plan while plan c is being
// made: wait for it, or amend its steps left.
func inProgressRefusal(c store.ChangeRequest) string {
	return fmt.Sprintf("A change to the app is being made now (%s). A new change waits until it is done: tell the customer "+
		"so, and propose it then. To change the steps of it not started yet, send them now with amends: %q, and only "+
		"what replaces those steps.", planWhereWords(c), c.ID)
}

// proposeChange is rak_propose_change: a change plan proposed for the
// customer to accept, a new one or an amendment of the plan being made.
func (s *server) proposeChange(ctx context.Context, p store.Project, args map[string]any) map[string]any {
	redesignID, why := field(args, "redesign_id", "redesign_id", 64, false)
	if why != "" {
		return refusal(why)
	}
	if redesignID != "" {
		rest := make(map[string]any, len(args))
		for k, v := range args {
			if k != "redesign_id" {
				rest[k] = v
			}
		}
		args = rest
	}
	plan, why := proposedPlanOf(args)
	if why != "" {
		return refusal(why)
	}
	if p.Status != store.ProjectLive && p.Status != store.ProjectChanging {
		return refusal("A change is proposed only for a live app, and this one is " + string(p.Status) + ".")
	}
	var redesign store.Redesign
	if redesignID != "" {
		if plan.Amends != "" || plan.BugReport != "" {
			return refusal("A redesign is a change of its own: leave amends and bug_report out with redesign_id.")
		}
		r, why, err := s.redesignToBuild(ctx, p, redesignID)
		switch {
		case err != nil:
			s.log.Error("mcp: propose_change: the redesign could not be read", "project", p.ID, "err", err)
			return refusal(unreadable)
		case why != "":
			return refusal(why)
		}
		redesign = r
	}
	if why := changeAppsProblem(p, plan); why != "" {
		return refusal(why)
	}
	if plan.InvestigationID != "" {
		switch why, err := s.namedInvestigationProblem(ctx, p, plan.InvestigationID); {
		case err != nil:
			return refusal(unreadable)
		case why != "":
			return refusal(why)
		}
	}
	if len(plan.Apps) > 0 {
		owner, err := s.planOf(ctx, p)
		if err != nil {
			return refusal(unreadable)
		}
		switch why, err := s.appRoomProblem(ctx, p, owner, plan.Apps); {
		case err != nil:
			return refusal(unreadable)
		case why != "":
			return refusal(why)
		}
	}
	texts := []string{plan.Title, plan.Description}
	for _, st := range plan.Steps {
		texts = append(texts, st.Title, st.Description)
	}
	if why := s.mentionsReference(ctx, p.ID, append(texts, appsTexts(plan.Apps)...)...); why != "" {
		return refusal(why)
	}
	plans, err := s.store.ChangesOf(ctx, p.ID)
	if err != nil {
		return refusal(unreadable)
	}
	var note string
	if plan.Amends != "" {
		builds, err := s.store.BuildsOf(ctx, p.ID)
		if err != nil {
			return refusal(unreadable)
		}
		var amended *store.ChangeRequest
		for i := range plans {
			if plans[i].ID == plan.Amends {
				amended = &plans[i]
			}
		}
		if why := amendmentRefusal(plan, amended, builds); why != "" {
			return refusal(why)
		}
		note = amendmentNote(*amended, max(len(plan.Steps), 1))
	} else {
		if note, why = s.newPlanNote(ctx, p, plan, plans); why != "" {
			return refusal(why)
		}
	}
	ch, err := s.store.ProposeChangePlan(ctx, p.ID, plan)
	switch {
	case errors.Is(err, store.ErrNotFound) && plan.Amends != "":
		return refusal("amends names no change plan of this project. Send the id of the plan being made (get_project's change.id).")
	case errors.Is(err, store.ErrConflict):
		return refusal("The change could not be proposed while the project is " + string(p.Status) + ".")
	case err != nil:
		s.log.Error("mcp: propose_change", "err", err)
		return refusal("RAK could not keep the change just now. Try again in a moment.")
	}
	if redesign.ID != "" {
		note += s.linkRedesign(ctx, p, redesign, ch.ID)
	}
	out := map[string]any{"change_id": ch.ID, "steps": ch.StepCount(), "note": note + changeAppsNote(p.Apps, plan.Apps)}
	if len(plan.Apps) > 0 {
		out["apps"] = appViews(plan.Apps)
	}
	return result(out)
}

// namedInvestigationProblem is why propose_change's investigation_id names
// no earlier investigation the change can start from, "" where it does: one
// of this project's that has its report.
func (s *server) namedInvestigationProblem(ctx context.Context, p store.Project, id string) (string, error) {
	invs, ok := s.store.(store.InvestigationStore)
	if !ok {
		return "RAK keeps no investigations here: leave investigation_id out.", nil
	}
	inv, err := invs.Investigation(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && inv.ProjectID != p.ID) {
		return "investigation_id names no investigation of this project: take its id from get_project's investigations, or " +
			"leave it out.", nil
	}
	if err != nil {
		return "", err
	}
	if !inv.Reported() {
		return fmt.Sprintf("Investigation %s has no report (it is %s): name one that reported, or leave investigation_id out; "+
			"RAK investigates the bug report itself.", id, investigationStatusWords(inv)), nil
	}
	return "", nil
}

// engineMoveBusy is propose_change's refusal while RAK moves the app onto its
// new engine: one build of a project runs at a time, and the move is RAK's
// own, not a change of the customer's being made.
const goingBackBusy = "RAK is taking this app back to an earlier version now, as the customer asked on their project's " +
	"page. Propose the change once it is done, in a few minutes (get_project's going_back goes away), on the app as it " +
	"is then, and tell the customer so."

const engineMoveBusy = "RAK is moving this app's backend onto its new engine now. It is RAK's own work on the app, " +
	"not a change of the customer's: nothing of theirs has stopped. Propose the change once the move is done, in a " +
	"few minutes (get_build_status's engine_move goes away), and tell the customer so."

// changeAppsProblem is the refusal of a change's apps, "" where they are the
// project's to have: at most store.MaxApps with its own, and each new one
// named by a step that builds its pages (the description, for a change of
// one step with none).
func changeAppsProblem(p store.Project, plan store.ChangePlan) string {
	if len(plan.Apps) == 0 {
		return ""
	}
	if why := appsWithProject(p.Apps, plan.Apps); why != "" {
		return why
	}
	texts := []string{plan.Description}
	if len(plan.Steps) > 0 {
		texts = texts[:0]
		for _, st := range plan.Steps {
			texts = append(texts, st.Title+"\n"+st.Description)
		}
	}
	return unnamedApp(p.Apps, plan.Apps, texts, "step")
}

// changeAppsNote is what a change's note says of its apps, "" for none:
// those it adds, each at its own address once released, and those whose
// title or sentence it changes.
func changeAppsNote(have, more []store.App) string {
	var added, renamed []store.App
	for _, a := range more {
		if _, ok := store.AppNamed(have, a.Name); ok {
			renamed = append(renamed, a)
		} else {
			added = append(added, a)
		}
	}
	var note string
	if len(added) > 0 {
		note += fmt.Sprintf(" Accepted, it gives the project %s %s besides the main app, each at its own address once the "+
			"step that builds it is live, sharing the app's data and sign-in: tell the customer so.",
			theApps(len(added)), appsWords(added))
	}
	if len(renamed) > 0 {
		note += fmt.Sprintf(" It gives %s %s the title and sentence it shows; their addresses stay as they are.",
			theApps(len(renamed)), appsWords(renamed))
	}
	return note
}

// newPlanNote is what to tell the customer of a new change plan, or why it
// is refused: a change that only asks for a step of the spec live already,
// and one asked while another plan is being made.
func (s *server) newPlanNote(ctx context.Context, p store.Project, plan store.ChangePlan, plans []store.ChangeRequest) (string, string) {
	if len(plan.Steps) == 0 {
		live, spec, err := s.projectLive(ctx, p.ID, nil)
		if err != nil {
			return "", unreadable
		}
		if n := askedStep(plan.Description, spec); n > 0 && n <= live {
			return "", liveStepWords(n, *spec, live)
		}
	}
	for _, c := range plans {
		if c.InProgress() {
			return "", inProgressRefusal(c)
		}
	}
	// While a later step of the app is built, a change waits for it; while a
	// change is made, the next one is proposed once it is done.
	var waitsFor string
	b, err := s.store.ActiveBuild(ctx, p.ID)
	if err == nil && b.Kind == store.BuildWalkthrough {
		// RAK's walkthrough of the app, a few minutes of its own: a change
		// accepted meanwhile runs once it is done.
		err = store.ErrNotFound
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		if p.Status == store.ProjectChanging {
			return "", "A change to the app is being made now. Propose the next one once it is done: get_build_status follows it."
		}
	case err != nil:
		return "", unreadable
	case b.Kind == store.BuildMoveToEngine:
		return "", engineMoveBusy
	case b.Kind == store.BuildRestore:
		return "", goingBackBusy
	case b.Step > 0:
		if waitsFor, err = s.stepWords(ctx, b); err != nil {
			return "", unreadable
		}
	default:
		return "", "A change to the app is being made now. Propose the next one once it is done: get_build_status follows it."
	}
	n := max(len(plan.Steps), 1)
	note := "The change is shown to the customer to accept. Nothing changes until they accept it: tell them " +
		"to read it and accept it, or say what to change."
	if n > 1 {
		note = fmt.Sprintf("The plan is shown to the customer to accept, its %d steps on one card. Nothing changes until "+
			"they accept it. Accepted, RAK builds the steps one after another, each released and live before the next "+
			"starts, as far as their credits pay (a step short of them waits, and starts once they come), and tells "+
			"them as each step goes live and when the plan is done: tell them so, and to read it and accept it, or say "+
			"what to change.", n)
	}
	if waitsFor != "" {
		note += " The app is being built now (" + waitsFor + "), so a change they accept waits for that build and " +
			"runs next, before the steps left: tell them so."
	}
	return note, ""
}

// amendmentNote is what to tell the customer of an amendment of plan c of n
// steps: the steps it replaces, and those it keeps.
func amendmentNote(c store.ChangeRequest, n int) string {
	kept := store.KeptSteps(c.Progress)
	replaces := fmt.Sprintf("they replace %s's steps from step %d on, those not started; steps 1 to %d, built or "+
		"being built, stay as they are", planName(c), kept+1, kept)
	switch {
	case kept == 0:
		replaces = fmt.Sprintf("they replace %s's steps, none of which has started", planName(c))
	case kept == 1:
		replaces = fmt.Sprintf("they replace %s's steps from step 2 on, those not started; step 1, built or being "+
			"built, stays as it is", planName(c))
	}
	steps := fmt.Sprintf("The %d new steps are", n)
	if n == 1 {
		steps = "The new step is"
	}
	return fmt.Sprintf("%s shown to the customer to accept as a change of the plan being made. Accepted, %s, and RAK "+
		"builds them in turn after those. Nothing changes until they accept: tell them so, and to read it and accept it.",
		steps, replaces)
}

// buildPlanOf is the change plan build b builds a step of: a change build's,
// its fix's, a change's steps run's, or a steps build's change task's; nil
// for a build of none.
func (s *server) buildPlanOf(ctx context.Context, b store.Build) (*store.ChangeRequest, error) {
	id := ""
	switch {
	case b.ChangeID != "" && (b.Kind == store.BuildChange || b.Kind == store.BuildFix || b.ChangeRun()):
		id = b.ChangeID
	case b.Kind == store.BuildSteps && b.TaskChangeID != "":
		id = b.TaskChangeID
	}
	if id == "" {
		return nil, nil
	}
	c, err := s.store.Change(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// changeStepWords is what a build of a change plan's step builds, as the
// customer reads it: "step 2 of 4 of the change Seller portal: Add the
// products page", "the change Seller portal" for a change of one step with
// a title, and "" for one with none.
func changeStepWords(c store.ChangeRequest, k int) string {
	if c.Unplanned() {
		return ""
	}
	if c.StepCount() < 2 {
		return planName(c)
	}
	words := fmt.Sprintf("step %d of %d of %s", k, c.StepCount(), planName(c))
	if k >= 1 && k <= len(c.Steps) {
		if t := strings.TrimRight(strings.TrimSpace(c.Steps[k-1].Title), "."); t != "" {
			words += ": " + t
		}
	}
	return words
}

// shownChange is the project's change the planner reads as its change: its
// newest, but for an amendment accepted, which is its plan's steps now: the
// plan.
func (s *server) shownChange(ctx context.Context, projectID string) (store.ChangeRequest, error) {
	c, err := s.store.LatestChange(ctx, projectID)
	if err != nil || c.Amends == "" || c.Status == store.ChangeProposed || c.Status == store.ChangeSuperseded {
		return c, err
	}
	plan, err := s.store.Change(ctx, c.Amends)
	if errors.Is(err, store.ErrNotFound) {
		return c, nil
	}
	return plan, err
}
