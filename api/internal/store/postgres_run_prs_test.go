package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// A run's pull requests are kept as the orchestrator last read them: each
// write replaces the last, and a run with none kept is not found.
func TestARunsPullRequestsAreKeptAsLastRead(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if _, _, err := st.RunPRs(ctx, "run-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("none kept: %v", err)
	}
	first := []RunPR{{Number: 12, Branch: "rak/step-2", State: "open"}}
	if err := st.KeepRunPRs(ctx, "run-1", first); err != nil {
		t.Fatal(err)
	}
	got, seen, err := st.RunPRs(ctx, "run-1")
	if err != nil || !reflect.DeepEqual(got, first) || seen.IsZero() {
		t.Fatalf("kept %v at %v, %v", got, seen, err)
	}
	then := []RunPR{{Number: 13, Branch: "rak/step-3", State: "open", Unfinished: true}, {Number: 12, Branch: "rak/step-2", State: "merged"}}
	if err := st.KeepRunPRs(ctx, "run-1", then); err != nil {
		t.Fatal(err)
	}
	if got, _, err = st.RunPRs(ctx, "run-1"); err != nil || !reflect.DeepEqual(got, then) {
		t.Fatalf("kept again %v, %v", got, err)
	}
	if _, _, err := st.RunPRs(ctx, "run-2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another run's: %v", err)
	}
	if err := st.KeepRunPRs(ctx, "", first); err == nil {
		t.Fatal("a run with no id was kept")
	}
}
