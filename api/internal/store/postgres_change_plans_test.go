package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Change plans (docs/plans/change-plans.md) as Postgres keeps them.

var portalSteps = []ChangeStep{
	{Title: "Sellers sign in", Description: "A sign-in page for sellers (/sell)."},
	{Title: "List your products", Description: "A page where a seller adds products (/sell/products)."},
	{Title: "Orders", Description: "The seller's orders (/sell/orders)."},
}

// ended ends build b with status, made through a claim as a worker ends it,
// and queues next.
func ended(t *testing.T, st *Postgres, b Build, status BuildStatus, errText string, next Build) Build {
	t.Helper()
	ctx := context.Background()
	b.Status, b.Error = status, errText
	if status != BuildQueued && status != BuildRunning {
		at := time.Now()
		b.Stage, b.FinishedAt = StageDone, &at
	}
	made, err := st.FinishBuildAndQueue(ctx, b, next)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func TestAChangePlanIsKeptWithItsSteps(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "plan@example.com"), "plan")
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Title: " Seller portal ", Description: "Sellers run their shop.", Steps: portalSteps}))
	if c.Title != "Seller portal" || c.Description != "Sellers run their shop." || len(c.Steps) != 3 || c.Steps[2] != portalSteps[2] ||
		c.Status != ChangeProposed || c.AcceptedAt != nil || c.StepNow != 0 || len(c.Progress) != 3 || c.Progress[0].State != StepPending {
		t.Fatalf("proposed %+v", c)
	}
	if got := must(st.Change(ctx, c.ID)); got.Title != c.Title || len(got.Steps) != 3 || got.Steps[1] != portalSteps[1] {
		t.Fatalf("read %+v", got)
	}
	// A description alone is one step, untitled.
	one := must(st.ProposeChange(ctx, pr.ID, "A bigger logo."))
	if one.Title != "" || len(one.Steps) != 1 || one.Steps[0] != (ChangeStep{Description: "A bigger logo."}) || !one.Unplanned() {
		t.Fatalf("one step %+v", one)
	}
	// What a plan cannot be is refused, and nothing kept.
	seven := make([]ChangeStep, 7)
	for i := range seven {
		seven[i] = ChangeStep{Title: "a", Description: "b"}
	}
	for name, plan := range map[string]ChangePlan{
		"seven steps":          {Title: "t", Description: "d", Steps: seven},
		"a step too long":      {Title: "t", Description: "d", Steps: []ChangeStep{{Title: "a", Description: strings.Repeat("b", 2001)}}},
		"a title too long":     {Title: strings.Repeat("t", 81), Description: "d"},
		"no description":       {Title: "t"},
		"a step with no title": {Title: "t", Description: "d", Steps: []ChangeStep{{Description: "b"}}},
	} {
		if _, err := st.ProposeChangePlan(ctx, pr.ID, plan); err == nil {
			t.Errorf("%s was kept", name)
		}
	}
	if latest := must(st.LatestChange(ctx, pr.ID)); latest.ID != one.ID {
		t.Fatalf("the latest change is %+v", latest)
	}
	// It amends a change of its own project's alone.
	other := newProject(t, st, newUser(t, st, "other@example.com"), "other")
	if _, err := st.ProposeChangePlan(ctx, other.ID, ChangePlan{Description: "d", Amends: c.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an amendment of another project's change: %v", err)
	}
	// A column too long, written around the store, is refused.
	if _, err := st.pool.Exec(ctx, "UPDATE changes SET title = $1 WHERE id = $2", strings.Repeat("t", 81), c.ID); err == nil {
		t.Fatal("a title of 81 characters was kept")
	}
}

