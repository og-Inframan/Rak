package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/dataimport"
	"github.com/og-inframan/rak/api/internal/store"
)

// Bring your data (internal/dataimport): a customer brings their existing
// app's records into the app RAK built for them, once it is live on
// rak-engine. They upload files (CSV, a .zip of them, JSON, a plain SQL
// dump), RAK proposes where each file's columns go (from their names, types
// and values: no model is asked, so an import costs no credits), they
// adjust it and see the first rows as they would land, and confirm; the
// rows are sent to the app in the background, and the whole import can be
// undone. RAK's admins do the same from the admin console for a customer who
// sent their files, each step kept in the audit log.
//
//	GET  /api/projects/{id}/imports                        {can_import, why, import}
//	POST /api/projects/{id}/imports                        the files (multipart "file", repeated): a draft
//	GET  /api/projects/{id}/imports/{importId}             the import
//	PUT  /api/projects/{id}/imports/{importId}/plan        {files}: where each column goes
//	POST /api/projects/{id}/imports/{importId}/start       {files}: confirmed
//	POST /api/projects/{id}/imports/{importId}/undo        the import taken back
//	GET  /api/projects/{id}/imports/{importId}/errors.csv  the rows not brought
//
// and the same under /api/admin/projects/{projectId}/imports.

// DataImporter is what the web API asks of the import runner.
type DataImporter interface {
	// App is the project's app, or why records cannot be brought into it.
	App(p store.Project) (*dataimport.App, error)
	// Kick tells the runner an import was confirmed or asked to be undone.
	Kick()
}

func (s *Server) dataImportRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.Handle("GET /api/projects/{id}/imports", user(s.ownProject(s.handleImports)))
	m.Handle("POST /api/projects/{id}/imports", user(s.ownProject(s.handleImportUpload)))
	m.Handle("GET /api/projects/{id}/imports/{importId}", user(s.ownProject(s.handleImport)))
	m.Handle("PUT /api/projects/{id}/imports/{importId}/plan", user(s.ownProject(s.handleImportPlan)))
	m.Handle("POST /api/projects/{id}/imports/{importId}/start", user(s.ownProject(s.handleImportStart)))
	m.Handle("POST /api/projects/{id}/imports/{importId}/undo", user(s.ownProject(s.handleImportUndo)))
	m.Handle("GET /api/projects/{id}/imports/{importId}/errors.csv", user(s.ownProject(s.handleImportErrors)))

	m.Handle("GET /api/admin/projects/{projectId}/imports", s.admin(s.adminProject(s.handleImports)))
	m.Handle("POST /api/admin/projects/{projectId}/imports", s.admin(s.adminProject(s.handleImportUpload)))
	m.Handle("GET /api/admin/projects/{projectId}/imports/{importId}", s.admin(s.adminProject(s.handleImport)))
	m.Handle("PUT /api/admin/projects/{projectId}/imports/{importId}/plan", s.admin(s.adminProject(s.handleImportPlan)))
	m.Handle("POST /api/admin/projects/{projectId}/imports/{importId}/start", s.admin(s.adminProject(s.handleImportStart)))
	m.Handle("POST /api/admin/projects/{projectId}/imports/{importId}/undo", s.admin(s.adminProject(s.handleImportUndo)))
	m.Handle("GET /api/admin/projects/{projectId}/imports/{importId}/errors.csv", s.admin(s.adminProject(s.handleImportErrors)))
}

// importsStore is the store's imports, nil where it keeps none.
func (s *Server) importsStore() store.DataImports {
	d, _ := s.store.(store.DataImports)
	return d
}

// importsOff refuses where imports are not set up here.
func (s *Server) importsOff(w http.ResponseWriter) bool {
	if s.importsStore() == nil || s.cfg.DataImports == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Bringing your data in is not available just now.")
		return true
	}
	return false
}

// importFile is a file of an import as it is listed.
type importFile struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Rows    int      `json:"rows"`
}

// importView is an import as the page shows it: its plan and, while it is
// a draft, its preview; once it has run, what came of it, its first
// refused rows (the rest in errors.csv).
type importView struct {
	ID         string              `json:"id"`
	Status     store.ImportStatus  `json:"status"`
	ByAdmin    bool                `json:"by_admin"`
	Files      []importFile        `json:"files"`
	Plan       *dataimport.Plan    `json:"plan,omitempty"`
	Preview    *dataimport.Preview `json:"preview,omitempty"`
	Result     *resultView         `json:"result,omitempty"`
	Error      string              `json:"error,omitempty"`
	UndoError  string              `json:"undo_error,omitempty"`
	CreatedAt  string              `json:"created_at"`
	FinishedAt string              `json:"finished_at,omitempty"`
	UndoneAt   string              `json:"undone_at,omitempty"`
}

