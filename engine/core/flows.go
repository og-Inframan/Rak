package core

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Flows: a state machine on a field of a row, named as the flow. Owner: the
// flows agent.
//
// A step (Transition) finds the row, picks the terms the person acts under
// (the first of the transition's roles, in file order, through which they
// see the row: a shopkeeper who is also a customer cancels as the shop),
// checks `from` and `when` (the app's refusal, 409, its {pieces} read
// from the row), checks `input` and then `checks` (a 400 with the check's
// message), makes the rows it makes in other collections (`create`,
// creates.go), works out `set`, writes the new state and `<flow>_since`, a history row,
// and then what entering the state does: stock given back, another flow
// moved as the system. All of it in one transaction.

// stepTerms are a transition's terms for some of its roles, with what they
// leave out taken from the transition itself.
type stepTerms struct {
	Roles   []string
	From    []string
	When    string
	Refused string
	Input   []*spec.Field
	Set     []*spec.Assign
	After   string
	Checks  []*spec.Rule
	Creates []*spec.Create
}

// stepTermsOf is t's terms in file order: one for a `by` list, else one per
// entry of the `by` map.
func stepTermsOf(t *spec.Transition) []*stepTerms {
	base := &stepTerms{Roles: t.By, From: t.From, When: t.When, Refused: t.Refused, Input: t.Input, Set: t.Set, After: t.After, Checks: t.Checks, Creates: t.Creates}
	if len(t.Terms) == 0 {
		return []*stepTerms{base}
	}
	out := make([]*stepTerms, 0, len(t.Terms))
	for _, x := range t.Terms {
		tm := &stepTerms{Roles: x.Roles, From: x.From, When: x.When, Refused: x.Refused, Input: x.Input, Set: x.Set, After: x.After, Checks: x.Checks, Creates: x.Creates}
		if tm.From == nil {
			tm.From = base.From
		}
		if tm.When == "" {
			tm.When = base.When
		}
		if tm.Refused == "" {
			tm.Refused = base.Refused
		}
		if tm.Input == nil {
			tm.Input = base.Input
		}
		if tm.Set == nil {
			tm.Set = base.Set
		}
		if tm.Checks == nil {
			tm.Checks = base.Checks
		}
		if tm.Creates == nil {
			tm.Creates = base.Creates
		}
		out = append(out, tm)
	}
	return out
}

// stepRoles is the roles of ts that me has, in file order, once each. The
// system is never a person's role.
func stepRoles(ts []*stepTerms, me Me) []string {
	var out []string
	for _, tm := range ts {
		for _, r := range tm.Roles {
			if r == "system" || !me.Has(r) || flHas(out, r) {
				continue
			}
			out = append(out, r)
		}
	}
	return out
}

// stepTermsFor is the first of ts that names role.
func stepTermsFor(ts []*stepTerms, role string) *stepTerms {
	for _, tm := range ts {
		if flHas(tm.Roles, role) {
			return tm
		}
	}
	return nil
}

// pickStepTerms is the terms me acts under on row, and the role it is through:
// the system's own terms for the system, else the first of the
// transition's roles me has, in file order, through which me sees row.
// None that sees it is the 404 of a row not theirs.
func (e *Engine) pickStepTerms(ctx context.Context, tx store.Tx, me Me, c *spec.Collection, row store.Row, ts []*stepTerms) (*stepTerms, string, error) {
	return e.pickStepTermsSeen(me, ts, func(roles []string) (string, bool, error) {
		return e.SeeAs(ctx, tx, me, c, row, roles)
	})
}

// pickStepTermsSeen is pickStepTerms with how the row is seen given: see
// answers SeeAs for roles (a row's _can asks it once a set of roles).
func (e *Engine) pickStepTermsSeen(me Me, ts []*stepTerms, see func(roles []string) (string, bool, error)) (*stepTerms, string, error) {
	if me.Has("system") {
		if tm := stepTermsFor(ts, "system"); tm != nil {
			return tm, "system", nil
		}
		return nil, "", flForbidden(flMsgNotAllowed)
	}
	roles := stepRoles(ts, me)
	if len(roles) == 0 {
		return nil, "", flForbidden(flMsgNotAllowed)
	}
	role, ok, err := see(roles)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", e.Refused(store.ErrNotFound)
	}
	tm := stepTermsFor(ts, role)
	if tm == nil {
		return nil, "", flForbidden(flMsgNotAllowed)
	}
	return tm, role, nil
}

// flTransition is the transition of that name in fl, nil for none.
func flTransition(fl *spec.Flow, name string) *spec.Transition {
	for _, t := range fl.Transitions {
		if t.Name == name {
			return t
		}
	}
	return nil
}

