package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestABuildsLiveFeed(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	pr := newProject(t, st, newUser(t, st, "feed@example.com"), "feed")
	spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", nil))
	b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial, SpecID: spec.ID}))

	if got := must(st.Activity(ctx, b.ID, 0, 30)); len(got) != 0 {
		t.Fatalf("a new build's feed: %+v", got)
	}
	if _, ok, err := st.LastActivity(ctx, b.ID, "run-1"); ok || err != nil {
		t.Fatalf("a line of no run: %v, %v", ok, err)
	}
	at := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	if err := st.AddActivity(ctx, b.ID, []Activity{
		{RunID: "run-1", Seq: 3, At: at, Step: 1, Words: "Reading your plan"},
		{RunID: "run-1", Seq: 7, At: at.Add(time.Second), Step: 1, Words: "Running the tests"},
		{RunID: "run-1", Seq: 9, Step: 1, Words: "Running the tests", Done: true},
	}); err != nil {
		t.Fatal(err)
	}
	got := must(st.Activity(ctx, b.ID, 0, 30))
	if len(got) != 3 || got[0].Words != "Reading your plan" || !got[0].At.Equal(at) || got[0].Step != 1 ||
		!got[2].Done || got[2].At.IsZero() || got[0].BuildID != b.ID {
		t.Fatalf("feed = %+v", got)
	}
	// After a line, the lines after it; from the start, the newest few.
	if after := must(st.Activity(ctx, b.ID, got[0].ID, 0)); len(after) != 2 || after[0].ID != got[1].ID {
		t.Fatalf("after = %+v", after)
	}
	if tail := must(st.Activity(ctx, b.ID, 0, 2)); len(tail) != 2 || tail[0].ID != got[1].ID || tail[1].ID != got[2].ID {
		t.Fatalf("tail = %+v", tail)
	}
	last, ok, err := st.LastActivity(ctx, b.ID, "run-1")
	if err != nil || !ok || last.Seq != 9 || last.RunID != "run-1" {
		t.Fatalf("last = %+v, %v, %v", last, ok, err)
	}
	if _, ok, _ := st.LastActivity(ctx, b.ID, "run-2"); ok {
		t.Fatal("a line of another run")
	}

	// A build keeps its newest KeptActivity lines.
	var many []Activity
	for i := 0; i < KeptActivity+20; i++ {
		many = append(many, Activity{RunID: "run-2", Seq: i + 1, Words: fmt.Sprintf("Line %d", i)})
	}
	if err := st.AddActivity(ctx, b.ID, many); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.pool.QueryRow(ctx, "SELECT count(*) FROM build_activity WHERE build_id = $1", b.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != KeptActivity {
		t.Fatalf("%d lines kept", n)
	}
	if tail := must(st.Activity(ctx, b.ID, 0, 1)); len(tail) != 1 || tail[0].Words != fmt.Sprintf("Line %d", KeptActivity+19) {
		t.Fatalf("newest = %+v", tail)
	}
	if page := must(st.Activity(ctx, b.ID, 0, 0)); len(page) != MaxActivity {
		t.Fatalf("a page of %d", len(page))
	}

	// Another build's, or no build's, is none.
	if got := must(st.Activity(ctx, newID(), 0, 0)); len(got) != 0 {
		t.Fatal("another build's feed")
	}
	if err := st.AddActivity(ctx, "not-an-id", many[:1]); err != ErrNotFound {
		t.Fatalf("a line of no build: %v", err)
	}
	if err := st.AddActivity(ctx, newID(), many[:1]); err == nil {
		t.Fatal("a line of a build that is not there")
	}
}

func TestFirstStepTimesAreWhatRAKsFirstStepsTook(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	u := newUser(t, st, "pace@example.com")
	if got := must(st.FirstStepTimes(ctx, 20)); len(got) != 0 {
		t.Fatalf("none built: %v", got)
	}
	// A first build that went live took from its plan written (the go
	// stage's line) to its end.
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	first := func(name string, took time.Duration, status BuildStatus, wrote bool) {
		pr := newProject(t, st, u, name)
		spec := must(st.ProposeSpec(ctx, pr.ID, SpecWebApp, "t", "s", "m", nil))
		b := must(st.CreateBuild(ctx, Build{ProjectID: pr.ID, Kind: BuildInitial, SpecID: spec.ID, Step: 1}))
		if wrote {
			if err := st.AddBuildEvent(ctx, b.ID, StageGo, "Wrote SPEC.md, the design and the plan to rak-apps/"+name+"."); err != nil {
				t.Fatal(err)
			}
			// Its time is the event's own: set to base for the test.
			if _, err := st.pool.Exec(ctx, "UPDATE build_events SET at = $2 WHERE build_id = $1", b.ID, base); err != nil {
				t.Fatal(err)
			}
		}
		started, done := base.Add(-time.Minute), base.Add(took)
		b.Status, b.Stage, b.StartedAt, b.FinishedAt = status, StageDone, &started, &done
		if status == BuildFailed {
			b.Stage, b.Error = StageRelease, "it failed"
		}
		if err := st.UpdateBuild(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	first("a", 12*time.Minute, BuildSucceeded, true)
	first("b", 9*time.Minute, BuildSucceeded, true)
	first("c", 30*time.Minute, BuildFailed, true)    // did not go live
	first("d", 7*time.Minute, BuildSucceeded, false) // no plan written: not known
	first("e", 15*time.Minute, BuildSucceeded, true)
	got := must(st.FirstStepTimes(ctx, 20))
	var mins []int
	for _, d := range got {
		mins = append(mins, int(d.Minutes()))
	}
	if fmt.Sprint(mins) != "[15 12 9]" { // newest end first
		t.Fatalf("first steps took %v minutes", mins)
	}
	if got := must(st.FirstStepTimes(ctx, 2)); len(got) != 2 {
		t.Fatalf("limited to %d", len(got))
	}
}
