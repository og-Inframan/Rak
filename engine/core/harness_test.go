package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
)

// harness is an engine on an in-memory store, booted, with a clock the test
// moves.
type harness struct {
	t   *testing.T
	ctx context.Context
	e   *Engine
	db  *mem.DB

	mu  sync.Mutex
	now time.Time
	n   int
}

func newHarness(t *testing.T, src string, staff ...string) *harness {
	t.Helper()
	app, err := spec.Parse([]byte(src))
	if errors.Is(err, spec.ErrNotBuilt) {
		t.Skip("spec is not built yet")
	}
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return bootApp(t, app, staff...)
}

func bootApp(t *testing.T, app *spec.App, staff ...string) *harness {
	t.Helper()
	h := &harness{t: t, ctx: context.Background(), db: mem.New(),
		now: time.Date(2026, 11, 28, 6, 30, 0, 0, time.UTC)} // noon in Kolkata
	h.db.Clock = h.clock
	e, err := New(app, h.db, Options{Staff: staff, Clock: h.clock})
	if errors.Is(err, expr.ErrNotBuilt) {
		t.Skip("expr is not built yet")
	}
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := e.Boot(h.ctx); err != nil {
		t.Fatalf("Boot: %v", err)
	}
	h.e = e
	return h
}

func sidhpura(t *testing.T) *harness {
	t.Helper()
	src, err := os.ReadFile("../testdata/sidhpura.app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return newHarness(t, string(src), "owner@test.in", "+919000000001")
}

// clock is the test's time; each call moves it on by a millisecond, so
// rows made one after another are in creation order.
func (h *harness) clock() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(time.Millisecond)
	return h.now
}

// user signs a person in.
func (h *harness) user(email, name, phone string) Me {
	h.t.Helper()
	h.n++
	u := User{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", h.n), Email: email, Name: name, Phone: phone}
	m, err := h.e.Me(h.ctx, u)
	if err != nil {
		h.t.Fatalf("Me(%s): %v", email, err)
	}
	return m
}

func anyone() Me { return Me{Roles: []string{"anyone"}, Scope: map[string]string{}} }

func (h *harness) create(me Me, coll string, in Record) Record {
	h.t.Helper()
	r, err := h.e.Create(h.ctx, me, coll, in)
	if err != nil {
		h.t.Fatalf("Create %s %v: %v", coll, in, err)
	}
	return r
}

func (h *harness) update(me Me, coll, id string, in Record) Record {
	h.t.Helper()
	r, err := h.e.Update(h.ctx, me, coll, id, in)
	if err != nil {
		h.t.Fatalf("Update %s %s %v: %v", coll, id, in, err)
	}
	return r
}

func (h *harness) list(me Me, coll string, q ListQuery) []Record {
	h.t.Helper()
	p, err := h.e.List(h.ctx, me, coll, q)
	if err != nil {
		h.t.Fatalf("List %s: %v", coll, err)
	}
	return p.Items
}

func (h *harness) get(me Me, coll, id string) Record {
	h.t.Helper()
	r, err := h.e.Get(h.ctx, me, coll, id)
	if err != nil {
		h.t.Fatalf("Get %s %s: %v", coll, id, err)
	}
	return r
}

// rows are the store's rows of coll, whoever may see them.
func (h *harness) rows(coll string) []store.Row {
	h.t.Helper()
	var out []store.Row
	err := h.db.Tx(h.ctx, func(tx store.Tx) error {
		var err error
		out, err = tx.Find(h.ctx, coll, store.Query{})
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

func (h *harness) rowBy(coll, field string, v any) store.Row {
	h.t.Helper()
	for _, r := range h.rows(coll) {
		if r[field] == v {
			return r
		}
	}
	h.t.Fatalf("no %s with %s = %v", coll, field, v)
	return nil
}

// refused checks err is a Refusal with status and, where given, message.
func refused(t *testing.T, err error, status int, msg string) {
	t.Helper()
	var r *Refusal
	if !errors.As(err, &r) {
		t.Fatalf("want a %d refusal %q, got %v", status, msg, err)
	}
	if r.Status != status || (msg != "" && r.Message != msg) {
		t.Fatalf("want %d %q, got %d %q", status, msg, r.Status, r.Message)
	}
}

func names(recs []Record, field string) []string {
	var out []string
	for _, r := range recs {
		out = append(out, fmt.Sprint(r[field]))
	}
	return out
}

func joined(recs []Record, field string) string { return strings.Join(names(recs, field), ",") }
