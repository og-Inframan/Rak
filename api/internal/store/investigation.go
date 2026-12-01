package store

import (
	"context"
	"time"
)

// An investigation of a reported bug (docs/plans/haiku-checker.md, mode 2):
// RAK runs its checker agent, on a stronger model, with what someone says
// is broken; it clones the app's repository, boots the app's engine in its
// run with test people signed in, reproduces the bug, finds its cause and
// reports it (rak_report_investigation): the cause, the evidence and the
// exact task to fix it. It changes no code. A customer's report a change
// fixes (ChangeRequest.BugReport) is investigated before the change's
// builder runs, which is given what it found; an operator's (RAK's admin
// console, or its API) reports, and is part of the project's history as
// every investigation is: the planner reads the recent ones
// (rak_get_project) and names the one of the same problem a change fixes
// (ChangeRequest.InvestigationID). A change's investigation starts from an
// earlier one as its lead (LeadID), and reuses the finding of the one named
// (InvestigationReused) where it reproduced the bug on the app's main commit
// as it is still (CommitSHA).

// InvestigationStatus is how an investigation stands.
type InvestigationStatus string

const (
	// InvestigationQueued waits for a worker to claim it.
	InvestigationQueued InvestigationStatus = "queued"
	// InvestigationRunning is claimed: its run is being started or followed.
	InvestigationRunning InvestigationStatus = "running"
	// InvestigationReported ended with the investigator's report.
	InvestigationReported InvestigationStatus = "reported"
	// InvestigationNoReport ended with its run, which reported nothing.
	InvestigationNoReport InvestigationStatus = "no_report"
	// InvestigationFailed could not be run: why is its Error.
	InvestigationFailed InvestigationStatus = "failed"
	// InvestigationReused ran no run: its change's bug report is the one an
	// earlier investigation (its LeadID) reproduced on the app's main commit
	// as it is still, whose report it carries.
	InvestigationReused InvestigationStatus = "reused"
)

// Ended says the investigation will not change again.
func (s InvestigationStatus) Ended() bool {
	return s != InvestigationQueued && s != InvestigationRunning
}

// Who an investigation was asked by, which decides who pays for it.
const (
	// InvestigateReport is a customer's bug report a change fixes: their
	// credits pay for it, as for the build it is part of.
	InvestigateReport = "report"
	// InvestigateOperator is RAK's own (its admin console, its API): RAK
	// pays, and it is counted in credits on the investigation alone.
	InvestigateOperator = "operator"
)

// MaxComplaint is the most of what is reported broken.
const MaxComplaint = 4000

// Investigation is one investigation of a project's reported bug.
type Investigation struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	// ChangeID is the change whose bug report it is ("" for an operator's).
	ChangeID string `json:"change_id,omitempty"`
	// Trigger is InvestigateReport or InvestigateOperator; RequestedBy the
	// operator's user, for one of theirs.
	Trigger     string `json:"trigger"`
	RequestedBy string `json:"requested_by,omitempty"`
	// Complaint is what is broken, as it was reported.
	Complaint string              `json:"complaint"`
	Status    InvestigationStatus `json:"status"`
	RunID     string              `json:"run_id,omitempty"`
	// What the investigator reported (the MCP server writes it): whether
	// it reproduced the bug, its cause, the evidence that shows it (the
	// requests and answers, what a page showed), and the exact task that
	// fixes it; Summary its line of what it tried.
	Reproduced *bool    `json:"reproduced,omitempty"`
	Cause      string   `json:"cause,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
	FixTask    string   `json:"fix_task,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	// Error is why one failed.
	Error string `json:"error,omitempty"`
	// CommitSHA is the app's main commit when its run started (or when it
	// reused a finding), "" where RAK could not read it.
	CommitSHA string `json:"commit_sha,omitempty"`
	// LeadID is the earlier investigation it started from: given to its
	// investigator and its change's builder as a lead, or, for one reused,
	// the one whose report it carries.
	LeadID string `json:"lead_id,omitempty"`
	// CostMicros is what its run cost; CreditsMilli that in milli-credits,
	// charged to the customer for a report's, and counted for RAK's own.
	CostMicros   int64 `json:"cost_micros"`
	CreditsMilli int64 `json:"credits_milli"`
	// ClaimedBy and LeaseUntil are the worker that holds it, while it runs.
	ClaimedBy  string     `json:"-"`
	LeaseUntil *time.Time `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	ReportedAt *time.Time `json:"reported_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Reported says the investigation has the investigator's report, its own
