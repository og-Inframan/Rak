package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

type liveAnswer struct {
	Build     store.Build
	Events    []store.BuildEvent
	Activity  []store.Activity
	Pace      buildPace
	LiveURL   string `json:"live_url"`
	LiveFrame bool   `json:"live_frame"`
}

func TestABuildsLiveFeedIsServedBesideItsEvents(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("feed@example.com")
	pr := c.project("p")
	b, _ := r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial})
	var lines []store.Activity
	for i := 0; i < 40; i++ {
		lines = append(lines, store.Activity{RunID: "run-1", Seq: i + 1, Step: 1, Words: fmt.Sprintf("Line %d", i)})
	}
	lines[39].Done = true
	if err := r.pg.AddActivity(ctx, b.ID, lines); err != nil {
		t.Fatal(err)
	}
	path := "/api/projects/" + pr.ID + "/builds/" + b.ID + "/events"
	var out liveAnswer
	if status := c.do("GET", path, nil, &out); status != 200 {
		t.Fatalf("%d", status)
	}
	// A first read is the feed's newest lines; the next, what came after.
	if len(out.Activity) != liveTail || out.Activity[0].Words != "Line 10" || !out.Activity[liveTail-1].Done || out.LiveURL != "" || out.LiveFrame {
		t.Fatalf("first read %+v", out)
	}
	last := out.Activity[liveTail-1].ID
	_ = r.pg.AddActivity(ctx, b.ID, []store.Activity{{RunID: "run-1", Seq: 41, Words: "Running the tests"}})
	c.do("GET", fmt.Sprintf("%s?after=0&activity_after=%d", path, last), nil, &out)
	if len(out.Activity) != 1 || out.Activity[0].Words != "Running the tests" {
		t.Fatalf("after: %+v", out.Activity)
	}
	// What a line was read from is not the customer's.
	resp := c.request("GET", path, nil, false)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if raw := string(body); strings.Contains(raw, "run-1") || strings.Contains(raw, `"seq"`) {
		t.Fatalf("a line carries its run: %s", raw)
	}
	if status, code := c.refused("GET", path+"?activity_after=x", nil); status != 400 || code != "invalid_activity_after" {
		t.Fatalf("activity_after x: %d %s", status, code)
	}
}

func TestAStepsPaceIsWhatTheStepsBeforeTook(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("pace@example.com")
	pr := c.project("p")
	spec := must(r.pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "t", "s", "m", []store.Step{{Title: "A"}, {Title: "B"}, {Title: "C"}}))
	path := func(b store.Build) string { return "/api/projects/" + pr.ID + "/builds/" + b.ID + "/events" }

	// The first step's build: a background build that waited for a design,
	// then built once it was chosen. Its step began at the choice.
	now := time.Now().UTC().Truncate(time.Second)
	first := must(r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial, SpecID: spec.ID, Step: 1}))
	var out liveAnswer
	started := now.Add(-2 * time.Hour)
	first.Status, first.StartedAt = store.BuildRunning, &started
	_ = r.store.UpdateBuild(ctx, first)
	_ = r.store.AddBuildEvent(ctx, first.ID, store.StageGo, "The app's home is ready; waiting for a design to be chosen.")
	c.do("GET", path(first), nil, &out)
	if out.Pace.StepStartedAt != nil || out.Pace.StepSeconds != 0 {
		t.Fatalf("a step not begun: %+v", out.Pace)
	}
	_ = r.store.AddBuildEvent(ctx, first.ID, store.StageGo, "Wrote SPEC.md, the design and the plan to rak-apps/p.")
	c.do("GET", path(first), nil, &out)
	if out.Pace.StepStartedAt == nil || out.Pace.StepSeconds != 0 {
		t.Fatalf("the first step, under way: %+v", out.Pace)
	}
	// Nothing built yet: no pace. Once it is live, it took what it took.
	chose := *out.Pace.StepStartedAt
	done := chose.Add(10 * time.Minute)
	first.Status, first.Stage, first.FinishedAt = store.BuildSucceeded, store.StageDone, &done
	_ = r.store.UpdateBuild(ctx, first)

	second := must(r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildStep, SpecID: spec.ID, Step: 2}))
	began := now.Add(-4 * time.Minute)
	second.Status, second.StartedAt = store.BuildRunning, &began
	_ = r.store.UpdateBuild(ctx, second)
	c.do("GET", path(second), nil, &out)
	if out.Pace.StepSeconds != 600 || out.Pace.StepStartedAt == nil || !out.Pace.StepStartedAt.Equal(began) {
		t.Fatalf("the second step: %+v", out.Pace)
	}
	// An ended build has no pace.
	second.Status, second.Stage, second.FinishedAt = store.BuildSucceeded, store.StageDone, &now
	if err := r.store.UpdateBuild(ctx, second); err != nil {
		t.Fatal(err)
	}
	out = liveAnswer{}
	c.do("GET", path(second), nil, &out)
	if out.Pace.StepSeconds != 0 || out.Pace.StepStartedAt != nil {
		t.Fatalf("an ended build: %+v", out.Pace)
	}
}

