package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// A run of one brief does what RAK does once the customer presses Build it
// (docs/plans/rak-platform.md, C4): the spec proposed and accepted, the
// project building, an initial build queued. RAK's orchestrator, running
// beside it on the same store, takes the build from there: the repository,
// the application, the builder's run, its pull request, the merge, the
// release and the smoke test, and any fix builds a failed release starts.
// The run watches the store until no build of the project is left to run.

// Result is what one brief came to, as the results file keeps it.
type Result struct {
	Brief   string `json:"brief"`
	Title   string `json:"title"`
	Project string `json:"project_id,omitempty"`
	Slug    string `json:"slug,omitempty"`
	Repo    string `json:"repo,omitempty"`
	AppID   string `json:"app_id,omitempty"`
	// BuilderAppID is the builder's own application; "" where the app's holds
	// it (a project made before builders had their own).
	BuilderAppID string `json:"builder_app_id,omitempty"`
	// PROpened is whether any build's run opened a pull request, and PRURL
	// the last one.
	PROpened bool   `json:"pr_opened"`
	PRURL    string `json:"pr_url,omitempty"`
	// Release is succeeded, failed or not_reached; Revision the last one's.
	Release  string `json:"release"`
	Revision int    `json:"revision,omitempty"`
	// Smoke is passed, failed or not_reached.
	Smoke   string `json:"smoke"`
	LiveURL string `json:"live_url,omitempty"`
	// Status is the project's at the end: live, failed, or what it stood at
	// when the run gave up (Error says why).
	Status     string  `json:"status"`
	Builds     int     `json:"builds"`
	FixBuilds  int     `json:"fix_builds"`
	CostUSD    float64 `json:"cost_usd"`
	Minutes    float64 `json:"minutes"`
	Error      string  `json:"error,omitempty"`
	StartedAt  string  `json:"started_at"`
	FinishedAt string  `json:"finished_at"`
}

// Outcomes of a release and of a smoke test.
const (
	OutcomeSucceeded  = "succeeded"
	OutcomePassed     = "passed"
	OutcomeFailed     = "failed"
	OutcomeNotReached = "not_reached"
)

// runner drives briefs through the orchestrator over st.
type runner struct {
	st      store.Store
	user    store.User
	runID   string
	poll    time.Duration
	timeout time.Duration
	now     func() time.Time
	// log is where each build's events are written as they come.
	log io.Writer
}

// queue does what Build it does for b, and returns the project and its build.
func (r *runner) queue(ctx context.Context, b Brief) (store.Project, store.Build, error) {
	p, err := r.st.CreateProject(ctx, r.user.ID, fmt.Sprintf("eval %s %s", b.Name, r.runID))
	if err != nil {
		return store.Project{}, store.Build{}, fmt.Errorf("project: %w", err)
	}
	// A brief is a spec from before steps: built in one, of its kind.
	spec, err := r.st.ProposeSpec(ctx, p.ID, b.Kind, b.Title, b.Summary, b.Markdown, nil)
	if err != nil {
		return p, store.Build{}, fmt.Errorf("spec: %w", err)
	}
	if _, err := r.st.AcceptSpec(ctx, spec.ID); err != nil {
		return p, store.Build{}, fmt.Errorf("accept: %w", err)
	}
	if p, err = r.st.Project(ctx, p.ID); err != nil {
		return p, store.Build{}, err
	}
	p.Status = store.ProjectBuilding
	if err := r.st.UpdateProject(ctx, p); err != nil {
		return p, store.Build{}, err
	}
	build, err := r.st.CreateBuild(ctx, store.Build{
		ProjectID: p.ID, Kind: store.BuildInitial, SpecID: spec.ID, Attempt: 1,
		Status: store.BuildQueued, Stage: store.StageRepo,
	})
	if err != nil {
		return p, store.Build{}, fmt.Errorf("build: %w", err)
	}
	return p, build, nil
}

