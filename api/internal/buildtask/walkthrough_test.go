package buildtask

import (
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// A walkthrough build's task: every screen of every app of the project, the
// app booted on test data in the run, a highlight on what to press, and one
// pull request of .rak/walkthrough alone, within a screenshot pass's limits.
func TestTheWalkthroughTask(t *testing.T) {
	apps := Apps{Main: "https://web-shop.example", Apps: []store.App{{Name: "partner", Title: "Partner app", For: "Shops"}}}
	a := Walkthrough(apps, store.BackendEngine)
	for _, want := range []string{
		"every screen of every app of this project", ".rak/walkthrough.md", "test data (never a real customer's)",
		"`sh .rak/engine.sh start --frontend`", "`sh .rak/engine.sh header owner`",
		"its home at /admin, and each tile's list (/admin/c/<collection>)", "There is no /admin/<page>",
		"Partner app (partner, ?app=partner)", "-highlight", store.WalkthroughFile, "Change nothing else",
		`titled "Walkthrough: every screen"`, "within 150 turns and 40 minutes", "past $6",
	} {
		if !strings.Contains(a.WhatToDo, want) {
			t.Errorf("the task does not say %q:\n%s", want, a.WhatToDo)
		}
	}
	if a.Task != KindWalkthrough || a.Title != WalkthroughTitle {
		t.Fatalf("the answer is %+v", a)
	}
	// An app with no engine shoots what needs no sign-in, and says what it
	// could not reach.
	if g := Walkthrough(Apps{}, store.BackendGo); strings.Contains(g.WhatToDo, "engine.sh") || !strings.Contains(g.WhatToDo, "vite preview") {
		t.Fatalf("a Go app's task: %s", g.WhatToDo)
	}
	// A walkthrough build's task has its id, and is no step's.
	b := store.Build{Kind: store.BuildWalkthrough, Attempt: 1}
	if got := OfBuild(b, nil, nil); got.Task != KindWalkthrough || got.ID != "t1" {
		t.Fatalf("its task: %+v", got)
	}
}
