package mcpserver

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/orchestrator/storefake"
	"github.com/og-inframan/rak/api/internal/store"
)

// A pull request a builder reports is checked against its run's, as the
// orchestrator read them from Inframan (store.RunPRStore), before anything
// of it is kept: a report RAK cannot check is never taken on trust.

// {"published": {}} (or a task id alone) publishes nothing: it is answered
// as {} is, and nothing of the build changes.
func TestAnEmptyReportAsksHowThingsStand(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b := f.steps(t, "run-1")
	_, isErr, want := f.nextAsIs(t, "run-1", map[string]any{})
	if isErr || want["task"] != "step" {
		t.Fatalf("asked with {}: %v %v", isErr, want)
	}
	for _, args := range []map[string]any{
		{"published": map[string]any{}},
		{"published": map[string]any{"task_id": buildtask.TaskID(b)}},
	} {
		text, isErr, got := f.nextAsIs(t, "run-1", args)
		if isErr || !reflect.DeepEqual(got, want) {
			t.Fatalf("%v: %v %s", args, isErr, text)
		}
		if now, _ := f.st.Build(ctx, b.ID); now.PublishedPR != 0 || now.PublishedSeq != 0 || now.ReportedNone() != "" {
			t.Fatalf("%v: a report was kept: %+v", args, now)
		}
	}
	// What says where a change is, with no pull request, is still refused.
	if _, isErr, _ := f.nextAsIs(t, "run-1", map[string]any{"published": map[string]any{"where": "/admin"}}); !isErr {
		t.Fatal("a where without a pull request was taken")
	}
}

// A pull request that is not one of the run's, or not open, or a draft, or
// an earlier task's, is not kept, and the build is as it was. One RAK
// cannot see among the run's is checked again by the builder after a wait
// of TaskWait at most: never kept unchecked.
func TestAReportedPullRequestThatIsNotTheTasksIsNotKept(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b := f.steps(t, "run-1")
	b.LastPR = 6
	f.set(t, b)
	b, _ = f.st.Build(ctx, b.ID)
	if err := f.st.KeepRunPRs(ctx, "run-1", []store.RunPR{
		{Number: 5, Branch: "rak/old", State: "open"},
		{Number: 8, Branch: "rak/closed", State: "closed"},
		{Number: 9, Branch: "rak/draft", State: "open", Unfinished: true},
	}); err != nil {
		t.Fatal(err)
	}
	f.runPRs(t, "run-other", 20)
	unchanged := func(why string) {
		t.Helper()
		got, _ := f.st.Build(ctx, b.ID)
		if got.PublishedPR != 0 || got.PublishedSeq != 0 || got.PRNumber != 0 || got.Status != b.Status || got.Stage != b.Stage {
			t.Fatalf("%s: the build changed: %+v", why, got)
		}
	}

	for _, c := range []struct {
		pr   int
		said string
	}{{8, "#8 is closed"}, {9, "is a draft"}, {5, "#5 was an earlier task's"}} {
		text, isErr, res := f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": c.pr}})
		if !strings.Contains(text, c.said) {
			t.Fatalf("#%d: %v %s %v", c.pr, isErr, text, res)
		}
		unchanged(text)
	}

	// Another run's, or one Inframan has not shown: waited for, then the
	// builder checks it and reports it again.
	start := f.slept
	text, isErr, res := f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 20}})
	if isErr || res["task"] != "wait" || res["seconds"] != float64(recheckWait) ||
		!strings.Contains(text, "cannot see pull request #20") || !strings.Contains(text, `\"pr\": 20}}`) {
		t.Fatalf("another run's: %v %s", isErr, text)
	}
	if polls := f.slept - start; polls == 0 || polls > 120 {
		t.Fatalf("another run's: %d polls", polls)
	}
	unchanged("another run's")

	// The run's pull requests cannot be read: nothing is taken on trust.
	f.st.Fail = func(m string) error {
		if m == "RunPRs" {
			return storefake.ErrInjected
		}
		return nil
	}
	f.runPRs(t, "run-1", 7)
	text, isErr, res = f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 7}})
	if isErr || res["task"] != "wait" || !strings.Contains(text, "report it again") {
		t.Fatalf("unread: %v %s", isErr, text)
	}
	unchanged("unread")
	f.st.Fail = nil

	// Once Inframan shows it, it is kept.
	if _, isErr, res = f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 7}}); isErr || res["task"] != "wait" {
		t.Fatalf("the run's own: %v %v", isErr, res)
	}
	if got, _ := f.st.Build(ctx, b.ID); got.PublishedPR != 7 || got.PublishedSeq != b.TaskSeq {
		t.Fatalf("the run's own was not kept: %+v", got)
	}
}

