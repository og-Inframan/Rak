package core

import (
	"context"
	"time"
)

// The engine's methods, unbuilt. Each agent moves the methods it owns out
// of this file into its own files (core.go names them) and deletes them
// here; when the file is empty, delete it.

func notBuilt() *Refusal {
	return Refuse(501, "not_built", "This part of the engine is not built yet.")
}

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
