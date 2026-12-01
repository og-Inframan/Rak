package kit

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// testDatabase makes a database of the test's own on the server
// RAK_TEST_DATABASE_URL names (an admin's URL, as internal/store's tests take
// it) and drops it afterwards. Without it the test is skipped.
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
	name := fmt.Sprintf("rak_kit_test_%d", time.Now().UnixNano())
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

// testPool is a pool on a database of the test's own with RAK's schema (as
// the api migrates it) and the kit's.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := testDatabase(t)
	ctx := context.Background()
	st, err := store.OpenPostgres(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

// addProject is a project of RAK's, live at liveURL ("" for one not live).
func addProject(t *testing.T, pool *pgxpool.Pool, slug, liveURL string) {
	t.Helper()
	ctx := context.Background()
	var user string
	err := pool.QueryRow(ctx, `INSERT INTO users (id, email, google_sub) VALUES (gen_random_uuid(), $1, $1)
		ON CONFLICT (google_sub) DO UPDATE SET email = EXCLUDED.email RETURNING id`, "owner@example.com").Scan(&user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, user_id, name, slug, live_url) VALUES (gen_random_uuid(), $1, $2, $2, $3)`,
		user, slug, liveURL); err != nil {
		t.Fatal(err)
	}
}

func TestTheKitsMigrationsRunOnceWhoeverStarts(t *testing.T) {
	dbURL := testDatabase(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- Migrate(ctx, pool)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a kit starting with the others: %v", err)
		}
	}
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, "SELECT name FROM kit_migrations ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != len(ms) || names[0] != "0001_kit.sql" {
		t.Fatalf("recorded %v, embedded %d", names, len(ms))
	}
	if !sort.StringsAreSorted(names) {
		t.Fatalf("not in name order: %v", names)
	}
	// Migrating again changes nothing, and the files may run again as well.
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if _, err := pool.Exec(ctx, m.sql); err != nil {
			t.Fatalf("%s does not run again: %v", m.name, err)
		}
	}
	for _, table := range []string{"kit_usage", "kit_signins", "kit_signin_codes"} {
		var n int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
	}
}

func TestMigrationsAreInNameOrder(t *testing.T) {
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 || ms[0].name != "0001_kit.sql" {
		t.Fatalf("%+v", ms)
	}
	for i := 1; i < len(ms); i++ {
		if ms[i-1].name >= ms[i].name {
			t.Fatalf("%s before %s", ms[i-1].name, ms[i].name)
		}
	}
}

func TestThePostgresAppDirectory(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	clock := &testClock{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	billing := newFakeBilling()
	apps := NewPostgresApps(pool, billing, clock.Now)
	addProject(t, pool, "bakery", "https://Bakery-RAK.prod.example/some/path?x=1")
	addProject(t, pool, "not-yet", "")
	var projectID, owner string
	if err := pool.QueryRow(ctx, "SELECT id::text, user_id::text FROM projects WHERE slug = 'bakery'").Scan(&projectID, &owner); err != nil {
		t.Fatal(err)
	}
	billing.setPlan(owner, plans.GoLive, clock.Now())
	app, err := apps.App(ctx, "bakery")
	if err != nil {
		t.Fatal(err)
	}
	if app.Slug != "bakery" || len(app.Origins) != 1 || app.Origins[0] != "https://bakery-rak.prod.example" {
		t.Fatalf("the live address's origin: %+v", app)
	}
	if app.ProjectID != projectID || app.Owner != owner || app.Plan != plans.Of(plans.GoLive) {
		t.Fatalf("the app's project, owner and plan: %+v, want %s, %s on Go Live", app, projectID, owner)
	}
	if !app.Allows("https://bakery-rak.prod.example/api/auth/google/callback") {
		t.Fatal("the app's own page is not allowed")
	}
	app, err = apps.App(ctx, "not-yet")
	if err != nil || len(app.Origins) != 0 {
		t.Fatalf("a project not live yet has no origins: %+v %v", app, err)
	}
	if _, err := apps.App(ctx, "nobody"); !errors.Is(err, ErrUnknownApp) {
		t.Fatalf("no such project: %v", err)
	}
	// The plan is the owner's, kept a minute; the project is read each
	// time, so an app that goes live is served from its address at once.
	billing.setPlan(owner, plans.Pro, clock.Now())
	if _, err := pool.Exec(ctx, "UPDATE projects SET live_url = 'https://bakery.example' WHERE slug = 'bakery'"); err != nil {
		t.Fatal(err)
	}
	app, err = apps.App(ctx, "bakery")
	if err != nil || app.Plan.ID != plans.GoLive || len(app.Origins) != 1 || app.Origins[0] != "https://bakery.example" || billing.reads() != 1 {
		t.Fatalf("within the minute: %+v %v, %d plan reads", app, err, billing.reads())
	}
	clock.Advance(planLifetime)
	if app, err = apps.App(ctx, "bakery"); err != nil || app.Plan.ID != plans.Pro {
		t.Fatalf("a minute on: %+v %v", app, err)
	}
	// A plan that cannot be read is the app's PlanError: the app is still
	// read, and given no plan.
	billing.setFail("Account", errors.New("the database went away"))
	clock.Advance(planLifetime)
	app, err = apps.App(ctx, "bakery")
	if err != nil || app.PlanError == nil || app.Plan.PhoneCodes || len(app.Origins) != 1 {
		t.Fatalf("an app whose plan cannot be read: %+v %v, want it read with its PlanError", app, err)
	}
	billing.setFail("Account", nil)
	if app, err = apps.App(ctx, "bakery"); err != nil || app.PlanError != nil || app.Plan.ID != plans.Pro {
		t.Fatalf("once the plan can be read: %+v %v", app, err)
	}
}

func TestThePostgresQuota(t *testing.T) {
	pool := testPool(t)
	q := NewPostgresQuota(pool)
	testQuota(t, q, func(slug, kind string, day time.Time) int64 {
		n, err := q.Used(context.Background(), slug, kind, day)
		if err != nil {
			t.Fatal(err)
		}
		return n
	})

	// Takes at once never pass the limit together.
	ctx := context.Background()
	day := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	var mu sync.Mutex
	took := 0
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := q.Take(ctx, "busy", KindSignIn, 1, 25, day)
			if err != nil {
				t.Error(err)
				return
			}
			if ok {
				mu.Lock()
				took++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if n, _ := q.Used(ctx, "busy", KindSignIn, day); took != 25 || n != 25 {
		t.Fatalf("%d takes at once with a limit of 25: %d taken, %d counted", 40, took, n)
	}
}

func TestThePostgresAuthStore(t *testing.T) {
	testAuthStore(t, NewPostgresAuthStore(testPool(t)))
}

func TestTheMemoryAuthStore(t *testing.T) {
	testAuthStore(t, &MemoryAuthStore{})
}

// testAuthStore is what every AuthStore does.
func testAuthStore(t *testing.T, st AuthStore) {
	t.Helper()
	ctx := context.Background()
	at := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	p := PendingSignIn{StateHash: hashOf("state-1"), Slug: "bakery", ReturnTo: "https://bakery.example/cb?x=1",
		AppState: "app-state-1", CodeChallenge: pkceChallenge("v"), Nonce: "n", Verifier: "kit-verifier", ExpiresAt: at}
	if err := st.SavePending(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePending(ctx, p); err == nil {
		t.Fatal("a second sign-in of one state is kept")
	}
	got, err := st.TakePending(ctx, hashOf("state-1"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Slug != p.Slug || got.ReturnTo != p.ReturnTo || got.AppState != p.AppState || got.CodeChallenge != p.CodeChallenge ||
		got.Nonce != p.Nonce || got.Verifier != p.Verifier || !got.ExpiresAt.Equal(at) {
		t.Fatalf("took %+v", got)
	}
	if _, err := st.TakePending(ctx, hashOf("state-1")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a sign-in taken twice: %v", err)
	}
	if _, err := st.TakePending(ctx, hashOf("never")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a state never kept: %v", err)
	}

	id := Identity{Provider: "google", Subject: "1098765", Email: "rosa@example.com", EmailVerified: true, Name: "Rosa", Picture: "https://pic.example/r.png"}
	c := SignInCode{CodeHash: hashOf("code-1"), Slug: "bakery", CodeChallenge: pkceChallenge("v"), Identity: id, ExpiresAt: at}
	if err := st.SaveCode(ctx, c); err != nil {
		t.Fatal(err)
	}
	gc, err := st.TakeCode(ctx, hashOf("code-1"))
	if err != nil {
		t.Fatal(err)
	}
	if gc.Slug != "bakery" || gc.CodeChallenge != c.CodeChallenge || gc.Identity != id || !gc.ExpiresAt.Equal(at) {
		t.Fatalf("took %+v", gc)
	}
	if _, err := st.TakeCode(ctx, hashOf("code-1")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a code taken twice: %v", err)
	}

	// Sweep deletes what expired before, and keeps the rest.
	old := p
	old.StateHash, old.ExpiresAt = hashOf("old"), at.Add(-2*time.Hour)
	fresh := p
	fresh.StateHash, fresh.ExpiresAt = hashOf("fresh"), at.Add(time.Hour)
	oldCode := c
	oldCode.CodeHash, oldCode.ExpiresAt = hashOf("old-code"), at.Add(-2*time.Hour)
	for _, err := range []error{st.SavePending(ctx, old), st.SavePending(ctx, fresh), st.SaveCode(ctx, oldCode)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Sweep(ctx, at.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TakePending(ctx, hashOf("old")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired sign-in is kept past the sweep: %v", err)
	}
	if _, err := st.TakeCode(ctx, hashOf("old-code")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired code is kept past the sweep: %v", err)
	}
	if _, err := st.TakePending(ctx, hashOf("fresh")); err != nil {
		t.Fatalf("a sign-in not expired is swept: %v", err)
	}
}

// A project of several apps signs in from each app's address (the apps
// table's url, which a release records), read each time; projects.apps,
// which nothing writes any more, is not read.
func TestThePostgresAppDirectoryAllowsEveryAppsAddress(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	clock := &testClock{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	apps := NewPostgresApps(pool, newFakeBilling(), clock.Now)
	addProject(t, pool, "shop", "https://web-shop.prod.example")
	if _, err := pool.Exec(ctx, `INSERT INTO apps (project_id, name, title, position)
		SELECT id, 'partner', 'Partner app', 1 FROM projects WHERE slug = 'shop'`); err != nil {
		t.Fatal(err)
	}
	// A stale projects.apps naming another address is not believed.
	if _, err := pool.Exec(ctx, `UPDATE projects SET apps = $1::jsonb WHERE slug = 'shop'`,
		`[{"name":"admin","title":"Owner","for":"The owner.","url":"https://admin-shop.prod.example"}]`); err != nil {
		t.Fatal(err)
	}
	app, err := apps.App(ctx, "shop")
	if err != nil || len(app.Origins) != 1 || app.Origins[0] != "https://web-shop.prod.example" {
		t.Fatalf("an app with no address yet: %+v %v", app, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE apps SET url = 'https://partner-shop.prod.example' WHERE name = 'partner'`); err != nil {
		t.Fatal(err)
	}
	app, err = apps.App(ctx, "shop")
	if err != nil || !app.Allows("https://partner-shop.prod.example/api/auth/google/callback") || !app.Allows("https://web-shop.prod.example/") {
		t.Fatalf("once released: %+v %v", app, err)
	}
	if app.Allows("https://admin-shop.prod.example/") {
		t.Fatal("an address of no app is allowed")
	}
}

