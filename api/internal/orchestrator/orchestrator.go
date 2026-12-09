// Package orchestrator turns a project's accepted spec or change request into
// a running app: the build stages of store.BuildStage, resumable, on any
// replica (docs/plans/rak-platform.md, C4). A spec is built in its steps, one
// build each, the next queued as the one before goes live
// (docs/plans/design-flow.md).
//
// A build is claimed with a lease (Config.Lease), which every write of it
// renews; a stage that waits writes the build every quarter of a lease, so a
// replica that stops holding it lets another take it within a lease. Every
// stage records what it made before the build moves on, and a stage begun
// again finds what it made: a repository already there is RAK's own, an
// application already made is returned by name, a run is found by the line
// its input ends with, a merge by the pull request it merged.
//
// A project has two Inframan applications, from the two sections of its
// repository's inframan.yaml: the builder agents alone (Project.BuilderAppID),
// made and released at setup in about a minute, and the app
// (Project.AppID), whose releases put it live. The app's application is made
// only once the builder's first pull request has merged: making it releases
// the merged branch, so the app's first release is its first version, and
// nothing of the app runs before there is something to show. A project made
// before has its app's application made at setup, or one application
// holding both, and is built as it was.
//
// A new project's builder application holds two agents: builder-<slug>
// builds step 1, and steps-<slug> every later step, change and fix. Where
// StepsInOneRun is set and the platform lets a run publish several pull
// requests, the steps after the first are one build and one run of the
// steps agent (steps_run.go, docs/plans/builder-loop.md).
package orchestrator

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

