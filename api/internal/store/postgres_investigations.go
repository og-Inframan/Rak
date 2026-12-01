package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Investigations (investigation.go) on Postgres: rows of investigations
// (migrations 0036 and 0041).

var _ InvestigationStore = (*Postgres)(nil)

const investigationCols = `id::text, project_id::text, COALESCE(change_id::text, ''), trigger, requested_by, complaint, status,
	run_id, reproduced, cause, evidence, fix_task, summary, error, cost_micros, credits_milli, claimed_by, lease_until,
	created_at, started_at, reported_at, finished_at, commit_sha, COALESCE(lead_id::text, '')`

func scanInvestigation(row pgx.Row) (Investigation, error) {
	var v Investigation
	var status string
	var evidence []byte
	err := row.Scan(&v.ID, &v.ProjectID, &v.ChangeID, &v.Trigger, &v.RequestedBy, &v.Complaint, &status, &v.RunID,
		&v.Reproduced, &v.Cause, &evidence, &v.FixTask, &v.Summary, &v.Error, &v.CostMicros, &v.CreditsMilli, &v.ClaimedBy,
		&v.LeaseUntil, &v.CreatedAt, &v.StartedAt, &v.ReportedAt, &v.FinishedAt, &v.CommitSHA, &v.LeadID)
	if err != nil {
		return Investigation{}, mapErr(err)
	}
	v.Status = InvestigationStatus(status)
	if err := json.Unmarshal(evidence, &v.Evidence); err != nil {
		return Investigation{}, fmt.Errorf("store: an investigation's evidence: %w", err)
	}
	return v, nil
}

// InvestigationProblem is why inv is not one to keep, "" for one that is.
func InvestigationProblem(inv Investigation) string {
	switch {
	case inv.Trigger != InvestigateReport && inv.Trigger != InvestigateOperator:
		return "an investigation is a customer's report or an operator's"
	case strings.TrimSpace(inv.Complaint) == "":
		return "an investigation says what is broken"
	case utf8.RuneCountInString(inv.Complaint) > MaxComplaint:
		return fmt.Sprintf("what is broken is %d characters at most", MaxComplaint)
	case inv.Trigger == InvestigateReport && inv.ChangeID == "":
		return "a customer's report is the bug report of a change"
	case inv.Status != "" && inv.Status != InvestigationQueued && inv.Status != InvestigationReused:
		return "a new investigation is queued, or reuses an earlier one's report"
	case inv.Status == InvestigationReused && (inv.LeadID == "" || inv.ChangeID == "" || inv.Reproduced == nil):
		return "a change's investigation reuses the report of the earlier one it names"
	}
	return ""
}

// ReportProblem is why r is not a report to keep, "" for one that is.
func ReportProblem(r InvestigationReport) string {
	switch {
	case strings.TrimSpace(r.Summary) == "":
		return "summary is what you tried and found, in a line or two"
	case r.Reproduced && strings.TrimSpace(r.Cause) == "":
		return "cause is why the bug happens, where you reproduced it"
	case r.Reproduced && strings.TrimSpace(r.FixTask) == "":
		return "fix_task is the exact change that fixes it, where you reproduced it"
	case utf8.RuneCountInString(r.Cause) > MaxInvestigationCause:
		return fmt.Sprintf("cause is %d characters at most", MaxInvestigationCause)
	case utf8.RuneCountInString(r.FixTask) > MaxFixTask:
		return fmt.Sprintf("fix_task is %d characters at most", MaxFixTask)
	case utf8.RuneCountInString(r.Summary) > MaxInvestigationCause:
		return fmt.Sprintf("summary is %d characters at most", MaxInvestigationCause)
	case len(r.Evidence) > MaxInvestigationEvidence:
		return fmt.Sprintf("evidence is %d items at most: the ones that show it", MaxInvestigationEvidence)
	}
	for _, e := range r.Evidence {
		if strings.TrimSpace(e) == "" || utf8.RuneCountInString(e) > MaxEvidenceItem {
			return fmt.Sprintf("each item of evidence is a request and its answer, or what a page showed, %d characters at most", MaxEvidenceItem)
		}
	}
	return ""
}

func (p *Postgres) CreateInvestigation(ctx context.Context, inv Investigation) (Investigation, error) {
	if !isID(inv.ProjectID) || (inv.ChangeID != "" && !isID(inv.ChangeID)) || (inv.LeadID != "" && !isID(inv.LeadID)) {
		return Investigation{}, ErrNotFound
	}
	if why := InvestigationProblem(inv); why != "" {
		return Investigation{}, errors.New("store: " + why)
	}
	if inv.Status != InvestigationReused {
		return scanInvestigation(p.pool.QueryRow(ctx, `INSERT INTO investigations (project_id, change_id, trigger, requested_by,
			complaint, commit_sha, lead_id)
			SELECT $1, $2, $3, $4, $5, $6, $7 WHERE $7::uuid IS NULL
				OR EXISTS (SELECT 1 FROM investigations WHERE id = $7 AND project_id = $1)
			RETURNING `+investigationCols,
			inv.ProjectID, nullID(inv.ChangeID), inv.Trigger, inv.RequestedBy, strings.TrimSpace(inv.Complaint), inv.CommitSHA,
			nullID(inv.LeadID)))
	}
	// Reused: ended as it is kept, with the report of its lead.
	evidence, err := json.Marshal(cleanEvidence(inv.Evidence))
	if err != nil {
		return Investigation{}, err
	}
	return scanInvestigation(p.pool.QueryRow(ctx, `INSERT INTO investigations (project_id, change_id, trigger, requested_by,
		complaint, commit_sha, lead_id, status, reproduced, cause, evidence, fix_task, summary, reported_at, finished_at)
		SELECT $1, $2, $3, $4, $5, $6, $7, 'reused', $8, $9, $10::jsonb, $11, $12, clock_timestamp(), clock_timestamp()
		WHERE EXISTS (SELECT 1 FROM investigations WHERE id = $7 AND project_id = $1)
		RETURNING `+investigationCols,
		inv.ProjectID, nullID(inv.ChangeID), inv.Trigger, inv.RequestedBy, strings.TrimSpace(inv.Complaint), inv.CommitSHA,
		nullID(inv.LeadID), *inv.Reproduced, strings.TrimSpace(inv.Cause), string(evidence), strings.TrimSpace(inv.FixTask),
		strings.TrimSpace(inv.Summary)))
}

