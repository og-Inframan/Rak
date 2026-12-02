package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// MaxProjectName is the longest a project's name may be, in characters.
const MaxProjectName = 80

// MaxTranscript is the most messages GET …/messages answers with: the newest.
const MaxTranscript = 1000

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	projects, err := s.store.ProjectsOf(r.Context(), u.ID)
	if err != nil {
		s.failed(w, "projects could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": projects})
}

// projectsWithin is the store's count-and-create in one, which the Postgres
// store has, so two creates at once cannot pass the limit: max is the apps
// the account may have, and a new project is one more (its main app).
type projectsWithin interface {
	CreateProjectWithin(ctx context.Context, userID, name string, max int) (store.Project, error)
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	name := strings.Join(strings.Fields(body.Name), " ")
	if name == "" || utf8.RuneCountInString(name) > MaxProjectName {
		writeError(w, http.StatusBadRequest, "invalid_name", fmt.Sprintf("A project needs a name of 1 to %d characters.", MaxProjectName))
		return
	}
	// The plan's apps, or RAK's own limit where that is fewer: a project is
	// one more app, its main one. A plan lowered keeps the apps made before,
	// past its limit: no more are made until the account is back under it.
	a, err := s.store.Account(r.Context(), u.ID, s.cfg.Now())
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return
	}
	plan := plans.Of(a.Plan)
	max, byPlan := s.appLimit(plan)
	var pr store.Project
	if within, ok := s.store.(projectsWithin); ok {
		pr, err = within.CreateProjectWithin(r.Context(), u.ID, name, max)
	} else {
		var mine []store.Project
		if mine, err = s.store.ProjectsOf(r.Context(), u.ID); err == nil {
			if appsOf(mine) >= max {
				err = store.ErrLimit
			} else {
				pr, err = s.store.CreateProject(r.Context(), u.ID, name)
			}
		}
	}
	switch {
	case errors.Is(err, store.ErrLimit) && byPlan:
		words, upgrade := s.planLimitWords(plan)
		writePlanLimit(w, words, upgrade)
		return
	case errors.Is(err, store.ErrLimit):
		writeError(w, http.StatusConflict, "app_limit", fmt.Sprintf("You can have %d apps at most, across your projects.", max))
		return
	}
	if err != nil {
		s.failed(w, "a project could not be made", err)
		return
	}
	s.log.Info("project made", "project", pr.ID, "slug", pr.Slug, "user", u.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"project": pr})
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	out := map[string]any{"project": pr}
	spec, err := s.store.LatestSpec(ctx, pr.ID)
	switch {
	case err == nil:
		out["spec"] = spec
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "a spec could not be read", err)
		return
	}
	change, err := s.shownChange(ctx, pr.ID)
	switch {
	case err == nil:
		out["change"] = changeView(change, s.agentsOf(ctx, pr))
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "a change request could not be read", err)
		return
	}
	builds, err := s.store.BuildsOf(ctx, pr.ID)
	if err != nil {
		s.failed(w, "builds could not be read", err)
		return
	}
	// An admin's walkthrough of the app is RAK's own work, never a build of
	// the customer's: it is not shown as one.
	shown := make([]store.Build, 0, len(builds))
	for _, b := range builds {
		if b.Kind != store.BuildWalkthrough {
			shown = append(shown, b)
		}
	}
	out["builds"] = shown // newest first
	// A first build that stopped part-way: the step its Try again goes on
	// from (first_build_resume.go).
	if resume := s.firstBuildResumeOf(ctx, builds); resume != nil {
		out["first_build_resume"] = resume
	}
	// The build is the one queued or running; with none, there is none.
	active, err := s.store.ActiveBuild(ctx, pr.ID)
	switch {
	case err == nil && active.Kind == store.BuildWalkthrough:
	case err == nil:
		out["build"] = active
	case !errors.Is(err, store.ErrNotFound):
		s.failed(w, "the active build could not be read", err)
		return
	}
	// A live app's redesign being chosen in: its palette and designs are
	// chosen in the chat (redesign.go).
	if rd := s.openRedesignOf(ctx, pr); rd != nil {
		out["redesign"] = rd
	}
	// Once it is live: whether it is in RAK's gallery (showcase.go).
	if g := s.galleryOf(ctx, pr); g != nil {
		out["gallery"] = g
	}
	writeJSON(w, http.StatusOK, out)
}

