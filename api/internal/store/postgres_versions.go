package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

var _ Versions = (*Postgres)(nil)

const versionCols = `id::text, project_id::text, COALESCE(build_id::text, ''), kind, title, COALESCE(spec_id::text, ''), step,
	COALESCE(change_id::text, ''), change_step, commit_sha, revision, backend, COALESCE(restores::text, ''), live_at,
	undone_at, COALESCE(undone_by::text, '')`

func scanVersion(row pgx.Row) (Version, error) {
	var v Version
	var kind, backend string
	err := row.Scan(&v.ID, &v.ProjectID, &v.BuildID, &kind, &v.Title, &v.SpecID, &v.Step, &v.ChangeID, &v.ChangeStep,
		&v.Commit, &v.Revision, &backend, &v.Restores, &v.LiveAt, &v.UndoneAt, &v.UndoneBy)
	v.Kind, v.Backend = VersionKind(kind), Backend(backend)
	return v, mapErr(err)
}

func validVersionKind(k VersionKind) bool {
	switch k {
	case VersionStep, VersionChange, VersionMove, VersionRestore:
		return true
	}
	return false
}

// checkVersion refuses what is no version: a kind it has not, a going back
// that restores none (or a version that is no going back and does), a step
// below 0, a commit that is no SHA.
func checkVersion(v *Version) error {
	v.Title = clipTitle(v.Title)
	v.Commit = strings.ToLower(strings.TrimSpace(v.Commit))
	switch {
	case !validVersionKind(v.Kind):
		return fmt.Errorf("store: %q is no version kind", v.Kind)
	case (v.Kind == VersionRestore) != (v.Restores != ""):
		return errors.New("store: a going back, and only one, restores a version")
	case v.Step < 0 || v.ChangeStep < 0 || v.Revision < 0:
		return errors.New("store: a version's step, change step and revision are 0 or more")
	case !v.Backend.Valid():
		return fmt.Errorf("store: %q is no backend", v.Backend)
	case v.Commit != "" && !isSHA(v.Commit):
		return fmt.Errorf("store: %q is no commit", v.Commit)
	}
	for _, id := range []string{v.ProjectID, v.BuildID, v.SpecID, v.ChangeID, v.Restores} {
		if id != "" && !isID(id) {
			return ErrNotFound
		}
	}
	if v.ProjectID == "" {
		return ErrNotFound
	}
	return nil
}

