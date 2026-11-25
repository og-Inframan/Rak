package rakkit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// schema is rakkit's tables, idempotent: a table made before a column was
// added gains it. users.email, phone and google_sub are each unique where
// set; a session is kept by its token's SHA-256 alone.
var schema = []string{
	`CREATE TABLE IF NOT EXISTS users (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		name text NOT NULL DEFAULT '',
		email text,
		phone text,
		picture text NOT NULL DEFAULT '',
		google_sub text,
		created_at timestamptz NOT NULL DEFAULT now()
	)`,
	`ALTER TABLE users ADD COLUMN IF NOT EXISTS name text NOT NULL DEFAULT ''`,
	`ALTER TABLE users ADD COLUMN IF NOT EXISTS email text`,
	`ALTER TABLE users ADD COLUMN IF NOT EXISTS phone text`,
	`ALTER TABLE users ADD COLUMN IF NOT EXISTS picture text NOT NULL DEFAULT ''`,
	`ALTER TABLE users ADD COLUMN IF NOT EXISTS google_sub text`,
	`ALTER TABLE users ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now()`,
	`CREATE UNIQUE INDEX IF NOT EXISTS users_email_unique ON users (email) WHERE email IS NOT NULL`,
	`CREATE UNIQUE INDEX IF NOT EXISTS users_phone_unique ON users (phone) WHERE phone IS NOT NULL`,
	`CREATE UNIQUE INDEX IF NOT EXISTS users_google_sub_unique ON users (google_sub) WHERE google_sub IS NOT NULL`,
	`CREATE TABLE IF NOT EXISTS sessions (
		token_hash bytea PRIMARY KEY,
		user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
		created_at timestamptz NOT NULL DEFAULT now(),
		expires_at timestamptz NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS sessions_user_id_idx ON sessions (user_id)`,
	`CREATE INDEX IF NOT EXISTS sessions_expires_at_idx ON sessions (expires_at)`,
}

