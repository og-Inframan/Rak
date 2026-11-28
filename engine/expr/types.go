package expr

import (
	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"

	"github.com/og-inframan/rak/engine/spec"
)

// Value types: what an expression's answer is, as a screen formats it.
const (
	TypeMoney     = "money"     // rupees with paise: a money field, a sum or sum of them
	TypeInt       = "int"       // a whole number: an int field, arithmetic on them
	TypeCount     = "count"     // how many: a list's size()
	TypeText      = "text"      // words: a text, enum, phone, slug… field; string(), join(), date()
	TypeTimestamp = "timestamp" // a moment
	TypeBool      = "bool"
	TypeRef       = "ref" // a row of a collection (To), by its key or id: a ref field, a row's id
)

// TypeOf is the type src answers (one of the Type constants), compiled for
// a row of coll that may also read names (as CompileFor), and for a ref the
// collection it points to; "" where it cannot be told.
//
// It walks the expression over the schema's field types: a field is its
// spec type (money, int, bool, timestamp, ref; every other kind is text), a
// row's id a ref to its collection, a flow its state (text), a checkout's
// total money, now.at a timestamp; through refs (shop.name), lists
// (orders.filter(…), .map(o, o.grand_total)), sums (.sum() of money is
// money), counts (.size()), arithmetic (money and an int is money),
// comparisons (bool), choices (a ? b : c, both alike) and the engine's and
// CEL's string functions (text). Where the walk knows nothing, cel-go's
// checked type of the expression says, where it has one (int, bool,
// string, timestamp); a double that is not money says nothing.
func (e *Env) TypeOf(coll *spec.Collection, src string, names ...string) (typ, to string) {
	c := e.contextOf(coll, names)
	ce, err := e.celFor(c)
	if err != nil {
		return "", ""
	}
	parsed, iss := ce.Parse(src)
	if iss.Err() != nil {
		return "", ""
	}
	w := &typeWalk{e: e, info: parsed.NativeRep().SourceInfo(), busy: map[string]bool{}}
	v := w.walk(parsed.NativeRep().Expr(), w.namesOf(coll, c.shapes))
	if t, ok := v.scalar(); ok {
		return t, v.to
	}
	if checked, iss := ce.Check(parsed); iss.Err() == nil {
		switch checked.OutputType() {
		case cel.IntType, cel.UintType:
			return TypeInt, ""
		case cel.BoolType:
			return TypeBool, ""
		case cel.StringType:
			return TypeText, ""
		case cel.TimestampType:
			return TypeTimestamp, ""
		}
	}
	return "", ""
}

// FieldType is a field's value type, and for a ref the collection it
// points to.
func FieldType(f *spec.Field) (typ, to string) {
	switch f.Type {
	case spec.TypeMoney:
		return TypeMoney, ""
	case spec.TypeInt:
		return TypeInt, ""
	case spec.TypeBool:
		return TypeBool, ""
	case spec.TypeTimestamp:
		return TypeTimestamp, ""
	case spec.TypeRef:
		return TypeRef, f.To
	}
	return TypeText, ""
}

// vtype is what the walk knows of a value.
type vtype struct {
	kind string // a Type constant; "double" (a number, not known money); row, list, now; "" unknown
	to   string // a ref's or a row's collection
	coll *spec.Collection
	elem *vtype // a list's
}

var unknownType = vtype{}

func scalarType(kind string) vtype { return vtype{kind: kind} }

// scalar is v as a value type, where it is one.
func (v vtype) scalar() (string, bool) {
	switch v.kind {
	case TypeMoney, TypeInt, TypeCount, TypeText, TypeTimestamp, TypeBool, TypeRef:
		return v.kind, true
	}
	return "", false
}

func (v vtype) numeric() bool {
	switch v.kind {
	case TypeMoney, TypeInt, TypeCount, "double":
		return true
	}
	return false
}

