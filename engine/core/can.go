package core

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// A row's _can: what the person may do to that row now, as the engine
// decides each when it is asked to. Every row an answer carries (a list's,
// a get's, an expanded row, a view's or a report's whole rows, the row a
// step or an action answers) has it under CanKey, so a screen offers only
// what would be taken:
//
//   - update, delete: an update (delete) grant of one of the person's
//     roles holds for the row (writeGrants, what Update and Delete check);
//   - transitions: each "<flow>.<step>" the person would be let take, given
//     nothing: the terms are picked as Transition picks them (the first of
//     the step's roles through which they see the row), its `from` holds
//     the row's state and its `when` holds with no input (stepHolds);
//   - actions: each action they may take on it (actsOn, as Action decides)
//     whose `when` holds of the row now.
//
// A step and an action are taken on a row found as Get finds it (seen
// through one of the person's roles: Find), so a row they may list and
// change but not get (a shopkeeper's inactive product) offers neither.
//
// A step that asks for input (a reason) is offered, and still checks it.
// _can is left out where the person is no one in particular (anyone, or
// the engine itself) and where the collection has no write, step or action
// for any role of theirs.
//
// It reads nothing a row at a time: the grants and conditions it runs are
// the rows' own columns (refs compare by their key), and the rows of the
// refs they read a field of (shop.open_now) are read ahead, one read a ref
// field for the whole answer, into the transaction's cache of refs.

// CanKey is the key of a row's RowCan in an answer (added, additive).
const CanKey = "_can"

// RowCan is what the person may do to one row now (added, additive).
type RowCan struct {
	Update      bool     `json:"update"`
	Delete      bool     `json:"delete"`
	Transitions []string `json:"transitions"` // "<flow>.<step>", in the file's order
	Actions     []string `json:"actions"`     // in the file's order
}

// canPlan is what me's _can on c's rows runs: nil where it carries none.
type canPlan struct {
	update, delete bool // some role of me has the grant
	steps          []canStep
	actions        []*spec.Action
	reads          []*spec.Field // ref fields whose rows the conditions read a field of
}

type canStep struct {
	key string // "<flow>.<step>"
	fl  *spec.Flow
	t   *spec.Transition
	ts  []*stepTerms
}

// canPlanOf is me's plan on c, nil where no row of c gets a _can.
func (e *Engine) canPlanOf(me Me, c *spec.Collection) *canPlan {
	if me.Has("system") || !hasRealRole(me) {
		return nil
	}
	p := &canPlan{}
	var srcs []string
	grantSrcs := func(gs spec.Grants) {
		for _, r := range me.Roles {
			if g := gs[r]; g != nil && g.Where != "" {
				srcs = append(srcs, g.Where)
			}
		}
	}
	if c.Access.Via == "" {
		for _, r := range me.Roles {
			if c.Access.Update[r] != nil {
				p.update = true
			}
			if c.Access.Delete[r] != nil {
				p.delete = true
			}
		}
		if p.update {
			grantSrcs(c.Access.Update)
		}
		if p.delete {
			grantSrcs(c.Access.Delete)
		}
	}
	for _, fl := range c.Flows {
		for _, t := range fl.Transitions {
			ts := stepTermsOf(t)
			if len(stepRoles(ts, me)) == 0 {
				continue
			}
			p.steps = append(p.steps, canStep{key: fl.Name + "." + t.Name, fl: fl, t: t, ts: ts})
			for _, tm := range ts {
				if tm.When != "" {
					srcs = append(srcs, tm.When)
				}
			}
		}
	}
	for _, a := range c.Actions {
		if len(actionRoles(a, me)) > 0 {
			p.actions = append(p.actions, a)
			if a.When != "" {
				srcs = append(srcs, a.When)
			}
		}
	}
	if !p.update && !p.delete && len(p.steps) == 0 && len(p.actions) == 0 {
		return nil
	}
	if len(p.steps) > 0 || (len(p.actions) > 0 && len(c.Access.Update) == 0) {
		grantSrcs(c.Access.Get) // the role a step or an action is taken through sees the row
	}
	if len(p.actions) > 0 && len(c.Access.Update) > 0 {
		grantSrcs(c.Access.Update)
	}
	p.reads = selectedRefs(c, srcs)
	if c.Access.Via != "" {
		if f := c.Field(c.Access.Via); f != nil && !fieldIn(p.reads, f) {
			p.reads = append(p.reads, f) // a via row is seen through its parent
		}
	}
	return p
}