type resultView struct {
	Files     []dataimport.FileResult `json:"files"`
	Errors    []dataimport.RowError   `json:"errors"`
	Refused   int                     `json:"refused"`
	UsersMade int                     `json:"users_made"`
	Undo      *dataimport.UndoOutcome `json:"undo,omitempty"`
}

// shownErrors is how many refused rows the page lists.
const shownErrors = 50

func (s *Server) viewOf(ctx context.Context, d store.DataImport, tables []dataimport.Table) importView {
	v := importView{ID: d.ID, Status: d.Status, ByAdmin: d.ByAdmin, Error: d.Error, UndoError: d.UndoError, Files: []importFile{},
		CreatedAt: d.CreatedAt.UTC().Format(timeLayout)}
	if d.FinishedAt != nil {
		v.FinishedAt = d.FinishedAt.UTC().Format(timeLayout)
	}
	if d.UndoneAt != nil {
		v.UndoneAt = d.UndoneAt.UTC().Format(timeLayout)
	}
	_ = json.Unmarshal(d.Files, &v.Files)
	var plan dataimport.Plan
	if json.Unmarshal(d.Plan, &plan) == nil {
		v.Plan = &plan
	}
	if d.Status == store.ImportDraft && v.Plan != nil {
		if tables == nil {
			tables = s.importTables(ctx, d.ID)
		}
		pv := dataimport.MakePreview(plan, tables)
		v.Preview = &pv
	}
	var res dataimport.Result
	if len(d.Result) > 0 && json.Unmarshal(d.Result, &res) == nil && res.Files != nil {
		rv := &resultView{Files: res.Files, Errors: res.Errors, UsersMade: res.UsersMade, Undo: res.Undo,
			Refused: len(res.Errors) + res.ErrorsCut}
		if len(rv.Errors) > shownErrors {
			rv.Errors = rv.Errors[:shownErrors]
		}
		if rv.Errors == nil {
			rv.Errors = []dataimport.RowError{}
		}
		v.Result = rv
	}
	return v
}

const timeLayout = "2006-01-02T15:04:05Z"

// importTables are an import's tables, none once it is over.
func (s *Server) importTables(ctx context.Context, id string) []dataimport.Table {
	files, err := s.importsStore().DataImportFiles(ctx, id)
	if err != nil {
		s.log.Error("an import's files could not be read", "import", id, "error", err.Error())
		return nil
	}
	var out []dataimport.Table
	for _, f := range files {
		t, err := dataimport.DecodeTable(f.Data)
		if err != nil {
			s.log.Error("an import's file could not be decoded", "import", id, "error", err.Error())
			continue
		}
		out = append(out, t)
	}
	return out
}

