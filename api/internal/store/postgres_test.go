package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// testDatabase makes a database of the test's own on the server
// RAK_TEST_DATABASE_URL names (an admin's URL, as inframan-backend's tests
// take MIGRATION_TEST_DATABASE_URL) and drops it afterwards. Without it the
// test is skipped.
func testDatabase(t *testing.T) string {
	t.Helper()
	base := os.Getenv("RAK_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RAK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("the test database server: %v", err)
	}
	name := fmt.Sprintf("rak_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func testStore(t *testing.T) *Postgres {
	t.Helper()
	st, err := OpenPostgres(context.Background(), testDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}

// must is v, its error a panic: the test fails with where it happened.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func newUser(t *testing.T, st *Postgres, email string) User {
	t.Helper()
	return must(st.UpsertGoogleUser(context.Background(), email, "Someone", "sub-"+email))
}

func newProject(t *testing.T, st *Postgres, u User, name string) Project {
	t.Helper()
	return must(st.CreateProject(context.Background(), u.ID, name))
}

func TestMigrationsRunOnceWhoeverStarts(t *testing.T) {
	url := testDatabase(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := OpenPostgres(ctx, url)
			if err == nil {
				st.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a replica starting with the others: %v", err)
		}
	}
	st := must(OpenPostgres(ctx, url))
	defer st.Close()
	var n int
	if err := st.pool.QueryRow(ctx, "SELECT count(*) FROM rak_schema_migrations").Scan(&n); err != nil {
		t.Fatal(err)
	}
	ms := must(loadMigrations())
	if n != len(ms) {
		t.Fatalf("%d migrations recorded, %d embedded", n, len(ms))
	}
	// Migrating again changes nothing.
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestUsers(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := must(st.UpsertGoogleUser(ctx, " Ada@Example.COM ", " Ada ", "g-1"))
	if u.Email != "ada@example.com" || u.Name != "Ada" || u.GoogleSub != "g-1" || !isID(u.ID) {
		t.Fatalf("made %+v", u)
	}
	again := must(st.UpsertGoogleUser(ctx, "ada@new.example", "Ada L.", "g-1"))
	if again.ID != u.ID || again.Email != "ada@new.example" || again.Name != "Ada L." {
		t.Fatalf("the same Google subject is the same user, its email and name updated: %+v", again)
	}
	other := must(st.UpsertGoogleUser(ctx, "ada@new.example", "Other", "g-2"))
	if other.ID == u.ID {
		t.Fatal("another subject is another user")
	}
	got := must(st.User(ctx, u.ID))
	if got.Email != "ada@new.example" {
		t.Fatalf("read %+v", got)
	}
	for _, id := range []string{"", "nope", newID()} {
		if _, err := st.User(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("User(%q): %v", id, err)
		}
	}
	if _, err := st.UpsertGoogleUser(ctx, "x@example.com", "x", ""); err == nil {
		t.Fatal("a user needs a subject")
	}
}

func TestSessions(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "s@example.com")
	secret := must(st.CreateSession(ctx, u.ID, time.Hour))
	if len(secret) < 40 {
		t.Fatalf("a short secret: %q", secret)
	}
	got := must(st.UserBySession(ctx, secret))
	if got.ID != u.ID {
		t.Fatalf("signed in as %+v", got)
	}
	// Only the secret's sha256 is kept.
	var kept []byte
	if err := st.pool.QueryRow(ctx, "SELECT secret_hash FROM sessions").Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if string(kept) != string(hashSecret(secret)) || strings.Contains(string(kept), secret) {
		t.Fatal("the session is kept as anything but its hash")
	}
	if _, err := st.UserBySession(ctx, secret+"x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another secret: %v", err)
	}
	if _, err := st.UserBySession(ctx, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no secret: %v", err)
	}
	if err := st.DeleteSession(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UserBySession(ctx, secret); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a deleted session: %v", err)
	}
	// A session that has run out signs no one in, and goes with the next one made.
	short := must(st.CreateSession(ctx, u.ID, 50*time.Millisecond))
	time.Sleep(120 * time.Millisecond)
	if _, err := st.UserBySession(ctx, short); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired session: %v", err)
	}
	must(st.CreateSession(ctx, u.ID, time.Hour))
	var n int
	if err := st.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE user_id = $1", u.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("%d sessions kept, the expired one among them", n)
	}
	if _, err := st.CreateSession(ctx, newID(), time.Hour); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a session of no one: %v", err)
	}
}