// hasRealRole says whether me is someone in particular: a role beside
// anyone (signed in, or the admin PIN's staff).
func hasRealRole(me Me) bool {
	for _, r := range me.Roles {
		if r != "anyone" {
			return true
		}
	}
	return false
}

func fieldIn(fs []*spec.Field, f *spec.Field) bool {
	for _, x := range fs {
		if x == f {
			return true
		}
	}
	return false
}

// selectedRefs are the ref fields of c that srcs read a field of
// (shop.open_now, category.id), and through c's computed values that srcs
// name, in c's order.
func selectedRefs(c *spec.Collection, srcs []string) []*spec.Field {
	sel := map[string]bool{}
	seen := map[string]bool{}
	var walk func(src string)
	walk = func(src string) {
		if seen[src] {
			return
		}
		seen[src] = true
		info := exprInfo(src)
		if info == nil {
			return
		}
		for id := range info.selects {
			sel[id] = true
		}
		for _, cv := range c.Computed {
			if info.idents[cv.Name] {
				walk(cv.Expr)
			}
		}
	}
	for _, s := range srcs {
		walk(s)
	}
	var out []*spec.Field
	for _, f := range c.Fields {
		if f.Type == spec.TypeRef && sel[f.Name] && f.To != "" {
			out = append(out, f)
		}
	}
	return out
}

// putCan puts each row's _can into its record, where me's plan on c gives
// one.
func (e *Engine) putCan(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, rows []store.Row, out []Record) error {
	p := e.canPlanOf(me, c)
	if p == nil || len(rows) == 0 {
		return nil
	}
	if err := e.readRefsIntoCache(ctx, tx, rows, p.reads); err != nil {
		return err
	}
	at := e.flNow()
	for i, r := range rows {
		can, err := e.rowCan(ctx, tx, me, c, p, r, at)
		if err != nil {
			return err
		}
		out[i][CanKey] = can
	}
	return nil
}

// rowCan is one row's _can under p.
func (e *Engine) rowCan(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, p *canPlan, row store.Row, at time.Time) (RowCan, error) {
	can := RowCan{Transitions: []string{}, Actions: []string{}}
	if p.update {
		gs, _, err := e.writeGrants(ctx, tx, me, c, opUpdate, row)
		if err != nil {
			return can, err
		}
		can.Update = len(gs) > 0
	}
	if p.delete {
		gs, _, err := e.writeGrants(ctx, tx, me, c, opDelete, row)
		if err != nil {
			return can, err
		}
		can.Delete = len(gs) > 0
	}
	// how me sees the row, once a set of roles: steps share their roles
	seen := map[string][2]any{}
	see := func(roles []string) (string, bool, error) {
		k := strings.Join(roles, "\x00")
		if v, ok := seen[k]; ok {
			return v[0].(string), v[1].(bool), nil
		}
		role, ok, err := e.SeeAs(ctx, tx, me, c, row, roles)
		if err != nil {
			return "", false, err
		}
		seen[k] = [2]any{role, ok}
		return role, ok, nil
	}
	if len(p.steps)+len(p.actions) == 0 {
		return can, nil
	}
	// A step and an action first find the row as Get does (Find: seen
	// through one of me's roles): a row listed but not got (a shopkeeper's
	// inactive product) takes neither, though its update grant holds.
	if _, ok, err := see(nil); err != nil || !ok {
		return can, err
	}
	for _, st := range p.steps {
		tm, role, err := e.pickStepTermsSeen(me, st.ts, see)
		if err != nil {
			var r *Refusal
			if errors.As(err, &r) {
				continue // not theirs on this row
			}
			return can, err
		}
		ok, err := e.stepHolds(ctx, tx, stepOf{me: me, role: role, c: c, fl: st.fl, t: st.t, tm: tm, at: at}, row, Record{})
		if err != nil {
			return can, err
		}
		if ok {
			can.Transitions = append(can.Transitions, st.key)
		}
	}
	for _, a := range p.actions {
		ok, err := e.actsOn(ctx, tx, me, c, row, actionRoles(a, me))
		if err != nil {
			return can, err
		}
		if ok {
			// and its when holds of the row now, as Action decides
			if ok, err = e.actionHolds(ctx, tx, me, c, a, row); err != nil {
				return can, err
			}
		}
		if ok {
			can.Actions = append(can.Actions, a.Name)
		}
	}
	return can, nil
}