type typeWalk struct {
	e    *Env
	info *ast.SourceInfo
	busy map[string]bool // computed values being worked out (one that reads itself is unknown)
}

// namesOf are the names an expression for coll reads, typed: the row's
// own and the context's others.
func (w *typeWalk) namesOf(coll *spec.Collection, shapes map[string]shape) map[string]vtype {
	out := map[string]vtype{}
	for n, s := range shapes {
		switch s.kind {
		case "now":
			out[n] = vtype{kind: "now"}
		case "list":
			out[n] = vtype{kind: "list", elem: &vtype{kind: "row", coll: s.coll, to: s.coll.Name}}
		case "row":
			if n == "record" {
				out[n] = vtype{kind: "row", coll: s.coll, to: s.coll.Name}
			}
		}
	}
	if coll != nil {
		for _, n := range w.e.RowNames(coll) {
			if v := w.rowField(coll, n); v.kind != "" {
				out[n] = v
			}
		}
	}
	return out
}

// rowField is the type of a field name of a row of c.
func (w *typeWalk) rowField(c *spec.Collection, name string) vtype {
	switch name {
	case "id":
		return vtype{kind: TypeRef, to: c.Name}
	case "created_at", "updated_at":
		return scalarType(TypeTimestamp)
	case "user":
		if c.ProfileOf != "" {
			return scalarType(TypeText)
		}
	}
	if f := c.Field(name); f != nil {
		t, to := FieldType(f)
		if t == TypeRef {
			if target := w.e.App.Collection(to); target != nil {
				return vtype{kind: TypeRef, to: to, coll: target}
			}
		}
		return vtype{kind: t, to: to}
	}
	for _, fl := range c.Flows {
		if fl.Name == name {
			return scalarType(TypeText)
		}
		if fl.Name+"_since" == name {
			return scalarType(TypeTimestamp)
		}
	}
	if c.Checkout != nil {
		for _, t := range c.Checkout.Totals {
			if t.Name == name {
				return scalarType(TypeMoney)
			}
		}
	}
	for _, cv := range c.Computed {
		if cv.Name == name {
			key := c.Name + "." + name
			if w.busy[key] {
				return unknownType
			}
			w.busy[key] = true
			defer delete(w.busy, key)
			ctx := w.e.contextOf(c, []string{"now", "lookups"})
			ce, err := w.e.celFor(ctx)
			if err != nil {
				return unknownType
			}
			parsed, iss := ce.Parse(cv.Expr)
			if iss.Err() != nil {
				return unknownType
			}
			inner := &typeWalk{e: w.e, info: parsed.NativeRep().SourceInfo(), busy: w.busy}
			return inner.walk(parsed.NativeRep().Expr(), inner.namesOf(c, ctx.shapes))
		}
	}
	for _, other := range w.e.App.Collections {
		for _, f := range other.Fields {
			if f.Type == spec.TypeRef && f.To == c.Name && other.Name == name {
				return vtype{kind: "list", elem: &vtype{kind: "row", coll: other, to: other.Name}}
			}
		}
	}
	return unknownType
}

// field is the type of v.name.
func (w *typeWalk) field(v vtype, name string) vtype {
	switch v.kind {
	case "row", TypeRef:
		if v.coll == nil {
			return unknownType
		}
		return w.rowField(v.coll, name)
	case "now":
		switch name {
		case "at", "day", "month":
			return scalarType(TypeTimestamp)
		case "time", "date":
			return scalarType(TypeText)
		case "hour", "minute":
			return scalarType(TypeInt)
		}
	}
	return unknownType
}

