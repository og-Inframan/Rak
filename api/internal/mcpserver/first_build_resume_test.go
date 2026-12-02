package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// A first build that stopped at step 2, step 1 live (SchoolSaathi: the
// cluster could not be reached), is one the owner's Try again from step 2
// builds again: get_project and get_build_status both say so, with the
// button's words, and neither says it once the build is queued again.
func TestTheReadsSayAStoppedFirstBuildCanBeTriedAgain(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	sp, err := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "SchoolSaathi", "s", "m",
		[]store.Step{{Title: "Classes"}, {Title: "Fees"}, {Title: "Reports"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	first, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildInitial, SpecID: sp.ID, Step: 1})
	if err != nil {
		t.Fatal(err)
	}
	ended(t, f, first, store.BuildSucceeded, "")

	// Nothing stopped yet: the next step is the orchestrator's to queue,
	// and no read tells of a button.
	second, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildStep, SpecID: sp.ID, Step: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"get_project", "get_build_status"} {
		if _, _, res := toolResult(t, f.post(t, call(tool, nil), nil)); res["first_build_resume"] != nil {
			t.Fatalf("%s while step 2 is queued: %v", tool, res["first_build_resume"])
		}
	}
	ended(t, f, second, store.BuildFailed, "The run could not be started: connect to the cluster: i/o timeout")
	f.status(t, store.ProjectLive)

	for _, tool := range []string{"get_project", "get_build_status"} {
		_, _, res := toolResult(t, f.post(t, call(tool, nil), nil))
		resume, _ := res["first_build_resume"].(map[string]any)
		if resume["step"] != float64(2) || resume["steps"] != float64(3) || resume["button"] != "Try again from step 2" {
			t.Fatalf("%s's first_build_resume: %v", tool, res["first_build_resume"])
		}
		note, _ := resume["note"].(string)
		if !strings.Contains(note, "press Try again from step 2") || !strings.Contains(note, "cannot start or restart a build") {
			t.Fatalf("%s's note: %q", tool, note)
		}
	}

	// Tried again: the build is queued, and there is nothing to press.
	if _, err := f.st.ResumeFirstBuild(ctx, f.project.ID); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"get_project", "get_build_status"} {
		_, _, res := toolResult(t, f.post(t, call(tool, nil), nil))
		if res["first_build_resume"] != nil {
			t.Fatalf("%s once tried again: %v", tool, res["first_build_resume"])
		}
	}
}

// A first build that stopped at step 1 put nothing live: there is no button
// to tell of, and RAK's team restarts it.
func TestAFirstBuildThatStoppedAtStepOneHasNoButton(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	sp, err := f.st.ProposeSpec(ctx, f.project.ID, store.SpecWebApp, "Shops", "s", "m",
		[]store.Step{{Title: "Browse shops"}, {Title: "List your shop"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AcceptSpec(ctx, sp.ID); err != nil {
		t.Fatal(err)
	}
	first, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildInitial, SpecID: sp.ID, Step: 1})
	if err != nil {
		t.Fatal(err)
	}
	ended(t, f, first, store.BuildFailed, "The run could not be started.")
	for _, tool := range []string{"get_project", "get_build_status"} {
		_, _, res := toolResult(t, f.post(t, call(tool, nil), nil))
		if res["first_build_resume"] != nil {
			t.Fatalf("%s after step 1 failed: %v", tool, res["first_build_resume"])
		}
	}
}
