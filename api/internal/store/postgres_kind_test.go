package store

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// A spec keeps its kind, a landing page or a web app; a kind of "" is a web
// app, and any other is refused before anything is kept.
func TestASpecKeepsItsKind(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := must(st.UpsertGoogleUser(ctx, "kind@example.com", "Kind", "sub-kind"))
	pr := must(st.CreateProject(ctx, u.ID, "Crumb & Co."))

	landing := must(st.ProposeSpec(ctx, pr.ID, SpecLandingPage, "Crumb & Co.", "The bakery on one page.", "# Crumb & Co.", nil))
	if landing.Kind != SpecLandingPage || !landing.IsLandingPage() {
		t.Fatalf("proposed %+v", landing)
	}
	for _, read := range []Spec{must(st.Spec(ctx, landing.ID)), must(st.LatestSpec(ctx, pr.ID))} {
		if read.Kind != SpecLandingPage {
			t.Fatalf("read back as %q", read.Kind)
		}
	}
	// What else writes a spec keeps its kind.
	if s := must(st.ChooseSpecPalette(ctx, landing.ID, Palette{Name: "Warm crust"})); s.Kind != SpecLandingPage {
		t.Fatalf("with its palette it is %q", s.Kind)
	}

	none := must(st.ProposeSpec(ctx, pr.ID, "", "Crumb & Co.", "s", "m", nil))
	if none.Kind != SpecWebApp || none.IsLandingPage() || none.Version != 2 {
		t.Fatalf("a spec of no kind is %+v", none)
	}
	if _, err := st.ProposeSpec(ctx, pr.ID, "website", "Crumb & Co.", "s", "m", nil); err == nil {
		t.Fatal("a kind that is none was kept")
	}
	if latest := must(st.LatestSpec(ctx, pr.ID)); latest.Version != 2 {
		t.Fatalf("after a refused kind the newest is %d", latest.Version)
	}
}

// A spec saved before kinds reads as a web app once the migration has run,
// and the column refuses a kind that is none.
func TestASpecFromBeforeKindsIsAWebApp(t *testing.T) {
	url := testDatabase(t)
	migrateBefore(t, url, 12)
	ctx := context.Background()
	conn := must(pgx.Connect(ctx, url))
	user, project, spec := newID(), newID(), newID()
	for _, q := range []string{
		`INSERT INTO users (id, email, name, google_sub) VALUES ('` + user + `', 'old@example.com', 'Old', 'sub-old')`,
		`INSERT INTO projects (id, user_id, name, slug) VALUES ('` + project + `', '` + user + `', 'Old bakery', 'old-bakery')`,
		`INSERT INTO specs (id, project_id, version, title, summary, markdown, status)
		 VALUES ('` + spec + `', '` + project + `', 1, 'Bakery', 's', 'm', 'proposed')`,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_ = conn.Close(ctx)

	st, err := OpenPostgres(ctx, url) // applies 0012
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if s := must(st.Spec(ctx, spec)); s.Kind != SpecWebApp {
		t.Fatalf("a spec from before kinds is %q", s.Kind)
	}
	if _, err := st.pool.Exec(ctx, "UPDATE specs SET kind = 'shop' WHERE id = $1", spec); err == nil {
		t.Fatal("the column took a kind that is none")
	}
}
