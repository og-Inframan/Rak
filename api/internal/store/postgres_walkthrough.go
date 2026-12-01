package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"
)

// Walkthroughs (walkthrough.go) on Postgres: a version a row of
// walkthroughs, and each screen's picture once per project and blob in
// walkthrough_images (migration 0046).

var _ Walkthroughs = (*Postgres)(nil)

// blobRe is git's id of a blob.
var blobRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// WalkthroughImageIDs is the pictures the project keeps of blobs, by blob.
func (p *Postgres) WalkthroughImageIDs(ctx context.Context, projectID string, blobs []string) (map[string]int64, error) {
	out := map[string]int64{}
	if !isID(projectID) {
		return out, ErrNotFound
	}
	if len(blobs) == 0 {
		return out, nil
	}
	rows, err := p.pool.Query(ctx, `SELECT blob_sha, id FROM walkthrough_images WHERE project_id = $1 AND blob_sha = ANY($2)`,
		projectID, blobs)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var blob string
		var id int64
		if err := rows.Scan(&blob, &id); err != nil {
			return nil, err
		}
		out[blob] = id
	}
	return out, rows.Err()
}

// SaveWalkthrough keeps the pictures not kept yet and the walkthrough as the
// project's newest version where it differs from the newest, in one
// transaction under the project's row, so two at once keep one version.
func (p *Postgres) SaveWalkthrough(ctx context.Context, in WalkthroughSave) (Walkthrough, bool, error) {
	if !isID(in.ProjectID) || (in.BuildID != "" && !isID(in.BuildID)) {
		return Walkthrough{}, false, ErrNotFound
	}
	if in.CommitSHA == "" {
		return Walkthrough{}, false, errors.New("store: a walkthrough is read at a commit")
	}
	for id, s := range in.Shots {
		if !blobRe.MatchString(s.BlobSHA) {
			return Walkthrough{}, false, fmt.Errorf("store: screen %s's picture names no blob", id)
		}
		if img := s.Image; img != nil && (len(img.Data) == 0 || len(img.Thumb) == 0 || img.Width <= 0 || img.Height <= 0) {
			return Walkthrough{}, false, fmt.Errorf("store: screen %s's picture needs its bytes, its thumbnail and its size", id)
		}
	}
	var out Walkthrough
	changed := false
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, "SELECT 1 FROM projects WHERE id = $1 FOR UPDATE", in.ProjectID).Scan(&one); err != nil {
			return mapErr(err)
		}
		blobs := make([]string, 0, len(in.Shots))
		for _, s := range in.Shots {
			blobs = append(blobs, s.BlobSHA)
			if img := s.Image; img != nil {
				if _, err := tx.Exec(ctx, `INSERT INTO walkthrough_images (project_id, blob_sha, content_type, width, height,
					data, thumb, thumb_type) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (project_id, blob_sha) DO NOTHING`,
					in.ProjectID, s.BlobSHA, img.ContentType, img.Width, img.Height, img.Data, img.Thumb, img.ThumbType); err != nil {
					return mapErr(err)
				}
			}
		}
		ids := map[string]int64{}
		rows, err := tx.Query(ctx, `SELECT blob_sha, id FROM walkthrough_images WHERE project_id = $1 AND blob_sha = ANY($2)`,
			in.ProjectID, blobs)
		if err != nil {
			return mapErr(err)
		}
		for rows.Next() {
			var blob string
			var id int64
			if err := rows.Scan(&blob, &id); err != nil {
				rows.Close()
				return err
			}
			ids[blob] = id
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		manifest := in.Manifest.WithImages(in.Shots, ids)
		latest, err := scanWalkthrough(tx.QueryRow(ctx, "SELECT "+walkthroughCols+
			" FROM walkthroughs WHERE project_id = $1 ORDER BY version DESC LIMIT 1", in.ProjectID))
		switch {
		case err == nil && SameWalkthrough(latest.Manifest, manifest):
			out = latest
			return nil
		case err != nil && !errors.Is(err, ErrNotFound):
			return err
		}
		raw, err := json.Marshal(manifest)
		if err != nil {
			return err
		}
		out, err = scanWalkthrough(tx.QueryRow(ctx, `INSERT INTO walkthroughs (project_id, version, commit_sha, build_id, manifest)
			VALUES ($1, $2, $3, $4, $5) RETURNING `+walkthroughCols,
			in.ProjectID, latest.Version+1, in.CommitSHA, nullID(in.BuildID), raw))
		if err != nil {
			return err
		}
		changed = true
		// The versions past the newest MaxWalkthroughVersions go, and the
		// pictures none of the rest has.
		if _, err := tx.Exec(ctx, `DELETE FROM walkthroughs WHERE project_id = $1 AND version <= $2`,
			in.ProjectID, out.Version-MaxWalkthroughVersions); err != nil {
			return mapErr(err)
		}
		_, err = tx.Exec(ctx, `DELETE FROM walkthrough_images i WHERE i.project_id = $1 AND NOT EXISTS (
			SELECT 1 FROM walkthroughs w, jsonb_array_elements(w.manifest->'screens') s
			WHERE w.project_id = $1 AND (s->>'image_id') = i.id::text)`, in.ProjectID)
		return mapErr(err)
	})
	return out, changed, err
}

// LatestWalkthrough is the project's newest version.
func (p *Postgres) LatestWalkthrough(ctx context.Context, projectID string) (Walkthrough, error) {
	if !isID(projectID) {
		return Walkthrough{}, ErrNotFound
	}
	return scanWalkthrough(p.pool.QueryRow(ctx, "SELECT "+walkthroughCols+
		" FROM walkthroughs WHERE project_id = $1 ORDER BY version DESC LIMIT 1", projectID))
}

// WalkthroughImage is one of the project's pictures, with its data.
func (p *Postgres) WalkthroughImage(ctx context.Context, projectID string, id int64) (WalkthroughImage, error) {
	if !isID(projectID) || id <= 0 {
		return WalkthroughImage{}, ErrNotFound
	}
	var img WalkthroughImage
	err := p.pool.QueryRow(ctx, `SELECT id, project_id::text, blob_sha, content_type, width, height, data, thumb, thumb_type
		FROM walkthrough_images WHERE project_id = $1 AND id = $2`, projectID, id).Scan(&img.ID, &img.ProjectID, &img.BlobSHA,
		&img.ContentType, &img.Width, &img.Height, &img.Data, &img.Thumb, &img.ThumbType)
	return img, mapErr(err)
}

const walkthroughCols = `id::text, project_id::text, version, commit_sha, COALESCE(build_id::text, ''), manifest, created_at`

func scanWalkthrough(row pgx.Row) (Walkthrough, error) {
	var w Walkthrough
	var raw []byte
	if err := row.Scan(&w.ID, &w.ProjectID, &w.Version, &w.CommitSHA, &w.BuildID, &raw, &w.CreatedAt); err != nil {
		return Walkthrough{}, mapErr(err)
	}
	if err := json.Unmarshal(raw, &w.Manifest); err != nil {
		return Walkthrough{}, fmt.Errorf("store: walkthrough %s's manifest does not read: %w", w.ID, err)
	}
	return w, nil
}
