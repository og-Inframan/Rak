package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestAQueuedBuildIsClaimedOnce(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "once@example.com"), "p")
	b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial}))
	var wg sync.WaitGroup
	var mu sync.Mutex
	var winners []string
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(worker string) {
			defer wg.Done()
			got, ok, err := st.ClaimBuild(ctx, worker, time.Minute)
			if err != nil {
				t.Error(err)
				return
			}
			if ok {
				mu.Lock()
				winners = append(winners, worker)
				mu.Unlock()
				if got.ID != b.ID || got.Status != BuildRunning || got.StartedAt == nil {
					t.Errorf("claimed %+v", got)
				}
			}
		}(fmt.Sprint("w", w))
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("one queued build claimed by %v", winners)
	}
	var owner string
	var live bool
	if err := st.pool.QueryRow(ctx, "SELECT lease_owner, lease_until > clock_timestamp() FROM builds WHERE id = $1", b.ID).Scan(&owner, &live); err != nil {
		t.Fatal(err)
	}
	if owner != winners[0] || !live {
		t.Fatalf("the lease is %s's, live %v", owner, live)
	}
	if _, _, err := st.ClaimBuild(ctx, "", time.Minute); err == nil {
		t.Fatal("a claim of no worker")
	}
}

func TestAQueuedBuildWithALiveLeaseIsNotClaimed(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "live@example.com"), "p")
	b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial}))
	if _, err := st.pool.Exec(ctx, `UPDATE builds SET lease_owner = 'w0', lease_until = clock_timestamp() + interval '80 milliseconds' WHERE id = $1`, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.ClaimBuild(ctx, "w1", time.Minute); ok {
		t.Fatal("a queued build claimed under another's live lease")
	}
	time.Sleep(150 * time.Millisecond)
	got, ok, err := st.ClaimBuild(ctx, "w1", time.Minute)
	if err != nil || !ok || got.ID != b.ID {
		t.Fatalf("once the lease ran out: %+v %v %v", got, ok, err)
	}
}

func TestAnUpdateFencesItsLeaseHolder(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "fence@example.com"), "p")
	must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial}))
	mine, _, _ := st.ClaimBuild(ctx, "w1", 60*time.Millisecond)
	time.Sleep(120 * time.Millisecond)
	theirs, ok, _ := st.ClaimBuild(ctx, "w2", time.Minute)
	if !ok || theirs.ID != mine.ID {
		t.Fatal("w2 did not take the run-out lease")
	}
	// w1, a replica that stalled, writes what it was doing.
	mine.Stage, mine.RunID = StageRun, "stale-run"
	err := st.UpdateBuild(WithLeaseHolder(ctx, "w1"), mine)
	if !errors.Is(err, ErrLeaseLost) || !errors.Is(err, ErrConflict) {
		t.Fatalf("a stale holder's update: %v", err)
	}
	if got := must(st.Build(ctx, mine.ID)); got.RunID == "stale-run" {
		t.Fatal("a fenced update was written")
	}
	theirs.Stage, theirs.RunID = StageRun, "run-2"
	if err := st.UpdateBuild(WithLeaseHolder(ctx, "w2"), theirs); err != nil {
		t.Fatalf("the holder's update: %v", err)
	}
	// Without a holder it does not fence.
	theirs.RunID = "unfenced"
	if err := st.UpdateBuild(ctx, theirs); err != nil {
		t.Fatal(err)
	}
	if got := must(st.Build(ctx, mine.ID)); got.RunID != "unfenced" {
		t.Fatalf("run %q", got.RunID)
	}
	if err := st.UpdateBuild(WithLeaseHolder(ctx, "w2"), Build{ID: newID(), Status: BuildFailed, Stage: StageRun}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no build, fenced: %v", err)
	}
}

func TestFinishingABuildQueuesTheFixTogether(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "fix@example.com"), "p")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", nil))
	must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial, SpecID: spec.ID}))
	b, _, _ := st.ClaimBuild(ctx, "w1", time.Minute)
	held := WithLeaseHolder(ctx, "w1")

	// A build that is not ending, and a next build of another project.
	if _, err := st.FinishBuildAndQueue(held, b, Build{Kind: BuildFix}); err == nil {
		t.Fatal("a running build finished")
	}
	other := newProject(t, st, newUser(t, st, "fix2@example.com"), "q")
	now := time.Now()
	ending := b
	ending.Status, ending.Stage, ending.Error, ending.FinishedAt, ending.Revision = BuildFailed, StageRelease, "the release failed", &now, 4
	if _, err := st.FinishBuildAndQueue(held, ending, Build{ProjectID: other.ID, Kind: BuildFix}); err == nil {
		t.Fatal("a fix queued in another project")
	}
	// The fix cannot be made (it names a spec that is not there): nothing is
	// written, and the build still runs.
	if _, err := st.FinishBuildAndQueue(held, ending, Build{Kind: BuildFix, SpecID: newID()}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a fix that cannot be made: %v", err)
	}
	if got := must(st.Build(ctx, b.ID)); got.Status != BuildRunning || got.Error != "" {
		t.Fatalf("the build was written while its fix was not: %+v", got)
	}
	// A stale holder is fenced.
	if _, err := st.FinishBuildAndQueue(WithLeaseHolder(ctx, "w9"), ending, Build{Kind: BuildFix}); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("another worker's finish: %v", err)
	}

	fix, err := st.FinishBuildAndQueue(held, ending, Build{Kind: BuildFix, SpecID: spec.ID, Attempt: 2, Stage: StageRun})
	if err != nil {
		t.Fatal(err)
	}
	if fix.ProjectID != pr.ID || fix.Kind != BuildFix || fix.Status != BuildQueued || fix.Stage != StageRun || fix.Attempt != 2 {
		t.Fatalf("the fix %+v", fix)
	}
	got := must(st.Build(ctx, b.ID))
	if got.Status != BuildFailed || got.Error != "the release failed" || got.Revision != 4 || got.FinishedAt == nil {
		t.Fatalf("the finished build %+v", got)
	}
	var lease *time.Time
	if err := st.pool.QueryRow(ctx, "SELECT lease_until FROM builds WHERE id = $1", b.ID).Scan(&lease); err != nil || lease != nil {
		t.Fatalf("the finished build's lease %v %v", lease, err)
	}
	if active := must(st.ActiveBuild(ctx, pr.ID)); active.ID != fix.ID {
		t.Fatal("the fix is not the active build")
	}
	claimed, ok, _ := st.ClaimBuild(ctx, "w2", time.Minute)
	if !ok || claimed.ID != fix.ID {
		t.Fatal("the fix is not claimable")
	}
	// The fix running, another fix cannot be queued after the old build.
	if _, err := st.FinishBuildAndQueue(ctx, got, Build{Kind: BuildFix}); !errors.Is(err, ErrConflict) {
		t.Fatalf("two builds active: %v", err)
	}
	if _, err := st.FinishBuildAndQueue(ctx, Build{ID: newID(), Status: BuildFailed, Stage: StageRun}, Build{Kind: BuildFix}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no build: %v", err)
	}
}
