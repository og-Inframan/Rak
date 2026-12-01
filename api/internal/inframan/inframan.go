// Package inframan is what RAK asks of Inframan, over the inframan-go SDK
// (sdk.go): make a project's application, run its builder agent, follow its
// releases. RAK signs in as the service account "rak-api" (docs/plans/
// rak-platform.md, C1).
package inframan

import (
	"context"
	"time"
)

type CreateApplicationInput struct {
	// Name is the application's name: the section of the repository's
	// inframan.yaml it is made from (the project's slug, or its builder's).
	Name string
	// Namespace is the application's namespace, its section's namespace:
	// "" for its name. The builder's application is in RAK's own (rak),
	// beside the MCP server its agents call.
	Namespace string
	// Repository is owner/name; the instance's GitHub App must be installed on
	// its owner.
	Repository       string
	Branch           string
	InfrastructureID string
	// PipelineID is the infrastructure's pipeline the application is linked
	// to: create_application takes pipelines, and the pipelines decide the
	// infrastructure. Empty, the SDK's Platform finds the one named for RAK.
	PipelineID string
	// GitHubAppID is the platform's record of the GitHub App installed on
	// the repository's owner (get_github_app_status's id, not GitHub's
	// app_id). Empty, the SDK's Platform finds it by the owner.
	GitHubAppID string
}

type Service struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Type is web, worker, job or agent.
	Type string `json:"type"`
	// AutoDomainHost is the service's automatic HTTPS address's host, once
	// given.
	AutoDomainHost string `json:"auto_domain_host,omitempty"`
	// AutoDomainHosts are its more automatic addresses' hosts, by name, once
	// given: a web service whose inframan.yaml names auto_domain_names is
	// served at each too (https://<name>-<slug>.…). Nil where it has none.
	AutoDomainHosts map[string]string `json:"auto_domain_hosts,omitempty"`
}

type Application struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	Status    string    `json:"status"`
	Services  []Service `json:"services"`
}

// Agent is an agent's status: ready, running, not_released, not_connected,
// stopped, failing or last_run_failed (Inframan's own words), and why.
type Agent struct {
	ServiceID    string `json:"service_id"`
	Status       string `json:"status"`
	StatusDetail string `json:"status_detail,omitempty"`
}

type PullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Branch string `json:"branch"`
	// State is open, merged or closed.
	State string `json:"state"`
	Title string `json:"title,omitempty"`
	// Seq is which of the run's pull requests it is, from 1, where the
	// platform says.
	Seq int `json:"seq,omitempty"`
	// Partial says it holds unfinished work: a run near one of its limits
	// (its time, its budget, its turns), or stopped, publishes what it has
	// so far, and Inframan opens it as a draft ("[Unfinished] …"). Draft
	// says GitHub has it as one. A publish that is not partial clears both.
	Partial bool `json:"partial,omitempty"`
	Draft   bool `json:"draft,omitempty"`
}

// Unfinished says the pull request holds work its run did not finish, and is
// not to be merged: GitHub refuses a draft, and one opened as an ordinary
// pull request (a repository without drafts) would put half a task live.
func (pr PullRequest) Unfinished() bool { return pr.Partial || pr.Draft }

// RunStatus is an agent run's state, as Inframan says it.
type RunStatus string

const (
	RunQueued           RunStatus = "queued"
	RunRunning          RunStatus = "running"
	RunAwaitingApproval RunStatus = "awaiting_approval"
	RunSucceeded        RunStatus = "succeeded"
	RunFailed           RunStatus = "failed"
	RunTimedOut         RunStatus = "timed_out"
	RunCancelled        RunStatus = "cancelled"
	RunSkipped          RunStatus = "skipped"
	RunBudgetReached    RunStatus = "budget_reached"
)

// Finished says the run will not change again.
func (s RunStatus) Finished() bool {
	switch s {
	case RunQueued, RunRunning, RunAwaitingApproval:
		return false
	}
	return true
}

type Run struct {
	ID         string    `json:"id"`
	Status     RunStatus `json:"status"`
	Summary    string    `json:"summary,omitempty"`
	Error      string    `json:"error,omitempty"`
	CostMicros int64     `json:"cost_micros"`
	// PullRequest is the newest pull request the run opened, and
	// PullRequests every one of them, newest first, where the platform says
	// (SeveralPRs).
	PullRequest  *PullRequest  `json:"pull_request,omitempty"`
	PullRequests []PullRequest `json:"pull_requests,omitempty"`
	// SeveralPRs says the platform lists a run's pull requests: one that
	// opens its next once the one before was merged, so one run can publish
	// several (docs/plans/builder-loop.md).
	SeveralPRs bool       `json:"several_prs,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// RunEvent is a line of a run's transcript: what the builder is doing, for
// the customer's progress view (a tool's name and a few words, never its
// output).
type RunEvent struct {
	N    int    `json:"n"`
	Kind string `json:"kind"` // text, tool, note, result
	Text string `json:"text"`
	// At is when the run did it; zero where the platform did not say.
	At time.Time `json:"at,omitempty"`
	// ToolID pairs a tool call with its result.
	ToolID string `json:"tool_id,omitempty"`
	// Says is what the builder said a tool call is for, in its own few
	// words: a command's description, the task its task list marks in
	// progress. "" for none.
	Says string `json:"says,omitempty"`
	// Outcome is, for a result (Kind "result", Text ""), how the test or
	// build it answered came out: OutcomePassed, OutcomeFailed, or "" where
	// its output does not say. The output itself is never kept.
	Outcome string `json:"outcome,omitempty"`
}

// A result's outcome, read from its output.
const (
	OutcomePassed = "passed"
	OutcomeFailed = "failed"
)

// ReleaseStatus is a release's state: pending, running, succeeded or failed.
type Release struct {
	Revision  int       `json:"revision"`
	Commit    string    `json:"commit"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Platform is Inframan, as RAK uses it. NewSDK implements it over the SDK; tests
// use a fake.
type Platform interface {
	// CreateApplication makes the application, or returns the one of that
	// name already made from that repository.
	CreateApplication(ctx context.Context, in CreateApplicationInput) (Application, error)
	Application(ctx context.Context, appID string) (Application, error)
	Agent(ctx context.Context, serviceID string) (Agent, error)
	RunAgent(ctx context.Context, serviceID, input string) (Run, error)
	AgentRun(ctx context.Context, runID string) (Run, error)
	// RunEvents is the run's transcript from offset, and the offset after it.
	RunEvents(ctx context.Context, runID string, offset int) ([]RunEvent, int, error)
	StopRun(ctx context.Context, runID string) error
	// Releases is the application's releases, newest first.
	Releases(ctx context.Context, appID string) ([]Release, error)
	// SkippedRelease says Inframan skipped releasing the push of commit: it
	// changed nothing the application runs (or asked to skip), so no
	// release of it comes.
	SkippedRelease(ctx context.Context, appID, commit string) (bool, error)
	// ReleaseFailure is what went wrong in a failed release, in a few
	// thousand characters a builder can act on: the failing step and its log's
	// tail.
	ReleaseFailure(ctx context.Context, appID string, revision int) (string, error)
	Deactivate(ctx context.Context, appID string) error
}