func (w *typeWalk) walk(x ast.Expr, names map[string]vtype) vtype {
	if x == nil {
		return unknownType
	}
	switch x.Kind() {
	case ast.LiteralKind:
		switch x.AsLiteral().(type) {
		case types.Int, types.Uint:
			return scalarType(TypeInt)
		case types.Double:
			return scalarType("double")
		case types.String:
			return scalarType(TypeText)
		case types.Bool:
			return scalarType(TypeBool)
		case types.Null:
			return vtype{kind: "null"}
		}
	case ast.IdentKind:
		return names[x.AsIdent()]
	case ast.SelectKind:
		s := x.AsSelect()
		if s.IsTestOnly() {
			return scalarType(TypeBool)
		}
		return w.field(w.walk(s.Operand(), names), s.FieldName())
	case ast.ListKind:
		var elem vtype
		for i, el := range x.AsList().Elements() {
			t := w.walk(el, names)
			if i == 0 {
				elem = t
			} else {
				elem = alike(elem, t)
			}
		}
		return vtype{kind: "list", elem: &elem}
	case ast.CallKind:
		return w.call(x.AsCall(), names)
	case ast.ComprehensionKind:
		return w.comprehension(x, names)
	}
	return unknownType
}

// alike is the type of a value that is a or b (a choice's two answers, a
// list's elements): a null takes the other's, two numbers the wider.
func alike(a, b vtype) vtype {
	switch {
	case a.kind == "null":
		return b
	case b.kind == "null":
		return a
	case a.kind == b.kind && a.to == b.to:
		return a
	case a.numeric() && b.numeric():
		return arith(a, b, false)
	}
	return unknownType
}

// arith is the type of a op b: money with any number is money, counts
// added are a count, ints are ints, a double with an int a double.
func arith(a, b vtype, add bool) vtype {
	switch {
	case a.kind == TypeMoney || b.kind == TypeMoney:
		return scalarType(TypeMoney)
	case a.kind == "double" || b.kind == "double":
		return scalarType("double")
	case add && a.kind == TypeCount && b.kind == TypeCount:
		return scalarType(TypeCount)
	}
	return scalarType(TypeInt)
}

func (w *typeWalk) call(c ast.CallExpr, names map[string]vtype) vtype {
	fn := c.FunctionName()
	if c.IsMemberFunction() {
		if q, ok := qualifiedName(c.Target()); ok && q == "math" {
			fn = "math." + fn
		}
	}
	args := c.Args()
	arg := func(i int) vtype {
		if i < len(args) {
			return w.walk(args[i], names)
		}
		return unknownType
	}
	target := func() vtype {
		if c.IsMemberFunction() {
			return w.walk(c.Target(), names)
		}
		return arg(0)
	}
	switch fn {
	case operators.LogicalAnd, operators.LogicalOr, operators.LogicalNot, operators.Equals, operators.NotEquals,
		operators.Less, operators.LessEquals, operators.Greater, operators.GreaterEquals, operators.In,
		operators.NotStrictlyFalse, truthFn,
		"contains", "startsWith", "endsWith", "matches":
		return scalarType(TypeBool)
	case operators.Add, operators.Subtract, operators.Multiply, operators.Divide, operators.Modulo:
		a, b := arg(0), arg(1)
		switch {
		case fn == operators.Add && a.kind == TypeText && b.kind == TypeText:
			return scalarType(TypeText)
		case a.kind == "list" && b.kind == "list":
			return a
		case a.kind == TypeTimestamp || b.kind == TypeTimestamp:
			if fn == operators.Add || fn == operators.Subtract {
				if a.kind == TypeTimestamp && b.kind == TypeTimestamp {
					return unknownType // a duration
				}
				return scalarType(TypeTimestamp)
			}
		case a.numeric() && b.numeric():
			return arith(a, b, fn == operators.Add || fn == operators.Subtract)
		}
		return unknownType
	case operators.Negate:
		if a := arg(0); a.numeric() {
			return a
		}
		return unknownType
	case operators.Conditional:
		return alike(arg(1), arg(2))
	case operators.Index:
		if t := arg(0); t.kind == "list" && t.elem != nil {
			return *t.elem
		}
		return unknownType
	case "size":
		return scalarType(TypeCount)
	case "sum":
		t := target()
		if t.kind != "list" || t.elem == nil {
			return unknownType
		}
		switch t.elem.kind {
		case TypeMoney, "double":
			return scalarType(t.elem.kind)
		case TypeInt, TypeCount:
			return scalarType(TypeInt)
		}
		return unknownType
	case "string", "date", "time", "join", "keyword_match", "lowerAscii", "upperAscii", "replace", "trim",
		"substring", "charAt", "format", "reverse", "quote":
		if fn == "reverse" {
			if t := target(); t.kind == "list" {
				return t
			}
		}
		return scalarType(TypeText)
	case "int", "uint", "indexOf", "lastIndexOf":
		return scalarType(TypeInt)
	case "double":
		if a := arg(0); a.kind == TypeMoney {
			return a
		}
		return scalarType("double")
	case "bool":
		return scalarType(TypeBool)
	case "timestamp":
		return scalarType(TypeTimestamp)
	case "split":
		return vtype{kind: "list", elem: &vtype{kind: TypeText}}
	case "distinct", "flatten", "slice", "sort", "sortBy":
		if t := target(); t.kind == "list" {
			return t
		}
		return unknownType
	case "math.greatest", "math.least", "math.@max", "math.@min":
		var out vtype
		for i := range args {
			t := arg(i)
			if t.kind == "list" && t.elem != nil {
				t = *t.elem
			}
			if i == 0 {
				out = t
			} else {
				out = alike(out, t)
			}
		}
		return out
	case "math.abs", "math.ceil", "math.floor", "math.round", "math.trunc", "math.sign":
		if a := arg(0); a.numeric() {
			return a
		}
		return unknownType
	}
	return unknownType
}

