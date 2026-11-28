package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMovesOntoTheEngineQueueRunOneAtATimeAndEnd(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	bakery := newProject(t, st, u, "Bakery")
	salon := newProject(t, st, u, "Salon")
	site := newProject(t, st, u, "Site")

	// Every project starts with no server, as 0022 adds the column where
	// 0021 has not.
	if b, err := st.ProjectBackend(ctx, bakery.ID); err != nil || b != BackendNone {
		t.Fatalf("a new project's backend %q %v", b, err)
	}
	for _, p := range []Project{bakery, salon} {
		if err := st.SetProjectBackend(ctx, p.ID, BackendGo); err != nil {
			t.Fatal(err)
		}
		exec(t, st, "UPDATE projects SET repo_full_name = $2 WHERE id = $1", p.ID, "rak-apps/"+p.Slug)
	}
	if err := st.SetProjectBackend(ctx, bakery.ID, "rust"); err == nil {
		t.Fatal("a backend that is none was kept")
	}
	if ids := must(st.GoProjectIDs(ctx)); len(ids) != 2 || ids[0] != bakery.ID || ids[1] != salon.ID {
		t.Fatalf("the Go projects %v", ids)
	}
	if got := must(st.ProjectBackends(ctx, []string{bakery.ID, site.ID, "nope"})); got[bakery.ID] != BackendGo || got[site.ID] != BackendNone || len(got) != 2 {
		t.Fatalf("the backends %v", got)
	}

	// A project with no Go backend is refused, and nothing of the ask is kept.
	_, err := st.QueueEngineMigrations(ctx, []MigrationAsk{{ProjectID: bakery.ID, Reason: "first"}, {ProjectID: site.ID}})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("a project with no server was queued: %v", err)
	}
	if _, err := st.QueueEngineMigrations(ctx, []MigrationAsk{{ProjectID: newID()}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a project that is not there: %v", err)
	}
	if n := must(st.EngineMigrationCounts(ctx)); n[MigrationQueued] != 0 {
		t.Fatalf("a refused ask kept a move: %v", n)
	}

	boss := newUser(t, st, "boss@rak.example")
	queued := must(st.QueueEngineMigrations(ctx, []MigrationAsk{
		{ProjectID: bakery.ID, Reason: "  The first app to move  ", AskedBy: boss.ID, AskedByEmail: boss.Email},
		{ProjectID: salon.ID, Reason: "The second", AskedBy: boss.ID, AskedByEmail: boss.Email},
	}))
	if len(queued) != 2 || queued[0].State != MigrationQueued || queued[0].Reason != "The first app to move" ||
		queued[0].AskedBy != boss.ID || queued[0].AskedByEmail != boss.Email || len(queued[0].OldTables) != 0 {
		t.Fatalf("queued %+v", queued)
	}
	// Asked again, a project keeps the move it has.
	again := must(st.QueueEngineMigrations(ctx, []MigrationAsk{{ProjectID: bakery.ID, Reason: "again"}}))
	if len(again) != 1 || again[0].ID != queued[0].ID {
		t.Fatalf("asked again %+v", again)
	}

	// The bakery has a build under way: the first in line waits for it, and
	// nothing starts.
	spec := must(st.ProposeSpec(ctx, bakery.ID, SpecWebApp, "Cakes", "s", "m", nil))
	must(st.AcceptSpec(ctx, spec.ID))
	busy := must(st.CreateBuild(ctx, Build{ProjectID: bakery.ID, Kind: BuildInitial, SpecID: spec.ID}))
	if m, started, err := st.StartNextEngineMigration(ctx); err != nil || started {
		t.Fatalf("started behind a build: %+v %v", m, err)
	}
	if m := must(st.EngineMigration(ctx, queued[0].ID)); m.Waiting == "" || m.State != MigrationQueued {
		t.Fatalf("the waiting move %+v", m)
	}
	busy.Status = BuildSucceeded
	if err := st.UpdateBuild(ctx, busy); err != nil {
		t.Fatal(err)
	}

	m, started, err := st.StartNextEngineMigration(ctx)
	if err != nil || !started || m.ID != queued[0].ID || m.State != MigrationRunning || m.BuildID == "" || m.StartedAt == nil || m.Waiting != "" {
		t.Fatalf("the first move %+v %v %v", m, started, err)
	}
	b := must(st.Build(ctx, m.BuildID))
	if b.Kind != BuildMoveToEngine || b.Status != BuildQueued || b.Stage != StageRepo || b.Step != 0 || b.ProjectID != bakery.ID {
		t.Fatalf("its build %+v", b)
	}
	if got := must(st.EngineMigrationOfBuild(ctx, b.ID)); got.ID != m.ID {
		t.Fatalf("the build's move %+v", got)
	}
	// One runs at a time: the salon waits its turn.
	if _, started, err := st.StartNextEngineMigration(ctx); err != nil || started {
		t.Fatalf("a second started: %v %v", started, err)
	}
	if err := st.SetEngineMigrationTables(ctx, m.ID, []string{"orders", "products"}); err != nil {
		t.Fatal(err)
	}
	if got := must(st.EngineMigration(ctx, m.ID)); len(got.OldTables) != 2 || got.OldTables[1] != "products" {
		t.Fatalf("its tables %+v", got)
	}

	// Ended live, the bakery's backend is the engine's, in the same write.
	if err := st.FinishEngineMigration(ctx, m.ID, MigrationRunning, "", "", 0); err == nil {
		t.Fatal("a move ended as running")
	}
	if err := st.FinishEngineMigration(ctx, m.ID, MigrationLive, "Moved: 3 routes.", "ignored", 2_500_000); err != nil {
		t.Fatal(err)
	}
	live := must(st.EngineMigration(ctx, m.ID))
	if live.State != MigrationLive || live.Report != "Moved: 3 routes." || live.Error != "" || live.CostMicros != 2_500_000 || live.FinishedAt == nil {
		t.Fatalf("the live move %+v", live)
	}
	if b := must(st.ProjectBackend(ctx, bakery.ID)); b != BackendEngine {
		t.Fatalf("the bakery's backend %q", b)
	}
	// Ended twice, it stays as it ended first.
	if err := st.FinishEngineMigration(ctx, m.ID, MigrationFailed, "no", "no", 0); err != nil {
		t.Fatal(err)
	}
	if got := must(st.EngineMigration(ctx, m.ID)); got.State != MigrationLive {
		t.Fatalf("ended again %+v", got)
	}
	// An app moved is not moved again.
	if _, err := st.QueueEngineMigrations(ctx, []MigrationAsk{{ProjectID: bakery.ID}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("a moved app was queued again: %v", err)
	}

	// The salon's turn; it fails, and keeps its Go backend.
	m2, started, err := st.StartNextEngineMigration(ctx)
	if err != nil || !started || m2.ProjectID != salon.ID {
		t.Fatalf("the second move %+v %v", m2, err)
	}
	if err := st.FinishEngineMigration(ctx, m2.ID, MigrationFailed, "Release 4 failed.", "The app's release failed.", 0); err != nil {
		t.Fatal(err)
	}
	if b := must(st.ProjectBackend(ctx, salon.ID)); b != BackendGo {
		t.Fatalf("a failed move changed the backend: %q", b)
	}
	// It can be asked again, and its newest is the one read.
	re := must(st.QueueEngineMigrations(ctx, []MigrationAsk{{ProjectID: salon.ID, Reason: "Once more"}}))
	latest := must(st.LatestEngineMigrations(ctx, []string{bakery.ID, salon.ID, site.ID}))
	if latest[salon.ID].ID != re[0].ID || latest[bakery.ID].ID != m.ID || len(latest) != 2 {
		t.Fatalf("the newest moves %+v", latest)
	}

	// A move whose project is no longer on Go by its turn fails, and the
	// next in line starts.
	cafe := newProject(t, st, u, "Cafe")
	must0(t, st.SetProjectBackend(ctx, cafe.ID, BackendGo))
	must(st.QueueEngineMigrations(ctx, []MigrationAsk{{ProjectID: cafe.ID}}))
	must0(t, st.SetProjectBackend(ctx, salon.ID, BackendEngine))
	m3, started, err := st.StartNextEngineMigration(ctx)
	if err != nil || !started || m3.ProjectID != cafe.ID {
		t.Fatalf("past one no longer on Go: %+v %v %v", m3, started, err)
	}
	if got := must(st.EngineMigration(ctx, re[0].ID)); got.State != MigrationFailed || got.Error == "" {
		t.Fatalf("the move of an app no longer on Go %+v", got)
	}

	// The list: newest first, paged, filtered by state and project.
	rows, total, err := st.EngineMigrations(ctx, EngineMigrationQuery{Page: Page{Page: 1, Limit: 2}})
	if err != nil || total != 4 || len(rows) != 2 || rows[0].ProjectID != cafe.ID {
		t.Fatalf("the list %d %+v %v", total, rows, err)
	}
	rows, total, _ = st.EngineMigrations(ctx, EngineMigrationQuery{State: MigrationFailed})
	if total != 2 || len(rows) != 2 {
		t.Fatalf("the failed %d %+v", total, rows)
	}
	rows, total, _ = st.EngineMigrations(ctx, EngineMigrationQuery{ProjectID: bakery.ID})
	if total != 1 || rows[0].ID != m.ID {
		t.Fatalf("the bakery's %d %+v", total, rows)
	}
	n := must(st.EngineMigrationCounts(ctx))
	if n[MigrationLive] != 1 || n[MigrationFailed] != 2 || n[MigrationRunning] != 1 || n[MigrationQueued] != 0 || n[MigrationStopped] != 0 {
		t.Fatalf("the counts %v", n)
	}
}

func TestAMovedMomentIsKept(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "ana@bakery.example")
	p := newProject(t, st, u, "Bakery")
	msg := must(st.AddMessage(ctx, Message{ProjectID: p.ID, Role: RoleAssistant, Kind: KindNotice, Text: "Moved.",
		Data: []byte(`{"event":"moved","build_id":"b","build_kind":"move_to_engine","sentence":"Moved."}`)}))
	ok, err := st.ClaimMoment(ctx, Moment{MessageID: msg.ID, ProjectID: p.ID, UserID: u.ID, Kind: MomentMoved, At: time.Now()})
	if err != nil || !ok {
		t.Fatalf("a moved moment %v %v", ok, err)
	}
}
