package dataimport

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/store"
)

// Result is what came of an import: each file's counts, the rows that were
// not brought and why, and what its undo did.
type Result struct {
	Files     []FileResult `json:"files"`
	Errors    []RowError   `json:"errors"`
	ErrorsCut int          `json:"errors_cut,omitempty"`
	UsersMade int          `json:"users_made"`
	Undo      *UndoOutcome `json:"undo,omitempty"`
}

// FileResult is one file's counts. Sent is how many of its rows have been
// sent (or left out), which an import taken over goes on from.
type FileResult struct {
	File       string `json:"file"`
	Collection string `json:"collection"`
	Rows       int    `json:"rows"`
	Sent       int    `json:"sent"`
	Made       int    `json:"made"`
	Changed    int    `json:"changed"`
	Refused    int    `json:"refused"`
}

// MaxErrors is the most refused rows an import keeps, with their cells.
const MaxErrors = 5000

func (r *Result) file(name, coll string, rows int) *FileResult {
	for i := range r.Files {
		if r.Files[i].File == name {
			return &r.Files[i]
		}
	}
	r.Files = append(r.Files, FileResult{File: name, Collection: coll, Rows: rows})
	return &r.Files[len(r.Files)-1]
}

func (r *Result) refuse(e RowError) {
	if len(r.Errors) >= MaxErrors {
		r.ErrorsCut++
		return
	}
	r.Errors = append(r.Errors, e)
}

// ProjectReader reads a project.
type ProjectReader interface {
	Project(ctx context.Context, id string) (store.Project, error)
}

// RunnerConfig is the runner's settings.
type RunnerConfig struct {
	Imports  store.DataImports
	Projects ProjectReader
	// KitSecret is what import tickets are made from: RAK Kit's key
	// secret (RAK's session secret).
	KitSecret []byte
	// HTTP calls the apps (a 2-minute time-out where nil).
	HTTP *http.Client
	// AppURL turns a project's live address into the one it is called at
	// (tests); nil calls it at its live address.
	AppURL func(live string) string
	// BatchRows is the most rows a batch holds (200 where 0).
	BatchRows int
	// Lease is how long a claim is held without a word (3 minutes).
	Lease time.Duration
	// Poll is how often the runner looks for work it was not told of
	// (15 s).
	Poll time.Duration
	// Retries are the waits before each try again of a batch the app did
	// not answer (5 s, 20 s, 60 s where nil).
	Retries []time.Duration
	Now     func() time.Time
	Log     *slog.Logger
}

// Runner sends confirmed imports to their apps, and undoes them, one at a
// time a process, each held by a lease another process takes over when it
// lapses.
type Runner struct {
	cfg  RunnerConfig
	kick chan struct{}
}

// NewRunner is a runner.
func NewRunner(cfg RunnerConfig) *Runner {
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 2 * time.Minute}
	}
	if cfg.BatchRows <= 0 {
		cfg.BatchRows = 200
	}
	if cfg.Lease <= 0 {
		cfg.Lease = 3 * time.Minute
	}
	if cfg.Poll <= 0 {
		cfg.Poll = 15 * time.Second
	}
	if cfg.Retries == nil {
		cfg.Retries = []time.Duration{5 * time.Second, 20 * time.Second, time.Minute}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Runner{cfg: cfg, kick: make(chan struct{}, 1)}
}

// App is the project's app, or why records cannot be brought into it.
func (r *Runner) App(p store.Project) (*App, error) {
	return appOf(p, r.cfg.KitSecret, r.cfg.HTTP, r.cfg.AppURL, r.cfg.Now)
}

// Kick tells the runner there is work.
func (r *Runner) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Run works until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	for {
		for r.Once(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-r.kick:
		case <-time.After(r.cfg.Poll):
		}
	}
}

