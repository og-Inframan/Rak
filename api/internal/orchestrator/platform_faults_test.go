package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/inframan-tech/inframan-go"

	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
)

// A release Inframan failed, not the app (platform_faults.go): released
// again with no builder run, and never a fix.

// faultyPlatform is Inframan whose releases of some revisions fail for its
// own fault, as Prod's did on 2026-11-29: the Postgres the app's
// inframan.yaml declares did not install. Every other answer is the fake's.
type faultyPlatform struct {
	*fakePlatform
	mu sync.Mutex
	// faulty is the revisions whose failure is the platform's.
	faulty map[int]bool
}

// installFault is what ReleaseFailure answers of a release that failed so.
func installFault(revision int) string {
	return fmt.Sprintf("Release %d (Push (main, abc1234)) failed.\n\n"+
		"Service web failed before any of its steps ran. Inframan's log of it:\n"+
		"[04:12:26] Installing postgres bakery-db, which inframan.yaml declares under appstore: — the release builds its services once it is ready\n"+
		"[04:14:57] postgres bakery-db did not install: timed out waiting for clusters/bakery-db to become Ready (last error: context deadline exceeded); "+
		"Ready=False (ClusterIsNotReady): Cluster Is Not Ready (type: READINESS_TIMEOUT, retryable: false). The next release tries it again.\n", revision)
}

func (f *faultyPlatform) ReleaseFailure(ctx context.Context, appID string, revision int) (string, error) {
	f.mu.Lock()
	faulty := f.faulty[revision]
	f.mu.Unlock()
	if faulty {
		f.fakePlatform.mu.Lock()
		f.fakePlatform.calls = append(f.fakePlatform.calls, "ReleaseFailure "+appID)
		f.fakePlatform.mu.Unlock()
		return installFault(revision), nil
	}
	return f.fakePlatform.ReleaseFailure(ctx, appID, revision)
}

// replayingPlatform is faultyPlatform that releases a commit again
// (replay_release): each replay a release of its own, newer than every
// other, going as outcomes says in turn (succeeded where it says none), a
// replay that fails failing for the platform's fault again.
type replayingPlatform struct {
	*faultyPlatform
	// outcomes is how each replay goes, in turn.
	outcomes []string
	// refuse is what ReplayRelease answers, where set.
	refuse error
	// replays is each commit released again, in order, and the revision it
	// is listed as (0 until Releases first lists it).
	replays []replay
	// unlisted is how many looks at the releases a replay is not listed
	// yet: Inframan answers replay_release before the release is a revision.
	unlisted int
}

type replay struct {
	app, commit string
	revision    int
	looks       int
}

func newReplaying(pf *fakePlatform, faulty ...int) *replayingPlatform {
	f := &faultyPlatform{fakePlatform: pf, faulty: map[int]bool{}}
	for _, n := range faulty {
		f.faulty[n] = true
	}
	return &replayingPlatform{faultyPlatform: f}
}

// replayed is each replay asked, as "<application> <commit>".
func (r *replayingPlatform) replayed() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, rp := range r.replays {
		out = append(out, rp.app+" "+rp.commit)
	}
	return out
}

func (r *replayingPlatform) ReplayRelease(_ context.Context, appID, commit string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refuse != nil {
		return r.refuse
	}
	r.replays = append(r.replays, replay{app: appID, commit: commit})
	return nil
}

func (r *replayingPlatform) Releases(ctx context.Context, appID string) ([]inframan.Release, error) {
	rels, err := r.fakePlatform.Releases(ctx, appID)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	newest := 0
	for _, rel := range rels {
		newest = max(newest, rel.Revision)
	}
	for _, rp := range r.replays {
		newest = max(newest, rp.revision)
	}
	for i := range r.replays {
		rp := &r.replays[i]
		if rp.app != appID {
			continue
		}
		if rp.looks++; rp.looks <= r.unlisted {
			continue
		}
		if rp.revision == 0 {
			newest++
			rp.revision = newest
		}
		status := "succeeded"
		if i < len(r.outcomes) {
			status = r.outcomes[i]
		}
		if status == "failed" {
			r.faulty[rp.revision] = true
		}
		// Newest first, as Inframan lists them.
		rels = append([]inframan.Release{{Revision: rp.revision, Commit: rp.commit[:7], Status: status}}, rels...)
	}
	return rels, nil
}

// lastStepFailsOnInframan is the bakery in steps, each a run of its own,
// its last step's merge released as revision 3, which fails for the
// platform's fault.
func lastStepFailsOnInframan(t *testing.T, inOneRun bool) (*env, *replayingPlatform) {
	t.Helper()
	e := stepsEnv(t, bakerySteps, inOneRun, true)
	e.pf.releases = []string{"succeeded", "succeeded", "failed"}
	return e, newReplaying(e.pf, 3)
}

