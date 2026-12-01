package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// liveVersionsProject is a project of u whose app is live, with its server as
// backend.
func liveVersionsProject(t *testing.T, st *Postgres, u User, name string, backend Backend) Project {
	t.Helper()
	ctx := context.Background()
	p := newProject(t, st, u, name)
	p.Status, p.RepoFullName, p.AppID, p.LiveURL = ProjectLive, "rak-apps/"+p.Slug, "app-"+p.Slug, "https://web-"+p.Slug+".example"
	if err := st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectBackend(ctx, p.ID, backend); err != nil {
		t.Fatal(err)
	}
	return must(st.Project(ctx, p.ID))
}

func sha(n byte) string { return strings.Repeat(string(rune('a'+n%6)), 40) }

func TestVersionsAreKeptOnceByTheirCommitNewestFirst(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p := liveVersionsProject(t, st, u, "Bakery", BackendEngine)
	t0 := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	v1 := must(st.AddVersion(ctx, Version{ProjectID: p.ID, Kind: VersionStep, Title: "Step 1 of 2: Menu", Step: 1,
		Commit: sha(0), Revision: 2, Backend: BackendEngine, LiveAt: t0}))
	again := must(st.AddVersion(ctx, Version{ProjectID: p.ID, Kind: VersionStep, Title: "Something else", Commit: strings.ToUpper(sha(0)), LiveAt: t0.Add(time.Hour)}))
	if again.ID != v1.ID || again.Title != "Step 1 of 2: Menu" {
		t.Fatalf("a version kept again by its commit: %+v, first %+v", again, v1)
	}
	v2 := must(st.AddVersion(ctx, Version{ProjectID: p.ID, Kind: VersionStep, Title: "Step 2 of 2: Orders", Step: 2,
		Commit: sha(1), Revision: 3, Backend: BackendEngine, LiveAt: t0.Add(time.Minute)}))
	vs := must(st.VersionsOf(ctx, p.ID))
	if len(vs) != 2 || vs[0].ID != v2.ID || vs[1].ID != v1.ID {
		t.Fatalf("versions %+v", vs)
	}
	if live, ok := LiveVersion(vs); !ok || live.ID != v2.ID {
		t.Fatalf("the live version %+v", live)
	}
	for _, bad := range []Version{
		{ProjectID: p.ID, Kind: "rewrite"},
		{ProjectID: p.ID, Kind: VersionRestore},
		{ProjectID: p.ID, Kind: VersionStep, Restores: v1.ID},
		{ProjectID: p.ID, Kind: VersionStep, Commit: "not-a-sha"},
		{ProjectID: p.ID, Kind: VersionStep, Backend: "rust"},
	} {
		if _, err := st.AddVersion(ctx, bad); err == nil {
			t.Fatalf("%+v was kept", bad)
		}
	}
}

