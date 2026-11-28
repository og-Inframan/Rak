package core

import (
	"context"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// The helpers every part of core shares. The crud agent owns this file and
// implements each; the flows and reads agents call them and never write
// their own copies. Their signatures are the contract: change one only
// additively, and say so in the commit.

// Scope is row as an expression reads it: its fields (refs as expr.Ref,
// read lazily from tx), its computed values, me, now, input and lookups.
// row may be nil (a create's checks read the incoming values as fields).
func (e *Engine) Scope(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row, input Record) expr.Scope {
	return expr.Map{}
}

// Find is the row of coll named by idOrKey: its id, its single-field key,
// or the By field of a grant the person holds. A row they may not get is
// ErrNotFound's refusal (404), never a 403.
func (e *Engine) Find(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, idOrKey string) (store.Row, error) {
	return nil, notBuilt()
}

// SeeAs is the first of me's roles, in the order roles lists them (all of
// me's roles when roles is nil), whose Get grant on coll holds for row:
// the role a person acts through on that row. ok is false when none does.
func (e *Engine) SeeAs(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row, roles []string) (role string, ok bool, err error) {
	return "", false, notBuilt()
}

// CheckInput checks and normalizes in against fields (a collection's, an
// action's or a transition's input): types, required, bounds, patterns,
// normalize, enums, refs (by id, key or By), defaults where not sent. It
// answers the values to store, or the first field's Refusal (400, Field set).
func (e *Engine) CheckInput(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, fields []*spec.Field, in Record, create bool) (store.Row, error) {
	return nil, notBuilt()
}

// Assign works out each assignment against scope (a literal, or an
// expression where IsExpr) and answers the values to store.
func (e *Engine) Assign(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, assigns []*spec.Assign, scope expr.Scope) (store.Row, error) {
	return nil, notBuilt()
}

// Save writes set onto row (an update) after the collection's rules,
// keep_when, unique and one_per_owner, and answers the row as stored.
func (e *Engine) Save(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row, set store.Row) (store.Row, error) {
	return nil, notBuilt()
}

// Answer is row as the person is answered it: hidden fields left out,
// computed values added, Access.Expand read in (each under its own access).
func (e *Engine) Answer(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row) (Record, error) {
	return nil, notBuilt()
}

// Refused is the refusal of a store or expression error: ErrNotFound a
// 404, a UniqueError the field's unique message (409), a *Refusal itself,
// anything else a 500 whose sentence says nothing of the database.
func (e *Engine) Refused(err error) error { return err }
