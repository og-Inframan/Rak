package expr

import (
	"fmt"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"

	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/spec"
)

// Filter turns a condition on a collection's rows into a row filter.
//
// A name is one of the collection's columns (Columns) or a constant: a
// part of the condition that reads no column (me.scope.shop, input.shop ==
// null, now.day) is evaluated against consts as the filter is made and
// becomes a value. The condition is compiled once into a plan of which
// parts are columns and which constants; each Filter call evaluates the
// constants.
//
// What a row filter is: &&, ||, !, a ternary, true and false; a bool
// column alone (is_active); a column compared (==, !=, <, <=, >, >=) with a
// constant, either side; `column in <list>`; and a constant condition. A
// column compared with a column, a computed value, a ref read through
// (shop.open_now), a list of rows (order_items) or a function of a column
// is ErrNotSQL: evaluate the condition per row instead.
//
// The filter means what the expression means (the package doc's empties):
//
//   - col == null and col == '' are both "empty": IsNull, or for a text
//     column IsNull or Eq "";
//   - col != null and col != '' are "not empty": Not IsNull (text: Ne "",
//     which no NULL holds);
//   - col != v for a value v is Ne, or IsNull or Ne where the column may be
//     NULL (a NULL is not v);
//   - col < v with v nil holds for no row (and a NULL column is not < v,
//     as an expression's ordering with an empty side is false);
//   - a Ref constant is its key (what a ref column holds), now a
//     timestamp, a number an int64 or a float64.

type column struct {
	name     string
	text     bool // holds a string: '' and NULL are both empty
	nullable bool
}

// Columns is the names a collection's rows have as columns: its fields,
// id, created_at, updated_at (with Timestamps), each flow and its
// <flow>_since, a checkout's totals, and user (a profile).
func Columns(coll *spec.Collection) []string {
	cs := columnsOf(coll)
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.name)
	}
	return out
}

func columnsOf(coll *spec.Collection) []*column {
	cs := []*column{
		{name: "id", text: true},
		{name: "created_at"},
	}
	if coll == nil {
		return cs
	}
	if coll.Timestamps {
		cs = append(cs, &column{name: "updated_at"})
	}
	for _, f := range coll.Fields {
		cs = append(cs, &column{name: f.Name, text: isText(f.Type), nullable: !f.Required})
	}
	for _, fl := range coll.Flows {
		cs = append(cs, &column{name: fl.Name, text: true}, &column{name: fl.Name + "_since"})
	}
	if coll.Checkout != nil {
		for _, t := range coll.Checkout.Totals {
			cs = append(cs, &column{name: t.Name, nullable: true})
		}
	}
	if coll.ProfileOf != "" {
		cs = append(cs, &column{name: "user", text: true, nullable: true})
	}
	return cs
}

func isText(t string) bool {
	switch t {
	case spec.TypeInt, spec.TypeMoney, spec.TypeBool, spec.TypeTimestamp:
		return false
	}
	return true
}

// fnode is a planned filter.
type fnode struct {
	kind string // and, or, not, ternary, const, col, cmp
	args []*fnode
	col  *column
	cmp  string   // a filter op for cmp: eq ne lt le gt ge in
	val  *Program // const: the condition; cmp: the value
}

func (e *Env) toFilter(coll *spec.Collection, src string, consts Scope) (*filter.Filter, error) {
	plan, err := e.filterPlan(coll, src)
	if err != nil {
		return nil, err
	}
	return e.build(plan, consts)
}

type filterPlan struct {
	root *fnode
	err  error
}

func (e *Env) filterPlan(coll *spec.Collection, src string) (*fnode, error) {
	name := ""
	if coll != nil {
		name = coll.Name
	}
	key := "filter\x00" + name + "\x00" + src
	if p, ok := e.progs.Load(key); ok {
		fp := p.(*filterPlan)
		return fp.root, fp.err
	}
	root, err := e.planFilter(coll, src)
	if err != nil && !isNotSQL(err) {
		return nil, err // a syntax error: not kept
	}
	e.progs.Store(key, &filterPlan{root: root, err: err})
	return root, err
}