// A plan's progress follows its builds: accepted, step 1's build; waiting
// for credits; live, and the next step queued; done.
func TestAPlansProgressFollowsItsBuilds(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "progress@example.com"), "progress")
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Title: "Seller portal", Description: "d", Steps: portalSteps}))
	c, b, err := st.QueueChangeBuild(ctx, c.ID)
	if err != nil || b.Kind != BuildChange || b.ChangeID != c.ID || b.ChangeStep != 1 || c.AcceptedAt == nil || c.StepNow != 1 ||
		c.Progress[0].State != StepBuilding {
		t.Fatalf("accepted: %v, %+v, %+v", err, b, c)
	}
	if p := must(st.Project(ctx, pr.ID)); p.Status != ProjectChanging {
		t.Fatalf("project %s", p.Status)
	}
	if got := must(st.ActiveBuild(ctx, pr.ID)); got.ChangeStep != 1 {
		t.Fatalf("the active build is of step %d", got.ChangeStep)
	}
	// Step 1 waits for credits.
	claimed, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	claimed.Error = OutOfCreditsPrefix + "The builder needs 2 credits to start, and 0.5 are left."
	if err := st.UpdateBuild(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	c = must(st.Change(ctx, c.ID))
	if c.StepNow != 1 || c.Progress[0].State != StepWaitingCredits || c.Progress[0].Error != "The builder needs 2 credits to start, and 0.5 are left." {
		t.Fatalf("waiting %+v", c.Progress)
	}
	// It goes live, step 2 queued with its end.
	claimed.Error, claimed.PRURL = "", "https://github.com/x/y/pull/4"
	next := ended(t, st, claimed, BuildSucceeded, "", Build{Kind: BuildChange, ChangeID: c.ID, ChangeStep: 2})
	if next.ChangeStep != 2 {
		t.Fatalf("next %+v", next)
	}
	c = must(st.Change(ctx, c.ID))
	if c.StepNow != 2 || c.Progress[0].State != StepLive || c.Progress[0].LiveAt == nil || c.Progress[0].PRURL != "https://github.com/x/y/pull/4" ||
		c.Progress[1].State != StepBuilding || c.Progress[2].State != StepPending || c.NextStep() != 2 || !c.InProgress() {
		t.Fatalf("step 1 live %+v", c.Progress)
	}
	plans := must(st.ChangesOf(ctx, pr.ID))
	if len(plans) != 1 || plans[0].ID != c.ID || plans[0].StepNow != 2 {
		t.Fatalf("ChangesOf %+v", plans)
	}
	// The rest go live, and it is done.
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	next = ended(t, st, claimed, BuildSucceeded, "", Build{Kind: BuildChange, ChangeID: c.ID, ChangeStep: 3})
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	if claimed.ID != next.ID {
		t.Fatalf("claimed %+v", claimed)
	}
	ended(t, st, claimed, BuildSucceeded, "", Build{})
	if err := st.MarkChangeDone(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	c = must(st.Change(ctx, c.ID))
	if c.Status != ChangeDone || c.StepNow != 0 || c.NextStep() != 0 || c.InProgress() {
		t.Fatalf("done %+v", c)
	}
	for _, s := range c.Progress {
		if s.State != StepLive {
			t.Fatalf("done %+v", c.Progress)
		}
	}
	// A build of a step that is none is refused.
	if _, err := st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildChange, ChangeID: c.ID, ChangeStep: 7}); err == nil {
		t.Fatal("a build of step 7")
	}
}

// An amendment accepted replaces its plan's steps not started; the step
// being built stays, and the amendment is done, listed nowhere.
func TestAnAmendmentReplacesItsPlansStepsLeft(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "amend@example.com"), "amend")
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Title: "Seller portal", Description: "d", Steps: portalSteps}))
	c, b, _ := st.QueueChangeBuild(ctx, c.ID)
	a := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Description: "Payouts.", Amends: c.ID, Steps: []ChangeStep{
		{Title: "Payouts", Description: "What each seller is owed."}, {Title: "Reviews", Description: "Buyers review sellers."}}}))
	if a.Amends != c.ID {
		t.Fatalf("the amendment %+v", a)
	}
	plan, held, err := st.QueueChangeBuild(ctx, a.ID)
	if err != nil || held.ID != b.ID || plan.ID != c.ID || len(plan.Steps) != 3 || plan.Steps[0] != portalSteps[0] ||
		plan.Steps[1].Title != "Payouts" || plan.Steps[2].Title != "Reviews" || plan.Status != ChangeAccepted {
		t.Fatalf("accepted: %v, %+v, %+v", err, held, plan)
	}
	if a = must(st.Change(ctx, a.ID)); a.Status != ChangeDone || a.AcceptedAt == nil || a.Amends != c.ID {
		t.Fatalf("the amendment accepted %+v", a)
	}
	if plans := must(st.ChangesOf(ctx, pr.ID)); len(plans) != 1 || plans[0].ID != c.ID {
		t.Fatalf("ChangesOf %+v", plans)
	}
	// Step 1 goes live, and step 2, the amendment's first, is built.
	claimed, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildSucceeded, "", Build{Kind: BuildChange, ChangeID: c.ID, ChangeStep: 2})
	c = must(st.Change(ctx, c.ID))
	if c.Progress[0].State != StepLive || c.Progress[1].State != StepBuilding {
		t.Fatalf("after step 1 %+v", c.Progress)
	}
	// Five more than the two kept is too many: the plan stays as it was.
	five := make([]ChangeStep, 5)
	for i := range five {
		five[i] = ChangeStep{Title: "a", Description: "b"}
	}
	long := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Description: "More.", Amends: c.ID, Steps: five}))
	if _, _, err := st.QueueChangeBuild(ctx, long.ID); !errors.Is(err, ErrPlanTooLong) || !errors.Is(err, ErrConflict) {
		t.Fatalf("too long: %v", err)
	}
	if got := must(st.Change(ctx, c.ID)); len(got.Steps) != 3 {
		t.Fatalf("the plan %+v", got)
	}
	// An amendment of a plan done is a plan of its own.
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildSucceeded, "", Build{Kind: BuildChange, ChangeID: c.ID, ChangeStep: 3})
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildSucceeded, "", Build{})
	_ = st.MarkChangeDone(ctx, c.ID)
	late := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Title: "Payouts", Description: "Payouts.", Amends: c.ID,
		Steps: []ChangeStep{{Title: "Payouts", Description: "What each seller is owed."}}}))
	got, nb, err := st.QueueChangeBuild(ctx, late.ID)
	if err != nil || got.ID != late.ID || got.Amends != "" || got.Status != ChangeAccepted || nb.ChangeID != late.ID || nb.ChangeStep != 1 {
		t.Fatalf("an amendment of a plan done: %v, %+v, %+v", err, got, nb)
	}
}

