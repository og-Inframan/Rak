package orchestrator

import (
	"context"
	"testing"

	"github.com/og-inframan/rak/api/internal/inframan"
)

// The pull request a steps build takes for its task is the one its builder
// reported, while the run goes on: never another of the run's, an earlier
// task's, one closed or merged, or one it never reported.
func TestATaskTakesTheReportedPullRequestAlone(t *testing.T) {
	running := inframan.Run{Status: inframan.RunRunning, PullRequests: []inframan.PullRequest{
		{Number: 14, State: "open"}, {Number: 13, State: "closed"}, {Number: 12, State: "open"}, {Number: 9, State: "open"},
	}}
	for _, c := range []struct {
		name     string
		run      inframan.Run
		last     int
		reported int
		said     bool
		want     int
	}{
		{"the reported one", running, 10, 14, true, 14},
		{"the reported one, not the oldest open", running, 10, 14, true, 14},
		{"another run's", running, 10, 20, true, 0},
		{"a closed one", running, 10, 13, true, 0},
		{"an earlier task's", running, 10, 9, true, 0},
		{"nothing said", running, 10, 12, false, 0},
		{"one the run had alone", inframan.Run{Status: inframan.RunRunning, PullRequest: &inframan.PullRequest{Number: 12}}, 10, 12, true, 12},
		{"the run ended: its first new one", inframan.Run{Status: inframan.RunSucceeded, PullRequests: running.PullRequests}, 10, 0, false, 12},
	} {
		got := taskPullRequest(c.run, c.last, c.reported, c.said)
		if (got == nil && c.want != 0) || (got != nil && got.Number != c.want) {
			t.Errorf("%s: %+v, want #%d", c.name, got, c.want)
		}
	}
}

// The run's pull requests are kept as the orchestrator reads them, for
// RAK's MCP server to check a builder's report against.
func TestARunsPullRequestsAreKept(t *testing.T) {
	e := stepsEnv(t, bakerySteps, true, true)
	e.runAll(e.engine("w1"))
	e.pf.mu.Lock()
	var id string
	var want int
	for _, r := range e.pf.runs {
		if r.steps != nil {
			id, want = r.id, len(r.steps.prs)
		}
	}
	e.pf.mu.Unlock()
	prs, _, err := e.st.RunPRs(context.Background(), id)
	if err != nil || want == 0 || len(prs) != want {
		t.Fatalf("run %s: kept %v of %d, %v", id, prs, want, err)
	}
	for _, p := range prs {
		if p.Number <= 0 || p.Unfinished {
			t.Fatalf("kept %+v", prs)
		}
	}
}
