package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationLock is the advisory lock every replica takes before it migrates,
// so two starting together apply each migration once.
const migrationLock int64 = 0x72616b5f6d696772 // "rak_migr"

// ErrLimit is a write refused because the customer has as many as they may
// (CreateProjectWithin).
var ErrLimit = errors.New("store: limit reached")

// MaxBuildEvents is the most BuildEvents returns at once; a caller pages on
// with the last event's ID.
const MaxBuildEvents = 1000

// Postgres is the Store on a Postgres database (13 or later).
type Postgres struct {
	pool *pgxpool.Pool
}

var _ Store = (*Postgres)(nil)

// OpenPostgres connects to the database at url and migrates it.
func OpenPostgres(ctx context.Context, url string) (*Postgres, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("store: the database URL could not be read: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: the database could not be reached: %w", err)
	}
	p := &Postgres{pool: pool}
	if err := p.Migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return p, nil
}

// Close closes the pool.
func (p *Postgres) Close() { p.pool.Close() }

// Ping says whether the database answers.
func (p *Postgres) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }

// Migrate applies the embedded migrations not applied yet, in order, each in a
// transaction, holding an advisory lock so replicas starting together wait
// for one another.
func (p *Postgres) Migrate(ctx context.Context) error {
	migrations, err := loadMigrations()
	if err != nil {
		return err
	}
	conn, err := p.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("store: the database could not be reached: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLock); err != nil {
		return fmt.Errorf("store: the migration lock could not be taken: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLock)
	}()
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS rak_schema_migrations (
		version    integer PRIMARY KEY,
		name       text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("store: the migrations table could not be made: %w", err)
	}
	applied := map[int]bool{}
	rows, err := conn.Query(ctx, "SELECT version FROM rak_schema_migrations")
	if err != nil {
		return fmt.Errorf("store: the migrations applied could not be read: %w", err)
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		applied[v] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		// No arguments: the simple protocol, which runs a file of statements.
		if _, err := tx.Exec(ctx, m.sql); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("store: migration %s failed: %w", m.name, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO rak_schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("store: migration %s could not be recorded: %w", m.name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("store: migration %s could not be committed: %w", m.name, err)
		}
	}
	return nil
}

type migration struct {
	version int
	name    string
	sql     string
}

// loadMigrations reads migrations/NNNN_name.sql, in version order.
func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	seen := map[int]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		digits, _, ok := strings.Cut(name, "_")
		v, err := strconv.Atoi(digits)
		if !ok || err != nil || v <= 0 {
			return nil, fmt.Errorf("store: migration %s is not named NNNN_name.sql", name)
		}
		if other, dup := seen[v]; dup {
			return nil, fmt.Errorf("store: migrations %s and %s have one version", other, name)
		}
		seen[v] = name
		body, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: name, sql: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

// ---- Errors and IDs ----

// mapErr turns the database's refusals into the store's.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505": // unique_violation
			return fmt.Errorf("%w: %s", ErrConflict, pg.ConstraintName)
		case "23503": // foreign_key_violation: what the row names is not there
			return fmt.Errorf("%w: %s", ErrNotFound, pg.ConstraintName)
		}
	}
	return err
}

// newID is a random (version 4) UUID.
func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// isID says whether s is a UUID as newID writes them (any version, either
// case), so a malformed ID is not found rather than an error of the database.
func isID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return true
}

// nullID is an optional UUID column's value.
func nullID(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// ---- Users and sessions ----

const userCols = "id::text, email, name, google_sub, created_at"

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.GoogleSub, &u.CreatedAt)
	return u, mapErr(err)
}

func (p *Postgres) UpsertGoogleUser(ctx context.Context, email, name, googleSub string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if googleSub == "" || email == "" {
		return User{}, errors.New("store: a user needs an email and a Google subject")
	}
	return scanUser(p.pool.QueryRow(ctx, `
		INSERT INTO users (id, email, name, google_sub) VALUES ($1, $2, $3, $4)
		ON CONFLICT (google_sub) DO UPDATE SET email = EXCLUDED.email, name = EXCLUDED.name
		RETURNING `+userCols, newID(), email, strings.TrimSpace(name), googleSub))
}