// A plan a step of which failed is failed; resumed, it builds that step
// again, refused while another build runs and for a plan done.
func TestAFailedPlanIsResumed(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "resume@example.com"), "resume")
	c := must(st.ProposeChangePlan(ctx, pr.ID, ChangePlan{Title: "Seller portal", Description: "d", Steps: portalSteps}))
	c, _, _ = st.QueueChangeBuild(ctx, c.ID)
	claimed, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildSucceeded, "", Build{Kind: BuildChange, ChangeID: c.ID, ChangeStep: 2})
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildFailed, "The release did not go live.", Build{})
	if err := st.MarkChangeFailed(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	c = must(st.Change(ctx, c.ID))
	if c.Status != ChangeFailed || c.StepNow != 0 || c.Progress[1].State != StepFailed || c.Progress[1].Error != "The release did not go live." ||
		c.InProgress() || !Resumable(c) || c.NextStep() != 2 {
		t.Fatalf("failed %+v", c)
	}
	if plans := must(st.ChangesOf(ctx, pr.ID)); len(plans) != 1 || plans[0].Status != ChangeFailed {
		t.Fatalf("ChangesOf %+v", plans)
	}
	// Not while another build runs.
	other := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildFix}))
	if _, _, err := st.ResumeChange(ctx, c.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("resumed while a build runs: %v", err)
	}
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	if claimed.ID != other.ID {
		t.Fatal("the other build")
	}
	ended(t, st, claimed, BuildSucceeded, "", Build{})
	c, b, err := st.ResumeChange(ctx, c.ID)
	if err != nil || b.ChangeStep != 2 || b.ChangeID != c.ID || c.Status != ChangeAccepted || c.StepNow != 2 {
		t.Fatalf("resumed: %v, %+v, %+v", err, b, c)
	}
	if _, _, err := st.ResumeChange(ctx, c.ID); !errors.Is(err, ErrNotResumable) {
		t.Fatalf("resumed while its step builds: %v", err)
	}
	if p := must(st.Project(ctx, pr.ID)); p.Status != ProjectChanging {
		t.Fatalf("project %s", p.Status)
	}
	if _, _, err := st.ResumeChange(ctx, newID()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resuming no change: %v", err)
	}
}

