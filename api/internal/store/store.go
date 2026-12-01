// Package store is RAK's database: its customers, their projects, the
// planner's conversations, the specs and change requests the planner proposes,
// and the builds that turn them into running apps.
//
// The types and the Store interface are the contract between RAK's tracks
// (docs/plans/rak-platform.md, C4). Postgres implements it (postgres.go); the
// orchestrator, the MCP server and the web API use it.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// ErrNotFound is a row that is not there.
var ErrNotFound = errors.New("store: not found")

// ErrConflict is a write that breaks a rule: a second build of a project while
// one runs, a spec accepted twice.
var ErrConflict = errors.New("store: conflict")

type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	GoogleSub string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
}

// ProjectStatus is where a project is, as the customer sees it.
type ProjectStatus string

const (
	ProjectChatting     ProjectStatus = "chatting"      // the planner is finding out what to build
	ProjectSpecProposed ProjectStatus = "spec_proposed" // a spec waits for the customer's Build it
	ProjectBuilding     ProjectStatus = "building"      // the first build runs
	ProjectLive         ProjectStatus = "live"          // the app serves at LiveURL
	ProjectChanging     ProjectStatus = "changing"      // a change build runs; the app still serves
	ProjectFailed       ProjectStatus = "failed"        // the first build failed; Error says why
)

// Backend is what a project's app has for a server
// (docs/plans/engine-switch.md).
type Backend string

const (
	// BackendNone is no server yet: the app is the frontend alone.
	BackendNone Backend = ""
	// BackendGo is a Go backend the builder writes in backend/: every app
	// with a server before the engine, until it moves over.
	BackendGo Backend = "go"
	// BackendEngine is rak-engine running the app's backend/app.yaml: what
	// RAK gives a new app where a step first needs the server.
	BackendEngine Backend = "engine"
)

// Valid says b is one of the backends.
func (b Backend) Valid() bool {
	return b == BackendNone || b == BackendGo || b == BackendEngine
}

type Project struct {
	ID     string        `json:"id"`
	UserID string        `json:"user_id"`
	Name   string        `json:"name"`
	Slug   string        `json:"slug"` // lower-case letters, digits and hyphens; the repo's and the app's name
	Status ProjectStatus `json:"status"`
	// RepoFullName is owner/name of the project's repository, once made.
	RepoFullName string `json:"repo_full_name,omitempty"`
	// AppID is the project's Inframan application, once made: the app
	// itself (its api, web and database), whose releases put it live.
	AppID string `json:"app_id,omitempty"`
	// BuilderAppID is the builder agent's own application, once made: the
	// section <slug>-builder of the repository's inframan.yaml, released
	// without waiting for the app's. "" for a project made before, whose one
	// application, AppID, holds the builder too.
	BuilderAppID string `json:"builder_app_id,omitempty"`
	// BuilderServiceID is the builder agent's service, in BuilderAppID (in
	// AppID where that is ""): a project's step 1, and a fix of it.
	BuilderServiceID string `json:"builder_service_id,omitempty"`
	// StepsServiceID is the agent that builds every later step, and each
	// change and fix: steps-<slug>, beside builder-<slug> in BuilderAppID
	// (docs/plans/builder-loop.md). "" for a project made before, whose one
	// builder does everything.
	StepsServiceID string `json:"steps_service_id,omitempty"`
	// AppliedShape is the plans.Shape (its String) the project's repository
	// was last rendered or rewritten with: the agents that build it and how
	// its app runs. "" for a project made before plans, or with no
	// repository yet (docs/plans/plans-and-credits.md, Plan sync).
	AppliedShape string `json:"applied_shape,omitempty"`
	// Backend is what the app has for a server: none yet, Go or the engine.
	// UpdateProject never writes it; SetProjectBackend does.
	Backend Backend `json:"backend,omitempty"`
	// Apps are the project's apps besides its main one, as accepted
	// (docs/plans/several-apps.md); none for a project of one app.
	// UpdateProject never writes them: accepting a spec or a change does,
	// and SetProjectAppURLs their addresses.
	Apps      []App     `json:"apps"`
	LiveURL   string    `json:"live_url,omitempty"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Conversation is one of the planner's conversations about a project. Its ID
// is the planner's own (the agent runtime's conversation ID), which the agent
// gateway passes to RAK's MCP server as X-Inframan-Conversation.
type Conversation struct {
	ID        string     `json:"id"`
	ProjectID string     `json:"project_id"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	// Planner is which planner the conversation is with: PlannerFull,
	// PlannerLite for a project on a plan with the light agents, or
	// PlannerDesign for a design turn the designer answers.
	Planner string `json:"planner"`
}

// MessageRole is who said a message.
type MessageRole string

const (
	RoleUser      MessageRole = "user"
	RoleAssistant MessageRole = "assistant"
	// RoleTool is a step the planner took (a tool it called), for the transcript.
	RoleTool MessageRole = "tool"
	// RoleSystem is RAK's own note in the transcript ("Build started").
	RoleSystem MessageRole = "system"
)

// MessageKind is what a message is: words, or a card the planner made for the
// customer to pick from, or the customer's reply to one
// (docs/plans/design-flow.md).
type MessageKind string

