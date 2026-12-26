package kit

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The kit's migrations, migrations/NNNN_name.sql: each track adds its own
// file (0001_kit.sql the core's and sign-in's, 0002_otp.sql, 0003_media.sql,
// 0004_limits.sql, 0005_otp_id.sql the codes' IDs that plans charge,
// 0006_video.sql), of SQL that may run again.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationLock is the advisory lock the kit takes before it migrates, so two
// starting together apply each migration once. It is not RAK's own
// (store.migrationLock): the two migrate apart.
const migrationLock int64 = 0x72616b5f6b697421 // "rak_kit!"

type kitMigration struct {
	name string
	sql  string
}

// migrations are the embedded files, in name order.
func migrations() ([]kitMigration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	var out []kitMigration
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		body, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			return nil, err
		}
		out = append(out, kitMigration{name: name, sql: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// Migrate applies the kit's migrations not applied yet, in name order, each
// in a transaction with its record in kit_migrations, holding an advisory
// lock so two kits starting together wait for one another.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	ms, err := migrations()
	if err != nil {
		return err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("kit: the database could not be reached: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLock); err != nil {
		return fmt.Errorf("kit: the migration lock could not be taken: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLock)
	}()
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS kit_migrations (
		name       text PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("kit: the migrations table could not be made: %w", err)
	}
	applied := map[string]bool{}
	rows, err := conn.Query(ctx, "SELECT name FROM kit_migrations")
	if err != nil {
		return fmt.Errorf("kit: the migrations applied could not be read: %w", err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		applied[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range ms {
		if applied[m.name] {
			continue
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		// No arguments: the simple protocol, which runs a file of statements.
		if _, err := tx.Exec(ctx, m.sql); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("kit: migration %s failed: %w", m.name, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO kit_migrations (name) VALUES ($1)", m.name); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("kit: migration %s could not be recorded: %w", m.name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("kit: migration %s could not be committed: %w", m.name, err)
		}
	}
	return nil
}
