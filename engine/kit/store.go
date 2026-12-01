package kit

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

// GoogleIdentity is who signed in with Google, as the kit's exchange says.
type GoogleIdentity struct {
	Provider      string
	Sub           string
	Email         string
	EmailVerified bool
	Name          string
	Picture       string
}

// Store keeps the app's users and sessions: Postgres in an app (PGStore),
// memory in tests (MemStore). Both behave alike.
type Store interface {
	// Migrate makes the tables where they are not there; idempotent.
	Migrate(ctx context.Context) error
	// SignInGoogle is the user who signed in with Google as g: the user with
	// g's Google account; else the user with g's email where Google
	// verified it, who gains the account; else current (where not nil)
	// where they have no Google account yet; else a new user. A user's empty
	// name, picture and email are filled in from Google's.
	SignInGoogle(ctx context.Context, current *User, g GoogleIdentity) (User, error)
	// SignInPhone is the user who proved phone (+91XXXXXXXXXX): the user
	// with that phone; else current where they have none yet, who gains it;
	// else a new user.
	SignInPhone(ctx context.Context, current *User, phone string) (User, error)
	// NewSession keeps a session for userID under hash until expires, and
	// lets go of sessions that ended before now.
	NewSession(ctx context.Context, userID string, hash []byte, expires, now time.Time) error
	// UserOfSession is the user of the session kept under hash, while it
	// lasts (expires after now).
	UserOfSession(ctx context.Context, hash []byte, now time.Time) (User, bool, error)
	// EndSession forgets the session kept under hash.
	EndSession(ctx context.Context, hash []byte) error
	// TestUser is the user with email, else with phone, made where there is
	// none (with name): a test's person (ENGINE_TEST_AUTH).
	TestUser(ctx context.Context, name, email, phone string) (User, error)
	// ImportUser is the user with email, else with phone, made where there
	// is none, with no password: a person an import brings in (RAK's data
	// import), who signs in as the app has everyone do, by a phone's code
	// or Google. A user found gains the email or phone they lack where no
	// other user has it, and a name where they have none. made says the
	// user was made now. Added additively.
	ImportUser(ctx context.Context, name, email, phone string) (u User, made bool, err error)
}

// PGStore is the kit's tables in the app's Postgres, in schema public: the
// same tables, indexes and SQL as every RAK app's internal/rakkit, so an
// app moved onto the engine keeps its users and their sessions.
type PGStore struct{ Pool *pgxpool.Pool }

// NewPGStore is the store on pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{Pool: pool} }

// schema is the kit's tables, idempotent: a table made before a column was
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

// Migrate applies schema in one transaction, under a lock of its own so two
// replicas starting together do not race. The tables are in public whatever
// the connection's search_path, as the store package's doc says.
func (s *PGStore) Migrate(ctx context.Context) error {
	if s == nil || s.Pool == nil {
		return errors.New("kit: no database pool")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('rakkit.schema'))`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SET LOCAL search_path TO public`); err != nil {
		return err
	}
	for _, stmt := range schema {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("kit: making the users and sessions tables: %w", err)
		}
	}
	return tx.Commit(ctx)
}

const userColumns = `id::text, name, COALESCE(email, ''), COALESCE(phone, ''), picture`

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Name, &u.Email, &u.Phone, &u.Picture)
	return u, err
}

