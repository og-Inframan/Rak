package core

import (
	"errors"
	"sync"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"

	"github.com/og-inframan/rak/engine/spec"
)

// What a checkout's refusal is, a wrong request or not possible now, as
// Sidhpura's Go code tells them apart. Owner: the flows agent.
//
// The Go code refuses what the request itself got wrong (no address for a
// delivery, an empty cart) with 400, before it reads anything, and what
// the database says (the shop is closed, it takes no UPI, the address is
// not yours, an item is gone or short) with 409. The engine reads the
// same from the file: a `require` rule that reads only what was sent (the
// order's own fields, its lines and their quantities) is a 400; one that
// reads a row a ref names (shop.open_now), the time (now), the stock its
// lines found (qty_left) or a computed value is a 409. A ref the request
// names that is not there, or not the person's, is a 409.

// flRuleStatus is the status of a require rule's refusal on c: 400 where
// it reads only what the request sent, else 409 (and 409 where it does not
// parse, as every rule was before).
func flRuleStatus(c *spec.Collection, check string) int {
	n := flReadsOf(check)
	if n == nil {
		return 409
	}
	if n.idents["now"] || n.fields["qty_left"] {
		return 409
	}
	for _, f := range c.Fields {
		if f.Type == spec.TypeRef && n.selected[f.Name] {
			return 409
		}
	}
	for _, x := range c.Computed {
		if n.idents[x.Name] {
			return 409
		}
	}
	return 400
}

// flRefRefusal is a refusal of the order's own fields as the checkout
// answers it: a ref the request named that names no row, or not the
// person's, is not possible now (409); anything else as it was.
func flRefRefusal(c *spec.Collection, sent Record, err error) error {
	var r *Refusal
	if !errors.As(err, &r) || r.Status != 400 || r.Field == "" {
		return err
	}
	f := c.Field(r.Field)
	if f == nil || f.Type != spec.TypeRef || flEmpty(sent[r.Field]) {
		return err
	}
	out := *r
	out.Status, out.Code = 409, CodeConflict
	return &out
}

// flNames is what an expression reads: its free names, the free names a
// field is selected on (shop in shop.open_now), and every field name it
// selects anywhere (qty_left in items.all(i, i.qty_left > 0)).
type flNames struct {
	idents   map[string]bool
	selected map[string]bool
	fields   map[string]bool
}

var (
	flParseOnce sync.Once
	flParseEnv  *cel.Env
	flNamesMu   sync.Mutex
	flNamesOf   = map[string]*flNames{}
)

// flReadsOf is what src reads; nil where it does not parse.
func flReadsOf(src string) *flNames {
	flNamesMu.Lock()
	defer flNamesMu.Unlock()
	if n, ok := flNamesOf[src]; ok {
		return n
	}
	flParseOnce.Do(func() { flParseEnv, _ = cel.NewEnv() })
	var n *flNames
	if flParseEnv != nil {
		if a, iss := flParseEnv.Parse(src); iss == nil || iss.Err() == nil {
			n = &flNames{idents: map[string]bool{}, selected: map[string]bool{}, fields: map[string]bool{}}
			n.walk(a.NativeRep().Expr(), map[string]bool{})
		}
	}
	flNamesOf[src] = n
	return n
}

func (n *flNames) walk(x celast.Expr, bound map[string]bool) {
	if x == nil {
		return
	}
	switch x.Kind() {
	case celast.IdentKind:
		if id := x.AsIdent(); !bound[id] {
			n.idents[id] = true
		}
	case celast.SelectKind:
		s := x.AsSelect()
		n.fields[s.FieldName()] = true
		if op := s.Operand(); op != nil && op.Kind() == celast.IdentKind && !bound[op.AsIdent()] {
			n.selected[op.AsIdent()] = true
		}
		n.walk(s.Operand(), bound)
	case celast.CallKind:
		call := x.AsCall()
		if call.IsMemberFunction() {
			n.walk(call.Target(), bound)
		}
		for _, a := range call.Args() {
			n.walk(a, bound)
		}
	case celast.ListKind:
		for _, el := range x.AsList().Elements() {
			n.walk(el, bound)
		}
	case celast.MapKind:
		for _, en := range x.AsMap().Entries() {
			if en.Kind() == celast.MapEntryKind {
				n.walk(en.AsMapEntry().Key(), bound)
				n.walk(en.AsMapEntry().Value(), bound)
			}
		}
	case celast.ComprehensionKind:
		cx := x.AsComprehension()
		n.walk(cx.IterRange(), bound)
		inner := map[string]bool{cx.IterVar(): true, cx.AccuVar(): true}
		if cx.HasIterVar2() {
			inner[cx.IterVar2()] = true
		}
		for k := range bound {
			inner[k] = true
		}
		n.walk(cx.AccuInit(), bound)
		n.walk(cx.LoopCondition(), inner)
		n.walk(cx.LoopStep(), inner)
		n.walk(cx.Result(), inner)
	}
}