// handleMessages is the project's transcript: its newest MaxTranscript
// messages, or with after (a message's ID) the messages after it, oldest
// first (store.MaxMessagesAfter at most; page on with the last one's ID),
// and with kind those of a kind alone: what the web app reads for the
// notices written while it shows the project (messages_after.go).
func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	after, kind, ok := messagesAfterOf(w, r)
	if !ok {
		return
	}
	if after != nil {
		s.messagesAfter(w, r, *after, kind)
		return
	}
	msgs, err := s.store.Messages(r.Context(), projectOf(r).ID, MaxTranscript)
	if err != nil {
		s.failed(w, "messages could not be read", err)
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

// changeQueuer is the store's accept-and-queue of a change in one
// transaction, which the Postgres store has.
type changeQueuer interface {
	QueueChangeBuild(ctx context.Context, changeID string) (store.ChangeRequest, store.Build, error)
}

// handleBuild is the customer's Build with this design: the spec accepted with
// the design they chose, and the app's first build given the spec (the
// background build a palette choice began, or a new one), the project
// building.
func (s *Server) handleBuild(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	var body struct {
		SpecID   string `json:"spec_id"`
		DesignID int64  `json:"design_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	spec, err := s.store.Spec(ctx, body.SpecID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && spec.ProjectID != pr.ID) {
		writeError(w, http.StatusNotFound, "spec_not_found", "This project has no such spec.")
		return
	}
	if err != nil {
		s.failed(w, "a spec could not be read", err)
		return
	}
	if pr.Status == store.ProjectLive || pr.Status == store.ProjectChanging {
		writeError(w, http.StatusConflict, "project_live", "This app is live already: ask the planner for a change instead.")
		return
	}
	if body.DesignID == 0 {
		writeError(w, http.StatusConflict, "no_design", "Choose one of the designs to build with: the build starts with the design you choose.")
		return
	}
	if refused := s.refuseWhileActive(ctx, w, pr); refused {
		return
	}
	latest, err := s.store.LatestSpec(ctx, pr.ID)
	if err != nil {
		s.failed(w, "a spec could not be read", err)
		return
	}
	if spec.Status != store.SpecProposed || latest.ID != spec.ID {
		writeError(w, http.StatusConflict, "spec_not_current", "This spec is no longer the newest one proposed: build the newest.")
		return
	}
	design, why, err := s.designToBuild(ctx, pr.ID, spec, body.DesignID)
	if s.cardRefused(w, why, err) {
		return
	}
	if s.refuseBuild(ctx, w, pr) {
		return
	}
	if s.refuseApps(ctx, w, pr, spec.Apps) {
		return
	}

	_, build, err := s.store.QueueDesignBuild(ctx, spec.ID, design)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "design_not_found", "This project has no such design.")
		return
	}
	if s.refusedQueue(w, err, "spec_not_current", "This spec is no longer the newest one proposed: build the newest.") {
		return
	}
	s.note(ctx, pr.ID, fmt.Sprintf("Build started: %s, with the design %s.", spec.Title, design.Name))
	s.log.Info("build queued", "project", pr.ID, "build", build.ID, "kind", build.Kind, "design", design.MessageID)
	writeJSON(w, http.StatusAccepted, map[string]any{"build": build})
}

// refuseBuild refuses a build the owner's plan or credits cannot start now:
// a build needs the plan's MinToBuild (refuseWork).
func (s *Server) refuseBuild(ctx context.Context, w http.ResponseWriter, pr store.Project) bool {
	a, err := s.accountOf(ctx, pr.UserID)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return true
	}
	return s.refuseWork(ctx, w, a, a.Plan.MinToBuild())
}

// isBackgroundBuild is the build a palette choice begins: initial, with no
// spec until Build with this design gives it one.
func isBackgroundBuild(b store.Build) bool {
	return b.Kind == store.BuildInitial && b.SpecID == ""
}

// designToBuild is the design card the customer builds with, checked: one of
// the project's designs, made in the spec's palette after the palette was
// last chosen.
func (s *Server) designToBuild(ctx context.Context, projectID string, spec store.Spec, id int64) (store.ChosenDesign, *refusal, error) {
	notFound := refused(http.StatusNotFound, "design_not_found", "This project has no such design.")
	if id < 0 {
		return store.ChosenDesign{}, notFound, nil
	}
	m, err := s.store.MessageByID(ctx, projectID, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.ChosenDesign{}, notFound, nil
	case err != nil:
		return store.ChosenDesign{}, nil, err
	case m.Kind != store.KindDesign:
		return store.ChosenDesign{}, notFound, nil
	}
	var card store.DesignCard
	if err := json.Unmarshal(m.Data, &card); err != nil {
		return store.ChosenDesign{}, nil, fmt.Errorf("%w: %v", errUnreadable, err)
	}
	if card.Preview != "" {
		// One of Pro's, shown locked: never built with on any plan.
		return store.ChosenDesign{}, refused(http.StatusForbidden, "pro_preview",
			"This design is one of Pro's, shown to you locked: build with your own design, or go Pro for designs like it."), nil
	}
	if spec.Palette == nil {
		return store.ChosenDesign{}, refused(http.StatusConflict, "design_not_current",
			"No palette is chosen for this spec yet: choose a palette, then one of the designs made in it."), nil
	}
	msgs, err := s.store.Messages(ctx, projectID, MaxTranscript)
	if err != nil {
		return store.ChosenDesign{}, nil, err
	}
	var chosen int64
	for _, other := range msgs {
		if other.Kind == store.KindChoice && other.ID > chosen {
			chosen = other.ID
		}
	}
	if card.Palette != *spec.Palette || m.ID < chosen {
		return store.ChosenDesign{}, refused(http.StatusConflict, "design_not_current",
			"This design was made before the palette was last chosen: build with one of the designs made in %s.", spec.Palette.Name), nil
	}
	return store.ChosenDesign{MessageID: m.ID, DesignCard: card}, nil, nil
}

// handleAcceptChange is the customer accepting a change request to their live
// app: the change accepted and its first step's build queued together, the
// project changing; its later steps are built one after another, as far as
// credits pay. While another build runs (a later step of the app, or a
// change before it), the change is accepted and waits, to run next: 202 with
// the build it waits for. An amendment is applied to its plan as it is
// accepted: the plan's steps not started are replaced, and the plan, so
// changed, is answered as change, with amended true.
func (s *Server) handleAcceptChange(w http.ResponseWriter, r *http.Request) {
	s.acceptChange(w, r, projectOf(r), acceptByCustomer)
}

// changeAcceptance is who accepts a change to a live app: the notes RAK
// keeps in the project's chat of it, and what is done once it is accepted,
// before the answer (nil for nothing).
type changeAcceptance struct {
	// amended is the note of an amendment applied to its plan; waits, of a
	// change accepted to run once the build under way is done; started, of
	// a change whose build is queued.
	amended, waits, started string
	accepted                func(ctx context.Context, pr store.Project, a acceptedChange)
}

// acceptedChange is what accepting a change came to: the change asked for,
// the change answered (an amendment's plan), the build queued or waited
// for, and which of the three it was.
type acceptedChange struct {
	asked   string
	change  store.ChangeRequest
	build   store.Build
	outcome string
}

// What accepting a change came to.
const (
	changeStarted = "started"
	changeWaits   = "waits"
	changeAmended = "amended"
)

// acceptByCustomer is the customer accepting their own change.
var acceptByCustomer = changeAcceptance{
	amended: "Change accepted: the steps left of the change being built are replaced with it.",
	waits:   "Change accepted: it runs once the build under way is done.",
	started: "Change started.",
}

// acceptChange accepts the {changeId} change to pr as by says, with the
// customer's checks, refusals and queueing (handleAcceptChange): the owner's
// plan and credits pay, whoever accepts it.
func (s *Server) acceptChange(w http.ResponseWriter, r *http.Request, pr store.Project, by changeAcceptance) {
	ctx := r.Context()
	change, err := s.store.Change(ctx, r.PathValue("changeId"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && change.ProjectID != pr.ID) {
		writeError(w, http.StatusNotFound, "change_not_found", "This project has no such change request.")
		return
	}
	if err != nil {
		s.failed(w, "a change request could not be read", err)
		return
	}
	if pr.Status != store.ProjectLive && pr.Status != store.ProjectChanging {
		writeError(w, http.StatusConflict, "project_not_live", "A change is made to a live app, and this one is not live.")
		return
	}
	latest, err := s.store.LatestChange(ctx, pr.ID)
	if err != nil {
		s.failed(w, "a change request could not be read", err)
		return
	}
	if change.Status != store.ChangeProposed || latest.ID != change.ID {
		writeError(w, http.StatusConflict, "change_not_current", "This change request is no longer the newest one proposed.")
		return
	}
	if s.refuseBuild(ctx, w, pr) {
		return
	}
	if s.refuseApps(ctx, w, pr, change.Apps) {
		return
	}

	asked := change.ID
	var build store.Build
	if q, ok := s.store.(changeQueuer); ok {
		change, build, err = q.QueueChangeBuild(ctx, change.ID)
	} else {
		change, build, err = s.acceptChangeAndQueue(ctx, pr, change)
	}
	if errors.Is(err, store.ErrPlanTooLong) {
		writeError(w, http.StatusConflict, "plan_too_long", "The plan has moved on since this was proposed, and with it the plan "+
			"would be more than six steps: ask the planner to propose the steps left again.")
		return
	}
	if s.refusedQueue(w, err, "change_not_current", "This change request is no longer the newest one proposed.") {
		return
	}
	view := changeView(change, s.agentsOf(ctx, pr))
	done := acceptedChange{asked: asked, change: change, build: build}
	switch {
	case change.ID != asked:
		// An amendment, applied to its plan.
		done.outcome = changeAmended
	case build.ChangeID != change.ID:
		done.outcome = changeWaits
	default:
		done.outcome = changeStarted
	}
	if by.accepted != nil {
		by.accepted(ctx, pr, done)
	}
	switch done.outcome {
	case changeAmended:
		s.note(ctx, pr.ID, by.amended)
		s.log.Info("amendment applied", "project", pr.ID, "amendment", asked, "change", change.ID, "build", build.ID)
		writeJSON(w, http.StatusAccepted, map[string]any{"change": view, "amended": true, "build": build})
	case changeWaits:
		s.note(ctx, pr.ID, by.waits)
		s.log.Info("change accepted to wait", "project", pr.ID, "change", change.ID, "waits_for", build.ID)
		writeJSON(w, http.StatusAccepted, map[string]any{"change": view, "waits_for": build})
	default:
		s.note(ctx, pr.ID, by.started)
		s.log.Info("build queued", "project", pr.ID, "build", build.ID, "kind", build.Kind)
		writeJSON(w, http.StatusAccepted, map[string]any{"change": view, "build": build})
	}
}

// acceptChangeAndQueue is QueueChangeBuild for a store without it: the change
// accepted (an amendment applied to its plan), and its next step's build
// queued unless another build is active, which it waits for.
func (s *Server) acceptChangeAndQueue(ctx context.Context, pr store.Project, change store.ChangeRequest) (store.ChangeRequest, store.Build, error) {
	active, err := s.store.ActiveBuild(ctx, pr.ID)
	switch {
	case err == nil:
		accepted, err := s.store.AcceptChange(ctx, change.ID)
		return accepted, active, err
	case !errors.Is(err, store.ErrNotFound):
		return store.ChangeRequest{}, store.Build{}, err
	}
	var accepted store.ChangeRequest
	b := store.Build{ProjectID: pr.ID, Kind: store.BuildChange, Attempt: 1}
	build, err := s.acceptAndQueue(ctx, pr, &b, store.ProjectChanging, func() error {
		var err error
		if accepted, err = s.store.AcceptChange(ctx, change.ID); err != nil {
			return err
		}
		b.ChangeID, b.ChangeStep = accepted.ID, max(accepted.NextStep(), 1)
		return nil
	})
	if err == nil {
		// Read again with its build.
		if read, err := s.store.Change(ctx, accepted.ID); err == nil {
			accepted = read
		}
	}
	return accepted, build, err
}

// refuseWhileActive answers 409 build_running while the project has a build
// queued or running, but for its background build, which waits for Build with
// this design.
func (s *Server) refuseWhileActive(ctx context.Context, w http.ResponseWriter, pr store.Project) bool {
	active, err := s.store.ActiveBuild(ctx, pr.ID)
	switch {
	case err == nil && isBackgroundBuild(active):
		return false
	case err == nil:
		writeJSON(w, http.StatusConflict, map[string]any{"error": "A build of this project is running: wait for it to finish.",
			"code": "build_running", "build": active})
		return true
	case errors.Is(err, store.ErrNotFound):
		return false
	default:
		s.failed(w, "the active build could not be read", err)
		return true
	}
}

// refusedQueue answers what queueing a build refused: a build that began
// meanwhile, or a proposal that is no longer the newest.
func (s *Server) refusedQueue(w http.ResponseWriter, err error, staleCode, staleMessage string) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrConflict) && strings.Contains(err.Error(), "builds_one_active"):
		writeError(w, http.StatusConflict, "build_running", "A build of this project is running: wait for it to finish.")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, staleCode, staleMessage)
	default:
		s.failed(w, "a build could not be queued", err)
	}
	return true
}

// acceptAndQueue accepts and queues one after the other, for a store with no
// transaction of both: the build is made only once the proposal is
// accepted.
func (s *Server) acceptAndQueue(ctx context.Context, pr store.Project, b *store.Build, status store.ProjectStatus, accept func() error) (store.Build, error) {
	if err := accept(); err != nil {
		return store.Build{}, err
	}
	build, err := s.store.CreateBuild(ctx, *b)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return store.Build{}, fmt.Errorf("%w: builds_one_active", store.ErrConflict)
		}
		return store.Build{}, err
	}
	pr.Status, pr.Error = status, ""
	if err := s.store.UpdateProject(ctx, pr); err != nil {
		return store.Build{}, err
	}
	return build, nil
}

// note keeps RAK's own line in the project's transcript; one that cannot be
// kept is logged, the request going on.
func (s *Server) note(ctx context.Context, projectID, text string) {
	if _, err := s.store.AddMessage(ctx, store.Message{ProjectID: projectID, Role: store.RoleSystem, Text: text}); err != nil {
		s.log.Warn("a note could not be kept", "project", projectID, "error", err.Error())
	}
}

func (s *Server) handleBuildEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	build, err := s.store.Build(ctx, r.PathValue("buildId"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && build.ProjectID != pr.ID) {
		writeError(w, http.StatusNotFound, "build_not_found", "This project has no such build.")
		return
	}
	if err != nil {
		s.failed(w, "a build could not be read", err)
		return
	}
	var after int64
	if v := r.URL.Query().Get("after"); v != "" {
		if after, err = strconv.ParseInt(v, 10, 64); err != nil || after < 0 {
			writeError(w, http.StatusBadRequest, "invalid_after", "after is the ID of the last event read, a whole number.")
			return
		}
	}
	events, err := s.store.BuildEvents(ctx, build.ID, after)
	if err != nil {
		s.failed(w, "build events could not be read", err)
		return
	}
	if events == nil {
		events = []store.BuildEvent{}
	}
	live, ok := s.liveViewOf(r, pr, build)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_activity_after", "activity_after is the ID of the last line of the feed read, a whole number.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"build": build, "events": events,
		"activity": live.Activity, "pace": live.Pace, "live_url": live.LiveURL, "live_frame": live.LiveFrame})
}
