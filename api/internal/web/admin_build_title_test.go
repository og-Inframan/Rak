package web

import (
	"testing"

	"github.com/og-inframan/rak/api/internal/store"
)

// The admin console names what each build builds; a change's steps run the
// steps of its change it has put live.
func TestAnAdminsBuildTitle(t *testing.T) {
	for _, c := range []struct {
		b    store.Build
		want string
	}{
		{store.Build{Kind: store.BuildSteps, Step: 3, FirstStep: 2, LiveThrough: 3}, "Steps 2–3"},
		{store.Build{Kind: store.BuildChange, ChangeID: "c"}, "A change"},
		{store.Build{Kind: store.BuildSteps, ChangeID: "c", ChangeStep: 2, Task: store.TaskChange}, "A change, steps from 2"},
		{store.Build{Kind: store.BuildSteps, ChangeID: "c", ChangeStep: 3, TasksLive: 2}, "A change, steps 2–3"},
	} {
		if got := buildTitle(c.b); got != c.want {
			t.Errorf("%+v is %q, not %q", c.b, got, c.want)
		}
	}
}
