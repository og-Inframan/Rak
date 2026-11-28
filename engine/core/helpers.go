package core

import (
	"context"
	"errors"
	"log/slog"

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
//
// Beside those: `record` (the row as a map), `id`, `created_at`,
// `updated_at`, each flow and `<flow>_since`, checkout totals, and the
// collections that refer to the row by their names (an order's
// `order_items`), each a list of maps read on first use. A ref's Field
// reads the row it points to, computed values and refs included, at most
// four refs deep. Layer more names over it with expr.Layered.
func (e *Engine) Scope(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row, input Record) expr.Scope {
	return e.newScope(ctx, tx, me, coll, row, input, refDepth)
}

// Find is the row of coll named by idOrKey: its id, its single-field key,
// or the By field of a grant the person holds. A row they may not get is
// ErrNotFound's refusal (404), never a 403.
//
// A By value is also tried upper- and lower-cased (an order's ad-1001); a
// singleton's one row is found by any name.
func (e *Engine) Find(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, idOrKey string) (store.Row, error) {
	return e.find(ctx, tx, me, coll, idOrKey)
}

// SeeAs is the first of me's roles, in the order roles lists them (all of
// me's roles when roles is nil), whose Get grant on coll holds for row:
// the role a person acts through on that row. ok is false when none does.
//
// "system" sees every row. A via collection's row is seen through its
// parent. An owned collection's row is seen through a signed-in role only
// by its owner.
func (e *Engine) SeeAs(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row, roles []string) (role string, ok bool, err error) {
	return e.seeAs(ctx, tx, me, coll, row, roles)
}

// CheckInput checks and normalizes in against fields (a collection's, an
// action's or a transition's input): types, required, bounds, patterns,
// normalize, enums, refs (by id, key or By), defaults where not sent. It
// answers the values to store, or the first field's Refusal (400, Field set).
//
// With create, every field gets a value: what was sent, else (for a
// collection's own fields) what the engine sets (a sequence, random
// digits, the owner), a slug made from its From, the default, or its
// empty value ("" for text, 0, false, nil for a ref, a timestamp and an
// optional number). Without, only what was sent is answered (an update).
// Fields of in that fields does not name are left out.
func (e *Engine) CheckInput(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, fields []*spec.Field, in Record, create bool) (store.Row, error) {
	return e.checkInput(ctx, tx, me, coll, fields, in, create)
}

// Assign works out each assignment against scope (a literal, or an
// expression where IsExpr) and answers the values to store.
//
// Each value is stored as its field's type (a Ref as its key, `now` as its
// moment, money rounded to paise); a name that is not a field of coll (a
// flow, a total) is stored as it came. Assignments are worked out in
// order, each against the scope as given (not the ones before it).
func (e *Engine) Assign(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, assigns []*spec.Assign, scope expr.Scope) (store.Row, error) {
	out := store.Row{}
	for _, a := range assigns {
		var v any = a.Value.Literal
		if a.Value.IsExpr() {
			var err error
			v, err = e.Expr.Value(exprSource(a.Value.Expr), scope)
			if err != nil {
				return nil, err
			}
		}
		var f *spec.Field
		if coll != nil {
			f = coll.Field(a.Field)
		}
		if f == nil {
			if r, ok := v.(expr.Ref); ok {
				v = r.Key()
			}
			if t, ok := toTime(v); ok {
				if _, isMap := v.(map[string]any); isMap {
					v = t
				}
			}
			out[a.Field] = v
			continue
		}
		out[a.Field] = coerce(f, v)
	}
	return out, nil
}

// Save writes set onto row (an update) after the collection's rules,
// keep_when, unique and one_per_owner, and answers the row as stored.
//
// A field emptied by its keep_when is written too. A one_per_owner flag
// set takes it from the owner's other rows; a flag unset on the row that
// has it stays (another row takes it by being set).
func (e *Engine) Save(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row, set store.Row) (store.Row, error) {
	return e.save(ctx, tx, me, coll, row, set)
}

// Answer is row as the person is answered it: hidden fields left out,
// computed values added, Access.Expand read in (each under its own access),
// and what the person may do to it now as its CanKey (RowCan, can.go).
//
// Hidden: a profile's `user`, and a random_digits field (a delivery code)
// to anyone but the person the row's profile ref names. An expanded ref
// is put in place of its key as the row it points to, where the person
// may get it; an expanded collection is a list under its name.
func (e *Engine) Answer(ctx context.Context, tx store.Tx, me Me, coll *spec.Collection, row store.Row) (Record, error) {
	return e.answer(ctx, tx, me, coll, row)
}

// Refused is the refusal of a store or expression error: ErrNotFound a
// 404, a UniqueError the field's unique message (409), a *Refusal itself,
// anything else a 500 whose sentence says nothing of the database.
func (e *Engine) Refused(err error) error {
	if err == nil {
		return nil
	}
	var r *Refusal
	if errors.As(err, &r) {
		return r
	}
	var u *store.UniqueError
	if errors.As(err, &u) {
		if c := e.App.Collection(u.Collection); c != nil {
			return uniqueRefusal(c, u.Field)
		}
		return Refuse(409, CodeConflict, "That "+lower(u.Field)+" is taken.")
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errNotFound()
	case errors.Is(err, store.ErrRefused):
		return Refuse(409, CodeConflict, "That cannot be done: it names a row that is not there, or one that others still name.")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	e.logf(slog.LevelError, "request failed", "error", err)
	return Refuse(500, "internal", "Something went wrong. Please try again.")
}

// Order is a list's order keys ("-created_at", "position") as the store
// reads them. An order by id is creation order (ids are uuids): it reads
// as created_at, then id; no keys is creation order. A key that is no
// column is an error. (Added for the reads agent; additive.)
func (e *Engine) Order(coll *spec.Collection, keys []string) ([]store.Order, error) {
	return e.orderOf(coll, keys)
}
