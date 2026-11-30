package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- Data imports (data_imports.go) ----

var _ DataImports = (*Postgres)(nil)

const dataImportCols = `id::text, project_id::text, COALESCE(user_id::text, ''), by_admin, admin_email, status,
	files, plan, result, error, undo_from, undo_error, lease_until, created_at, updated_at, started_at, finished_at, undone_at`

func scanDataImport(row pgx.Row) (DataImport, error) {
	var d DataImport
	var status, undoFrom string
	var files, plan, result []byte
	err := row.Scan(&d.ID, &d.ProjectID, &d.UserID, &d.ByAdmin, &d.AdminEmail, &status, &files, &plan, &result,
		&d.Error, &undoFrom, &d.UndoError, &d.LeaseUntil, &d.CreatedAt, &d.UpdatedAt, &d.StartedAt, &d.FinishedAt, &d.UndoneAt)
	d.Status, d.UndoFrom = ImportStatus(status), ImportStatus(undoFrom)
	d.Files, d.Plan, d.Result = json.RawMessage(files), json.RawMessage(plan), json.RawMessage(result)
	return d, mapErr(err)
}

// jsonOr is raw where it holds JSON, else empty.
func jsonOr(raw json.RawMessage, empty string) string {
	if len(raw) == 0 || !json.Valid(raw) {
		return empty
	}
	return string(raw)
}

// CreateDataImport is DataImports'.
func (p *Postgres) CreateDataImport(ctx context.Context, d DataImport, files []DataImportFile) (DataImport, error) {
	if !isID(d.ProjectID) {
		return DataImport{}, ErrNotFound
	}
	var userID any
	if isID(d.UserID) {
		userID = d.UserID
	}
	var out DataImport
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		// The project's row, for the transaction: two uploads at once take turns.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM projects WHERE id = $1 FOR UPDATE`, d.ProjectID); err != nil {
			return err
		}
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM data_imports WHERE project_id = $1
			AND status IN ('queued', 'running', 'undoing'))`, d.ProjectID).Scan(&active); err != nil {
			return err
		}
		if active {
			return fmt.Errorf("%w: an import of the project is under way", ErrConflict)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM data_imports WHERE project_id = $1 AND status = 'draft'`, d.ProjectID); err != nil {
			return err
		}
		var err error
		out, err = scanDataImport(tx.QueryRow(ctx, `INSERT INTO data_imports (project_id, user_id, by_admin, admin_email, files, plan)
			VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb) RETURNING `+dataImportCols,
			d.ProjectID, userID, d.ByAdmin, d.AdminEmail, jsonOr(d.Files, "[]"), jsonOr(d.Plan, "{}")))
		if err != nil {
			return err
		}
		for i, f := range files {
			if _, err := tx.Exec(ctx, `INSERT INTO data_import_files (import_id, position, name, data) VALUES ($1, $2, $3, $4)`,
				out.ID, i, f.Name, f.Data); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return DataImport{}, mapErr(err)
	}
	return out, nil
}

// DataImport is DataImports'.
func (p *Postgres) DataImport(ctx context.Context, id string) (DataImport, error) {
	if !isID(id) {
		return DataImport{}, ErrNotFound
	}
	return scanDataImport(p.pool.QueryRow(ctx, "SELECT "+dataImportCols+" FROM data_imports WHERE id = $1", id))
}

// LatestDataImport is DataImports'.
func (p *Postgres) LatestDataImport(ctx context.Context, projectID string) (DataImport, error) {
	if !isID(projectID) {
		return DataImport{}, ErrNotFound
	}
	return scanDataImport(p.pool.QueryRow(ctx, "SELECT "+dataImportCols+
		" FROM data_imports WHERE project_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1", projectID))
}

