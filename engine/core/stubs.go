package core

import (
	"context"
	"time"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// The engine's methods, unbuilt. Each agent moves the methods it owns out
// of this file into its own files (core.go names them) and deletes them
// here; when the file is empty, delete it.

func notBuilt() *Refusal {
	return Refuse(501, "not_built", "This part of the engine is not built yet.")
}

// --- the crud agent ---

// New is an engine for app on db. It compiles every expression once
// (refusing an app whose expressions do not compile).
func New(app *spec.App, db store.DB, opt Options) (*Engine, error) { return nil, notBuilt() }

// Boot migrates the database and seeds empty collections, through the same
// checks a create makes.
func (e *Engine) Boot(ctx context.Context) error { return notBuilt() }

// Me is the person asking: their roles in the spec's order, a collection
// role's scope, and their profile (made at first sign-in).
func (e *Engine) Me(ctx context.Context, u User) (Me, error) { return Me{}, notBuilt() }

func (e *Engine) List(ctx context.Context, me Me, coll string, q ListQuery) (Page, error) {
	return Page{}, notBuilt()
}
func (e *Engine) Get(ctx context.Context, me Me, coll, idOrKey string) (Record, error) {
	return nil, notBuilt()
}
func (e *Engine) Create(ctx context.Context, me Me, coll string, in Record) (Record, error) {
	return nil, notBuilt()
}
func (e *Engine) Update(ctx context.Context, me Me, coll, id string, in Record) (Record, error) {
	return nil, notBuilt()
}
func (e *Engine) Delete(ctx context.Context, me Me, coll, id string) error { return notBuilt() }

// --- the flows agent ---

func (e *Engine) Transition(ctx context.Context, me Me, coll, idOrKey, flow, transition string, in Record) (Record, error) {
	return nil, notBuilt()
}
func (e *Engine) Action(ctx context.Context, me Me, coll, idOrKey, action string, in Record) (Record, error) {
	return nil, notBuilt()
}
func (e *Engine) Checkout(ctx context.Context, me Me, coll string, in Record) (Record, error) {
	return nil, notBuilt()
}

// RunTimers takes every system transition whose `after` has passed at at,
// once across replicas (an advisory lock), and answers how many.
func (e *Engine) RunTimers(ctx context.Context, at time.Time) (int, error) { return 0, notBuilt() }

// --- the reads agent ---

func (e *Engine) View(ctx context.Context, me Me, name string) (map[string][]Record, error) {
	return nil, notBuilt()
}
func (e *Engine) Report(ctx context.Context, me Me, name string, in Record) (Record, error) {
	return nil, notBuilt()
}
func (e *Engine) Export(ctx context.Context, me Me, name string, in Record) (Export, error) {
	return Export{}, notBuilt()
}
func (e *Engine) Schema(me Me) SchemaDoc { return SchemaDoc{} }
