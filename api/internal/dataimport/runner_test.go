package dataimport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/store"
)

var testSecret = []byte(strings.Repeat("k", 40))

// memImports is store.DataImports in memory.
type memImports struct {
	mu    sync.Mutex
	d     map[string]*store.DataImport
	files map[string][]store.DataImportFile
}

func newMemImports() *memImports {
	return &memImports{d: map[string]*store.DataImport{}, files: map[string][]store.DataImportFile{}}
}

func (m *memImports) CreateDataImport(_ context.Context, d store.DataImport, files []store.DataImportFile) (store.DataImport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d.ID = "00000000-0000-4000-8000-00000000000" + string(rune('0'+len(m.d)))
	d.Status = store.ImportDraft
	d.CreatedAt = time.Now()
	m.d[d.ID] = &d
	m.files[d.ID] = files
	return d, nil
}
func (m *memImports) DataImport(_ context.Context, id string) (store.DataImport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.d[id]; ok {
		return *d, nil
	}
	return store.DataImport{}, store.ErrNotFound
}
func (m *memImports) LatestDataImport(context.Context, string) (store.DataImport, error) {
	return store.DataImport{}, store.ErrNotFound
}
func (m *memImports) DataImportFiles(_ context.Context, id string) ([]store.DataImportFile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.files[id], nil
}
func (m *memImports) SaveDataImportPlan(context.Context, string, json.RawMessage) (store.DataImport, error) {
	return store.DataImport{}, nil
}
func (m *memImports) StartDataImport(_ context.Context, id string, plan json.RawMessage) (store.DataImport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.d[id]
	d.Plan, d.Status = plan, store.ImportQueued
	return *d, nil
}
func (m *memImports) ClaimDataImport(_ context.Context, now, lease time.Time) (store.DataImport, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.d {
		if d.Status == store.ImportQueued || (d.Status == store.ImportRunning || d.Status == store.ImportUndoing) && (d.LeaseUntil == nil || d.LeaseUntil.Before(now)) {
			if d.Status == store.ImportQueued {
				d.Status = store.ImportRunning
			}
			d.LeaseUntil = &lease
			return *d, true, nil
		}
	}
	return store.DataImport{}, false, nil
}
func (m *memImports) ProgressDataImport(_ context.Context, id string, result json.RawMessage, lease time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.d[id]
	if d.Status != store.ImportRunning && d.Status != store.ImportUndoing {
		return store.ErrConflict
	}
	d.Result, d.LeaseUntil = result, &lease
	return nil
}
func (m *memImports) FinishDataImport(_ context.Context, id string, status store.ImportStatus, result json.RawMessage, errText string) (store.DataImport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.d[id]
	d.Status, d.Result, d.Error, d.LeaseUntil = status, result, errText, nil
	delete(m.files, id)
	return *d, nil
}
func (m *memImports) UndoDataImport(_ context.Context, id string) (store.DataImport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.d[id]
	if d.Status != store.ImportDone && d.Status != store.ImportFailed {
		return store.DataImport{}, store.ErrConflict
	}
	d.UndoFrom, d.Status, d.UndoError, d.LeaseUntil = d.Status, store.ImportUndoing, "", nil
	return *d, nil
}
func (m *memImports) FinishUndo(_ context.Context, id string, undone bool, errText string) (store.DataImport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.d[id]
	d.Status, d.UndoError, d.LeaseUntil = d.UndoFrom, errText, nil
	if undone {
		d.Status, d.UndoError = store.ImportUndone, ""
	}
	return *d, nil
}

type oneProject struct{ p store.Project }

func (o oneProject) Project(context.Context, string) (store.Project, error) { return o.p, nil }

// fakeEngine is an app's engine, as its import routes answer.
type fakeEngine struct {
	srv       *httptest.Server
	mu        sync.Mutex
	batches   []engineBatch
	undone    []string
	failFirst int    // rows answered 503 this many times first
	downAfter int    // rows answered 503 for good once this many batches were taken (0: never)
	status    int    // every route answers this, where set
	refuseAt  string // a value whose row the engine refuses
}