// A steps run's steps took from one going live to the next.
func TestAStepsRunsStepsAreTimedByTheirGoingLive(t *testing.T) {
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("run@example.com")
	pr := c.project("p")
	spec := must(r.pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "t", "s", "m", []store.Step{{Title: "A"}, {Title: "B"}, {Title: "C"}}))
	b := must(r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildSteps, SpecID: spec.ID, Step: 2, FirstStep: 2}))
	began := time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Second)
	b.Status, b.StartedAt = store.BuildRunning, &began
	_ = r.store.UpdateBuild(ctx, b)
	_ = r.store.AddBuildEvent(ctx, b.ID, store.StageSmoke, "Step 2, B, is live at https://web-p.example.")
	var out liveAnswer
	c.do("GET", "/api/projects/"+pr.ID+"/builds/"+b.ID+"/events", nil, &out)
	if out.Pace.StepSeconds <= 0 || out.Pace.StepStartedAt == nil || !out.Pace.StepStartedAt.After(began) {
		t.Fatalf("pace %+v", out.Pace)
	}
}

func TestTheLiveAppIsFramedOnlyWhereItLetsRAK(t *testing.T) {
	var policy atomic.Value
	policy.Store("frame-ancestors 'none'")
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; "+policy.Load().(string))
		w.WriteHeader(200)
	}))
	defer app.Close()
	r := newRig(t, options{plan: plans.Pro})
	ctx := context.Background()
	c := r.customer("frame@example.com")
	pr := c.project("p")
	pr.LiveURL = app.URL
	if err := r.store.UpdateProject(ctx, pr); err != nil {
		t.Fatal(err)
	}
	b, _ := r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial})
	frame := func(pr store.Project, b store.Build) bool {
		var out liveAnswer
		c.do("GET", "/api/projects/"+pr.ID+"/builds/"+b.ID+"/events", nil, &out)
		if out.LiveURL != pr.LiveURL {
			t.Fatalf("live_url %q", out.LiveURL)
		}
		return out.LiveFrame
	}
	// The template's app of before: framed by no one.
	for i := 0; i < 20; i++ {
		if frame(pr, b) {
			t.Fatal("an app that refuses framing was framed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// One that lets RAK's page (the origin it was asked at) frame it is
	// framed, once it has been asked.
	policy.Store("frame-ancestors 'self' " + r.srv.URL)
	other := c.project("other")
	other.LiveURL = app.URL + "/?other"
	if err := r.store.UpdateProject(ctx, other); err != nil {
		t.Fatal(err)
	}
	ob, _ := r.store.CreateBuild(ctx, store.Build{ProjectID: other.ID, Kind: store.BuildInitial})
	deadline := time.Now().Add(3 * time.Second)
	for !frame(other, ob) {
		if time.Now().After(deadline) {
			t.Fatal("an app that lets RAK frame it was never framed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFrameAllowed(t *testing.T) {
	const rak = "https://rak.prod-1.alpha.inframan.live"
	for _, c := range []struct {
		csp, xfo string
		want     bool
	}{
		{"frame-ancestors 'none'", "DENY", false},
		{"default-src 'self'; frame-ancestors 'none'", "", false},
		{"frame-ancestors 'self'", "", false},
		{"frame-ancestors 'self' " + rak, "", true},
		{"frame-ancestors https://*.alpha.inframan.live", "", true},
		{"frame-ancestors https://*.other.example", "", false},
		{"frame-ancestors https:", "", true},
		{"frame-ancestors http://rak.prod-1.alpha.inframan.live", "", false},
		{"frame-ancestors *", "DENY", true},
		{"", "DENY", false},
		{"", "SAMEORIGIN", false},
		{"", "", true},
		{"default-src 'self'", "", true},
		// Two policies: each that names frame-ancestors must allow it.
		{"frame-ancestors " + rak + ", frame-ancestors 'none'", "", false},
	} {
		h := http.Header{}
		if c.csp != "" {
			h.Set("Content-Security-Policy", c.csp)
		}
		if c.xfo != "" {
			h.Set("X-Frame-Options", c.xfo)
		}
		if got := frameAllowed(h, rak); got != c.want {
			t.Errorf("CSP %q, XFO %q: %v, want %v", c.csp, c.xfo, got, c.want)
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// A project's first step has none of its own before it: it goes by how
// long RAK's first steps take, once there are a few to go by.
func TestAFirstStepGoesByWhatRAKsFirstStepsTake(t *testing.T) {
	var mu sync.Mutex
	later := time.Duration(0)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return time.Now().Add(later) }
	r := newRig(t, options{plan: plans.Pro, now: clock})
	ctx := context.Background()
	c := r.customer("first@example.com")
	other := r.customer("other@example.com")
	base := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	built := func(name string, took time.Duration) {
		pr := other.project(name)
		spec := must(r.pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "t", "s", "m", nil))
		b := must(r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial, SpecID: spec.ID, Step: 1}))
		_ = r.store.AddBuildEvent(ctx, b.ID, store.StageGo, "Wrote SPEC.md, the design and the plan to rak-apps/"+name+".")
		events := must(r.store.BuildEvents(ctx, b.ID, 0))
		began := events[0].At
		done := began.Add(took)
		b.Status, b.Stage, b.StartedAt, b.FinishedAt = store.BuildSucceeded, store.StageDone, &base, &done
		if err := r.store.UpdateBuild(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	pr := c.project("mine")
	spec := must(r.pg.ProposeSpec(ctx, pr.ID, store.SpecWebApp, "t", "s", "m", []store.Step{{Title: "A"}, {Title: "B"}}))
	read := func() buildPace {
		b := must(r.store.CreateBuild(ctx, store.Build{ProjectID: pr.ID, Kind: store.BuildInitial, SpecID: spec.ID, Step: 1}))
		started := time.Now().UTC().Add(-time.Minute)
		b.Status, b.StartedAt = store.BuildRunning, &started
		_ = r.store.UpdateBuild(ctx, b)
		_ = r.store.AddBuildEvent(ctx, b.ID, store.StageGo, "Wrote SPEC.md, the design and the plan to rak-apps/mine.")
		var out liveAnswer
		c.do("GET", "/api/projects/"+pr.ID+"/builds/"+b.ID+"/events", nil, &out)
		b.Status, b.Stage, b.Error = store.BuildFailed, store.StageRun, "stopped"
		_ = r.store.UpdateBuild(ctx, b)
		return out.Pace
	}
	// Two first steps built across RAK are too few to go by.
	built("a", 10*time.Minute)
	built("b", 20*time.Minute)
	if p := read(); p.StepSeconds != 0 || p.Typical || p.StepStartedAt == nil {
		t.Fatalf("with two to go by: %+v", p)
	}
	// With three, it is their median, and says so: RAK's first steps are
	// read again once a while has passed.
	built("c", 14*time.Minute)
	if p := read(); p.StepSeconds != 0 {
		t.Fatalf("read again too soon: %+v", p)
	}
	mu.Lock()
	later = firstStepRecheck
	mu.Unlock()
	if p := read(); p.StepSeconds != 14*60 || !p.Typical || p.StepStartedAt == nil {
		t.Fatalf("with three to go by: %+v", p)
	}
}

func TestThePaceOfEarlierBuildsIsReadOnceAWhile(t *testing.T) {
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	c := newPaceCache(func() time.Time { return now })
	reads := 0
	read := func() ([]time.Duration, error) { reads++; return []time.Duration{time.Minute}, nil }
	b := store.Build{ID: "b1"}
	for i := 0; i < 10; i++ {
		if took, err := c.before(b, read); err != nil || len(took) != 1 {
			t.Fatalf("%v %v", took, err)
		}
		now = now.Add(2 * time.Second)
	}
	if reads != 1 {
		t.Fatalf("read %d times over 20 s", reads)
	}
	now = now.Add(paceRecheck)
	_, _ = c.before(b, read)
	if reads != 2 {
		t.Fatalf("read %d times once it was old", reads)
	}
}