// A pull request the orchestrator has not read yet is waited for, and kept
// as soon as it is.
func TestAReportedPullRequestIsKeptOnceInframanShowsIt(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b := f.steps(t, "run-1")
	start := f.slept
	f.onSleep = func(n int) {
		if n-start == 4 {
			f.runPRs(t, "run-1", 12)
		}
	}
	if _, isErr, res := f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 12}}); isErr || res["task"] != "wait" {
		t.Fatalf("%v %v", isErr, res)
	}
	f.onSleep = nil
	if got, _ := f.st.Build(ctx, b.ID); got.PublishedPR != 12 {
		t.Fatalf("not kept: %+v", got)
	}
}

// A report made again is answered as the first was, checked no more and
// kept once; a release RAK never starts on is answered, at the call's end,
// with a check and a report again rather than a wait for ever; a release
// RAK starts is waited on as it always was.
func TestAReportMadeAgainIsKeptOnceAndARelease(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	b := f.steps(t, "run-1")
	f.runPRs(t, "run-1", 12)

	text, isErr, res := f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 12, "summary": "The orders page."}})
	if isErr || res["task"] != "wait" || res["seconds"] != float64(recheckWait) ||
		!strings.Contains(text, "RAK has not started on pull request #12 yet") || !strings.Contains(text, "report it again") {
		t.Fatalf("a release not started: %v %s", isErr, text)
	}
	first, _ := f.st.Build(ctx, b.ID)
	if first.PublishedPR != 12 || first.PublishedSeq != b.TaskSeq {
		t.Fatalf("not kept: %+v", first)
	}

	// Made again, as told: not checked again (the run's pull requests
	// cannot be read now), and kept as it was.
	f.st.Fail = func(m string) error {
		if m == "RunPRs" {
			return storefake.ErrInjected
		}
		return nil
	}
	if _, isErr, res = f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 12, "summary": "The orders page."}}); isErr || res["task"] != "wait" {
		t.Fatalf("made again: %v %v", isErr, res)
	}
	if again, _ := f.st.Build(ctx, b.ID); again.PublishedPR != 12 || again.PublishedSeq != first.PublishedSeq || again.PRNumber != 0 {
		t.Fatalf("made again: %+v", again)
	}
	f.st.Fail = nil

	// RAK starts on it meanwhile: the builder waits on its release, as
	// ever, and is never told to report it again.
	start := f.slept
	f.onSleep = func(n int) {
		if n-start == 3 {
			got, _ := f.st.Build(ctx, b.ID)
			got.PRNumber = 12
			f.set(t, got)
		}
	}
	text, isErr, res = f.next(t, "run-1", map[string]any{"published": map[string]any{"pr": 12}})
	f.onSleep = nil
	if isErr || res["task"] != "wait" || strings.Contains(text, "report it again") {
		t.Fatalf("a release started: %v %s", isErr, text)
	}
	if got, _ := f.st.Build(ctx, b.ID); got.PRNumber != 12 || got.PublishedPR != 12 {
		t.Fatalf("a release started: %+v", got)
	}
}