func newFakeEngine(t *testing.T, slug string) *fakeEngine {
	f := &fakeEngine{}
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	check := func(w http.ResponseWriter, r *http.Request) bool {
		if !kit.ImportTicketValid(testSecret, slug, r.Header.Get(TicketHeader), time.Now()) {
			write(w, 403, map[string]string{"error": "not RAK's", "code": "forbidden"})
			return false
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.status != 0 {
			write(w, f.status, map[string]string{"error": "There is nothing at " + r.URL.Path + ".", "code": "not_found"})
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/_import/schema", func(w http.ResponseWriter, r *http.Request) {
		if check(w, r) {
			write(w, 200, shopSchema)
		}
	})
	mux.HandleFunc("POST /api/_import/rows", func(w http.ResponseWriter, r *http.Request) {
		if !check(w, r) {
			return
		}
		var b engineBatch
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.mu.Lock()
		if f.failFirst > 0 || (f.downAfter > 0 && len(f.batches) >= f.downAfter) {
			if f.failFirst > 0 {
				f.failFirst--
			}
			f.mu.Unlock()
			write(w, 503, map[string]string{"error": "starting", "code": "starting"})
			return
		}
		f.batches = append(f.batches, b)
		refuse := f.refuseAt
		f.mu.Unlock()
		out := map[string]any{"made": 0, "changed": 0, "users_made": 0, "errors": []any{}}
		var errs []map[string]any
		made := 0
		for _, row := range b.Rows {
			if refuse != "" && strings.Contains(strings.ToLower(jsonOf(row.Values)), refuse) {
				errs = append(errs, map[string]any{"n": row.N, "field": "address", "error": "An address is under 200 letters."})
				continue
			}
			made++
		}
		out["made"] = made
		if b.Collection == "customers" {
			out["users_made"] = made
		}
		if errs != nil {
			out["errors"] = errs
		}
		write(w, 200, out)
	})
	mux.HandleFunc("POST /api/_import/undo", func(w http.ResponseWriter, r *http.Request) {
		if !check(w, r) {
			return
		}
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		f.undone = append(f.undone, in["import"])
		f.mu.Unlock()
		write(w, 200, UndoOutcome{Deleted: 7, Restored: 1})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

func queued(t *testing.T, imp *memImports, tables []Table) store.DataImport {
	t.Helper()
	var files []store.DataImportFile
	for _, tb := range tables {
		b, err := EncodeTable(tb)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, store.DataImportFile{Name: tb.Name, Data: b})
	}
	d, _ := imp.CreateDataImport(context.Background(), store.DataImport{ProjectID: "p1"}, files)
	plan := mustJSON(Propose(shopSchema, tables))
	d, _ = imp.StartDataImport(context.Background(), d.ID, plan)
	return d
}

func newTestRunner(imp *memImports, eng *fakeEngine) *Runner {
	p := store.Project{ID: "p1", Slug: "mithai", LiveURL: "https://web-mithai.example", Backend: store.BackendEngine}
	return NewRunner(RunnerConfig{Imports: imp, Projects: oneProject{p}, KitSecret: testSecret,
		AppURL: func(string) string { return eng.srv.URL }, BatchRows: 2, Retries: []time.Duration{time.Millisecond}})
}

func TestRunnerSendsEachFileInOrderAndUndoes(t *testing.T) {
	imp := newMemImports()
	eng := newFakeEngine(t, "mithai")
	eng.failFirst = 1 // the app is starting: the batch is sent again
	eng.refuseAt = "mg road"
	d := queued(t, imp, supabaseExport())
	r := newTestRunner(imp, eng)
	if !r.Once(context.Background()) {
		t.Fatal("nothing was claimed")
	}
	got, _ := imp.DataImport(context.Background(), d.ID)
	if got.Status != store.ImportDone {
		t.Fatalf("status %s: %s", got.Status, got.Error)
	}
	var colls []string
	for _, b := range eng.batches {
		if len(colls) == 0 || colls[len(colls)-1] != b.Collection {
			colls = append(colls, b.Collection)
		}
		if b.Import != d.ID {
			t.Fatalf("a batch of import %q", b.Import)
		}
	}
	if strings.Join(colls, ",") != "customers,categories,products,orders,bookings" {
		t.Fatalf("sent %v", colls)
	}
	var res Result
	_ = json.Unmarshal(got.Result, &res)
	byFile := map[string]FileResult{}
	for _, f := range res.Files {
		byFile[f.File] = f
	}
	if o := byFile["orders_rows"]; o.Rows != 3 || o.Sent != 3 || o.Made != 0 || o.Refused != 3 {
		// 5002 is "abc", 5003 is "lost": left out by RAK; 5001's address the app refused.
		t.Fatalf("orders %+v", o)
	}
	if c := byFile["profiles_rows"]; c.Made != 2 || c.Refused != 1 || res.UsersMade != 2 {
		t.Fatalf("customers %+v, users %d", c, res.UsersMade)
	}
	var appRefused *RowError
	for i := range res.Errors {
		if res.Errors[i].Column == "delivery_address" {
			appRefused = &res.Errors[i]
		}
	}
	if appRefused == nil || appRefused.Row != 2 || appRefused.Cells["id"] != "5001" {
		t.Fatalf("the app's refusal %+v", res.Errors)
	}
	csv := string(ErrorsCSV(res))
	if !strings.HasPrefix(csv, "file,row,column,why,") || !strings.Contains(csv, "orders_rows,2,delivery_address,An address is under 200 letters.") {
		t.Fatalf("errors.csv:\n%s", csv)
	}
	if files, _ := imp.DataImportFiles(context.Background(), d.ID); len(files) != 0 {
		t.Fatal("the files are kept after the import")
	}

	if _, err := imp.UndoDataImport(context.Background(), d.ID); err != nil {
		t.Fatal(err)
	}
	r.Once(context.Background())
	got, _ = imp.DataImport(context.Background(), d.ID)
	_ = json.Unmarshal(got.Result, &res)
	if got.Status != store.ImportUndone || res.Undo == nil || res.Undo.Deleted != 7 || len(eng.undone) != 1 || eng.undone[0] != d.ID {
		t.Fatalf("undo: %s %+v %v", got.Status, res.Undo, eng.undone)
	}
}

func TestRunnerGoesOnFromWhereItStopped(t *testing.T) {
	imp := newMemImports()
	eng := newFakeEngine(t, "mithai")
	d := queued(t, imp, supabaseExport())
	// A process sent the customers and the categories, and stopped.
	res := Result{Files: []FileResult{{File: "profiles_rows", Collection: "customers", Rows: 3, Sent: 3, Made: 2, Refused: 1},
		{File: "categories", Collection: "categories", Rows: 2, Sent: 2, Made: 2}}}
	imp.d[d.ID].Status, imp.d[d.ID].Result = store.ImportRunning, mustJSON(res)
	past := time.Now().Add(-time.Minute)
	imp.d[d.ID].LeaseUntil = &past
	newTestRunner(imp, eng).Once(context.Background())
	if eng.batches[0].Collection != "products" {
		t.Fatalf("it began again at %s", eng.batches[0].Collection)
	}
}

func TestRunnerSaysWhyItStopped(t *testing.T) {
	imp := newMemImports()
	eng := newFakeEngine(t, "mithai")
	eng.status = 404 // an engine from before imports
	d := queued(t, imp, supabaseExport())
	newTestRunner(imp, eng).Once(context.Background())
	got, _ := imp.DataImport(context.Background(), d.ID)
	if got.Status != store.ImportFailed || !strings.Contains(got.Error, "from before imports") || !strings.Contains(got.Error, "profiles_rows, rows 2 to") {
		t.Fatalf("%s: %s", got.Status, got.Error)
	}
	// An app that is not on the engine cannot be imported into.
	if why := CannotImport(store.Project{LiveURL: "https://x.example", Backend: store.BackendGo}); why == "" {
		t.Fatal("a Go app was taken")
	}
	if why := CannotImport(store.Project{Backend: store.BackendEngine}); !strings.Contains(why, "not live") {
		t.Fatalf("an app not live: %q", why)
	}
}

// TestRunnerUndoesAnImportThatStopped: the app stops answering part of the
// way; the rows it took before are still the import's, and its undo takes
// them back. The import says where it stopped.
func TestRunnerUndoesAnImportThatStopped(t *testing.T) {
	imp := newMemImports()
	eng := newFakeEngine(t, "mithai")
	eng.downAfter = 2 // the customers and the categories, then nothing
	d := queued(t, imp, supabaseExport())
	r := newTestRunner(imp, eng)
	r.Once(context.Background())
	got, _ := imp.DataImport(context.Background(), d.ID)
	if got.Status != store.ImportFailed || !strings.Contains(got.Error, "busy or starting") || !strings.Contains(got.Error, "products") {
		t.Fatalf("%s: %q", got.Status, got.Error)
	}
	var res Result
	_ = json.Unmarshal(got.Result, &res)
	if len(res.Files) == 0 || res.Files[0].Made != 2 {
		t.Fatalf("what came before it stopped: %+v", res.Files)
	}
	if _, err := imp.UndoDataImport(context.Background(), d.ID); err != nil {
		t.Fatalf("a stopped import could not be undone: %v", err)
	}
	r.Once(context.Background())
	got, _ = imp.DataImport(context.Background(), d.ID)
	if got.Status != store.ImportUndone || len(eng.undone) != 1 || eng.undone[0] != d.ID {
		t.Fatalf("undo: %s %v", got.Status, eng.undone)
	}
}