var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*[a-z0-9]$`)

func TestSlugBase(t *testing.T) {
	for name, want := range map[string]string{
		"Bakery":                    "bakery",
		"  Rosa's Bakery & Café!  ": "rosa-s-bakery-cafe",
		"Café Olé":                  "cafe-ole",
		"Straße":                    "strasse",
		"7 Eleven":                  "app-7-eleven",
		"---":                       "app",
		"日本のパン屋":                    "app",
		"A--B__C":                   "a-b-c",
		"The Very Long Name of a Business That Sells Things": "the-very-long-name-of-a",
		"abcdefghijklmnopqrstuvwxyzabcdefghij":               "abcdefghijklmnopqrstuvwxyzabcd",
	} {
		got := SlugBase(name)
		if got != want {
			t.Errorf("SlugBase(%q) = %q, want %q", name, got, want)
		}
		if len(got) > MaxSlugBase || !slugPattern.MatchString(got) {
			t.Errorf("SlugBase(%q) = %q is no slug base", name, got)
		}
	}
}

func TestSlugHasBase(t *testing.T) {
	for slug, want := range map[string]bool{
		"snip-shine-k3m9q":   true,
		"snip-shine-k3m9":    false, // the suffix is five
		"snip-shine-k3m9qx":  false,
		"snip-shine-K3M9Q":   false,
		"snip-shine":         false,
		"snip-shines-k3m9q":  false,
		"snip-shine-x-k3m9q": false,
	} {
		if got := SlugHasBase(slug, "snip-shine"); got != want {
			t.Errorf("SlugHasBase(%q, snip-shine) = %v", slug, got)
		}
	}
}

// A project is named from its plan while it has no repository: its name
// written, its slug made from it as at creation, and kept once a repository
// is made under it.
func TestRenameProjectSlug(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "r@example.com")
	pr := newProject(t, st, u, "a website for a jewellery store")
	if !SlugHasBase(pr.Slug, "a-website-for-a-jewellery") {
		t.Fatalf("made as %q", pr.Slug)
	}
	named := must(st.RenameProjectSlug(ctx, pr.ID, "  Snip &   Shine "))
	if named.Name != "Snip & Shine" || !SlugHasBase(named.Slug, "snip-shine") || named.ID != pr.ID || named.UserID != u.ID {
		t.Fatalf("named %+v", named)
	}
	if got := must(st.Project(ctx, pr.ID)); got.Slug != named.Slug || got.Name != "Snip & Shine" || !got.UpdatedAt.After(pr.UpdatedAt) {
		t.Fatalf("read back %+v", got)
	}
	// Named so again (a stage begun again), its slug is kept.
	if again := must(st.RenameProjectSlug(ctx, pr.ID, "Snip & Shine")); again.Slug != named.Slug {
		t.Fatalf("named again %q, was %q", again.Slug, named.Slug)
	}
	// Another project of the plan's name gets a slug of its own.
	other := must(st.RenameProjectSlug(ctx, newProject(t, st, u, "salon").ID, "Snip & Shine"))
	if !SlugHasBase(other.Slug, "snip-shine") || other.Slug == named.Slug {
		t.Fatalf("the other is %q", other.Slug)
	}
	// Once its repository is made under the slug, the project keeps it.
	named.RepoFullName = "rak-apps/" + named.Slug
	if err := st.UpdateProject(ctx, named); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RenameProjectSlug(ctx, pr.ID, "Glam Studio"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a project with its repository renamed: %v", err)
	}
	if got := must(st.Project(ctx, pr.ID)); got.Slug != named.Slug || got.Name != "Snip & Shine" {
		t.Fatalf("after a refusal %+v", got)
	}
	if _, err := st.RenameProjectSlug(ctx, newID(), "Glam Studio"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no project: %v", err)
	}
	if _, err := st.RenameProjectSlug(ctx, "../etc", "Glam Studio"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a malformed ID: %v", err)
	}
	if _, err := st.RenameProjectSlug(ctx, other.ID, "   "); err == nil {
		t.Fatal("a project named nothing")
	}
}

// A slug another project has is passed over for another suffix.
func TestRenameProjectSlugTakesAnotherSuffixWhereOneIsTaken(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "c@example.com")
	defer func() { slugSuffix = randomSuffix }()
	// The suffixes given, in order, the last again once they run out.
	suffixes := func(s ...string) {
		slugSuffix = func() string {
			v := s[0]
			if len(s) > 1 {
				s = s[1:]
			}
			return v
		}
	}
	suffixes("aaaaa")
	first := newProject(t, st, u, "Snip & Shine")
	suffixes("zzzzz")
	pr := newProject(t, st, u, "a website for a jewellery store")
	if first.Slug != "snip-shine-aaaaa" || pr.Slug != "a-website-for-a-jewellery-zzzzz" {
		t.Fatalf("made %q and %q", first.Slug, pr.Slug)
	}
	// The first slug tried is first's, which the unique index refuses.
	suffixes("aaaaa", "bbbbb")
	named := must(st.RenameProjectSlug(ctx, pr.ID, "Snip & Shine"))
	if named.Slug != "snip-shine-bbbbb" || named.Name != "Snip & Shine" {
		t.Fatalf("named %+v", named)
	}
	if got := must(st.Project(ctx, first.ID)); got.Slug != "snip-shine-aaaaa" {
		t.Fatalf("the other project is now %q", got.Slug)
	}
}

func TestProjects(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "p@example.com")
	other := newUser(t, st, "q@example.com")

	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		pr := newProject(t, st, u, "Rosa's Bakery")
		if !strings.HasPrefix(pr.Slug, "rosa-s-bakery-") || len(pr.Slug) != len("rosa-s-bakery-")+SlugSuffixLen || !slugPattern.MatchString(pr.Slug) {
			t.Fatalf("slug %q", pr.Slug)
		}
		if seen[pr.Slug] {
			t.Fatalf("slug %q given twice", pr.Slug)
		}
		seen[pr.Slug] = true
		if pr.Status != ProjectChatting || pr.UserID != u.ID || pr.Name != "Rosa's Bakery" {
			t.Fatalf("made %+v", pr)
		}
	}
	long := newProject(t, st, other, strings.Repeat("Wonderful ", 10))
	if len(long.Slug) > MaxSlugBase+1+SlugSuffixLen || !slugPattern.MatchString(long.Slug) {
		t.Fatalf("a long name's slug %q", long.Slug)
	}
	if _, err := st.CreateProject(ctx, u.ID, "   "); err == nil {
		t.Fatal("a project needs a name")
	}
	if _, err := st.CreateProject(ctx, newID(), "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a project of no one: %v", err)
	}

	mine := must(st.ProjectsOf(ctx, u.ID))
	if len(mine) != 20 {
		t.Fatalf("%d projects", len(mine))
	}
	for i := 1; i < len(mine); i++ {
		if mine[i].CreatedAt.After(mine[i-1].CreatedAt) {
			t.Fatal("projects are not newest first")
		}
	}
	if ps := must(st.ProjectsOf(ctx, "nope")); len(ps) != 0 {
		t.Fatal("projects of no one")
	}

	pr := mine[0]
	if pr.BuilderAppID != "" {
		t.Fatalf("a new project's builder application is %q", pr.BuilderAppID)
	}
	pr.Status, pr.RepoFullName, pr.AppID, pr.BuilderAppID, pr.BuilderServiceID, pr.LiveURL, pr.Error =
		ProjectLive, "rak-apps/"+pr.Slug, "app-1", "app-1-builder", "svc-1", "https://web.example", "none"
	pr.Name, pr.Slug = "renamed", "renamed" // not written
	if err := st.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	got := must(st.Project(ctx, pr.ID))
	if got.Status != ProjectLive || got.RepoFullName != "rak-apps/"+got.Slug || got.AppID != "app-1" ||
		got.BuilderAppID != "app-1-builder" || got.BuilderServiceID != "svc-1" || got.LiveURL != "https://web.example" || got.Error != "none" ||
		got.Name != "Rosa's Bakery" || got.Slug == "renamed" || !got.UpdatedAt.After(got.CreatedAt) {
		t.Fatalf("updated %+v", got)
	}
	pr.Status = "nonsense"
	if err := st.UpdateProject(ctx, pr); err == nil {
		t.Fatal("a status that is none")
	}
	if err := st.UpdateProject(ctx, Project{ID: newID(), Status: ProjectLive}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an update of no project: %v", err)
	}
	if _, err := st.Project(ctx, "../etc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a malformed ID: %v", err)
	}
}

func TestProjectsWithinALimit(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "l@example.com")
	var wg sync.WaitGroup
	var mu sync.Mutex
	made, limited := 0, 0
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := st.CreateProjectWithin(ctx, u.ID, fmt.Sprintf("p%d", i), 5)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				made++
			case errors.Is(err, ErrLimit):
				limited++
			default:
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if made != 5 || limited != 7 {
		t.Fatalf("%d made and %d refused of 12 at once, with room for 5", made, limited)
	}
}

func TestConversations(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "c@example.com")
	a, b := newProject(t, st, u, "a"), newProject(t, st, u, "b")

	if _, err := st.CurrentConversation(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a project with no conversation: %v", err)
	}
	c1 := must(st.AddConversation(ctx, a.ID, "01CONV1"))
	if c1.ID != "01CONV1" || c1.ProjectID != a.ID || c1.EndedAt != nil {
		t.Fatalf("added %+v", c1)
	}
	again := must(st.AddConversation(ctx, a.ID, "01CONV1"))
	if again.ID != c1.ID || !again.CreatedAt.Equal(c1.CreatedAt) {
		t.Fatal("the same conversation added again is the one there")
	}
	if _, err := st.AddConversation(ctx, b.ID, "01CONV1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("another project's conversation: %v", err)
	}
	if _, err := st.AddConversation(ctx, newID(), "01CONV9"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a conversation of no project: %v", err)
	}
	c2 := must(st.AddConversation(ctx, a.ID, "01CONV2"))
	if cur := must(st.CurrentConversation(ctx, a.ID)); cur.ID != c2.ID {
		t.Fatalf("current %s, want the newest", cur.ID)
	}
	if err := st.EndConversation(ctx, c2.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.EndConversation(ctx, c2.ID); err != nil {
		t.Fatalf("ending it again: %v", err)
	}
	if cur := must(st.CurrentConversation(ctx, a.ID)); cur.ID != c1.ID {
		t.Fatalf("current %s once the newest ended", cur.ID)
	}
	if err := st.EndConversation(ctx, "never"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ending no conversation: %v", err)
	}
	if pr := must(st.ProjectOfConversation(ctx, c2.ID)); pr.ID != a.ID {
		t.Fatalf("project of the conversation: %s", pr.ID)
	}
	if _, err := st.ProjectOfConversation(ctx, "never"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("project of no conversation: %v", err)
	}
}

func TestMessages(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "m@example.com")
	pr := newProject(t, st, u, "m")
	other := newProject(t, st, u, "other")
	roles := []MessageRole{RoleUser, RoleAssistant, RoleTool, RoleSystem}
	for i := 0; i < 10; i++ {
		m := must(st.AddMessage(ctx, Message{ProjectID: pr.ID, Role: roles[i%4], Text: fmt.Sprint(i)}))
		if m.ID == 0 || m.ProjectID != pr.ID || m.CreatedAt.IsZero() {
			t.Fatalf("added %+v", m)
		}
	}
	must(st.AddMessage(ctx, Message{ProjectID: other.ID, Role: RoleUser, Text: "elsewhere"}))
	all := must(st.Messages(ctx, pr.ID, 0))
	if len(all) != 10 || all[0].Text != "0" || all[9].Text != "9" {
		t.Fatalf("all %v", all)
	}
	newest := must(st.Messages(ctx, pr.ID, 3))
	if len(newest) != 3 || newest[0].Text != "7" || newest[2].Text != "9" {
		t.Fatalf("the newest three, oldest first: %v", newest)
	}
	if _, err := st.AddMessage(ctx, Message{ProjectID: pr.ID, Role: "boss", Text: "x"}); err == nil {
		t.Fatal("a role that is none")
	}
	if _, err := st.AddMessage(ctx, Message{ProjectID: newID(), Role: RoleUser, Text: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a message of no project: %v", err)
	}
	n, oldest, err := st.CustomerMessagesSince(ctx, u.ID, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 || oldest.IsZero() { // 0, 4 and 8 in pr, and "elsewhere"
		t.Fatalf("%d of the customer's messages in the hour, the oldest at %v", n, oldest)
	}
	if n, _, _ := st.CustomerMessagesSince(ctx, u.ID, time.Now().Add(time.Hour)); n != 0 {
		t.Fatalf("%d messages counted from the future", n)
	}
}

func TestSpecs(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "sp@example.com")
	pr := newProject(t, st, u, "s")
	if _, err := st.LatestSpec(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no spec yet: %v", err)
	}
	s1 := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "T1", "S1", "# One", nil))
	if s1.Version != 1 || s1.Status != SpecProposed || s1.Markdown != "# One" {
		t.Fatalf("proposed %+v", s1)
	}
	if got := must(st.Project(ctx, pr.ID)); got.Status != ProjectSpecProposed {
		t.Fatalf("a chatting project with a spec proposed is %s", got.Status)
	}
	s2 := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "T2", "S2", "# Two", nil))
	if s2.Version != 2 {
		t.Fatalf("version %d", s2.Version)
	}
	if got := must(st.Spec(ctx, s1.ID)); got.Status != SpecSuperseded {
		t.Fatalf("the earlier proposal is %s", got.Status)
	}
	if latest := must(st.LatestSpec(ctx, pr.ID)); latest.ID != s2.ID {
		t.Fatal("the latest spec is the newest")
	}
	if _, err := st.AcceptSpec(ctx, s1.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepting a superseded spec: %v", err)
	}
	acc := must(st.AcceptSpec(ctx, s2.ID))
	if acc.Status != SpecAccepted {
		t.Fatalf("accepted %+v", acc)
	}
	if _, err := st.AcceptSpec(ctx, s2.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepting it twice: %v", err)
	}
	if _, err := st.AcceptSpec(ctx, newID()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("accepting no spec: %v", err)
	}
	// A spec proposed after one was accepted is the newest; the accepted one
	// stays accepted.
	s3 := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "T3", "S3", "# Three", nil))
	if got := must(st.Spec(ctx, s2.ID)); got.Status != SpecAccepted {
		t.Fatalf("the accepted spec became %s", got.Status)
	}
	// A project that is building is not moved by a proposal; a failed one is.
	pr = must(st.Project(ctx, pr.ID))
	pr.Status = ProjectBuilding
	if err := st.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "T4", "S4", "# Four", nil))
	if got := must(st.Project(ctx, pr.ID)); got.Status != ProjectBuilding {
		t.Fatalf("a building project became %s", got.Status)
	}
	pr.Status, pr.Error = ProjectFailed, "the build failed"
	if err := st.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "T5", "S5", "# Five", nil))
	if got := must(st.Project(ctx, pr.ID)); got.Status != ProjectSpecProposed || got.Error != "" {
		t.Fatalf("a failed project with a new spec is %s (%q)", got.Status, got.Error)
	}
	if _, err := st.AcceptSpec(ctx, s3.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepting a spec superseded since: %v", err)
	}
	if _, err := st.ProposeSpec(ctx, newID(), SpecWebApp, "x", "x", "x", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a spec of no project: %v", err)
	}
}

func TestSpecsProposedAtOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "sa@example.com"), "s")
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := st.ProposeSpec(ctx, pr.ID, SpecWebApp, fmt.Sprint(i), "", "", nil); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	var proposed, versions int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status = 'proposed'), count(DISTINCT version)
		FROM specs WHERE project_id = $1`, pr.ID).Scan(&proposed, &versions); err != nil {
		t.Fatal(err)
	}
	if proposed != 1 || versions != 10 {
		t.Fatalf("%d proposed and %d versions of 10 proposals at once", proposed, versions)
	}
}