// handleImports is whether records can be brought into the project's app,
// and its newest import.
func (s *Server) handleImports(w http.ResponseWriter, r *http.Request) {
	pr := projectOf(r)
	why := dataimport.CannotImport(pr)
	if s.importsStore() == nil || s.cfg.DataImports == nil {
		why = "Bringing your data in is not available just now."
	}
	out := map[string]any{"can_import": why == "", "why": why, "import": nil}
	if st := s.importsStore(); st != nil {
		d, err := st.LatestDataImport(r.Context(), pr.ID)
		switch {
		case err == nil:
			out["import"] = s.viewOf(r.Context(), d, nil)
		case !errors.Is(err, store.ErrNotFound):
			s.failed(w, "a project's imports could not be read", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// importOf is the {importId} import, if it is the project's; false once the
// answer is written.
func (s *Server) importOf(w http.ResponseWriter, r *http.Request) (store.DataImport, bool) {
	if s.importsOff(w) {
		return store.DataImport{}, false
	}
	d, err := s.importsStore().DataImport(r.Context(), r.PathValue("importId"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && d.ProjectID != projectOf(r).ID) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such import.")
		return store.DataImport{}, false
	}
	if err != nil {
		s.failed(w, "an import could not be read", err)
		return store.DataImport{}, false
	}
	return d, true
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	d, ok := s.importOf(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.viewOf(r.Context(), d, nil))
}

// handleImportUpload reads the uploaded files into tables, reads the app's
// collections, and keeps a draft with RAK's proposed plan.
func (s *Server) handleImportUpload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	if s.importsOff(w) {
		return
	}
	if why := dataimport.CannotImport(pr); why != "" {
		writeError(w, http.StatusConflict, "cannot_import", why)
		return
	}
	release, ok := s.takeUploadSlot()
	if !ok {
		uploadBusy(w)
		return
	}
	defer release()
	files, order, rf := readImportForm(w, r)
	if rf != nil {
		rf.write(w)
		return
	}
	tables, err := dataimport.ReadAll(files, order)
	if err != nil {
		var re *dataimport.ReadError
		if errors.As(err, &re) {
			writeError(w, http.StatusBadRequest, "unreadable_file", re.Msg)
			return
		}
		s.failed(w, "uploaded files could not be read", err)
		return
	}
	app, err := s.cfg.DataImports.App(pr)
	if err != nil {
		writeError(w, http.StatusConflict, "cannot_import", err.Error())
		return
	}
	schema, err := app.Schema(ctx)
	if err != nil {
		var ae *dataimport.AppError
		if errors.As(err, &ae) {
			writeError(w, http.StatusBadGateway, "app_unavailable", ae.Sentence())
			return
		}
		s.failed(w, "an app's schema could not be read", err)
		return
	}
	plan := dataimport.Propose(schema, tables)
	listed := make([]importFile, 0, len(tables))
	kept := make([]store.DataImportFile, 0, len(tables))
	for _, t := range tables {
		listed = append(listed, importFile{Name: t.Name, Columns: t.Columns, Rows: len(t.Rows)})
		b, err := dataimport.EncodeTable(t)
		if err != nil {
			s.failed(w, "an uploaded table could not be kept", err)
			return
		}
		kept = append(kept, store.DataImportFile{Name: t.Name, Data: b})
	}
	filesJSON, _ := json.Marshal(listed)
	planJSON, _ := json.Marshal(plan)
	d := store.DataImport{ProjectID: pr.ID, Files: filesJSON, Plan: planJSON}
	admin := adminActing(ctx)
	if admin {
		u, _ := auth.UserFrom(ctx)
		d.ByAdmin, d.AdminEmail, d.UserID = true, u.Email, u.ID
	} else {
		d.UserID = pr.UserID
	}
	d, err = s.importsStore().CreateDataImport(ctx, d, kept)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "import_running", "An import into this app is under way. Wait for it to finish first.")
		return
	}
	if err != nil {
		s.failed(w, "an import could not be kept", err)
		return
	}
	if admin {
		s.auditImport(ctx, pr, "data_import.upload", d.ID, map[string]any{"files": listed})
	}
	writeJSON(w, http.StatusCreated, s.viewOf(ctx, d, tables))
}

// readImportForm is the uploaded files by name, in the order sent.
func readImportForm(w http.ResponseWriter, r *http.Request) (map[string][]byte, []string, *refusal) {
	if !isUpload(r) {
		return nil, nil, refused(http.StatusBadRequest, "invalid_request", "Upload the files as a form.")
	}
	r.Body = http.MaxBytesReader(w, r.Body, dataimport.MaxUploadBytes+maxUploadForm)
	tooLarge := refused(http.StatusRequestEntityTooLarge, "too_large",
		"The files are larger than RAK reads at once: %d MB in all. Zip them, or import them in parts.", dataimport.MaxUploadBytes>>20)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, refused(http.StatusBadRequest, "invalid_request", "RAK could not read the upload. Choose the files again.")
	}
	files := map[string][]byte{}
	var order []string
	total := 0
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, nil, tooLarge
		}
		if err != nil {
			return nil, nil, refused(http.StatusBadRequest, "invalid_request", "RAK could not read the upload. Choose the files again.")
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		name := strings.TrimSpace(part.FileName())
		if name == "" {
			name = "file"
		}
		data, err := io.ReadAll(io.LimitReader(part, int64(dataimport.MaxUploadBytes-total)+1))
		part.Close()
		if errors.As(err, &tooBig) || total+len(data) > dataimport.MaxUploadBytes {
			return nil, nil, tooLarge
		}
		if err != nil {
			return nil, nil, refused(http.StatusBadRequest, "invalid_request", "RAK could not read the upload. Choose the files again.")
		}
		total += len(data)
		if _, seen := files[name]; seen {
			name = name + " (" + itoa(len(order)+1) + ")"
		}
		files[name] = data
		order = append(order, name)
		if len(order) > dataimport.MaxTables {
			return nil, nil, refused(http.StatusBadRequest, "too_many_files", "Upload %d files at most at once: zip the rest.", dataimport.MaxTables)
		}
	}
	if len(order) == 0 {
		return nil, nil, refused(http.StatusBadRequest, "no_files", "Choose the files to bring in.")
	}
	return files, order, nil
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// planAsked is the plan a request sends: each file's collection, key and
// columns.
type planAsked struct {
	Files []dataimport.FilePlan `json:"files"`
}