type Config struct {
	// InfrastructureID is the Inframan infrastructure every project runs on.
	InfrastructureID string
	// Branch is the branch a project's repository releases from ("main").
	Branch string
	// Worker names this process in the builds it claims.
	Worker string
	// Poll is how often a waiting stage looks again (10 s).
	Poll time.Duration
	// PipelineID is the infrastructure's pipeline a project's applications
	// (the app's and the builder's) are linked to, and GitHubAppID the
	// instance's record of the GitHub App on RAK's organization
	// (get_github_app_status's id). Each empty is looked up by the platform.
	PipelineID  string
	GitHubAppID string
	// KitURL is RAK Kit's address (config.DefaultKitPublicURL where empty),
	// and KitKeySecret the secret its app keys are made from: a new
	// repository's inframan.yaml gives the app's api RAK_KIT_URL and its key,
	// kit.AppKey of the project's slug, as RAK_KIT_KEY (docs/plans/kit.md).
	KitURL       string
	KitKeySecret []byte
	// RAKOrigin is RAK's own origin (RAK_PUBLIC_URL's;
	// config.DefaultPublicURL where empty), the one page a new repository's
	// app lets frame it: RAK's live view shows the app as it is built.
	RAKOrigin string

	// Lease is how long a claim holds a build without a write (2 minutes).
	Lease time.Duration
	// Builds is how many builds this process advances at once (4).
	Builds int
	// BuilderWait, ReleaseWait and SmokeWait are how long the builder,
	// release and smoke stages wait (20, 30 and 5 minutes).
	BuilderWait time.Duration
	ReleaseWait time.Duration
	SmokeWait   time.Duration
	// ProgressEvery is the least time between two progress lines of a run
	// (5 s), where the store keeps no live feed.
	ProgressEvery time.Duration
	// FeedEvery is how often a run's transcript is read for the build's
	// live feed while the run is followed (2 s): the runtime reports it
	// every two seconds. A poll of the run's state is still every Poll.
	FeedEvery time.Duration
	// Fixes is how many fix builds a failed release may start, in a row (2);
	// a steps build's run makes as many fixes of one task in itself.
	Fixes int
	// StepsInOneRun builds a new project's steps after the first in one run
	// of its steps agent, each published as its own pull request
	// (RAK_STEPS_IN_ONE_RUN; docs/plans/builder-loop.md), where the platform
	// lets a run publish several and the project is not on the light
	// builders. Off, before the platform does, or on the light builders, each
	// later step is a run of its own on the steps agent.
	StepsInOneRun bool
	// AcceptanceFirst runs the checker before steps of Pro and Showcase builds.
	AcceptanceFirst bool
	// DesignWait is how long a background build waits at go for the
	// customer's Build with this design before it is cancelled (24 hours),
	// and HandBack how long it is let go of between two looks (5 s): a build
	// that waits holds no worker.
	DesignWait time.Duration
	HandBack   time.Duration
	// CreditWait is how long a build that waits for credits is let go of
	// between two looks at its owner's credits (5 minutes): it starts once
	// they come, holding no worker meanwhile.
	CreditWait time.Duration

	// Plans and credits (docs/plans/plans-and-credits.md). Rates turn a
	// run's cost into the credits it is charged (plans.DefaultRates where
	// zero). KnativeReady says the infrastructure runs Knative, so a plan's
	// scale-to-zero hosting can be given (Plan.ShapeOn). PlanSyncEvery is how
	// often the plan sync looks for repositories out of their owner's plan's
	// shape (5 minutes), and PlanSyncBatch how many it rewrites a look (5).
	Rates         plans.Rates
	KnativeReady  bool
	PlanSyncEvery time.Duration
	PlanSyncBatch int
	// EngineImage is the image an engine app's image is made FROM: RAK's
	// engine service's, pinned by its digest (engine.Images.Image;
	// docs/plans/engine-switch.md). An error that is engine.ErrNotReleased
	// says the service serves none yet. Nil, an app is given no engine.
	EngineImage func(ctx context.Context) (string, error)
	// FreeDBInstall is the Postgres install every app's server shares, on
	// every plan, each with a database of its own (RAK_FREE_DB_INSTALL): an
	// app given a server connects to it. Empty, an app is given no server,
	// and a step that needs one is built as the frontend alone (server.go).
	FreeDBInstall string
	// OwnAppDatabases gives an app a server with a database of its own,
	// declared in its inframan.yaml, in place of one on FreeDBInstall
	// (RAK_OWN_APP_DATABASES; server.go), and the plan sync moves no app to
	// FreeDBInstall (plansync.go): one moved would lose its data.
	OwnAppDatabases bool

	// Moves onto rak-engine (move.go; docs/plans/engine-switch.md, part M).
	// MoveEngine is the engine's image and tools a move is made with
	// (api/internal/engine, part T's): nil, and a move fails at once saying
	// RAK cannot move apps yet. RowCounts reads a moved app's rows; nil, and
	// the import's own count checks, which the engine ran as it started,
	// stand for it. MoveEvery is how often the next move is looked for (30 s).
	MoveEngine MoveEngine
	RowCounts  RowCounter
	MoveEvery  time.Duration

	// Now and Sleep are the clock (time.Now, and a timer that ctx ends).
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
	// HTTP is the client the smoke stage asks the app with (15 s time-out).
	HTTP *http.Client
	// SmokeURL is the address of path at the app's host
	// ("https://<host><path>").
	SmokeURL func(host, path string) string
	// Log is where the engine says what went wrong (slog.Default()).
	Log *slog.Logger
}

type Engine struct {
	cfg    Config
	store  store.Store
	infra  inframan.Platform
	github githubapp.GitHub
	// severalPRs is set once a run's answer has listed its pull requests:
	// the platform lets one run publish several.
	severalPRs atomic.Bool
}