func TestChanges(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "ch@example.com"), "c")
	if _, err := st.LatestChange(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no change yet: %v", err)
	}
	c1 := must(st.ProposeChange(ctx, pr.ID, "a blue button"))
	c2 := must(st.ProposeChange(ctx, pr.ID, "a red button"))
	if c2.Status != ChangeProposed || c2.Description != "a red button" {
		t.Fatalf("proposed %+v", c2)
	}
	if got := must(st.Change(ctx, c1.ID)); got.Status != ChangeSuperseded {
		t.Fatalf("the earlier change is %s", got.Status)
	}
	if latest := must(st.LatestChange(ctx, pr.ID)); latest.ID != c2.ID {
		t.Fatal("the latest change is the newest")
	}
	if _, err := st.AcceptChange(ctx, c1.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepting a superseded change: %v", err)
	}
	if err := st.MarkChangeDone(ctx, c2.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("a change marked done before it was accepted: %v", err)
	}
	if got := must(st.AcceptChange(ctx, c2.ID)); got.Status != ChangeAccepted {
		t.Fatalf("accepted %+v", got)
	}
	if _, err := st.AcceptChange(ctx, c2.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepting it twice: %v", err)
	}
	if err := st.MarkChangeDone(ctx, c2.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkChangeDone(ctx, c2.ID); err != nil {
		t.Fatalf("marking it done again: %v", err)
	}
	if got := must(st.Change(ctx, c2.ID)); got.Status != ChangeDone {
		t.Fatalf("done %+v", got)
	}
	if err := st.MarkChangeDone(ctx, newID()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("marking no change done: %v", err)
	}
	// A project's status is not the change's to move.
	if got := must(st.Project(ctx, pr.ID)); got.Status != ProjectChatting {
		t.Fatalf("a change moved the project to %s", got.Status)
	}
}

