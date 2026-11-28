package store

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// The moves onto rak-engine on Postgres (engine_migrations.go,
// migrations/0022_engine_migrations.sql). projects.backend is part T's
// column (0021); it is read and written here by its own statements, so
// nothing of Project's columns changes for it.

var _ EngineMigrations = (*Postgres)(nil)

// engineMigrationsLock is the advisory lock StartNextEngineMigration takes,
// so two replicas looking at once start one move between them.
var engineMigrationsLock = func() int64 {
	h := fnv.New64a()
	h.Write([]byte("rak: engine migrations"))
	return int64(h.Sum64() >> 1)
}()

const migrationCols = `id::text, project_id::text, COALESCE(build_id::text, ''), state, reason,
	COALESCE(asked_by::text, ''), asked_by_email, old_tables, report, error, waiting, cost_micros,
	created_at, updated_at, started_at, finished_at`

func scanMigration(row pgx.Row) (EngineMigration, error) {
	var m EngineMigration
	var state string
	err := row.Scan(&m.ID, &m.ProjectID, &m.BuildID, &state, &m.Reason, &m.AskedBy, &m.AskedByEmail, &m.OldTables,
		&m.Report, &m.Error, &m.Waiting, &m.CostMicros, &m.CreatedAt, &m.UpdatedAt, &m.StartedAt, &m.FinishedAt)
	m.State = MigrationState(state)
	if m.OldTables == nil {
		m.OldTables = []string{}
	}
	return m, mapErr(err)
}