// wait watches the project until none of its builds is left to run, or the
// run's time is up, writing each build's events as they come.
func (r *runner) wait(ctx context.Context, projectID string) error {
	deadline := r.now().Add(r.timeout)
	seen := map[string]int64{}
	for {
		builds, err := r.st.BuildsOf(ctx, projectID)
		if err != nil {
			return err
		}
		for i := len(builds) - 1; i >= 0; i-- { // oldest first
			b := builds[i]
			events, err := r.st.BuildEvents(ctx, b.ID, seen[b.ID])
			if err != nil {
				return err
			}
			for _, e := range events {
				fmt.Fprintf(r.log, "%s  %-6s %-12s %s\n", e.At.UTC().Format(time.TimeOnly), b.Kind, e.Stage, e.Message)
				seen[b.ID] = e.ID
			}
		}
		if _, err := r.st.ActiveBuild(ctx, projectID); errors.Is(err, store.ErrNotFound) && len(builds) > 0 {
			return nil
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if !r.now().Before(deadline) {
			return fmt.Errorf("gave up after %s with a build still running", r.timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.poll):
		}
	}
}

// one runs a brief to its end and says what it came to.
func (r *runner) one(ctx context.Context, b Brief) Result {
	start := r.now()
	res := Result{Brief: b.Name, Title: b.Title, StartedAt: start.UTC().Format(time.RFC3339)}
	p, _, err := r.queue(ctx, b)
	res.Project, res.Slug = p.ID, p.Slug
	if err == nil {
		err = r.wait(ctx, p.ID)
	}
	if err != nil {
		res.Error = err.Error()
	}
	r.summarize(ctx, p.ID, &res)
	end := r.now()
	res.FinishedAt = end.UTC().Format(time.RFC3339)
	res.Minutes = round(end.Sub(start).Minutes(), 1)
	return res
}

// summarize reads what the project and its builds came to into res.
func (r *runner) summarize(ctx context.Context, projectID string, res *Result) {
	res.Release, res.Smoke = OutcomeNotReached, OutcomeNotReached
	if projectID == "" {
		return
	}
	p, err := r.st.Project(ctx, projectID)
	if err != nil {
		return
	}
	// Named from its brief's title before its repository was made.
	res.Slug = p.Slug
	res.Status, res.Repo, res.AppID, res.BuilderAppID, res.LiveURL = string(p.Status), p.RepoFullName, p.AppID, p.BuilderAppID, p.LiveURL
	if p.Error != "" && res.Error == "" {
		res.Error = p.Error
	}
	builds, err := r.st.BuildsOf(ctx, projectID)
	if err != nil {
		return
	}
	res.Builds = len(builds)
	var cost int64
	for i := len(builds) - 1; i >= 0; i-- { // oldest first, so the last build's say wins
		b := builds[i]
		cost += b.CostMicros
		if b.Kind == store.BuildFix {
			res.FixBuilds++
		}
		if b.PRNumber > 0 || b.PRURL != "" {
			res.PROpened, res.PRURL = true, b.PRURL
		}
		if b.Revision > 0 {
			res.Revision = b.Revision
		}
		switch {
		case b.Stage == store.StageSmoke || b.Stage == store.StageDone:
			res.Release = OutcomeSucceeded
		case b.Stage == store.StageRelease && b.Status == store.BuildFailed:
			res.Release = OutcomeFailed
		}
		switch {
		case b.Stage == store.StageDone && b.Status == store.BuildSucceeded:
			res.Smoke = OutcomePassed
		case b.Stage == store.StageSmoke && b.Status == store.BuildFailed:
			res.Smoke = OutcomeFailed
		}
	}
	if p.Status == store.ProjectLive {
		res.Release, res.Smoke = OutcomeSucceeded, OutcomePassed
	}
	res.CostUSD = round(float64(cost)/1e6, 2)
}

func round(v float64, places int) float64 {
	scale := 1.0
	for i := 0; i < places; i++ {
		scale *= 10
	}
	return float64(int64(v*scale+0.5)) / scale
}
