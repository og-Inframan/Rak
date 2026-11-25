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

type Project struct {
	ID     string        `json:"id"`
	UserID string        `json:"user_id"`
	Name   string        `json:"name"`
	Slug   string        `json:"slug"` // lower-case letters, digits and hyphens; the repo's and the app's name
	Status ProjectStatus `json:"status"`
	// RepoFullName is owner/name of the project's repository, once made.
	RepoFullName string `json:"repo_full_name,omitempty"`
	// AppID is the project's Inframan application, once made.
	AppID string `json:"app_id,omitempty"`
	// BuilderServiceID is the builder agent's service in that application.
	BuilderServiceID string    `json:"builder_service_id,omitempty"`
	LiveURL          string    `json:"live_url,omitempty"`
	Error            string    `json:"error,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// Conversation is one of the planner's conversations about a project. Its ID
// is the planner's own (the agent runtime's conversation ID), which the agent
// gateway passes to RAK's MCP server as X-Inframan-Conversation.
type Conversation struct {
	ID        string     `json:"id"`
	ProjectID string     `json:"project_id"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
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

type Message struct {
	ID        int64       `json:"id"`
	ProjectID string      `json:"project_id"`
	Role      MessageRole `json:"role"`
	Text      string      `json:"text"`
	CreatedAt time.Time   `json:"created_at"`
}

// SpecStatus is where a spec is.
type SpecStatus string

const (
	SpecProposed   SpecStatus = "proposed"   // shown to the customer with Build it
	SpecAccepted   SpecStatus = "accepted"   // the customer pressed Build it
	SpecSuperseded SpecStatus = "superseded" // a later proposal took its place
)

// Spec is what to build, written by the planner in Markdown. Accepted, it is
// committed to the project's repository as SPEC.md.
type Spec struct {
	ID        string     `json:"id"`
	ProjectID string     `json:"project_id"`
	Version   int        `json:"version"`
	Title     string     `json:"title"`
	Summary   string     `json:"summary"`
	Markdown  string     `json:"markdown"`
	Status    SpecStatus `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
}

// ChangeStatus is where a change request is.
type ChangeStatus string

const (
	ChangeProposed   ChangeStatus = "proposed"
	ChangeAccepted   ChangeStatus = "accepted"
	ChangeDone       ChangeStatus = "done"
	ChangeSuperseded ChangeStatus = "superseded"
)

// ChangeRequest is a change to a live app, proposed by the planner and
// accepted by the customer.
type ChangeRequest struct {
	ID          string       `json:"id"`
	ProjectID   string       `json:"project_id"`
	Description string       `json:"description"`
	Status      ChangeStatus `json:"status"`
	CreatedAt   time.Time    `json:"created_at"`
}

// BuildKind is why a build runs.
type BuildKind string

const (
	BuildInitial BuildKind = "initial" // the first build, from an accepted spec
	BuildChange  BuildKind = "change"  // an accepted change request
	BuildFix     BuildKind = "fix"     // a failed release sent back to the builder
)

// BuildStatus is a build's state.
type BuildStatus string

const (
	BuildQueued    BuildStatus = "queued"
	BuildRunning   BuildStatus = "running"
	BuildSucceeded BuildStatus = "succeeded"
	BuildFailed    BuildStatus = "failed"
)

// BuildStage is the step a running build is at, in order. Each is resumable:
// the orchestrator records a stage's result before it moves on, and a stage
// begun again finds what it made.
type BuildStage string

const (
	StageRepo        BuildStage = "repo"         // make the repository with the template and SPEC.md
	StageApp         BuildStage = "app"          // make the Inframan application
	StageBuilder     BuildStage = "builder"      // wait for the builder agent's first release
	StageRun         BuildStage = "run"          // run the builder; wait for its pull request
	StagePullRequest BuildStage = "pull_request" // check the pull request
	StageMerge       BuildStage = "merge"        // merge it
	StageRelease     BuildStage = "release"      // wait for the merge's release
	StageSmoke       BuildStage = "smoke"        // ask the live app for / and /api/health
	StageDone        BuildStage = "done"
)

type Build struct {
	ID        string      `json:"id"`
	ProjectID string      `json:"project_id"`
	Kind      BuildKind   `json:"kind"`
	SpecID    string      `json:"spec_id,omitempty"`
	ChangeID  string      `json:"change_id,omitempty"`
	Attempt   int         `json:"attempt"` // 1 for the first try of this build's work
	Status    BuildStatus `json:"status"`
	Stage     BuildStage  `json:"stage"`
	// RunID is the builder agent's run on Inframan.
	RunID     string `json:"run_id,omitempty"`
	PRNumber  int    `json:"pr_number,omitempty"`
	PRURL     string `json:"pr_url,omitempty"`
	MergedSHA string `json:"merged_sha,omitempty"`
	// Revision is the Inframan release (revision number) of MergedSHA.
	Revision   int        `json:"revision,omitempty"`
	CostMicros int64      `json:"cost_micros"`
	Error      string     `json:"error,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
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
	// UpdateProject writes Status, RepoFullName, AppID, BuilderServiceID,
	// LiveURL and Error.
	UpdateProject(ctx context.Context, p Project) error

	// Conversations.
	AddConversation(ctx context.Context, projectID, conversationID string) (Conversation, error)
	// CurrentConversation is the project's newest conversation not ended.
	CurrentConversation(ctx context.Context, projectID string) (Conversation, error)
	EndConversation(ctx context.Context, conversationID string) error
	// ProjectOfConversation is how the MCP server knows whose call it is.
	ProjectOfConversation(ctx context.Context, conversationID string) (Project, error)

	// Messages, oldest first; limit 0 is all.
	AddMessage(ctx context.Context, m Message) (Message, error)
	Messages(ctx context.Context, projectID string, limit int) ([]Message, error)

	// Specs. ProposeSpec supersedes the project's earlier proposed spec and
	// moves a chatting project to spec_proposed. AcceptSpec is the customer's
	// Build it: ErrConflict where the spec is not the project's newest proposed.
	ProposeSpec(ctx context.Context, projectID, title, summary, markdown string) (Spec, error)
	Spec(ctx context.Context, id string) (Spec, error)
	LatestSpec(ctx context.Context, projectID string) (Spec, error)
	AcceptSpec(ctx context.Context, id string) (Spec, error)

	// Change requests, as specs.
	ProposeChange(ctx context.Context, projectID, description string) (ChangeRequest, error)
	Change(ctx context.Context, id string) (ChangeRequest, error)
	LatestChange(ctx context.Context, projectID string) (ChangeRequest, error)
	AcceptChange(ctx context.Context, id string) (ChangeRequest, error)
	MarkChangeDone(ctx context.Context, id string) error

	// Builds. CreateBuild refuses (ErrConflict) a project with a build queued
	// or running. ClaimBuild takes the oldest build queued, or running with its
	// lease expired, for worker, until lease from now (SELECT … FOR UPDATE
	// SKIP LOCKED); ok is false when there is none.
	CreateBuild(ctx context.Context, b Build) (Build, error)
	Build(ctx context.Context, id string) (Build, error)
	BuildsOf(ctx context.Context, projectID string) ([]Build, error)
	ActiveBuild(ctx context.Context, projectID string) (Build, error)
	ClaimBuild(ctx context.Context, worker string, lease time.Duration) (b Build, ok bool, err error)
	// UpdateBuild writes everything but ID, ProjectID, Kind and CreatedAt, and
	// renews the caller's lease.
	UpdateBuild(ctx context.Context, b Build) error
	// FinishBuildAndQueue writes finished (a build ending, failed) and creates
	// next (a fix build of the same project, queued) in one transaction, so a
	// crash between the two never loses the fix.
	FinishBuildAndQueue(ctx context.Context, finished Build, next Build) (Build, error)
	AddBuildEvent(ctx context.Context, buildID string, stage BuildStage, message string) error
	BuildEvents(ctx context.Context, buildID string, afterID int64) ([]BuildEvent, error)
}
