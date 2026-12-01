package store

import (
	"context"
	"encoding/json"
	"time"
)

// Data import: a customer brings their existing app's records (customers,
// orders, bookings, products) into the app RAK built for them, from files
// they upload (internal/dataimport). The files are read into tables kept
// here until the import is over; how each maps to the app's collections is
// the import's plan; the app's engine writes the rows, keeping under the
// import's id which it wrote, so the import can be undone. One import of a
// project is under way at a time, worked on by the api process that holds
// its lease.
//
// DataImports are not part of Store, as Admin is not: Postgres has them.

// ImportStatus is where an import is.
type ImportStatus string

const (
	ImportDraft   ImportStatus = "draft"   // its files are read; the customer is matching their columns
	ImportQueued  ImportStatus = "queued"  // confirmed, waiting for a process to take it
	ImportRunning ImportStatus = "running" // its rows are being sent to the app
	ImportDone    ImportStatus = "done"    // every row was sent (some may have been refused)
	ImportFailed  ImportStatus = "failed"  // it stopped part of the way: the app could not be reached, or refused it
	ImportUndoing ImportStatus = "undoing" // the app is taking it back
	ImportUndone  ImportStatus = "undone"  // the app took it back
)

// Active says the import is under way: queued, running or being undone.
func (s ImportStatus) Active() bool {
	return s == ImportQueued || s == ImportRunning || s == ImportUndoing
}

// DataImport is one import of a project's.
type DataImport struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	// UserID is who uploaded the files; ByAdmin says one of RAK's admins did,
	// for the customer, and AdminEmail which.
	UserID     string       `json:"-"`
	ByAdmin    bool         `json:"by_admin"`
	AdminEmail string       `json:"admin_email,omitempty"`
	Status     ImportStatus `json:"status"`
	// Files, Plan and Result are dataimport's: each file read, how its
	// columns map to the app, and what came of it.
	Files  json.RawMessage `json:"files"`
	Plan   json.RawMessage `json:"plan"`
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error,omitempty"`
	// UndoFrom is the status an undo was asked from, which it goes back to
	// where the app refuses it; UndoError is why it refused the last.
	UndoFrom   ImportStatus `json:"-"`
	UndoError  string       `json:"undo_error,omitempty"`
	LeaseUntil *time.Time   `json:"-"`
	CreatedAt  time.Time    `json:"created_at"`
	UpdatedAt  time.Time    `json:"updated_at"`
	StartedAt  *time.Time   `json:"started_at,omitempty"`
	FinishedAt *time.Time   `json:"finished_at,omitempty"`
	UndoneAt   *time.Time   `json:"undone_at,omitempty"`
}

// DataImportFile is one table read from the uploaded files: its data is
// dataimport's (gzipped JSON).
type DataImportFile struct {
	Name string
	Data []byte
}

// DataImports keeps a project's imports.
type DataImports interface {
	// CreateDataImport keeps a new draft and its files, the project's other
	// drafts (and their files) deleted. ErrConflict where an import of the
	// project is under way.
	CreateDataImport(ctx context.Context, d DataImport, files []DataImportFile) (DataImport, error)
	// DataImport is the import of that id; ErrNotFound for none.
	DataImport(ctx context.Context, id string) (DataImport, error)
	// LatestDataImport is the project's newest import; ErrNotFound for none.
	LatestDataImport(ctx context.Context, projectID string) (DataImport, error)
	// DataImportFiles are the import's files, in the order kept; none once
	// the import is over.
	DataImportFiles(ctx context.Context, id string) ([]DataImportFile, error)
	// SaveDataImportPlan keeps a draft's plan; ErrConflict where it is no
	// draft.
	SaveDataImportPlan(ctx context.Context, id string, plan json.RawMessage) (DataImport, error)
	// StartDataImport queues a draft with its plan; ErrConflict where it is
	// no draft, or another import of the project is under way.
	StartDataImport(ctx context.Context, id string, plan json.RawMessage) (DataImport, error)
	// ClaimDataImport takes an import to work on until lease: one queued, or
	// one running or being undone whose lease has lapsed (the process that
	// held it stopped). A queued one becomes running. ok false for none.
	ClaimDataImport(ctx context.Context, now, lease time.Time) (d DataImport, ok bool, err error)
	// ProgressDataImport keeps what came of it so far and holds it until
	// lease; ErrConflict where it is no longer running or being undone.
	ProgressDataImport(ctx context.Context, id string, result json.RawMessage, lease time.Time) error
	// FinishDataImport ends a running import (done or failed, errText why
	// it failed) and deletes its files.
	FinishDataImport(ctx context.Context, id string, status ImportStatus, result json.RawMessage, errText string) (DataImport, error)
	// UndoDataImport asks for an import that is over to be undone: done, or
	// failed (an import that stopped part of the way has rows to take back
	// too); ErrConflict where it is neither.
	UndoDataImport(ctx context.Context, id string) (DataImport, error)
	// FinishUndo ends an undo: undone, or back where it was (done or
	// failed) with why it could not be undone (errText, its UndoError).
	FinishUndo(ctx context.Context, id string, undone bool, errText string) (DataImport, error)
}