func New(cfg Config, st store.Store, p inframan.Platform, gh githubapp.GitHub) *Engine {
	if cfg.Branch == "" {
		cfg.Branch = "main"
	}
	if cfg.Worker == "" {
		cfg.Worker = "rak"
	}
	if cfg.KitURL == "" {
		cfg.KitURL = config.DefaultKitPublicURL
	}
	if cfg.RAKOrigin = originOf(cfg.RAKOrigin); cfg.RAKOrigin == "" {
		cfg.RAKOrigin = config.DefaultPublicURL
	}
	if cfg.Poll <= 0 {
		cfg.Poll = 10 * time.Second
	}
	if cfg.Lease <= 0 {
		cfg.Lease = 2 * time.Minute
	}
	if cfg.Builds <= 0 {
		cfg.Builds = 4
	}
	if cfg.BuilderWait <= 0 {
		cfg.BuilderWait = 20 * time.Minute
	}
	if cfg.ReleaseWait <= 0 {
		cfg.ReleaseWait = 30 * time.Minute
	}
	if cfg.SmokeWait <= 0 {
		cfg.SmokeWait = 5 * time.Minute
	}
	if cfg.ProgressEvery <= 0 {
		cfg.ProgressEvery = 5 * time.Second
	}
	if cfg.FeedEvery <= 0 {
		cfg.FeedEvery = 2 * time.Second
	}
	if cfg.Fixes <= 0 {
		cfg.Fixes = 2
	}
	if cfg.DesignWait <= 0 {
		cfg.DesignWait = 24 * time.Hour
	}
	if cfg.HandBack <= 0 {
		cfg.HandBack = 5 * time.Second
	}
	if cfg.CreditWait <= 0 {
		cfg.CreditWait = 5 * time.Minute
	}
	if cfg.Rates == (plans.Rates{}) {
		cfg.Rates = plans.DefaultRates
	}
	if cfg.PlanSyncEvery <= 0 {
		cfg.PlanSyncEvery = 5 * time.Minute
	}
	if cfg.PlanSyncBatch <= 0 {
		cfg.PlanSyncBatch = 5
	}
	if cfg.MoveEvery <= 0 {
		cfg.MoveEvery = 30 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Sleep == nil {
		cfg.Sleep = sleep
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 15 * time.Second}
	}
	if cfg.SmokeURL == nil {
		cfg.SmokeURL = func(host, path string) string { return "https://" + host + path }
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Engine{cfg: cfg, store: st, infra: p, github: gh}
}

// originOf is an address's scheme and host, "" where it has none.
func originOf(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Run claims and advances builds until ctx ends, then waits for the builds it
// is advancing to stop at their next step; it returns nil once ctx has ended.
// A build it stops holding is resumed by whichever replica claims it next.
func (e *Engine) Run(ctx context.Context) error {
	// A slot is a build being advanced; one is taken before a claim.
	slots := make(chan struct{}, e.cfg.Builds)
	var running sync.WaitGroup
	defer running.Wait()
	for {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
		b, ok, err := e.store.ClaimBuild(ctx, e.cfg.Worker, e.cfg.Lease)
		if err != nil || !ok {
			<-slots
			if err != nil && ctx.Err() == nil {
				e.cfg.Log.Error("orchestrator: claim a build", "err", err)
			}
			if e.cfg.Sleep(ctx, e.cfg.Poll) != nil {
				return nil
			}
			continue
		}
		running.Add(1)
		go func(b store.Build) {
			defer func() { <-slots; running.Done() }()
			if err := e.Advance(ctx, b); err != nil && ctx.Err() == nil {
				e.cfg.Log.Error("orchestrator: a build stopped short; another claim resumes it", "build", b.ID, "stage", b.Stage, "err", err)
			}
		}(b)
	}
}

// RunOnce claims one build and advances it until it ends or a step fails;
// ok is false when there was none to claim.
func (e *Engine) RunOnce(ctx context.Context) (ok bool, err error) {
	b, ok, err := e.store.ClaimBuild(ctx, e.cfg.Worker, e.cfg.Lease)
	if err != nil || !ok {
		return false, err
	}
	return true, e.Advance(ctx, b)
}

// Advance advances a build this process has claimed, stage by stage, until
// it has succeeded or failed. An error is a step that could not be taken now
// (the store or a platform could not be reached): the build is left as it
// was last written, for the next claim of it to resume.
func (e *Engine) Advance(ctx context.Context, b store.Build) error {
	// Every write of the build is fenced by this process's lease: one that
	// stalled past it and was taken over writes nothing.
	ctx = store.WithLeaseHolder(ctx, e.cfg.Worker)
	w := &work{e: e, b: b, lastWrite: e.cfg.Now(), started: map[string]time.Time{}}
	return w.run(ctx)
}

// errDone ends a build's work: it has succeeded, failed or been cancelled,
// or it waits and has been handed back, and is written so.
var errDone = errors.New("orchestrator: the build has ended")
