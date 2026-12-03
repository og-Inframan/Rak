package store

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// A check of what a build just released (docs/plans/haiku-checker.md): on a
// plan with a checker, once a step's release is live and the app answers,
// RAK runs its checker agent on the live app, and the checker reports
// (rak_report_check) that it passes, or the issues it found, which go back
// to the builder as a fix, two rounds at most.

// CheckStatus is how a check stands.
type CheckStatus string

const (
	// CheckRunning is a check whose run is under way, or about to be.
	CheckRunning CheckStatus = "running"
	// CheckPassed is a check whose checker found nothing to fix.
	CheckPassed CheckStatus = "passed"
	// CheckIssues is a check whose checker found issues, which go back to
	// the builder as a fix.
	CheckIssues CheckStatus = "issues"
	// CheckNoVerdict is a check whose run ended without a report.
	CheckNoVerdict CheckStatus = "no_verdict"
)

// Ended says the check will not change again.
func (s CheckStatus) Ended() bool { return s != CheckRunning }

// CheckIssue is one thing the checker found wrong: what, where (a page, a
// route, a file), and how to reproduce it.
type CheckIssue struct {
	What      string `json:"what"`
	Where     string `json:"where,omitempty"`
	Reproduce string `json:"reproduce,omitempty"`
}

// Check is one check of a subject: what a build released for a step of a
// spec ("spec:<id>:step:2") or of a change's plan ("change:<id>:step:1").
// A subject is checked at most MaxCheckRounds+1 times: once after it goes
// live, and once after each fix of its issues.
type Check struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	// BuildID and Seq are the build, and its task (Build.ReportSeq), the
	// check is of: a check whose issues are not yet handed to the builder
	// is the build's task's still.
	BuildID string `json:"build_id"`
	Seq     int    `json:"seq"`
	Subject string `json:"subject"`
	// Round is the check's number for its subject, from 1.
	Round int `json:"round"`
	// DesignRequired is fixed when the check starts, so its run knows
	// whether a pass must include a review of the selected home mockup.
	DesignRequired bool `json:"design_required,omitempty"`
	// RunID is the checker's run, "" until it is started.
	RunID  string      `json:"run_id,omitempty"`
	Status CheckStatus `json:"status"`
	// Verdict and Issues are what the checker reported (the MCP server
	// writes them): "pass" or "issues", "" before it reported. Summary is
	// its line of what it tried, or the test script in a preparation check.
	Verdict    string       `json:"verdict,omitempty"`
	Issues     []CheckIssue `json:"issues,omitempty"`
	Summary    string       `json:"summary,omitempty"`
	CostMicros int64        `json:"cost_micros"`
	CreatedAt  time.Time    `json:"created_at"`
	ReportedAt *time.Time   `json:"reported_at,omitempty"`
	FinishedAt *time.Time   `json:"finished_at,omitempty"`
}

// MaxCheckRounds is how many times a subject's issues go back to the builder:
// after them, the build moves on.
const MaxCheckRounds = 2

// The checker's verdicts.
const (
	VerdictPass   = "pass"
	VerdictIssues = "issues"
)

// CheckSubjectOfStep and CheckSubjectOfChange are what a check is of.
func CheckSubjectOfStep(specID string, step int) string {
	return "spec:" + specID + ":step:" + strconv.Itoa(step)
}
func CheckSubjectOfChange(changeID string, step int) string {
	return "change:" + changeID + ":step:" + strconv.Itoa(step)
}

// AcceptanceSubject separates test preparation from post-release checks and fix rounds.
func AcceptanceSubject(subject string) string { return "acceptance:" + subject }

func (c Check) PreparesAcceptance() bool { return strings.HasPrefix(c.Subject, "acceptance:") }

const MaxAcceptanceTestSize = 12_000

// CheckStore keeps checks. Postgres is one; a Store that is not one runs no
// checker, and a build goes live as it did before checks.
type CheckStore interface {
	// CreateCheck keeps a new check, running, its round the next of its
	// subject's. A check of the same project, subject and round already
	// there is ErrConflict.
	CreateCheck(ctx context.Context, c Check) (Check, error)
	// ChecksOf is the project's checks of subject, oldest first.
	ChecksOf(ctx context.Context, projectID, subject string) ([]Check, error)
	// CheckOfRun is the check whose run is runID: how the MCP server knows
	// whose report it is. ErrNotFound for none.
	CheckOfRun(ctx context.Context, runID string) (Check, error)
	// SetCheckRun records the check's run, once it is started.
	SetCheckRun(ctx context.Context, id, runID string) error
	// ReportCheck keeps what the checker reported of a running check: its
	// verdict, its issues and its summary (a later report replaces an
	// earlier one while the check runs). An ended check is ErrConflict.
	ReportCheck(ctx context.Context, id, verdict, summary string, issues []CheckIssue) error
	// FinishCheck ends the check with status and what its run cost.
	FinishCheck(ctx context.Context, id string, status CheckStatus, costMicros int64) error
}
