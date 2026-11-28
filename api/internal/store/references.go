package store

import (
	"context"
	"time"
)

// References (docs/plans/adapt-existing-app.md): an existing app's GitHub
// repository the customer attaches to their project, for RAK to adapt its
// features. The api reads the repository when it is attached and keeps a
// digest of it, which the planner reads through its tools: the planner never
// reads the repository itself, and the builder never reads it at all. A
// project has one reference at a time, its newest.

// KindReference is the customer's message attaching a repository (role
// user). Its Text is what the planner is sent, which RAK writes; its Data a
// ReferenceCard.
const KindReference MessageKind = "reference"

// ReferenceCard is what a reference message shows: the repository, where it
// was read, and the customer's note on it.
type ReferenceCard struct {
	ReferenceID int64  `json:"reference_id"`
	Repo        string `json:"repo"` // owner/name, as GitHub writes it
	URL         string `json:"url"`
	Branch      string `json:"branch"`
	Commit      string `json:"commit"`
	// License is GitHub's SPDX identifier of the repository's licence, ""
	// for none GitHub knows.
	License string `json:"license,omitempty"`
	// Private says RAK read it with the customer's token.
	Private bool `json:"private,omitempty"`
	// Note is what the customer said they like about it, "" for nothing.
	Note string `json:"note,omitempty"`
}

// ReferenceStage is where a project was when a reference was attached.
type ReferenceStage string

const (
	// ReferenceAtStart is a project with nothing built yet: the planner
	// suggests the app to build from it, and proposes the plan.
	ReferenceAtStart ReferenceStage = "start"
	// ReferenceMidProject is a project being built or live: the planner
	// compares its journeys with the app's, and proposes what is missing as
	// a change.
	ReferenceMidProject ReferenceStage = "middle"
)

// Reference is a repository attached to a project, as RAK read it.
type Reference struct {
	ID          int64  `json:"id"`
	ProjectID   string `json:"project_id"`
	Repo        string `json:"repo"`
	URL         string `json:"url"`
	Branch      string `json:"branch"`
	Commit      string `json:"commit"`
	License     string `json:"license,omitempty"`
	Description string `json:"description,omitempty"`
	// Private says GitHub does not show it to everyone: RAK read it with
	// the customer's token, which it did not keep.
	Private bool `json:"private,omitempty"`
	// Files is how many files its tree has.
	Files int `json:"files"`
	// Digest is what the planner reads of it (reference.Digest), and
	// DigestCut says something was left out to keep it short.
	Digest    string         `json:"-"`
	DigestCut bool           `json:"digest_cut"`
	Stage     ReferenceStage `json:"stage"`
	// AppRoutes and AppNotes are the project's own app as its repository
	// read when the reference was attached: the routes its frontend
	// declares, and its builder's design notes (the code map). Both empty,
	// and AppReadAt nil, where it had no repository, or it could not be
	// read.
	AppRoutes []string   `json:"app_routes"`
	AppNotes  string     `json:"-"`
	AppReadAt *time.Time `json:"app_read_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// References are the repositories customers attach.
type References interface {
	// AttachReference keeps a reference and the customer's message attaching
	// it (KindReference, its card given the reference's ID) in one
	// transaction, the reference the project's current one. It returns both
	// as kept.
	AttachReference(ctx context.Context, r Reference, m Message) (Reference, Message, error)
	// CurrentReference is the project's newest reference; ErrNotFound for
	// none.
	CurrentReference(ctx context.Context, projectID string) (Reference, error)
}