func TestAReleaseThePlatformFailedIsReleasedAgainNotFixed(t *testing.T) {
	e, pf := lastStepFailsOnInframan(t, false)
	// The release that failed is the merge's newest until the replay's is
	// listed: it is not taken for the replay's.
	pf.unlisted = 3
	e.runAll(New(e.config("w1"), e.st, pf, e.gh))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	// No builder run for it: the step's own and the two before it alone.
	if n := len(e.pf.inputs()); n != 3 {
		t.Fatalf("%d runs", n)
	}
	last := e.builds()[2]
	if len(pf.replayed()) != 1 || pf.replayed()[0] != "app-bakery "+last.MergedSHA {
		t.Fatalf("replays %q, of %s", pf.replayed(), last.MergedSHA)
	}
	msgs := e.messages(last.ID)
	want := "release: Release 3 failed on Inframan's side, not in the app: postgres bakery-db did not install: timed out waiting for " +
		"clusters/bakery-db to become Ready. RAK releases commit " + short(last.MergedSHA) + " again, with no change to the app."
	if !hasLine(msgs, want) || !hasLine(msgs, "release: Release 4 is out.") || last.Revision != 4 {
		t.Fatalf("revision %d, events:\n%s", last.Revision, strings.Join(msgs, "\n"))
	}
	if p := e.project1(); p.Status != store.ProjectLive || p.Error != "" {
		t.Fatalf("project %+v", p)
	}
}

// The replay's release is waited for from when it was asked: a release that
// took most of the wait to fail leaves its replay the whole of it.
func TestAReplaysReleaseHasTheWholeWait(t *testing.T) {
	e, pf := lastStepFailsOnInframan(t, false)
	e.pf.releaseAfter = 12 // each release two minutes
	pf.unlisted = 12
	cfg := e.config("w1")
	cfg.ReleaseWait = 3 * time.Minute
	e.runAll(New(cfg, e.st, pf, e.gh))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:succeeded" {
		t.Fatalf("the builds ran as %s:\n%s", got, strings.Join(e.messages(e.builds()[2].ID), "\n"))
	}
}

func TestAReleaseThePlatformFailsTwiceEndsTheBuildWithNoFix(t *testing.T) {
	e, pf := lastStepFailsOnInframan(t, false)
	pf.outcomes = []string{"failed"}
	e.runAll(New(e.config("w1"), e.st, pf, e.gh))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:failed" {
		t.Fatalf("the builds ran as %s", got)
	}
	if n := len(e.pf.inputs()); n != 3 || len(pf.replayed()) != 1 {
		t.Fatalf("%d runs, replays %q", n, pf.replayed())
	}
	last := e.builds()[2]
	want := "The app's release 4 failed on Inframan's side, not in the app, and again when RAK released it once more: postgres bakery-db " +
		"did not install: timed out waiting for clusters/bakery-db to become Ready. Nothing in the app made it fail, so RAK did not ask " +
		"the builder to change it."
	if last.Error != want {
		t.Fatalf("the build's error:\n %s\nwant\n %s", last.Error, want)
	}
	if p := e.project1(); p.Status != store.ProjectLive || !strings.HasSuffix(p.Error, want) || !strings.HasPrefix(p.Error, "Step 3 of 3") {
		t.Fatalf("project %+v", p)
	}
}

// A steps build's run waits while the merge is released again, and goes on
// with no fix task.
func TestAStepsRunWaitsWhileThePlatformsFailureIsReleasedAgain(t *testing.T) {
	e, pf := lastStepFailsOnInframan(t, true)
	e.runAll(New(e.config("w1"), e.st, pf, e.gh))
	if got := e.kinds(); got != "initial:1:succeeded steps:2:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	runs := e.stepsRuns()
	if len(runs) != 1 || taskWords(runs[0]) != "step:2 step:3" {
		t.Fatalf("the steps runs: %d, tasks %s", len(runs), taskWords(runs[0]))
	}
	steps := e.builds()[1]
	if len(pf.replayed()) != 1 || steps.RunFixes != 0 || steps.LiveThrough != 3 {
		t.Fatalf("replays %q, the steps build %+v", pf.replayed(), steps)
	}
}

// Where Inframan refuses to release the merge again, or cannot, the builder
// fixes it, as before.
func TestAReplayThePlatformRefusesIsFixedAsBefore(t *testing.T) {
	e, pf := lastStepFailsOnInframan(t, false)
	pf.refuse = &sdk.Error{Status: 409, Message: "the application has a release running"}
	e.runAll(New(e.config("w1"), e.st, pf, e.gh))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:failed fix:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	in := e.pf.inputs()
	if len(in) != 4 || !strings.Contains(in[3], "postgres bakery-db did not install") {
		t.Fatalf("the fix's input: %q", in[len(in)-1])
	}

	e, pf = lastStepFailsOnInframan(t, false)
	e.runAll(New(e.config("w1"), e.st, pf.faultyPlatform, e.gh))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:failed fix:3:succeeded" {
		t.Fatalf("with no replays the builds ran as %s", got)
	}
}

// A failure of the app's own is fixed, never released again.
func TestTheAppsOwnFailureIsNotReleasedAgain(t *testing.T) {
	e, pf := lastStepFailsOnInframan(t, false)
	pf.faulty = map[int]bool{}
	e.runAll(New(e.config("w1"), e.st, pf, e.gh))
	if got := e.kinds(); got != "initial:1:succeeded step:2:succeeded step:3:failed fix:3:succeeded" {
		t.Fatalf("the builds ran as %s", got)
	}
	if len(pf.replayed()) != 0 {
		t.Fatalf("replays %q", pf.replayed())
	}
}
