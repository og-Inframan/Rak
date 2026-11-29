package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/buildtask"
	"github.com/og-inframan/rak/api/internal/store"
)

// The builder of a project of several apps is told them with each task, as
// its run's input was, their addresses as the project has them now; a wait
// is told nothing of them.
func TestNextTaskOfAProjectWithAppsSaysThem(t *testing.T) {
	f := newBuilderFixture(t)
	ctx := context.Background()
	apps := []store.App{{Name: "partner", Title: "Partner app", For: "Shops take orders."}}
	c, err := f.st.ProposeChangePlan(ctx, f.project.ID, store.ChangePlan{Title: "Partners", Description: "Shops sell the cakes.",
		Steps: []store.ChangeStep{{Title: "A partner app", Description: "Shops take orders in it."}}, Apps: apps})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AcceptChange(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.SetProjectAppURLs(ctx, f.project.ID, map[string]string{"partner": "https://partner-x.example"}); err != nil {
		t.Fatal(err)
	}
	p, _ := f.st.Project(ctx, f.project.ID)
	section := buildtask.AppsOf(p).Section()
	if !strings.Contains(section, "- partner (Partner app): Shops take orders. At https://partner-x.example.") {
		t.Fatalf("the section is %q", section)
	}
	b := f.steps(t, "run-1")
	_, isErr, res := f.next(t, "run-1", map[string]any{})
	if isErr || res["task"] != "step" || !strings.HasSuffix(res["what_to_do"].(string), "\n\n"+section) {
		t.Fatalf("the first task: %v %v", isErr, res)
	}
	got, _ := f.st.Build(ctx, b.ID)
	got.Task, got.TaskSeq = "", 2
	f.set(t, got)
	if _, isErr, res = f.next(t, "run-1", nil); isErr || res["task"] != "done" || strings.Contains(res["what_to_do"].(string), "more than one app") {
		t.Fatalf("nothing left: %v %v", isErr, res)
	}
}