func TestBuilds(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "b@example.com"), "b")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", nil))

	if _, err := st.ActiveBuild(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no build yet: %v", err)
	}
	b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial, SpecID: spec.ID}))
	if b.Status != BuildQueued || b.Stage != StageRepo || b.Attempt != 1 || b.SpecID != spec.ID || b.ChangeID != "" || b.StartedAt != nil {
		t.Fatalf("made %+v", b)
	}
	if _, err := st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildFix}); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second build while one is queued: %v", err)
	}
	if got := must(st.ActiveBuild(ctx, pr.ID)); got.ID != b.ID {
		t.Fatal("the active build")
	}
	if _, err := st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: "rebuild"}); err == nil {
		t.Fatal("a kind that is none")
	}
	if _, err := st.CreateBuild(ctx, Build{ProjectID: newID(), Kind: BuildInitial}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a build of no project: %v", err)
	}

	claimed, ok, err := st.ClaimBuild(ctx, "w1", time.Minute)
	if err != nil || !ok || claimed.ID != b.ID || claimed.Status != BuildRunning || claimed.StartedAt == nil {
		t.Fatalf("claimed %+v, %v, %v", claimed, ok, err)
	}
	if _, ok, _ := st.ClaimBuild(ctx, "w2", time.Minute); ok {
		t.Fatal("a build claimed while its lease runs")
	}
	if _, err := st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildFix}); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second build while one runs: %v", err)
	}

	// An update writes the build and renews the lease.
	var before time.Time
	if err := st.pool.QueryRow(ctx, "SELECT lease_until FROM builds WHERE id = $1", b.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	claimed.Stage, claimed.RunID, claimed.PRNumber, claimed.PRURL = StageRun, "run-1", 7, "https://github.com/x/y/pull/7"
	claimed.MergedSHA, claimed.Revision, claimed.CostMicros, claimed.Error, claimed.Attempt = "abc", 3, 2_920_000, "e", 2
	claimed.Kind, claimed.ProjectID = BuildFix, newID() // not written
	if err := st.UpdateBuild(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	var after time.Time
	var owner string
	if err := st.pool.QueryRow(ctx, "SELECT lease_until, lease_owner FROM builds WHERE id = $1", b.ID).Scan(&after, &owner); err != nil {
		t.Fatal(err)
	}
	if !after.After(before) || owner != "w1" {
		t.Fatalf("the lease was not renewed: %v then %v (%s)", before, after, owner)
	}
	got := must(st.Build(ctx, b.ID))
	if got.Stage != StageRun || got.RunID != "run-1" || got.PRNumber != 7 || got.PRURL == "" || got.MergedSHA != "abc" ||
		got.Revision != 3 || got.CostMicros != 2_920_000 || got.Error != "e" || got.Attempt != 2 ||
		got.Kind != BuildInitial || got.ProjectID != pr.ID {
		t.Fatalf("updated %+v", got)
	}
	got.Stage = "nowhere"
	if err := st.UpdateBuild(ctx, got); err == nil {
		t.Fatal("a stage that is none")
	}
	if err := st.UpdateBuild(ctx, Build{ID: newID(), Status: BuildFailed, Stage: StageRepo}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an update of no build: %v", err)
	}

	// Events.
	for i := 0; i < 3; i++ {
		if err := st.AddBuildEvent(ctx, b.ID, StageRun, fmt.Sprint("step ", i)); err != nil {
			t.Fatal(err)
		}
	}
	events := must(st.BuildEvents(ctx, b.ID, 0))
	if len(events) != 3 || events[0].Message != "step 0" || events[0].Stage != StageRun || events[0].BuildID != b.ID {
		t.Fatalf("events %+v", events)
	}
	if rest := must(st.BuildEvents(ctx, b.ID, events[0].ID)); len(rest) != 2 || rest[0].Message != "step 1" {
		t.Fatalf("events after the first: %+v", rest)
	}
	if err := st.AddBuildEvent(ctx, newID(), StageRun, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an event of no build: %v", err)
	}

	// Finished, it holds no lease, is claimed by no one, and another may be made.
	now := time.Now()
	got = must(st.Build(ctx, b.ID))
	got.Status, got.Stage, got.FinishedAt = BuildSucceeded, StageDone, &now
	if err := st.UpdateBuild(ctx, got); err != nil {
		t.Fatal(err)
	}
	var lease *time.Time
	if err := st.pool.QueryRow(ctx, "SELECT lease_until FROM builds WHERE id = $1", b.ID).Scan(&lease); err != nil {
		t.Fatal(err)
	}
	if lease != nil {
		t.Fatal("a finished build holds a lease")
	}
	if _, ok, _ := st.ClaimBuild(ctx, "w2", time.Minute); ok {
		t.Fatal("a finished build claimed")
	}
	if _, err := st.ActiveBuild(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an active build once it finished: %v", err)
	}
	fix := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildFix, Stage: StageRun, Attempt: 2}))
	if fix.Stage != StageRun || fix.Attempt != 2 {
		t.Fatalf("a fix build begun at its run: %+v", fix)
	}
	// A finished build set going again while another is active is refused.
	got.Status = BuildQueued
	if err := st.UpdateBuild(ctx, got); !errors.Is(err, ErrConflict) {
		t.Fatalf("two builds active through an update: %v", err)
	}
	builds := must(st.BuildsOf(ctx, pr.ID))
	if len(builds) != 2 || builds[0].ID != fix.ID || builds[1].ID != b.ID {
		t.Fatalf("builds newest first: %+v", builds)
	}
}

func TestBuildsMadeAtOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "bo@example.com"), "b")
	var wg sync.WaitGroup
	var mu sync.Mutex
	made, refused := 0, 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				made++
			case errors.Is(err, ErrConflict):
				refused++
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if made != 1 || refused != 9 {
		t.Fatalf("%d made and %d refused of 10 builds of one project at once", made, refused)
	}
}

func TestClaimersTakeDifferentBuilds(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "cl@example.com")
	want := map[string]bool{}
	for i := 0; i < 12; i++ {
		pr := newProject(t, st, u, fmt.Sprint("p", i))
		b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial}))
		want[b.ID] = true
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := map[string]string{}
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(worker string) {
			defer wg.Done()
			for {
				b, ok, err := st.ClaimBuild(ctx, worker, time.Minute)
				if err != nil {
					t.Error(err)
					return
				}
				if !ok {
					return
				}
				mu.Lock()
				if prev, twice := got[b.ID]; twice {
					t.Errorf("build %s claimed by %s and %s", b.ID, prev, worker)
				}
				got[b.ID] = worker
				mu.Unlock()
			}
		}(fmt.Sprint("w", w))
	}
	wg.Wait()
	if len(got) != len(want) {
		t.Fatalf("%d of %d builds claimed", len(got), len(want))
	}
}

