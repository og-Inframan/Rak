package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/og-inframan/rak/api/internal/store"
)

// firstBuildResumeView is a first build that stopped part-way, as the planner
// reads it: the step the owner's Try again from step N button builds again,
// of how many the spec has, the button's words, and what to tell the owner.
type firstBuildResumeView struct {
	Step   int    `json:"step"`
	Steps  int    `json:"steps"`
	Button string `json:"button"`
	Note   string `json:"note"`
}

// firstBuildResumer is the store's try again of a stopped first build, which
// the Postgres store has: without it there is no button to tell of.
type firstBuildResumer interface {
	ResumeFirstBuild(ctx context.Context, projectID string) (store.Build, error)
}

// firstBuildResumeOf is the project's first build to try again
// (store.FirstBuildResume), nil where there is none: the owner's project page
// shows its button then, and only then.
func (s *server) firstBuildResumeOf(ctx context.Context, projectID string) (*firstBuildResumeView, error) {
	if _, ok := s.store.(firstBuildResumer); !ok {
		return nil, nil
	}
	builds, err := s.store.BuildsOf(ctx, projectID)
	if err != nil {
		return nil, err
	}
	last, ok := store.LastSpecBuild(builds)
	if !ok {
		return nil, nil
	}
	spec, err := s.store.Spec(ctx, last.SpecID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, ok := store.FirstBuildResume(builds, spec)
	if !ok {
		return nil, nil
	}
	button := fmt.Sprintf("Try again from step %d", b.Step)
	return &firstBuildResumeView{Step: b.Step, Steps: spec.StepCount(), Button: button,
		Note: fmt.Sprintf("The build stopped before step %d of %d went live; the steps before it are live and stay so. "+
			"The customer can build it again themselves: tell them to press %s on their project page. You cannot "+
			"start or restart a build yourself.", b.Step, spec.StepCount(), button)}, nil
}