// migrate applies schema in one transaction, under a lock of its own so two
// replicas starting together do not race.
func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return errors.New("rakkit: no database pool")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('rakkit.schema'))`); err != nil {
		return err
	}
	for _, stmt := range schema {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("rakkit: making the users and sessions tables: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// ensureSchema makes the tables once a process.
func (k *kit) ensureSchema(ctx context.Context) error {
	k.schemaMu.Lock()
	defer k.schemaMu.Unlock()
	if k.schemaOK {
		return nil
	}
	if err := migrate(ctx, k.pool); err != nil {
		return err
	}
	k.schemaOK = true
	return nil
}

const userColumns = `id::text, name, COALESCE(email, ''), COALESCE(phone, ''), picture`

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Name, &u.Email, &u.Phone, &u.Picture)
	return u, err
}

// inTx runs fn in a transaction, again (up to three times in all) where it
// meets a unique index another sign-in filled in the meantime.
func (k *kit) inTx(ctx context.Context, fn func(pgx.Tx) (User, error)) (User, error) {
	if err := k.ensureSchema(ctx); err != nil {
		return User{}, err
	}
	var last error
	for range 3 {
		u, err := func() (User, error) {
			tx, err := k.pool.Begin(ctx)
			if err != nil {
				return User{}, err
			}
			defer tx.Rollback(ctx)
			u, err := fn(tx)
			if err != nil {
				return User{}, err
			}
			return u, tx.Commit(ctx)
		}()
		if !isUniqueViolation(err) {
			return u, err
		}
		last = err
	}
	return User{}, last
}

func isUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// signInGoogle is the user who signed in with Google as g: the user with g's
// Google account; else the user with g's email where Google verified it,
// who gains the account; else the user signed in now (current, where not
// nil) where they have no Google account yet; else a new user. A user's
// empty name, picture and email are filled in from Google's.
func (k *kit) signInGoogle(ctx context.Context, current *User, g googleIdentity) (User, error) {
	email := ""
	if g.EmailVerified {
		email = strings.ToLower(strings.TrimSpace(g.Email))
	}
	name, picture := strings.TrimSpace(g.Name), strings.TrimSpace(g.Picture)
	fill := `UPDATE users SET
			google_sub = $2,
			name = CASE WHEN name = '' THEN $3 ELSE name END,
			picture = CASE WHEN picture = '' THEN $4 ELSE picture END,
			email = CASE WHEN email IS NULL AND $5::text <> ''
				AND NOT EXISTS (SELECT 1 FROM users o WHERE o.email = $5::text) THEN $5::text ELSE email END
		WHERE id = $1::uuid
		RETURNING ` + userColumns
	return k.inTx(ctx, func(tx pgx.Tx) (User, error) {
		var id string
		err := tx.QueryRow(ctx, `SELECT id::text FROM users WHERE google_sub = $1`, g.Sub).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) && email != "" {
			err = tx.QueryRow(ctx, `SELECT id::text FROM users WHERE email = $1`, email).Scan(&id)
		}
		if errors.Is(err, pgx.ErrNoRows) && current != nil {
			err = tx.QueryRow(ctx, `SELECT id::text FROM users WHERE id = $1::uuid AND google_sub IS NULL`, current.ID).Scan(&id)
		}
		switch {
		case err == nil:
			return scanUser(tx.QueryRow(ctx, fill, id, g.Sub, name, picture, email))
		case errors.Is(err, pgx.ErrNoRows):
			return scanUser(tx.QueryRow(ctx,
				`INSERT INTO users (name, email, picture, google_sub) VALUES ($1, NULLIF($2, ''), $3, $4) RETURNING `+userColumns,
				name, email, picture, g.Sub))
		default:
			return User{}, err
		}
	})
}

// signInPhone is the user who proved phone (+91XXXXXXXXXX): the user with
// that phone; else the user signed in now (current) where they have none
// yet, who gains it; else a new user.
func (k *kit) signInPhone(ctx context.Context, current *User, phone string) (User, error) {
	return k.inTx(ctx, func(tx pgx.Tx) (User, error) {
		u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE phone = $1`, phone))
		if !errors.Is(err, pgx.ErrNoRows) {
			return u, err
		}
		if current != nil {
			u, err := scanUser(tx.QueryRow(ctx,
				`UPDATE users SET phone = $2 WHERE id = $1::uuid AND phone IS NULL RETURNING `+userColumns, current.ID, phone))
			if !errors.Is(err, pgx.ErrNoRows) {
				return u, err
			}
		}
		return scanUser(tx.QueryRow(ctx, `INSERT INTO users (phone) VALUES ($1) RETURNING `+userColumns, phone))
	})
}

// newSession keeps a session for userID under hash until expires, and lets
// go of sessions that have ended.
func (k *kit) newSession(ctx context.Context, userID string, hash []byte, expires time.Time) error {
	if err := k.ensureSchema(ctx); err != nil {
		return err
	}
	if _, err := k.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < $1`, k.now()); err != nil {
		return err
	}
	_, err := k.pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2::uuid, $3)`,
		hash, userID, expires)
	return err
}

// userOfSession is the user of the session kept under hash, while it lasts.
func (k *kit) userOfSession(ctx context.Context, hash []byte) (User, bool, error) {
	if err := k.ensureSchema(ctx); err != nil {
		return User{}, false, err
	}
	u, err := scanUser(k.pool.QueryRow(ctx, `SELECT u.id::text, u.name, COALESCE(u.email, ''), COALESCE(u.phone, ''), u.picture
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > $2`, hash, k.now()))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	return u, err == nil, err
}

// endSession forgets the session kept under hash.
func (k *kit) endSession(ctx context.Context, hash []byte) error {
	if err := k.ensureSchema(ctx); err != nil {
		return err
	}
	_, err := k.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, hash)
	return err
}