// Once claims one import and works it to its end; false where there was
// none to claim.
func (r *Runner) Once(ctx context.Context) bool {
	now := r.cfg.Now()
	d, ok, err := r.cfg.Imports.ClaimDataImport(ctx, now, now.Add(r.cfg.Lease))
	if err != nil {
		if ctx.Err() == nil {
			r.cfg.Log.Error("an import could not be claimed", "error", err.Error())
		}
		return false
	}
	if !ok {
		return false
	}
	log := r.cfg.Log.With("import", d.ID, "project", d.ProjectID)
	switch d.Status {
	case store.ImportUndoing:
		r.undo(ctx, d, log)
	default:
		r.run(ctx, d, log)
	}
	return ctx.Err() == nil
}

// run sends an import's rows, from where it got to, and ends it.
func (r *Runner) run(ctx context.Context, d store.DataImport, log *slog.Logger) {
	var res Result
	if len(d.Result) > 0 {
		_ = json.Unmarshal(d.Result, &res)
	}
	fail := func(why string) {
		if _, err := r.cfg.Imports.FinishDataImport(context.WithoutCancel(ctx), d.ID, store.ImportFailed, mustJSON(res), why); err != nil {
			log.Error("a failed import could not be ended", "error", err.Error())
		}
		log.Warn("an import failed", "why", why)
	}
	var plan Plan
	if err := json.Unmarshal(d.Plan, &plan); err != nil {
		fail("The import's plan could not be read.")
		return
	}
	p, err := r.cfg.Projects.Project(ctx, d.ProjectID)
	if err != nil {
		fail("The project could not be read.")
		return
	}
	app, err := r.App(p)
	if err != nil {
		fail(err.Error())
		return
	}
	kept, err := r.cfg.Imports.DataImportFiles(ctx, d.ID)
	if err != nil {
		log.Error("an import's files could not be read", "error", err.Error())
		return // the lease lapses, and it is tried again
	}
	tables := map[string]Table{}
	for _, f := range kept {
		t, err := DecodeTable(f.Data)
		if err != nil {
			fail("The uploaded files could not be read again: upload them again.")
			return
		}
		tables[t.Name] = t
	}
	people := peopleOf(plan.Schema, plan, tables)
	for _, fp := range sendOrder(plan.Schema, plan) {
		t, ok := tables[fp.File]
		if !ok {
			continue
		}
		fr := res.file(fp.File, fp.Collection, len(t.Rows))
		rows := newRows(plan.Schema, fp, t, people)
		refs := rows.refs()
		for fr.Sent < len(t.Rows) {
			if ctx.Err() != nil {
				return
			}
			b := engineBatch{Import: d.ID, Collection: fp.Collection, Key: fp.Key, Refs: refs}
			start := fr.Sent
			end := start
			size := 0
			for end < len(t.Rows) && len(b.Rows) < r.cfg.BatchRows && size < 600<<10 {
				er, rerr := rows.row(end)
				end++
				if rerr != nil {
					res.refuse(*rerr)
					fr.Refused++
					continue
				}
				b.Rows = append(b.Rows, er)
				size += rowSize(er)
			}
			if len(b.Rows) > 0 {
				out, err := r.send(ctx, app, b)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					var ae *AppError
					if errors.As(err, &ae) {
						fail(fmt.Sprintf("%s (%s, rows %d to %d)", ae.Sentence(), fp.File, start+2, end+1))
					} else {
						fail("The import stopped: " + err.Error())
					}
					return
				}
				fr.Made += out.Made
				fr.Changed += out.Changed
				res.UsersMade += out.UsersMade
				for _, e := range out.Errors {
					fr.Refused++
					re := RowError{File: fp.File, Row: e.N, Column: columnOfField(fp, e.Field), Error: e.Error}
					if i := e.N - 2; i >= 0 && i < len(t.Rows) {
						re.Cells = rows.cells(i)
					}
					res.refuse(re)
				}
			}
			fr.Sent = end
			if err := r.cfg.Imports.ProgressDataImport(ctx, d.ID, mustJSON(res), r.cfg.Now().Add(r.cfg.Lease)); err != nil {
				if errors.Is(err, store.ErrConflict) {
					log.Warn("an import was taken from this process", "error", err.Error())
				} else {
					log.Error("an import's progress could not be kept", "error", err.Error())
				}
				return
			}
		}
	}
	if _, err := r.cfg.Imports.FinishDataImport(context.WithoutCancel(ctx), d.ID, store.ImportDone, mustJSON(res), ""); err != nil {
		log.Error("a finished import could not be ended", "error", err.Error())
		return
	}
	log.Info("an import is done", "files", len(res.Files), "refused", len(res.Errors)+res.ErrorsCut)
}

