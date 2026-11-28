package store

import (
	"context"
	"time"
)

// Moving RAK's live apps onto rak-engine (docs/plans/engine-switch.md, part
// M). An app built before the engine has a Go backend the builder wrote;
// moving it is a build of its own (BuildMoveToEngine), asked for by an admin
// and run one app at a time: the builder writes backend/app.yaml saying
// everything the Go code does, backend/import.sql copying its rows into the
// engine's tables, the frontend's calls through the engine's client, and the
// engine's Dockerfile, in one pull request that RAK merges and releases like
// any change. Once the app is live on the engine and RAK's checks pass, the
// project's backend is the engine's.
//
// EngineMigrations is apart from Store, as Admin is: the Postgres store and
// storefake have it, and the orchestrator and the admin console ask for it.

// A project's backend: what runs its app's server (projects.backend, part
// T's migration 0021).
const (
	// BackendNone is an app with no server yet: the frontend alone.
	BackendNone = ""
	// BackendGo is a Go backend the builder wrote, every app with a server
	// before the engine.
	BackendGo = "go"
	// BackendEngine is rak-engine running the app's backend/app.yaml.
	BackendEngine = "engine"
)

// MigrationState is where a move is.
type MigrationState string

const (
	// MigrationQueued waits its turn: one move runs at a time.
	MigrationQueued MigrationState = "queued"
	// MigrationRunning has its move build under way.
	MigrationRunning MigrationState = "running"
	// MigrationLive is an app moved: live on the engine, RAK's checks
	// passed, its backend the engine's.
	MigrationLive MigrationState = "live"
	// MigrationFailed did not go live, or went live and failed RAK's
	// checks: the old revision serves (where RAK could, main is put back
	// as it was), and the old tables were never dropped.
	MigrationFailed MigrationState = "failed"
	// MigrationStopped is a move the builder stopped: the engine cannot say
	// something the Go code does, and its report names what. Nothing of
	// the app changed.
	MigrationStopped MigrationState = "stopped"
)

// MigrationStates are the states, in the order a move goes through them.
var MigrationStates = []MigrationState{MigrationQueued, MigrationRunning, MigrationLive, MigrationFailed, MigrationStopped}

// Valid says the state is one of MigrationStates.
func (s MigrationState) Valid() bool {
	for _, known := range MigrationStates {
		if s == known {
			return true
		}
	}
	return false
}

// Ended says the move will not change again: live, failed or stopped.
func (s MigrationState) Ended() bool {
	return s == MigrationLive || s == MigrationFailed || s == MigrationStopped
}

// EngineMigration is one app's move onto the engine.
type EngineMigration struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	// BuildID is its move build, once started.
	BuildID string         `json:"build_id,omitempty"`
	State   MigrationState `json:"state"`
	// Reason is why the admin asked for it, and AskedBy and AskedByEmail
	// who did; the audit log keeps the same.
	Reason       string `json:"reason"`
	AskedBy      string `json:"asked_by,omitempty"`
	AskedByEmail string `json:"asked_by_email"`
	// OldTables are the Go backend's tables, as RAK read them from its
	// migrations as the move began: what its import must copy.
	OldTables []string `json:"old_tables"`
	// Report is what came of it: the builder's report and RAK's checks.
	Report string `json:"report"`
	// Error is why it failed or stopped, in a sentence; "" for one live or
	// under way.
	Error string `json:"error,omitempty"`
	// Waiting is why a queued move has not started though its turn has
	// come: its project's build under way.
	Waiting string `json:"waiting,omitempty"`
	// CostMicros is what its build's runs cost, in dollar micros: RAK's own
	// spend, never charged to the owner.
	CostMicros int64      `json:"cost_micros"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// MigrationAsk is an admin's ask to move a project.
type MigrationAsk struct {
	ProjectID    string
	Reason       string
	AskedBy      string
	AskedByEmail string
}

// EngineMigrationQuery is the moves an admin lists, newest first: State one
// of MigrationStates ("" any), ProjectID a project's ("" any).
type EngineMigrationQuery struct {
	State     MigrationState
	ProjectID string
	Page
}

// MaxMigrationReport is the longest a move's report is kept.
const MaxMigrationReport = 20000

// EngineMigrations is the part of a store that keeps the moves onto the
// engine, and the projects' backends they read and write.
type EngineMigrations interface {
	// QueueEngineMigrations queues a move of each project asked for, in
	// the order asked, in one transaction. A project with a move queued or
	// running already keeps it, and it is returned in its place.
	// ErrNotFound for a project that is not there; ErrConflict for one
	// whose backend is not BackendGo.
	QueueEngineMigrations(ctx context.Context, asks []MigrationAsk) ([]EngineMigration, error)
	EngineMigration(ctx context.Context, id string) (EngineMigration, error)
	// EngineMigrationOfBuild is the move a build is the move build of;
	// ErrNotFound for none.
	EngineMigrationOfBuild(ctx context.Context, buildID string) (EngineMigration, error)
	// LatestEngineMigrations is each project's newest move, by project; a
	// project with none is not in it.
	LatestEngineMigrations(ctx context.Context, projectIDs []string) (map[string]EngineMigration, error)
	// EngineMigrations is a page of moves, newest first, and how many
	// match.
	EngineMigrations(ctx context.Context, q EngineMigrationQuery) (rows []EngineMigration, total int, err error)
	// EngineMigrationCounts is how many moves are in each state.
	EngineMigrationCounts(ctx context.Context) (map[MigrationState]int, error)
	// StartNextEngineMigration starts the next move where none runs, in
	// one transaction: the oldest queued, its move build made (queued, as
	// CreateBuild makes one) and the move running with it. A queued move
	// whose project's backend is no longer BackendGo is ended as failed and
	// the next is looked at; one whose project has a build under way stays
	// queued, saying so (Waiting), and nothing starts. started is false
	// where none did.
	StartNextEngineMigration(ctx context.Context) (m EngineMigration, started bool, err error)
	// SetEngineMigrationTables keeps the old tables of a running move.
	SetEngineMigrationTables(ctx context.Context, id string, tables []string) error
	// FinishEngineMigration ends a move, queued or running, as state (live,
	// failed or stopped), with its report, why (for one failed or
	// stopped) and its build's cost. Live sets the project's backend to
	// BackendEngine in the same transaction. A move ended already is left
	// as it is.
	FinishEngineMigration(ctx context.Context, id string, state MigrationState, report, why string, costMicros int64) error

	// ProjectBackend is the project's backend (projects.backend); "" for
	// none. ErrNotFound for no such project.
	ProjectBackend(ctx context.Context, projectID string) (string, error)
	// SetProjectBackend writes it: BackendNone, BackendGo or BackendEngine.
	SetProjectBackend(ctx context.Context, projectID, backend string) error
	// ProjectBackends is each project's backend, by project.
	ProjectBackends(ctx context.Context, projectIDs []string) (map[string]string, error)
	// GoProjectIDs is every project on a Go backend with a repository,
	// oldest first: what a move of every Go app asks for.
	GoProjectIDs(ctx context.Context) ([]string, error)
}

// KnownBackend says backend is one a project can have.
func KnownBackend(backend string) bool {
	return backend == BackendNone || backend == BackendGo || backend == BackendEngine
}