// Transition takes the step transition of flow on the row of coll named by
// idOrKey, as me, given in.
func (e *Engine) Transition(ctx context.Context, me Me, coll, idOrKey, flow, transition string, in Record) (Record, error) {
	c, err := e.flColl(coll)
	if err != nil {
		return nil, err
	}
	fl := c.Flow(flow)
	if fl == nil {
		return nil, flNoSuch(flow)
	}
	t := flTransition(fl, transition)
	if t == nil {
		return nil, flNoSuch(transition)
	}
	ts := stepTermsOf(t)
	if !me.Has("system") && len(stepRoles(ts, me)) == 0 {
		return nil, flForbidden(flMsgNotAllowed)
	}
	if in == nil {
		in = Record{}
	}
	if refundStep(c, fl, t) && !me.Has("system") {
		// The pay's refund: the row's online payment refunded first
		// (payments.go), then the step taken as any is.
		if err := e.refundFirst(ctx, me, c, fl, t, idOrKey, in); err != nil {
			return nil, e.Refused(err)
		}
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
		tm, role, err := e.pickStepTerms(ctx, tx, me, c, row, ts)
		if err != nil {
			return err
		}
		saved, err := e.takeStep(ctx, tx, stepOf{me: me, role: role, c: c, fl: fl, t: t, tm: tm, at: e.flNow()}, row, in)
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

// flLockRow locks row for the transaction and reads it again, as it is now.
func flLockRow(ctx context.Context, tx store.Tx, c *spec.Collection, row store.Row) (store.Row, error) {
	id := flString(row["id"])
	if err := tx.Lock(ctx, c.Name, []string{id}); err != nil {
		return nil, err
	}
	return tx.Get(ctx, c.Name, id)
}

// stepOf is one step being taken: who, through which role, which
// transition under which terms, and at what time. over is laid over every
// scope the step reads (`now` as at a timer's time); depth is how deep in
// a state's effects it is.
type stepOf struct {
	me    Me
	role  string
	c     *spec.Collection
	fl    *spec.Flow
	t     *spec.Transition
	tm    *stepTerms
	at    time.Time
	over  map[string]any
	depth int
}

func (s stepOf) refused() string {
	return flFirst(s.tm.Refused, s.fl.Refused, flMsgNotPossible)
}

// stepScope is row as the step's expressions read it.
func (e *Engine) stepScope(ctx context.Context, tx store.Tx, s stepOf, row store.Row, input Record) expr.Scope {
	sc := e.Scope(ctx, tx, s.me, s.c, row, input)
	if s.over != nil {
		sc = flLayer(s.over, sc)
	}
	return sc
}

// takeStep takes s on row (locked, as it is now), given in, inside tx, and
// answers the row as stored after the state's effects.
// stepHolds says whether s may be taken on row now, given in: the row's
// state is one of its terms' `from` (any, where they name none) and their
// `when` holds. A step it does not hold for is refused, in the app's
// sentence (409); a row's _can offers only the steps it holds for, given
// nothing.
func (e *Engine) stepHolds(ctx context.Context, tx store.Tx, s stepOf, row store.Row, in Record) (bool, error) {
	if len(s.tm.From) > 0 && !flHas(s.tm.From, flString(row[s.fl.Name])) {
		return false, nil
	}
	if s.tm.When == "" {
		return true, nil
	}
	return e.Expr.Bool(s.tm.When, e.stepScope(ctx, tx, s, row, in))
}

func (e *Engine) takeStep(ctx context.Context, tx store.Tx, s stepOf, row store.Row, in Record) (store.Row, error) {
	state := flString(row[s.fl.Name])
	ok, err := e.stepHolds(ctx, tx, s, row, in)
	if err != nil {
		return nil, err
	}
	if !ok {
		// The refusal is the row's: its {pieces} read the row as it is.
		return nil, flConflict(e.message(s.refused(), e.stepScope(ctx, tx, s, row, in), flMsgNotPossible))
	}
	input := Record{}
	if len(s.tm.Input) > 0 {
		checked, err := e.CheckInput(ctx, tx, s.me, s.c, s.tm.Input, in, true)
		if err != nil {
			return nil, e.fieldSentence(err, s.tm.Input, e.stepScope(ctx, tx, s, row, in))
		}
		input = Record(flFill(checked, s.tm.Input))
	}
	if len(s.tm.Checks) > 0 {
		where := "collections." + s.c.Name + ".flows." + s.fl.Name + ".transitions." + s.t.Name
		if err := e.runChecks(where, s.tm.Checks, e.stepScope(ctx, tx, s, row, input)); err != nil {
			return nil, err
		}
	}
	scope := e.stepScope(ctx, tx, s, row, input)
	if len(s.tm.Creates) > 0 {
		created, err := e.makeCreates(ctx, tx, s.me, s.tm.Creates, scope)
		if err != nil {
			return nil, err
		}
		scope = withCreated(created, scope)
	}
	set := store.Row{}
	if len(s.tm.Set) > 0 {
		vals, err := e.Assign(ctx, tx, s.me, s.c, s.tm.Set, scope)
		if err != nil {
			return nil, err
		}
		for k, v := range vals {
			set[k] = v
		}
	}
	set = flStoredRow(s.c, set)
	set[s.fl.Name] = s.t.To
	entered := state != s.t.To
	if entered {
		set[s.fl.Name+"_since"] = s.at
	}
	saved, err := e.Save(ctx, tx, s.me, s.c, row, set)
	if err != nil {
		return nil, err
	}
	if s.fl.History != "" {
		if err := e.writeHistory(ctx, tx, s.c, saved, s.fl, s.t.To, s.me, s.role, s.at, s.depth); err != nil {
			return nil, err
		}
	}
	if !entered {
		return saved, nil
	}
	return e.enterState(ctx, tx, s, saved)
}

// enterState does what entering s's state does, in order, and answers the
// row as it is after.
func (e *Engine) enterState(ctx context.Context, tx store.Tx, s stepOf, row store.Row) (store.Row, error) {
	effects := s.fl.OnEnter[s.t.To]
	if len(effects) == 0 {
		return row, nil
	}
	id := flString(row["id"])
	for _, ef := range effects {
		if ef.ReleaseStock {
			if err := e.releaseStock(ctx, tx, s.c, row); err != nil {
				return nil, err
			}
		}
		if ef.Transition != nil {
			if _, err := e.effectStep(ctx, tx, s, row, ef.Transition); err != nil {
				return nil, err
			}
		}
		var err error
		if row, err = tx.Get(ctx, s.c.Name, id); err != nil {
			return nil, err
		}
	}
	return row, nil
}

// effectStep moves another flow of row as the system, where x.When holds
// and one of that flow's system transitions goes to x.To from where it is
// (its `from` and `when` holding). Where none does, nothing moves.
func (e *Engine) effectStep(ctx context.Context, tx store.Tx, s stepOf, row store.Row, x *spec.EffectTransition) (store.Row, error) {
	if s.depth >= flMaxEffectDepth {
		return nil, fmt.Errorf("core: the effects of %s.%s move flows more than %d deep", s.c.Name, s.fl.Name, flMaxEffectDepth)
	}
	tf := s.c.Flow(x.Flow)
	if tf == nil {
		return nil, fmt.Errorf("core: %s has no flow %q (an effect of %s)", s.c.Name, x.Flow, s.fl.Name)
	}
	sys := stepOf{me: System, role: "system", c: s.c, fl: tf, at: s.at, over: s.over, depth: s.depth + 1}
	if x.When != "" {
		ok, err := e.Expr.Bool(x.When, e.stepScope(ctx, tx, sys, row, Record{}))
		if err != nil || !ok {
			return row, err
		}
	}
	for _, t := range tf.Transitions {
		if t.To != x.To {
			continue
		}
		for _, tm := range stepTermsOf(t) {
			if !flHas(tm.Roles, "system") || tm.After != "" {
				continue // a timer's terms are the timer's
			}
			sys.t, sys.tm = t, tm
			ok, err := e.stepHolds(ctx, tx, sys, row, Record{})
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			return e.takeStep(ctx, tx, sys, row, Record{})
		}
	}
	return row, nil
}

// flHistoryRef is the field of the history collection h that refers to c.
func flHistoryRef(h, c *spec.Collection) string {
	for _, f := range h.Fields {
		if f.Type == spec.TypeRef && f.To == c.Name {
			return f.Name
		}
	}
	return ""
}

// writeHistory is a history row of a step of fl into state: a ref to row,
// `status`, `at`, and who, where the collection has the fields (`flow` the
// flow's name, `by` the role acted through, `by_user` and `by_name` the
// person). nth is how deep in a step's effects it is written, so a step's
// row and its effect's keep their order.
func (e *Engine) writeHistory(ctx context.Context, tx store.Tx, c *spec.Collection, row store.Row, fl *spec.Flow, state string, me Me, role string, at time.Time, nth int) error {
	h := e.App.Collection(fl.History)
	if h == nil {
		return fmt.Errorf("core: the history of %s.%s, %q, is not a collection", c.Name, fl.Name, fl.History)
	}
	ref := flHistoryRef(h, c)
	if ref == "" {
		return fmt.Errorf("core: the history %s has no ref to %s", h.Name, c.Name)
	}
	r := store.Row{ref: flRefValue(c, row), "created_at": flStamp(tx, nth)}
	put := func(field string, v any) {
		if h.Field(field) != nil {
			r[field] = v
		}
	}
	put("status", state)
	put("at", at)
	put("flow", fl.Name)
	put("by", role)
	put("by_user", me.User.ID)
	put("by_name", me.User.Name)
	r = flFill(r, h.Fields)
	_, err := tx.Insert(ctx, h.Name, r)
	return err
}

// flEmptyRefIn says whether src reads a field of a ref of row that is empty
// (`address.house_street` of a pickup order): the copy of an empty ref is
// empty.
func flEmptyRefIn(c *spec.Collection, row store.Row, src string) bool {
	for _, f := range c.Fields {
		if f.Type != spec.TypeRef || !flEmpty(row[f.Name]) {
			continue
		}
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(f.Name) + `\s*\.`).MatchString(src) {
			return true
		}
	}
	return false
}
