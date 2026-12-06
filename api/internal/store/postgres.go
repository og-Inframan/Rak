package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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

	"github.com/og-inframan/rak/api/internal/plans"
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

var projectCols = `id::text, user_id::text, name, slug, status, repo_full_name, app_id,
	builder_app_id, builder_service_id, steps_service_id, applied_shape, live_url, error, created_at, updated_at, backend, ` +
	projectAppsCol("projects")

// projectAppsCol is the apps of the projects row named table besides its main
// one, from apps (0029), in the order they are shown, as the jsonb list
// readApps reads.
func projectAppsCol(table string) string {
	return `coalesce((SELECT jsonb_agg(jsonb_build_object('name', a.name, 'title', a.title, 'for', a.for_whom, 'url', a.url)
		ORDER BY a.position, a.created_at) FROM apps a WHERE a.project_id = ` + table + `.id AND a.name <> ''), '[]'::jsonb)`
}

func scanProject(row pgx.Row) (Project, error) {
	var pr Project
	var status, backend string
	var apps []byte
	err := row.Scan(&pr.ID, &pr.UserID, &pr.Name, &pr.Slug, &status, &pr.RepoFullName, &pr.AppID,
		&pr.BuilderAppID, &pr.BuilderServiceID, &pr.StepsServiceID, &pr.AppliedShape, &pr.LiveURL, &pr.Error,
		&pr.CreatedAt, &pr.UpdatedAt, &backend, &apps)
	if err != nil {
		return Project{}, mapErr(err)
	}
	pr.Status, pr.Backend = ProjectStatus(status), Backend(backend)
	if pr.Apps, err = readApps(apps, "a project"); err != nil {
		return Project{}, err
	}
	return pr, nil
}

// readApps reads a jsonb list of apps; none for NULL or [].
func readApps(raw []byte, of string) ([]App, error) {
	apps := []App{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &apps); err != nil {
			return nil, fmt.Errorf("store: %s's apps could not be read: %w", of, err)
		}
	}
	return apps, nil
}