// inTx runs fn in a transaction, again (up to three times in all) where it
// meets a unique index another sign-in filled in the meantime.
func (s *PGStore) inTx(ctx context.Context, fn func(pgx.Tx) (User, error)) (User, error) {
	var last error
	for range 3 {
		u, err := func() (User, error) {
			tx, err := s.Pool.Begin(ctx)
			if err != nil {
				return User{}, err
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `SET LOCAL search_path TO public`); err != nil {
				return User{}, err
			}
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

// SignInGoogle is Store.SignInGoogle.
func (s *PGStore) SignInGoogle(ctx context.Context, current *User, g GoogleIdentity) (User, error) {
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
	return s.inTx(ctx, func(tx pgx.Tx) (User, error) {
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

// SignInPhone is Store.SignInPhone.
func (s *PGStore) SignInPhone(ctx context.Context, current *User, phone string) (User, error) {
	return s.inTx(ctx, func(tx pgx.Tx) (User, error) {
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

// TestUser is Store.TestUser.
func (s *PGStore) TestUser(ctx context.Context, name, email, phone string) (User, error) {
	if email == "" && phone == "" {
		return User{}, errors.New("kit: a test's person needs an email or a phone")
	}
	return s.inTx(ctx, func(tx pgx.Tx) (User, error) {
		var u User
		err := pgx.ErrNoRows
		if email != "" {
			u, err = scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE email = $1`, email))
		}
		if errors.Is(err, pgx.ErrNoRows) && phone != "" {
			u, err = scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE phone = $1`, phone))
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return u, err
		}
		return scanUser(tx.QueryRow(ctx,
			`INSERT INTO users (name, email, phone) VALUES ($1, NULLIF($2, ''), NULLIF($3, '')) RETURNING `+userColumns,
			name, email, phone))
	})
}

// ImportUser is Store.ImportUser.
func (s *PGStore) ImportUser(ctx context.Context, name, email, phone string) (User, bool, error) {
	if email == "" && phone == "" {
		return User{}, false, errors.New("kit: an imported person needs an email or a phone")
	}
	made := false
	u, err := s.inTx(ctx, func(tx pgx.Tx) (User, error) {
		made = false
		var id string
		err := pgx.ErrNoRows
		if email != "" {
			err = tx.QueryRow(ctx, `SELECT id::text FROM users WHERE email = $1`, email).Scan(&id)
		}
		if errors.Is(err, pgx.ErrNoRows) && phone != "" {
			err = tx.QueryRow(ctx, `SELECT id::text FROM users WHERE phone = $1`, phone).Scan(&id)
		}
		switch {
		case err == nil:
			return scanUser(tx.QueryRow(ctx, `UPDATE users SET
				name = CASE WHEN name = '' THEN $2 ELSE name END,
				email = CASE WHEN email IS NULL AND $3::text <> ''
					AND NOT EXISTS (SELECT 1 FROM users o WHERE o.email = $3::text) THEN $3::text ELSE email END,
				phone = CASE WHEN phone IS NULL AND $4::text <> ''
					AND NOT EXISTS (SELECT 1 FROM users o WHERE o.phone = $4::text) THEN $4::text ELSE phone END
				WHERE id = $1::uuid RETURNING `+userColumns, id, name, email, phone))
		case errors.Is(err, pgx.ErrNoRows):
			made = true
			return scanUser(tx.QueryRow(ctx,
				`INSERT INTO users (name, email, phone) VALUES ($1, NULLIF($2, ''), NULLIF($3, '')) RETURNING `+userColumns,
				name, email, phone))
		default:
			return User{}, err
		}
	})
	return u, made && err == nil, err
}

// NewSession is Store.NewSession.
func (s *PGStore) NewSession(ctx context.Context, userID string, hash []byte, expires, now time.Time) error {
	if _, err := s.Pool.Exec(ctx, `DELETE FROM public.sessions WHERE expires_at < $1`, now); err != nil {
		return err
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO public.sessions (token_hash, user_id, expires_at) VALUES ($1, $2::uuid, $3)`,
		hash, userID, expires)
	return err
}

// UserOfSession is Store.UserOfSession.
func (s *PGStore) UserOfSession(ctx context.Context, hash []byte, now time.Time) (User, bool, error) {
	u, err := scanUser(s.Pool.QueryRow(ctx, `SELECT u.id::text, u.name, COALESCE(u.email, ''), COALESCE(u.phone, ''), u.picture
		FROM public.sessions s JOIN public.users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > $2`, hash, now))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	return u, err == nil, err
}

// EndSession is Store.EndSession.
func (s *PGStore) EndSession(ctx context.Context, hash []byte) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM public.sessions WHERE token_hash = $1`, hash)
	return err
}