// or (reused) an earlier one's.
func (inv Investigation) Reported() bool { return inv.Reproduced != nil }

// How a change used an investigation's finding (InvestigationUse.How).
const (
	// UsedOwn is the change's own investigation, its bug report's.
	UsedOwn = "own"
	// UsedReused is a change that reused the finding, not investigating
	// again: the app's main commit was the one it was found on.
	UsedReused = "reused"
	// UsedLead is a change whose investigation and builder were given it as
	// a lead.
	UsedLead = "lead"
)

// InvestigationUse is a change whose builder was given an investigation's
// finding, and how.
type InvestigationUse struct {
	ChangeID string `json:"change_id"`
	How      string `json:"how"`
}

// InvestigationUses are the changes each investigation of list reached, by
// its id: its own change, where it reported, and the changes whose
// investigation took it as its lead or reused it. list is a project's,
// newest first, as InvestigationsOf gives it, so every investigation that
// took one of them as its lead is in it.
func InvestigationUses(list []Investigation) map[string][]InvestigationUse {
	out := map[string][]InvestigationUse{}
	for i := len(list) - 1; i >= 0; i-- {
		inv := list[i]
		if inv.ChangeID != "" && inv.Reported() {
			out[inv.ID] = append(out[inv.ID], InvestigationUse{ChangeID: inv.ChangeID, How: UsedOwn})
		}
		if inv.LeadID != "" && inv.ChangeID != "" {
			how := UsedLead
			if inv.Status == InvestigationReused {
				how = UsedReused
			}
			out[inv.LeadID] = append(out[inv.LeadID], InvestigationUse{ChangeID: inv.ChangeID, How: how})
		}
	}
	return out
}

// InvestigationReport is what the investigator reports.
type InvestigationReport struct {
	Reproduced bool
	Cause      string
	Evidence   []string
	FixTask    string
	Summary    string
}

// The report's limits.
const (
	MaxInvestigationCause    = 2000
	MaxInvestigationEvidence = 10
	MaxEvidenceItem          = 2000
	MaxFixTask               = 4000
)

// InvestigationStore keeps investigations. Postgres is one; a Store that is
// not one investigates nothing, and a change's builder is given its bug
// report as the customer said it.
type InvestigationStore interface {
	// CreateInvestigation keeps a new investigation, queued, with its lead
	// and commit where it has them; or, given InvestigationReused, ended
	// with the report it carries (its lead's). One of a change already
	// there is ErrConflict.
	CreateInvestigation(ctx context.Context, inv Investigation) (Investigation, error)
	Investigation(ctx context.Context, id string) (Investigation, error)
	// InvestigationsOf is the project's investigations, newest first, limit
	// at most.
	InvestigationsOf(ctx context.Context, projectID string, limit int) ([]Investigation, error)
	// InvestigationOfChange is the change's investigation; ErrNotFound for
	// none.
	InvestigationOfChange(ctx context.Context, changeID string) (Investigation, error)
	// InvestigationOfRun is the investigation whose run is runID: how the
	// MCP server knows whose report it is. ErrNotFound for none.
	InvestigationOfRun(ctx context.Context, runID string) (Investigation, error)
	// ClaimInvestigation claims the oldest investigation queued, or running
	// with its lease lapsed (its worker stopped), for worker until lease
	// from now, running; false for none.
	ClaimInvestigation(ctx context.Context, worker string, lease time.Duration) (Investigation, bool, error)
	// SaveInvestigation writes what the worker that holds it changed of it
	// (its status, run, commit, error, cost, times), renewing its lease by lease;
	// ErrLeaseLost where another worker holds it now.
	SaveInvestigation(ctx context.Context, inv Investigation, lease time.Duration) error
	// ReportInvestigation keeps the investigator's report of a running
	// investigation (a later one replaces an earlier); an ended one is
	// ErrConflict.
	ReportInvestigation(ctx context.Context, id string, r InvestigationReport) error
}
