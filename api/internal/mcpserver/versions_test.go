package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// The app's versions in get_project, a going back under way, and a change a
// going back undid (versions.go).
func TestGetProjectSaysTheVersionsAndWhatWasUndone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p, _ := f.st.Project(ctx, f.project.ID)
	p.Status, p.RepoFullName, p.AppID, p.LiveURL = store.ProjectLive, "rak-apps/bakery", "app-bakery", "https://web-bakery.example"
	if err := f.st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	c, _ := f.st.ProposeChange(ctx, f.project.ID, "Add a reviews page.")
	c, _ = f.st.AcceptChange(ctx, c.ID)
	b, err := f.st.CreateBuild(ctx, store.Build{ProjectID: f.project.ID, Kind: store.BuildChange, ChangeID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	b.Status, b.Stage, b.FinishedAt = store.BuildSucceeded, store.StageDone, &at
	if _, err := f.st.FinishBuildAndQueue(ctx, b, store.Build{}); err != nil {
		t.Fatal(err)
	}
	_ = f.st.MarkChangeDone(ctx, c.ID)
	t0 := time.Now().Add(-time.Hour)
	home, _ := f.st.AddVersion(ctx, store.Version{ProjectID: f.project.ID, Kind: store.VersionStep, Title: "Bakery",
		Commit: strings.Repeat("a", 40), LiveAt: t0})
	_, _ = f.st.AddVersion(ctx, store.Version{ProjectID: f.project.ID, Kind: store.VersionChange, Title: "Add a reviews page.",
		ChangeID: c.ID, ChangeStep: 1, Commit: strings.Repeat("b", 40), LiveAt: t0.Add(time.Minute)})

	r, _, err := f.st.QueueRestore(ctx, f.project.ID, home.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	_, _, res := toolResult(t, f.post(t, call("get_project", nil), nil))
	vs := res["versions"].([]any)
	if len(vs) != 2 || vs[0].(map[string]any)["live"] != true || vs[0].(map[string]any)["title"] != "Add a reviews page." {
		t.Fatalf("versions %v", vs)
	}
	back, _ := res["going_back"].(map[string]any)
	if back == nil || back["to"] != "Bakery" {
		t.Fatalf("going back %v", res["going_back"])
	}
	if bv, _ := res["build"].(map[string]any); bv != nil && bv["kind"] == "restore" {
		t.Fatalf("a going back read as the app's build: %v", bv)
	}
	text, isErr, _ := toolResult(t, f.post(t, call("propose_change", portal()), nil))
	if !isErr || !strings.Contains(text, "back to an earlier version") {
		t.Fatalf("propose_change while going back: %v %q", isErr, text)
	}

	_ = f.st.SetRestoreCommit(ctx, r.ID, strings.Repeat("c", 40))
	if _, _, err := f.st.CompleteRestore(ctx, r.ID, store.Version{Revision: 3}); err != nil {
		t.Fatal(err)
	}
	_, _, res = toolResult(t, f.post(t, call("get_project", nil), nil))
	vs = res["versions"].([]any)
	if len(vs) != 3 || vs[0].(map[string]any)["kind"] != "restore" || vs[0].(map[string]any)["live"] != true ||
		vs[1].(map[string]any)["undone"] != true || vs[2].(map[string]any)["undone"] == true {
		t.Fatalf("versions after %v", vs)
	}
	if res["going_back"] != nil {
		t.Fatalf("a going back done is still under way: %v", res["going_back"])
	}
	changes := res["changes"].([]any)
	step := changes[0].(map[string]any)["steps"].([]any)[0].(map[string]any)
	if step["state"] != stepUndone {
		t.Fatalf("the undone change's step %v", step)
	}
}
