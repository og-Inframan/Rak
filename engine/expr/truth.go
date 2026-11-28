package expr

import (
	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
)

// Conditions on empty values, as a row filter (and so a store) reads them:
//
//   - an ordering comparison (<, <=, >, >=) with an empty side (nil, null,
//     an empty ref; not the empty string, which orders) is false;
//   - !x of an empty x is true;
//   - &&, || and a ternary's condition read an empty value as false.
//
// The first two are the decorator's (ops.go). The third is a rewrite of the
// parsed expression: each operand of && and || and each ternary condition
// that is not plainly a bool (a comparison, a literal, another && or !) is
// wrapped in @truth(x), which is x where x is a bool and false where it is
// empty. CEL's own && and || keep their short-circuit.

const truthFn = "@truth"

func truthFunction() cel.EnvOption {
	return cel.Function(truthFn,
		cel.Overload("rak_truth", []*cel.Type{cel.DynType}, cel.BoolType, cel.UnaryBinding(truth)))
}

func truth(v ref.Val) ref.Val {
	switch b := v.(type) {
	case types.Bool:
		return b
	}
	if isEmpty(v) {
		return types.False
	}
	if types.IsUnknownOrError(v) {
		return v
	}
	return types.MaybeNoSuchOverloadErr(v)
}

// isNull is empty as an ordering reads it: nil, null, an empty ref.
func isNull(v ref.Val) bool {
	switch v.(type) {
	case emptyVal, types.Null:
		return true
	}
	return v == nil
}

// rewriter wraps operands in @truth; ids are new, above every id of the
// expression.
type rewriter struct {
	fac  ast.ExprFactory
	next int64
}

func newRewriter(root ast.Expr) *rewriter {
	var max int64
	ast.PreOrderVisit(root, ast.NewExprVisitor(func(x ast.Expr) {
		if x.ID() > max {
			max = x.ID()
		}
	}))
	return &rewriter{fac: ast.NewExprFactory(), next: max + 1}
}

// truthful rewrites x and everything in it.
func truthful(root ast.Expr) {
	newRewriter(root).rewrite(root)
}

func (r *rewriter) rewrite(root ast.Expr) {
	var calls []ast.Expr
	ast.PostOrderVisit(root, ast.NewExprVisitor(func(x ast.Expr) {
		if x.Kind() != ast.CallKind {
			return
		}
		switch x.AsCall().FunctionName() {
		case operators.LogicalAnd, operators.LogicalOr, operators.Conditional:
			calls = append(calls, x)
		}
	}))
	for _, x := range calls {
		c := x.AsCall()
		args := append([]ast.Expr(nil), c.Args()...)
		wrap := len(args)
		if c.FunctionName() == operators.Conditional {
			wrap = 1
		}
		changed := false
		for i := 0; i < wrap && i < len(args); i++ {
			if !plainBool(args[i]) {
				args[i] = r.fac.NewCall(r.next, truthFn, args[i])
				r.next++
				changed = true
			}
		}
		if changed {
			x.SetKindCase(r.fac.NewCall(x.ID(), c.FunctionName(), args...))
		}
	}
}

// plainBool says x is always a bool or an error: no need to wrap it.
func plainBool(x ast.Expr) bool {
	switch x.Kind() {
	case ast.LiteralKind:
		_, ok := x.AsLiteral().(types.Bool)
		return ok
	case ast.CallKind:
		switch x.AsCall().FunctionName() {
		case operators.LogicalAnd, operators.LogicalOr, operators.LogicalNot,
			operators.Equals, operators.NotEquals, operators.Less, operators.LessEquals,
			operators.Greater, operators.GreaterEquals, operators.In, operators.OldIn,
			truthFn, operators.NotStrictlyFalse:
			return true
		}
	}
	return false
}