const (
	KindText MessageKind = "text" // words; every message from before cards
	// The planner's cards (role assistant). Text is a one-line summary.
	KindQuestions MessageKind = "questions" // Data: QuestionsCard
	KindPalettes  MessageKind = "palettes"  // Data: PalettesCard
	KindDesign    MessageKind = "design"    // Data: DesignCard
	// The customer's replies to a card (role user). Text is what the planner
	// is sent.
	KindAnswers MessageKind = "answers" // Data: AnswersCard
	KindChoice  MessageKind = "choice"  // Data: ChoiceCard
	// RAK's own word to the customer as their build moves on (role
	// assistant, written by the orchestrator; notice.go). Text is its
	// sentence.
	KindNotice MessageKind = "notice" // Data: NoticeCard
	// KindReference, the customer's message attaching an existing app's
	// repository, is references.go's (Data: ReferenceCard).
)

type Message struct {
	ID        int64       `json:"id"`
	ProjectID string      `json:"project_id"`
	Role      MessageRole `json:"role"`
	Kind      MessageKind `json:"kind"` // "" is read and written as text
	Text      string      `json:"text"`
	// Data is the card's JSON, by Kind; nil for text. A design's HTML is
	// left out of every read but DesignHTML.
	Data      json.RawMessage `json:"data,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	// ReplacedAt is when a retry of the customer's last message replaced
	// this part of the planner's answer to it, and ReplacedBy that retry
	// (retries.go); nil and 0 for every message still in the transcript.
	// Every read of the transcript leaves a replaced message out, but the
	// admin console's (MessagesWithReplaced).
	ReplacedAt *time.Time `json:"replaced_at,omitempty"`
	ReplacedBy int64      `json:"replaced_by,omitempty"`
	// ViaWhatsApp says the customer sent it on WhatsApp: the planner's
	// answers to it go there (AddMessage keeps it; false for every message
	// kept before it was).
	ViaWhatsApp bool `json:"via_whatsapp,omitempty"`
}

// QuestionsCard is the planner's questions, as options to pick from.
type QuestionsCard struct {
	Intro     string     `json:"intro,omitempty"`
	Questions []Question `json:"questions"`
}

type Question struct {
	ID       string   `json:"id"`
	Text     string   `json:"text"`
	Multiple bool     `json:"multiple"`
	Options  []Option `json:"options"`
	// Other allows a free-text "Something else".
	Other bool `json:"other"`
}

type Option struct {
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
}

// AnswersCard is the customer's answers to a QuestionsCard.
type AnswersCard struct {
	MessageID int64    `json:"message_id"`
	Answers   []Answer `json:"answers"`
}

type Answer struct {
	QuestionID string   `json:"question_id"`
	Choices    []string `json:"choices"`
	Other      string   `json:"other,omitempty"`
}

// PalettesCard is three palettes for the customer to choose one of.
type PalettesCard struct {
	Palettes []Palette `json:"palettes"`
}

type Palette struct {
	Name   string        `json:"name"`
	Mood   string        `json:"mood"`
	Colors PaletteColors `json:"colors"`
	Fonts  Fonts         `json:"fonts"`
}

// PaletteColors are #rrggbb.
type PaletteColors struct {
	Background string `json:"background"`
	Surface    string `json:"surface"`
	Text       string `json:"text"`
	Muted      string `json:"muted"`
	Primary    string `json:"primary"`
	Accent     string `json:"accent"`
}

// Fonts are Google Fonts family names.
type Fonts struct {
	Heading string `json:"heading"`
	Body    string `json:"body"`
}

// ChoiceCard is the customer's choice of a palette: the PalettesCard's
// message and the palette's index in it.
type ChoiceCard struct {
	MessageID int64   `json:"message_id"`
	Index     int     `json:"index"`
	Palette   Palette `json:"palette"`
}

// DesignCard is one design of the app's home screen, in a palette.
type DesignCard struct {
	Name    string  `json:"name"`
	Idea    string  `json:"idea"`
	Palette Palette `json:"palette"`
	// HTML is the page; "" in every read but DesignHTML, where HasHTML says
	// there is one.
	HTML    string `json:"html,omitempty"`
	HasHTML bool   `json:"has_html"`
	// Preview is PreviewPro for a design the Pro planner made for a project
	// on a plan of one design, shown to its customer locked (previews.go):
	// never chosen, never built with. "" for the customer's own.
	Preview string `json:"preview,omitempty"`
}

// SpecStatus is where a spec is.
type SpecStatus string

const (
	SpecProposed   SpecStatus = "proposed"   // shown to the customer with Build it
	SpecAccepted   SpecStatus = "accepted"   // the customer pressed Build it
	SpecSuperseded SpecStatus = "superseded" // a later proposal took its place
)

// SpecKind is what a spec builds, which decides how it is designed: a
// landing page with the landing-page-design skill (Persuade), a web app with
// Impeccable (Operate).
type SpecKind string

const (
	// SpecWebApp is an app people come to to get something done: they sign
	// in, order, book, search or keep and manage things. A spec saved
	// before kinds is one.
	SpecWebApp SpecKind = "web_app"
	// SpecLandingPage is one page that presents a business and leads each
	// visitor to one action: to call, message, visit or sign up.
	SpecLandingPage SpecKind = "landing_page"
)

// SpecKinds are the kinds, in the order the planner is offered them.
var SpecKinds = []SpecKind{SpecLandingPage, SpecWebApp}

// OrDefault is the kind, or a web app where it is none (a spec saved
// before kinds).
func (k SpecKind) OrDefault() SpecKind {
	if k == "" {
		return SpecWebApp
	}
	return k
}

// Valid says the kind is one of SpecKinds.
func (k SpecKind) Valid() bool {
	for _, known := range SpecKinds {
		if k == known {
			return true
		}
	}
	return false
}

// Spec is what to build, written by the planner in Markdown. Accepted, it is
// committed to the project's repository as SPEC.md.
type Spec struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Version   int    `json:"version"`
	// Kind is a landing page or a web app; a spec saved before kinds reads
	// as a web app.
	Kind     SpecKind `json:"kind"`
	Title    string   `json:"title"`
	Summary  string   `json:"summary"`
	Markdown string   `json:"markdown"`
	// Steps are the app in the order it is built, step 1 the first live
	// version. A spec from before steps has none, and is built as one step.
	Steps []Step `json:"steps"`
	// Apps are the apps the spec gives the project besides its main one
	// (docs/plans/several-apps.md), none for a project of one app; added to
	// the project's (MergeApps) when the spec is accepted.
	Apps []App `json:"apps"`
	// Logos are each app's logo as the design round settled it, one of each
	// of the project's apps (its main app's among them); none before. The
	// builder draws each app's from it (DESIGN.md's Logos).
	Logos []AppLogo `json:"logos"`
	// Palette is the one the customer chose, nil before.
	Palette *Palette `json:"palette,omitempty"`
	// Design is the one the customer built with, set at Build with this
	// design. Its HTML is left out of every read but the orchestrator's
	// (Spec, by ID).
	Design *ChosenDesign `json:"design,omitempty"`
	// BuiltStepsCap is how many of its steps are built: 0 for every one,
	// as far as the account's credits pay. A spec accepted before change
	// plans keeps building what its owner's plan built then: 1 on Free and
	// Go Live, its later steps waiting (none starts by itself).
	BuiltStepsCap int        `json:"built_steps_cap,omitempty"`
	Status        SpecStatus `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
}

