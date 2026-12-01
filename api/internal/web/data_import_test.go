package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/dataimport"
	"github.com/og-inframan/rak/api/internal/store"
)

// importEngine is a live app's engine, as its import routes answer: every
// row made, and what it was sent kept.
type importEngine struct {
	srv     *httptest.Server
	mu      sync.Mutex
	rows    map[string]int // collection -> rows sent
	undone  int
	tickets int
}

func newImportEngine(t *testing.T) *importEngine {
	e := &importEngine{rows: map[string]int{}}
	schema := dataimport.Schema{App: "salon", Collections: []dataimport.Collection{
		{Name: "clients", Key: []string{}, Profile: true, Fields: []dataimport.Field{
			{Name: "name", Type: "text"}, {Name: "phone", Type: "phone", Unique: true}}},
		{Name: "visits", Key: []string{}, Fields: []dataimport.Field{
			{Name: "client", Type: "ref", To: "clients", Required: true}, {Name: "service", Type: "text", Required: true},
			{Name: "paid", Type: "money"}}},
	}}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	counted := func(r *http.Request) {
		if strings.HasPrefix(r.Header.Get(dataimport.TicketHeader), "rki_") {
			e.mu.Lock()
			e.tickets++
			e.mu.Unlock()
		}
	}
	mux.HandleFunc("GET /api/_import/schema", func(w http.ResponseWriter, r *http.Request) { counted(r); reply(w, schema) })
	mux.HandleFunc("POST /api/_import/rows", func(w http.ResponseWriter, r *http.Request) {
		counted(r)
		var b struct {
			Collection string `json:"collection"`
			Rows       []any  `json:"rows"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		e.mu.Lock()
		e.rows[b.Collection] += len(b.Rows)
		e.mu.Unlock()
		reply(w, map[string]any{"made": len(b.Rows), "changed": 0, "users_made": 0, "errors": []any{}})
	})
	mux.HandleFunc("POST /api/_import/undo", func(w http.ResponseWriter, r *http.Request) {
		counted(r)
		e.mu.Lock()
		e.undone++
		e.mu.Unlock()
		reply(w, map[string]int{"deleted": 3, "restored": 0})
	})
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	return e
}

// uploadData posts files as the Bring your data card does.
func (c *customer) uploadData(path string, files map[string]string, out any) int {
	c.rig.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for name, data := range files {
		w, _ := mw.CreateFormFile("file", name)
		_, _ = w.Write([]byte(data))
	}
	_ = mw.Close()
	req, _ := http.NewRequest("POST", c.rig.srv.URL+path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(auth.CSRFHeader, "1")
	resp, err := c.client.Do(req)
	if err != nil {
		c.rig.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			c.rig.t.Fatalf("POST %s answered %d: %s", path, resp.StatusCode, raw)
		}
	}
	return resp.StatusCode
}

const clientsCSV = "id,Full Name,Mobile\n17,Meera S,98200 00001\n18,Dev P,+91 90000 00002\n"
const visitsCSV = "id,client_id,service,amount_paid\n1,17,Haircut,₹350\n2,18,Facial,\"₹1,200.00\"\n"

func TestBringYourDataFromUploadToUndo(t *testing.T) {
	eng := newImportEngine(t)
	var runner *dataimport.Runner
	var st store.Store
	r := newAccountRig(t, Config{AdminEmails: []string{"boss@rak.example"}, Now: time.Now,
		DataImports: importerFunc(func(p store.Project) (*dataimport.App, error) { return runner.App(p) })})
	st = r.store
	runner = dataimport.NewRunner(dataimport.RunnerConfig{Imports: r.pg, Projects: st, KitSecret: []byte(strings.Repeat("s", 40)),
		AppURL: func(string) string { return eng.srv.URL }})
	ctx := context.Background()
	meera := r.customer("meera@example.com")
	pr := meera.project("Glow Salon")
	path := "/api/projects/" + pr.ID + "/imports"

	// Not live yet: nothing to bring records into.
	var state struct {
		CanImport bool            `json:"can_import"`
		Why       string          `json:"why"`
		Import    json.RawMessage `json:"import"`
	}
	if status := meera.do("GET", path, nil, &state); status != 200 || state.CanImport || !strings.Contains(state.Why, "not live") {
		t.Fatalf("not live: %d %+v", status, state)
	}
	if status := meera.uploadData(path, map[string]string{"clients.csv": clientsCSV}, &apiError{}); status != 409 {
		t.Fatalf("an upload to an app not live: %d", status)
	}
	pr.LiveURL = "https://web-glow-salon.example"
	must0(t, r.pg.UpdateProject(ctx, pr))
	must0(t, r.pg.SetProjectBackend(ctx, pr.ID, store.BackendEngine))
	if meera.do("GET", path, nil, &state); !state.CanImport {
		t.Fatalf("live: %+v", state)
	}

	var draft importView
	if status := meera.uploadData(path, map[string]string{"clients.csv": clientsCSV, "visits.csv": visitsCSV}, &draft); status != 201 {
		t.Fatalf("upload %d %+v", status, draft)
	}
	if draft.Status != store.ImportDraft || len(draft.Files) != 2 || draft.Preview == nil || !draft.Preview.Ready {
		t.Fatalf("draft %+v", draft)
	}
	plan := draft.Plan
	files := map[string]dataimport.FilePlan{}
	for _, fp := range plan.Files {
		files[fp.File] = fp
	}
	if files["clients"].Collection != "clients" || files["visits"].Collection != "visits" {
		t.Fatalf("plan %+v", plan.Files)
	}
	// Another customer sees nothing of it.
	sam := r.customer("sam@example.com")
	if status, _ := sam.refused("GET", path+"/"+draft.ID, nil); status != 404 {
		t.Fatalf("another customer reads it: %d", status)
	}
	if status := sam.uploadData(path, map[string]string{"x.csv": "a\n1\n"}, &apiError{}); status != 404 {
		t.Fatalf("another customer uploads into it: %d", status)
	}
	// The customer leaves the amount out, and the preview says so.
	visits := files["visits"]
	for i := range visits.Columns {
		if visits.Columns[i].Column == "amount_paid" {
			visits.Columns[i].To = ""
		}
	}
	var changed importView
	if status := meera.do("PUT", path+"/"+draft.ID+"/plan", map[string]any{"files": []dataimport.FilePlan{visits}}, &changed); status != 200 {
		t.Fatalf("plan %d", status)
	}
	found := false
	for _, f := range changed.Preview.Files {
		for _, p := range f.Problems {
			if f.File == "visits" && strings.Contains(p.Text, "Not brought: amount_paid") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("the preview says nothing of amount_paid: %+v", changed.Preview.Files)
	}
	var started importView
	if status := meera.do("POST", path+"/"+draft.ID+"/start", map[string]any{}, &started); status != 202 || started.Status != store.ImportQueued {
		t.Fatalf("start %d %+v", status, started)
	}
	if status, code := meera.refused("PUT", path+"/"+draft.ID+"/plan", map[string]any{"files": []any{}}); status != 409 || code != "not_draft" {
		t.Fatalf("a plan changed once started: %d %s", status, code)
	}
	if !runner.Once(ctx) {
		t.Fatal("the runner took nothing")
	}
	var done importView
	meera.do("GET", path+"/"+draft.ID, nil, &done)
	if done.Status != store.ImportDone || done.Result == nil || len(done.Result.Files) != 2 || eng.rows["clients"] != 2 || eng.rows["visits"] != 2 {
		t.Fatalf("done %+v, sent %v", done, eng.rows)
	}
	resp := meera.request("GET", path+"/"+draft.ID+"/errors.csv", nil, false)
	if body := readBody(t, resp); resp.StatusCode != 200 || !strings.HasPrefix(body, "file,row,column,why") {
		t.Fatalf("errors.csv %d %q", resp.StatusCode, body)
	}
	var undoing importView
	if status := meera.do("POST", path+"/"+draft.ID+"/undo", nil, &undoing); status != 202 || undoing.Status != store.ImportUndoing {
		t.Fatalf("undo %d %+v", status, undoing)
	}
	runner.Once(ctx)
	var undone importView
	meera.do("GET", path+"/"+draft.ID, nil, &undone)
	if undone.Status != store.ImportUndone || undone.Result.Undo == nil || undone.Result.Undo.Deleted != 3 {
		t.Fatalf("undone %+v", undone)
	}
	if eng.tickets == 0 {
		t.Fatal("RAK called the app with no ticket")
	}

	// RAK's support does the same for a customer who emailed the files,
	// and the audit log keeps it.
	boss := r.customer("boss@rak.example")
	adminPath := "/api/admin/projects/" + pr.ID + "/imports"
	var byAdmin importView
	if status := boss.uploadData(adminPath, map[string]string{"clients.csv": clientsCSV}, &byAdmin); status != 201 || !byAdmin.ByAdmin {
		t.Fatalf("admin upload %d %+v", status, byAdmin)
	}
	if status := boss.do("POST", adminPath+"/"+byAdmin.ID+"/start", map[string]any{}, &importView{}); status != 202 {
		t.Fatalf("admin start %d", status)
	}
	rows := auditRows(t, boss, "")
	actions := map[string]bool{}
	for _, row := range rows {
		actions[row["action"].(string)] = true
	}
	if !actions["data_import.upload"] || !actions["data_import.start"] {
		t.Fatalf("the audit log %+v", rows)
	}
	// The customer's own routes are not the admin's, and the admin's not the customer's.
	if status, _ := meera.refused("GET", adminPath, nil); status != 404 {
		t.Fatalf("a customer reads the admin's imports: %d", status)
	}
}

// importerFunc is a DataImporter of a function, for a test.
type importerFunc func(p store.Project) (*dataimport.App, error)

func (f importerFunc) App(p store.Project) (*dataimport.App, error) { return f(p) }
func (f importerFunc) Kick()                                        {}
