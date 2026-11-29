package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Android apps (android.go) on Postgres (not postgres_android.go: a file of
// that name is built for GOOS=android alone): one row a project in android_apps
// (migration 0025).

var _ AndroidApps = (*Postgres)(nil)

const androidCols = `project_id::text, package_id, app_name, launcher_name, version_code, version_name,
	keystore, keystore_password, upload_sha256, play_sha256, locked_at, assetlinks_sha, created_at, updated_at`

func scanAndroidApp(row pgx.Row) (AndroidApp, error) {
	var a AndroidApp
	err := row.Scan(&a.ProjectID, &a.PackageID, &a.AppName, &a.LauncherName, &a.VersionCode, &a.VersionName,
		&a.Keystore, &a.KeystorePassword, &a.UploadSHA256, &a.PlaySHA256, &a.LockedAt, &a.AssetLinksSHA,
		&a.CreatedAt, &a.UpdatedAt)
	return a, mapErr(err)
}

// androidErr reads a write's refusal: the package's unique index is
// ErrPackageTaken.
func androidErr(err error) error {
	err = mapErr(err)
	if errors.Is(err, ErrConflict) && strings.Contains(err.Error(), "package_id") {
		return ErrPackageTaken
	}
	return err
}

func (p *Postgres) AndroidApp(ctx context.Context, projectID string) (AndroidApp, error) {
	if !isID(projectID) {
		return AndroidApp{}, ErrNotFound
	}
	return scanAndroidApp(p.pool.QueryRow(ctx, "SELECT "+androidCols+" FROM android_apps WHERE project_id = $1", projectID))
}

func (p *Postgres) CreateAndroidApp(ctx context.Context, a AndroidApp) (AndroidApp, bool, error) {
	if !isID(a.ProjectID) {
		return AndroidApp{}, false, ErrNotFound
	}
	if a.VersionCode == 0 {
		a.VersionCode = 1
	}
	if a.VersionName == "" {
		a.VersionName = "1.0.0"
	}
	// ON CONFLICT names the project's key alone: a package another project
	// has is still refused, by its unique index.
	made, err := scanAndroidApp(p.pool.QueryRow(ctx, `
		INSERT INTO android_apps (project_id, package_id, app_name, launcher_name, version_code, version_name)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (project_id, app) DO NOTHING
		RETURNING `+androidCols, a.ProjectID, a.PackageID, a.AppName, a.LauncherName, a.VersionCode, a.VersionName))
	if err == nil {
		return made, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return AndroidApp{}, false, androidErr(err)
	}
	// The project has one already (made by another request meanwhile).
	had, err := p.AndroidApp(ctx, a.ProjectID)
	return had, false, err
}

func (p *Postgres) UpdateAndroidApp(ctx context.Context, projectID string, e AndroidEdit) (AndroidApp, error) {
	if !isID(projectID) {
		return AndroidApp{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return AndroidApp{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	a, err := scanAndroidApp(tx.QueryRow(ctx, "SELECT "+androidCols+" FROM android_apps WHERE project_id = $1 FOR UPDATE", projectID))
	if err != nil {
		return AndroidApp{}, err
	}
	before := a.AssetLinksKey()
	if e.PackageID != nil && *e.PackageID != a.PackageID {
		if a.Locked() {
			return AndroidApp{}, ErrPackageLocked
		}
		a.PackageID = *e.PackageID
	}
	if e.AppName != nil {
		a.AppName = *e.AppName
	}
	if e.LauncherName != nil {
		a.LauncherName = *e.LauncherName
	}
	if e.PlaySHA256 != nil {
		a.PlaySHA256 = *e.PlaySHA256
	}
	if a.AssetLinksKey() != before {
		// The file committed no longer says what RAK has.
		a.AssetLinksSHA = ""
	}
	a, err = scanAndroidApp(tx.QueryRow(ctx, `
		UPDATE android_apps SET package_id = $2, app_name = $3, launcher_name = $4, play_sha256 = $5,
			assetlinks_sha = $6, updated_at = clock_timestamp()
		WHERE project_id = $1
		RETURNING `+androidCols, projectID, a.PackageID, a.AppName, a.LauncherName, a.PlaySHA256, a.AssetLinksSHA))
	if err != nil {
		return AndroidApp{}, androidErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AndroidApp{}, androidErr(err)
	}
	return a, nil
}

func (p *Postgres) BumpAndroidVersion(ctx context.Context, projectID string, next func(code int, name string) (int, string, error)) (AndroidApp, error) {
	if !isID(projectID) {
		return AndroidApp{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return AndroidApp{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	a, err := scanAndroidApp(tx.QueryRow(ctx, "SELECT "+androidCols+" FROM android_apps WHERE project_id = $1 FOR UPDATE", projectID))
	if err != nil {
		return AndroidApp{}, err
	}
	code, name, err := next(a.VersionCode, a.VersionName)
	if err != nil {
		return AndroidApp{}, err
	}
	a, err = scanAndroidApp(tx.QueryRow(ctx, `
		UPDATE android_apps SET version_code = $2, version_name = $3, updated_at = clock_timestamp()
		WHERE project_id = $1
		RETURNING `+androidCols, projectID, code, name))
	if err != nil {
		return AndroidApp{}, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AndroidApp{}, err
	}
	return a, nil
}

func (p *Postgres) SetAndroidKeystore(ctx context.Context, projectID string, keystore, password []byte, sha256 string) (AndroidApp, bool, error) {
	if !isID(projectID) {
		return AndroidApp{}, false, ErrNotFound
	}
	if len(keystore) == 0 || len(password) == 0 || sha256 == "" {
		return AndroidApp{}, false, fmt.Errorf("store: an upload key needs its keystore, its password and its fingerprint")
	}
	a, err := scanAndroidApp(p.pool.QueryRow(ctx, `
		UPDATE android_apps SET keystore = $2, keystore_password = $3, upload_sha256 = $4,
			assetlinks_sha = '', updated_at = clock_timestamp()
		WHERE project_id = $1 AND keystore IS NULL
		RETURNING `+androidCols, projectID, keystore, password, sha256))
	if err == nil {
		return a, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return AndroidApp{}, false, err
	}
	// Another request kept a key first (or the project has no app).
	a, err = p.AndroidApp(ctx, projectID)
	return a, false, err
}

func (p *Postgres) LockAndroidPackage(ctx context.Context, projectID string, at time.Time) (AndroidApp, error) {
	if !isID(projectID) {
		return AndroidApp{}, ErrNotFound
	}
	return scanAndroidApp(p.pool.QueryRow(ctx, `
		UPDATE android_apps SET locked_at = COALESCE(locked_at, $2), updated_at = clock_timestamp()
		WHERE project_id = $1
		RETURNING `+androidCols, projectID, at))
}

func (p *Postgres) SetAndroidAssetLinks(ctx context.Context, projectID, sha, forKey string) (bool, error) {
	if !isID(projectID) {
		return false, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	a, err := scanAndroidApp(tx.QueryRow(ctx, "SELECT "+androidCols+" FROM android_apps WHERE project_id = $1 FOR UPDATE", projectID))
	if err != nil {
		return false, err
	}
	if a.AssetLinksKey() != forKey {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE android_apps SET assetlinks_sha = $2, updated_at = clock_timestamp() WHERE project_id = $1`,
		projectID, sha); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
