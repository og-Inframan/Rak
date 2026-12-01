package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestTheBackendMigrationReadsWhoHasAServer applies every migration before
// 0021, keeps projects as they were, then migrates: an app RAK gave a server
// (by a build from before frontend first, or by the event RAK writes as it
// gives one) has a Go backend, and every other has none yet.
func TestTheBackendMigrationReadsWhoHasAServer(t *testing.T) {
	url := testDatabase(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `CREATE TABLE rak_schema_migrations (version integer PRIMARY KEY, name text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	for _, m := range must(loadMigrations()) {
		if m.version >= 21 {
			break
		}
		if _, err := conn.Exec(ctx, m.sql); err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		if _, err := conn.Exec(ctx, "INSERT INTO rak_schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name); err != nil {
			t.Fatal(err)
		}
	}
	user := newID()
	if _, err := conn.Exec(ctx, "INSERT INTO users (id, email, google_sub) VALUES ($1, 'old@example.com', 'old')", user); err != nil {
		t.Fatal(err)
	}
	project := func(slug, repo string) string {
		id := newID()
		if _, err := conn.Exec(ctx, `INSERT INTO projects (id, user_id, name, slug, status, repo_full_name, builder_app_id)
			VALUES ($1, $2, $3, $3, 'live', $4, 'app-builder')`, id, user, slug, repo); err != nil {
			t.Fatal(err)
		}
		return id
	}
	build := func(projectID, at string) string {
		id := newID()
		if _, err := conn.Exec(ctx, `INSERT INTO builds (id, project_id, kind, status, stage, created_at)
			VALUES ($1, $2, 'initial', 'succeeded', 'done', $3::timestamptz)`, id, projectID, at); err != nil {
			t.Fatal(err)
		}
		return id
	}
	event := func(buildID, message string) {
		if _, err := conn.Exec(ctx, "INSERT INTO build_events (build_id, stage, message) VALUES ($1, 'run', $2)", buildID, message); err != nil {
			t.Fatal(err)
		}
	}
	// Made before frontend first: an api from its first build.
	before := project("before-app", "rak-apps/before-app")
	build(before, "2026-11-25T10:00:00Z")
	// Frontend first, given its server at step 2.
	given := project("given-app", "rak-apps/given-app")
	build(given, "2026-11-27T10:00:00Z")
	event(build(given, "2026-11-27T11:00:00Z"), "Gave the app its server and a database: Step 2 of 3, Order a cake, needs them.")
	// Frontend first, its pages alone so far.
	pages := project("pages-app", "rak-apps/pages-app")
	event(build(pages, "2026-11-27T10:00:00Z"), "The builder is building Browse cakes.")
	// No repository yet.
	chatting := project("chatting-app", "")

	st := must(OpenPostgres(ctx, url))
	defer st.Close()
	for id, want := range map[string]Backend{before: BackendGo, given: BackendGo, pages: BackendNone, chatting: BackendNone} {
		p := must(st.Project(ctx, id))
		if p.Backend != want {
			t.Errorf("%s's backend is %q, not %q", p.Slug, p.Backend, want)
		}
	}
	if _, err := st.pool.Exec(ctx, "UPDATE projects SET backend = 'rust' WHERE id = $1", pages); err == nil {
		t.Fatal("a backend that is none was kept")
	}
}

// A project's backend is written by SetProjectBackend alone, read with every
// read of the project, and a project is found by its slug.
func TestAProjectsBackend(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "backend@example.com")
	pr := newProject(t, st, u, "Backend Bakery")
	if pr.Backend != BackendNone {
		t.Fatalf("a new project's backend is %q", pr.Backend)
	}
	if err := st.SetProjectBackend(ctx, pr.ID, BackendEngine); err != nil {
		t.Fatal(err)
	}
	// Written again, the same: nothing to change, and no error.
	if err := st.SetProjectBackend(ctx, pr.ID, BackendEngine); err != nil {
		t.Fatal(err)
	}
	got := must(st.Project(ctx, pr.ID))
	if got.Backend != BackendEngine {
		t.Fatalf("the backend read back is %q", got.Backend)
	}
	// UpdateProject takes nothing away of it.
	got.Backend, got.LiveURL = BackendGo, "https://web.example"
	if err := st.UpdateProject(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got = must(st.Project(ctx, pr.ID)); got.Backend != BackendEngine || got.LiveURL != "https://web.example" {
		t.Fatalf("after an update the project is %q at %q", got.Backend, got.LiveURL)
	}
	bySlug := must(st.ProjectBySlug(ctx, pr.Slug))
	if bySlug.ID != pr.ID || bySlug.Backend != BackendEngine {
		t.Fatalf("by its slug: %+v", bySlug)
	}
	if list := must(st.ProjectsOf(ctx, u.ID)); len(list) != 1 || list[0].Backend != BackendEngine {
		t.Fatalf("the customer's projects: %+v", list)
	}
	if _, err := st.ProjectBySlug(ctx, "no-such-app"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown slug: %v", err)
	}
	if err := st.SetProjectBackend(ctx, pr.ID, "rust"); err == nil || !strings.Contains(err.Error(), "no backend") {
		t.Fatalf("a backend that is none: %v", err)
	}
	if err := st.SetProjectBackend(ctx, newID(), BackendGo); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown project: %v", err)
	}
	if err := st.SetProjectBackend(ctx, pr.ID, BackendNone); err != nil {
		t.Fatal(err)
	}
	if got = must(st.Project(ctx, pr.ID)); got.Backend != BackendNone {
		t.Fatalf("set back to none: %q", got.Backend)
	}
}