func TestGoingBackUndoesTheVersionsAfterAndTheirChanges(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p := liveVersionsProject(t, st, u, "Bakery", BackendEngine)
	t0 := time.Now().Add(-time.Hour)
	add := func(v Version, at time.Duration) Version {
		v.ProjectID, v.LiveAt = p.ID, t0.Add(at)
		return must(st.AddVersion(ctx, v))
	}
	before := add(Version{Kind: VersionStep, Title: "Step 1 of 2", Step: 1, Commit: sha(0), Revision: 1, Backend: BackendNone}, 0)
	step2 := add(Version{Kind: VersionStep, Title: "Step 2 of 2", Step: 2, Commit: sha(1), Backend: BackendEngine, Revision: 2}, time.Minute)
	c := must(st.ProposeChangePlan(ctx, p.ID, ChangePlan{Title: "Seller portal", Description: "Sellers.", Steps: portalSteps}))
	c = must(st.AcceptChange(ctx, c.ID))
	c1 := add(Version{Kind: VersionChange, Title: "Seller portal, step 1 of 3", ChangeID: c.ID, ChangeStep: 1, Commit: sha(2), Backend: BackendEngine, Revision: 3}, 2*time.Minute)
	c2 := add(Version{Kind: VersionChange, Title: "Seller portal, step 2 of 3", ChangeID: c.ID, ChangeStep: 2, Commit: sha(3), Backend: BackendEngine, Revision: 4}, 3*time.Minute)
	vs := must(st.VersionsOf(ctx, p.ID))

	// What cannot be gone back to says why.
	for target, want := range map[string]string{
		c2.ID:     "This is the version live now.",
		before.ID: "Your app got its server and database after this version",
	} {
		v := must(st.Version(ctx, target))
		if why := RestoreProblem(p, vs, v); !strings.Contains(why, want) {
			t.Fatalf("going back to %s: %q", v.Title, why)
		}
		if _, _, err := st.QueueRestore(ctx, p.ID, target, u.ID); !errors.Is(err, ErrNotRestorable) || !strings.Contains(err.Error(), want) {
			t.Fatalf("going back to %s was queued: %v", v.Title, err)
		}
	}
	notLive := newProject(t, st, u, "Salon")
	if why := RestoreProblem(notLive, vs, step2); !strings.Contains(why, "not live yet") {
		t.Fatalf("a project not live: %q", why)
	}
	if _, _, err := st.QueueRestore(ctx, notLive.ID, step2.ID, u.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project's version: %v", err)
	}

	// While a build runs, no going back.
	running := must(st.CreateBuild(ctx, Build{ProjectID: p.ID, Kind: BuildChange, ChangeID: c.ID}))
	if _, _, err := st.QueueRestore(ctx, p.ID, step2.ID, u.ID); !errors.Is(err, ErrConflict) || errors.Is(err, ErrNotRestorable) {
		t.Fatalf("a going back beside a build: %v", err)
	}
	ended(t, st, running, BuildSucceeded, "", Build{})

	r, b := must2(st.QueueRestore(ctx, p.ID, step2.ID, u.ID))
	if b.Kind != BuildRestore || b.Status != BuildQueued || r.BuildID != b.ID || r.VersionID != step2.ID ||
		r.FromVersionID != c2.ID || r.Status != RestoreRunning || r.UserID != u.ID {
		t.Fatalf("queued %+v, build %+v", r, b)
	}
	if got := must(st.RestoreOfBuild(ctx, b.ID)); got.ID != r.ID {
		t.Fatalf("the build's going back %+v", got)
	}
	if got := must(st.LatestRestore(ctx, p.ID)); got.ID != r.ID {
		t.Fatalf("the latest going back %+v", got)
	}
	// A second while it runs: refused, as any build beside a build is.
	if _, _, err := st.QueueRestore(ctx, p.ID, c1.ID, u.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second going back: %v", err)
	}
	if err := st.SetRestoreCommit(ctx, r.ID, sha(4)); err != nil {
		t.Fatal(err)
	}

	done, made := must2(st.CompleteRestore(ctx, r.ID, Version{Revision: 5, Backend: BackendEngine}))
	if done.Status != RestoreDone || done.FinishedAt == nil || made.Kind != VersionRestore || made.Restores != step2.ID ||
		made.Commit != sha(4) || made.Revision != 5 || made.Title != "Went back to: Step 2 of 2" {
		t.Fatalf("done %+v, its version %+v", done, made)
	}
	vs = must(st.VersionsOf(ctx, p.ID))
	if live, _ := LiveVersion(vs); live.ID != made.ID || ContentOf(vs, live).ID != step2.ID {
		t.Fatalf("live %+v", live)
	}
	for _, v := range vs {
		undone := v.ID == c1.ID || v.ID == c2.ID
		if v.Undone() != undone || (undone && v.UndoneBy != made.ID) {
			t.Fatalf("%s undone %v by %q", v.Title, v.Undone(), v.UndoneBy)
		}
	}
	if got := must(st.Change(ctx, c.ID)); got.UndoneFrom != 1 || got.UndoneAt == nil {
		t.Fatalf("the change %+v", got)
	}
	// Done twice is done once.
	again, same := must2(st.CompleteRestore(ctx, r.ID, Version{Revision: 9}))
	if again.Status != RestoreDone || same.ID != made.ID {
		t.Fatalf("again %+v %+v", again, same)
	}
	// An undone version is no going back's.
	if why := RestoreProblem(must(st.Project(ctx, p.ID)), vs, must(st.Version(ctx, c1.ID))); !strings.Contains(why, "undone") {
		t.Fatalf("an undone version: %q", why)
	}
	// The same code again is nothing to go back to.
	if why := RestoreProblem(p, vs, must(st.Version(ctx, step2.ID))); why != "Your app is already this version." {
		t.Fatalf("the version live now: %q", why)
	}
}

func TestAGoingBackThatFailsUndoesNothing(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p := liveVersionsProject(t, st, u, "Bakery", BackendNone)
	t0 := time.Now().Add(-time.Hour)
	v1 := must(st.AddVersion(ctx, Version{ProjectID: p.ID, Kind: VersionStep, Title: "One", Commit: sha(0), LiveAt: t0}))
	v2 := must(st.AddVersion(ctx, Version{ProjectID: p.ID, Kind: VersionStep, Title: "Two", Commit: sha(1), LiveAt: t0.Add(time.Minute)}))
	r, _ := must2(st.QueueRestore(ctx, p.ID, v1.ID, ""))
	if err := st.FailRestore(ctx, r.ID, "The release failed."); err != nil {
		t.Fatal(err)
	}
	got := must(st.LatestRestore(ctx, p.ID))
	if got.Status != RestoreFailed || got.Error != "The release failed." || got.FinishedAt == nil {
		t.Fatalf("failed %+v", got)
	}
	if _, _, err := st.CompleteRestore(ctx, r.ID, Version{}); !errors.Is(err, ErrConflict) {
		t.Fatalf("a failed going back completed: %v", err)
	}
	for _, v := range must(st.VersionsOf(ctx, p.ID)) {
		if v.Undone() {
			t.Fatalf("%s undone", v.Title)
		}
	}
	_ = v2
}

