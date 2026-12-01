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
	flMsgNotAllowed  = "You may not do that."
	flMsgNotPossible = "That is not possible now."
	flMsgSignIn      = "Sign in to place an order."
	flMsgBadLine     = "Your cart has an item that is not valid."
	flMsgUnavailable = "An item in your cart is no longer available."
	flMsgChooseFirst = "Choose a %s first."
	flMaxEffectDepth = 8 // a state's effects moving flows that move flows: no deeper than this
)

// flNoSuch is the 404 of a collection, flow, transition, action or checkout
// the app does not have.
func flNoSuch(what string) *Refusal {
	return Refuse(404, CodeNotFound, "There is no "+what+".")
}

// flForbidden is the 403 of a person with none of the roles a step names.
func flForbidden(msg string) *Refusal { return Refuse(403, CodeForbidden, msg) }

// flConflict is a 409: not possible now, in the app's words.
func flConflict(msg string) *Refusal { return Refuse(409, CodeConflict, msg) }

// flInvalid is a 400 about field.
func flInvalid(field, msg string) *Refusal {
	r := Refuse(400, CodeInvalid, msg)
	r.Field = field
	return r
}

// flNow is the engine's time.
func (e *Engine) flNow() time.Time {
	if e.Clock != nil {
		return e.Clock().UTC()
	}
	return time.Now().UTC()
}

// flColl is the collection of that name, or the 404 that says there is
// none.
func (e *Engine) flColl(name string) (*spec.Collection, error) {
	c := e.App.Collection(name)
	if c == nil {
		return nil, flNoSuch(name)
	}
	return c, nil
}

// flRefValue is what a ref to row holds: its single-field key where the
// collection has one, else its id.
func flRefValue(c *spec.Collection, row store.Row) any {
	if len(c.Key) == 1 {
		if v, ok := row[c.Key[0]]; ok && v != nil && v != "" {
			return v
		}
	}
	return row["id"]
}

// flTarget is the row a ref of `to` holding v points to: by its key where to
// has a single-field key, else by its id. ErrNotFound where there is none.
func flTarget(ctx context.Context, tx store.Tx, to *spec.Collection, v any) (store.Row, error) {
	s := flString(v)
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

// flString is v as text: a string, a ref's key, a number printed; "" for nil.
func flString(v any) string {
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

// flInt is v as a whole number: false for nil, a fraction or not a number.
func flInt(v any) (int64, bool) {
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

// flFloat is v as a number: false for nil or not a number.
func flFloat(v any) (float64, bool) {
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

// flMoney is rupees rounded to paise.
func flMoney(f float64) float64 { return math.Round(f*100) / 100 }

// flEmpty is a value a person did not give: nil or "".
func flEmpty(v any) bool {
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

// flTextual says a field's empty value is "", not nil.
func flTextual(f *spec.Field) bool {
	switch f.Type {
	case spec.TypeText, spec.TypeSlug, spec.TypePhone, spec.TypeEmail, spec.TypeUPIID,
		spec.TypeTimeOfDay, spec.TypeEnum, spec.TypePhoto, spec.TypeSequence, spec.TypeRandomDigits, spec.TypeUser:
		return true
	}
	return false
}

// flEmptyOf is the value a field holds when nothing was given: "" for text,
// 0 for a number that is not optional, false for a bool, nil otherwise.
func flEmptyOf(f *spec.Field) any {
	switch {
	case flTextual(f):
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

// flFill gives each of fields that row lacks its empty value, so an
// expression reads input.utr as "" when none was sent.
func flFill(row store.Row, fields []*spec.Field) store.Row {
	if row == nil {
		row = store.Row{}
	}
	for _, f := range fields {
		if _, ok := row[f.Name]; !ok {
			row[f.Name] = flEmptyOf(f)
		}
	}
	return row
}

// flStored is a value as a field of type f keeps it: `now` (a map with "at")
// in a timestamp is its moment; a ref's key; money to paise.
func flStored(f *spec.Field, v any) any {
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
		if x, ok := flFloat(v); ok {
			return flMoney(x)
		}
	}
	if f != nil && f.Type == spec.TypeInt {
		if x, ok := flInt(v); ok {
			return x
		}
	}
	if t, ok := v.(time.Time); ok {
		return t.UTC()
	}
	return v
}

// flStoredRow is set with each value as its field keeps it.
func flStoredRow(c *spec.Collection, set store.Row) store.Row {
	for k, v := range set {
		set[k] = flStored(c.Field(k), v)
	}
	return set
}

// flStamp is the creation time of the n-th row of a collection written in
// one transaction: the transaction's time, n microseconds on. A store's
// time is the same for every row a transaction writes, and its ids are
// random, so rows written together (an order's lines, a step's history
// and its effect's) would otherwise come back in no order.
func flStamp(tx store.Tx, n int) time.Time {
	return store.Instant(tx.Now()).Add(time.Duration(n) * time.Microsecond)
}

// flLayer is scope with names laid over it (lines, items, now as at a time).
func flLayer(names map[string]any, scope expr.Scope) expr.Scope {
	return expr.Layered{expr.Map(names), scope}
}

// flFirst is the first of ss that is not "".
func flFirst(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// flHas says whether roles names role.
func flHas(roles []string, role string) bool {
	for _, r := range roles {
		if r == role {
			return true
		}
	}
	return false
}

// flGrantHolds says whether the grant g (nil or no Where: all of it) holds
// for row, as me.
func (e *Engine) flGrantHolds(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, row store.Row, g *spec.Grant) (bool, error) {
	if g == nil || strings.TrimSpace(g.Where) == "" {
		return true, nil
	}
	return e.Expr.Bool(g.Where, e.Scope(ctx, tx, me, c, row, nil))
}
