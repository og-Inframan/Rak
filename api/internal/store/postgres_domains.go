package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// A customer's own domains (domains.go) on Postgres: one row of each in
// app_domains (migration 0034), its domain unique across every project.

var _ AppDomains = (*Postgres)(nil)

const appDomainCols = `id::text, project_id::text, app, domain, state, inframan_id, error, commit_sha, committed_at,
	checked_at, live_at, created_at, updated_at`

func scanAppDomain(row pgx.Row) (AppDomain, error) {
	var d AppDomain
	var state string
	err := row.Scan(&d.ID, &d.ProjectID, &d.App, &d.Domain, &state, &d.InframanID, &d.Error, &d.CommitSHA, &d.CommittedAt,
		&d.CheckedAt, &d.LiveAt, &d.CreatedAt, &d.UpdatedAt)
	d.State = DomainState(state)
	return d, mapErr(err)
}

func scanAppDomains(rows pgx.Rows) ([]AppDomain, error) {
	defer rows.Close()
	out := []AppDomain{}
	for rows.Next() {
		d, err := scanAppDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// maxDomainError is the longest error kept: the column's bound.
const maxDomainError = 1000

func domainError(s string) string {
	if r := []rune(s); len(r) > maxDomainError {
		return string(r[:maxDomainError-1]) + "…"
	}
	return s
}

func stateNames(states []DomainState) []string {
	out := make([]string, len(states))
	for i, s := range states {
		out[i] = string(s)
	}
	return out
}

func (p *Postgres) AddAppDomain(ctx context.Context, projectID, app, domain string, max int) (AppDomain, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if !isID(projectID) || !isAndroidApp(app) {
		return AppDomain{}, ErrNotFound
	}
	if domain == "" {
		return AppDomain{}, fmt.Errorf("store: a domain is needed")
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return AppDomain{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a rollback after a commit does nothing
	// The project's row, locked: two adds of one project count its domains
	// one after the other.
	if _, err := tx.Exec(ctx, "SELECT 1 FROM projects WHERE id = $1 FOR UPDATE", projectID); err != nil {
		return AppDomain{}, mapErr(err)
	}
	have, err := scanAppDomain(tx.QueryRow(ctx, "SELECT "+appDomainCols+" FROM app_domains WHERE domain = $1 FOR UPDATE", domain))
	switch {
	case errors.Is(err, ErrNotFound):
	case err != nil:
		return AppDomain{}, err
	case have.ProjectID != projectID:
		return AppDomain{}, ErrDomainTaken
	case have.State != DomainDetached:
		return AppDomain{}, ErrDomainAdded
	}
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM app_domains WHERE project_id = $1 AND app = $2 AND state <> 'detached'",
		projectID, app).Scan(&count); err != nil {
		return AppDomain{}, err
	}
	if max > 0 && count >= max {
		return AppDomain{}, ErrTooManyDomains
	}
	var d AppDomain
	if have.ID != "" {
		// Taken off the app, still on Inframan: the app's again, and its
		// certificate read again from where Inframan has it.
		state := DomainIssuing
		if have.InframanID == "" {
			state = DomainDNS
		}
		d, err = scanAppDomain(tx.QueryRow(ctx, `UPDATE app_domains SET app = $2, state = $3, error = '', commit_sha = '',
			committed_at = NULL, checked_at = NULL, live_at = NULL, created_at = clock_timestamp(), updated_at = clock_timestamp()
			WHERE id = $1 RETURNING `+appDomainCols, have.ID, app, string(state)))
	} else {
		d, err = scanAppDomain(tx.QueryRow(ctx, `INSERT INTO app_domains (project_id, app, domain) VALUES ($1, $2, $3)
			RETURNING `+appDomainCols, projectID, app, domain))
	}
	if err != nil {
		if errors.Is(err, ErrConflict) {
			// Added by another a moment ago.
			return AppDomain{}, ErrDomainTaken
		}
		return AppDomain{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AppDomain{}, mapErr(err)
	}
	return d, nil
}

func (p *Postgres) AppDomain(ctx context.Context, id string) (AppDomain, error) {
	if !isID(id) {
		return AppDomain{}, ErrNotFound
	}
	return scanAppDomain(p.pool.QueryRow(ctx, "SELECT "+appDomainCols+" FROM app_domains WHERE id = $1", id))
}

func (p *Postgres) AppDomainsOf(ctx context.Context, projectID string) ([]AppDomain, error) {
	if !isID(projectID) {
		return []AppDomain{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+appDomainCols+" FROM app_domains WHERE project_id = $1 ORDER BY created_at, domain", projectID)
	if err != nil {
		return nil, err
	}
	return scanAppDomains(rows)
}

func (p *Postgres) AppDomainsIn(ctx context.Context, states []DomainState, limit int) ([]AppDomain, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := p.pool.Query(ctx, "SELECT "+appDomainCols+" FROM app_domains WHERE state = ANY($1) ORDER BY created_at, domain LIMIT $2",
		stateNames(states), limit)
	if err != nil {
		return nil, err
	}
	return scanAppDomains(rows)
}

func (p *Postgres) DueAppDomains(ctx context.Context, states []DomainState, before time.Time, limit int) ([]AppDomain, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := p.pool.Query(ctx, `SELECT `+appDomainCols+` FROM app_domains
		WHERE state = ANY($1) AND (checked_at IS NULL OR checked_at < $2)
		ORDER BY checked_at NULLS FIRST, created_at LIMIT $3`, stateNames(states), before, limit)
	if err != nil {
		return nil, err
	}
	return scanAppDomains(rows)
}

func (p *Postgres) ClaimAppDomain(ctx context.Context, id string, state DomainState, before, now time.Time) (AppDomain, bool, error) {
	if !isID(id) {
		return AppDomain{}, false, ErrNotFound
	}
	d, err := scanAppDomain(p.pool.QueryRow(ctx, `UPDATE app_domains SET checked_at = $4
		WHERE id = $1 AND state = $2 AND (checked_at IS NULL OR checked_at < $3) RETURNING `+appDomainCols,
		id, string(state), before, now))
	if errors.Is(err, ErrNotFound) {
		return AppDomain{}, false, nil
	}
	if err != nil {
		return AppDomain{}, false, err
	}
	return d, true, nil
}

func (p *Postgres) UpdateAppDomain(ctx context.Context, d AppDomain, from DomainState) (AppDomain, bool, error) {
	if !isID(d.ID) {
		return AppDomain{}, false, ErrNotFound
	}
	out, err := scanAppDomain(p.pool.QueryRow(ctx, `UPDATE app_domains SET state = $3, inframan_id = $4, error = $5,
		commit_sha = $6, committed_at = $7, live_at = $8, checked_at = $9, updated_at = clock_timestamp()
		WHERE id = $1 AND state = $2 RETURNING `+appDomainCols,
		d.ID, string(from), string(d.State), d.InframanID, domainError(d.Error), d.CommitSHA, d.CommittedAt, d.LiveAt, d.CheckedAt))
	if errors.Is(err, ErrNotFound) {
		return AppDomain{}, false, nil
	}
	if err != nil {
		return AppDomain{}, false, err
	}
	return out, true, nil
}

func (p *Postgres) SetAppDomainsCommit(ctx context.Context, projectID string, states []DomainState, sha string, at time.Time) error {
	if !isID(projectID) {
		return ErrNotFound
	}
	_, err := p.pool.Exec(ctx, `UPDATE app_domains SET commit_sha = $3, committed_at = $4, updated_at = clock_timestamp()
		WHERE project_id = $1 AND state = ANY($2)`, projectID, stateNames(states), sha, at)
	return err
}

func (p *Postgres) DeleteAppDomain(ctx context.Context, id string) error {
	if !isID(id) {
		return ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, "DELETE FROM app_domains WHERE id = $1", id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
