package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// migrateBefore applies the embedded migrations below version, as a
// database running RAK's release before it holds them.
func migrateBefore(t *testing.T, url string, version int) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `CREATE TABLE rak_schema_migrations (
		version    integer PRIMARY KEY,
		name       text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	for _, m := range must(loadMigrations()) {
		if m.version >= version {
			continue
		}
		if _, err := conn.Exec(ctx, m.sql); err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		if _, err := conn.Exec(ctx, "INSERT INTO rak_schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name); err != nil {
			t.Fatal(err)
		}
	}
}

// A project made before the steps agent (one application, its one builder
// named builder) whose step build is running as RAK is released: the
// migration that brings steps builds leaves its rows as they were, and the
// build goes on, and ends, as it would have.
func TestAProjectFromBeforeKeepsBuildingThroughTheMigration(t *testing.T) {
	url := testDatabase(t)
	migrateBefore(t, url, 5)
	ctx := context.Background()
	conn := must(pgx.Connect(ctx, url))
	user, project, spec, build := newID(), newID(), newID(), newID()
	for _, q := range []string{
		`INSERT INTO users (id, email, name, google_sub) VALUES ('` + user + `', 'old@example.com', 'Old', 'sub-old')`,
		`INSERT INTO projects (id, user_id, name, slug, status, repo_full_name, app_id, builder_service_id, live_url)
		 VALUES ('` + project + `', '` + user + `', 'A website for a jweleery store', 'a-website-for-a-jweleery-store-pgo5m',
		         'changing', 'rak-apps/a-website-for-a-jweleery-store-pgo5m', 'app-old', 'svc-builder',
		         'https://web-a-website.prod-f498af8b.alpha.inframan.live')`,
		`INSERT INTO specs (id, project_id, version, title, summary, markdown, status, steps)
		 VALUES ('` + spec + `', '` + project + `', 1, 'Jewellery', 's', 'm', 'accepted',
		         '[{"title":"Home","description":"d"},{"title":"Catalogue","description":"d"},{"title":"Orders","description":"d"}]')`,
		`INSERT INTO builds (id, project_id, kind, spec_id, step, attempt, status, stage, run_id, cost_micros,
		                    lease_owner, lease_until, started_at)
		 VALUES ('` + build + `', '` + project + `', 'step', '` + spec + `', 2, 1, 'running', 'run', 'run-old', 1500000,
		         'old-worker', clock_timestamp() - interval '1 minute', clock_timestamp())`,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	_ = conn.Close(ctx)

	st, err := OpenPostgres(ctx, url) // applies 0005 and after
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := must(st.Project(ctx, project))
	if p.StepsServiceID != "" || p.BuilderServiceID != "svc-builder" || p.BuilderAppID != "" || p.AppID != "app-old" {
		t.Fatalf("the project from before reads as %+v", p)
	}
	b := must(st.Build(ctx, build))
	if b.Kind != BuildStep || b.Step != 2 || b.RunID != "run-old" || b.Stage != StageRun || b.Status != BuildRunning ||
		b.FirstStep != 0 || b.LiveThrough != 0 || b.Task != "" || b.TaskSeq != 0 || b.PublishedPR != 0 {
		t.Fatalf("its build reads as %+v", b)
	}
	if got := must(st.BuildOfRun(ctx, "run-old")); got.ID != build {
		t.Fatalf("its run's build is %s", got.ID)
	}
	// Its lease ran out as the old process stopped: the new one takes it on
	// where it was, and ends it with the next step queued, a step build of
	// its own, as before.
	claimed, ok, err := st.ClaimBuild(ctx, "new-worker", time.Minute)
	if err != nil || !ok || claimed.ID != build || claimed.RunID != "run-old" || claimed.Stage != StageRun {
		t.Fatalf("claimed %+v, %v, %v", claimed, ok, err)
	}
	lctx := WithLeaseHolder(ctx, "new-worker")
	claimed.Stage, claimed.PRNumber = StagePullRequest, 9
	if err := st.UpdateBuild(lctx, claimed); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	claimed.Status, claimed.Stage, claimed.FinishedAt = BuildSucceeded, StageDone, &now
	next := must(st.FinishBuildAndQueue(lctx, claimed, Build{ProjectID: project, Kind: BuildStep, SpecID: spec, Step: 3}))
	if next.Kind != BuildStep || next.Step != 3 || next.Task != "" || next.FirstStep != 0 {
		t.Fatalf("the next build is %+v", next)
	}
	if done := must(st.Build(ctx, build)); done.Status != BuildSucceeded || done.PRNumber != 9 {
		t.Fatalf("the build from before ended as %+v", done)
	}
}

// A steps build: the steps after the first in one run, its task the state
// the orchestrator and the MCP server share.
func TestStepsBuilds(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "s@example.com"), "s")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", []Step{{Title: "a"}, {Title: "b"}, {Title: "c"}}))

	if _, err := st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildSteps, SpecID: spec.ID, Step: 1}); err == nil {
		t.Fatal("a steps build of step 1: step 1 is the first builder's")
	}
	if _, err := st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildStep, SpecID: spec.ID, Step: 2, Task: TaskStep}); err == nil {
		t.Fatal("a step build with a task")
	}
	b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildSteps, SpecID: spec.ID, Step: 2}))
	if b.FirstStep != 2 || b.Task != TaskStep || b.TaskSeq != 1 || b.LiveThrough != 0 || b.TasksLive != 0 {
		t.Fatalf("a steps build begins at its first step, its first task: %+v", b)
	}

	claimed, ok, err := st.ClaimBuild(ctx, "w", time.Minute)
	if err != nil || !ok || claimed.ID != b.ID {
		t.Fatalf("claimed %+v, %v, %v", claimed, ok, err)
	}
	lctx := WithLeaseHolder(ctx, "w")
	claimed.RunID, claimed.Stage = "run-steps", StageRun
	if err := st.UpdateBuild(lctx, claimed); err != nil {
		t.Fatal(err)
	}
	if got := must(st.BuildOfRun(ctx, "run-steps")); got.ID != b.ID {
		t.Fatalf("the run's build: %+v", got)
	}
	if _, err := st.BuildOfRun(ctx, "run-none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a run of no build: %v", err)
	}
	if _, err := st.BuildOfRun(ctx, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no run: %v", err)
	}

	// The builder says what it published for its task, while that is the
	// build's task; a later write of the build keeps it.
	if err := st.PublishTask(ctx, b.ID, 1, 12); err != nil {
		t.Fatal(err)
	}
	if err := st.PublishTask(ctx, b.ID, 7, 99); err != nil {
		t.Fatal(err)
	}
	if err := st.PublishTask(ctx, b.ID, 0, 3); err == nil {
		t.Fatal("a task numbered 0 published")
	}
	if err := st.PublishTask(ctx, newID(), 1, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a published task of no build: %v", err)
	}
	got := must(st.Build(ctx, b.ID))
	if got.PublishedPR != 12 || got.PublishedSeq != 1 {
		t.Fatalf("published %d for task %d", got.PublishedPR, got.PublishedSeq)
	}
	got.PublishedPR, got.PublishedSeq = 0, 0 // not the build's write to make
	got.LiveThrough, got.TasksLive, got.LastPR, got.TaskSeq, got.Step, got.Stage = 2, 1, 12, 2, 3, StageRun
	if err := st.UpdateBuild(lctx, got); err != nil {
		t.Fatal(err)
	}
	got = must(st.Build(ctx, b.ID))
	if got.PublishedPR != 12 || got.LiveThrough != 2 || got.TasksLive != 1 || got.LastPR != 12 || got.TaskSeq != 2 || got.Step != 3 {
		t.Fatalf("written %+v", got)
	}

	// A change the customer accepted meanwhile is the run's next task: no
	// other build is made for it while this one has it.
	ch := must(st.ProposeChange(ctx, pr.ID, "Add a gallery."))
	ch = must(st.AcceptChange(ctx, ch.ID))
	if next := must(st.NextAcceptedChange(ctx, pr.ID)); next.ID != ch.ID {
		t.Fatalf("the change waits: %+v", next)
	}
	got.Task, got.TaskChangeID, got.TaskSeq = TaskChange, ch.ID, 3
	if err := st.UpdateBuild(lctx, got); err != nil {
		t.Fatal(err)
	}
	if _, err := st.NextAcceptedChange(ctx, pr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a change the steps build has taken waits for another build: %v", err)
	}
	bad := got
	bad.Task, bad.TaskChangeID = TaskChange, ""
	if err := st.UpdateBuild(lctx, bad); err == nil {
		t.Fatal("a change task with no change")
	}
	bad = got
	bad.Task = "rebuild"
	if err := st.UpdateBuild(lctx, bad); err == nil {
		t.Fatal("a task that is none")
	}
	bad = got
	bad.LiveThrough = -1
	if err := st.UpdateBuild(lctx, bad); err == nil {
		t.Fatal("a count below 0")
	}

	// The fix of a release that failed, its failure kept for the server's
	// answer.
	got.Task, got.TaskChangeID, got.TaskError, got.TaskSeq, got.RunFixes = TaskFix, "", "release 4 failed: npm ERR!", 4, 1
	if err := st.UpdateBuild(lctx, got); err != nil {
		t.Fatal(err)
	}
	if fixed := must(st.Build(ctx, b.ID)); fixed.Task != TaskFix || fixed.TaskError != "release 4 failed: npm ERR!" || fixed.RunFixes != 1 {
		t.Fatalf("the fix task: %+v", fixed)
	}
	// The change, no longer the build's task, waits again for a build.
	if next := must(st.NextAcceptedChange(ctx, pr.ID)); next.ID != ch.ID {
		t.Fatalf("the change after the build let it go: %+v", next)
	}

	// The build ends with steps left: the next steps build is queued, and
	// gives way to the change waiting.
	now := time.Now()
	got.Status, got.Stage, got.FinishedAt, got.Task = BuildSucceeded, StageDone, &now, ""
	next := must(st.FinishBuildAndQueue(lctx, got, Build{ProjectID: pr.ID, Kind: BuildSteps, SpecID: spec.ID, Step: 3}))
	if next.Kind != BuildChange || next.ChangeID != ch.ID {
		t.Fatalf("the build queued after the steps build: %+v", next)
	}
}

// A task is a steps build's alone: an update cannot give another build one.
func TestOnlyAStepsBuildHasATask(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "t@example.com"), "t")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", []Step{{Title: "a"}, {Title: "b"}}))
	b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildStep, SpecID: spec.ID, Step: 2}))
	b.Task, b.TaskSeq = TaskStep, 1
	if err := st.UpdateBuild(ctx, b); err == nil {
		t.Fatal("a step build written with a task")
	}
	if got := must(st.Build(ctx, b.ID)); got.Task != "" {
		t.Fatalf("written %+v", got)
	}
}

// A build of one task keeps its run's report by its attempt: a pull
// request, or the builder's word that it changed nothing, and why. A report
// of another attempt is not kept, and the next attempt's run has reported
// nothing.
func TestAChangeBuildKeepsItsRunsReport(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "n@example.com"), "n")
	ch := must(st.AcceptChange(ctx, must(st.ProposeChange(ctx, pr.ID, "Build step 3.")).ID))
	b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildChange, ChangeID: ch.ID}))
	if b.Attempt != 1 || b.Reported() {
		t.Fatalf("a new build: %+v", b)
	}
	if err := st.PublishNone(ctx, b.ID, 2, "not this run's"); err != nil {
		t.Fatal(err)
	}
	if got := must(st.Build(ctx, b.ID)); got.Reported() || got.PublishedNone != "" {
		t.Fatalf("another attempt's report was kept: %+v", got)
	}
	if err := st.PublishNone(ctx, b.ID, 1, "  "); err == nil {
		t.Fatal("a report of nothing changed with no why")
	}
	if err := st.PublishNone(ctx, newID(), 1, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a report of no build: %v", err)
	}
	if err := st.PublishNone(ctx, b.ID, 1, " Step 3 is live already: PR #4 built steps 3 to 5. "); err != nil {
		t.Fatal(err)
	}
	got := must(st.Build(ctx, b.ID))
	if !got.Reported() || got.ReportedNone() != "Step 3 is live already: PR #4 built steps 3 to 5." || got.PublishedPR != 0 {
		t.Fatalf("the report: %+v", got)
	}
	// A pull request reported after replaces it.
	if err := st.PublishTask(ctx, b.ID, 1, 7); err != nil {
		t.Fatal(err)
	}
	if got = must(st.Build(ctx, b.ID)); got.PublishedPR != 7 || got.ReportedNone() != "" || !got.Reported() {
		t.Fatalf("a pull request after: %+v", got)
	}
	// The build's next attempt is a run that has reported nothing.
	got.Attempt = 2
	if err := st.UpdateBuild(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got = must(st.Build(ctx, b.ID)); got.Reported() {
		t.Fatalf("the next attempt: %+v", got)
	}
}

// A change a steps build failed at is that build's, as a change build that
// failed holds its change: it is not made again. One the build let go of as
// its run ended with work left waits for the next build.
func TestAChangeAStepsBuildFailedAtIsNotMadeAgain(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "f@example.com"), "f")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", []Step{{Title: "a"}, {Title: "b"}, {Title: "c"}}))
	for _, ended := range []BuildStatus{BuildFailed, BuildSucceeded} {
		ch := must(st.AcceptChange(ctx, must(st.ProposeChange(ctx, pr.ID, "Change "+string(ended)+".")).ID))
		must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildSteps, SpecID: spec.ID, Step: 2}))
		b, ok, err := st.ClaimBuild(ctx, "w", time.Minute)
		if err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
		lctx := WithLeaseHolder(ctx, "w")
		b.Task, b.TaskChangeID, b.TaskSeq, b.Stage = TaskChange, ch.ID, 2, StageRun
		if err := st.UpdateBuild(lctx, b); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		b.Status, b.FinishedAt = ended, &now
		if ended == BuildFailed {
			b.Task = TaskFix
		}
		if _, err := st.FinishBuildAndQueue(lctx, b, Build{}); err != nil && ended == BuildFailed {
			t.Fatal(err)
		}
		next, err := st.NextAcceptedChange(ctx, pr.ID)
		switch ended {
		case BuildFailed:
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("the change a steps build failed at waits again: %+v, %v", next, err)
			}
			// The orchestrator marks it failed, as a plan's step that failed
			// for good: the next plan is free to start.
			if err := st.MarkChangeFailed(ctx, ch.ID); err != nil {
				t.Fatal(err)
			}
			if got := must(st.Change(ctx, ch.ID)); got.Status != ChangeFailed || got.Progress[0].State != StepFailed {
				t.Fatalf("the change failed at %+v", got)
			}
		default:
			// The store made its change build as the steps build ended.
			bs := must(st.BuildsOf(ctx, pr.ID))
			if bs[0].Kind != BuildChange || bs[0].ChangeID != ch.ID {
				t.Fatalf("the change let go of was not made: %+v", bs[0])
			}
		}
	}
}