// appsJSON is apps as jsonb, [] for none.
func appsJSON(apps []App) (string, error) {
	if apps == nil {
		apps = []App{}
	}
	raw, err := json.Marshal(apps)
	return string(raw), err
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
		pr, err := p.insertProject(ctx, userID, name, NewSlug(base), max)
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
		// The account's apps, a project's main app among them: a plan's
		// limit counts apps, and a new project is one more.
		n, err := appsOfUser(ctx, tx, userID)
		if err != nil {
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

// ProjectBySlug is the project of a slug.
func (p *Postgres) ProjectBySlug(ctx context.Context, slug string) (Project, error) {
	if slug == "" {
		return Project{}, ErrNotFound
	}
	return scanProject(p.pool.QueryRow(ctx, "SELECT "+projectCols+" FROM projects WHERE slug = $1", slug))
}

// SetProjectBackend writes the project's backend alone.
func (p *Postgres) SetProjectBackend(ctx context.Context, projectID string, b Backend) error {
	if !isID(projectID) {
		return ErrNotFound
	}
	if !b.Valid() {
		return fmt.Errorf("store: %q is no backend", b)
	}
	tag, err := p.pool.Exec(ctx, `UPDATE projects SET backend = $2, updated_at = clock_timestamp()
		WHERE id = $1 AND backend <> $2`, projectID, string(b))
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		// The backend it has already, or no project.
		var one int
		return mapErr(p.pool.QueryRow(ctx, "SELECT 1 FROM projects WHERE id = $1", projectID).Scan(&one))
	}
	return nil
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
	if _, ok := plans.ParseShape(pr.AppliedShape); !ok && pr.AppliedShape != "" {
		return fmt.Errorf("store: %q is no shape", pr.AppliedShape)
	}
	tag, err := p.pool.Exec(ctx, `UPDATE projects SET status = $2, repo_full_name = $3, app_id = $4,
		builder_app_id = $5, builder_service_id = $6, live_url = $7, error = $8, steps_service_id = $9,
		applied_shape = $10, updated_at = clock_timestamp()
		WHERE id = $1`,
		pr.ID, string(pr.Status), pr.RepoFullName, pr.AppID, pr.BuilderAppID, pr.BuilderServiceID, pr.LiveURL, pr.Error,
		pr.StepsServiceID, pr.AppliedShape)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RenameProjectSlug names the project from its plan while it has no
// repository. The slug is made as createProject makes one, SlugBase of the
// name, a hyphen and a random suffix, another suffix where a project has
// it; one already of the name's base is kept. The update is conditional on
// the project having no repository, so one given its repository meanwhile
// keeps its slug.
func (p *Postgres) RenameProjectSlug(ctx context.Context, projectID, name string) (Project, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return Project{}, errors.New("store: a project needs a name")
	}
	pr, err := p.Project(ctx, projectID)
	if err != nil {
		return Project{}, err
	}
	if pr.RepoFullName != "" {
		return Project{}, fmt.Errorf("%w: the project has its repository, %s, and keeps its slug", ErrConflict, pr.RepoFullName)
	}
	base := SlugBase(name)
	for attempt := 0; ; attempt++ {
		slug := pr.Slug
		if !SlugHasBase(slug, base) {
			slug = NewSlug(base)
		}
		got, err := scanProject(p.pool.QueryRow(ctx, `UPDATE projects SET name = $2, slug = $3, updated_at = clock_timestamp()
			WHERE id = $1 AND repo_full_name = '' RETURNING `+projectCols, projectID, name, slug))
		if errors.Is(err, ErrNotFound) {
			// Given its repository (or deleted) since it was read.
			now, rerr := p.Project(ctx, projectID)
			if rerr != nil {
				return Project{}, rerr
			}
			return Project{}, fmt.Errorf("%w: the project has its repository, %s, and keeps its slug", ErrConflict, now.RepoFullName)
		}
		if err == nil || !errors.Is(err, ErrConflict) || attempt >= 7 {
			return got, err
		}
		// Another project has the slug: another suffix.
	}
}

// ---- Conversations ----

const conversationCols = "id, project_id::text, created_at, ended_at, planner"

func scanConversation(row pgx.Row) (Conversation, error) {
	var c Conversation
	err := row.Scan(&c.ID, &c.ProjectID, &c.CreatedAt, &c.EndedAt, &c.Planner)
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
		p.repo_full_name, p.app_id, p.builder_app_id, p.builder_service_id, p.steps_service_id, p.applied_shape,
		p.live_url, p.error, p.created_at, p.updated_at, p.backend, `+projectAppsCol("p")+`
		FROM conversations c JOIN projects p ON p.id = c.project_id WHERE c.id = $1`, conversationID))
}

// ---- Messages ----

// messageCols reads a message as every read but DesignHTML gives it: a
// design card's data without its HTML, and has_html saying whether it has
// any.
const messageCols = `id, project_id::text, role, kind, text,
	CASE WHEN kind = 'design' AND data IS NOT NULL
		THEN (data - 'html') || jsonb_build_object('has_html', COALESCE(data->>'html', '') <> '')
		ELSE data END AS data,
	created_at, replaced_at, COALESCE(replaced_by, 0), via_whatsapp`

// inTranscript is the condition of a message still in the transcript: one
// no retry replaced (retries.go).
const inTranscript = "replaced_at IS NULL"

func scanMessage(row pgx.Row) (Message, error) {
	var m Message
	var role, kind string
	var data []byte
	err := row.Scan(&m.ID, &m.ProjectID, &role, &kind, &m.Text, &data, &m.CreatedAt, &m.ReplacedAt, &m.ReplacedBy, &m.ViaWhatsApp)
	m.Role, m.Kind = MessageRole(role), MessageKind(kind)
	if len(data) > 0 {
		m.Data = json.RawMessage(data)
	}
	return m, mapErr(err)
}

func validRole(r MessageRole) bool {
	switch r {
	case RoleUser, RoleAssistant, RoleTool, RoleSystem:
		return true
	}
	return false
}

// checkMessage fills a message's kind ("" is text) and refuses one whose
// kind, role and data do not go together: words carry no data, the
// planner's cards are the assistant's and the customer's replies the user's,
// and a card's data is a JSON object that reads as its card.
func checkMessage(m *Message) error {
	if !validRole(m.Role) {
		return fmt.Errorf("store: %q is no message role", m.Role)
	}
	if m.Kind == "" {
		m.Kind = KindText
	}
	var card any
	var role MessageRole
	switch m.Kind {
	case KindText:
		if data := bytes.TrimSpace(m.Data); len(data) > 0 && string(data) != "null" {
			// The customer's words may carry images (images.go), and nothing
			// else.
			if m.Role != RoleUser {
				return errors.New("store: a text message carries no data")
			}
			if err := checkMessageImages(data); err != nil {
				return err
			}
			m.Data = json.RawMessage(data)
			return nil
		}
		m.Data = nil
		return nil
	case KindQuestions:
		card, role = &QuestionsCard{}, RoleAssistant
	case KindPalettes:
		card, role = &PalettesCard{}, RoleAssistant
	case KindDesign:
		card, role = &DesignCard{}, RoleAssistant
	case KindAnswers:
		card, role = &AnswersCard{}, RoleUser
	case KindChoice:
		card, role = &ChoiceCard{}, RoleUser
	case KindNotice:
		card, role = &NoticeCard{}, RoleAssistant
	case KindReference:
		card, role = &ReferenceCard{}, RoleUser
	default:
		return fmt.Errorf("store: %q is no message kind", m.Kind)
	}
	if m.Role != role {
		return fmt.Errorf("store: a %s message is the %s's, not the %s's", m.Kind, role, m.Role)
	}
	data := bytes.TrimSpace(m.Data)
	if len(data) == 0 || data[0] != '{' || json.Unmarshal(data, card) != nil {
		return fmt.Errorf("store: a %s message's data is not its card", m.Kind)
	}
	m.Data = json.RawMessage(data)
	return nil
}

// nullJSON is an optional jsonb column's value.
func nullJSON(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

// AddMessage keeps a message of the project's transcript; its ID and time are
// the store's. It is returned as Messages reads it: a design's HTML left out.
// A customer's message keeps whether it was sent on WhatsApp.
func (p *Postgres) AddMessage(ctx context.Context, m Message) (Message, error) {
	if !isID(m.ProjectID) {
		return Message{}, ErrNotFound
	}
	if err := checkMessage(&m); err != nil {
		return Message{}, err
	}
	if m.ViaWhatsApp && m.Role != RoleUser {
		return Message{}, errors.New("store: only the customer's message is sent on WhatsApp")
	}
	return scanMessage(p.pool.QueryRow(ctx, `INSERT INTO messages (project_id, user_id, role, kind, text, data, via_whatsapp)
		SELECT id, user_id, $2, $3, $4, $5::jsonb, $6 FROM projects WHERE id = $1 RETURNING `+messageCols,
		m.ProjectID, string(m.Role), string(m.Kind), m.Text, nullJSON(m.Data), m.ViaWhatsApp))
}

// Messages is the project's transcript, oldest first: all of it with limit 0,
// else its newest limit messages. A message a retry replaced is left out.
func (p *Postgres) Messages(ctx context.Context, projectID string, limit int) ([]Message, error) {
	return p.messages(ctx, projectID, limit, true)
}

// messages is the project's messages, oldest first, its newest limit (0 is
// all); only those still in the transcript where transcript says so.
func (p *Postgres) messages(ctx context.Context, projectID string, limit int, transcript bool) ([]Message, error) {
	if !isID(projectID) {
		return []Message{}, nil
	}
	where := "project_id = $1"
	if transcript {
		where += " AND " + inTranscript
	}
	var rows pgx.Rows
	var err error
	if limit > 0 {
		rows, err = p.pool.Query(ctx, `SELECT * FROM (SELECT `+messageCols+` FROM messages
			WHERE `+where+` ORDER BY id DESC LIMIT $2) newest ORDER BY id`, projectID, limit)
	} else {
		rows, err = p.pool.Query(ctx, "SELECT "+messageCols+" FROM messages WHERE "+where+" ORDER BY id", projectID)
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
// sent: what the web API's hourly limit counts across replicas. A retry the
// customer asked for (retries.go) counts as a message; an admin's does not.
func (p *Postgres) CustomerMessagesSince(ctx context.Context, userID string, since time.Time) (int, time.Time, error) {
	if !isID(userID) {
		return 0, time.Time{}, nil
	}
	var n int
	var oldest *time.Time
	err := p.pool.QueryRow(ctx, `SELECT count(*), min(at) FROM (
			SELECT created_at AS at FROM messages WHERE user_id = $1 AND role = 'user' AND created_at > $2
			UNION ALL
			SELECT started_at FROM chat_retries WHERE user_id = $1 AND NOT by_admin AND started_at > $2
		) sent`, userID, since).Scan(&n, &oldest)
	if err != nil {
		return 0, time.Time{}, err
	}
	if oldest == nil {
		return n, time.Time{}, nil
	}
	return n, *oldest, nil
}

// ---- Specs ----

// specCols reads a spec as every read but Spec gives it: its design's HTML
// left out; specColsWithHTML keeps it.
const (
	specColsHead = "id::text, project_id::text, version, kind, title, summary, markdown, steps, palette, "
	specColsTail = ", status, created_at, built_steps_cap, apps, logos"
	specCols     = specColsHead + `CASE WHEN design IS NULL THEN NULL
		ELSE (design - 'html') || jsonb_build_object('has_html', COALESCE(design->>'html', '') <> '') END` + specColsTail
	specColsWithHTML = specColsHead + `CASE WHEN design IS NULL THEN NULL
		ELSE design || jsonb_build_object('has_html', COALESCE(design->>'html', '') <> '') END` + specColsTail
)

func scanSpec(row pgx.Row) (Spec, error) {
	var s Spec
	var status, kind string
	var steps, palette, design, apps, logos []byte
	err := row.Scan(&s.ID, &s.ProjectID, &s.Version, &kind, &s.Title, &s.Summary, &s.Markdown, &steps, &palette, &design,
		&status, &s.CreatedAt, &s.BuiltStepsCap, &apps, &logos)
	if err != nil {
		return Spec{}, mapErr(err)
	}
	if s.Apps, err = readApps(apps, "a spec"); err != nil {
		return Spec{}, err
	}
	s.Logos = []AppLogo{}
	if len(logos) > 0 {
		if err := json.Unmarshal(logos, &s.Logos); err != nil {
			return Spec{}, fmt.Errorf("store: a spec's logos could not be read: %w", err)
		}
	}
	s.Kind = SpecKind(kind).OrDefault()
	s.Status = SpecStatus(status)
	s.Steps = []Step{}
	if len(steps) > 0 {
		if err := json.Unmarshal(steps, &s.Steps); err != nil {
			return Spec{}, fmt.Errorf("store: a spec's steps could not be read: %w", err)
		}
	}
	if len(palette) > 0 {
		s.Palette = &Palette{}
		if err := json.Unmarshal(palette, s.Palette); err != nil {
			return Spec{}, fmt.Errorf("store: a spec's palette could not be read: %w", err)
		}
	}
	if len(design) > 0 {
		s.Design = &ChosenDesign{}
		if err := json.Unmarshal(design, s.Design); err != nil {
			return Spec{}, fmt.Errorf("store: a spec's design could not be read: %w", err)
		}
	}
	return s, nil
}

// lockProject takes the project's row for the transaction: what proposes and
// accepts its specs and changes, and queues its builds, goes one at a time.
func lockProject(ctx context.Context, tx pgx.Tx, projectID string) (ProjectStatus, error) {
	var status string
	err := tx.QueryRow(ctx, "SELECT status FROM projects WHERE id = $1 FOR UPDATE", projectID).Scan(&status)
	return ProjectStatus(status), mapErr(err)
}

// ProposeSpec keeps the planner's spec, its kind and the steps it is built
// in, as the project's newest, supersedes the one proposed before it, and
// moves a chatting (or failed) project to spec_proposed.
func (p *Postgres) ProposeSpec(ctx context.Context, projectID string, kind SpecKind, title, summary, markdown string, steps []Step) (Spec, error) {
	if !isID(projectID) {
		return Spec{}, ErrNotFound
	}
	if kind = kind.OrDefault(); !kind.Valid() {
		return Spec{}, fmt.Errorf("store: %q is no kind of spec", kind)
	}
	if steps == nil {
		steps = []Step{}
	}
	stepsJSON, err := json.Marshal(steps)
	if err != nil {
		return Spec{}, err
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
	s, err := scanSpec(tx.QueryRow(ctx, `INSERT INTO specs (id, project_id, version, title, summary, markdown, steps, kind, status)
		SELECT $1, $2, COALESCE(MAX(version), 0) + 1, $3, $4, $5, $6::jsonb, $7, 'proposed' FROM specs WHERE project_id = $2
		RETURNING `+specCols, newID(), projectID, title, summary, markdown, string(stepsJSON), string(kind)))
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

// Spec is a spec, its design's HTML included: what the orchestrator commits.
func (p *Postgres) Spec(ctx context.Context, id string) (Spec, error) {
	if !isID(id) {
		return Spec{}, ErrNotFound
	}
	return scanSpec(p.pool.QueryRow(ctx, "SELECT "+specColsWithHTML+" FROM specs WHERE id = $1", id))
}

// LatestSpec is the project's spec of the highest version, whatever its
// status, its design's HTML left out.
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
	s, err := newestProposedSpec(ctx, tx, id)
	if err != nil {
		return Spec{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE specs SET status = 'accepted' WHERE id = $1", id); err != nil {
		return Spec{}, err
	}
	s.Status = SpecAccepted
	if err := mergeProjectApps(ctx, tx, s.ProjectID, s.Apps); err != nil {
		return Spec{}, err
	}
	return s, nil
}

// mergeProjectApps adds apps accepted to the project's (MergeApps), in tx
// with the project's row taken: each a row of apps, a new one after the
// project's others, one of a name the project has renamed in its place.
func mergeProjectApps(ctx context.Context, tx pgx.Tx, projectID string, more []App) error {
	if len(more) == 0 {
		return nil
	}
	have, err := projectApps(ctx, tx, projectID)
	if err != nil {
		return err
	}
	for i, a := range MergeApps(have, more) {
		if _, err := tx.Exec(ctx, `INSERT INTO apps (project_id, name, title, for_whom, position)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (project_id, name) DO UPDATE SET title = EXCLUDED.title, for_whom = EXCLUDED.for_whom,
				position = EXCLUDED.position`, projectID, a.Name, a.Title, a.For, i+1); err != nil {
			return mapErr(err)
		}
	}
	_, err = tx.Exec(ctx, "UPDATE projects SET updated_at = clock_timestamp() WHERE id = $1", projectID)
	return err
}

// projectApps are the project's apps besides its main one, in their order.
func projectApps(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, projectID string) ([]App, error) {
	rows, err := q.Query(ctx, `SELECT name, title, for_whom, url FROM apps
		WHERE project_id = $1 AND name <> '' ORDER BY position, created_at`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	apps := []App{}
	for rows.Next() {
		var a App
		if err := rows.Scan(&a.Name, &a.Title, &a.For, &a.URL); err != nil {
			return nil, err
		}
		apps = append(apps, a)
	}
	return apps, rows.Err()
}

// appsOfUser is how many apps the customer's projects have, each project's
// main app among them: what a plan's limit counts (plans.Plan.MaxApps).
func appsOfUser(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, userID string) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM apps a JOIN projects p ON p.id = a.project_id
		WHERE p.user_id = $1`, userID).Scan(&n)
	return n, err
}