// TestTheChangePlansMigration applies every migration before 0023, keeps
// changes, builds and specs as they were, then migrates: a change a build
// put live is done, one whose builds ended with none live is failed, one a
// build works on stays accepted; each accepted has when; a change build
// made before is step 1; and a spec accepted before keeps building what
// its owner's plan built then.
func TestTheChangePlansMigration(t *testing.T) {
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
		if m.version >= 23 {
			break
		}
		exec(m.sql)
		exec("INSERT INTO rak_schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name)
	}
	free, pro, lapsed := newID(), newID(), newID()
	exec("INSERT INTO users (id, email, google_sub) VALUES ($1, 'free@example.com', 'free')", free)
	exec("INSERT INTO users (id, email, google_sub, plan, plan_until) VALUES ($1, 'pro@example.com', 'pro', 'pro', now() + interval '30 days')", pro)
	exec("INSERT INTO users (id, email, google_sub, plan, plan_until) VALUES ($1, 'lapsed@example.com', 'lapsed', 'pro', now() - interval '1 day')", lapsed)
	project := func(user, slug string) string {
		id := newID()
		exec("INSERT INTO projects (id, user_id, name, slug, status) VALUES ($1, $2, $3, $3, 'live')", id, user, slug)
		return id
	}
	spec := func(projectID string, version int, status string) string {
		id := newID()
		exec("INSERT INTO specs (id, project_id, version, title, summary, markdown, status) VALUES ($1, $2, $3, 't', 's', 'm', $4)",
			id, projectID, version, status)
		return id
	}
	seq := 0
	change := func(projectID, status, at string) string {
		id := newID()
		seq++
		exec("INSERT INTO changes (id, project_id, seq, description, status, created_at) VALUES ($1, $2, $3, 'd', $4, $5::timestamptz)",
			id, projectID, seq, status, at)
		return id
	}
	build := func(projectID, changeID, status, at string) {
		exec(`INSERT INTO builds (id, project_id, kind, change_id, status, stage, created_at)
			VALUES ($1, $2, 'change', $3, $4, 'done', $5::timestamptz)`, newID(), projectID, changeID, status, at)
	}
	freeApp, proApp, lapsedApp := project(free, "free-app"), project(pro, "pro-app"), project(lapsed, "lapsed-app")
	freeSpec, proSpec, lapsedSpec, proposed := spec(freeApp, 1, "accepted"), spec(proApp, 1, "accepted"),
		spec(lapsedApp, 1, "accepted"), spec(proApp, 2, "proposed")
	live := change(freeApp, "accepted", "2026-11-20T10:00:00Z")
	build(freeApp, live, "failed", "2026-11-20T10:05:00Z")
	build(freeApp, live, "succeeded", "2026-11-20T10:30:00Z")
	failedOne := change(freeApp, "accepted", "2026-11-21T10:00:00Z")
	build(freeApp, failedOne, "failed", "2026-11-21T10:10:00Z")
	working := change(proApp, "accepted", "2026-11-22T10:00:00Z")
	build(proApp, working, "running", "2026-11-22T10:01:00Z")
	waiting := change(proApp, "accepted", "2026-11-22T11:00:00Z")
	done := change(lapsedApp, "done", "2026-11-19T10:00:00Z")
	proposedChange := change(lapsedApp, "proposed", "2026-11-23T10:00:00Z")

	st := must(OpenPostgres(ctx, url))
	defer st.Close()
	day := func(s string) time.Time { return must(time.Parse(time.RFC3339, s)) }
	for id, want := range map[string]struct {
		status ChangeStatus
		at     *time.Time
	}{
		live:           {ChangeDone, ptr(day("2026-11-20T10:05:00Z"))},
		failedOne:      {ChangeFailed, ptr(day("2026-11-21T10:10:00Z"))},
		working:        {ChangeAccepted, ptr(day("2026-11-22T10:01:00Z"))},
		waiting:        {ChangeAccepted, ptr(day("2026-11-22T11:00:00Z"))},
		done:           {ChangeDone, ptr(day("2026-11-19T10:00:00Z"))},
		proposedChange: {ChangeProposed, nil},
	} {
		c := must(st.Change(ctx, id))
		if c.Status != want.status || (c.AcceptedAt == nil) != (want.at == nil) || (want.at != nil && !c.AcceptedAt.Equal(*want.at)) {
			t.Errorf("change %s: %s, accepted at %v; want %s, %v", id, c.Status, c.AcceptedAt, want.status, want.at)
		}
		if len(c.Steps) != 1 || c.Steps[0].Description != "d" || c.Title != "" {
			t.Errorf("change %s's steps %+v", id, c.Steps)
		}
	}
	if c := must(st.Change(ctx, working)); c.StepNow != 1 || c.Progress[0].State != StepBuilding {
		t.Errorf("the change a build works on %+v", c)
	}
	if c := must(st.Change(ctx, failedOne)); c.Progress[0].State != StepFailed || !Resumable(c) {
		t.Errorf("the change that failed %+v", c)
	}
	// Free and a Pro plan that ended built step 1; Pro every step.
	for id, want := range map[string]int{freeSpec: 1, lapsedSpec: 1, proSpec: 0, proposed: 0} {
		if sp := must(st.Spec(ctx, id)); sp.BuiltStepsCap != want {
			t.Errorf("spec %s builds %d steps, not %d", id, sp.BuiltStepsCap, want)
		}
	}
}

func ptr[T any](v T) *T { return &v }
