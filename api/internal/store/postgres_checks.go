package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Checks (check.go) on Postgres: rows of checks (migration 0036).

var _ CheckStore = (*Postgres)(nil)

const checkCols = `id::text, project_id::text, build_id::text, seq, subject, round, run_id, status, verdict, issues, summary,
	cost_micros, created_at, reported_at, finished_at, design_required`

func scanCheck(row pgx.Row) (Check, error) {
	var c Check
	var status string
	var issues []byte
	err := row.Scan(&c.ID, &c.ProjectID, &c.BuildID, &c.Seq, &c.Subject, &c.Round, &c.RunID, &status, &c.Verdict, &issues,
		&c.Summary, &c.CostMicros, &c.CreatedAt, &c.ReportedAt, &c.FinishedAt, &c.DesignRequired)
	if err != nil {
		return Check{}, mapErr(err)
	}
	c.Status = CheckStatus(status)
	if err := json.Unmarshal(issues, &c.Issues); err != nil {
		return Check{}, fmt.Errorf("store: a check's issues: %w", err)
	}
	return c, nil
}

func validCheckStatus(s CheckStatus) bool {
	switch s {
	case CheckRunning, CheckPassed, CheckIssues, CheckNoVerdict:
		return true
	}
	return false
}

func (p *Postgres) CreateCheck(ctx context.Context, c Check) (Check, error) {
	if !isID(c.ProjectID) || !isID(c.BuildID) {
		return Check{}, ErrNotFound
	}
	if strings.TrimSpace(c.Subject) == "" || c.Seq < 1 || c.Round < 1 {
		return Check{}, errors.New("store: a check names its subject, its task and its round")
	}
	return scanCheck(p.pool.QueryRow(ctx, `INSERT INTO checks (project_id, build_id, seq, subject, round, run_id, design_required)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+checkCols,
		c.ProjectID, c.BuildID, c.Seq, c.Subject, c.Round, c.RunID, c.DesignRequired))
}

func (p *Postgres) ChecksOf(ctx context.Context, projectID, subject string) ([]Check, error) {
	if !isID(projectID) {
		return []Check{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+checkCols+" FROM checks WHERE project_id = $1 AND subject = $2 ORDER BY round", projectID, subject)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Check{}
	for rows.Next() {
		c, err := scanCheck(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (p *Postgres) CheckOfRun(ctx context.Context, runID string) (Check, error) {
	if strings.TrimSpace(runID) == "" {
		return Check{}, ErrNotFound
	}
	return scanCheck(p.pool.QueryRow(ctx, "SELECT "+checkCols+" FROM checks WHERE run_id = $1", runID))
}

func (p *Postgres) SetCheckRun(ctx context.Context, id, runID string) error {
	if !isID(id) {
		return ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, "UPDATE checks SET run_id = $2 WHERE id = $1", id, runID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) ReportCheck(ctx context.Context, id, verdict, summary string, issues []CheckIssue) error {
	if !isID(id) {
		return ErrNotFound
	}
	if verdict != VerdictPass && verdict != VerdictIssues {
		return fmt.Errorf("store: %q is no verdict", verdict)
	}
	if issues == nil {
		issues = []CheckIssue{}
	}
	raw, err := json.Marshal(issues)
	if err != nil {
		return err
	}
	tag, err := p.pool.Exec(ctx, `UPDATE checks SET verdict = $2, summary = $3, issues = $4, reported_at = clock_timestamp()
		WHERE id = $1 AND status = 'running'`, id, verdict, summary, raw)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		var status string
		if err := p.pool.QueryRow(ctx, "SELECT status FROM checks WHERE id = $1", id).Scan(&status); err != nil {
			return mapErr(err)
		}
		return fmt.Errorf("%w: the check has ended (%s)", ErrConflict, status)
	}
	return nil
}

func (p *Postgres) FinishCheck(ctx context.Context, id string, status CheckStatus, costMicros int64) error {
	if !isID(id) {
		return ErrNotFound
	}
	if !validCheckStatus(status) || status == CheckRunning {
		return fmt.Errorf("store: a check ends passed, with issues or with no verdict, not %q", status)
	}
	tag, err := p.pool.Exec(ctx, `UPDATE checks SET status = $2, cost_micros = $3, finished_at = COALESCE(finished_at, clock_timestamp())
		WHERE id = $1`, id, string(status), max(costMicros, 0))
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// setAsideChecks takes the project's checks of subjects out of RAK's reading,
// in tx: each is renamed under why ("replaced", "resumed") and its id, kept
// for history. statuses, where given, are the only ones set aside; a running
// check is never, as its run reports to it.
//
// Two uses: an amendment of a change's plan replaces its steps from one on,
// whose acceptance tests and fix rounds were for the words replaced; and a
// step tried again gets its fix rounds afresh (its acceptance tests kept).
func setAsideChecks(ctx context.Context, tx pgx.Tx, projectID, why string, statuses []string, subjects ...string) error {
	if len(subjects) == 0 {
		return nil
	}
	if statuses == nil {
		statuses = []string{}
	}
	_, err := tx.Exec(ctx, `UPDATE checks SET subject = $2 || ':' || id::text || ':' || subject
		WHERE project_id = $1 AND subject = ANY($3) AND status <> 'running'
		  AND (cardinality($4::text[]) = 0 OR status = ANY($4))`,
		projectID, why, subjects, statuses)
	return err
}

// stepChecks is a step's check subject and its acceptance tests' subject.
func stepChecks(subject string) []string { return []string{subject, AcceptanceSubject(subject)} }

// roundStatuses are the statuses of a check that count as a fix round, or
// end one without a verdict: what a step tried again leaves behind.
var roundStatuses = []string{string(CheckIssues), string(CheckNoVerdict)}
