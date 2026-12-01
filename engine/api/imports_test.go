package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/core"
	"github.com/og-inframan/rak/engine/kit"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

const importAppYAML = `
app: salon
timezone: Asia/Kolkata
roles:
  owner: { from: staff }
  client: { from: signed_in, profile: clients }
collections:
  clients:
    profile_of: users
    fields:
      name: text
      phone: { type: phone, unique: true }
  visits:
    fields:
      client: { type: ref, to: clients, required: true }
      service: { type: text, required: true }
      paid: { type: money }
    access: { list: owner, create: owner }
`

// importKit is RAK Kit's import check: the tickets it vouches for.
type importKit struct {
	srv   *httptest.Server
	mu    sync.Mutex
	asked int
	good  map[string]bool
}

func newImportKit(t *testing.T) *importKit {
	f := &importKit{good: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/imports/verify", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+kitKey {
			w.WriteHeader(401)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad key", "code": "bad_key"})
			return
		}
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		f.asked++
		ok := f.good[in["ticket"]]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(403)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "not this app's", "code": "refused"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func ticketFor(at time.Time, nonce string) string {
	return kit.ImportTicketPrefix + strconv.FormatInt(at.Unix(), 10) + "_" + nonce + "_mac"
}

func TestImportRoutesTakeRAKsTicketAlone(t *testing.T) {
	app, err := spec.Parse([]byte(importAppYAML))
	if err != nil {
		t.Fatal(err)
	}
	db := mem.New()
	e, err := core.New(app, db, core.Options{Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Boot(context.Background()); err != nil {
		t.Fatal(err)
	}
	fk := newImportKit(t)
	users := kit.NewMemStore()
	k := kit.New(users, kit.Config{URL: fk.srv.URL, Key: kitKey, Logger: quiet})
	srv, err := New(e, Options{Kit: k, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	good := ticketFor(time.Now().Add(10*time.Minute), "a1")
	fk.good[good] = true

	// No ticket, a ticket the kit refuses, an expired one: nothing.
	want(t, do(t, srv, "GET", "/api/_import/schema", nil), 401)
	want(t, do(t, srv, "GET", "/api/_import/schema", nil, kit.ImportTicketHeader, ticketFor(time.Now().Add(time.Minute), "zz")), 403)
	expired := ticketFor(time.Now().Add(-time.Minute), "old")
	fk.good[expired] = true
	want(t, do(t, srv, "GET", "/api/_import/schema", nil, kit.ImportTicketHeader, expired), 403)
	// A person signed in as the staff is no import either.
	want(t, do(t, srv, "POST", "/api/_import/undo", map[string]string{"import": "i"}, "X-Test-User", `{"email":"x@y.in"}`), 401)

	a := do(t, srv, "GET", "/api/_import/schema", nil, kit.ImportTicketHeader, good)
	want(t, a, 200)
	askedOnce := fk.asked
	if cs, _ := a.json(t)["collections"].([]any); len(cs) != 2 {
		t.Fatalf("schema %s", a.body)
	}
	batch := map[string]any{"import": "imp-9", "collection": "clients", "rows": []map[string]any{
		{"n": 2, "source": "17", "values": map[string]any{"name": "Meera", "phone": "9988776655"}},
		{"n": 3, "source": "18", "values": map[string]any{"name": "Dev", "phone": "12"}},
	}}
	a = do(t, srv, "POST", "/api/_import/rows", batch, kit.ImportTicketHeader, good)
	want(t, a, 200)
	var res core.ImportResult
	if err := json.Unmarshal(a.body, &res); err != nil || res.Made != 1 || res.UsersMade != 1 || len(res.Errors) != 1 || res.Errors[0].N != 3 {
		t.Fatalf("rows: %s", a.body)
	}
	if us := users.Users(); len(us) != 1 || us[0].Phone != "+919988776655" || us[0].Name != "Meera" {
		t.Fatalf("RAK Kit's users %+v: Meera, with no password", us)
	}
	a = do(t, srv, "POST", "/api/_import/rows", map[string]any{"import": "imp-9", "collection": "visits",
		"refs": map[string]string{"client": "source"},
		"rows": []map[string]any{{"n": 2, "values": map[string]any{"client": "17", "service": "Haircut", "paid": "350.00"}}}},
		kit.ImportTicketHeader, good)
	want(t, a, 200)
	if err := json.Unmarshal(a.body, &res); err != nil || res.Made != 1 {
		t.Fatalf("visits: %s", a.body)
	}
	if fk.asked != askedOnce {
		t.Fatalf("the kit was asked %d times more for a ticket it vouched for, want none", fk.asked-askedOnce)
	}
	a = do(t, srv, "POST", "/api/_import/undo", map[string]string{"import": "imp-9"}, kit.ImportTicketHeader, good)
	want(t, a, 200)
	var undo core.UndoResult
	if err := json.Unmarshal(a.body, &undo); err != nil || undo.Deleted != 2 {
		t.Fatalf("undo: %s", a.body)
	}
	_ = db.Tx(context.Background(), func(tx store.Tx) error {
		if n, _ := tx.Count(context.Background(), "clients", nil); n != 0 {
			t.Errorf("%d clients after the undo", n)
		}
		return nil
	})
}

func TestImportRoutesWithoutTheKit(t *testing.T) {
	app, err := spec.Parse([]byte(importAppYAML))
	if err != nil {
		t.Fatal(err)
	}
	e, err := core.New(app, mem.New(), core.Options{Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Boot(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv, err := New(e, Options{Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	want(t, do(t, srv, "GET", "/api/_import/schema", nil, kit.ImportTicketHeader, ticketFor(time.Now().Add(time.Minute), "n")), 501)
}
