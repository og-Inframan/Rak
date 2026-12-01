package core

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// What an action or a step checks of what it is sent beside its fields'
// own checks, and the sentences an app writes with {expression} pieces in
// them, filled where they are shown.
//
//   - An action's and a transition's `checks` are rules over the row as it
//     is and `input`: the first that does not hold is a 400 with its
//     message, after the input's own checks and before `set` (and so
//     before the collection's rules, which run on the row as it will be).
//   - An update that sends none of the fields the person may change, and
//     an action with `empty_message` sent none of its input, are a 400:
//     the action's sentence, the collection's `empty_message`, else
//     "Nothing to change.".
//   - A field's own sentences (`message`, `required`, `unique`) are filled
//     in the row they are about (a slug's `taken_message` where it is made,
//     prepare.go).

// msgNothingToChange is the engine's sentence for a request that sends
// nothing to change.
const msgNothingToChange = "Nothing to change."

// emptyRefusal is the 400 of a request that sends nothing to change: own
// (an action's sentence), else the collection's, else the engine's, its
// {pieces} filled in s.
func (e *Engine) emptyRefusal(c *spec.Collection, own string, s expr.Scope) *Refusal {
	return Refuse(400, CodeInvalid, e.message(flFirst(own, c.EmptyMessage), s, msgNothingToChange))
}

// sentNone says in sends none of fields: no key naming one holds a value
// (nothing, null and blank text are none).
func sentNone(fields []*spec.Field, in Record) bool {
	for _, f := range fields {
		if v, ok := in[f.Name]; ok && !flEmpty(v) {
			return false
		}
	}
	return true
}

// runChecks checks rs in order in s: the first that does not hold (or
// cannot be worked out) is a 400 with its message, its {pieces} filled.
func (e *Engine) runChecks(where string, rs []*spec.Rule, s expr.Scope) error {
	for i, r := range rs {
		ok, err := e.Expr.Bool(r.Check, s)
		if err != nil {
			// A check that cannot be shown to hold does not hold, as a rule.
			e.logf(slog.LevelWarn, "check failed to run", "at", where+".checks["+strconv.Itoa(i)+"]", "check", r.Check, "error", err)
			ok = false
		}
		if !ok {
			return Refuse(400, CodeInvalid, e.message(r.Message, s, "That is not allowed."))
		}
	}
	return nil
}

// fieldSentence fills the {expression} pieces of err's sentence, in s,
// where err is the refusal of one of fields in that field's own words (its
// message, required or unique): the engine's own sentences
// are left as they are. Anything else is answered as it came.
func (e *Engine) fieldSentence(err error, fields []*spec.Field, s expr.Scope) error {
	var r *Refusal
	if err == nil || !errors.As(err, &r) || r.Field == "" || !strings.Contains(r.Message, "{") {
		return err
	}
	var f *spec.Field
	for _, x := range fields {
		if x != nil && x.Name == r.Field {
			f = x
			break
		}
	}
	if f == nil {
		return err
	}
	switch r.Message {
	case f.Message, f.RequiredMessage, f.UniqueMessage:
	default:
		return err
	}
	out := *r
	out.Message = e.message(r.Message, s, r.Message)
	return &out
}

// rowOver is row with what in sends laid over it (in's keys that are
// fields of c), for a sentence about a request that did not pass its
// checks: the row as the person asked it to be.
func rowOver(c *spec.Collection, row store.Row, in Record) store.Row {
	out := cloneRow(row)
	for k, v := range in {
		if c.Field(k) != nil {
			out[k] = v
		}
	}
	return out
}

// sentenceScope is the scope a field's sentence of c is filled in: the
// row as the request would make it, and in as `input`.
func (e *Engine) sentenceScope(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, row store.Row, in Record) expr.Scope {
	return e.newScope(ctx, tx, me, c, row, in, refDepth)
}