func TestClaimsTakeTheOldestAndARunOutLease(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "lo@example.com")
	first := must(st.CreateBuild(ctx, Build{ProjectID: newProject(t, st, u, "a").ID, Kind: BuildInitial}))
	second := must(st.CreateBuild(ctx, Build{ProjectID: newProject(t, st, u, "b").ID, Kind: BuildInitial}))
	b, ok, err := st.ClaimBuild(ctx, "w1", 80*time.Millisecond)
	if err != nil || !ok || b.ID != first.ID {
		t.Fatalf("the oldest is claimed first: %+v %v %v", b, ok, err)
	}
	startedAt := *b.StartedAt
	b, ok, _ = st.ClaimBuild(ctx, "w1", 80*time.Millisecond)
	if !ok || b.ID != second.ID {
		t.Fatal("the next oldest")
	}
	if _, ok, _ := st.ClaimBuild(ctx, "w2", time.Minute); ok {
		t.Fatal("a build claimed while every lease runs")
	}
	time.Sleep(150 * time.Millisecond)
	// A replica that stopped: its builds are taken by another, oldest first,
	// keeping when they started.
	b, ok, err = st.ClaimBuild(ctx, "w2", time.Minute)
	if err != nil || !ok || b.ID != first.ID || !b.StartedAt.Equal(startedAt) {
		t.Fatalf("a run-out lease reclaimed: %+v %v %v", b, ok, err)
	}
	var owner string
	if err := st.pool.QueryRow(ctx, "SELECT lease_owner FROM builds WHERE id = $1", first.ID).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if owner != "w2" {
		t.Fatalf("held by %s", owner)
	}
	// Renewed by its update, a lease does not run out.
	b2, _, _ := st.ClaimBuild(ctx, "w2", 100*time.Millisecond)
	for i := 0; i < 4; i++ {
		time.Sleep(50 * time.Millisecond)
		if err := st.UpdateBuild(ctx, b2); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := st.ClaimBuild(ctx, "w3", time.Minute); ok {
		t.Fatal("a build claimed while its updates renew its lease")
	}
	if _, _, err := st.ClaimBuild(ctx, "w3", 0); err == nil {
		t.Fatal("a claim with no lease")
	}
}

