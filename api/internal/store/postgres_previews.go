package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// The Pro previews (previews.go) on Postgres: one row a project in
// pro_previews (migration 0013).

// previewLock is the advisory lock every claim of a preview holds, so the
// cap's count and the claim are one: two customers asking at once never
// both take the last place.
const previewLock int64 = 0x72616b5f70726576 // "rak_prev"

// previewCols reads a preview as every read gives it: its designs' HTML left
// out, has_html saying whether each has any.
const previewCols = `id, project_id::text, COALESCE(spec_id::text, ''), palette, COALESCE(conversation_id, ''), status,
	wanted, (SELECT COALESCE(jsonb_agg((d - 'html') || jsonb_build_object('has_html', COALESCE(d->>'html', '') <> '')
		ORDER BY n), '[]'::jsonb) FROM jsonb_array_elements(designs) WITH ORDINALITY AS t(d, n)),
	attempts, cost_micros, error, created_at, updated_at, ended_at`

func scanPreview(row pgx.Row) (ProPreview, error) {
	var pv ProPreview
	var palette, designs []byte
	var status string
	err := row.Scan(&pv.ID, &pv.ProjectID, &pv.SpecID, &palette, &pv.ConversationID, &status, &pv.Wanted, &designs,
		&pv.Attempts, &pv.CostMicros, &pv.Error, &pv.CreatedAt, &pv.UpdatedAt, &pv.EndedAt)
	if err != nil {
		return ProPreview{}, mapErr(err)
	}
	pv.Status = PreviewStatus(status)
	if err := json.Unmarshal(palette, &pv.Palette); err != nil {
		return ProPreview{}, fmt.Errorf("store: a preview's palette: %w", err)
	}
	if err := json.Unmarshal(designs, &pv.Designs); err != nil {
		return ProPreview{}, fmt.Errorf("store: a preview's designs: %w", err)
	}
	if pv.Designs == nil {
		pv.Designs = []DesignCard{}
	}
	return pv, nil
}

// ClaimProPreview is a project's preview, made while fewer than limit
// projects have one, under previewLock.
func (p *Postgres) ClaimProPreview(ctx context.Context, want ProPreview, limit int) (ProPreview, PreviewClaim, error) {
	if !isID(want.ProjectID) {
		return ProPreview{}, "", ErrNotFound
	}
	if want.Wanted <= 0 {
		want.Wanted = PreviewDesigns
	}
	var specID *string
	if isID(want.SpecID) {
		specID = &want.SpecID
	}
	palette, err := json.Marshal(want.Palette)
	if err != nil {
		return ProPreview{}, "", err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ProPreview{}, "", err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", previewLock); err != nil {
		return ProPreview{}, "", err
	}
	had, err := scanPreview(tx.QueryRow(ctx, "SELECT "+previewCols+" FROM pro_previews WHERE project_id = $1", want.ProjectID))
	switch {
	case err == nil:
		return had, PreviewKept, nil
	case !errors.Is(err, ErrNotFound):
		return ProPreview{}, "", err
	}
	if limit <= 0 {
		return ProPreview{}, PreviewCapped, nil
	}
	var n int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM pro_previews").Scan(&n); err != nil {
		return ProPreview{}, "", err
	}
	if n >= limit {
		return ProPreview{}, PreviewCapped, nil
	}
	made, err := scanPreview(tx.QueryRow(ctx, `INSERT INTO pro_previews (project_id, spec_id, palette, wanted)
		VALUES ($1, $2, $3::jsonb, $4) RETURNING `+previewCols, want.ProjectID, specID, string(palette), want.Wanted))
	if err != nil {
		return ProPreview{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return ProPreview{}, "", mapErr(err)
	}
	return made, PreviewMade, nil
}

func (p *Postgres) SetProPreviewConversation(ctx context.Context, previewID int64, conversationID string) error {
	if conversationID == "" {
		return errors.New("store: a preview's conversation needs its ID")
	}
	var id int64
	err := p.pool.QueryRow(ctx, `UPDATE pro_previews SET conversation_id = $2, updated_at = clock_timestamp()
		WHERE id = $1 RETURNING id`, previewID, conversationID).Scan(&id)
	return mapErr(err)
}

func (p *Postgres) ProPreviewOfConversation(ctx context.Context, conversationID string) (ProPreview, Project, error) {
	if conversationID == "" {
		return ProPreview{}, Project{}, ErrNotFound
	}
	pv, err := scanPreview(p.pool.QueryRow(ctx, "SELECT "+previewCols+" FROM pro_previews WHERE conversation_id = $1", conversationID))
	if err != nil {
		return ProPreview{}, Project{}, err
	}
	pr, err := p.Project(ctx, pv.ProjectID)
	if err != nil {
		return ProPreview{}, Project{}, err
	}
	return pv, pr, nil
}