func isNotSQL(err error) bool {
	for err != nil {
		if err == ErrNotSQL {
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func notSQL(src string, why string, args ...any) error {
	return fmt.Errorf("%w: %q: %s", ErrNotSQL, src, fmt.Sprintf(why, args...))
}

type planner struct {
	e      *Env
	src    string
	info   *ast.SourceInfo
	cols   map[string]*column
	rowish map[string]bool // computed values and lists of rows: a row's, never a column
	rw     *rewriter
}

func (e *Env) planFilter(coll *spec.Collection, src string) (*fnode, error) {
	parsed, iss := e.cel.Parse(src)
	if iss.Err() != nil {
		return nil, compileError(src, iss.Err())
	}
	if err := e.checkFunctions(parsed.NativeRep().Expr()); err != nil {
		return nil, compileError(src, err)
	}
	p := &planner{e: e, src: src, info: parsed.NativeRep().SourceInfo(), cols: map[string]*column{}, rowish: map[string]bool{},
		rw: newRewriter(parsed.NativeRep().Expr())}
	for _, c := range columnsOf(coll) {
		p.cols[c.name] = c
	}
	if coll != nil {
		for _, c := range coll.Computed {
			p.rowish[c.Name] = true
		}
		for _, other := range e.App.Collections {
			for _, f := range other.Fields {
				if f.Type == spec.TypeRef && f.To == coll.Name {
					p.rowish[other.Name] = true
				}
			}
		}
	}
	return p.cond(parsed.NativeRep().Expr())
}

// cond plans a condition.
func (p *planner) cond(x ast.Expr) (*fnode, error) {
	switch x.Kind() {
	case ast.IdentKind:
		if c := p.column(x); c != nil {
			return &fnode{kind: "col", col: c}, nil
		}
	case ast.CallKind:
		c := x.AsCall()
		args := c.Args()
		switch c.FunctionName() {
		case operators.LogicalAnd, operators.LogicalOr:
			n := &fnode{kind: "and"}
			if c.FunctionName() == operators.LogicalOr {
				n.kind = "or"
			}
			for _, a := range args {
				an, err := p.cond(a)
				if err != nil {
					return nil, err
				}
				n.args = append(n.args, an)
			}
			return n, nil
		case operators.LogicalNot:
			an, err := p.cond(args[0])
			if err != nil {
				return nil, err
			}
			return &fnode{kind: "not", args: []*fnode{an}}, nil
		case operators.Conditional:
			n := &fnode{kind: "ternary"}
			for _, a := range args {
				an, err := p.cond(a)
				if err != nil {
					return nil, err
				}
				n.args = append(n.args, an)
			}
			return n, nil
		case operators.Equals, operators.NotEquals, operators.Less, operators.LessEquals,
			operators.Greater, operators.GreaterEquals, operators.In, operators.OldIn:
			if len(args) == 2 && !c.IsMemberFunction() {
				return p.compare(x, c.FunctionName(), args[0], args[1])
			}
		}
	}
	if p.usesRow(x, nil) {
		return nil, notSQL(p.src, "it reads a row's values other than by comparing a column with a value")
	}
	return p.constant(x)
}

var cmpOps = map[string]string{
	operators.Equals: filter.Eq, operators.NotEquals: filter.Ne,
	operators.Less: filter.Lt, operators.LessEquals: filter.Le,
	operators.Greater: filter.Gt, operators.GreaterEquals: filter.Ge,
	operators.In: filter.In, operators.OldIn: filter.In,
}

var flipped = map[string]string{
	filter.Eq: filter.Eq, filter.Ne: filter.Ne,
	filter.Lt: filter.Gt, filter.Le: filter.Ge, filter.Gt: filter.Lt, filter.Ge: filter.Le,
}

func (p *planner) compare(whole ast.Expr, fn string, l, r ast.Expr) (*fnode, error) {
	lc, rc := p.column(l), p.column(r)
	lrow, rrow := lc != nil || p.usesRow(l, nil), rc != nil || p.usesRow(r, nil)
	op := cmpOps[fn]
	switch {
	case !lrow && !rrow:
		return p.constant(whole)
	case lc != nil && rc != nil:
		return nil, notSQL(p.src, "it compares two columns, %s and %s", lc.name, rc.name)
	case lc != nil && !rrow:
		v, err := p.program(r)
		if err != nil {
			return nil, err
		}
		return &fnode{kind: "cmp", col: lc, cmp: op, val: v}, nil
	case rc != nil && !lrow:
		if op == filter.In {
			return nil, notSQL(p.src, "a value in a column is not a row filter")
		}
		v, err := p.program(l)
		if err != nil {
			return nil, err
		}
		return &fnode{kind: "cmp", col: rc, cmp: flipped[op], val: v}, nil
	}
	return nil, notSQL(p.src, "a comparison of a row's value that is not a column (a computed value, a ref read through, a function of a column)")
}

// column is the column x names, nil where it is not one.
func (p *planner) column(x ast.Expr) *column {
	if x.Kind() != ast.IdentKind {
		return nil
	}
	return p.cols[x.AsIdent()]
}

// usesRow says x reads a name of the row (a column, a computed value, a
// list of rows), outside a comprehension's own variables.
func (p *planner) usesRow(x ast.Expr, bound map[string]bool) bool {
	switch x.Kind() {
	case ast.IdentKind:
		n := x.AsIdent()
		return !bound[n] && (p.cols[n] != nil || p.rowish[n])
	case ast.SelectKind:
		return p.usesRow(x.AsSelect().Operand(), bound)
	case ast.CallKind:
		c := x.AsCall()
		if c.IsMemberFunction() && p.usesRow(c.Target(), bound) {
			return true
		}
		for _, a := range c.Args() {
			if p.usesRow(a, bound) {
				return true
			}
		}
	case ast.ListKind:
		for _, a := range x.AsList().Elements() {
			if p.usesRow(a, bound) {
				return true
			}
		}
	case ast.MapKind:
		for _, en := range x.AsMap().Entries() {
			m := en.AsMapEntry()
			if p.usesRow(m.Key(), bound) || p.usesRow(m.Value(), bound) {
				return true
			}
		}
	case ast.ComprehensionKind:
		c := x.AsComprehension()
		if p.usesRow(c.IterRange(), bound) || p.usesRow(c.AccuInit(), bound) {
			return true
		}
		inner := map[string]bool{c.IterVar(): true, c.AccuVar(): true}
		if c.HasIterVar2() {
			inner[c.IterVar2()] = true
		}
		for k := range bound {
			inner[k] = true
		}
		return p.usesRow(c.LoopCondition(), inner) || p.usesRow(c.LoopStep(), inner) || p.usesRow(c.Result(), inner)
	}
	return false
}

// constant is a part with no column: a condition evaluated as the filter
// is made.
func (p *planner) constant(x ast.Expr) (*fnode, error) {
	v, err := p.program(x)
	if err != nil {
		return nil, err
	}
	return &fnode{kind: "const", val: v}, nil
}

func (p *planner) program(x ast.Expr) (*Program, error) {
	p.rw.rewrite(x)
	prg, err := p.e.cel.PlanProgram(ast.NewAST(x, p.info), cel.CustomDecoratorV2(p.e.decorate))
	if err != nil {
		return nil, compileError(p.src, err)
	}
	return &Program{Source: p.src, prg: prg}, nil
}

// build makes the filter, the constants evaluated against consts.
func (e *Env) build(n *fnode, consts Scope) (*filter.Filter, error) {
	switch n.kind {
	case "and", "or":
		var fs []*filter.Filter
		for _, a := range n.args {
			f, err := e.build(a, consts)
			if err != nil {
				return nil, err
			}
			fs = append(fs, f)
		}
		if n.kind == "and" {
			return andOf(fs...), nil
		}
		return filter.OrOf(fs...), nil
	case "not":
		f, err := e.build(n.args[0], consts)
		if err != nil {
			return nil, err
		}
		return negate(f), nil
	case "ternary":
		c, err := e.build(n.args[0], consts)
		if err != nil {
			return nil, err
		}
		a, err := e.build(n.args[1], consts)
		if err != nil {
			return nil, err
		}
		b, err := e.build(n.args[2], consts)
		if err != nil {
			return nil, err
		}
		switch c.Op {
		case filter.True:
			return a, nil
		case filter.False:
			return b, nil
		}
		return filter.OrOf(andOf(c, a), andOf(negate(c), b)), nil
	case "const":
		ok, err := e.EvalBool(n.val, consts)
		if err != nil {
			return nil, err
		}
		if ok {
			return filter.All(), nil
		}
		return filter.None(), nil
	case "col":
		return filter.EqOf(n.col.name, true), nil
	case "cmp":
		v, err := e.eval(n.val, consts)
		if err != nil {
			return nil, err
		}
		return compareFilter(n.col, n.cmp, v)
	}
	return nil, fmt.Errorf("expr: a filter plan of %q", n.kind)
}

// andOf is filter.AndOf, and None where any is None.
func andOf(fs ...*filter.Filter) *filter.Filter {
	for _, f := range fs {
		if f != nil && f.Op == filter.False {
			return filter.None()
		}
	}
	return filter.AndOf(fs...)
}

func negate(f *filter.Filter) *filter.Filter {
	switch f.Op {
	case filter.True:
		return filter.None()
	case filter.False:
		return filter.All()
	case filter.Not:
		return f.Args[0]
	}
	return &filter.Filter{Op: filter.Not, Args: []*filter.Filter{f}}
}

func nullTest(c *column) *filter.Filter { return &filter.Filter{Op: filter.IsNull, Field: c.name} }

// emptyTest is "the column is empty": NULL, or the empty string for a text column.
func emptyTest(c *column) *filter.Filter {
	if c.text {
		return filter.OrOf(nullTest(c), filter.EqOf(c.name, ""))
	}
	return nullTest(c)
}

func compareFilter(c *column, op string, v ref.Val) (*filter.Filter, error) {
	if op == filter.In {
		return inFilter(c, v)
	}
	if isEmpty(v) {
		switch op {
		case filter.Eq:
			return emptyTest(c), nil
		case filter.Ne:
			if c.text {
				return &filter.Filter{Op: filter.Ne, Field: c.name, Value: ""}, nil
			}
			return negate(nullTest(c)), nil
		}
		if isNull(v) {
			return filter.None(), nil // an ordering with nothing
		}
		// col < '': the empty string orders, as in an expression.
	}
	gv, err := storeValue(v)
	if err != nil {
		return nil, err
	}
	f := &filter.Filter{Op: op, Field: c.name, Value: gv}
	if op == filter.Ne && c.nullable {
		return filter.OrOf(nullTest(c), f), nil
	}
	return f, nil
}

func inFilter(c *column, v ref.Val) (*filter.Filter, error) {
	if isEmpty(v) {
		return filter.None(), nil
	}
	var elems []ref.Val
	switch l := v.(type) {
	case traits.Lister:
		it := l.Iterator()
		for it.HasNext() == types.True {
			elems = append(elems, it.Next())
		}
	case traits.Mapper:
		it := l.Iterator()
		for it.HasNext() == types.True {
			elems = append(elems, it.Next())
		}
	default:
		return nil, fmt.Errorf("`in` is of a list, not a %s", v.Type().TypeName())
	}
	var vals []any
	emptyToo := false
	for _, x := range elems {
		if isEmpty(x) {
			emptyToo = true
			continue
		}
		gv, err := storeValue(x)
		if err != nil {
			return nil, err
		}
		vals = append(vals, gv)
	}
	var f *filter.Filter
	if len(vals) > 0 {
		f = &filter.Filter{Op: filter.In, Field: c.name, Values: vals}
	} else {
		f = filter.None()
	}
	if emptyToo {
		return filter.OrOf(emptyTest(c), f), nil
	}
	return f, nil
}

// storeValue is a constant as a store holds it: a ref its key, now a
// timestamp.
func storeValue(v ref.Val) (any, error) {
	switch x := v.(type) {
	case refVal:
		return x.key, nil
	case nowVal:
		return x.at.UTC(), nil
	}
	return toGo(v)
}
