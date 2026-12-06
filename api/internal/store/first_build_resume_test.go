package store

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

// resumeSpec is a spec of three steps, every one built.
var resumeSpec = Spec{ID: "sp", Steps: []Step{{Title: "Classes"}, {Title: "Fees"}, {Title: "Reports"}}}

// built is a build of the project at minute m.
func built(id string, m int, b Build) Build {
	b.ID, b.ProjectID, b.CreatedAt = id, "p", time.Date(2026, 12, 1, 10, m, 0, 0, time.UTC)
	return b
}

func TestFirstBuildResume(t *testing.T) {
	first := built("b1", 0, Build{Kind: BuildInitial, SpecID: "sp", Step: 1, Status: BuildSucceeded})
	for _, c := range []struct {
		name   string
		builds []Build
		spec   Spec
		want   Build
		ok     bool
	}{
		{
			name: "step 2 failed: step 2 again, as a step build",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildStep, SpecID: "sp", Step: 2, Status: BuildFailed})},
			want: Build{ProjectID: "p", Kind: BuildStep, SpecID: "sp", Step: 2, Attempt: 1, Status: BuildQueued, Stage: StageRepo},
			ok:   true,
		},
		{
			name: "a steps build failed after it put step 2 live: a steps build from step 3",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildSteps, SpecID: "sp", Step: 3, FirstStep: 2, LiveThrough: 2, Status: BuildFailed})},
			want: Build{ProjectID: "p", Kind: BuildSteps, SpecID: "sp", Step: 3, FirstStep: 3, Task: TaskStep, TaskSeq: 1,
				Attempt: 1, Status: BuildQueued, Stage: StageRepo},
			ok: true,
		},
		{
			name: "a steps build that could not start: a steps build from step 2",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildSteps, SpecID: "sp", Step: 2, FirstStep: 2, Status: BuildFailed})},
			want: Build{ProjectID: "p", Kind: BuildSteps, SpecID: "sp", Step: 2, FirstStep: 2, Task: TaskStep, TaskSeq: 1,
				Attempt: 1, Status: BuildQueued, Stage: StageRepo},
			ok: true,
		},
		{
			name: "its fix failed too",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildStep, SpecID: "sp", Step: 2, Status: BuildFailed}),
				built("b3", 2, Build{Kind: BuildFix, SpecID: "sp", Step: 2, Status: BuildFailed})},
			want: Build{ProjectID: "p", Kind: BuildStep, SpecID: "sp", Step: 2, Attempt: 1, Status: BuildQueued, Stage: StageRepo},
			ok:   true,
		},
		{
			name: "a change built since: the failed step still waits",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildStep, SpecID: "sp", Step: 2, Status: BuildFailed}),
				built("b3", 2, Build{Kind: BuildChange, ChangeID: "c", ChangeStep: 1, Status: BuildSucceeded})},
			want: Build{ProjectID: "p", Kind: BuildStep, SpecID: "sp", Step: 2, Attempt: 1, Status: BuildQueued, Stage: StageRepo},
			ok:   true,
		},
		{
			name:   "step 1 ended well with nothing after it",
			builds: []Build{first},
			want:   Build{ProjectID: "p", Kind: BuildStep, SpecID: "sp", Step: 2, Attempt: 1, Status: BuildQueued, Stage: StageRepo},
			ok:     true,
		},
		{
			name: "step 1 ended well and a change came after it: the orchestrator's",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildChange, ChangeID: "c", ChangeStep: 1, Status: BuildFailed})},
		},
		{
			name: "a build is queued",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildStep, SpecID: "sp", Step: 2, Status: BuildFailed}),
				built("b3", 2, Build{Kind: BuildChange, ChangeID: "c", ChangeStep: 1, Status: BuildQueued})},
		},
		{
			name: "a build is running",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildStep, SpecID: "sp", Step: 2, Status: BuildRunning})},
		},
		{
			name: "every step is live",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildSteps, SpecID: "sp", Step: 3, FirstStep: 2, LiveThrough: 3, Status: BuildFailed})},
		},
		{
			name:   "the first build failed: nothing is live",
			builds: []Build{built("b1", 0, Build{Kind: BuildInitial, SpecID: "sp", Step: 1, Status: BuildFailed})},
		},
		{
			name: "step 1 released, then its check's fix failed: a fix of step 1, carrying what stopped it",
			builds: []Build{built("b1", 0, Build{Kind: BuildInitial, SpecID: "sp", Step: 1, Revision: 3, Status: BuildFailed}),
				built("b2", 1, Build{Kind: BuildFix, SpecID: "sp", Step: 1, Revision: 4, TaskError: "the checker's issues", Status: BuildFailed})},
			want: Build{ProjectID: "p", Kind: BuildFix, SpecID: "sp", Step: 1, TaskError: "the checker's issues",
				Attempt: 1, Status: BuildQueued, Stage: StageRepo},
			ok: true,
		},
		{
			name: "step 1 never released: nothing to fix",
			builds: []Build{built("b1", 0, Build{Kind: BuildInitial, SpecID: "sp", Step: 1, Status: BuildFailed}),
				built("b2", 1, Build{Kind: BuildFix, SpecID: "sp", Step: 1, Status: BuildFailed})},
		},
		{
			name: "a steps build failed at a change, and the orchestrator went on",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildSteps, SpecID: "sp", Step: 3, FirstStep: 2, LiveThrough: 2, TaskChangeID: "c", Status: BuildFailed}),
				built("b3", 2, Build{Kind: BuildFix, ChangeID: "c", Status: BuildFailed})},
		},
		{
			name: "a steps build failed at a change with nothing after it: the next step",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildSteps, SpecID: "sp", Step: 3, FirstStep: 2, LiveThrough: 2, TaskChangeID: "c", Status: BuildFailed})},
			want: Build{ProjectID: "p", Kind: BuildSteps, SpecID: "sp", Step: 3, FirstStep: 3, Task: TaskStep, TaskSeq: 1,
				Attempt: 1, Status: BuildQueued, Stage: StageRepo},
			ok: true,
		},
		{
			name: "the plan builds step 1 alone",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildStep, SpecID: "sp", Step: 2, Status: BuildFailed})},
			spec: Spec{ID: "sp", Steps: resumeSpec.Steps, BuiltStepsCap: 1},
		},
		{
			name:   "another spec",
			builds: []Build{first},
			spec:   Spec{ID: "other", Steps: resumeSpec.Steps},
		},
		{
			name: "a cancelled background build is no step's",
			builds: []Build{first,
				built("b2", 1, Build{Kind: BuildStep, SpecID: "sp", Step: 2, Status: BuildFailed}),
				built("b3", 2, Build{Kind: BuildInitial, SpecID: "sp", Status: BuildCancelled})},
			want: Build{ProjectID: "p", Kind: BuildStep, SpecID: "sp", Step: 2, Attempt: 1, Status: BuildQueued, Stage: StageRepo},
			ok:   true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			sp := c.spec
			if sp.ID == "" {
				sp = resumeSpec
			}
			got, ok := FirstBuildResume(c.builds, sp)
			if ok != c.ok || !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v, %v; want %+v, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

// TestAStoppedFirstBuildIsTriedAgain: a spec of three steps, step 1 live and
// step 2 failed, is tried again from step 2, once, the project changing; a
// step that ended well with nothing after it goes on to the next; and
// nothing is tried again while a build runs, with nothing left, or for a
// project whose first step never went live.
func TestAStoppedFirstBuildIsTriedAgain(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "saathi@example.com"), "SchoolSaathi")
	sp := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "SchoolSaathi", "s", "m", resumeSpec.Steps))
	if _, _, err := st.QueueSpecBuild(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResumeFirstBuild(ctx, pr.ID); !errors.Is(err, ErrBuildActive) || !errors.Is(err, ErrConflict) {
		t.Fatalf("tried again while the first build is queued: %v", err)
	}
	claimed, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildSucceeded, "", Build{ProjectID: pr.ID, Kind: BuildStep, SpecID: sp.ID, Step: 2})
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildFailed, "The run could not be started: connect to the cluster: i/o timeout", Build{})
	p := must(st.Project(ctx, pr.ID))
	p.Status, p.LiveURL, p.Error = ProjectLive, "https://schoolsaathi.example.com", "Step 2 of 3, Fees, did not go live"
	if err := st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}

	b, err := st.ResumeFirstBuild(ctx, pr.ID)
	if err != nil || b.Kind != BuildStep || b.Step != 2 || b.SpecID != sp.ID || b.Status != BuildQueued || b.Stage != StageRepo || b.Attempt != 1 {
		t.Fatalf("tried again: %v, %+v", err, b)
	}
	if p := must(st.Project(ctx, pr.ID)); p.Status != ProjectChanging || p.Error != "" {
		t.Fatalf("project %s %q", p.Status, p.Error)
	}
	if _, err := st.ResumeFirstBuild(ctx, pr.ID); !errors.Is(err, ErrBuildActive) {
		t.Fatalf("tried again twice: %v", err)
	}

	// It fails again; ten presses at once queue one build.
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	if claimed.ID != b.ID {
		t.Fatalf("claimed %s, not %s", claimed.ID, b.ID)
	}
	ended(t, st, claimed, BuildFailed, "again", Build{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	made, refused := 0, 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.ResumeFirstBuild(ctx, pr.ID)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				made++
			case errors.Is(err, ErrBuildActive):
				refused++
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if made != 1 || refused != 9 {
		t.Fatalf("%d made and %d refused of 10 at once", made, refused)
	}

	// Step 2 ends well with nothing queued after it: step 3 is next.
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildSucceeded, "", Build{})
	b, err = st.ResumeFirstBuild(ctx, pr.ID)
	if err != nil || b.Kind != BuildStep || b.Step != 3 {
		t.Fatalf("step 3: %v, %+v", err, b)
	}
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildSucceeded, "", Build{})
	if _, err := st.ResumeFirstBuild(ctx, pr.ID); !errors.Is(err, ErrNothingToResume) || !errors.Is(err, ErrConflict) {
		t.Fatalf("every step live: %v", err)
	}

	// A first build that failed at step 1 has nothing live to go on from.
	other := newProject(t, st, newUser(t, st, "first@example.com"), "first")
	osp := must(st.ProposeSpec(ctx, other.ID, SpecWebApp, "t", "s", "m", resumeSpec.Steps))
	if _, _, err := st.QueueSpecBuild(ctx, osp.ID); err != nil {
		t.Fatal(err)
	}
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildFailed, "no", Build{})
	if _, err := st.ResumeFirstBuild(ctx, other.ID); !errors.Is(err, ErrNothingToResume) {
		t.Fatalf("a failed first build: %v", err)
	}
	if _, err := st.ResumeFirstBuild(ctx, newID()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no project: %v", err)
	}
	if _, err := st.ResumeFirstBuild(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a malformed id: %v", err)
	}
}

// TestATriedAgainFirstBuildBuildsWhereNothingIsLive: a project with no
// address yet is building, not changing, once tried again.
func TestATriedAgainFirstBuildBuildsWhereNothingIsLive(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "nolive@example.com"), "nolive")
	sp := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", resumeSpec.Steps))
	if _, _, err := st.QueueSpecBuild(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	claimed, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildSucceeded, "", Build{ProjectID: pr.ID, Kind: BuildSteps, SpecID: sp.ID, Step: 2})
	claimed, _, _ = st.ClaimBuild(ctx, "w1", time.Minute)
	ended(t, st, claimed, BuildFailed, "stopped", Build{})
	p := must(st.Project(ctx, pr.ID))
	p.Status = ProjectFailed
	if err := st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	b, err := st.ResumeFirstBuild(ctx, pr.ID)
	if err != nil || b.Kind != BuildSteps || b.Step != 2 || b.FirstStep != 2 || b.Task != TaskStep || b.TaskSeq != 1 {
		t.Fatalf("tried again: %v, %+v", err, b)
	}
	if p := must(st.Project(ctx, pr.ID)); p.Status != ProjectBuilding {
		t.Fatalf("project %s", p.Status)
	}
}
