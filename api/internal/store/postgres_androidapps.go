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
// that name is built for GOOS=android alone): one row of each of a project's
// apps in android_apps (migrations 0026 and 0028), keyed by the project and
// the app's name, "" for its main app.

var _ AndroidApps = (*Postgres)(nil)

const androidCols = `project_id::text, app, package_id, app_name, launcher_name, version_code, version_name,
	keystore, keystore_password, upload_sha256, play_sha256, locked_at, assetlinks_sha, created_at, updated_at, icon`

func scanAndroidApp(row pgx.Row) (AndroidApp, error) {
	var a AndroidApp
	err := row.Scan(&a.ProjectID, &a.App, &a.PackageID, &a.AppName, &a.LauncherName, &a.VersionCode, &a.VersionName,
		&a.Keystore, &a.KeystorePassword, &a.UploadSHA256, &a.PlaySHA256, &a.LockedAt, &a.AssetLinksSHA,
		&a.CreatedAt, &a.UpdatedAt, &a.Icon)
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

// isAndroidApp says app names one of a project's apps as android_apps keeps
// it: "" for the main app, else an app's name (AppNameProblem).
func isAndroidApp(app string) bool {
	return app == "" || AppNameProblem(app) == ""
}

// androidKey says projectID and app are a key of android_apps.
func androidKey(projectID, app string) bool {
	return isID(projectID) && isAndroidApp(app)
}

func (p *Postgres) AndroidApp(ctx context.Context, projectID, app string) (AndroidApp, error) {
	if !androidKey(projectID, app) {
		return AndroidApp{}, ErrNotFound
	}
	return scanAndroidApp(p.pool.QueryRow(ctx, "SELECT "+androidCols+" FROM android_apps WHERE project_id = $1 AND app = $2",
		projectID, app))
}

func (p *Postgres) AndroidAppsOf(ctx context.Context, projectID string) ([]AndroidApp, error) {
	if !isID(projectID) {
		return nil, ErrNotFound
	}
	rows, err := p.pool.Query(ctx, "SELECT "+androidCols+" FROM android_apps WHERE project_id = $1 ORDER BY app COLLATE \"C\"", projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AndroidApp
	for rows.Next() {
		a, err := scanAndroidApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (p *Postgres) CreateAndroidApp(ctx context.Context, a AndroidApp) (AndroidApp, bool, error) {
	if !isID(a.ProjectID) {
		return AndroidApp{}, false, ErrNotFound
	}
	if !isAndroidApp(a.App) {
		return AndroidApp{}, false, fmt.Errorf("store: %q is no app's name", a.App)
	}
	if a.VersionCode == 0 {
		a.VersionCode = 1
	}
	if a.VersionName == "" {
		a.VersionName = "1.0.0"
	}
	// ON CONFLICT names the app's key alone: a package another Android app
	// has is still refused, by its unique index.
	made, err := scanAndroidApp(p.pool.QueryRow(ctx, `
		INSERT INTO android_apps (project_id, app, package_id, app_name, launcher_name, version_code, version_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (project_id, app) DO NOTHING
		RETURNING `+androidCols, a.ProjectID, a.App, a.PackageID, a.AppName, a.LauncherName, a.VersionCode, a.VersionName))
	if err == nil {
		return made, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return AndroidApp{}, false, androidErr(err)
	}
	// The app has one already (made by another request meanwhile).
	had, err := p.AndroidApp(ctx, a.ProjectID, a.App)
	return had, false, err
}

// lockAndroidApp reads the app's Android app in tx, held until tx ends.
func lockAndroidApp(ctx context.Context, tx pgx.Tx, projectID, app string) (AndroidApp, error) {
	return scanAndroidApp(tx.QueryRow(ctx, "SELECT "+androidCols+" FROM android_apps WHERE project_id = $1 AND app = $2 FOR UPDATE",
		projectID, app))
}

func (p *Postgres) UpdateAndroidApp(ctx context.Context, projectID, app string, e AndroidEdit) (AndroidApp, error) {
	if !androidKey(projectID, app) {
		return AndroidApp{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return AndroidApp{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	a, err := lockAndroidApp(ctx, tx, projectID, app)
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
		UPDATE android_apps SET package_id = $3, app_name = $4, launcher_name = $5, play_sha256 = $6,
			assetlinks_sha = $7, updated_at = clock_timestamp()
		WHERE project_id = $1 AND app = $2
		RETURNING `+androidCols, projectID, app, a.PackageID, a.AppName, a.LauncherName, a.PlaySHA256, a.AssetLinksSHA))
	if err != nil {
		return AndroidApp{}, androidErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AndroidApp{}, androidErr(err)
	}
	return a, nil
}

func (p *Postgres) BumpAndroidVersion(ctx context.Context, projectID, app string, next func(code int, name string) (int, string, error)) (AndroidApp, error) {
	if !androidKey(projectID, app) {
		return AndroidApp{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return AndroidApp{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	a, err := lockAndroidApp(ctx, tx, projectID, app)
	if err != nil {
		return AndroidApp{}, err
	}
	code, name, err := next(a.VersionCode, a.VersionName)
	if err != nil {
		return AndroidApp{}, err
	}
	a, err = scanAndroidApp(tx.QueryRow(ctx, `
		UPDATE android_apps SET version_code = $3, version_name = $4, updated_at = clock_timestamp()
		WHERE project_id = $1 AND app = $2
		RETURNING `+androidCols, projectID, app, code, name))
	if err != nil {
		return AndroidApp{}, mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AndroidApp{}, err
	}
	return a, nil
}

func (p *Postgres) SetAndroidKeystore(ctx context.Context, projectID, app string, keystore, password []byte, sha256 string) (AndroidApp, bool, error) {
	if !androidKey(projectID, app) {
		return AndroidApp{}, false, ErrNotFound
	}
	if len(keystore) == 0 || len(password) == 0 || sha256 == "" {
		return AndroidApp{}, false, fmt.Errorf("store: an upload key needs its keystore, its password and its fingerprint")
	}
	a, err := scanAndroidApp(p.pool.QueryRow(ctx, `
		UPDATE android_apps SET keystore = $3, keystore_password = $4, upload_sha256 = $5,
			assetlinks_sha = '', updated_at = clock_timestamp()
		WHERE project_id = $1 AND app = $2 AND keystore IS NULL
		RETURNING `+androidCols, projectID, app, keystore, password, sha256))
	if err == nil {
		return a, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return AndroidApp{}, false, err
	}
	// Another request kept a key first (or the app has no Android app).
	a, err = p.AndroidApp(ctx, projectID, app)
	return a, false, err
}

func (p *Postgres) LockAndroidPackage(ctx context.Context, projectID, app string, at time.Time) (AndroidApp, error) {
	if !androidKey(projectID, app) {
		return AndroidApp{}, ErrNotFound
	}
	return scanAndroidApp(p.pool.QueryRow(ctx, `
		UPDATE android_apps SET locked_at = COALESCE(locked_at, $3), updated_at = clock_timestamp()
		WHERE project_id = $1 AND app = $2
		RETURNING `+androidCols, projectID, app, at))
}

func (p *Postgres) SetAndroidIcon(ctx context.Context, projectID, app, icon string) (AndroidApp, error) {
	if !androidKey(projectID, app) {
		return AndroidApp{}, ErrNotFound
	}
	if icon == "" || len(icon) > 64 {
		return AndroidApp{}, fmt.Errorf("store: %q is not an Android app's icon", icon)
	}
	return scanAndroidApp(p.pool.QueryRow(ctx, `
		UPDATE android_apps SET icon = $3, updated_at = clock_timestamp()
		WHERE project_id = $1 AND app = $2
		RETURNING `+androidCols, projectID, app, icon))
}

func (p *Postgres) SetAndroidAssetLinks(ctx context.Context, projectID, app, sha, forKey string) (bool, error) {
	if !androidKey(projectID, app) {
		return false, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	a, err := lockAndroidApp(ctx, tx, projectID, app)
	if err != nil {
		return false, err
	}
	if a.AssetLinksKey() != forKey {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE android_apps SET assetlinks_sha = $3, updated_at = clock_timestamp()
		WHERE project_id = $1 AND app = $2`, projectID, app, sha); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