// mergePlan is the import's plan with what the request asked of each of its
// files (a file or a column it does not have is passed over).
func mergePlan(d store.DataImport, asked planAsked) (dataimport.Plan, error) {
	var plan dataimport.Plan
	if err := json.Unmarshal(d.Plan, &plan); err != nil {
		return plan, err
	}
	byFile := map[string]dataimport.FilePlan{}
	for _, fp := range asked.Files {
		byFile[fp.File] = fp
	}
	for i, fp := range plan.Files {
		a, ok := byFile[fp.File]
		if !ok {
			continue
		}
		fp.Collection, fp.Key = strings.TrimSpace(a.Collection), strings.TrimSpace(a.Key)
		cols := map[string]dataimport.ColumnPlan{}
		for _, cp := range a.Columns {
			cols[cp.Column] = cp
		}
		for j, cp := range fp.Columns {
			if c, ok := cols[cp.Column]; ok {
				fp.Columns[j] = dataimport.ColumnPlan{Column: cp.Column, To: strings.TrimSpace(c.To),
					RefBy: strings.TrimSpace(c.RefBy), Paise: c.Paise}
			}
		}
		plan.Files[i] = fp
	}
	return plan, nil
}

// handleImportPlan keeps a draft's plan and answers its preview.
func (s *Server) handleImportPlan(w http.ResponseWriter, r *http.Request) {
	d, ok := s.importOf(w, r)
	if !ok {
		return
	}
	var asked planAsked
	if !readImportJSON(w, r, &asked) {
		return
	}
	plan, err := mergePlan(d, asked)
	if err != nil {
		s.failed(w, "an import's plan could not be read", err)
		return
	}
	raw, _ := json.Marshal(plan)
	d, err = s.importsStore().SaveDataImportPlan(r.Context(), d.ID, raw)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "not_draft", "This import has started: its columns can no longer be changed.")
		return
	}
	if err != nil {
		s.failed(w, "an import's plan could not be kept", err)
		return
	}
	writeJSON(w, http.StatusOK, s.viewOf(r.Context(), d, nil))
}

// readImportJSON reads a plan's body (larger than other JSON bodies: a
// file of 200 columns).
func readImportJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "The request's body could not be read as JSON.")
		return false
	}
	return true
}

// handleImportStart confirms a draft: its plan checked over its files, then
// queued for the runner.
func (s *Server) handleImportStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	d, ok := s.importOf(w, r)
	if !ok {
		return
	}
	if d.Status != store.ImportDraft {
		writeError(w, http.StatusConflict, "not_draft", "This import has started already.")
		return
	}
	if why := dataimport.CannotImport(pr); why != "" {
		writeError(w, http.StatusConflict, "cannot_import", why)
		return
	}
	var asked planAsked
	if r.ContentLength != 0 && !readImportJSON(w, r, &asked) {
		return
	}
	plan, err := mergePlan(d, asked)
	if err != nil {
		s.failed(w, "an import's plan could not be read", err)
		return
	}
	tables := s.importTables(ctx, d.ID)
	if problems := dataimport.Check(plan, tables); len(problems) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Put these right first: " + strings.Join(problems, " "),
			"code": "plan_problems", "problems": problems})
		return
	}
	raw, _ := json.Marshal(plan)
	d, err = s.importsStore().StartDataImport(ctx, d.ID, raw)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "import_running", "An import into this app is under way. Wait for it to finish first.")
		return
	}
	if err != nil {
		s.failed(w, "an import could not be started", err)
		return
	}
	s.cfg.DataImports.Kick()
	if adminActing(ctx) {
		rows := 0
		for _, t := range tables {
			rows += len(t.Rows)
		}
		s.auditImport(ctx, pr, "data_import.start", d.ID, map[string]any{"files": len(tables), "rows": rows})
	}
	writeJSON(w, http.StatusAccepted, s.viewOf(ctx, d, nil))
}

// handleImportUndo asks for an import that is over (done, or stopped part
// of the way) to be taken back.
func (s *Server) handleImportUndo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	d, ok := s.importOf(w, r)
	if !ok {
		return
	}
	d, err := s.importsStore().UndoDataImport(ctx, d.ID)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "cannot_undo", "Only an import that has finished or stopped can be undone.")
		return
	}
	if err != nil {
		s.failed(w, "an import could not be undone", err)
		return
	}
	s.cfg.DataImports.Kick()
	if adminActing(ctx) {
		s.auditImport(ctx, pr, "data_import.undo", d.ID, nil)
	}
	writeJSON(w, http.StatusAccepted, s.viewOf(ctx, d, nil))
}

// handleImportErrors is the rows an import did not bring, as a CSV.
func (s *Server) handleImportErrors(w http.ResponseWriter, r *http.Request) {
	d, ok := s.importOf(w, r)
	if !ok {
		return
	}
	var res dataimport.Result
	_ = json.Unmarshal(d.Result, &res)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="rows-not-brought.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(dataimport.ErrorsCSV(res))
}

// auditImport keeps an admin's step of an import in the audit log.
func (s *Server) auditImport(ctx context.Context, pr store.Project, action, importID string, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["import_id"] = importID
	raw, _ := json.Marshal(details)
	s.auditAfter(ctx, store.AuditEntry{Action: action, UserID: pr.UserID, ProjectID: pr.ID, Details: raw})
}