// isSHA is a git commit's ID, in full or shortened to 7 or more.
func isSHA(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (p *Postgres) AddVersion(ctx context.Context, v Version) (Version, error) {
	return addVersion(ctx, p.pool, v)
}

func addVersion(ctx context.Context, q db, v Version) (Version, error) {
	if err := checkVersion(&v); err != nil {
		return Version{}, err
	}
	if v.Commit != "" {
		// Kept once by its commit: a stage begun again finds it.
		got, err := scanVersion(q.QueryRow(ctx, "SELECT "+versionCols+" FROM versions WHERE project_id = $1 AND commit_sha = $2",
			v.ProjectID, v.Commit))
		if err == nil || !errors.Is(err, ErrNotFound) {
			return got, err
		}
	}
	var liveAt any
	if !v.LiveAt.IsZero() {
		liveAt = v.LiveAt
	}
	got, err := scanVersion(q.QueryRow(ctx, `INSERT INTO versions (project_id, build_id, kind, title, spec_id, step,
		change_id, change_step, commit_sha, revision, backend, restores, live_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, COALESCE($13::timestamptz, clock_timestamp()))
		ON CONFLICT (project_id, commit_sha) WHERE commit_sha <> '' DO NOTHING
		RETURNING `+versionCols,
		v.ProjectID, nullID(v.BuildID), string(v.Kind), v.Title, nullID(v.SpecID), v.Step, nullID(v.ChangeID), v.ChangeStep,
		v.Commit, v.Revision, string(v.Backend), nullID(v.Restores), liveAt))
	if errors.Is(err, ErrNotFound) && v.Commit != "" {
		// Kept by another at once.
		return scanVersion(q.QueryRow(ctx, "SELECT "+versionCols+" FROM versions WHERE project_id = $1 AND commit_sha = $2",
			v.ProjectID, v.Commit))
	}
	return got, err
}

func (p *Postgres) VersionsOf(ctx context.Context, projectID string) ([]Version, error) {
	if !isID(projectID) {
		return []Version{}, nil
	}
	return versionsOf(ctx, p.pool, projectID)
}

func versionsOf(ctx context.Context, q db, projectID string) ([]Version, error) {
	rows, err := q.Query(ctx, "SELECT "+versionCols+" FROM versions WHERE project_id = $1 ORDER BY live_at DESC, id DESC", projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (p *Postgres) Version(ctx context.Context, id string) (Version, error) {
	if !isID(id) {
		return Version{}, ErrNotFound
	}
	return scanVersion(p.pool.QueryRow(ctx, "SELECT "+versionCols+" FROM versions WHERE id = $1", id))
}

const restoreCols = `id::text, project_id::text, build_id::text, version_id::text, COALESCE(from_version_id::text, ''),
	COALESCE(user_id::text, ''), status, commit_sha, error, created_at, finished_at`

func scanRestore(row pgx.Row) (Restore, error) {
	var r Restore
	var status string
	err := row.Scan(&r.ID, &r.ProjectID, &r.BuildID, &r.VersionID, &r.FromVersionID, &r.UserID, &status,
		&r.Commit, &r.Error, &r.CreatedAt, &r.FinishedAt)
	r.Status = RestoreStatus(status)
	return r, mapErr(err)
}

func (p *Postgres) QueueRestore(ctx context.Context, projectID, versionID, userID string) (Restore, Build, error) {
	if !isID(projectID) || !isID(versionID) || (userID != "" && !isID(userID)) {
		return Restore{}, Build{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Restore{}, Build{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// The project's row first, as every build's queueing takes it.
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return Restore{}, Build{}, err
	}
	pr, err := scanProject(tx.QueryRow(ctx, "SELECT "+projectCols+" FROM projects WHERE id = $1", projectID))
	if err != nil {
		return Restore{}, Build{}, err
	}
	vs, err := versionsOf(ctx, tx, projectID)
	if err != nil {
		return Restore{}, Build{}, err
	}
	var target *Version
	for i := range vs {
		if vs[i].ID == versionID {
			target = &vs[i]
		}
	}
	if target == nil {
		return Restore{}, Build{}, ErrNotFound
	}
	if why := RestoreProblem(pr, vs, *target); why != "" {
		return Restore{}, Build{}, fmt.Errorf("%w: %s", ErrNotRestorable, why)
	}
	live, _ := LiveVersion(vs)
	b, err := insertBuild(ctx, tx, Build{ProjectID: projectID, Kind: BuildRestore})
	if err != nil {
		return Restore{}, Build{}, err
	}
	r, err := scanRestore(tx.QueryRow(ctx, `INSERT INTO restores (project_id, build_id, version_id, from_version_id, user_id)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+restoreCols, projectID, b.ID, versionID, nullID(live.ID), nullID(userID)))
	if err != nil {
		return Restore{}, Build{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Restore{}, Build{}, mapErr(err)
	}
	return r, b, nil
}

func (p *Postgres) RestoreOfBuild(ctx context.Context, buildID string) (Restore, error) {
	if !isID(buildID) {
		return Restore{}, ErrNotFound
	}
	return scanRestore(p.pool.QueryRow(ctx, "SELECT "+restoreCols+" FROM restores WHERE build_id = $1", buildID))
}

func (p *Postgres) LatestRestore(ctx context.Context, projectID string) (Restore, error) {
	if !isID(projectID) {
		return Restore{}, ErrNotFound
	}
	return scanRestore(p.pool.QueryRow(ctx, "SELECT "+restoreCols+` FROM restores WHERE project_id = $1
		ORDER BY created_at DESC, id DESC LIMIT 1`, projectID))
}

func (p *Postgres) SetRestoreCommit(ctx context.Context, restoreID, commit string) error {
	commit = strings.ToLower(strings.TrimSpace(commit))
	if !isID(restoreID) {
		return ErrNotFound
	}
	if commit != "" && !isSHA(commit) {
		return fmt.Errorf("store: %q is no commit", commit)
	}
	tag, err := p.pool.Exec(ctx, "UPDATE restores SET commit_sha = $2 WHERE id = $1", restoreID, commit)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) CompleteRestore(ctx context.Context, restoreID string, v Version) (Restore, Version, error) {
	if !isID(restoreID) {
		return Restore{}, Version{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Restore{}, Version{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	r, err := scanRestore(tx.QueryRow(ctx, "SELECT "+restoreCols+" FROM restores WHERE id = $1 FOR UPDATE", restoreID))
	if err != nil {
		return Restore{}, Version{}, err
	}
	if _, err := lockProject(ctx, tx, r.ProjectID); err != nil {
		return Restore{}, Version{}, err
	}
	if r.Status == RestoreDone {
		// Done already: its version is the one of its commit.
		got, err := scanVersion(tx.QueryRow(ctx, "SELECT "+versionCols+` FROM versions
			WHERE project_id = $1 AND kind = 'restore' AND restores = $2 ORDER BY live_at DESC LIMIT 1`, r.ProjectID, r.VersionID))
		return r, got, err
	}
	if r.Status != RestoreRunning {
		return Restore{}, Version{}, fmt.Errorf("%w: the going back has %s", ErrConflict, r.Status)
	}
	target, err := scanVersion(tx.QueryRow(ctx, "SELECT "+versionCols+" FROM versions WHERE id = $1", r.VersionID))
	if err != nil {
		return Restore{}, Version{}, err
	}
	v.ProjectID, v.BuildID, v.Kind, v.Restores = r.ProjectID, r.BuildID, VersionRestore, r.VersionID
	if v.Title == "" {
		v.Title = RestoreTitle(target)
	}
	if v.Commit == "" {
		v.Commit = r.Commit
	}
	if v.Commit != "" {
		// A commit that is another version's (main was that code already, so
		// none was made) is no going back's own.
		had, err := scanVersion(tx.QueryRow(ctx, "SELECT "+versionCols+" FROM versions WHERE project_id = $1 AND commit_sha = $2",
			r.ProjectID, strings.ToLower(v.Commit)))
		switch {
		case err == nil && had.Kind != VersionRestore:
			v.Commit = ""
		case err != nil && !errors.Is(err, ErrNotFound):
			return Restore{}, Version{}, err
		}
	}
	made, err := addVersion(ctx, tx, v)
	if err != nil {
		return Restore{}, Version{}, err
	}
	vs, err := versionsOf(ctx, tx, r.ProjectID)
	if err != nil {
		return Restore{}, Version{}, err
	}
	undone := UndoneBy(vs, target, made.ID)
	// Each change those were of, undone from its lowest step among them.
	from := map[string]int{}
	for _, u := range undone {
		if _, err := tx.Exec(ctx, "UPDATE versions SET undone_at = clock_timestamp(), undone_by = $2 WHERE id = $1",
			u.ID, made.ID); err != nil {
			return Restore{}, Version{}, err
		}
		if u.ChangeID == "" {
			continue
		}
		k := max(u.ChangeStep, 1)
		if was, ok := from[u.ChangeID]; !ok || k < was {
			from[u.ChangeID] = k
		}
	}
	for changeID, k := range from {
		if _, err := tx.Exec(ctx, `UPDATE changes SET undone_from = CASE WHEN undone_from = 0 OR undone_from > $2 THEN $2 ELSE undone_from END,
			undone_at = COALESCE(undone_at, clock_timestamp()) WHERE id = $1`, changeID, k); err != nil {
			return Restore{}, Version{}, err
		}
	}
	r, err = scanRestore(tx.QueryRow(ctx, `UPDATE restores SET status = 'done', commit_sha = CASE WHEN commit_sha = '' THEN $2 ELSE commit_sha END,
		error = '', finished_at = clock_timestamp() WHERE id = $1 RETURNING `+restoreCols, restoreID, made.Commit))
	if err != nil {
		return Restore{}, Version{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Restore{}, Version{}, mapErr(err)
	}
	return r, made, nil
}

func (p *Postgres) FailRestore(ctx context.Context, restoreID, why string) error {
	if !isID(restoreID) {
		return ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, `UPDATE restores SET status = 'failed', error = $2, finished_at = clock_timestamp()
		WHERE id = $1 AND status = 'running'`, restoreID, strings.TrimSpace(why))
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		var one int
		if err := p.pool.QueryRow(ctx, "SELECT 1 FROM restores WHERE id = $1", restoreID).Scan(&one); err != nil {
			return mapErr(err)
		}
	}
	return nil
}