func (p *Postgres) Investigation(ctx context.Context, id string) (Investigation, error) {
	if !isID(id) {
		return Investigation{}, ErrNotFound
	}
	return scanInvestigation(p.pool.QueryRow(ctx, "SELECT "+investigationCols+" FROM investigations WHERE id = $1", id))
}

func (p *Postgres) InvestigationsOf(ctx context.Context, projectID string, limit int) ([]Investigation, error) {
	if !isID(projectID) {
		return []Investigation{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	rows, err := p.pool.Query(ctx, "SELECT "+investigationCols+` FROM investigations WHERE project_id = $1
		ORDER BY created_at DESC, id LIMIT $2`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Investigation{}
	for rows.Next() {
		v, err := scanInvestigation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (p *Postgres) InvestigationOfChange(ctx context.Context, changeID string) (Investigation, error) {
	if !isID(changeID) {
		return Investigation{}, ErrNotFound
	}
	return scanInvestigation(p.pool.QueryRow(ctx, "SELECT "+investigationCols+" FROM investigations WHERE change_id = $1", changeID))
}

func (p *Postgres) InvestigationOfRun(ctx context.Context, runID string) (Investigation, error) {
	if strings.TrimSpace(runID) == "" {
		return Investigation{}, ErrNotFound
	}
	return scanInvestigation(p.pool.QueryRow(ctx, "SELECT "+investigationCols+" FROM investigations WHERE run_id = $1", runID))
}

func (p *Postgres) ClaimInvestigation(ctx context.Context, worker string, lease time.Duration) (Investigation, bool, error) {
	v, err := scanInvestigation(p.pool.QueryRow(ctx, `UPDATE investigations SET status = 'running', claimed_by = $1,
		lease_until = clock_timestamp() + make_interval(secs => $2), started_at = COALESCE(started_at, clock_timestamp())
		WHERE id = (SELECT id FROM investigations WHERE status IN ('queued', 'running')
			AND (lease_until IS NULL OR lease_until < clock_timestamp())
			ORDER BY created_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+investigationCols, worker, lease.Seconds()))
	if errors.Is(err, ErrNotFound) {
		return Investigation{}, false, nil
	}
	if err != nil {
		return Investigation{}, false, err
	}
	return v, true, nil
}

func (p *Postgres) SaveInvestigation(ctx context.Context, inv Investigation, lease time.Duration) error {
	if !isID(inv.ID) {
		return ErrNotFound
	}
	if inv.Status.Ended() {
		lease = 0
	}
	var until *time.Time
	if lease > 0 {
		t := time.Now().Add(lease)
		until = &t
	}
	tag, err := p.pool.Exec(ctx, `UPDATE investigations SET status = $3, run_id = $4, error = $5, cost_micros = $6,
		credits_milli = $7, lease_until = $8, finished_at = $9, commit_sha = $10
		WHERE id = $1 AND claimed_by = $2 AND status = 'running'`,
		inv.ID, inv.ClaimedBy, string(inv.Status), inv.RunID, inv.Error, inv.CostMicros, inv.CreditsMilli, until, inv.FinishedAt,
		inv.CommitSHA)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (p *Postgres) ReportInvestigation(ctx context.Context, id string, r InvestigationReport) error {
	if !isID(id) {
		return ErrNotFound
	}
	if why := ReportProblem(r); why != "" {
		return errors.New("store: " + why)
	}
	evidence, err := json.Marshal(cleanEvidence(r.Evidence))
	if err != nil {
		return err
	}
	tag, err := p.pool.Exec(ctx, `UPDATE investigations SET reproduced = $2, cause = $3, evidence = $4::jsonb, fix_task = $5,
		summary = $6, reported_at = clock_timestamp() WHERE id = $1 AND status IN ('queued', 'running')`,
		id, r.Reproduced, strings.TrimSpace(r.Cause), string(evidence), strings.TrimSpace(r.FixTask), strings.TrimSpace(r.Summary))
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := p.Investigation(ctx, id); err != nil {
			return err
		}
		return ErrConflict
	}
	return nil
}

// cleanEvidence is evidence trimmed, an empty list (never null) for none.
func cleanEvidence(in []string) []string {
	out := []string{}
	for _, e := range in {
		if e = strings.TrimSpace(e); e != "" {
			out = append(out, e)
		}
	}
	return out
}
