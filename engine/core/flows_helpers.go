package core

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Small helpers of the flows agent's files (flows, actions, checkout,
// timers). Owner: the flows agent. Nothing here is a copy of a shared
// helper (helpers.go): these are what only flows, actions and checkout
// need.

// The sentences the engine says itself, where the app.yaml gives none.
const (
	msgNotAllowed   = "You may not do that."
	msgNotPossible  = "That is not possible now."
	msgSignInToBuy  = "Sign in to place an order."
	msgBadLine      = "Your cart has an item that is not valid."
	msgUnavailable  = "An item in your cart is no longer available."
	msgChooseFirst  = "Choose a %s first."
	maxEffectNested = 8 // a state's effects moving flows that move flows: no deeper than this
)

// noSuch is the 404 of a collection, flow, transition, action or checkout
// the app does not have.
func noSuch(what string) *Refusal {
	return Refuse(404, CodeNotFound, "There is no "+what+".")
}

// forbidden is the 403 of a person with none of the roles a step names.
func forbidden(msg string) *Refusal { return Refuse(403, CodeForbidden, msg) }

// conflict is a 409: not possible now, in the app's words.
func conflict(msg string) *Refusal { return Refuse(409, CodeConflict, msg) }

// invalid is a 400 about field.
func invalid(field, msg string) *Refusal {
	r := Refuse(400, CodeInvalid, msg)
	r.Field = field
	return r
}

// now is the engine's time.
func (e *Engine) now() time.Time {
	if e.Clock != nil {
		return e.Clock().UTC()
	}
	return time.Now().UTC()
}

// collection is the collection of that name, or the 404 that says there is
// none.
func (e *Engine) collection(name string) (*spec.Collection, error) {
	c := e.App.Collection(name)
	if c == nil {
		return nil, noSuch(name)
	}
	return c, nil
}

// refValueOf is what a ref to row holds: its single-field key where the
// collection has one, else its id.
func refValueOf(c *spec.Collection, row store.Row) any {
	if len(c.Key) == 1 {
		if v, ok := row[c.Key[0]]; ok && v != nil && v != "" {
			return v
		}
	}
	return row["id"]
}

// target is the row a ref of `to` holding v points to: by its key where to
// has a single-field key, else by its id. ErrNotFound where there is none.
func target(ctx context.Context, tx store.Tx, to *spec.Collection, v any) (store.Row, error) {
	s := asString(v)
	if s == "" {
		return nil, store.ErrNotFound
	}
	if len(to.Key) == 1 {
		if r, err := tx.GetBy(ctx, to.Name, to.Key[0], v); err == nil {
			return r, nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	return tx.Get(ctx, to.Name, s)
}

// asString is v as text: a string, a ref's key, a number printed; "" for nil.
func asString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case expr.Ref:
		return x.Key()
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// asInt is v as a whole number: false for nil, a fraction or not a number.
func asInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case int32:
		return int64(x), true
	case uint64:
		if x > math.MaxInt64 {
			return 0, false
		}
		return int64(x), true
	case float64:
		if x != math.Trunc(x) || math.IsInf(x, 0) || math.IsNaN(x) || math.Abs(x) > 1<<53 {
			return 0, false
		}
		return int64(x), true
	case interface{ Int64() (int64, error) }: // json.Number
		n, err := x.Int64()
		return n, err == nil
	}
	return 0, false
}

// asFloat is v as a number: false for nil or not a number.
func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case interface{ Float64() (float64, error) }: // json.Number
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

// money is rupees rounded to paise.
func money(f float64) float64 { return math.Round(f*100) / 100 }

// isEmpty is a value a person did not give: nil or "".
func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case expr.Ref:
		return x == nil || x.Key() == ""
	}
	return false
}

// textual says a field's empty value is "", not nil.
func textual(f *spec.Field) bool {
	switch f.Type {
	case spec.TypeText, spec.TypeSlug, spec.TypePhone, spec.TypeEmail, spec.TypeUPIID,
		spec.TypeTimeOfDay, spec.TypeEnum, spec.TypePhoto, spec.TypeSequence, spec.TypeRandomDigits:
		return true
	}
	return false
}

// emptyOf is the value a field holds when nothing was given: "" for text,
// 0 for a number that is not optional, false for a bool, nil otherwise.
func emptyOf(f *spec.Field) any {
	switch {
	case textual(f):
		return ""
	case f.Type == spec.TypeInt && !f.Optional:
		return int64(0)
	case f.Type == spec.TypeMoney && !f.Optional:
		return float64(0)
	case f.Type == spec.TypeBool:
		return false
	}
	return nil
}

// fillEmpty gives each of fields that row lacks its empty value, so an
// expression reads input.utr as "" when none was sent.
func fillEmpty(row store.Row, fields []*spec.Field) store.Row {
	if row == nil {
		row = store.Row{}
	}
	for _, f := range fields {
		if _, ok := row[f.Name]; !ok {
			row[f.Name] = emptyOf(f)
		}
	}
	return row
}

// stored is a value as a field of type f keeps it: `now` (a map with "at")
// in a timestamp is its moment; a ref's key; money to paise.
func stored(f *spec.Field, v any) any {
	if m, ok := v.(map[string]any); ok {
		if at, ok := m["at"].(time.Time); ok {
			return at.UTC()
		}
	}
	if r, ok := v.(expr.Ref); ok {
		if r == nil {
			return nil
		}
		return r.Key()
	}
	if f != nil && f.Type == spec.TypeMoney {
		if x, ok := asFloat(v); ok {
			return money(x)
		}
	}
	if f != nil && f.Type == spec.TypeInt {
		if x, ok := asInt(v); ok {
			return x
		}
	}
	if t, ok := v.(time.Time); ok {
		return t.UTC()
	}
	return v
}

// storedRow is set with each value as its field keeps it.
func storedRow(c *spec.Collection, set store.Row) store.Row {
	for k, v := range set {
		set[k] = stored(c.Field(k), v)
	}
	return set
}

// layer is scope with names laid over it (lines, items, now as at a time).
func layer(names map[string]any, scope expr.Scope) expr.Scope {
	return expr.Layered{expr.Map(names), scope}
}

// hasRole says whether roles names role.
func hasRole(roles []string, role string) bool {
	for _, r := range roles {
		if r == role {
			return true
		}
	}
	return false
}

// grantHolds says whether the grant g (nil or no Where: all of it) holds
// for row, as me.
func (e *Engine) grantHolds(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, row store.Row, g *spec.Grant) (bool, error) {
	if g == nil || strings.TrimSpace(g.Where) == "" {
		return true, nil
	}
	return e.Expr.Bool(g.Where, e.Scope(ctx, tx, me, c, row, nil))
}