// SetSpecApps sets the apps of a spec proposed and its project's newest:
// ErrConflict for one accepted or superseded.
func (p *Postgres) SetSpecApps(ctx context.Context, specID string, apps []App) (Spec, error) {
	if !isID(specID) {
		return Spec{}, ErrNotFound
	}
	raw, err := appsJSON(apps)
	if err != nil {
		return Spec{}, err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Spec{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := newestProposedSpec(ctx, tx, specID); err != nil {
		return Spec{}, err
	}
	s, err := scanSpec(tx.QueryRow(ctx, "UPDATE specs SET apps = $2::jsonb WHERE id = $1 RETURNING "+specCols, specID, raw))
	if err != nil {
		return Spec{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Spec{}, mapErr(err)
	}
	return s, nil
}

// SetSpecLogos sets the logos of a spec proposed and its project's newest:
// ErrConflict for another.
func (p *Postgres) SetSpecLogos(ctx context.Context, specID string, logos []AppLogo) (Spec, error) {
	if !isID(specID) {
		return Spec{}, ErrNotFound
	}
	if logos == nil {
		logos = []AppLogo{}
	}
	raw, err := json.Marshal(logos)
	if err != nil {
		return Spec{}, err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Spec{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := newestProposedSpec(ctx, tx, specID); err != nil {
		return Spec{}, err
	}
	s, err := scanSpec(tx.QueryRow(ctx, "UPDATE specs SET logos = $2::jsonb WHERE id = $1 RETURNING "+specCols, specID, string(raw)))
	if err != nil {
		return Spec{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Spec{}, mapErr(err)
	}
	return s, nil
}

// SetProjectAppURLs sets the address of each of the project's apps named
// in urls (name → https URL), leaving the others as they are; a name the
// project has no app of is passed over.
func (p *Postgres) SetProjectAppURLs(ctx context.Context, projectID string, urls map[string]string) (Project, error) {
	if !isID(projectID) {
		return Project{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var one int
	if err := tx.QueryRow(ctx, "SELECT 1 FROM projects WHERE id = $1 FOR UPDATE", projectID).Scan(&one); err != nil {
		return Project{}, mapErr(err)
	}
	changed := false
	for name, u := range urls {
		if name == "" {
			continue // the main app's address is the project's live_url
		}
		tag, err := tx.Exec(ctx, `UPDATE apps SET url = $3 WHERE project_id = $1 AND name = $2 AND url <> $3`, projectID, name, u)
		if err != nil {
			return Project{}, mapErr(err)
		}
		changed = changed || tag.RowsAffected() > 0
	}
	if changed {
		if _, err := tx.Exec(ctx, "UPDATE projects SET updated_at = clock_timestamp() WHERE id = $1", projectID); err != nil {
			return Project{}, err
		}
	}
	pr, err := scanProject(tx.QueryRow(ctx, "SELECT "+projectCols+" FROM projects WHERE id = $1", projectID))
	if err != nil {
		return Project{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Project{}, mapErr(err)
	}
	return pr, nil
}

// newestProposedSpec is the spec, in tx, with its project's row taken;
// ErrConflict where it is not its project's newest, or not proposed.
func newestProposedSpec(ctx context.Context, tx pgx.Tx, id string) (Spec, error) {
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
	return s, nil
}

// ---- Change requests ----

const changeCols = `id::text, project_id::text, title, description, steps, status, COALESCE(amends::text, ''), created_at,
	replaced_from, replaced_at, accepted_at, apps, bug_report, COALESCE(investigation_id::text, ''), undone_from, undone_at`

func scanChange(row pgx.Row) (ChangeRequest, error) {
	var c ChangeRequest
	var status string
	var steps, apps []byte
	err := row.Scan(&c.ID, &c.ProjectID, &c.Title, &c.Description, &steps, &status, &c.Amends, &c.CreatedAt,
		&c.Replaced.From, &c.Replaced.At, &c.AcceptedAt, &apps, &c.BugReport, &c.InvestigationID, &c.UndoneFrom, &c.UndoneAt)
	if err != nil {
		return ChangeRequest{}, mapErr(err)
	}
	if c.Apps, err = readApps(apps, "a change"); err != nil {
		return ChangeRequest{}, err
	}
	c.Status = ChangeStatus(status)
	var kept []ChangeStep
	if len(steps) > 0 {
		if err := json.Unmarshal(steps, &kept); err != nil {
			return ChangeRequest{}, fmt.Errorf("store: a change's steps could not be read: %w", err)
		}
	}
	c.Steps = readChangeSteps(kept, c.Description)
	return c, nil
}

// changeBuildsOf is every build of change id: its change builds and their
// fixes, and a steps build that took it as its task.
func changeBuildsOf(ctx context.Context, q db, id string) ([]Build, error) {
	rows, err := q.Query(ctx, "SELECT "+buildCols+` FROM builds WHERE change_id = $1 OR task_change_id = $1
		ORDER BY created_at, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Build
	for rows.Next() {
		b, err := scanBuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// readChange is the change sql reads (returns), with its progress, read
// from its builds.
func readChange(ctx context.Context, q db, sql string, args ...any) (ChangeRequest, error) {
	c, err := scanChange(q.QueryRow(ctx, sql, args...))
	if err != nil {
		return ChangeRequest{}, err
	}
	bs, err := changeBuildsOf(ctx, q, c.ID)
	if err != nil {
		return ChangeRequest{}, err
	}
	c.Progress, c.StepNow = ChangeProgress(c, bs)
	return c, nil
}

// ProposeChange keeps the planner's change request, of one step, as the
// project's newest and supersedes the one proposed before it.
func (p *Postgres) ProposeChange(ctx context.Context, projectID, description string) (ChangeRequest, error) {
	return p.ProposeChangePlan(ctx, projectID, ChangePlan{Description: description})
}

// ProposeChangePlan keeps the planner's plan as the project's newest change
// and supersedes the one proposed before it. A plan of no steps is one step,
// its description the change's.
func (p *Postgres) ProposeChangePlan(ctx context.Context, projectID string, plan ChangePlan) (ChangeRequest, error) {
	if !isID(projectID) || (plan.Amends != "" && !isID(plan.Amends)) || (plan.InvestigationID != "" && !isID(plan.InvestigationID)) {
		return ChangeRequest{}, ErrNotFound
	}
	plan = plan.Clean()
	if why := plan.Problem(); why != "" {
		return ChangeRequest{}, fmt.Errorf("store: %s", why)
	}
	steps := plan.Steps
	if steps == nil {
		steps = []ChangeStep{}
	}
	stepsJSON, err := json.Marshal(steps)
	if err != nil {
		return ChangeRequest{}, err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ChangeRequest{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return ChangeRequest{}, err
	}
	if plan.Amends != "" {
		var of string
		if err := tx.QueryRow(ctx, "SELECT project_id::text FROM changes WHERE id = $1", plan.Amends).Scan(&of); err != nil {
			return ChangeRequest{}, mapErr(err)
		}
		if of != projectID {
			return ChangeRequest{}, ErrNotFound
		}
	}
	if plan.InvestigationID != "" {
		var of string
		if err := tx.QueryRow(ctx, "SELECT project_id::text FROM investigations WHERE id = $1", plan.InvestigationID).Scan(&of); err != nil {
			return ChangeRequest{}, mapErr(err)
		}
		if of != projectID {
			return ChangeRequest{}, ErrNotFound
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE changes SET status = 'superseded' WHERE project_id = $1 AND status = 'proposed'", projectID); err != nil {
		return ChangeRequest{}, err
	}
	apps, err := appsJSON(plan.Apps)
	if err != nil {
		return ChangeRequest{}, err
	}
	c, err := scanChange(tx.QueryRow(ctx, `INSERT INTO changes (id, project_id, seq, title, description, steps, amends, status, apps, bug_report,
		investigation_id)
		SELECT $1, $2, COALESCE(MAX(seq), 0) + 1, $3, $4, $5::jsonb, $6, 'proposed', $7::jsonb, $8, $9 FROM changes WHERE project_id = $2
		RETURNING `+changeCols, newID(), projectID, plan.Title, plan.Description, string(stepsJSON), nullID(plan.Amends), apps, plan.BugReport,
		nullID(plan.InvestigationID)))
	if err != nil {
		return ChangeRequest{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ChangeRequest{}, mapErr(err)
	}
	c.Progress, c.StepNow = ChangeProgress(c, nil)
	return c, nil
}

func (p *Postgres) Change(ctx context.Context, id string) (ChangeRequest, error) {
	if !isID(id) {
		return ChangeRequest{}, ErrNotFound
	}
	return readChange(ctx, p.pool, "SELECT "+changeCols+" FROM changes WHERE id = $1", id)
}

// LatestChange is the project's newest change request, whatever its status.
func (p *Postgres) LatestChange(ctx context.Context, projectID string) (ChangeRequest, error) {
	if !isID(projectID) {
		return ChangeRequest{}, ErrNotFound
	}
	return readChange(ctx, p.pool, "SELECT "+changeCols+" FROM changes WHERE project_id = $1 ORDER BY seq DESC LIMIT 1", projectID)
}

// ChangesOf is the project's plans accepted, being built, done or failed,
// newest first, each with its progress: none proposed or superseded, and
// no amendment applied to its plan.
func (p *Postgres) ChangesOf(ctx context.Context, projectID string) ([]ChangeRequest, error) {
	if !isID(projectID) {
		return []ChangeRequest{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+changeCols+` FROM changes
		WHERE project_id = $1 AND status IN ('accepted', 'done', 'failed') AND amends IS NULL
		ORDER BY seq DESC`, projectID)
	if err != nil {
		return nil, err
	}
	var out []ChangeRequest
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	builds, err := p.BuildsOf(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Progress, out[i].StepNow = ChangeProgress(out[i], builds)
	}
	if out == nil {
		out = []ChangeRequest{}
	}
	return out, nil
}

func (p *Postgres) AcceptChange(ctx context.Context, id string) (ChangeRequest, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ChangeRequest{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	c, _, err := acceptChange(ctx, tx, id)
	if err != nil {
		return ChangeRequest{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ChangeRequest{}, mapErr(err)
	}
	return c, nil
}

// acceptChange accepts the project's newest change proposed, in tx, the
// project's row taken: an amendment of a plan being built (accepted, or
// failed) is applied to it (applyAmendment), and the plan returned, amended
// true; an amendment of any other is accepted as a plan of its own.
func acceptChange(ctx context.Context, tx pgx.Tx, id string) (c ChangeRequest, amended bool, err error) {
	if !isID(id) {
		return ChangeRequest{}, false, ErrNotFound
	}
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id::text FROM changes WHERE id = $1", id).Scan(&projectID); err != nil {
		return ChangeRequest{}, false, mapErr(err)
	}
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return ChangeRequest{}, false, err
	}
	var status string
	var seq, newest int
	if err := tx.QueryRow(ctx, "SELECT status, seq FROM changes WHERE id = $1", id).Scan(&status, &seq); err != nil {
		return ChangeRequest{}, false, mapErr(err)
	}
	if err := tx.QueryRow(ctx, "SELECT MAX(seq) FROM changes WHERE project_id = $1", projectID).Scan(&newest); err != nil {
		return ChangeRequest{}, false, err
	}
	if ChangeStatus(status) != ChangeProposed || seq != newest {
		return ChangeRequest{}, false, fmt.Errorf("%w: the change request is %s, and not the newest proposed", ErrConflict, status)
	}
	x, err := scanChange(tx.QueryRow(ctx, "SELECT "+changeCols+" FROM changes WHERE id = $1", id))
	if err != nil {
		return ChangeRequest{}, false, err
	}
	if x.Amends != "" {
		plan, err := readChange(ctx, tx, "SELECT "+changeCols+" FROM changes WHERE id = $1 FOR UPDATE", x.Amends)
		switch {
		case errors.Is(err, ErrNotFound):
		case err != nil:
			return ChangeRequest{}, false, err
		case plan.Status == ChangeAccepted || plan.Status == ChangeFailed:
			c, err := applyAmendment(ctx, tx, plan, x)
			if err == nil {
				err = mergeProjectApps(ctx, tx, projectID, x.Apps)
			}
			return c, true, err
		}
		// Its plan is built (or gone): the amendment is a plan of its own.
		if _, err := tx.Exec(ctx, "UPDATE changes SET amends = NULL WHERE id = $1", id); err != nil {
			return ChangeRequest{}, false, err
		}
	}
	c, err = readChange(ctx, tx, "UPDATE changes SET status = 'accepted', accepted_at = clock_timestamp() WHERE id = $1 RETURNING "+changeCols, id)
	if err == nil {
		err = mergeProjectApps(ctx, tx, projectID, c.Apps)
	}
	return c, false, err
}

// applyAmendment replaces plan's steps not started with amendment's
// (AmendedSteps), accepts a plan that failed again, and marks the amendment
// done, in tx.
func applyAmendment(ctx context.Context, tx pgx.Tx, plan, amendment ChangeRequest) (ChangeRequest, error) {
	steps, from, why := AmendedSteps(plan, plan.Progress, amendment)
	if why != "" {
		return ChangeRequest{}, fmt.Errorf("%w: %s", ErrPlanTooLong, why)
	}
	stepsJSON, err := json.Marshal(steps)
	if err != nil {
		return ChangeRequest{}, err
	}
	title := plan.Title
	if title == "" {
		title = amendment.Title
	}
	if _, err := tx.Exec(ctx, "UPDATE changes SET status = 'done', accepted_at = clock_timestamp() WHERE id = $1", amendment.ID); err != nil {
		return ChangeRequest{}, err
	}
	// The steps replaced are new words: what was written to test the old
	// ones, and their fix rounds, are set aside, and each is tested afresh.
	var replaced []string
	for k := from; k <= MaxChangeSteps; k++ {
		replaced = append(replaced, stepChecks(CheckSubjectOfChange(plan.ID, k))...)
	}
	if err := setAsideChecks(ctx, tx, plan.ProjectID, "replaced", nil, replaced...); err != nil {
		return ChangeRequest{}, err
	}
	return readChange(ctx, tx, `UPDATE changes SET steps = $2::jsonb, title = $3, status = 'accepted',
		replaced_from = $4, replaced_at = clock_timestamp() WHERE id = $1 RETURNING `+changeCols,
		plan.ID, string(stepsJSON), title, from)
}

// MarkChangeDone marks an accepted change request done; one done already is
// left as it is, and any other is ErrConflict.
func (p *Postgres) MarkChangeDone(ctx context.Context, id string) error {
	return p.markChange(ctx, id, ChangeDone)
}

// MarkChangeFailed marks an accepted plan failed; one failed already is left
// as it is, and any other is ErrConflict.
func (p *Postgres) MarkChangeFailed(ctx context.Context, id string) error {
	return p.markChange(ctx, id, ChangeFailed)
}

func (p *Postgres) markChange(ctx context.Context, id string, to ChangeStatus) error {
	if !isID(id) {
		return ErrNotFound
	}
	var status string
	err := p.pool.QueryRow(ctx, `WITH prior AS (SELECT status FROM changes WHERE id = $1),
		marked AS (UPDATE changes SET status = $2 WHERE id = $1 AND status = 'accepted' RETURNING id)
		SELECT status FROM prior`, id, string(to)).Scan(&status)
	if err != nil {
		return mapErr(err)
	}
	switch ChangeStatus(status) {
	case ChangeAccepted, to:
		return nil
	}
	return fmt.Errorf("%w: the change request is %s, not accepted", ErrConflict, status)
}

// ---- Builds ----

const buildCols = `id::text, project_id::text, kind, COALESCE(spec_id::text, ''), COALESCE(change_id::text, ''),
	step, attempt, status, stage, run_id, pr_number, pr_url, merged_sha, revision, cost_micros, error,
	not_before, started_at, finished_at, created_at, updated_at,
	first_step, live_through, task, COALESCE(task_change_id::text, ''), task_error, task_seq, tasks_live,
	last_pr, run_fixes, published_pr, published_seq, published_none, change_step,
	published_where, published_screens`

func scanBuild(row pgx.Row) (Build, error) {
	var b Build
	var kind, status, stage, task string
	err := row.Scan(&b.ID, &b.ProjectID, &kind, &b.SpecID, &b.ChangeID, &b.Step, &b.Attempt, &status, &stage,
		&b.RunID, &b.PRNumber, &b.PRURL, &b.MergedSHA, &b.Revision, &b.CostMicros, &b.Error,
		&b.NotBefore, &b.StartedAt, &b.FinishedAt, &b.CreatedAt, &b.UpdatedAt,
		&b.FirstStep, &b.LiveThrough, &task, &b.TaskChangeID, &b.TaskError, &b.TaskSeq, &b.TasksLive,
		&b.LastPR, &b.RunFixes, &b.PublishedPR, &b.PublishedSeq, &b.PublishedNone, &b.ChangeStep,
		&b.PublishedWhere, &b.PublishedScreens)
	if len(b.PublishedScreens) == 0 {
		b.PublishedScreens = nil
	}
	b.Kind, b.Status, b.Stage, b.Task = BuildKind(kind), BuildStatus(status), BuildStage(stage), BuildTask(task)
	return b, mapErr(err)
}

func validKind(k BuildKind) bool {
	switch k {
	case BuildInitial, BuildStep, BuildChange, BuildFix, BuildSteps, BuildMoveToEngine, BuildWalkthrough, BuildRestore:
		return true
	}
	return false
}

func validTask(t BuildTask) bool {
	switch t {
	case "", TaskStep, TaskChange, TaskFix:
		return true
	}
	return false
}

// checkTask refuses a build's task fields that say nothing a build can be at:
// a task of a build that is no steps build, counts below 0, a change task
// with no change.
func checkTask(b Build) error {
	switch {
	case !validTask(b.Task):
		return fmt.Errorf("store: %q is no build task", b.Task)
	case b.Task != "" && b.Kind != "" && b.Kind != BuildSteps:
		return fmt.Errorf("store: a %s build has no task: only a steps build works through tasks", b.Kind)
	case b.FirstStep < 0 || b.LiveThrough < 0 || b.TaskSeq < 0 || b.TasksLive < 0 || b.LastPR < 0 || b.RunFixes < 0:
		return errors.New("store: a build's step and task counts are 0 or more")
	case b.Task == TaskChange && b.TaskChangeID == "":
		return errors.New("store: a change task names its change")
	case b.TaskChangeID != "" && !isID(b.TaskChangeID):
		return ErrNotFound
	}
	return nil
}

func validBuildStatus(s BuildStatus) bool {
	switch s {
	case BuildQueued, BuildRunning, BuildSucceeded, BuildFailed, BuildCancelled:
		return true
	}
	return false
}

func validStage(s BuildStage) bool {
	switch s {
	case StageRepo, StageApp, StageBuilder, StageGo, StageRun, StagePullRequest, StageMerge, StageRelease, StageSmoke, StageDone:
		return true
	}
	return false
}

// checkBuild fills a new build's defaults (queued, at the repo stage, attempt
// 1, and an initial build's step 1) and refuses what is not a build: an
// initial build builds step 1, a step build a later one, and a change none.
func checkBuild(b *Build) error {
	if !validKind(b.Kind) {
		return fmt.Errorf("store: %q is no build kind", b.Kind)
	}
	if b.Kind == BuildInitial && b.Step == 0 {
		b.Step = 1
	}
	switch {
	case b.Step < 0:
		return fmt.Errorf("store: a build's step is 1 or later, or 0 for a change; not %d", b.Step)
	case b.Kind == BuildInitial && b.Step != 1:
		return fmt.Errorf("store: an initial build builds step 1, not step %d", b.Step)
	case b.Kind == BuildStep && b.Step < 2:
		return fmt.Errorf("store: a step build builds step 2 or later, not step %d", b.Step)
	case b.Kind == BuildChange && b.Step != 0:
		return fmt.Errorf("store: a change build builds no step, not step %d", b.Step)
	case b.Kind == BuildMoveToEngine && (b.Step != 0 || b.SpecID != "" || b.ChangeID != ""):
		return errors.New("store: a move to the engine builds no step, spec or change")
	case b.Kind == BuildWalkthrough && (b.Step != 0 || b.SpecID != "" || b.ChangeID != ""):
		return errors.New("store: a walkthrough builds no step, spec or change")
	case b.Kind == BuildRestore && (b.Step != 0 || b.SpecID != "" || b.ChangeID != ""):
		return errors.New("store: a going back builds no step, spec or change")
	case b.Kind == BuildSteps && b.ChangeID == "" && b.Step < 2:
		return fmt.Errorf("store: a steps build begins at step 2 or later, not step %d", b.Step)
	case b.ChangeRun() && (b.Step != 0 || b.SpecID != "" || b.FirstStep != 0 || b.LiveThrough != 0):
		return errors.New("store: a change's steps run builds steps of its change, none of the spec")
	case b.ChangeStep < 0 || b.ChangeStep > MaxChangeSteps:
		return fmt.Errorf("store: a change's step is 1 to %d, not %d", MaxChangeSteps, b.ChangeStep)
	case b.ChangeStep > 0 && (b.ChangeID == "" || (b.Kind != BuildChange && b.Kind != BuildFix && b.Kind != BuildSteps)):
		return errors.New("store: only a change build, its fix, or a change's steps run builds a step of a change")
	}
	if (b.Kind == BuildChange || b.Kind == BuildSteps) && b.ChangeStep == 0 && b.ChangeID != "" {
		// A change build builds its plan's first step unless it says, and a
		// change's steps run begins there.
		b.ChangeStep = 1
	}
	switch {
	case b.ChangeRun():
		// A change's steps run begins at its step, given to its run as its
		// first task.
		if b.Task == "" {
			b.Task = TaskChange
		}
		if b.TaskChangeID == "" {
			b.TaskChangeID = b.ChangeID
		}
		if b.TaskSeq == 0 {
			b.TaskSeq = 1
		}
	case b.Kind == BuildSteps:
		// A steps build begins at its first step, given to its run as its
		// first task.
		if b.FirstStep == 0 {
			b.FirstStep = b.Step
		}
		if b.Task == "" {
			b.Task = TaskStep
		}
		if b.TaskSeq == 0 {
			b.TaskSeq = 1
		}
	}
	if err := checkTask(*b); err != nil {
		return err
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
	return scanBuild(q.QueryRow(ctx, `INSERT INTO builds (id, project_id, kind, spec_id, change_id, step, attempt,
		status, stage, run_id, pr_number, pr_url, merged_sha, revision, cost_micros, error, not_before,
		started_at, finished_at, first_step, live_through, task, task_change_id, task_error, task_seq,
		tasks_live, last_pr, run_fixes, change_step)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19,
		        $20, $21, $22, $23, $24, $25, $26, $27, $28, $29)
		RETURNING `+buildCols,
		newID(), b.ProjectID, string(b.Kind), nullID(b.SpecID), nullID(b.ChangeID), b.Step, b.Attempt,
		string(b.Status), string(b.Stage), b.RunID, b.PRNumber, b.PRURL, b.MergedSHA, b.Revision,
		b.CostMicros, b.Error, b.NotBefore, b.StartedAt, b.FinishedAt, b.FirstStep, b.LiveThrough,
		string(b.Task), nullID(b.TaskChangeID), b.TaskError, b.TaskSeq, b.TasksLive, b.LastPR, b.RunFixes, b.ChangeStep))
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
// no live lease holds — queued with none and its not_before passed (a build
// handed back to wait is not taken before it), or running with its lease run
// out (a replica that stopped) — and sets it running (started_at too, the
// first time), leased to worker until lease from now. A row another claimer has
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
			  AND (status = 'running' OR not_before IS NULL OR not_before <= clock_timestamp())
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

// UpdateBuild writes everything of the build but its ID, project, kind, change step and
// creation, and renews its lease for as long as its claim gave while it runs.
// A build no longer running holds none: one written queued (a wait handed
// back) is let go of, claimable again from its not_before. A spec or change
// the build has is never taken from it: one written as "" keeps the one
// stored, so a holder that read the build before QueueDesignBuild gave it its
// spec does not undo that. With WithLeaseHolder it fences; without, it does
// not.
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
	if b.Step < 0 {
		return fmt.Errorf("store: a build's step is 1 or later, or 0 for a change; not %d", b.Step)
	}
	if b.ChangeStep < 0 || b.ChangeStep > MaxChangeSteps {
		// Written for a change's steps run alone, as it moves through its
		// plan's steps; every other build keeps the step it was made with.
		return fmt.Errorf("store: a change's step is 1 to %d, not %d", MaxChangeSteps, b.ChangeStep)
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
	// The kind is the stored one's: a task is a steps build's alone.
	b.Kind = ""
	if err := checkTask(b); err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `UPDATE builds SET spec_id = COALESCE($2::uuid, spec_id),
		change_id = COALESCE($3::uuid, change_id), attempt = $4, status = $5,
		stage = $6, run_id = $7, pr_number = $8, pr_url = $9, merged_sha = $10, revision = $11,
		cost_micros = $12, error = $13, started_at = $14, finished_at = $15, step = $17, not_before = $18,
		first_step = $19, live_through = $20, task = $21, task_change_id = $22::uuid, task_error = $23,
		task_seq = $24, tasks_live = $25, last_pr = $26, run_fixes = $27,
		change_step = CASE WHEN kind = 'steps' AND change_id IS NOT NULL THEN $28 ELSE change_step END,
		lease_until = CASE WHEN $5 = 'running' THEN clock_timestamp() + lease_for END,
		lease_owner = CASE WHEN $5 = 'queued' THEN '' ELSE lease_owner END,
		updated_at = clock_timestamp()
		WHERE id = $1 AND ($16::text = '' OR lease_owner = $16::text)
		  AND NOT ($5 = 'cancelled' AND $2::uuid IS NULL AND spec_id IS NOT NULL)
		  AND ($21 = '' OR kind = 'steps')`,
		b.ID, nullID(b.SpecID), nullID(b.ChangeID), b.Attempt, string(b.Status), string(b.Stage), b.RunID,
		b.PRNumber, b.PRURL, b.MergedSHA, b.Revision, b.CostMicros, b.Error, b.StartedAt, b.FinishedAt, holder,
		b.Step, b.NotBefore, b.FirstStep, b.LiveThrough, string(b.Task), nullID(b.TaskChangeID), b.TaskError,
		b.TaskSeq, b.TasksLive, b.LastPR, b.RunFixes, b.ChangeStep)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		var owner, kind string
		var hasSpec bool
		if err := q.QueryRow(ctx, "SELECT lease_owner, spec_id IS NOT NULL, kind FROM builds WHERE id = $1", b.ID).Scan(&owner, &hasSpec, &kind); err != nil {
			return mapErr(err)
		}
		if b.Task != "" && BuildKind(kind) != BuildSteps {
			return fmt.Errorf("store: a %s build has no task: only a steps build works through tasks", kind)
		}
		if b.Status == BuildCancelled && b.SpecID == "" && hasSpec && (holder == "" || owner == holder) {
			return ErrGivenASpec
		}
		return ErrLeaseLost
	}
	return nil
}

// ErrGivenASpec is a background build cancelled by a holder that read it
// before QueueDesignBuild gave it a spec: it is not cancelled, and the holder
// reads it again. It is ErrConflict.
var ErrGivenASpec = fmt.Errorf("%w: the build was given a spec while it waited; read it again", ErrConflict)

// FinishBuildAndQueue writes finished, a build ending (succeeded, failed or
// cancelled), and makes next, the project's next build (a fix, a change or a
// step, queued), in one transaction: a crash between the two never loses the
// work after it. next's project is finished's where it names none; a next
// with no kind is nothing to queue. A change build made so is its change's
// build: NextAcceptedChange passes the change over from then on.
//
// It keeps the rule that a change the customer accepts runs before the steps
// still to build: where next is a step, or nothing, and a change accepted
// while finished ran waits with no build (one the caller's NextAcceptedChange
// did not see yet), that change's build is made in next's place. The build
// returned is the one made, Build{} where none was. With WithLeaseHolder it
// fences as UpdateBuild does.
func (p *Postgres) FinishBuildAndQueue(ctx context.Context, finished Build, next Build) (Build, error) {
	return p.finishBuild(ctx, finished, next, nil)
}

// finishBuild is FinishBuildAndQueue, and FinishBuildAndNotify with a notice.
func (p *Postgres) finishBuild(ctx context.Context, finished Build, next Build, notice NoticeFunc) (Build, error) {
	switch finished.Status {
	case BuildSucceeded, BuildFailed, BuildCancelled:
	default:
		return Build{}, fmt.Errorf("store: a build finished has succeeded, failed or been cancelled, not %q", finished.Status)
	}
	if !isID(finished.ID) {
		return Build{}, ErrNotFound
	}
	switch next.Kind {
	case "", BuildFix, BuildChange, BuildStep, BuildSteps:
	default:
		return Build{}, fmt.Errorf("store: the build queued after another is a fix, a change or a step, not %q", next.Kind)
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Build{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id::text FROM builds WHERE id = $1", finished.ID).Scan(&projectID); err != nil {
		return Build{}, mapErr(err)
	}
	// The project's row first, as QueueChangeBuild and QueueDesignBuild take
	// it, then the build's: a change accepted meanwhile is seen here.
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return Build{}, err
	}
	var one int
	if err := tx.QueryRow(ctx, "SELECT 1 FROM builds WHERE id = $1 FOR UPDATE", finished.ID).Scan(&one); err != nil {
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
	if (next.Kind == BuildStep || next.Kind == BuildSteps || next.Kind == "") && !next.ChangeRun() {
		// A change's steps run is its plan's own next step: it gives way to
		// no other change.
		c, err := nextAcceptedChange(ctx, tx, projectID)
		switch {
		case err == nil:
			next = Build{ProjectID: projectID, Kind: BuildChange, ChangeID: c.ID, ChangeStep: 1}
		case !errors.Is(err, ErrNotFound):
			return Build{}, err
		}
	}
	var made Build
	if next.Kind != "" {
		if made, err = insertBuild(ctx, tx, next); err != nil {
			return Build{}, err
		}
	}
	if err := keepNoticeOf(ctx, tx, projectID, made, notice); err != nil {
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
// QueueSpecBuild: the change accepted, its first step's build queued, the
// project changing. While another build of the project is queued or
// running, or another plan is being built, the change is accepted and no
// build is made: it waits, for the orchestrator to run next
// (NextAcceptedChange), and the build returned is the one it waits for, which
// is not the change's (its ChangeID is another's, or none). An amendment is
// applied to its plan as it is accepted (acceptChange), and the plan is
// returned, with its build: the one running, or its next step's, queued
// where none is.
func (p *Postgres) QueueChangeBuild(ctx context.Context, changeID string) (ChangeRequest, Build, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ChangeRequest{}, Build{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	c, amended, err := acceptChange(ctx, tx, changeID)
	if err != nil {
		return ChangeRequest{}, Build{}, err
	}
	b, err := queuePlanWork(ctx, tx, c, !amended)
	if err != nil {
		return ChangeRequest{}, Build{}, err
	}
	if b.ChangeID == c.ID && b.Status == BuildQueued {
		if c, err = readChange(ctx, tx, "SELECT "+changeCols+" FROM changes WHERE id = $1", c.ID); err != nil {
			return ChangeRequest{}, Build{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return ChangeRequest{}, Build{}, mapErr(err)
	}
	return c, b, nil
}

// queuePlanWork is the build a plan accepted (or amended, or resumed) waits
// for, in tx with the project's row taken: the project's build queued or
// running; else, where waitForOthers and another plan is being built with no
// build (one its last build left behind), that plan's next step, queued, c
// waiting for it; else c's next step, queued, and the project changing.
func queuePlanWork(ctx context.Context, tx pgx.Tx, c ChangeRequest, waitForOthers bool) (Build, error) {
	active, err := scanBuild(tx.QueryRow(ctx, "SELECT "+buildCols+` FROM builds
		WHERE project_id = $1 AND status IN ('queued', 'running') LIMIT 1`, c.ProjectID))
	switch {
	case err == nil:
		return active, nil
	case !errors.Is(err, ErrNotFound):
		return Build{}, err
	}
	plan, step := c, c.NextStep()
	if waitForOthers {
		other, err := readChange(ctx, tx, "SELECT "+changeCols+" FROM changes c WHERE project_id = $1 AND status = 'accepted' AND id <> $2 AND "+
			changeBuilt+" ORDER BY seq LIMIT 1", c.ProjectID, c.ID)
		switch {
		case err == nil && other.StepNow == 0 && other.NextStep() > 0:
			plan, step = other, other.NextStep()
		case err != nil && !errors.Is(err, ErrNotFound):
			return Build{}, err
		}
	}
	if step < 1 {
		step = 1
	}
	b, err := insertBuild(ctx, tx, Build{ProjectID: c.ProjectID, Kind: BuildChange, ChangeID: plan.ID, ChangeStep: step})
	if err != nil {
		return Build{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET status = 'changing', error = '', updated_at = clock_timestamp()
		WHERE id = $1`, c.ProjectID); err != nil {
		return Build{}, err
	}
	return b, nil
}

// changeBuilt is SQL's "c has been built": a build made for it, or a steps
// build that holds it as its task (running, or failed at it).
const changeBuilt = `(EXISTS (SELECT 1 FROM builds b WHERE b.change_id = c.id)
	OR EXISTS (SELECT 1 FROM builds b WHERE b.task_change_id = c.id AND b.status IN ('queued', 'running', 'failed')))`

// ErrNotResumable is a plan that cannot be resumed: one not failed (nor
// left with no build), or done. It is ErrConflict.
var ErrNotResumable = fmt.Errorf("%w: the plan has no step to build again", ErrConflict)

// ResumeChange builds a failed plan's failed step again, in one transaction:
// the plan accepted again, the step's build queued, the project changing. A
// plan accepted whose last build ended with no build after it (none of its
// steps building, and the project building nothing) is resumed alike.
// ErrConflict while another build of the project is queued or running;
// ErrNotResumable for a plan with nothing to build again.
func (p *Postgres) ResumeChange(ctx context.Context, id string) (ChangeRequest, Build, error) {
	if !isID(id) {
		return ChangeRequest{}, Build{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return ChangeRequest{}, Build{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id::text FROM changes WHERE id = $1", id).Scan(&projectID); err != nil {
		return ChangeRequest{}, Build{}, mapErr(err)
	}
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return ChangeRequest{}, Build{}, err
	}
	c, err := readChange(ctx, tx, "SELECT "+changeCols+" FROM changes WHERE id = $1", id)
	if err != nil {
		return ChangeRequest{}, Build{}, err
	}
	if !Resumable(c) {
		return ChangeRequest{}, Build{}, ErrNotResumable
	}
	var one int
	switch err := tx.QueryRow(ctx, "SELECT 1 FROM builds WHERE project_id = $1 AND status IN ('queued', 'running') LIMIT 1", projectID).Scan(&one); {
	case err == nil:
		return ChangeRequest{}, Build{}, fmt.Errorf("%w: builds_one_active", ErrConflict)
	case !errors.Is(mapErr(err), ErrNotFound):
		return ChangeRequest{}, Build{}, err
	}
	// The step tried again gets its fix rounds afresh: those it had are
	// what stopped it. Its acceptance tests stay, and the checker corrects
	// them where they, not the app, are wrong.
	if err := setAsideChecks(ctx, tx, projectID, "resumed", roundStatuses, CheckSubjectOfChange(c.ID, c.NextStep())); err != nil {
		return ChangeRequest{}, Build{}, err
	}
	b, err := insertBuild(ctx, tx, Build{ProjectID: projectID, Kind: BuildChange, ChangeID: c.ID, ChangeStep: c.NextStep()})
	if err != nil {
		return ChangeRequest{}, Build{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE changes SET status = 'accepted' WHERE id = $1", c.ID); err != nil {
		return ChangeRequest{}, Build{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET status = 'changing', error = '', updated_at = clock_timestamp()
		WHERE id = $1`, projectID); err != nil {
		return ChangeRequest{}, Build{}, err
	}
	if c, err = readChange(ctx, tx, "SELECT "+changeCols+" FROM changes WHERE id = $1", c.ID); err != nil {
		return ChangeRequest{}, Build{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ChangeRequest{}, Build{}, mapErr(err)
	}
	return c, b, nil
}