// send sends a batch, again after each wait of Retries where the app did
// not answer.
func (r *Runner) send(ctx context.Context, app *App, b engineBatch) (engineResult, error) {
	for try := 0; ; try++ {
		out, err := app.rows(ctx, b)
		var ae *AppError
		if err == nil || !errors.As(err, &ae) || !ae.Transient() || try >= len(r.cfg.Retries) {
			return out, err
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(r.cfg.Retries[try]):
		}
	}
}

// undo asks the app to take an import back, and says what came of it.
func (r *Runner) undo(ctx context.Context, d store.DataImport, log *slog.Logger) {
	end := func(undone bool, why string) {
		if _, err := r.cfg.Imports.FinishUndo(context.WithoutCancel(ctx), d.ID, undone, why); err != nil {
			log.Error("an undo could not be ended", "error", err.Error())
		}
	}
	p, err := r.cfg.Projects.Project(ctx, d.ProjectID)
	if err != nil {
		end(false, "The project could not be read.")
		return
	}
	app, err := r.App(p)
	if err != nil {
		end(false, err.Error())
		return
	}
	var out UndoOutcome
	for try := 0; ; try++ {
		out, err = app.Undo(ctx, d.ID)
		var ae *AppError
		if err == nil || !errors.As(err, &ae) || !ae.Transient() || try >= len(r.cfg.Retries) {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(r.cfg.Retries[try]):
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		var ae *AppError
		if errors.As(err, &ae) {
			end(false, ae.Sentence())
		} else {
			end(false, "The undo stopped: "+err.Error())
		}
		return
	}
	var res Result
	if len(d.Result) > 0 {
		_ = json.Unmarshal(d.Result, &res)
	}
	res.Undo = &out
	if err := r.cfg.Imports.ProgressDataImport(ctx, d.ID, mustJSON(res), r.cfg.Now().Add(r.cfg.Lease)); err != nil {
		log.Error("an undo's outcome could not be kept", "error", err.Error())
	}
	end(true, "")
	log.Info("an import was undone", "deleted", out.Deleted, "restored", out.Restored)
}

// columnOfField is the column of fp that goes to field ("" for none).
func columnOfField(fp FilePlan, field string) string {
	if field == "" {
		return ""
	}
	for _, cp := range fp.Columns {
		if cp.To == field {
			return cp.Column
		}
	}
	if field == "user" {
		for _, cp := range fp.Columns {
			if cp.To == PersonEmail || cp.To == PersonPhone {
				return cp.Column
			}
		}
	}
	return field
}

func rowSize(er engineRow) int {
	b, _ := json.Marshal(er)
	return len(b)
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

// ErrorsCSV is the rows an import refused as a CSV the customer can mend
// and upload again: the file, the row, why, then the row's own cells.
func ErrorsCSV(res Result) []byte {
	var cols []string
	seen := map[string]bool{}
	for _, e := range res.Errors {
		for c := range e.Cells {
			if !seen[c] {
				seen[c] = true
				cols = append(cols, c)
			}
		}
	}
	sortStrings(cols)
	var b strings.Builder
	w := csvWriter(&b)
	_ = w.Write(append([]string{"file", "row", "column", "why"}, cols...))
	for _, e := range res.Errors {
		rec := []string{e.File, fmt.Sprint(e.Row), e.Column, e.Error}
		for _, c := range cols {
			rec = append(rec, e.Cells[c])
		}
		_ = w.Write(rec)
	}
	w.Flush()
	return []byte(b.String())
}

func sortStrings(xs []string) { sort.Strings(xs) }

func csvWriter(w io.Writer) *csv.Writer { return csv.NewWriter(w) }
