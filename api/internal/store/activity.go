package store

import (
	"context"
	"time"
)

// Activity is a line of a build's live feed: what the builder does now, in
// the customer's words ("Designing the Menu page", "Running the tests"),
// read from its run's transcript by the orchestrator (docs/plans/
// live-build.md, R2). The build's stages stay its BuildEvents.
type Activity struct {
	ID      int64  `json:"id"`
	BuildID string `json:"build_id"`
	// RunID and Seq are the run and the transcript's event the line was read
	// from: a build resumed by another process writes no line twice.
	RunID string `json:"-"`
	Seq   int    `json:"-"`
	// At is when the builder did it.
	At time.Time `json:"at"`
	// Step is the spec's step the build was at, from 1; 0 for a change.
	Step  int    `json:"step,omitempty"`
	Words string `json:"words"`
	// Done marks a test or build that came out right: it is shown with a
	// tick.
	Done bool `json:"done,omitempty"`
}

// MaxActivity is the most Activity returns at once, and KeptActivity how
// many lines of a build's feed are kept: its newest.
const (
	MaxActivity  = 200
	KeptActivity = 500
)

// ActivityStore keeps builds' live feeds. Postgres is one; a Store that is
// not one keeps none, and the orchestrator writes its newest line among the
// build's events instead.
type ActivityStore interface {
	// AddActivity keeps lines of the build's feed, in their order. A line
	// with no At is now.
	AddActivity(ctx context.Context, buildID string, lines []Activity) error
	// Activity is the build's feed after afterID, oldest first, at most
	// MaxActivity of it; with afterID 0, its newest tail lines (MaxActivity
	// where tail is 0).
	Activity(ctx context.Context, buildID string, afterID int64, tail int) ([]Activity, error)
	// LastActivity is the newest line kept of the build's feed read from
	// run runID; ok is false where there is none.
	LastActivity(ctx context.Context, buildID, runID string) (a Activity, ok bool, err error)
}

// PaceStore says how long RAK's first steps take: what a build of a
// project's first step tells its customer of the time left, before the
// project has a step of its own to go by. Postgres is one.
type PaceStore interface {
	// FirstStepTimes is how long RAK's newest first steps took, newest
	// first, at most limit of them: from the step's beginning (the design
	// chosen, its plan written to the repository) to the build's end, for
	// the first builds that put their app live.
	FirstStepTimes(ctx context.Context, limit int) ([]time.Duration, error)
}
