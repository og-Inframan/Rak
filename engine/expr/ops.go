package expr

import (
	"strings"
	"unicode/utf8"

	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
	"cel.dev/cel-go/interpreter"
)

// The operators, as the engine reads them. A program's plan has its
// comparison, arithmetic, `in`, string(), size() and join() calls replaced
// (a CEL interpreter decorator) by these, so that:
//
//   - == and != are symmetric and know refs and empties: a ref equals its
//     Key as a string ('beverages' == category too; a ref to a collection
//     with no single-field key by its id), two refs equal when their Keys
//     do, and null, '', an empty ref and a field left empty all equal one
//     another. A comparison never reads a ref's ID (nor its row);
//   - ints and doubles mix: price * qty, items_total + delivery_fee and
//     stock_count < 5.5 all work, the answer a double where either side is
//     one (CEL itself has no int * double);
//   - `now` is a timestamp wherever one is: created_at < now;
//   - string(x) prints numbers as people write them (40, 40.5), a ref as
//     its key, empty as '';
//   - size() of empty is 0, and join() of a list of anything joins each as
//     string() prints it;
//   - an ordering (<, <=, >, >=) with an empty side is false, and !x of an
//     empty x is true (truth.go: as a row filter and a store read them).

// decorate replaces the calls the engine reads its own way.
func (e *Env) decorate(i interpreter.InterpretableV2) (interpreter.InterpretableV2, error) {
	call, ok := i.(interpreter.InterpretableCall)
	if !ok {
		return i, nil
	}
	args := call.Args()
	fn := call.Function()
	switch fn {
	case operators.Equals, operators.NotEquals,
		operators.Less, operators.LessEquals, operators.Greater, operators.GreaterEquals,
		operators.Add, operators.Subtract, operators.Multiply, operators.Divide, operators.Modulo,
		operators.In, operators.OldIn:
		if len(args) == 2 {
			return &opCall{InterpretableCall: call, fn: fn, args: args, env: e}, nil
		}
	case "string", "size", operators.LogicalNot:
		if len(args) == 1 {
			return &opCall{InterpretableCall: call, fn: fn, args: args, env: e}, nil
		}
	case "join":
		if len(args) == 1 || len(args) == 2 {
			return &opCall{InterpretableCall: call, fn: fn, args: args, env: e}, nil
		}
	}
	return i, nil
}

// opCall is one of those calls.
type opCall struct {
	interpreter.InterpretableCall
	fn   string
	args []interpreter.InterpretableV2
	env  *Env
}

func (c *opCall) Args() []interpreter.InterpretableV2 { return c.args }

func (c *opCall) Eval(act interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(act, c.Exec)
}

func (c *opCall) Exec(f *interpreter.ExecutionFrame) ref.Val {
	vals := make([]ref.Val, len(c.args))
	for i, a := range c.args {
		v := a.Exec(f)
		if types.IsUnknownOrError(v) {
			return v
		}
		vals[i] = v
	}
	if len(vals) == 1 {
		return c.env.unary(c.fn, vals[0])
	}
	if c.fn == "join" {
		return c.env.join(vals[0], vals[1])
	}
	return binary(c.fn, vals[0], vals[1])
}

func (e *Env) unary(fn string, v ref.Val) ref.Val {
	switch fn {
	case "string":
		return stringOf(v, e.Zone)
	case "size":
		return sizeOf(v)
	case "join":
		return e.join(v, types.String(""))
	case operators.LogicalNot:
		// !x of an empty x is true (truth.go).
		if b, ok := v.(types.Bool); ok {
			return !b
		}
		if isEmpty(v) {
			return types.True
		}
		return types.MaybeNoSuchOverloadErr(v)
	}
	return types.NewErr("no such function %s", fn)
}

func sizeOf(v ref.Val) ref.Val {
	switch x := v.(type) {
	case emptyVal, types.Null:
		return types.Int(0)
	case types.String:
		return types.Int(utf8.RuneCountInString(string(x)))
	case types.Bytes:
		return types.Int(len(x))
	case refVal:
		return types.Int(utf8.RuneCountInString(x.key))
	case traits.Sizer:
		return x.Size()
	}
	return types.NewErr("size() of a %s", v.Type().TypeName())
}

func (e *Env) join(list, sep ref.Val) ref.Val {
	if isEmpty(list) {
		return types.String("")
	}
	l, ok := list.(traits.Lister)
	if !ok {
		return types.NewErr("join() is of a list, not a %s", list.Type().TypeName())
	}
	s, ok := sep.(types.String)
	if !ok {
		return types.NewErr("join()'s separator is a string, not a %s", sep.Type().TypeName())
	}
	var parts []string
	it := l.Iterator()
	for it.HasNext() == types.True {
		p := stringOf(it.Next(), e.Zone)
		if types.IsError(p) {
			return p
		}
		parts = append(parts, string(p.(types.String)))
	}
	return types.String(strings.Join(parts, string(s)))
}