// AppLogo is the logo of one of a project's apps, as its design round
// settled it: what it shows, and its two colours. Each app's is its own:
// an app's icon, its Android app's and its splash are drawn from it.
type AppLogo struct {
	// App is the app's name, "" for the main app.
	App string `json:"app"`
	// Idea is what its mark shows, in a line ("a shopping bag with a leaf
	// on it"), at most MaxLogoIdea characters.
	Idea string `json:"idea"`
	// Background is its colour, which its whole square is filled with, and
	// Foreground its mark's: each #rrggbb.
	Background string `json:"background"`
	Foreground string `json:"foreground"`
}

// MaxLogoIdea is the longest an app's logo's idea is.
const MaxLogoIdea = 160

// LogoOf is the logo of the app named app ("" the main app) among logos;
// ok false where it has none.
func LogoOf(logos []AppLogo, app string) (AppLogo, bool) {
	for _, l := range logos {
		if l.App == app {
			return l, true
		}
	}
	return AppLogo{}, false
}

// Step is a slice of the app built and released on its own.
type Step struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	// Backend says the step needs the app's API or database: it saves or
	// reads data on the server, signs people in, has an admin, takes
	// uploads or payments. A step without it is the frontend alone, its
	// content in the frontend's own files (docs/plans/live-build.md).
	Backend bool `json:"backend,omitempty"`
}

// IsLandingPage says the spec builds a landing page.
func (s Spec) IsLandingPage() bool { return s.Kind.OrDefault() == SpecLandingPage }

// StepCount is how many steps the spec is built in: its steps, or one.
func (s Spec) StepCount() int {
	if len(s.Steps) == 0 {
		return 1
	}
	return len(s.Steps)
}

// BuiltSteps is how many of the spec's steps are built: all of them, or its
// BuiltStepsCap where that is fewer.
func (s Spec) BuiltSteps() int {
	n := len(s.Steps)
	if s.BuiltStepsCap > 0 && s.BuiltStepsCap < n {
		return s.BuiltStepsCap
	}
	return n
}

// ChosenDesign is the design a spec was accepted with: its card's message
// and what the card held.
type ChosenDesign struct {
	MessageID int64 `json:"message_id"`
	DesignCard
}

// ChangeStatus is where a change request is.
type ChangeStatus string

const (
	ChangeProposed   ChangeStatus = "proposed"
	ChangeAccepted   ChangeStatus = "accepted"
	ChangeDone       ChangeStatus = "done"
	ChangeSuperseded ChangeStatus = "superseded"
	// ChangeFailed is a plan a step of which failed past its fix: the steps
	// after it wait, for a resume (ResumeChange) or an amendment of the
	// steps left.
	ChangeFailed ChangeStatus = "failed"
)