// comprehension is a macro's type: map's list of what it maps to,
// filter's the list it filters, all's and exists' a bool.
func (w *typeWalk) comprehension(x ast.Expr, names map[string]vtype) vtype {
	cx := x.AsComprehension()
	rng := w.walk(cx.IterRange(), names)
	inner := make(map[string]vtype, len(names)+2)
	for k, v := range names {
		inner[k] = v
	}
	elem := unknownType
	if rng.kind == "list" && rng.elem != nil {
		elem = *rng.elem
	}
	if cx.HasIterVar2() {
		inner[cx.IterVar()] = unknownType
		inner[cx.IterVar2()] = elem
	} else {
		inner[cx.IterVar()] = elem
	}
	macro := ""
	if w.info != nil {
		if call, ok := w.info.GetMacroCall(x.ID()); ok && call.Kind() == ast.CallKind {
			macro = call.AsCall().FunctionName()
		}
	}
	switch macro {
	case "all", "exists", "exists_one", "existsOne":
		return scalarType(TypeBool)
	case "filter":
		return rng
	case "map":
		if el, ok := appended(cx.LoopStep(), cx.AccuVar()); ok {
			t := w.walk(el, inner)
			return vtype{kind: "list", elem: &t}
		}
	}
	return unknownType
}

// appended is the element a map's step appends to its accumulator: the
// one element of a list added to accu (under a filter's choice, where the
// map has one).
func appended(step ast.Expr, accu string) (ast.Expr, bool) {
	if step == nil || step.Kind() != ast.CallKind {
		return nil, false
	}
	c := step.AsCall()
	switch c.FunctionName() {
	case operators.Add:
		args := c.Args()
		if len(args) == 2 && args[0].Kind() == ast.IdentKind && args[0].AsIdent() == accu && args[1].Kind() == ast.ListKind {
			if els := args[1].AsList().Elements(); len(els) == 1 {
				return els[0], true
			}
		}
	case operators.Conditional:
		for _, a := range c.Args()[1:] {
			if el, ok := appended(a, accu); ok {
				return el, true
			}
		}
	}
	return nil, false
}