// DataImportFiles is DataImports'.
func (p *Postgres) DataImportFiles(ctx context.Context, id string) ([]DataImportFile, error) {
	if !isID(id) {
		return nil, ErrNotFound
	}
	rows, err := p.pool.Query(ctx, `SELECT name, data FROM data_import_files WHERE import_id = $1 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DataImportFile
	for rows.Next() {
		var f DataImportFile
		if err := rows.Scan(&f.Name, &f.Data); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SaveDataImportPlan is DataImports'.
func (p *Postgres) SaveDataImportPlan(ctx context.Context, id string, plan json.RawMessage) (DataImport, error) {
	if !isID(id) {
		return DataImport{}, ErrNotFound
	}
	d, err := scanDataImport(p.pool.QueryRow(ctx, `UPDATE data_imports SET plan = $2::jsonb, updated_at = now()
		WHERE id = $1 AND status = 'draft' RETURNING `+dataImportCols, id, jsonOr(plan, "{}")))
	if errors.Is(err, ErrNotFound) {
		return p.notDraft(ctx, id)
	}
	return d, err
}

// notDraft is ErrNotFound for an import that is not there, ErrConflict for
// one past its draft.
func (p *Postgres) notDraft(ctx context.Context, id string) (DataImport, error) {
	if _, err := p.DataImport(ctx, id); err != nil {
		return DataImport{}, err
	}
	return DataImport{}, fmt.Errorf("%w: the import is no longer a draft", ErrConflict)
}

// StartDataImport is DataImports'.
func (p *Postgres) StartDataImport(ctx context.Context, id string, plan json.RawMessage) (DataImport, error) {
	if !isID(id) {
		return DataImport{}, ErrNotFound
	}
	d, err := scanDataImport(p.pool.QueryRow(ctx, `UPDATE data_imports SET plan = $2::jsonb, status = 'queued',
		lease_until = NULL, updated_at = now(), started_at = now()
		WHERE id = $1 AND status = 'draft' RETURNING `+dataImportCols, id, jsonOr(plan, "{}")))
	if errors.Is(err, ErrNotFound) {
		return p.notDraft(ctx, id)
	}
	return d, err
}

// ClaimDataImport is DataImports'.
func (p *Postgres) ClaimDataImport(ctx context.Context, now, lease time.Time) (DataImport, bool, error) {
	d, err := scanDataImport(p.pool.QueryRow(ctx, `UPDATE data_imports SET
			status = CASE WHEN status = 'queued' THEN 'running' ELSE status END,
			lease_until = $2, updated_at = now()
		WHERE id = (SELECT id FROM data_imports
			WHERE status = 'queued' OR (status IN ('running', 'undoing') AND (lease_until IS NULL OR lease_until < $1))
			ORDER BY updated_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+dataImportCols, now, lease))
	if errors.Is(err, ErrNotFound) {
		return DataImport{}, false, nil
	}
	if err != nil {
		return DataImport{}, false, err
	}
	return d, true, nil
}

// ProgressDataImport is DataImports'.
func (p *Postgres) ProgressDataImport(ctx context.Context, id string, result json.RawMessage, lease time.Time) error {
	if !isID(id) {
		return ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, `UPDATE data_imports SET result = $2::jsonb, lease_until = $3, updated_at = now()
		WHERE id = $1 AND status IN ('running', 'undoing')`, id, jsonOr(result, "{}"), lease)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: the import is no longer under way", ErrConflict)
	}
	return nil
}

// FinishDataImport is DataImports'.
func (p *Postgres) FinishDataImport(ctx context.Context, id string, status ImportStatus, result json.RawMessage, errText string) (DataImport, error) {
	if !isID(id) {
		return DataImport{}, ErrNotFound
	}
	if status != ImportDone && status != ImportFailed {
		return DataImport{}, fmt.Errorf("store: an import ends done or failed, not %s", status)
	}
	var out DataImport
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var err error
		out, err = scanDataImport(tx.QueryRow(ctx, `UPDATE data_imports SET status = $2, result = $3::jsonb, error = $4,
			lease_until = NULL, updated_at = now(), finished_at = now()
			WHERE id = $1 AND status = 'running' RETURNING `+dataImportCols, id, string(status), jsonOr(result, "{}"), errText))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM data_import_files WHERE import_id = $1`, id)
		return err
	})
	if errors.Is(mapErr(err), ErrNotFound) {
		if _, gerr := p.DataImport(ctx, id); gerr != nil {
			return DataImport{}, gerr
		}
		return DataImport{}, fmt.Errorf("%w: the import is not running", ErrConflict)
	}
	return out, mapErr(err)
}

// UndoDataImport is DataImports'.
func (p *Postgres) UndoDataImport(ctx context.Context, id string) (DataImport, error) {
	if !isID(id) {
		return DataImport{}, ErrNotFound
	}
	d, err := scanDataImport(p.pool.QueryRow(ctx, `UPDATE data_imports SET status = 'undoing', undo_from = status,
		undo_error = '', lease_until = NULL, updated_at = now()
		WHERE id = $1 AND status IN ('done', 'failed') RETURNING `+dataImportCols, id))
	if errors.Is(err, ErrNotFound) {
		if _, gerr := p.DataImport(ctx, id); gerr != nil {
			return DataImport{}, gerr
		}
		return DataImport{}, fmt.Errorf("%w: only an import that is over can be undone", ErrConflict)
	}
	if err != nil {
		return DataImport{}, mapErr(err)
	}
	return d, nil
}

// FinishUndo is DataImports'.
func (p *Postgres) FinishUndo(ctx context.Context, id string, undone bool, errText string) (DataImport, error) {
	if !isID(id) {
		return DataImport{}, ErrNotFound
	}
	if undone {
		errText = ""
	}
	// Refused, it goes back to where it was asked from (done where that was
	// not kept: an undo asked before undo_from was).
	d, err := scanDataImport(p.pool.QueryRow(ctx, `UPDATE data_imports SET
			status = CASE WHEN $2 THEN 'undone' WHEN undo_from IN ('done', 'failed') THEN undo_from ELSE 'done' END,
			undo_error = $3, lease_until = NULL, updated_at = now(),
			undone_at = CASE WHEN $2 THEN now() ELSE undone_at END
		WHERE id = $1 AND status = 'undoing' RETURNING `+dataImportCols, id, undone, errText))
	if errors.Is(err, ErrNotFound) {
		if _, gerr := p.DataImport(ctx, id); gerr != nil {
			return DataImport{}, gerr
		}
		return DataImport{}, fmt.Errorf("%w: the import is not being undone", ErrConflict)
	}
	return d, err
}