// The builds' kinds after 0047: a going back beside 0046's walkthrough, each
// a build the database takes.
func TestEveryBuildKindIsTakenAfterTheVersionsMigration(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	for i, kind := range []BuildKind{BuildWalkthrough, BuildRestore, BuildMoveToEngine} {
		p := liveVersionsProject(t, st, u, fmt.Sprintf("Bakery %d", i), BackendEngine)
		b, err := st.CreateBuild(ctx, Build{ProjectID: p.ID, Kind: kind})
		if err != nil || b.Kind != kind {
			t.Fatalf("a %s build: %+v %v", kind, b, err)
		}
	}
}

func TestTheBackfillFindsTheVersionsBuildsPutLive(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p := liveVersionsProject(t, st, u, "Bakery", BackendEngine)
	sp := must(st.ProposeSpec(ctx, p.ID, SpecWebApp, "Bakery", "s", "# B", []Step{{Title: "Home"}, {Title: "Orders", Backend: true}, {Title: "Admin", Backend: true}}))
	sp = must(st.AcceptSpec(ctx, sp.ID))
	t0 := time.Now().Add(-3 * time.Hour)
	// Step 1, built alone, kept its merge.
	first := must(st.CreateBuild(ctx, Build{ProjectID: p.ID, Kind: BuildInitial, SpecID: sp.ID}))
	exec(t, st, `UPDATE builds SET status = 'succeeded', merged_sha = $2, revision = 2, finished_at = $3 WHERE id = $1`,
		first.ID, sha(0), t0)
	// Steps 2 and 3, in one run: their notices.
	steps := must(st.CreateBuild(ctx, Build{ProjectID: p.ID, Kind: BuildSteps, SpecID: sp.ID, Step: 2}))
	exec(t, st, `UPDATE builds SET status = 'succeeded', finished_at = $2 WHERE id = $1`, steps.ID, t0.Add(time.Hour))
	exec(t, st, `INSERT INTO build_events (build_id, stage, message, at) VALUES ($1, 'run', 'Gave the app its server and a database: step 2 needs them.', $2)`,
		steps.ID, t0.Add(10*time.Minute))
	for i, at := range []time.Duration{20 * time.Minute, 40 * time.Minute} {
		n := i + 2
		data := `{"event":"live","build_id":"` + steps.ID + `","build_kind":"steps","step":` + string(rune('0'+n)) + `,"steps":3,"title":"` +
			[]string{"Orders", "Admin"}[i] + `","sentence":"x"}`
		exec(t, st, `INSERT INTO messages (project_id, user_id, role, kind, text, data, notice_key, created_at)
			VALUES ($1, $2, 'assistant', 'notice', 'x', $3::jsonb, $4, $5)`, p.ID, u.ID, data, "task:"+steps.ID+":"+string(rune('0'+n)), t0.Add(at))
	}
	exec(t, st, "DELETE FROM versions")
	raw, err := os.ReadFile("migrations/0047_versions.sql")
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	backfill := body[strings.Index(body, "CREATE FUNCTION versions_backend_at"):]
	if _, err := st.pool.Exec(ctx, backfill); err != nil {
		t.Fatal(err)
	}
	vs := must(st.VersionsOf(ctx, p.ID))
	if len(vs) != 3 {
		t.Fatalf("versions %+v", vs)
	}
	want := []struct {
		title   string
		step    int
		commit  string
		backend Backend
	}{{"Step 3 of 3: Admin", 3, "", BackendEngine}, {"Step 2 of 3: Orders", 2, "", BackendEngine}, {"Step 1 of 3: Home", 1, sha(0), BackendNone}}
	for i, w := range want {
		v := vs[i]
		if v.Title != w.title || v.Step != w.step || v.Commit != w.commit || v.Backend != w.backend || v.Kind != VersionStep || v.SpecID != sp.ID {
			t.Fatalf("version %d %+v, want %+v", i, v, w)
		}
	}
	// Run again (a replica of before migrating beside it): nothing twice.
	exec(t, st, backfill)
	if n := len(must(st.VersionsOf(ctx, p.ID))); n != 3 {
		t.Fatalf("again: %d versions", n)
	}
}
