package pg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/engine/store"
)

// The rows an import of RAK's wrote (store.Importing), in
// engine.imported_rows: a row's id, the id it had where it came from, and
// for a row the import changed rather than made, its fields as they were
// (jsonb; a time as RFC 3339, a number as JSON's, which core reads back
// by each column's kind).

// LogImported is store.Importing's.
func (t *tx) LogImported(ctx context.Context, r store.ImportedRow) error {
	var before any
	if r.Before != nil {
		b, err := json.Marshal(r.Before)
		if err != nil {
			return fmt.Errorf("pg: an imported row's values as they were: %w", err)
		}
		before = string(b)
	}
	_, err := t.pt.Exec(ctx, `INSERT INTO "engine"."imported_rows" ("import", "collection", "row_id", "source", "made", "before")
VALUES ($1::text, $2::text, $3::text, $4::text, $5::boolean, $6::jsonb)
ON CONFLICT ("import", "collection", "row_id", "source") DO NOTHING`, r.Import, r.Collection, r.ID, r.Source, r.Made, before)
	if err != nil {
		return t.fail(fmt.Errorf("pg: %w", err))
	}
	return nil
}

// ImportedRows is store.Importing's.
func (t *tx) ImportedRows(ctx context.Context, importID string) ([]store.ImportedRow, error) {
	rows, err := t.pt.Query(ctx, `SELECT "collection", "row_id", "source", "made", "before" FROM "engine"."imported_rows"
WHERE "import" = $1::text ORDER BY "seq"`, importID)
	if err != nil {
		return nil, t.fail(fmt.Errorf("pg: %w", err))
	}
	defer rows.Close()
	var out []store.ImportedRow
	for rows.Next() {
		r := store.ImportedRow{Import: importID}
		var before []byte
		if err := rows.Scan(&r.Collection, &r.ID, &r.Source, &r.Made, &before); err != nil {
			return nil, t.fail(fmt.Errorf("pg: %w", err))
		}
		if before != nil {
			d := json.NewDecoder(bytes.NewReader(before))
			d.UseNumber()
			if err := d.Decode(&r.Before); err != nil {
				return nil, fmt.Errorf("pg: an imported row's values as they were: %w", err)
			}
			if r.Before == nil {
				r.Before = store.Row{}
			}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, t.fail(fmt.Errorf("pg: %w", err))
	}
	return out, nil
}

// SourceRow is store.Importing's: the row written last for source.
func (t *tx) SourceRow(ctx context.Context, importID, coll, source string) (string, error) {
	if source == "" {
		return "", nil
	}
	var id string
	err := t.pt.QueryRow(ctx, `SELECT "row_id" FROM "engine"."imported_rows"
WHERE "import" = $1::text AND "collection" = $2::text AND "source" = $3::text ORDER BY "seq" DESC LIMIT 1`,
		importID, coll, source).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", t.fail(fmt.Errorf("pg: %w", err))
	}
	return id, nil
}

// ForgetImport is store.Importing's.
func (t *tx) ForgetImport(ctx context.Context, importID string) error {
	if _, err := t.pt.Exec(ctx, `DELETE FROM "engine"."imported_rows" WHERE "import" = $1::text`, importID); err != nil {
		return t.fail(fmt.Errorf("pg: %w", err))
	}
	return nil
}

// AdvanceSequence is store.Importing's.
func (t *tx) AdvanceSequence(ctx context.Context, name string, value int64) error {
	_, err := t.pt.Exec(ctx, `INSERT INTO "engine"."sequences" ("name", "value") VALUES ($1::text, $2::bigint)
ON CONFLICT ("name") DO UPDATE SET "value" = GREATEST("engine"."sequences"."value", EXCLUDED."value")`, name, value)
	if err != nil {
		return t.fail(fmt.Errorf("pg: %w", err))
	}
	return nil
}

var _ store.Importing = (*tx)(nil)