// ChangeRequest is a change to a live app, proposed by the planner and
// accepted by the customer: a plan of one to six steps, each built and
// released on its own, one after another (docs/plans/change-plans.md).
type ChangeRequest struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	// Title is the plan's in a few words; "" for a change of one step
	// proposed without one, and every change kept before plans.
	Title string `json:"title"`
	// Description is the plan's overview: what the change is and why.
	Description string `json:"description"`
	// Steps are the plan's, in the order they are built: one at least. A
	// change kept before plans is read as one step, its title "" and its
	// description the change's.
	Steps []ChangeStep `json:"steps"`
	// Apps are the apps the change adds to the project, or whose title or
	// sentence it changes (docs/plans/several-apps.md); merged into the
	// project's (MergeApps) when the change is accepted.
	Apps []App `json:"apps"`
	// BugReport is what the customer reported broken, in their words, where
	// the change fixes it (ChangePlan.BugReport): its first build waits for
	// RAK's investigator, and its builder is given what that found.
	BugReport string `json:"bug_report,omitempty"`
	// InvestigationID is the earlier investigation of the same problem the
	// planner named for its bug report (ChangePlan.InvestigationID); "" for
	// none.
	InvestigationID string       `json:"investigation_id,omitempty"`
	Status          ChangeStatus `json:"status"`
	// Amends is the plan whose steps not started yet this change replaces
	// once accepted; "" for a plan of its own.
	Amends    string    `json:"amends"`
	CreatedAt time.Time `json:"created_at"`
	// AcceptedAt is when the customer accepted it; nil before.
	AcceptedAt *time.Time `json:"accepted_at"`
	// Progress is each step's state, read with the change from its builds
	// (ChangeProgress), and StepNow the step building now, or waiting for
	// credits, from 1; 0 when none is (NextStep is the one to build next).
	Progress []ChangeStepState `json:"progress"`
	StepNow  int               `json:"step_now"`
	// Replaced is where an amendment last replaced its steps, which its
	// progress is read with.
	Replaced Replaced `json:"-"`
	// UndoneFrom is the first of its steps a going back to an earlier
	// version undid (that step and every one after it are no longer in the
	// app), and UndoneAt when; 0 and nil while the app has all it put live
	// (versions.go).
	UndoneFrom int        `json:"undone_from,omitempty"`
	UndoneAt   *time.Time `json:"undone_at,omitempty"`
}

// BuildKind is why a build runs.
type BuildKind string

const (
	// BuildInitial is the first build: begun in the background when a
	// palette is chosen (SpecID "" until Build with this design), or queued
	// at Build; it builds step 1.
	BuildInitial BuildKind = "initial"
	BuildStep    BuildKind = "step"   // a step after the first, queued when the one before succeeded
	BuildChange  BuildKind = "change" // an accepted change request
	BuildFix     BuildKind = "fix"    // a failed release sent back to the builder
	// BuildSteps is the steps after the first in one run of the steps agent
	// (docs/plans/builder-loop.md): from FirstStep on, each published as its
	// own pull request, merged and released while the run goes on to the
	// next. Step is the step it is at, LiveThrough the last it put live. One
	// with a ChangeID is a change's steps run instead (Build.ChangeRun): the
	// steps of the change's plan from ChangeStep on.
	BuildSteps BuildKind = "steps"
	// BuildMoveToEngine moves a live app's Go backend onto rak-engine
	// (engine_migrations.go, docs/plans/engine-switch.md): one run of the
	// project's builder, its pull request merged and released as a change,
	// and RAK's checks after. It builds no step, is RAK's to pay for, and
	// leaves the project's status as it is.
	BuildMoveToEngine BuildKind = "move_to_engine"
	// BuildWalkthrough is one run of the project's builder that shoots the
	// whole walkthrough of a live app (walkthrough.go), asked for by an
	// admin: its pull request changes .rak/walkthrough alone, is merged and
	// read, and releases nothing. It builds no step, is RAK's to pay for,
	// leaves the project's status as it is, and tells the customer nothing
	// but a line in the chat once the walkthrough is there.
	BuildWalkthrough BuildKind = "walkthrough"
	// BuildRestore takes a live app back to an earlier version
	// (versions.go): traffic moved to the release that served it, main made
	// its code again in one commit (the files RAK keeps current kept),
	// released, and the versions after it marked undone. It runs no agent,
	// builds no step, costs no credits, and leaves the project live.
	BuildRestore BuildKind = "restore"
)

// BuildTask is what a steps build's run works on now: a step of the spec, a
// change the customer accepted meanwhile, or a fix of a release that failed.
// rak_next_task answers it.
type BuildTask string

const (
	TaskStep   BuildTask = "step"
	TaskChange BuildTask = "change"
	TaskFix    BuildTask = "fix"
)

// BuildStatus is a build's state.
type BuildStatus string

const (
	BuildQueued    BuildStatus = "queued"
	BuildRunning   BuildStatus = "running"
	BuildSucceeded BuildStatus = "succeeded"
	BuildFailed    BuildStatus = "failed"
	// BuildCancelled is a background build no one built with: its spec was
	// never accepted within a day.
	BuildCancelled BuildStatus = "cancelled"
)

