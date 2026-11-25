package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// fakeOrchestrator does to the store what RAK's orchestrator does, without
// Inframan or GitHub: a build claimed, taken through its stages, and, for
// a brief whose release fails, a fix build that succeeds.
type fakeOrchestrator struct {
	st *memStore
	// failRelease names the briefs whose first release fails.
	failRelease map[string]bool
}

func (f *fakeOrchestrator) Run(ctx context.Context) error {
	for {
		b, ok, err := f.st.ClaimBuild(ctx, "fake", time.Minute)
		if err != nil {
			return err
		}
		if !ok {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Millisecond):
				continue
			}
		}
		p, _ := f.st.Project(ctx, b.ProjectID)
		brief := strings.Split(p.Slug, "-")[1]
		p.RepoFullName, p.AppID, p.BuilderAppID = "rak-apps/"+p.Slug, "app-"+p.Slug, "app-"+p.Slug+"-builder"
		for _, stage := range []store.BuildStage{store.StageRepo, store.StageApp, store.StageBuilder, store.StageRun, store.StagePullRequest, store.StageMerge, store.StageRelease} {
			b.Stage = stage
			_ = f.st.AddBuildEvent(ctx, b.ID, stage, "at "+string(stage))
		}
		b.PRNumber, b.PRURL, b.Revision, b.CostMicros = 1, "https://github.com/"+p.RepoFullName+"/pull/1", 3, 2_920_000
		if f.failRelease[brief] && b.Kind == store.BuildInitial {
			// The build ends and its fix is queued in one write, as the
			// orchestrator does: a runner looking in between sees one or the
			// other, never a project with nothing left to run.
			b.Status, b.Error = store.BuildFailed, "the release failed"
			_, _ = f.st.FinishBuildAndQueue(ctx, b, store.Build{ProjectID: p.ID, Kind: store.BuildFix, Status: store.BuildQueued, Stage: store.StageRun})
			_ = f.st.UpdateProject(ctx, p)
			continue
		}
		b.Stage, b.Status, b.Revision = store.StageDone, store.BuildSucceeded, b.Revision+1
		_ = f.st.UpdateBuild(ctx, b)
		p.Status, p.LiveURL = store.ProjectLive, "https://web-"+p.Slug+".example"
		_ = f.st.UpdateProject(ctx, p)
	}
}

type fakeDeactivator struct {
	mu   sync.Mutex
	apps []string
}

func (d *fakeDeactivator) Deactivate(_ context.Context, appID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.apps = append(d.apps, appID)
	return nil
}

func TestARunRecordsWhatEachBriefCameTo(t *testing.T) {
	briefs, problems, err := LoadBriefs("briefs")
	if err != nil || len(problems) > 0 {
		t.Fatalf("briefs: %v %v", err, problems)
	}
	briefs, err = pick(briefs, []string{"bakery", "salon"})
	if err != nil {
		t.Fatal(err)
	}
	st := newMemStore()
	out := filepath.Join(t.TempDir(), "results.json")
	var stdout bytes.Buffer
	stopper := &fakeDeactivator{}
	o := options{out: out, timeout: time.Minute, poll: time.Millisecond, parallel: 2}
	eng := &fakeOrchestrator{st: st, failRelease: map[string]bool{"salon": true}}
	if err := evaluate(context.Background(), o, briefs, st, eng, stopper, "t1", &stdout); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var results []Result
	if err := json.Unmarshal(raw, &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("results: %+v", results)
	}
	bakery, salon := results[0], results[1]
	if bakery.Brief != "bakery" || bakery.Status != "live" || !bakery.PROpened || bakery.Release != OutcomeSucceeded ||
		bakery.Smoke != OutcomePassed || bakery.CostUSD != 2.92 || bakery.Builds != 1 || bakery.Revision != 4 {
		t.Errorf("bakery came to %+v", bakery)
	}
	if salon.Brief != "salon" || salon.Status != "live" || salon.Builds != 2 || salon.FixBuilds != 1 || salon.CostUSD != 5.84 {
		t.Errorf("salon, whose first release failed and whose fix went live, came to %+v", salon)
	}
	sort.Strings(stopper.apps)
	want := []string{"app-" + bakery.Slug, "app-" + bakery.Slug + "-builder", "app-" + salon.Slug, "app-" + salon.Slug + "-builder"}
	sort.Strings(want)
	if !slices.Equal(stopper.apps, want) {
		t.Errorf("deactivated %v; both evals' applications, the app's and the builder's of each: %v", stopper.apps, want)
	}
	if bakery.BuilderAppID != "app-"+bakery.Slug+"-builder" {
		t.Errorf("bakery's builder application is %q", bakery.BuilderAppID)
	}
	logged, err := os.ReadFile(filepath.Join(strings.TrimSuffix(out, ".json"), "salon.log"))
	if err != nil || !strings.Contains(string(logged), "fix") || !strings.Contains(string(logged), "release") {
		t.Errorf("salon's log is %q, %v", logged, err)
	}
	if !strings.Contains(stdout.String(), "2 of 2 live") {
		t.Errorf("the table says:\n%s", stdout.String())
	}
}

func TestARunWithoutApprovalSpendsNothing(t *testing.T) {
	var stdout bytes.Buffer
	err := run(context.Background(), options{briefs: "briefs"}, &stdout)
	if err == nil || !strings.Contains(err.Error(), "--approve-spend") {
		t.Errorf("a run with neither --dry-run nor --approve-spend went ahead: %v", err)
	}
	stdout.Reset()
	if err := run(context.Background(), options{briefs: "briefs", dryRun: true}, &stdout); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "15 briefs are specs") {
		t.Errorf("a dry run says:\n%s", stdout.String())
	}
}

func TestAStoppedOrchestratorEndsTheRun(t *testing.T) {
	briefs, _, _ := LoadBriefs("briefs")
	briefs, _ = pick(briefs, []string{"gym"})
	st := newMemStore()
	o := options{out: filepath.Join(t.TempDir(), "r.json"), timeout: time.Minute, poll: time.Millisecond, parallel: 1}
	err := evaluate(context.Background(), o, briefs, st, stoppedEngine{}, &fakeDeactivator{}, "t2", &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "the orchestrator") {
		t.Errorf("a run whose orchestrator stopped ended with %v", err)
	}
	raw, _ := os.ReadFile(o.out)
	if !strings.Contains(string(raw), `"brief": "gym"`) {
		t.Errorf("its results were not written: %s", raw)
	}
}

type stoppedEngine struct{}

func (stoppedEngine) Run(context.Context) error { return context.Canceled }