func (p *Postgres) AddProPreviewDesign(ctx context.Context, previewID int64, d DesignCard) (int, error) {
	d.Preview, d.HasHTML = PreviewPro, false
	raw, err := json.Marshal(d)
	if err != nil {
		return 0, err
	}
	var n int
	// The status is read before the design is added: the one that makes it
	// whole makes it ready, and a design that comes after its conversation
	// ended with none makes it ready too.
	err = p.pool.QueryRow(ctx, `UPDATE pro_previews SET designs = designs || jsonb_build_array($2::jsonb),
		status = CASE WHEN jsonb_array_length(designs) + 1 >= wanted OR status = 'failed' THEN 'ready' ELSE status END,
		updated_at = clock_timestamp()
		WHERE id = $1 AND jsonb_array_length(designs) < wanted
		RETURNING jsonb_array_length(designs)`, previewID, string(raw)).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		var id int64
		if err := p.pool.QueryRow(ctx, "SELECT id FROM pro_previews WHERE id = $1", previewID).Scan(&id); err != nil {
			return 0, mapErr(err)
		}
		return 0, fmt.Errorf("%w: the preview has every design it wants", ErrConflict)
	}
	return n, mapErr(err)
}

func (p *Postgres) EndProPreview(ctx context.Context, previewID int64, conversationID string, costMicros int64, why string) (ProPreview, error) {
	if costMicros < 0 {
		costMicros = 0
	}
	return scanPreview(p.pool.QueryRow(ctx, `UPDATE pro_previews SET cost_micros = cost_micros + $3,
		status = CASE WHEN COALESCE(conversation_id, '') = $2 AND status = 'making'
			THEN CASE WHEN jsonb_array_length(designs) > 0 THEN 'ready' ELSE 'failed' END ELSE status END,
		error = CASE WHEN COALESCE(conversation_id, '') = $2 AND status = 'making' AND jsonb_array_length(designs) = 0
			THEN $4 ELSE error END,
		ended_at = CASE WHEN COALESCE(conversation_id, '') = $2 THEN clock_timestamp() ELSE ended_at END,
		updated_at = clock_timestamp()
		WHERE id = $1 RETURNING `+previewCols, previewID, conversationID, costMicros, why))
}

// retryable is the condition of a preview RetryProPreview takes: short, with
// an attempt left, and nothing written to it for $2 seconds.
var retryable = fmt.Sprintf(`attempts < %d AND jsonb_array_length(designs) < wanted
	AND updated_at < clock_timestamp() - make_interval(secs => $2::float8)`, PreviewAttempts)

func (p *Postgres) RetryProPreview(ctx context.Context, previewID int64, stale time.Duration) (ProPreview, bool, error) {
	pv, err := scanPreview(p.pool.QueryRow(ctx, `UPDATE pro_previews SET status = 'making', conversation_id = NULL,
		attempts = attempts + 1, error = '', ended_at = NULL, updated_at = clock_timestamp()
		WHERE id = $1 AND `+retryable+` RETURNING `+previewCols, previewID, stale.Seconds()))
	if errors.Is(err, ErrNotFound) {
		return ProPreview{}, false, nil
	}
	if err != nil {
		return ProPreview{}, false, err
	}
	return pv, true, nil
}

func (p *Postgres) ProPreviewsToRetry(ctx context.Context, stale time.Duration, limit int) ([]ProPreview, error) {
	if limit <= 0 {
		return nil, nil
	}
	// $1 is the limit, $2 the stale seconds retryable reads.
	rows, err := p.pool.Query(ctx, "SELECT "+previewCols+" FROM pro_previews WHERE "+retryable+
		" ORDER BY created_at LIMIT $1", limit, stale.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProPreview
	for rows.Next() {
		pv, err := scanPreview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, pv)
	}
	return out, rows.Err()
}

func (p *Postgres) ProPreviewOf(ctx context.Context, projectID string) (ProPreview, error) {
	if !isID(projectID) {
		return ProPreview{}, ErrNotFound
	}
	return scanPreview(p.pool.QueryRow(ctx, "SELECT "+previewCols+" FROM pro_previews WHERE project_id = $1", projectID))
}

// ProPreviewCount is how many projects have a preview.
func (p *Postgres) ProPreviewCount(ctx context.Context) (int, error) {
	var n int
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM pro_previews`).Scan(&n); err != nil {
		return 0, mapErr(err)
	}
	return n, nil
}

func (p *Postgres) ProPreviewDesignHTML(ctx context.Context, projectID string, index int) (string, error) {
	if !isID(projectID) || index < 0 {
		return "", ErrNotFound
	}
	var page *string
	err := p.pool.QueryRow(ctx, `SELECT designs -> $2::int ->> 'html' FROM pro_previews WHERE project_id = $1`,
		projectID, index).Scan(&page)
	if err != nil {
		return "", mapErr(err)
	}
	if page == nil || *page == "" {
		return "", ErrNotFound
	}
	return *page, nil
}