func scanMigrations(rows pgx.Rows) ([]EngineMigration, error) {
	defer rows.Close()
	out := []EngineMigration{}
	for rows.Next() {
		m, err := scanMigration(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, mapErr(rows.Err())
}

// cutReport is a report at most n runes, its cut said.
func cutReport(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

func (p *Postgres) QueueEngineMigrations(ctx context.Context, asks []MigrationAsk) ([]EngineMigration, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	out := make([]EngineMigration, 0, len(asks))
	for _, a := range asks {
		if !isID(a.ProjectID) {
			return nil, ErrNotFound
		}
		var backend string
		if err := tx.QueryRow(ctx, "SELECT backend FROM projects WHERE id = $1 FOR UPDATE", a.ProjectID).Scan(&backend); err != nil {
			return nil, mapErr(err)
		}
		open, err := scanMigration(tx.QueryRow(ctx, "SELECT "+migrationCols+` FROM engine_migrations
			WHERE project_id = $1 AND state IN ('queued', 'running')`, a.ProjectID))
		switch {
		case err == nil:
			out = append(out, open)
			continue
		case !errors.Is(err, ErrNotFound):
			return nil, err
		}
		if backend != BackendGo {
			return nil, fmt.Errorf("%w: project %s's backend is %q, not go", ErrConflict, a.ProjectID, backend)
		}
		var askedBy any
		if isID(a.AskedBy) {
			askedBy = a.AskedBy
		}
		m, err := scanMigration(tx.QueryRow(ctx, `INSERT INTO engine_migrations (id, project_id, reason, asked_by, asked_by_email)
			VALUES ($1, $2, $3, $4, $5) RETURNING `+migrationCols,
			newID(), a.ProjectID, cutRunes(strings.TrimSpace(a.Reason), MaxAuditReason), askedBy, a.AskedByEmail))
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (p *Postgres) EngineMigration(ctx context.Context, id string) (EngineMigration, error) {
	if !isID(id) {
		return EngineMigration{}, ErrNotFound
	}
	return scanMigration(p.pool.QueryRow(ctx, "SELECT "+migrationCols+" FROM engine_migrations WHERE id = $1", id))
}

func (p *Postgres) EngineMigrationOfBuild(ctx context.Context, buildID string) (EngineMigration, error) {
	if !isID(buildID) {
		return EngineMigration{}, ErrNotFound
	}
	return scanMigration(p.pool.QueryRow(ctx, "SELECT "+migrationCols+` FROM engine_migrations
		WHERE build_id = $1 ORDER BY seq DESC LIMIT 1`, buildID))
}

func (p *Postgres) LatestEngineMigrations(ctx context.Context, projectIDs []string) (map[string]EngineMigration, error) {
	out := map[string]EngineMigration{}
	ids := validIDs(projectIDs)
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT DISTINCT ON (project_id) "+migrationCols+` FROM engine_migrations
		WHERE project_id = ANY($1::uuid[]) ORDER BY project_id, seq DESC`, ids)
	if err != nil {
		return nil, err
	}
	ms, err := scanMigrations(rows)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		out[m.ProjectID] = m
	}
	return out, nil
}

// validIDs is ids that are IDs.
func validIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if isID(id) {
			out = append(out, id)
		}
	}
	return out
}

func (p *Postgres) EngineMigrations(ctx context.Context, q EngineMigrationQuery) ([]EngineMigration, int, error) {
	limit, offset := q.Page.norm()
	where := []string{"true"}
	var args []any
	if q.State != "" {
		args = append(args, string(q.State))
		where = append(where, fmt.Sprintf("state = $%d", len(args)))
	}
	if q.ProjectID != "" {
		if !isID(q.ProjectID) {
			return []EngineMigration{}, 0, nil
		}
		args = append(args, q.ProjectID)
		where = append(where, fmt.Sprintf("project_id = $%d", len(args)))
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := p.pool.QueryRow(ctx, "SELECT count(*) FROM engine_migrations WHERE "+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	rows, err := p.pool.Query(ctx, "SELECT "+migrationCols+" FROM engine_migrations WHERE "+cond+
		fmt.Sprintf(" ORDER BY created_at DESC, seq DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	ms, err := scanMigrations(rows)
	return ms, total, err
}

func (p *Postgres) EngineMigrationCounts(ctx context.Context) (map[MigrationState]int, error) {
	out := map[MigrationState]int{}
	for _, s := range MigrationStates {
		out[s] = 0
	}
	rows, err := p.pool.Query(ctx, "SELECT state, count(*) FROM engine_migrations GROUP BY state")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		out[MigrationState(state)] = n
	}
	return out, rows.Err()
}

// waitsForBuild is what a queued move says while its project's build is
// under way.
const waitsForBuild = "It waits for the app's build under way to end."

func (p *Postgres) StartNextEngineMigration(ctx context.Context) (EngineMigration, bool, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return EngineMigration{}, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", engineMigrationsLock); err != nil {
		return EngineMigration{}, false, err
	}
	var running int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM engine_migrations WHERE state = 'running'").Scan(&running); err != nil {
		return EngineMigration{}, false, err
	}
	if running > 0 {
		return EngineMigration{}, false, tx.Commit(ctx)
	}
	for {
		m, err := scanMigration(tx.QueryRow(ctx, "SELECT "+migrationCols+` FROM engine_migrations
			WHERE state = 'queued' ORDER BY seq LIMIT 1 FOR UPDATE`))
		if errors.Is(err, ErrNotFound) {
			return EngineMigration{}, false, tx.Commit(ctx)
		}
		if err != nil {
			return EngineMigration{}, false, err
		}
		// The project's row first, as every build's write takes it.
		var backend string
		if err := tx.QueryRow(ctx, "SELECT backend FROM projects WHERE id = $1 FOR UPDATE", m.ProjectID).Scan(&backend); err != nil {
			return EngineMigration{}, false, mapErr(err)
		}
		if backend != BackendGo {
			why := fmt.Sprintf("The app's backend is %s, not the Go backend a move takes it from.", backendWords(backend))
			if _, err := tx.Exec(ctx, `UPDATE engine_migrations SET state = 'failed', error = $2, waiting = '',
				finished_at = clock_timestamp(), updated_at = clock_timestamp() WHERE id = $1`, m.ID, why); err != nil {
				return EngineMigration{}, false, err
			}
			continue
		}
		var active int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM builds WHERE project_id = $1 AND status IN ('queued', 'running')`,
			m.ProjectID).Scan(&active); err != nil {
			return EngineMigration{}, false, err
		}
		if active > 0 {
			if m.Waiting != waitsForBuild {
				if _, err := tx.Exec(ctx, "UPDATE engine_migrations SET waiting = $2, updated_at = clock_timestamp() WHERE id = $1",
					m.ID, waitsForBuild); err != nil {
					return EngineMigration{}, false, err
				}
			}
			return EngineMigration{}, false, tx.Commit(ctx)
		}
		b, err := insertBuild(ctx, tx, Build{ProjectID: m.ProjectID, Kind: BuildMoveToEngine})
		if err != nil {
			return EngineMigration{}, false, err
		}
		started, err := scanMigration(tx.QueryRow(ctx, `UPDATE engine_migrations SET state = 'running', build_id = $2,
			waiting = '', started_at = clock_timestamp(), updated_at = clock_timestamp() WHERE id = $1 RETURNING `+migrationCols,
			m.ID, b.ID))
		if err != nil {
			return EngineMigration{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return EngineMigration{}, false, mapErr(err)
		}
		return started, true, nil
	}
}

// backendWords is a backend as a sentence names it.
func backendWords(backend string) string {
	switch backend {
	case BackendNone:
		return "none yet"
	case BackendEngine:
		return "rak-engine already"
	}
	return fmt.Sprintf("%q", backend)
}

func (p *Postgres) SetEngineMigrationTables(ctx context.Context, id string, tables []string) error {
	if !isID(id) {
		return ErrNotFound
	}
	if tables == nil {
		tables = []string{}
	}
	tag, err := p.pool.Exec(ctx, `UPDATE engine_migrations SET old_tables = $2, updated_at = clock_timestamp()
		WHERE id = $1`, id, tables)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) FinishEngineMigration(ctx context.Context, id string, state MigrationState, report, why string, costMicros int64) error {
	if !state.Ended() {
		return fmt.Errorf("store: a move ends live, failed or stopped, not %q", state)
	}
	if !isID(id) {
		return ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var projectID, cur string
	if err := tx.QueryRow(ctx, "SELECT project_id::text, state FROM engine_migrations WHERE id = $1 FOR UPDATE", id).
		Scan(&projectID, &cur); err != nil {
		return mapErr(err)
	}
	if MigrationState(cur).Ended() {
		return tx.Commit(ctx)
	}
	if state != MigrationLive {
		why = strings.TrimSpace(why)
	} else {
		why = ""
	}
	if _, err := tx.Exec(ctx, `UPDATE engine_migrations SET state = $2, report = $3, error = $4, cost_micros = $5,
		waiting = '', finished_at = clock_timestamp(), updated_at = clock_timestamp() WHERE id = $1`,
		id, string(state), cutReport(report, MaxMigrationReport), why, max(costMicros, 0)); err != nil {
		return mapErr(err)
	}
	if state == MigrationLive {
		if _, err := tx.Exec(ctx, "UPDATE projects SET backend = $2, updated_at = clock_timestamp() WHERE id = $1",
			projectID, BackendEngine); err != nil {
			return mapErr(err)
		}
	}
	return mapErr(tx.Commit(ctx))
}

func (p *Postgres) ProjectBackend(ctx context.Context, projectID string) (string, error) {
	if !isID(projectID) {
		return "", ErrNotFound
	}
	var backend string
	err := p.pool.QueryRow(ctx, "SELECT backend FROM projects WHERE id = $1", projectID).Scan(&backend)
	return backend, mapErr(err)
}

func (p *Postgres) SetProjectBackend(ctx context.Context, projectID, backend string) error {
	if !KnownBackend(backend) {
		return fmt.Errorf("store: %q is no backend", backend)
	}
	if !isID(projectID) {
		return ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, "UPDATE projects SET backend = $2, updated_at = clock_timestamp() WHERE id = $1", projectID, backend)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) ProjectBackends(ctx context.Context, projectIDs []string) (map[string]string, error) {
	out := map[string]string{}
	ids := validIDs(projectIDs)
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT id::text, backend FROM projects WHERE id = ANY($1::uuid[])", ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, backend string
		if err := rows.Scan(&id, &backend); err != nil {
			return nil, err
		}
		out[id] = backend
	}
	return out, rows.Err()
}

func (p *Postgres) GoProjectIDs(ctx context.Context) ([]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT id::text FROM projects WHERE backend = 'go' AND repo_full_name <> ''
		ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