// binary is one of the binary operators.
func binary(fn string, l, r ref.Val) ref.Val {
	switch fn {
	case operators.Equals:
		return types.Bool(equal(l, r))
	case operators.NotEquals:
		return types.Bool(!equal(l, r))
	case operators.In, operators.OldIn:
		return in(l, r)
	}
	l, r = operand(l), operand(r)
	switch fn {
	case operators.Less, operators.LessEquals, operators.Greater, operators.GreaterEquals:
		// An ordering with an empty side is false, as a row filter reads it.
		if isNull(l) || isNull(r) {
			return types.False
		}
		cmp, ok := l.(traits.Comparer)
		if !ok {
			return types.MaybeNoSuchOverloadErr(l)
		}
		c := cmp.Compare(r)
		ci, ok := c.(types.Int)
		if !ok {
			return c
		}
		switch fn {
		case operators.Less:
			return types.Bool(ci < 0)
		case operators.LessEquals:
			return types.Bool(ci <= 0)
		case operators.Greater:
			return types.Bool(ci > 0)
		}
		return types.Bool(ci >= 0)
	case operators.Add:
		// empty + 'text' is 'text': a field left empty reads as ''.
		if _, ok := r.(types.String); ok && isEmpty(l) {
			l = types.String("")
		}
		if _, ok := l.(types.String); ok && isEmpty(r) {
			r = types.String("")
		}
		l, r = numbers(l, r)
		if a, ok := l.(traits.Adder); ok {
			return a.Add(r)
		}
	case operators.Subtract:
		l, r = numbers(l, r)
		if a, ok := l.(traits.Subtractor); ok {
			return a.Subtract(r)
		}
	case operators.Multiply:
		l, r = numbers(l, r)
		if a, ok := l.(traits.Multiplier); ok {
			return a.Multiply(r)
		}
	case operators.Divide:
		l, r = numbers(l, r)
		if a, ok := l.(traits.Divider); ok {
			return a.Divide(r)
		}
	case operators.Modulo:
		if a, ok := l.(traits.Modder); ok {
			return a.Modulo(r)
		}
	}
	return types.MaybeNoSuchOverloadErr(l)
}

// operand is a value as an operator reads it: now as a timestamp, a ref
// as its key.
func operand(v ref.Val) ref.Val {
	switch x := v.(type) {
	case nowVal:
		return x.ts()
	case refVal:
		return types.String(x.key)
	}
	return v
}

// numbers makes an int and a double both doubles.
func numbers(l, r ref.Val) (ref.Val, ref.Val) {
	ld, lIsD := l.(types.Double)
	rd, rIsD := r.(types.Double)
	switch {
	case lIsD && !rIsD:
		if f, ok := toFloat(r); ok {
			return ld, types.Double(f)
		}
	case rIsD && !lIsD:
		if f, ok := toFloat(l); ok {
			return types.Double(f), rd
		}
	}
	return l, r
}

func toFloat(v ref.Val) (float64, bool) {
	switch x := v.(type) {
	case types.Int:
		return float64(x), true
	case types.Uint:
		return float64(x), true
	case types.Double:
		return float64(x), true
	}
	return 0, false
}

// equal is == as the engine reads it (the decorator's doc).
func equal(l, r ref.Val) bool {
	if isEmpty(l) || isEmpty(r) {
		return isEmpty(l) && isEmpty(r)
	}
	l, r = normTime(l), normTime(r)
	lr, lok := l.(refVal)
	rr, rok := r.(refVal)
	switch {
	case lok && rok:
		return lr.key == rr.key
	case lok:
		s, ok := r.(types.String)
		return ok && lr.matches(string(s))
	case rok:
		s, ok := l.(types.String)
		return ok && rr.matches(string(s))
	}
	if ll, ok := l.(traits.Lister); ok {
		rl, ok := r.(traits.Lister)
		if !ok || ll.Size() != rl.Size() {
			return false
		}
		li, ri := ll.Iterator(), rl.Iterator()
		for li.HasNext() == types.True {
			if !equal(li.Next(), ri.Next()) {
				return false
			}
		}
		return true
	}
	return types.Equal(l, r) == types.True
}

// in is `x in list` and `key in map`.
func in(x, c ref.Val) ref.Val {
	switch v := c.(type) {
	case traits.Lister:
		it := v.Iterator()
		for it.HasNext() == types.True {
			if equal(x, it.Next()) {
				return types.True
			}
		}
		return types.False
	case traits.Mapper:
		return v.Contains(operand(x))
	case emptyVal, types.Null:
		return types.False
	}
	return types.MaybeNoSuchOverloadErr(c)
}