func (p *Postgres) User(ctx context.Context, id string) (User, error) {
	if !isID(id) {
		return User{}, ErrNotFound
	}
	return scanUser(p.pool.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id = $1", id))
}

func (p *Postgres) CreateSession(ctx context.Context, userID string, ttl time.Duration) (string, error) {
	if !isID(userID) {
		return "", ErrNotFound
	}
	if ttl <= 0 {
		return "", errors.New("store: a session needs a lifetime")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw[:])
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// The customer's sessions that have run out go as another is made.
	if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1 AND expires_at <= clock_timestamp()", userID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO sessions (secret_hash, user_id, expires_at)
		VALUES ($1, $2, clock_timestamp() + $3::bigint * interval '1 microsecond')`,
		hashSecret(secret), userID, ttl.Microseconds()); err != nil {
		return "", mapErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return secret, nil
}

func (p *Postgres) UserBySession(ctx context.Context, secret string) (User, error) {
	if secret == "" {
		return User{}, ErrNotFound
	}
	return scanUser(p.pool.QueryRow(ctx, `
		SELECT u.id::text, u.email, u.name, u.google_sub, u.created_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.secret_hash = $1 AND s.expires_at > clock_timestamp()`, hashSecret(secret)))
}

func (p *Postgres) DeleteSession(ctx context.Context, secret string) error {
	if secret == "" {
		return nil
	}
	_, err := p.pool.Exec(ctx, "DELETE FROM sessions WHERE secret_hash = $1", hashSecret(secret))
	return err
}

// ---- Projects ----

const projectCols = `id::text, user_id::text, name, slug, status, repo_full_name, app_id,
	builder_service_id, live_url, error, created_at, updated_at`

func scanProject(row pgx.Row) (Project, error) {
	var pr Project
	var status string
	err := row.Scan(&pr.ID, &pr.UserID, &pr.Name, &pr.Slug, &status, &pr.RepoFullName, &pr.AppID,
		&pr.BuilderServiceID, &pr.LiveURL, &pr.Error, &pr.CreatedAt, &pr.UpdatedAt)
	pr.Status = ProjectStatus(status)
	return pr, mapErr(err)
}

func (p *Postgres) CreateProject(ctx context.Context, userID, name string) (Project, error) {
	return p.createProject(ctx, userID, name, 0)
}

// CreateProjectWithin is CreateProject refused with ErrLimit where the
// customer has max projects already, counted and made in one transaction so
// two at once cannot pass it.
func (p *Postgres) CreateProjectWithin(ctx context.Context, userID, name string, max int) (Project, error) {
	if max <= 0 {
		return Project{}, ErrLimit
	}
	return p.createProject(ctx, userID, name, max)
}

func (p *Postgres) createProject(ctx context.Context, userID, name string, max int) (Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Project{}, errors.New("store: a project needs a name")
	}
	if !isID(userID) {
		return Project{}, ErrNotFound
	}
	base := SlugBase(name)
	for attempt := 0; ; attempt++ {
		pr, err := p.insertProject(ctx, userID, name, base+"-"+slugSuffix(), max)
		if err == nil || !errors.Is(err, ErrConflict) || attempt >= 7 {
			return pr, err
		}
		// Another project has the slug: another suffix.
	}
}

func (p *Postgres) insertProject(ctx context.Context, userID, name, slug string, max int) (Project, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// The customer's row is the lock that serializes their projects' count.
	var one int
	if err := tx.QueryRow(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", userID).Scan(&one); err != nil {
		return Project{}, mapErr(err)
	}
	if max > 0 {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM projects WHERE user_id = $1", userID).Scan(&n); err != nil {
			return Project{}, err
		}
		if n >= max {
			return Project{}, ErrLimit
		}
	}
	pr, err := scanProject(tx.QueryRow(ctx, `INSERT INTO projects (id, user_id, name, slug)
		VALUES ($1, $2, $3, $4) RETURNING `+projectCols, newID(), userID, name, slug))
	if err != nil {
		return Project{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Project{}, mapErr(err)
	}
	return pr, nil
}

func (p *Postgres) Project(ctx context.Context, id string) (Project, error) {
	if !isID(id) {
		return Project{}, ErrNotFound
	}
	return scanProject(p.pool.QueryRow(ctx, "SELECT "+projectCols+" FROM projects WHERE id = $1", id))
}

// ProjectsOf is the customer's projects, newest first.
func (p *Postgres) ProjectsOf(ctx context.Context, userID string) ([]Project, error) {
	if !isID(userID) {
		return []Project{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+projectCols+" FROM projects WHERE user_id = $1 ORDER BY created_at DESC, id DESC", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		pr, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	return out, rows.Err()
}

func validProjectStatus(s ProjectStatus) bool {
	switch s {
	case ProjectChatting, ProjectSpecProposed, ProjectBuilding, ProjectLive, ProjectChanging, ProjectFailed:
		return true
	}
	return false
}

func (p *Postgres) UpdateProject(ctx context.Context, pr Project) error {
	if !isID(pr.ID) {
		return ErrNotFound
	}
	if !validProjectStatus(pr.Status) {
		return fmt.Errorf("store: %q is no project status", pr.Status)
	}
	tag, err := p.pool.Exec(ctx, `UPDATE projects SET status = $2, repo_full_name = $3, app_id = $4,
		builder_service_id = $5, live_url = $6, error = $7, updated_at = clock_timestamp() WHERE id = $1`,
		pr.ID, string(pr.Status), pr.RepoFullName, pr.AppID, pr.BuilderServiceID, pr.LiveURL, pr.Error)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Conversations ----

const conversationCols = "id, project_id::text, created_at, ended_at"

func scanConversation(row pgx.Row) (Conversation, error) {
	var c Conversation
	err := row.Scan(&c.ID, &c.ProjectID, &c.CreatedAt, &c.EndedAt)
	return c, mapErr(err)
}

// AddConversation records the planner's conversation as the project's. The
// same conversation added again is returned as it is; one another project
// holds is ErrConflict.
func (p *Postgres) AddConversation(ctx context.Context, projectID, conversationID string) (Conversation, error) {
	if !isID(projectID) {
		return Conversation{}, ErrNotFound
	}
	if conversationID == "" {
		return Conversation{}, errors.New("store: a conversation needs its ID")
	}
	c, err := scanConversation(p.pool.QueryRow(ctx, `INSERT INTO conversations (id, project_id) VALUES ($1, $2)
		ON CONFLICT (id) DO NOTHING RETURNING `+conversationCols, conversationID, projectID))
	if !errors.Is(err, ErrNotFound) || isFKErr(err) {
		return c, err
	}
	// It was there already.
	c, err = scanConversation(p.pool.QueryRow(ctx, "SELECT "+conversationCols+" FROM conversations WHERE id = $1", conversationID))
	if err != nil {
		return Conversation{}, err
	}
	if c.ProjectID != projectID {
		return Conversation{}, fmt.Errorf("%w: the conversation is another project's", ErrConflict)
	}
	return c, nil
}

// isFKErr says the error was a row the write named not being there (as
// opposed to a query that found no row).
func isFKErr(err error) bool {
	return err != nil && errors.Is(err, ErrNotFound) && err != ErrNotFound
}

func (p *Postgres) CurrentConversation(ctx context.Context, projectID string) (Conversation, error) {
	if !isID(projectID) {
		return Conversation{}, ErrNotFound
	}
	return scanConversation(p.pool.QueryRow(ctx, "SELECT "+conversationCols+` FROM conversations
		WHERE project_id = $1 AND ended_at IS NULL ORDER BY created_at DESC LIMIT 1`, projectID))
}

func (p *Postgres) EndConversation(ctx context.Context, conversationID string) error {
	var id string
	err := p.pool.QueryRow(ctx, `UPDATE conversations SET ended_at = COALESCE(ended_at, clock_timestamp())
		WHERE id = $1 RETURNING id`, conversationID).Scan(&id)
	return mapErr(err)
}

// ProjectOfConversation is the project of a conversation, ended or not.
func (p *Postgres) ProjectOfConversation(ctx context.Context, conversationID string) (Project, error) {
	if conversationID == "" {
		return Project{}, ErrNotFound
	}
	return scanProject(p.pool.QueryRow(ctx, `SELECT p.id::text, p.user_id::text, p.name, p.slug, p.status,
		p.repo_full_name, p.app_id, p.builder_service_id, p.live_url, p.error, p.created_at, p.updated_at
		FROM conversations c JOIN projects p ON p.id = c.project_id WHERE c.id = $1`, conversationID))
}

// ---- Messages ----

const messageCols = "id, project_id::text, role, text, created_at"

func scanMessage(row pgx.Row) (Message, error) {
	var m Message
	var role string
	err := row.Scan(&m.ID, &m.ProjectID, &role, &m.Text, &m.CreatedAt)
	m.Role = MessageRole(role)
	return m, mapErr(err)
}

func validRole(r MessageRole) bool {
	switch r {
	case RoleUser, RoleAssistant, RoleTool, RoleSystem:
		return true
	}
	return false
}

// AddMessage keeps a message of the project's transcript; its ID and time are
// the store's.
func (p *Postgres) AddMessage(ctx context.Context, m Message) (Message, error) {
	if !isID(m.ProjectID) {
		return Message{}, ErrNotFound
	}
	if !validRole(m.Role) {
		return Message{}, fmt.Errorf("store: %q is no message role", m.Role)
	}
	return scanMessage(p.pool.QueryRow(ctx, `INSERT INTO messages (project_id, user_id, role, text)
		SELECT id, user_id, $2, $3 FROM projects WHERE id = $1 RETURNING `+messageCols,
		m.ProjectID, string(m.Role), m.Text))
}

// Messages is the project's transcript, oldest first: all of it with limit 0,
// else its newest limit messages.
func (p *Postgres) Messages(ctx context.Context, projectID string, limit int) ([]Message, error) {
	if !isID(projectID) {
		return []Message{}, nil
	}
	var rows pgx.Rows
	var err error
	if limit > 0 {
		rows, err = p.pool.Query(ctx, `SELECT * FROM (SELECT `+messageCols+` FROM messages
			WHERE project_id = $1 ORDER BY id DESC LIMIT $2) newest ORDER BY id`, projectID, limit)
	} else {
		rows, err = p.pool.Query(ctx, "SELECT "+messageCols+" FROM messages WHERE project_id = $1 ORDER BY id", projectID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CustomerMessagesSince is how many messages the customer has sent (role
// user, across their projects) since a time, and when the oldest of them was
// sent: what the web API's hourly limit counts across replicas.
func (p *Postgres) CustomerMessagesSince(ctx context.Context, userID string, since time.Time) (int, time.Time, error) {
	if !isID(userID) {
		return 0, time.Time{}, nil
	}
	var n int
	var oldest *time.Time
	err := p.pool.QueryRow(ctx, `SELECT count(*), min(created_at) FROM messages
		WHERE user_id = $1 AND role = 'user' AND created_at > $2`, userID, since).Scan(&n, &oldest)
	if err != nil {
		return 0, time.Time{}, err
	}
	if oldest == nil {
		return n, time.Time{}, nil
	}
	return n, *oldest, nil
}

// ---- Specs ----

const specCols = "id::text, project_id::text, version, title, summary, markdown, status, created_at"

func scanSpec(row pgx.Row) (Spec, error) {
	var s Spec
	var status string
	err := row.Scan(&s.ID, &s.ProjectID, &s.Version, &s.Title, &s.Summary, &s.Markdown, &status, &s.CreatedAt)
	s.Status = SpecStatus(status)
	return s, mapErr(err)
}

// lockProject takes the project's row for the transaction: what proposes and
// accepts its specs and changes, and queues its builds, goes one at a time.
func lockProject(ctx context.Context, tx pgx.Tx, projectID string) (ProjectStatus, error) {
	var status string
	err := tx.QueryRow(ctx, "SELECT status FROM projects WHERE id = $1 FOR UPDATE", projectID).Scan(&status)
	return ProjectStatus(status), mapErr(err)
}

// ProposeSpec keeps the planner's spec as the project's newest, supersedes
// the one proposed before it, and moves a chatting (or failed) project to
// spec_proposed.
func (p *Postgres) ProposeSpec(ctx context.Context, projectID, title, summary, markdown string, steps []Step) (Spec, error) {
	_ = steps // TODO(track A): kept in specs.steps
	if !isID(projectID) {
		return Spec{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Spec{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return Spec{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE specs SET status = 'superseded' WHERE project_id = $1 AND status = 'proposed'", projectID); err != nil {
		return Spec{}, err
	}
	s, err := scanSpec(tx.QueryRow(ctx, `INSERT INTO specs (id, project_id, version, title, summary, markdown, status)
		SELECT $1, $2, COALESCE(MAX(version), 0) + 1, $3, $4, $5, 'proposed' FROM specs WHERE project_id = $2
		RETURNING `+specCols, newID(), projectID, title, summary, markdown))
	if err != nil {
		return Spec{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET status = 'spec_proposed',
		error = CASE WHEN status = 'failed' THEN '' ELSE error END, updated_at = clock_timestamp()
		WHERE id = $1 AND status IN ('chatting', 'failed')`, projectID); err != nil {
		return Spec{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Spec{}, mapErr(err)
	}
	return s, nil
}

func (p *Postgres) Spec(ctx context.Context, id string) (Spec, error) {
	if !isID(id) {
		return Spec{}, ErrNotFound
	}
	return scanSpec(p.pool.QueryRow(ctx, "SELECT "+specCols+" FROM specs WHERE id = $1", id))
}

// LatestSpec is the project's spec of the highest version, whatever its
// status.
func (p *Postgres) LatestSpec(ctx context.Context, projectID string) (Spec, error) {
	if !isID(projectID) {
		return Spec{}, ErrNotFound
	}
	return scanSpec(p.pool.QueryRow(ctx, "SELECT "+specCols+" FROM specs WHERE project_id = $1 ORDER BY version DESC LIMIT 1", projectID))
}

func (p *Postgres) AcceptSpec(ctx context.Context, id string) (Spec, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Spec{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	s, err := acceptSpec(ctx, tx, id)
	if err != nil {
		return Spec{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Spec{}, mapErr(err)
	}
	return s, nil
}

// acceptSpec accepts the spec if it is its project's newest and proposed, in
// tx, with the project's row taken.
func acceptSpec(ctx context.Context, tx pgx.Tx, id string) (Spec, error) {
	if !isID(id) {
		return Spec{}, ErrNotFound
	}
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id::text FROM specs WHERE id = $1", id).Scan(&projectID); err != nil {
		return Spec{}, mapErr(err)
	}
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return Spec{}, err
	}
	s, err := scanSpec(tx.QueryRow(ctx, "SELECT "+specCols+" FROM specs WHERE id = $1", id))
	if err != nil {
		return Spec{}, err
	}
	var newest int
	if err := tx.QueryRow(ctx, "SELECT MAX(version) FROM specs WHERE project_id = $1", projectID).Scan(&newest); err != nil {
		return Spec{}, err
	}
	if s.Status != SpecProposed || s.Version != newest {
		return Spec{}, fmt.Errorf("%w: spec %d is %s, and the newest is %d", ErrConflict, s.Version, s.Status, newest)
	}
	if _, err := tx.Exec(ctx, "UPDATE specs SET status = 'accepted' WHERE id = $1", id); err != nil {
		return Spec{}, err
	}
	s.Status = SpecAccepted
	return s, nil
}

// ---- Change requests ----

const changeCols = "id::text, project_id::text, description, status, created_at"

func scanChange(row pgx.Row) (ChangeRequest, error) {
	var c ChangeRequest
	var status string
	err := row.Scan(&c.ID, &c.ProjectID, &c.Description, &status, &c.CreatedAt)
	c.Status = ChangeStatus(status)
	return c, mapErr(err)
}

// ProposeChange keeps the planner's change request as the project's newest
// and supersedes the one proposed before it.
func (p *Postgres) ProposeChange(ctx context.Context, projectID, description string) (ChangeRequest, error) {
	if !isID(projectID) {
		return ChangeRequest{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ChangeRequest{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return ChangeRequest{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE changes SET status = 'superseded' WHERE project_id = $1 AND status = 'proposed'", projectID); err != nil {
		return ChangeRequest{}, err
	}
	c, err := scanChange(tx.QueryRow(ctx, `INSERT INTO changes (id, project_id, seq, description, status)
		SELECT $1, $2, COALESCE(MAX(seq), 0) + 1, $3, 'proposed' FROM changes WHERE project_id = $2
		RETURNING `+changeCols, newID(), projectID, description))
	if err != nil {
		return ChangeRequest{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ChangeRequest{}, mapErr(err)
	}
	return c, nil
}

func (p *Postgres) Change(ctx context.Context, id string) (ChangeRequest, error) {
	if !isID(id) {
		return ChangeRequest{}, ErrNotFound
	}
	return scanChange(p.pool.QueryRow(ctx, "SELECT "+changeCols+" FROM changes WHERE id = $1", id))
}

// LatestChange is the project's newest change request, whatever its status.
func (p *Postgres) LatestChange(ctx context.Context, projectID string) (ChangeRequest, error) {
	if !isID(projectID) {
		return ChangeRequest{}, ErrNotFound
	}
	return scanChange(p.pool.QueryRow(ctx, "SELECT "+changeCols+" FROM changes WHERE project_id = $1 ORDER BY seq DESC LIMIT 1", projectID))
}

func (p *Postgres) AcceptChange(ctx context.Context, id string) (ChangeRequest, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ChangeRequest{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	c, err := acceptChange(ctx, tx, id)
	if err != nil {
		return ChangeRequest{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ChangeRequest{}, mapErr(err)
	}
	return c, nil
}

func acceptChange(ctx context.Context, tx pgx.Tx, id string) (ChangeRequest, error) {
	if !isID(id) {
		return ChangeRequest{}, ErrNotFound
	}
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id::text FROM changes WHERE id = $1", id).Scan(&projectID); err != nil {
		return ChangeRequest{}, mapErr(err)
	}
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return ChangeRequest{}, err
	}
	var status string
	var seq, newest int
	if err := tx.QueryRow(ctx, "SELECT status, seq FROM changes WHERE id = $1", id).Scan(&status, &seq); err != nil {
		return ChangeRequest{}, mapErr(err)
	}
	if err := tx.QueryRow(ctx, "SELECT MAX(seq) FROM changes WHERE project_id = $1", projectID).Scan(&newest); err != nil {
		return ChangeRequest{}, err
	}
	if ChangeStatus(status) != ChangeProposed || seq != newest {
		return ChangeRequest{}, fmt.Errorf("%w: the change request is %s, and not the newest proposed", ErrConflict, status)
	}
	return scanChange(tx.QueryRow(ctx, "UPDATE changes SET status = 'accepted' WHERE id = $1 RETURNING "+changeCols, id))
}

// MarkChangeDone marks an accepted change request done; one done already is
// left as it is, and any other is ErrConflict.
func (p *Postgres) MarkChangeDone(ctx context.Context, id string) error {
	if !isID(id) {
		return ErrNotFound
	}
	var status string
	err := p.pool.QueryRow(ctx, `WITH prior AS (SELECT status FROM changes WHERE id = $1),
		done AS (UPDATE changes SET status = 'done' WHERE id = $1 AND status = 'accepted' RETURNING id)
		SELECT status FROM prior`, id).Scan(&status)
	if err != nil {
		return mapErr(err)
	}
	switch ChangeStatus(status) {
	case ChangeAccepted, ChangeDone:
		return nil
	}
	return fmt.Errorf("%w: the change request is %s, not accepted", ErrConflict, status)
}

// ---- Builds ----

const buildCols = `id::text, project_id::text, kind, COALESCE(spec_id::text, ''), COALESCE(change_id::text, ''),
	attempt, status, stage, run_id, pr_number, pr_url, merged_sha, revision, cost_micros, error,
	started_at, finished_at, created_at, updated_at`

func scanBuild(row pgx.Row) (Build, error) {
	var b Build
	var kind, status, stage string
	err := row.Scan(&b.ID, &b.ProjectID, &kind, &b.SpecID, &b.ChangeID, &b.Attempt, &status, &stage,
		&b.RunID, &b.PRNumber, &b.PRURL, &b.MergedSHA, &b.Revision, &b.CostMicros, &b.Error,
		&b.StartedAt, &b.FinishedAt, &b.CreatedAt, &b.UpdatedAt)
	b.Kind, b.Status, b.Stage = BuildKind(kind), BuildStatus(status), BuildStage(stage)
	return b, mapErr(err)
}

func validKind(k BuildKind) bool {
	switch k {
	case BuildInitial, BuildChange, BuildFix:
		return true
	}
	return false
}

func validBuildStatus(s BuildStatus) bool {
	switch s {
	case BuildQueued, BuildRunning, BuildSucceeded, BuildFailed:
		return true
	}
	return false
}

func validStage(s BuildStage) bool {
	switch s {
	case StageRepo, StageApp, StageBuilder, StageRun, StagePullRequest, StageMerge, StageRelease, StageSmoke, StageDone:
		return true
	}
	return false
}

// checkBuild fills a new build's defaults (queued, at the repo stage, attempt
// 1) and refuses what is not a build.
func checkBuild(b *Build) error {
	if !validKind(b.Kind) {
		return fmt.Errorf("store: %q is no build kind", b.Kind)
	}
	if b.Status == "" {
		b.Status = BuildQueued
	}
	if b.Stage == "" {
		b.Stage = StageRepo
	}
	if b.Attempt <= 0 {
		b.Attempt = 1
	}
	if !validBuildStatus(b.Status) {
		return fmt.Errorf("store: %q is no build status", b.Status)
	}
	if !validStage(b.Stage) {
		return fmt.Errorf("store: %q is no build stage", b.Stage)
	}
	if !isID(b.ProjectID) || (b.SpecID != "" && !isID(b.SpecID)) || (b.ChangeID != "" && !isID(b.ChangeID)) {
		return ErrNotFound
	}
	return nil
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func insertBuild(ctx context.Context, q querier, b Build) (Build, error) {
	if err := checkBuild(&b); err != nil {
		return Build{}, err
	}
	return scanBuild(q.QueryRow(ctx, `INSERT INTO builds (id, project_id, kind, spec_id, change_id, attempt,
		status, stage, run_id, pr_number, pr_url, merged_sha, revision, cost_micros, error, started_at, finished_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
		RETURNING `+buildCols,
		newID(), b.ProjectID, string(b.Kind), nullID(b.SpecID), nullID(b.ChangeID), b.Attempt,
		string(b.Status), string(b.Stage), b.RunID, b.PRNumber, b.PRURL, b.MergedSHA, b.Revision,
		b.CostMicros, b.Error, b.StartedAt, b.FinishedAt))
}

// CreateBuild keeps a new build, queued at the repo stage on attempt 1 unless
// it says otherwise. A project with a build queued or running is ErrConflict:
// the database's own index refuses it, so two at once cannot both pass.
func (p *Postgres) CreateBuild(ctx context.Context, b Build) (Build, error) {
	return insertBuild(ctx, p.pool, b)
}

func (p *Postgres) Build(ctx context.Context, id string) (Build, error) {
	if !isID(id) {
		return Build{}, ErrNotFound
	}
	return scanBuild(p.pool.QueryRow(ctx, "SELECT "+buildCols+" FROM builds WHERE id = $1", id))
}

// BuildsOf is the project's builds, newest first.
func (p *Postgres) BuildsOf(ctx context.Context, projectID string) ([]Build, error) {
	if !isID(projectID) {
		return []Build{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+buildCols+" FROM builds WHERE project_id = $1 ORDER BY created_at DESC, id DESC", projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Build{}
	for rows.Next() {
		b, err := scanBuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (p *Postgres) ActiveBuild(ctx context.Context, projectID string) (Build, error) {
	if !isID(projectID) {
		return Build{}, ErrNotFound
	}
	return scanBuild(p.pool.QueryRow(ctx, "SELECT "+buildCols+" FROM builds WHERE project_id = $1 AND status IN ('queued', 'running') LIMIT 1", projectID))
}

// ClaimBuild takes, in the one statement that picks it, the oldest build that
// no live lease holds — queued with none, or running with its lease run out (a
// replica that stopped) — and sets it running (started_at too, the first
// time), leased to worker until lease from now. A row another claimer has
// picked is passed over (FOR UPDATE SKIP LOCKED), and a build once claimed
// holds a live lease, so claimers at once take different builds and a queued
// build is never claimed twice.
func (p *Postgres) ClaimBuild(ctx context.Context, worker string, lease time.Duration) (Build, bool, error) {
	if lease <= 0 {
		return Build{}, false, errors.New("store: a claim needs a lease")
	}
	if worker == "" {
		return Build{}, false, errors.New("store: a claim needs its worker's name")
	}
	b, err := scanBuild(p.pool.QueryRow(ctx, `UPDATE builds SET status = 'running', lease_owner = $1,
		lease_for = $2::bigint * interval '1 microsecond',
		lease_until = clock_timestamp() + $2::bigint * interval '1 microsecond',
		started_at = COALESCE(started_at, clock_timestamp()), updated_at = clock_timestamp()
		WHERE id = (
			SELECT id FROM builds
			WHERE status IN ('queued', 'running')
			  AND (lease_until IS NULL OR lease_until < clock_timestamp())
			ORDER BY created_at, id
			LIMIT 1
			FOR UPDATE SKIP LOCKED)
		RETURNING `+buildCols, worker, lease.Microseconds()))
	if errors.Is(err, ErrNotFound) {
		return Build{}, false, nil
	}
	if err != nil {
		return Build{}, false, err
	}
	return b, true, nil
}

// ErrLeaseLost is an update of a build whose lease another worker holds now:
// the caller's lease ran out and another replica claimed the build. It is
// ErrConflict.
var ErrLeaseLost = fmt.Errorf("%w: the build's lease is another worker's", ErrConflict)

type leaseHolderKey struct{}

// WithLeaseHolder is ctx naming the worker that claimed a build. UpdateBuild
// and FinishBuildAndQueue made with it fence: they write the build, and renew
// its lease, only while its lease is still that worker's, and are otherwise
// ErrLeaseLost, writing nothing. Made without it they do not fence: they write
// whoever holds the lease (the Store interface's UpdateBuild has no worker to
// check).
func WithLeaseHolder(ctx context.Context, worker string) context.Context {
	return context.WithValue(ctx, leaseHolderKey{}, worker)
}

// LeaseHolder is the worker WithLeaseHolder named, or "".
func LeaseHolder(ctx context.Context) string {
	w, _ := ctx.Value(leaseHolderKey{}).(string)
	return w
}

type execQuerier interface {
	querier
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// UpdateBuild writes everything of the build but its ID, project, kind and
// creation, and renews its lease for as long as its claim gave while it runs
// (a build no longer running holds none). With WithLeaseHolder it fences;
// without, it does not.
func (p *Postgres) UpdateBuild(ctx context.Context, b Build) error {
	return updateBuild(ctx, p.pool, b, LeaseHolder(ctx))
}

func updateBuild(ctx context.Context, q execQuerier, b Build, holder string) error {
	if !isID(b.ID) {
		return ErrNotFound
	}
	if b.Attempt <= 0 {
		b.Attempt = 1
	}
	if !validBuildStatus(b.Status) {
		return fmt.Errorf("store: %q is no build status", b.Status)
	}
	if !validStage(b.Stage) {
		return fmt.Errorf("store: %q is no build stage", b.Stage)
	}
	if (b.SpecID != "" && !isID(b.SpecID)) || (b.ChangeID != "" && !isID(b.ChangeID)) {
		return ErrNotFound
	}
	tag, err := q.Exec(ctx, `UPDATE builds SET spec_id = $2, change_id = $3, attempt = $4, status = $5,
		stage = $6, run_id = $7, pr_number = $8, pr_url = $9, merged_sha = $10, revision = $11,
		cost_micros = $12, error = $13, started_at = $14, finished_at = $15,
		lease_until = CASE WHEN $5 = 'running' THEN clock_timestamp() + lease_for END,
		updated_at = clock_timestamp()
		WHERE id = $1 AND ($16::text = '' OR lease_owner = $16::text)`,
		b.ID, nullID(b.SpecID), nullID(b.ChangeID), b.Attempt, string(b.Status), string(b.Stage), b.RunID,
		b.PRNumber, b.PRURL, b.MergedSHA, b.Revision, b.CostMicros, b.Error, b.StartedAt, b.FinishedAt, holder)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		var owner string
		if err := q.QueryRow(ctx, "SELECT lease_owner FROM builds WHERE id = $1", b.ID).Scan(&owner); err != nil {
			return mapErr(err)
		}
		return ErrLeaseLost
	}
	return nil
}

// FinishBuildAndQueue writes finished, a build ending (succeeded or failed),
// and makes next, another build of its project (a fix, queued), in one
// transaction: a crash between the two never loses the fix. next's project
// is finished's where it names none. With WithLeaseHolder it fences as
// UpdateBuild does. It returns the build made.
func (p *Postgres) FinishBuildAndQueue(ctx context.Context, finished Build, next Build) (Build, error) {
	if finished.Status != BuildSucceeded && finished.Status != BuildFailed {
		return Build{}, fmt.Errorf("store: a build finished has succeeded or failed, not %q", finished.Status)
	}
	if !isID(finished.ID) {
		return Build{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Build{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id::text FROM builds WHERE id = $1 FOR UPDATE", finished.ID).Scan(&projectID); err != nil {
		return Build{}, mapErr(err)
	}
	switch next.ProjectID {
	case "":
		next.ProjectID = projectID
	case projectID:
	default:
		return Build{}, errors.New("store: the build queued after another is of another project")
	}
	if err := updateBuild(ctx, tx, finished, LeaseHolder(ctx)); err != nil {
		return Build{}, err
	}
	made, err := insertBuild(ctx, tx, next)
	if err != nil {
		return Build{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Build{}, mapErr(err)
	}
	return made, nil
}

func (p *Postgres) AddBuildEvent(ctx context.Context, buildID string, stage BuildStage, message string) error {
	if !isID(buildID) {
		return ErrNotFound
	}
	_, err := p.pool.Exec(ctx, "INSERT INTO build_events (build_id, stage, message) VALUES ($1, $2, $3)", buildID, string(stage), message)
	return mapErr(err)
}

// BuildEvents is the build's events after afterID, oldest first, at most
// MaxBuildEvents of them.
func (p *Postgres) BuildEvents(ctx context.Context, buildID string, afterID int64) ([]BuildEvent, error) {
	if !isID(buildID) {
		return []BuildEvent{}, nil
	}
	rows, err := p.pool.Query(ctx, `SELECT id, build_id::text, at, stage, message FROM build_events
		WHERE build_id = $1 AND id > $2 ORDER BY id LIMIT $3`, buildID, afterID, MaxBuildEvents)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BuildEvent{}
	for rows.Next() {
		var e BuildEvent
		var stage string
		if err := rows.Scan(&e.ID, &e.BuildID, &e.At, &stage, &e.Message); err != nil {
			return nil, err
		}
		e.Stage = BuildStage(stage)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- Accepting and queueing together ----

// QueueSpecBuild is the customer's Build it in one transaction: the spec
// accepted (ErrConflict unless it is its project's newest proposed), its
// initial build queued (ErrConflict while another is queued or running), and
// the project moved to building.
func (p *Postgres) QueueSpecBuild(ctx context.Context, specID string) (Spec, Build, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Spec{}, Build{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	s, err := acceptSpec(ctx, tx, specID)
	if err != nil {
		return Spec{}, Build{}, err
	}
	b, err := insertBuild(ctx, tx, Build{ProjectID: s.ProjectID, Kind: BuildInitial, SpecID: s.ID})
	if err != nil {
		return Spec{}, Build{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET status = 'building', error = '', updated_at = clock_timestamp()
		WHERE id = $1`, s.ProjectID); err != nil {
		return Spec{}, Build{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Spec{}, Build{}, mapErr(err)
	}
	return s, b, nil
}

// QueueChangeBuild is the customer's accepting a change request, as
// QueueSpecBuild: the change accepted, its build queued, the project changing.
func (p *Postgres) QueueChangeBuild(ctx context.Context, changeID string) (ChangeRequest, Build, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ChangeRequest{}, Build{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	c, err := acceptChange(ctx, tx, changeID)
	if err != nil {
		return ChangeRequest{}, Build{}, err
	}
	b, err := insertBuild(ctx, tx, Build{ProjectID: c.ProjectID, Kind: BuildChange, ChangeID: c.ID})
	if err != nil {
		return ChangeRequest{}, Build{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET status = 'changing', error = '', updated_at = clock_timestamp()
		WHERE id = $1`, c.ProjectID); err != nil {
		return ChangeRequest{}, Build{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ChangeRequest{}, Build{}, mapErr(err)
	}
	return c, b, nil
}
