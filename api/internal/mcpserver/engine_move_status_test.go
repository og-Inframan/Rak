package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// A move of the app onto RAK's engine is RAK's own work on it, never a build
// of the customer's: neither get_build_status nor get_project reads one as
// theirs, so a move that stopped is never told to them as their app's build
// stopping (Sidhpura, 2026-11-28: the planner said a live seller portal "was
// stopped midway and nothing was saved", and proposed it again).
func TestAnEngineMoveIsNotTheCustomersBuild(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, b := queuedPlan(t, f)
	ended(t, f, b, store.BuildSucceeded, "")
	move, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildMoveToEngine})
	if err != nil {
		t.Fatal(err)
	}
	ended(t, f, move, store.BuildFailed, "The move to rak-engine stopped: the engine cannot say the app's refusals.")

	_, _, res := toolResult(t, f.post(t, call("get_build_status", nil), nil))
	if res["status"] != "succeeded" {
		t.Fatalf("the customer's newest build is the change's, succeeded: %v", res)
	}
	if e, _ := res["error"].(string); strings.Contains(e, "engine") {
		t.Fatalf("the move's error is told as the customer's: %q", e)
	}
	if _, ok := res["engine_move"]; ok {
		t.Fatalf("a move that ended is not under way: %v", res["engine_move"])
	}
	_, _, res = toolResult(t, f.post(t, call("get_project", nil), nil))
	build, _ := res["build"].(map[string]any)
	if build["kind"] != string(store.BuildChange) || build["status"] != "succeeded" || build["error"] != "" {
		t.Fatalf("get_project's build is the customer's change: %v", build)
	}

	// A move under way is said, as RAK's, beside the customer's build.
	if _, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildMoveToEngine}); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"get_build_status", "get_project"} {
		_, _, res = toolResult(t, f.post(t, call(tool, nil), nil))
		mv, _ := res["engine_move"].(map[string]any)
		if note, _ := mv["note"].(string); !strings.Contains(note, "RAK's own work") || mv["since"] == "" {
			t.Fatalf("%s says no move under way: %v", tool, res)
		}
	}
	_, _, res = toolResult(t, f.post(t, call("get_build_status", nil), nil))
	if res["status"] != "succeeded" {
		t.Fatalf("a move under way is not the customer's build: %v", res)
	}
}

// While RAK moves the app onto its engine, propose_change says so, never
// that a change of the customer's is being made.
func TestAChangeWaitsForAnEngineMoveInWords(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.status(t, store.ProjectLive)
	if _, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildMoveToEngine}); err != nil {
		t.Fatal(err)
	}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_change", portal()), nil))
	if !isErr || !strings.Contains(text, "new engine") || !strings.Contains(text, "nothing of theirs has stopped") {
		t.Fatalf("propose_change during a move: %v %q", isErr, text)
	}
	if strings.Contains(text, "A change to the app is being made") {
		t.Fatalf("a move is told as a change: %q", text)
	}
}