// A project's own domains (RAK's app_domains) sign in to its app too, once
// RAK writes them into the app: a domain still waiting for its DNS or its
// certificate is no origin.
func TestThePostgresAppDirectoryAllowsTheAppsOwnDomains(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	clock := &testClock{t: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	apps := NewPostgresApps(pool, newFakeBilling(), clock.Now)
	addProject(t, pool, "bakery", "https://web-bakery.prod.example")
	var projectID string
	if err := pool.QueryRow(ctx, "SELECT id::text FROM projects WHERE slug = 'bakery'").Scan(&projectID); err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct{ domain, state string }{
		{"bakery.example.com", "live"}, {"www.bakery.example.com", "connecting"},
		{"waiting.example.com", "dns"}, {"gone.example.com", "detached"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO app_domains (project_id, domain, state) VALUES ($1, $2, $3)`,
			projectID, d.domain, d.state); err != nil {
			t.Fatal(err)
		}
	}
	app, err := apps.App(ctx, "bakery")
	if err != nil {
		t.Fatal(err)
	}
	want := "https://web-bakery.prod.example https://bakery.example.com https://www.bakery.example.com"
	if got := strings.Join(app.Origins, " "); got != want {
		t.Fatalf("the origins are %s, want %s", got, want)
	}
	if !app.Allows("https://bakery.example.com/api/auth/google/callback") || app.Allows("https://waiting.example.com/") {
		t.Fatalf("own domains: %+v", app.Origins)
	}
	// A database from before own domains has none.
	if _, err := pool.Exec(ctx, "DROP TABLE app_domains"); err != nil {
		t.Fatal(err)
	}
	if app, err = apps.App(ctx, "bakery"); err != nil || len(app.Origins) != 1 {
		t.Fatalf("with no own domains table: %+v %v", app, err)
	}
}
