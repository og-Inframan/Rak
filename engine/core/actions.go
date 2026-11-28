package core

import (
	"context"
	"log/slog"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Actions: a change to a row that is not a flow's step ("bill sent", stock
// moved by a step). Owner: the flows agent.
//
// The person must have one of the action's roles and act through it on the
// row: where the collection says who updates it, through an update grant of
// that role that holds for the row (a shopkeeper moves their own shop's
// stock); where it says nobody does (orders), through a role that sees the
// row. Then its `when` holds of the row as it is (else a 409 with its
// `refused`), a request that sends none of its input is refused where the
// action says so (empty_message), its input is checked, then its checks
// (each a 400 with its message), the rows it makes in other collections
// are made (`create`), and its `set` worked out and saved, in one
// transaction.

// flAction is the action of that name of c, nil for none.
func flAction(c *spec.Collection, name string) *spec.Action {
	for _, a := range c.Actions {
		if a.Name == name {
			return a
		}
	}
	return nil
}

// Action takes action on the row of coll named by idOrKey, as me, given in.
func (e *Engine) Action(ctx context.Context, me Me, coll, idOrKey, action string, in Record) (Record, error) {
	c, err := e.flColl(coll)
	if err != nil {
		return nil, err
	}
	a := flAction(c, action)
	if a == nil {
		return nil, flNoSuch(action)
	}
	roles := actionRoles(a, me)
	if len(roles) == 0 && !me.Has("system") {
		return nil, flForbidden(flMsgNotAllowed)
	}
	if in == nil {
		in = Record{}
	}
	var out Record
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		row, err := e.Find(ctx, tx, me, c, idOrKey)
		if err != nil {
			return err
		}
		if row, err = flLockRow(ctx, tx, c, row); err != nil {
			return err
		}
		if !me.Has("system") {
			ok, err := e.actsOn(ctx, tx, me, c, row, roles)
			if err != nil {
				return err
			}
			if !ok {
				return e.Refused(store.ErrNotFound)
			}
		}
		if ok, err := e.actionHolds(ctx, tx, me, c, a, row); err != nil {
			return err
		} else if !ok {
			// Not possible now: the row's state, in the app's sentence (its
			// {pieces} read the row as it is).
			return flConflict(e.message(a.Refused, e.Scope(ctx, tx, me, c, row, in), flMsgNotPossible))
		}
		if a.Empty && len(a.Input) > 0 && sentNone(a.Input, in) {
			return e.emptyRefusal(c, a.EmptyMessage, e.Scope(ctx, tx, me, c, row, in))
		}
		input := Record{}
		if len(a.Input) > 0 {
			checked, err := e.CheckInput(ctx, tx, me, c, a.Input, in, true)
			if err != nil {
				return e.fieldSentence(err, a.Input, e.Scope(ctx, tx, me, c, row, in))
			}
			input = Record(flFill(checked, a.Input))
		}
		if len(a.Checks) > 0 {
			if err := e.runChecks("collections."+c.Name+".actions."+a.Name, a.Checks, e.Scope(ctx, tx, me, c, row, input)); err != nil {
				return err
			}
		}
		scope := e.Scope(ctx, tx, me, c, row, input)
		if len(a.Creates) > 0 {
			created, err := e.makeCreates(ctx, tx, me, a.Creates, scope)
			if err != nil {
				return err
			}
			scope = withCreated(created, scope)
		}
		set := store.Row{}
		if len(a.Set) > 0 {
			vals, err := e.Assign(ctx, tx, me, c, a.Set, scope)
			if err != nil {
				return err
			}
			for k, v := range vals {
				set[k] = v
			}
		}
		saved, err := e.Save(ctx, tx, me, c, row, flStoredRow(c, set))
		if err != nil {
			return err
		}
		out, err = e.Answer(ctx, tx, me, c, saved)
		return err
	})
	if err != nil {
		return nil, e.Refused(err)
	}
	return out, nil
}

// actionRoles are a's roles me has, in the action's order, once each. The
// system is never a person's role.
func actionRoles(a *spec.Action, me Me) []string {
	var roles []string
	for _, r := range a.By {
		if r != "system" && me.Has(r) && !flHas(roles, r) {
			roles = append(roles, r)
		}
	}
	return roles
}

// actsOn says whether me may act on row through one of roles (in the
// action's order): by an update grant that holds where the collection has
// update grants, else by seeing it.
func (e *Engine) actsOn(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, row store.Row, roles []string) (bool, error) {
	if len(c.Access.Update) == 0 {
		_, ok, err := e.SeeAs(ctx, tx, me, c, row, roles)
		return ok, err
	}
	for _, r := range roles {
		g, ok := c.Access.Update[r]
		if !ok {
			continue
		}
		holds, err := e.flGrantHolds(ctx, tx, me, c, row, g)
		if err != nil {
			return false, err
		}
		if holds {
			return true, nil
		}
	}
	return false, nil
}

// actionHolds says whether a's when holds of row as it is, for me: no
// when holds always; one that cannot be worked out does not hold.
func (e *Engine) actionHolds(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, a *spec.Action, row store.Row) (bool, error) {
	if a.When == "" {
		return true, nil
	}
	ok, err := e.Expr.Bool(a.When, e.Scope(ctx, tx, me, c, row, nil))
	if err != nil {
		e.logf(slog.LevelWarn, "an action's when failed to run", "collection", c.Name, "action", a.Name, "when", a.When, "error", err)
		return false, nil
	}
	return ok, nil
}
