package core

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Creates: the rows an action or a flow's step makes in other collections
// (`create`), in order, after its checks and before its `set`, in its
// transaction. Each is made as any create makes a row (its fields checked
// and normalized, defaults, a slug from a field, sequences, random digits,
// the user and owner fields as the person taking the step, flows' first
// states and history, keep_when, rules, uniques, limits), whatever the
// person's own access to its collection: the step is theirs to take, and
// what it makes is its own. A refusal of a row made refuses the step,
// with the row's status and sentence, and nothing of it is kept.
//
// `created.<name>` is each row made, as a ref to it (empty where its
// `when` did not hold), in the step's `set` and the creates after it.

// createdName is what a step's set reads the rows it made by.
const createdName = "created"

// makeCreates makes each of cs whose when holds in s, as me, and answers
// created: each create's name to a ref to its row, nil where its when did
// not hold.
func (e *Engine) makeCreates(ctx context.Context, tx store.Tx, me Me, cs []*spec.Create, s expr.Scope) (map[string]any, error) {
	created := map[string]any{}
	for _, x := range cs {
		created[x.Name] = nil
	}
	maker := makerOf(me)
	for _, x := range cs {
		into := e.App.Collection(x.Into)
		if into == nil {
			return nil, fmt.Errorf("core: a create into %q, which is no collection", x.Into)
		}
		sc := withCreated(created, s)
		if x.When != "" {
			ok, err := e.Expr.Bool(x.When, sc)
			if err != nil {
				e.logf(slog.LevelWarn, "a create's when failed to run", "create", x.Name, "when", x.When, "error", err)
				ok = false
			}
			if !ok {
				continue
			}
		}
		in := Record{}
		if len(x.Set) > 0 {
			vals, err := e.Assign(ctx, tx, me, into, x.Set, sc)
			if err != nil {
				return nil, err
			}
			for k, v := range vals {
				in[k] = v
			}
		}
		row, err := e.create(ctx, tx, maker, into, in, false)
		if err != nil {
			return nil, err
		}
		key, _ := toString(storedKey(into, row))
		created[x.Name] = &refValue{e: e, ctx: ctx, tx: tx, me: me, to: into, key: key, depth: refDepth}
	}
	return created, nil
}

// withCreated is s with `created` laid over it.
func withCreated(created map[string]any, s expr.Scope) expr.Scope {
	return expr.Layered{expr.Map{createdName: created}, s}
}

// makerOf is me making a step's rows: themselves (the rows' user and owner
// fields are theirs), with the engine's access, as the step is theirs.
func makerOf(me Me) Me {
	m := me
	m.Roles = append(append([]string{}, me.Roles...), "system")
	return m
}
