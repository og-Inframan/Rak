package store

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestTheAppsTableMigration applies every migration before 0029, keeps
// projects with their apps in projects.apps and Android apps as they were,
// then migrates: every project has its main app, each app it had is a row
// in its order with its address, an Android app's app it did not list is
// made, and a project made afterwards, even by a release from before that
// knows no apps table, has its main app.
func TestTheAppsTableMigration(t *testing.T) {
	url := testDatabase(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`CREATE TABLE rak_schema_migrations (version integer PRIMARY KEY, name text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now())`)
	for _, m := range must(loadMigrations()) {
		if m.version >= 29 {
			break
		}
		exec(m.sql)
		exec("INSERT INTO rak_schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name)
	}
	user := newID()
	exec("INSERT INTO users (id, email, google_sub) VALUES ($1, 'apps@example.com', 'apps')", user)
	shop, plain := newID(), newID()
	exec(`INSERT INTO projects (id, user_id, name, slug, status, apps) VALUES ($1, $2, 'Shop', 'shop', 'live', $3::jsonb)`, shop, user,
		`[{"name":"partner","title":"Partner app","for":"Shopkeepers.","url":"https://partner-shop.example"},
		  {"name":"rider","title":"Rider app","for":"Riders."}]`)
	exec(`INSERT INTO projects (id, user_id, name, slug) VALUES ($1, $2, 'Plain', 'plain')`, plain, user)
	for _, a := range []struct{ app, pkg string }{{"", "live.inframan.shop"}, {"partner", "live.inframan.shop.partner"}, {"staff", "live.inframan.shop.staff"}} {
		exec(`INSERT INTO android_apps (project_id, app, package_id, app_name, launcher_name) VALUES ($1, $2, $3, 'Shop', 'Shop')`,
			shop, a.app, a.pkg)
	}

	st, err := OpenPostgres(ctx, url) // migrates
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	got := must(st.Project(ctx, shop))
	want := []App{
		{Name: "partner", Title: "Partner app", For: "Shopkeepers.", URL: "https://partner-shop.example"},
		{Name: "rider", Title: "Rider app", For: "Riders."},
		{Name: "staff", Title: "staff"},
	}
	if len(got.Apps) != len(want) {
		t.Fatalf("the shop's apps: %+v", got.Apps)
	}
	for i := range want {
		if got.Apps[i] != want[i] {
			t.Fatalf("the shop's app %d: %+v, not %+v", i, got.Apps[i], want[i])
		}
	}
	if p := must(st.Project(ctx, plain)); len(p.Apps) != 0 || p.Apps == nil {
		t.Fatalf("a project of one app has %#v", p.Apps)
	}
	// Two projects' main apps and the shop's three.
	if n := must(appsOfUser(ctx, st.pool, user)); n != 5 {
		t.Fatalf("the account's apps: %d", n)
	}
	// A project made as a release from before makes one has its main app.
	third := newID()
	exec(`INSERT INTO projects (id, user_id, name, slug) VALUES ($1, $2, 'Third', 'third')`, third, user)
	var mains int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM apps WHERE name = '' AND project_id = ANY($1::uuid[])",
		[]string{shop, plain, third}).Scan(&mains); err != nil || mains != 3 {
		t.Fatalf("main apps: %d %v", mains, err)
	}
	// An Android app is one of the project's apps.
	if _, _, err := st.CreateAndroidApp(ctx, AndroidApp{ProjectID: plain, App: "ghost", PackageID: "live.inframan.ghost",
		AppName: "G", LauncherName: "G"}); err == nil {
		t.Fatal("an Android app of an app the project does not have was kept")
	}
	// Deleting a project deletes its apps.
	exec("DELETE FROM projects WHERE id = $1", shop)
	var left int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM apps WHERE project_id = $1", shop).Scan(&left); err != nil || left != 0 {
		t.Fatalf("a deleted project's apps: %d %v", left, err)
	}
}

// A plan's limit counts apps across the account's projects, a project's main
// app among them: a new project is one more app (CreateProjectWithin).
func TestANewProjectCountsAsAnApp(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := must(st.UpsertGoogleUser(ctx, "count@example.com", "Count", "sub-count"))
	pr := must(st.CreateProjectWithin(ctx, u.ID, "Shop", 3))
	giveApps(t, st, pr.ID, partner, App{Name: "rider", Title: "Rider app", For: "Riders."})
	if _, err := st.CreateProjectWithin(ctx, u.ID, "Second", 3); !errors.Is(err, ErrLimit) {
		t.Fatalf("a fourth app on room for three: %v", err)
	}
	if _, err := st.CreateProjectWithin(ctx, u.ID, "Second", 4); err != nil {
		t.Fatalf("a fourth app on room for four: %v", err)
	}
	// Renaming an app keeps it one.
	giveApps(t, st, pr.ID, App{Name: "partner", Title: "Seller app", For: "Sellers."})
	if n := must(appsOfUser(ctx, st.pool, u.ID)); n != 4 {
		t.Fatalf("the account's apps after a rename: %d", n)
	}
	got := must(st.Project(ctx, pr.ID))
	if len(got.Apps) != 2 || got.Apps[0].Title != "Seller app" || got.Apps[1].Name != "rider" {
		t.Fatalf("renamed, the shop's apps are %+v", got.Apps)
	}
}