// BuildStage is the step a running build is at, in order. Each is resumable:
// the orchestrator records a stage's result before it moves on, and a stage
// begun again finds what it made.
type BuildStage string

const (
	StageRepo        BuildStage = "repo"         // make the repository with the template and SPEC.md
	StageApp         BuildStage = "app"          // make the Inframan applications: the app's, then the builder's
	StageBuilder     BuildStage = "builder"      // wait for the builder's first release (its own application's: the app's is not waited for)
	StageGo          BuildStage = "go"           // wait for Build with this design; commit the spec, the design and the plan
	StageRun         BuildStage = "run"          // run the builder; wait for its pull request
	StagePullRequest BuildStage = "pull_request" // check the pull request
	StageMerge       BuildStage = "merge"        // merge it
	StageRelease     BuildStage = "release"      // wait for the app's release of the merge
	StageSmoke       BuildStage = "smoke"        // ask the live app for / and /api/health
	StageDone        BuildStage = "done"
)

type Build struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Kind      BuildKind `json:"kind"`
	SpecID    string    `json:"spec_id,omitempty"` // "" for a background build until Build
	ChangeID  string    `json:"change_id,omitempty"`
	// ChangeStep is the step of ChangeID's plan a change build (and its
	// fix) builds, from 1, and the step a change's steps run (ChangeRun) is
	// at; 0 for every other build, and for a change build made before plans,
	// which built its change's one step (StepOfChange).
	ChangeStep int `json:"change_step,omitempty"`
	// Step is the spec's step this build builds, from 1; 0 for a change (and
	// a fix of one). A steps build's is the step it is at: the lowest of its
	// steps not live yet (the last, once all are).
	Step int `json:"step,omitempty"`
	// FirstStep is the step a steps build began at, and LiveThrough the last
	// step it put live (0 for none yet); both 0 for every other build, but
	// for a change build whose pull request's title said it built steps of
	// the spec ("Steps 3-5: …"), whose LiveThrough is the last of them.
	FirstStep   int `json:"first_step,omitempty"`
	LiveThrough int `json:"live_through,omitempty"`
	// Task is what a steps build's run works on now; "" once it has nothing
	// left, and for every other build. TaskChangeID is the change a change
	// task makes (or a fix of one mends), TaskError the failure a fix task
	// mends, and TaskSeq the task's number in the build: each task given, and
	// each given again to a new run, has one of its own.
	Task         BuildTask `json:"task,omitempty"`
	TaskChangeID string    `json:"task_change_id,omitempty"`
	TaskError    string    `json:"-"`
	TaskSeq      int       `json:"task_seq,omitempty"`
	// TasksLive is how many of a steps build's tasks went live, LastPR the
	// last of its run's pull requests handled to its end, and RunFixes the
	// fixes the run has made in a row of the task it is at.
	TasksLive int `json:"tasks_live,omitempty"`
	LastPR    int `json:"last_pr,omitempty"`
	RunFixes  int `json:"run_fixes,omitempty"`
	// PublishedPR is the pull request the builder said it opened for task
	// PublishedSeq (rak_next_task's input): written by the MCP server alone
	// (PublishTask), never by UpdateBuild. PublishedNone is instead why it
	// said it changed nothing (PublishNone). PublishedSeq is a steps build's
	// TaskSeq, and any other build's Attempt (ReportSeq).
	PublishedPR   int    `json:"published_pr,omitempty"`
	PublishedSeq  int    `json:"published_seq,omitempty"`
	PublishedNone string `json:"published_none,omitempty"`
	// PublishedWhere and PublishedScreens are where the builder said the
	// task's change is found, in a line, and the walkthrough's screens on the
	// way to it, in order (PublishWhere): for task PublishedSeq, as
	// PublishedPR is, and cleared by each report.
	PublishedWhere   string      `json:"published_where,omitempty"`
	PublishedScreens []string    `json:"published_screens,omitempty"`
	Attempt          int         `json:"attempt"` // 1 for the first try of this build's work
	Status           BuildStatus `json:"status"`
	Stage            BuildStage  `json:"stage"`
	// RunID is the builder agent's run on Inframan.
	RunID     string `json:"run_id,omitempty"`
	PRNumber  int    `json:"pr_number,omitempty"`
	PRURL     string `json:"pr_url,omitempty"`
	MergedSHA string `json:"merged_sha,omitempty"`
	// Revision is the Inframan release (revision number) of MergedSHA.
	Revision   int    `json:"revision,omitempty"`
	CostMicros int64  `json:"cost_micros"`
	Error      string `json:"error,omitempty"`
	// NotBefore is when a queued build may be claimed again: a build that
	// waits (at go) is handed back with it.
	NotBefore  *time.Time `json:"not_before,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// ChangeRun says the build is a change's steps run: a steps build of the
// steps of change ChangeID's plan from ChangeStep on, in one run of the
// steps agent (docs/plans/builder-loop.md), each its own pull request. It
// builds no step of the spec: its SpecID is "", its Step, FirstStep and
// LiveThrough 0. Its task is the plan's step ChangeStep (TaskChangeID its
// change), or a fix of that step's release; once it has none, ChangeStep is
// the last step it put live.
func (b Build) ChangeRun() bool {
	return b.Kind == BuildSteps && b.ChangeID != ""
}

// ChangeRunLive is the last step of its plan a change's steps run has put
// live, with the plan's steps before its first (live before it began): the
// step before its task's while it has one, its ChangeStep once it has none.
// 0 for any other build.
func (b Build) ChangeRunLive() int {
	switch {
	case !b.ChangeRun():
		return 0
	case b.Task != "":
		return max(b.ChangeStep, 1) - 1
	}
	return b.ChangeStep
}

// ChangeRunFirst is the step of its plan a change's steps run began at: each
// of its tasks that went live (or needed no change) is a step, in turn. 0
// for any other build.
func (b Build) ChangeRunFirst() int {
	if !b.ChangeRun() {
		return 0
	}
	return max(b.ChangeRunLive()-b.TasksLive+1, 1)
}

// ReportSeq is the task a builder's report (PublishTask, PublishNone) is
// of: a steps build's task, which its one run moves through, and any other
// build's attempt, as each attempt is a run of its own.
func (b Build) ReportSeq() int {
	if b.Kind == BuildSteps {
		return b.TaskSeq
	}
	return b.Attempt
}

// Reported is whether the builder has reported on the build's task now:
// the pull request it opened, or that it changed nothing.
func (b Build) Reported() bool {
	return b.PublishedSeq > 0 && b.PublishedSeq == b.ReportSeq() && (b.PublishedPR > 0 || b.PublishedNone != "")
}

// ReportedNone is the builder's word that it changed nothing for the build's
// task now, and why; "" if it said no such thing.
func (b Build) ReportedNone() string {
	if b.PublishedSeq > 0 && b.PublishedSeq == b.ReportSeq() {
		return b.PublishedNone
	}
	return ""
}

// ChangedLive is the last step of spec specID that a change build put live,
// of builds bs (a project's): the highest LiveThrough of a change build that
// succeeded, made since the spec's first build (a change before it built
// another spec's steps). 0 for none.
func ChangedLive(bs []Build, specID string) int {
	var since *time.Time
	for i := range bs {
		if bs[i].SpecID == specID && specID != "" && (since == nil || bs[i].CreatedAt.Before(*since)) {
			since = &bs[i].CreatedAt
		}
	}
	if since == nil {
		return 0
	}
	n := 0
	for _, b := range bs {
		if b.Kind == BuildChange && b.Status == BuildSucceeded && !b.CreatedAt.Before(*since) {
			n = max(n, b.LiveThrough)
		}
	}
	return n
}

// LiveSteps is how many of spec specID's steps are live, of builds bs (a
// project's): through the highest a build of the spec put live (a steps
// build's LiveThrough, with the steps before its first; a step build's step,
// once it succeeded) or a change build since put live (ChangedLive).
func LiveSteps(bs []Build, specID string) int {
	n := ChangedLive(bs, specID)
	for _, b := range bs {
		if specID == "" || b.SpecID != specID || b.ChangeID != "" {
			continue
		}
		switch {
		case b.Kind == BuildSteps:
			// Each of its steps went live as it went, whatever its end.
			n = max(n, b.LiveThrough, b.FirstStep-1)
		case b.Status != BuildSucceeded:
		case b.Kind == BuildInitial:
			n = max(n, b.Step, 1)
		case b.Kind == BuildStep, b.Kind == BuildFix:
			n = max(n, b.Step)
		}
	}
	return n
}

// BuildEvent is a line of a build's progress, shown to the customer.
type BuildEvent struct {
	ID      int64      `json:"id"`
	BuildID string     `json:"build_id"`
	At      time.Time  `json:"at"`
	Stage   BuildStage `json:"stage"`
	Message string     `json:"message"`
}

// Store is RAK's database. Every method is safe to call from several replicas.
type Store interface {
	Billing
	ProPreviews
	References
	Images

	// Users and sessions.
	UpsertGoogleUser(ctx context.Context, email, name, googleSub string) (User, error)
	User(ctx context.Context, id string) (User, error)
	// CreateSession returns the session's secret; only its hash is kept.
	CreateSession(ctx context.Context, userID string, ttl time.Duration) (string, error)
	UserBySession(ctx context.Context, secret string) (User, error)
	DeleteSession(ctx context.Context, secret string) error

	// Projects. CreateProject picks a free slug from the name.
	CreateProject(ctx context.Context, userID, name string) (Project, error)
	Project(ctx context.Context, id string) (Project, error)
	ProjectsOf(ctx context.Context, userID string) ([]Project, error)
	// UpdateProject writes Status, RepoFullName, AppID, BuilderAppID,
	// BuilderServiceID, StepsServiceID, AppliedShape ("" or a plans.Shape's
	// String), LiveURL and Error.
	UpdateProject(ctx context.Context, p Project) error
	// SetProjectBackend writes the project's Backend alone, which no other
	// write takes away; one that is not a Backend is refused.
	SetProjectBackend(ctx context.Context, projectID string, b Backend) error
	// SetProjectAppURLs sets the addresses of the project's apps (name →
	// https URL) a release gave them; the project as it is after.
	SetProjectAppURLs(ctx context.Context, projectID string, urls map[string]string) (Project, error)
	// ProjectBySlug is the project of a slug: how the MCP server knows a
	// builder's project from the agent's name. ErrNotFound for none.
	ProjectBySlug(ctx context.Context, slug string) (Project, error)
	// RenameProjectSlug names a project from its plan's title, before
	// anything is made under its slug: name is written as the project's
	// name, and the slug made from it as CreateProject makes one, free of
	// every other project's. A slug already made from name's words is kept,
	// so naming it again changes nothing. ErrConflict once the project has a
	// repository: the slug is the repository's name, its applications' and
	// its address's, and never changes after.
	RenameProjectSlug(ctx context.Context, projectID, name string) (Project, error)

	// Conversations.
	AddConversation(ctx context.Context, projectID, conversationID string) (Conversation, error)
	// CurrentConversation is the project's newest conversation not ended.
	CurrentConversation(ctx context.Context, projectID string) (Conversation, error)
	EndConversation(ctx context.Context, conversationID string) error
	// ProjectOfConversation is how the MCP server knows whose call it is.
	ProjectOfConversation(ctx context.Context, conversationID string) (Project, error)

	// Messages, oldest first; limit 0 is all. A design card's HTML is left
	// out (Data.html "", has_html true), and so is a message a retry
	// replaced (ReplacedAt): every read of the transcript but the admin
	// console's leaves those out (retries.go).
	AddMessage(ctx context.Context, m Message) (Message, error)
	Messages(ctx context.Context, projectID string, limit int) ([]Message, error)
	// MessageByID is one of the project's messages, a design's HTML left out;
	// ErrNotFound for another project's, and for one a retry replaced (a
	// card of a replaced answer is no card to act on).
	MessageByID(ctx context.Context, projectID string, id int64) (Message, error)
	// DesignHTML is a design card's HTML; ErrNotFound for another project's,
	// or a message that is no design.
	DesignHTML(ctx context.Context, projectID string, messageID int64) (string, error)
	// MessagesAfter is the project's messages after afterID, oldest first,
	// at most MaxMessagesAfter of them; kind "" is every kind. A design's
	// HTML is left out.
	MessagesAfter(ctx context.Context, projectID string, afterID int64, kind MessageKind) ([]Message, error)
	// AddNotice keeps a notice (KindNotice, role assistant) once: where the
	// project has a notice of its key already, that one is returned and
	// made is false.
	AddNotice(ctx context.Context, n Notice) (m Message, made bool, err error)

	// Specs. ProposeSpec supersedes the project's earlier proposed spec and
	// moves a chatting project to spec_proposed; a kind of "" is a web app,
	// and one not of SpecKinds is refused. AcceptSpec is kept for specs
	// accepted with no design (tests, and builds from before designs):
	// ErrConflict where the spec is not the project's newest proposed.
	ProposeSpec(ctx context.Context, projectID string, kind SpecKind, title, summary, markdown string, steps []Step) (Spec, error)
	// Spec is a spec, its design's HTML included; LatestSpec leaves it out.
	Spec(ctx context.Context, id string) (Spec, error)
	LatestSpec(ctx context.Context, projectID string) (Spec, error)
	AcceptSpec(ctx context.Context, id string) (Spec, error)
	// SetSpecApps sets the apps of the project's newest spec, proposed
	// (ErrConflict otherwise): the apps it gives the project besides its
	// main one (docs/plans/several-apps.md), held to AppsProblem by the
	// caller. Accepting the spec merges them into the project's.
	SetSpecApps(ctx context.Context, specID string, apps []App) (Spec, error)
	// SetSpecLogos sets the logos of the project's newest spec, proposed
	// (ErrConflict otherwise): each of its apps' (AppLogo), held to its
	// rules by the caller, in place of those it had.
	SetSpecLogos(ctx context.Context, specID string, logos []AppLogo) (Spec, error)
	// ChooseSpecPalette sets the palette of the project's newest proposed
	// spec; ErrConflict where specID is not that spec.
	ChooseSpecPalette(ctx context.Context, specID string, p Palette) (Spec, error)
	// QueueDesignBuild is Build with this design, in one transaction: the
	// spec accepted with the design, the project building, and the project's
	// background build (initial, SpecID "", queued or running) given the
	// spec and its NotBefore cleared (a wait handed back is claimable at
	// once), or, with none, a new initial build of step 1 queued. ErrConflict
	// where the spec is not the newest proposed, or another build is active.
	QueueDesignBuild(ctx context.Context, specID string, d ChosenDesign) (Spec, Build, error)

	// Change requests, as specs: each a plan of steps (change_plans.go).
	// Every read of one gives its Progress and StepNow, from its builds.
	// ProposeChange is a plan of one step, its description the change's;
	// ProposeChangePlan keeps a plan checked against ChangePlan.Problem, and
	// both supersede the change proposed before.
	ProposeChange(ctx context.Context, projectID, description string) (ChangeRequest, error)
	ProposeChangePlan(ctx context.Context, projectID string, plan ChangePlan) (ChangeRequest, error)
	Change(ctx context.Context, id string) (ChangeRequest, error)
	LatestChange(ctx context.Context, projectID string) (ChangeRequest, error)
	// ChangesOf is the project's plans accepted (being built, done or
	// failed), newest first: none proposed or superseded, and no amendment
	// once it has replaced its plan's steps.
	ChangesOf(ctx context.Context, projectID string) ([]ChangeRequest, error)
	// AcceptChange accepts the newest change proposed. An amendment is
	// applied as it is accepted (ApplyAmendment's rules): its plan's steps
	// not started yet are replaced with its steps, a plan that failed is
	// accepted again, and the amendment is done; the plan, so changed, is
	// returned. An amendment of a plan that is no longer being built (done)
	// is accepted as a plan of its own.
	AcceptChange(ctx context.Context, id string) (ChangeRequest, error)
	MarkChangeDone(ctx context.Context, id string) error
	// MarkChangeFailed marks an accepted plan failed (a step failed past
	// its fix); one failed already is left, and any other is ErrConflict.
	MarkChangeFailed(ctx context.Context, id string) error
	// NextAcceptedChange is the project's oldest change accepted and not done
	// that no build has been made for, and no steps build holds as its task
	// (one queued or running, or one that failed at it, as a change build
	// that failed holds its change), while no other plan of the project is
	// being built (one at a time); ErrNotFound when none waits.
	NextAcceptedChange(ctx context.Context, projectID string) (ChangeRequest, error)

	// Builds. CreateBuild refuses (ErrConflict) a project with a build queued
	// or running. ClaimBuild takes the oldest build queued, or running with its
	// lease expired, for worker, until lease from now (SELECT … FOR UPDATE
	// SKIP LOCKED); ok is false when there is none.
	CreateBuild(ctx context.Context, b Build) (Build, error)
	// PrewarmBuild queues the project's background build (initial, step 1,
	// SpecID "") where it has no build active and none has made its
	// repository yet; it returns the active build, made now or before, and
	// whether it made it. A project with a repository gets none.
	PrewarmBuild(ctx context.Context, projectID string) (b Build, made bool, err error)
	Build(ctx context.Context, id string) (Build, error)
	BuildsOf(ctx context.Context, projectID string) ([]Build, error)
	ActiveBuild(ctx context.Context, projectID string) (Build, error)
	// BuildOfRun is the build whose run, now or last, is runID: how the MCP
	// server knows whose rak_next_task it is. ErrNotFound for none.
	BuildOfRun(ctx context.Context, runID string) (Build, error)
	// PublishTask keeps what the builder said it published for the build's
	// task seq: pr, the pull request it opened. Nothing is written where the
	// build's task is no longer seq. It takes no lease: the MCP server
	// writes it while the orchestrator holds the build.
	PublishTask(ctx context.Context, buildID string, seq, pr int) error
	// PublishNone keeps the builder's word that it changed nothing for the
	// build's task seq, and why, as PublishTask keeps a pull request.
	PublishNone(ctx context.Context, buildID string, seq int, why string) error
	// PublishWhere keeps where the builder said the change of the build's
	// task seq is found (where, a line) and the walkthrough's screens on the
	// way to it, as PublishTask keeps a pull request: nothing is written
	// where the build's task is no longer seq. PublishTask and PublishNone
	// clear them, so a report keeps only what it said.
	PublishWhere(ctx context.Context, buildID string, seq int, where string, screens []string) error
	ClaimBuild(ctx context.Context, worker string, lease time.Duration) (b Build, ok bool, err error)
	// UpdateBuild writes everything but ID, ProjectID, Kind, ChangeStep and CreatedAt, and
	// renews the caller's lease; a build written queued (a wait handed back)
	// is let go of, claimable again from its NotBefore. A SpecID written ""
	// keeps the one the build has: QueueDesignBuild gives a running
	// background build its spec, which the holder's next write of the copy it
	// read before must not take away. FinishBuildAndQueue keeps it alike.
	UpdateBuild(ctx context.Context, b Build) error
	// FinishBuildAndQueue writes finished (a build ending, succeeded,
	// failed or cancelled) and creates next (the project's next build: a
	// fix, a change, a step, queued) in one transaction, so a crash between
	// the two never loses the work after it. A next with no Kind is nothing
	// to queue; where next is a step (or steps) or nothing, a change accepted while
	// finished ran and waiting with no build is made in its place (a change
	// runs before the steps still to build). It returns the build made,
	// Build{} where none was. A change build made so marks its change
	// request as having a build.
	FinishBuildAndQueue(ctx context.Context, finished Build, next Build) (Build, error)
	// FinishBuildAndNotify is FinishBuildAndQueue and the notice the build
	// ends with, in the same transaction: notice is given the build made
	// (and its change request, for a change) and its notice is kept as
	// AddNotice keeps one, once by its key. nil keeps none.
	FinishBuildAndNotify(ctx context.Context, finished Build, next Build, notice NoticeFunc) (Build, error)
	AddBuildEvent(ctx context.Context, buildID string, stage BuildStage, message string) error
	BuildEvents(ctx context.Context, buildID string, afterID int64) ([]BuildEvent, error)
}
