package store

import (
	"context"
	"errors"
)

// Online payments' connections (payments.go) on Postgres: app_payments
// (migration 0050), one row a project.

var _ AppPayments = (*Postgres)(nil)

func (p *Postgres) AppPayment(ctx context.Context, projectID string) (AppPayment, error) {
	if !isID(projectID) {
		return AppPayment{}, ErrNotFound
	}
	var a AppPayment
	err := p.pool.QueryRow(ctx, `SELECT project_id::text, provider, mode, connected_at, updated_at
		FROM app_payments WHERE project_id = $1`, projectID).
		Scan(&a.ProjectID, &a.Provider, &a.Mode, &a.ConnectedAt, &a.UpdatedAt)
	return a, mapErr(err)
}

func (p *Postgres) SetAppPayment(ctx context.Context, a AppPayment) (AppPayment, error) {
	if !isID(a.ProjectID) {
		return AppPayment{}, ErrNotFound
	}
	if a.Provider == "" {
		a.Provider = "razorpay"
	}
	if a.Mode != "test" && a.Mode != "live" {
		return AppPayment{}, errors.New("store: a payments connection's mode is test or live")
	}
	var out AppPayment
	err := p.pool.QueryRow(ctx, `INSERT INTO app_payments (project_id, provider, mode)
		VALUES ($1, $2, $3)
		ON CONFLICT (project_id) DO UPDATE SET provider = EXCLUDED.provider, mode = EXCLUDED.mode,
			connected_at = clock_timestamp(), updated_at = clock_timestamp()
		RETURNING project_id::text, provider, mode, connected_at, updated_at`, a.ProjectID, a.Provider, a.Mode).
		Scan(&out.ProjectID, &out.Provider, &out.Mode, &out.ConnectedAt, &out.UpdatedAt)
	return out, mapErr(err)
}

func (p *Postgres) DeleteAppPayment(ctx context.Context, projectID string) error {
	if !isID(projectID) {
		return nil
	}
	_, err := p.pool.Exec(ctx, `DELETE FROM app_payments WHERE project_id = $1`, projectID)
	return err
}
