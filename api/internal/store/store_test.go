package store

import (
	"testing"
	"time"
)

func TestLiveStepsCountsAChangeTitledSteps(t *testing.T) {
	at := func(min int) time.Time { return time.Date(2026, 11, 25, 9, min, 0, 0, time.UTC) }
	initial := Build{SpecID: "s1", Kind: BuildInitial, Step: 1, Status: BuildSucceeded, CreatedAt: at(0)}
	step2 := Build{SpecID: "s1", Kind: BuildStep, Step: 2, Status: BuildSucceeded, CreatedAt: at(10)}
	change := Build{Kind: BuildChange, ChangeID: "c1", LiveThrough: 5, Status: BuildSucceeded, CreatedAt: at(20)}

	if n := LiveSteps([]Build{initial, step2}, "s1"); n != 2 {
		t.Fatalf("two steps built: %d live", n)
	}
	if n := LiveSteps([]Build{initial, step2, change}, "s1"); n != 5 || ChangedLive([]Build{initial, step2, change}, "s1") != 5 {
		t.Fatalf("a change titled steps 3-5: %d live", n)
	}
	// A change that failed, or built no steps, puts none live.
	failed := change
	failed.Status = BuildFailed
	plain := change
	plain.LiveThrough = 0
	for _, c := range []Build{failed, plain} {
		if n := LiveSteps([]Build{initial, step2, c}, "s1"); n != 2 {
			t.Fatalf("change %+v: %d live", c, n)
		}
	}
	// A change from before the spec's first build was of another spec's
	// steps.
	early := change
	early.CreatedAt = at(-5)
	if n := LiveSteps([]Build{early, initial}, "s1"); n != 1 {
		t.Fatalf("a change before the spec: %d live", n)
	}
	// A spec with no builds has no steps live, whatever changes there were.
	if n := LiveSteps([]Build{change}, "s2"); n != 0 {
		t.Fatalf("another spec: %d live", n)
	}
	// A steps build's steps are live as it went, whatever its end.
	steps := Build{SpecID: "s1", Kind: BuildSteps, FirstStep: 2, LiveThrough: 3, Status: BuildFailed, CreatedAt: at(10)}
	if n := LiveSteps([]Build{initial, steps}, "s1"); n != 3 {
		t.Fatalf("a steps build through 3: %d live", n)
	}
}

func TestReportSeqIsATaskOrAnAttempt(t *testing.T) {
	steps := Build{Kind: BuildSteps, TaskSeq: 4, Attempt: 1, PublishedSeq: 4, PublishedNone: "done already"}
	if steps.ReportSeq() != 4 || !steps.Reported() || steps.ReportedNone() != "done already" {
		t.Fatalf("steps build: %d, %v, %q", steps.ReportSeq(), steps.Reported(), steps.ReportedNone())
	}
	steps.TaskSeq = 5 // its task moved on: the report was of the last
	if steps.Reported() || steps.ReportedNone() != "" {
		t.Fatal("a report of the task before counted")
	}
	change := Build{Kind: BuildChange, TaskSeq: 0, Attempt: 2, PublishedSeq: 2, PublishedPR: 7}
	if change.ReportSeq() != 2 || !change.Reported() || change.ReportedNone() != "" {
		t.Fatalf("change build: %d, %v", change.ReportSeq(), change.Reported())
	}
	change.Attempt = 3
	if change.Reported() {
		t.Fatal("an attempt before's report counted")
	}
}