func TestQueueingABuildAcceptsAndQueuesTogether(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "q@example.com"), "q")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", nil))

	s, b, err := st.QueueSpecBuild(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != SpecAccepted || b.Kind != BuildInitial || b.SpecID != spec.ID || b.Status != BuildQueued || b.Stage != StageRepo || b.Attempt != 1 {
		t.Fatalf("queued %+v, %+v", s, b)
	}
	if got := must(st.Project(ctx, pr.ID)); got.Status != ProjectBuilding {
		t.Fatalf("project %s", got.Status)
	}
	// While it is active, Build it on a newer spec is refused whole: that spec
	// stays proposed.
	newer := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t2", "s2", "m2", nil))
	if _, _, err := st.QueueSpecBuild(ctx, newer.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second build at once: %v", err)
	}
	if got := must(st.Spec(ctx, newer.ID)); got.Status != SpecProposed {
		t.Fatalf("the refused Build it left the spec %s", got.Status)
	}
	// Changes, the same way.
	b.Status = BuildSucceeded
	if err := st.UpdateBuild(ctx, b); err != nil {
		t.Fatal(err)
	}
	ch := must(st.ProposeChange(ctx, pr.ID, "bigger font"))
	c, cb, err := st.QueueChangeBuild(ctx, ch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != ChangeAccepted || cb.Kind != BuildChange || cb.ChangeID != ch.ID {
		t.Fatalf("queued %+v, %+v", c, cb)
	}
	if got := must(st.Project(ctx, pr.ID)); got.Status != ProjectChanging {
		t.Fatalf("project %s", got.Status)
	}
	// A change accepted while a build is active is accepted and waits: no
	// build is made, and the one it waits for is returned.
	ch2 := must(st.ProposeChange(ctx, pr.ID, "smaller font"))
	c2, waits, err := st.QueueChangeBuild(ctx, ch2.ID)
	if err != nil {
		t.Fatalf("a change accepted while a build is active: %v", err)
	}
	if c2.Status != ChangeAccepted || waits.ID != cb.ID || waits.ChangeID == ch2.ID {
		t.Fatalf("accepted %+v, waiting for %+v", c2, waits)
	}
	if builds := must(st.BuildsOf(ctx, pr.ID)); len(builds) != 2 {
		t.Fatalf("%d builds: a build was made for the waiting change", len(builds))
	}
	// One plan at a time: it waits until the change being built is done.
	if _, err := st.NextAcceptedChange(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a change waiting while the one before is built: %v", err)
	}
	if err := st.MarkChangeDone(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	if next := must(st.NextAcceptedChange(ctx, pr.ID)); next.ID != ch2.ID {
		t.Fatalf("the change waiting is %s", next.ID)
	}
	if _, _, err := st.QueueChangeBuild(ctx, ch.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("an accepted change queued again: %v", err)
	}
}

func TestMalformedIDsAreNotFound(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	for _, id := range []string{"", "x", "' OR 1=1 --", strings.Repeat("a", 36)} {
		if _, err := st.Project(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Project(%q): %v", id, err)
		}
		if _, err := st.Spec(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Spec(%q): %v", id, err)
		}
		if _, err := st.Change(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Change(%q): %v", id, err)
		}
		if _, err := st.Build(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Build(%q): %v", id, err)
		}
		if _, err := st.CreateBuild(ctx, Build{ProjectID: id, Kind: BuildInitial}); !errors.Is(err, ErrNotFound) {
			t.Errorf("CreateBuild(%q): %v", id, err)
		}
	}
}
