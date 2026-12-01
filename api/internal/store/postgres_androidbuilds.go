package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Android builds (android.go) on Postgres: android_builds (migrations 0027
// and 0028), each of one of a project's apps ("" its main app).

var _ AndroidBuilds = (*Postgres)(nil)

const androidBuildCols = `id::text, project_id::text, app, kind, status, version_code, version_name, filename,
	content_type, size, file IS NOT NULL, error, heartbeat_at, created_at, finished_at, expires_at`

func scanAndroidBuild(row pgx.Row) (AndroidBuild, error) {
	var b AndroidBuild
	var status string
	err := row.Scan(&b.ID, &b.ProjectID, &b.App, &b.Kind, &status, &b.VersionCode, &b.VersionName, &b.Filename,
		&b.ContentType, &b.Size, &b.HasFile, &b.Error, &b.HeartbeatAt, &b.CreatedAt, &b.FinishedAt, &b.ExpiresAt)
	b.Status = AndroidBuildStatus(status)
	return b, mapErr(err)
}

// failStale fails the builds of projectID ("" for every project's) that
// stopped beating before staleBefore.
func failStale(ctx context.Context, q execQuerier, projectID string, staleBefore time.Time) error {
	_, err := q.Exec(ctx, `UPDATE android_builds SET status = 'failed', error = $3, finished_at = clock_timestamp()
		WHERE status = 'building' AND heartbeat_at < $2 AND ($1 = '' OR project_id::text = $1)`,
		projectID, staleBefore, StaleAndroidBuild)
	return err
}

func (p *Postgres) StartAndroidBuild(ctx context.Context, b AndroidBuild, staleBefore time.Time) (AndroidBuild, bool, error) {
	if !isID(b.ProjectID) {
		return AndroidBuild{}, false, ErrNotFound
	}
	if !isAndroidApp(b.App) {
		return AndroidBuild{}, false, fmt.Errorf("store: %q is no app's name", b.App)
	}
	if b.Kind != "apk" && b.Kind != "aab" {
		return AndroidBuild{}, false, fmt.Errorf("store: %q is no Android build's kind", b.Kind)
	}
	if b.VersionCode < 1 || b.VersionName == "" {
		return AndroidBuild{}, false, errors.New("store: an Android build needs the app's version")
	}
	if err := failStale(ctx, p.pool, b.ProjectID, staleBefore); err != nil {
		return AndroidBuild{}, false, err
	}
	made, err := scanAndroidBuild(p.pool.QueryRow(ctx, `
		INSERT INTO android_builds (id, project_id, app, kind, status, version_code, version_name)
		VALUES ($1, $2, $3, $4, 'building', $5, $6)
		ON CONFLICT (project_id) WHERE status = 'building' DO NOTHING
		RETURNING `+androidBuildCols, newID(), b.ProjectID, b.App, b.Kind, b.VersionCode, b.VersionName))
	if err == nil {
		return made, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return AndroidBuild{}, false, err
	}
	// The project builds one already, of this app or another.
	had, err := scanAndroidBuild(p.pool.QueryRow(ctx, "SELECT "+androidBuildCols+
		" FROM android_builds WHERE project_id = $1 AND status = 'building'", b.ProjectID))
	if errors.Is(err, ErrNotFound) {
		// It ended in between: ask again.
		return p.StartAndroidBuild(ctx, b, staleBefore)
	}
	return had, false, err
}

func (p *Postgres) BeatAndroidBuild(ctx context.Context, id string) error {
	if !isID(id) {
		return ErrNotFound
	}
	_, err := p.pool.Exec(ctx, `UPDATE android_builds SET heartbeat_at = clock_timestamp()
		WHERE id = $1 AND status = 'building'`, id)
	return err
}

func (p *Postgres) FinishAndroidBuild(ctx context.Context, id string, file AndroidFile, expires time.Time) (AndroidBuild, error) {
	if !isID(id) {
		return AndroidBuild{}, ErrNotFound
	}
	if len(file.Data) == 0 || file.Name == "" || strings.ContainsAny(file.Name, "/\\\"") {
		return AndroidBuild{}, errors.New("store: an Android build's file needs its bytes and a plain name")
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return AndroidBuild{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	b, err := scanAndroidBuild(tx.QueryRow(ctx, `
		UPDATE android_builds SET status = 'ready', file = $2, filename = $3, content_type = $4, size = $5,
			error = '', finished_at = clock_timestamp(), expires_at = $6, heartbeat_at = clock_timestamp()
		WHERE id = $1 AND status = 'building'
		RETURNING `+androidBuildCols, id, file.Data, file.Name, file.ContentType, int64(len(file.Data)), expires))
	if err != nil {
		// Not building: it was failed meanwhile (it stopped beating), and
		// keeps that.
		return AndroidBuild{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE android_builds SET file = NULL
		WHERE project_id = $1 AND app = $2 AND kind = $3 AND id <> $4 AND file IS NOT NULL`, b.ProjectID, b.App, b.Kind, b.ID); err != nil {
		return AndroidBuild{}, err
	}
	return b, tx.Commit(ctx)
}

func (p *Postgres) FailAndroidBuild(ctx context.Context, id, why string) (AndroidBuild, error) {
	if !isID(id) {
		return AndroidBuild{}, ErrNotFound
	}
	if why == "" {
		return AndroidBuild{}, errors.New("store: a failed Android build needs why")
	}
	return scanAndroidBuild(p.pool.QueryRow(ctx, `
		UPDATE android_builds SET status = 'failed', error = $2, file = NULL, finished_at = clock_timestamp()
		WHERE id = $1 AND status = 'building'
		RETURNING `+androidBuildCols, id, why))
}

func (p *Postgres) LatestAndroidBuilds(ctx context.Context, projectID, app string, staleBefore, now time.Time) ([]AndroidBuild, error) {
	if !androidKey(projectID, app) {
		return nil, ErrNotFound
	}
	if err := failStale(ctx, p.pool, projectID, staleBefore); err != nil {
		return nil, err
	}
	if _, err := p.pool.Exec(ctx, `UPDATE android_builds SET file = NULL
		WHERE file IS NOT NULL AND expires_at <= $1`, now); err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `SELECT DISTINCT ON (kind) `+androidBuildCols+`
		FROM android_builds WHERE project_id = $1 AND app = $2 ORDER BY kind, created_at DESC, id`, projectID, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AndroidBuild
	for rows.Next() {
		b, err := scanAndroidBuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (p *Postgres) AndroidBuildUnderWay(ctx context.Context, projectID string, staleBefore time.Time) (AndroidBuild, error) {
	if !isID(projectID) {
		return AndroidBuild{}, ErrNotFound
	}
	if err := failStale(ctx, p.pool, projectID, staleBefore); err != nil {
		return AndroidBuild{}, err
	}
	return scanAndroidBuild(p.pool.QueryRow(ctx, "SELECT "+androidBuildCols+
		" FROM android_builds WHERE project_id = $1 AND status = 'building'", projectID))
}

func (p *Postgres) AndroidBuildFile(ctx context.Context, projectID, app, id string, now time.Time) (AndroidBuild, []byte, error) {
	if !androidKey(projectID, app) || !isID(id) {
		return AndroidBuild{}, nil, ErrNotFound
	}
	var data []byte
	var b AndroidBuild
	var status string
	err := p.pool.QueryRow(ctx, `SELECT `+androidBuildCols+`, file FROM android_builds
		WHERE id = $1 AND project_id = $2 AND app = $3 AND status = 'ready' AND file IS NOT NULL AND expires_at > $4`,
		id, projectID, app, now).Scan(&b.ID, &b.ProjectID, &b.App, &b.Kind, &status, &b.VersionCode, &b.VersionName,
		&b.Filename, &b.ContentType, &b.Size, &b.HasFile, &b.Error, &b.HeartbeatAt, &b.CreatedAt,
		&b.FinishedAt, &b.ExpiresAt, &data)
	b.Status = AndroidBuildStatus(status)
	if err != nil {
		return AndroidBuild{}, nil, mapErr(err)
	}
	return b, data, nil
}
